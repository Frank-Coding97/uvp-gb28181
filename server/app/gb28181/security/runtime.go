package security

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type RuntimeSnapshot struct {
	Mode    Mode
	Dropped int64
	Sampled int64
	Events  []EventAggregate
	Bans    []FirewallBan
	Agent   AgentStatus
	AsOf    time.Time
}

const startupBanStatePersistenceError = "startup ban state persistence unavailable"

// Runtime is the application-side composition root for security state. It
// is safe for transport callbacks and controller reads to run concurrently.
type Runtime struct {
	mu             sync.RWMutex
	policy         Policy
	clock          Clock
	admit          *Admission
	scorer         *Scorer
	events         *AggregateStore
	bans           *BanStore
	agent          FirewallAgentClient
	store          Store
	persist        *eventPersister
	persistDropped atomic.Int64
	accessRules    []AccessRule
	subsMu         sync.Mutex
	subs           map[chan RuntimeSnapshot]struct{}
	enforcementMu  sync.Mutex
	agentHealth    AgentStatus
	startupError   string
	lastPublished  time.Time
	stop           chan struct{}
	done           chan struct{}
	closeOnce      sync.Once

	// peerMu 保护 peerTrust。它不在 mu 里,因为 peerTrust 会在传输层读路径
	// 上被调用,而 mu 保护的是策略快照,两者锁序无关,分开能避免读路径等策略更新。
	peerMu    sync.RWMutex
	peerTrust func(sourceIP, transport string) bool
}

func NewRuntime(policy Policy, clock Clock, agent FirewallAgentClient, nonceSecret []byte) *Runtime {
	if policy.Validate() != nil {
		policy = DefaultPolicy()
	}
	if clock == nil {
		clock = RealClock()
	}
	r := &Runtime{policy: policy, clock: clock, scorer: NewScorer(policy, clock, nil, nonceSecret), events: NewAggregateStore(policy.MaxEventKeys), bans: NewBanStore(), agent: agent, subs: make(map[chan RuntimeSnapshot]struct{})}
	r.admit = NewAdmission(policy, clock, nil, func(event Event) { _ = r.Record(event) })
	r.admit.verifyRegisterNonce = r.VerifyNonceSource
	r.agentHealth = initialAgentStatus(agent)
	r.admit.SetTrustedSource(func(source, transport, deviceID string) bool {
		endpoint, ok := r.scorer.TrustedEndpoint(deviceID)
		if ok && endpoint.Address == source && strings.EqualFold(endpoint.Transport, transport) {
			return true
		}
		return r.peerTrusted(source, transport)
	})
	return r
}

// SetPeerTrustResolver 注册「可信对端」判定,用于放行**级联平台**发来的 INVITE。
//
// 为什么必须有它:准入层对 INVITE 有一条额外闸门(见 Admission.admitMessage),
// 只认「被叫编码是某台已认证设备」。可级联点播的被叫编码是**发布出去的通道编号**,
// 在本机设备表里根本不存在,于是上级平台的每一次点播 INVITE 都被判成
// reason=unknown_invite_rate 并**静默丢弃**(连 4xx 都不回),上级侧表现为
// 「12 秒 INVITE 应答超时」。实测:同一份报文从私网源地址重放能拿到 403,
// 从公网源地址发则石沉大海、只有安全事件表里一行 unknown_invite_rate。
//
// 安全性:这里只放宽「准入层」这一道,真正的身份校验仍由级联处理器完成 ——
// From 用户必须等于平台登记的上级编号、源端口/传输层必须与配置一致、
// 源地址必须是配置的 Host 或该平台凭据鉴权成功时记录的地址、Subject 里的
// 收发双方身份也要对上。换言之,陌生 IP 即使借用平台地址混过准入,
// 也过不了后面那四道。
//
// ⚠️ 入参 transport 是**归一化后的大写值**(UDP/TCP/TLS,见 normalizedTransport),
// 别写成小写比较,否则判定恒为 false、现象与「没装判定器」一模一样。
func (r *Runtime) SetPeerTrustResolver(fn func(sourceIP, transport string) bool) {
	if r == nil {
		return
	}
	r.peerMu.Lock()
	r.peerTrust = fn
	r.peerMu.Unlock()
}

func (r *Runtime) peerTrusted(sourceIP, transport string) bool {
	if r == nil {
		return false
	}
	r.peerMu.RLock()
	fn := r.peerTrust
	r.peerMu.RUnlock()
	if fn == nil {
		return false
	}
	return fn(sourceIP, transport)
}

// NewPersistentRuntime restores policy and recent state before exposing the
// admission gate. Event writes are aggregated on a bounded background queue so
// scanner traffic cannot turn the database into the next bottleneck.
func NewPersistentRuntime(ctx context.Context, store Store, clock Clock, agent FirewallAgentClient, nonceSecret []byte) (*Runtime, error) {
	if store == nil {
		return nil, errors.New("security store unavailable")
	}
	policy, err := store.LoadPolicy(ctx)
	if err != nil {
		return nil, err
	}
	policy = policy.WithPermanentAutoBan()
	r := NewRuntime(policy, clock, agent, nonceSecret)
	r.store = store
	endpoints, err := store.LoadAuthenticatedEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	for _, endpoint := range endpoints {
		if err := r.scorer.UpdateTrustedEndpoint(endpoint.DeviceID, endpoint.Transport, endpoint.Address, endpoint.ExpiresAt); err != nil {
			return nil, err
		}
	}
	if rules, loadErr := store.ListAccessRules(ctx, ""); loadErr != nil {
		return nil, loadErr
	} else {
		r.setAccessRules(rules)
	}
	if events, loadErr := store.RecentEvents(ctx, 500); loadErr != nil {
		return nil, loadErr
	} else {
		r.events.Seed(events)
	}
	if bans, loadErr := store.RecentBans(ctx, 500, r.clock.Now()); loadErr != nil {
		return nil, loadErr
	} else {
		r.bans.Seed(bans)
	}
	active, err := store.ActiveBans(ctx, r.clock.Now())
	if err != nil {
		return nil, err
	}
	var startupError bool
	if isFirewallUnsupported(r.agent) {
		for i := range active {
			normalized, changed := normalizeUnsupportedBan(active[i])
			active[i] = normalized
			if changed {
				// Admission must remain effective even when a legacy row cannot
				// be rewritten during startup. Keep the warning visible through
				// AgentStatus; the next startup retries the write.
				if saveErr := store.SaveBan(ctx, normalized); saveErr != nil {
					startupError = true
				}
			}
		}
	}
	r.bans.Seed(active)
	for _, item := range enforcementDecisions(policy, active, r.clock.Now()) {
		_ = r.admit.Ban(item.SourceIP, item.ExpiresAt())
	}
	// Admission is effective even while the privileged agent is recovering.
	_ = r.reconcileAgent()
	if startupError {
		r.mu.Lock()
		r.startupError = startupBanStatePersistenceError
		r.mu.Unlock()
	}
	r.stop, r.done = make(chan struct{}), make(chan struct{})
	r.persist = newEventPersister(store)
	r.admit.banHits = make(map[banHitKey]banHit)
	go r.runAgentMaintenance()
	return r, nil
}

func (r *Runtime) Admission() *Admission { return r.admit }
func (r *Runtime) IssueNonce() (string, error) {
	return r.scorer.Nonce().Issue()
}
func (r *Runtime) IssueNonceForSource(source string) (string, error) {
	return r.scorer.Nonce().IssueForSource(source)
}
func (r *Runtime) VerifyNonceSource(nonce, source string) error {
	return r.scorer.Nonce().VerifySource(nonce, source)
}
func (r *Runtime) ValidateNonceForSourceTransaction(nonce, nc, transaction, source string) error {
	return r.scorer.Nonce().ValidateForSourceTransaction(nonce, nc, transaction, source)
}
func (r *Runtime) SetAutoBanEnabled(enabled bool) { r.scorer.SetAutoBanEnabled(enabled) }
func (r *Runtime) ValidateNonce(nonce, nonceCount string) error {
	return r.scorer.Nonce().Validate(nonce, nonceCount)
}
func (r *Runtime) ValidateNonceForTransaction(nonce, nonceCount, transactionFingerprint string) error {
	return r.scorer.Nonce().ValidateForTransaction(nonce, nonceCount, transactionFingerprint)
}
func (r *Runtime) TrustEndpoint(deviceID, transport, address string, expires time.Duration) error {
	r.enforcementMu.Lock()
	defer r.enforcementMu.Unlock()
	return r.scorer.UpdateTrustedEndpoint(deviceID, transport, address, r.clock.Now().Add(expires))
}
func (r *Runtime) TrustedEndpoint(deviceID string) (Endpoint, bool) {
	return r.scorer.TrustedEndpoint(deviceID)
}
func (r *Runtime) Record(event Event) error {
	if event.Reason == ReasonRegisterRateLimited {
		event.Action = ActionDrop
		event.Disposition = DispositionRateLimited
		r.recordEvent(event)
		r.publishCurrent()
		return nil
	}
	if event.Reason == ReasonActiveBan {
		if event.Occurred.IsZero() {
			event.Occurred = r.clock.Now()
		}
		event.Action = ActionDrop
		event.Disposition = DispositionActiveBan
		r.bans.RecordBlocked(event.SourceIP, event.Occurred)
		r.recordEvent(event)
		r.publishCurrent()
		return nil
	}
	event, decision, err := r.scorer.Observe(event)
	if err != nil {
		return err
	}
	if event.Reason == ReasonRegisterEnumeration && event.Action == ActionDrop && normalizedTransport(event.Transport) == "UDP" {
		r.admit.markRegisterScan(event.SourceIP, event.Occurred)
	}
	recorded := r.recordEvent(event)
	if !recorded && decision == nil {
		return nil
	}
	if decision != nil {
		r.enforcementMu.Lock()
		defer r.enforcementMu.Unlock()
		// A concurrent manual unban may have invalidated this queued decision.
		if !r.scorer.HasDecision(*decision) {
			return nil
		}
		_, replacing := r.bans.Get(decision.SourceIP, r.clock.Now())
		replacing = replacing && !r.Policy().IsAllowlisted(decision.SourceIP)
		if replacing {
			r.recordBanHits(r.admit.replaceBan(decision.SourceIP, decision.ExpiresAt()))
		}
		r.bans.Upsert(*decision, "auto")
		if !replacing {
			_ = r.admit.Ban(decision.SourceIP, decision.ExpiresAt())
		}
		err = r.applyBan(*decision)
	}
	r.publishCurrent()
	return err
}

func (r *Runtime) recordEvent(event Event) bool {
	if event.Occurred.IsZero() {
		event.Occurred = r.clock.Now()
	}
	item, ok := aggregateEvent(event)
	if ok {
		r.recordAggregate(item)
	}
	return ok
}

func (r *Runtime) recordAggregate(item EventAggregate) {
	r.events.add(item)
	if r.persist != nil && !r.persist.enqueue(item) {
		r.persistDropped.Add(item.Count)
	}
}

// applyBan persists intent before kernel enforcement; failures remain visible
// and are retried by maintenance. Caller holds enforcementMu.
func (r *Runtime) applyBan(decision BanDecision) error {
	item, _ := r.bans.Get(decision.SourceIP, r.clock.Now())
	if r.store != nil {
		if err := r.store.SaveBan(context.Background(), item); err != nil {
			r.bans.MarkAgentFailed(decision.SourceIP, "persist ban: "+err.Error())
			return err
		}
	}
	var err error
	if r.Policy().Mode == ModeApplication {
		err = ErrFirewallUnsupported
	} else if r.agent != nil {
		err = r.agent.Ban(decision)
	} else {
		err = errors.New("agent unavailable")
	}
	if errors.Is(err, ErrFirewallUnsupported) {
		r.bans.MarkUnsupported(decision.SourceIP)
		err = nil
	} else if err != nil {
		r.bans.MarkAgentFailed(decision.SourceIP, err.Error())
	} else {
		r.bans.MarkApplied(decision.SourceIP, r.clock.Now())
	}
	item, _ = r.bans.Get(decision.SourceIP, r.clock.Now())
	if r.store != nil {
		if saveErr := r.store.SaveBan(context.Background(), item); saveErr != nil {
			r.bans.MarkAgentFailed(decision.SourceIP, "persist ban: "+saveErr.Error())
			err = errors.Join(err, saveErr)
		}
	}
	return err
}

func (r *Runtime) Snapshot() RuntimeSnapshot {
	r.mu.RLock()
	policy, clock := r.policy, r.clock
	r.mu.RUnlock()
	persistDropped := r.persistDropped.Load()
	if r.persist != nil {
		persistDropped += r.persist.dropped.Load()
	}
	return RuntimeSnapshot{Mode: policy.Mode, Dropped: r.admit.Dropped() + r.events.Dropped() + persistDropped, Sampled: r.admit.Sampled(), Events: r.events.Snapshot(), Bans: r.bans.List(clock.Now()), Agent: r.AgentStatus(), AsOf: clock.Now()}
}

func (r *Runtime) Events() []EventAggregate { return r.events.Snapshot() }
func (r *Runtime) Bans() []FirewallBan      { return r.bans.List(r.clock.Now()) }
func (r *Runtime) Policy() Policy           { r.mu.RLock(); defer r.mu.RUnlock(); return r.policy }
func (r *Runtime) AccessRules(listType AccessListType) []AccessRule {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]AccessRule, 0, len(r.accessRules))
	for _, rule := range r.accessRules {
		if listType == "" || rule.ListType == listType {
			items = append(items, rule)
		}
	}
	return items
}

func (r *Runtime) CreateAccessRule(rule *AccessRule, actor string) error {
	if r.store == nil {
		return errors.New("security store unavailable")
	}
	rule.CreatedBy = actorOrSystem(actor)
	if err := r.store.CreateAccessRule(context.Background(), rule); err != nil {
		return err
	}
	return r.reloadAccessRules()
}

func (r *Runtime) UpdateAccessRule(rule AccessRule, actor string) error {
	if r.store == nil {
		return errors.New("security store unavailable")
	}
	rule.CreatedBy = actorOrSystem(actor)
	if err := r.store.UpdateAccessRule(context.Background(), rule); err != nil {
		return err
	}
	return r.reloadAccessRules()
}

func (r *Runtime) DeleteAccessRule(id uint64, actor string) error {
	if r.store == nil {
		return errors.New("security store unavailable")
	}
	if err := r.store.DeleteAccessRule(context.Background(), id, actor); err != nil {
		return err
	}
	return r.reloadAccessRules()
}

func (r *Runtime) reloadAccessRules() error {
	rules, err := r.store.ListAccessRules(context.Background(), "")
	if err != nil {
		return err
	}
	r.setAccessRules(rules)
	return nil
}

func (r *Runtime) setAccessRules(rules []AccessRule) {
	r.mu.Lock()
	r.accessRules = append([]AccessRule(nil), rules...)
	r.mu.Unlock()
	r.admit.SetAccessRules(rules)
}

func (r *Runtime) UpdatePolicy(policy Policy, actors ...string) error {
	r.enforcementMu.Lock()
	defer r.enforcementMu.Unlock()
	if err := policy.Validate(); err != nil {
		return err
	}
	policy = policy.WithPermanentAutoBan()
	previous := r.Policy()
	active := r.bans.List(r.clock.Now())
	decisions := enforcementDecisions(policy, active, r.clock.Now())
	reconciler, canReconcile := r.agent.(ReconcileCapable)
	// The native Windows client has no host-firewall integration. A Linux
	// socket client can be temporarily unavailable and must still pass activation.
	_, platformUnsupported := r.agent.(*UnsupportedFirewallClient)
	activating := !platformUnsupported && (previous.Mode == ModeObserve || previous.Mode == ModeApplication) &&
		(policy.Mode == ModeProtect || policy.Mode == ModeStrict)
	var verifiedStatus AgentStatus
	if activating {
		if !canReconcile || isFirewallUnsupported(r.agent) {
			return fmt.Errorf("%w: %w", ErrFirewallActivation, ErrFirewallUnsupported)
		}
		if err := reconciler.Reconcile(decisions); err != nil {
			return errors.Join(ErrFirewallActivation, err, clearFailedActivation(reconciler))
		}
		verifiedStatus = agentStatus(r.agent)
		if !verifiedStatus.Connected {
			return errors.Join(ErrFirewallActivation, errors.New(verifiedStatus.LastError), clearFailedActivation(reconciler))
		}
	}
	actor := "system"
	if len(actors) > 0 {
		actor = actorOrSystem(actors[0])
	}
	if r.store != nil {
		if err := r.store.SavePolicy(context.Background(), policy, actor); err != nil {
			if activating {
				return errors.Join(err, clearFailedActivation(reconciler))
			}
			return err
		}
	}
	r.mu.Lock()
	r.policy = policy
	if activating {
		r.agentHealth = verifiedStatus
	}
	r.mu.Unlock()
	r.admit.SetPolicy(policy)
	r.scorer.SetPolicy(policy)
	for _, item := range active {
		if item.Status == BanActive || item.Status == BanAgentFailed {
			r.admit.Unban(item.Decision.SourceIP)
		}
	}
	for _, item := range decisions {
		_ = r.admit.Ban(item.SourceIP, item.ExpiresAt())
	}
	if canReconcile && !activating && !isFirewallUnsupported(r.agent) {
		if err := reconciler.Reconcile(firewallDecisions(policy, decisions)); err != nil {
			if !errors.Is(err, ErrFirewallUnsupported) {
				return err
			}
		}
	}
	return nil
}

func clearFailedActivation(agent ReconcileCapable) error {
	if err := agent.Reconcile(nil); err != nil {
		return fmt.Errorf("%w: %w", ErrFirewallCleanup, err)
	}
	return nil
}

func firewallDecisions(policy Policy, decisions []BanDecision) []BanDecision {
	if policy.Mode == ModeApplication {
		return nil
	}
	return decisions
}

func enforcementDecisions(policy Policy, bans []FirewallBan, now time.Time) []BanDecision {
	if policy.Mode == ModeObserve {
		return nil
	}
	decisions := make([]BanDecision, 0, len(bans))
	for _, item := range bans {
		if item.Status != BanActive && item.Status != BanAgentFailed {
			continue
		}
		if item.Decision.ActiveAt(now) && !policy.IsAllowlisted(item.Decision.SourceIP) {
			decisions = append(decisions, item.Decision)
		}
	}
	return decisions
}
func (r *Runtime) Unban(identifier, actor string) error {
	r.enforcementMu.Lock()
	defer r.enforcementMu.Unlock()
	item, ok := r.bans.Find(identifier, r.clock.Now())
	if !ok {
		return errors.New("ban not found")
	}
	if r.Policy().Mode != ModeApplication && r.agent != nil {
		if err := r.agent.Unban(item.Decision.SourceIP); err != nil && !errors.Is(err, ErrFirewallUnsupported) {
			return err
		}
	}
	if r.store != nil {
		if err := r.store.Unban(context.Background(), item.Decision.SourceIP, actor, r.clock.Now()); err != nil {
			return err
		}
	}
	r.scorer.Unban(item.Decision.SourceIP)
	r.admit.Unban(item.Decision.SourceIP)
	r.flushBanHits()
	r.bans.Unban(item.Decision.SourceIP, actor, r.clock.Now())
	return nil
}

func (r *Runtime) Close(ctx context.Context) error {
	if r.stop != nil {
		r.closeOnce.Do(func() { close(r.stop) })
		select {
		case <-r.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if r.persist != nil {
		return r.persist.Close(ctx)
	}
	return nil
}
func (r *Runtime) AgentStatus() AgentStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	status := r.agentHealth
	if r.startupError != "" {
		status.LastError = r.startupError
	}
	return status
}

func (r *Runtime) runAgentMaintenance() {
	defer close(r.done)
	agentTicker := time.NewTicker(10 * time.Second)
	defer agentTicker.Stop()
	hitTicker := time.NewTicker(time.Second)
	defer hitTicker.Stop()
	for {
		select {
		case <-r.stop:
			r.enforcementMu.Lock()
			r.flushBanHits()
			r.enforcementMu.Unlock()
			return
		case <-hitTicker.C:
			r.enforcementMu.Lock()
			flushed := r.flushBanHits()
			r.enforcementMu.Unlock()
			if flushed {
				r.publishCurrent()
			}
		case <-agentTicker.C:
			_ = r.reconcileAgent()
			r.publishCurrent()
		}
	}
}

// Caller holds enforcementMu to keep hit attribution ordered with ban changes.
func (r *Runtime) flushBanHits() bool {
	return r.recordBanHits(r.admit.takeBanHits())
}

func (r *Runtime) recordBanHits(hits map[banHitKey]banHit) bool {
	for key, hit := range hits {
		r.bans.recordBlocked(key.source, hit.last, hit.count)
		r.recordAggregate(EventAggregate{
			BucketAt: hit.first.Truncate(time.Minute), SourceIP: key.source, Transport: key.transport,
			Method: "UNKNOWN", RiskScope: ScopeSource, Reason: ReasonActiveBan,
			Action: ActionDrop, Disposition: DispositionActiveBan, Count: hit.count, FirstSeenAt: hit.first, LastSeenAt: hit.last,
		})
	}
	return len(hits) != 0
}

// Reconciliation also restores rules after a standalone firewall-agent restart.
func (r *Runtime) reconcileAgent() error {
	r.enforcementMu.Lock()
	defer r.enforcementMu.Unlock()
	if isFirewallUnsupported(r.agent) {
		status := agentStatus(r.agent)
		r.mu.Lock()
		r.agentHealth = status
		r.mu.Unlock()
		return nil
	}
	policy := r.Policy()
	decisions := firewallDecisions(policy, enforcementDecisions(policy, r.bans.List(r.clock.Now()), r.clock.Now()))
	var err error
	for _, d := range decisions {
		item, _ := r.bans.Get(d.SourceIP, r.clock.Now())
		if r.store != nil && item.AgentState != "applied" {
			if saveErr := r.store.SaveBan(context.Background(), item); saveErr != nil {
				err = saveErr
				break
			}
		}
	}
	if err == nil {
		if reconciler, ok := r.agent.(interface{ Reconcile([]BanDecision) error }); ok {
			err = reconciler.Reconcile(decisions)
		} else if r.agent != nil {
			for _, d := range decisions {
				if err = r.agent.Ban(d); err != nil {
					break
				}
			}
		} else {
			err = errors.New("agent unavailable")
		}
	}
	for _, d := range decisions {
		before, _ := r.bans.Get(d.SourceIP, r.clock.Now())
		if err == nil && before.AgentState == "applied" {
			continue
		}
		if err != nil {
			r.bans.MarkAgentFailed(d.SourceIP, err.Error())
		} else {
			r.bans.MarkApplied(d.SourceIP, r.clock.Now())
		}
		if r.store != nil {
			item, _ := r.bans.Get(d.SourceIP, r.clock.Now())
			if saveErr := r.store.SaveBan(context.Background(), item); saveErr != nil {
				r.bans.MarkAgentFailed(d.SourceIP, "persist ban: "+saveErr.Error())
				err = errors.Join(err, saveErr)
			}
		}
	}
	status := agentStatus(r.agent)
	if err != nil {
		status.LastError = err.Error()
	}
	r.mu.Lock()
	r.agentHealth = status
	r.mu.Unlock()
	return err
}

func (r *Runtime) publishCurrent() {
	r.subsMu.Lock()
	if len(r.subs) == 0 || (!r.lastPublished.IsZero() && time.Since(r.lastPublished) < time.Second) {
		r.subsMu.Unlock()
		return
	}
	r.lastPublished = time.Now()
	r.subsMu.Unlock()
	r.publish(r.Snapshot())
}
func (r *Runtime) Stream() (<-chan RuntimeSnapshot, func()) {
	ch := make(chan RuntimeSnapshot, 8)
	r.subsMu.Lock()
	r.subs[ch] = struct{}{}
	r.subsMu.Unlock()
	return ch, func() {
		r.subsMu.Lock()
		if _, ok := r.subs[ch]; ok {
			delete(r.subs, ch)
			close(ch)
		}
		r.subsMu.Unlock()
	}
}
func (r *Runtime) publish(snapshot RuntimeSnapshot) {
	r.subsMu.Lock()
	defer r.subsMu.Unlock()
	for ch := range r.subs {
		select {
		case ch <- snapshot:
		default:
		}
	}
}
func agentStatus(agent FirewallAgentClient) AgentStatus {
	if agent == nil {
		return AgentStatus{Connected: false, Capability: AgentCapabilityUnknown, LastError: "agent unavailable"}
	}
	capability := firewallAgentCapability(agent)
	if capability == AgentCapabilityUnsupported {
		return AgentStatus{Connected: false, Capability: AgentCapabilityUnsupported, LastError: ErrFirewallUnsupported.Error(), CheckedAt: time.Now()}
	}
	status := agent.Status()
	if status.Capability == "" || status.Capability == AgentCapabilityUnknown {
		status.Capability = capability
	}
	if status.Capability == "" {
		status.Capability = AgentCapabilityUnknown
	}
	return status
}

func initialAgentStatus(agent FirewallAgentClient) AgentStatus {
	status := AgentStatus{Capability: AgentCapabilityUnknown, LastError: "agent health not checked"}
	if agent == nil {
		status.LastError = "agent unavailable"
		return status
	}
	status.Capability = firewallAgentCapability(agent)
	if status.Capability == AgentCapabilityUnsupported {
		status.LastError = ErrFirewallUnsupported.Error()
	}
	return status
}

func firewallAgentCapability(agent FirewallAgentClient) AgentCapabilityState {
	if provider, ok := agent.(FirewallAgentCapabilityProvider); ok {
		switch capability := provider.Capability(); capability {
		case AgentCapabilitySupported, AgentCapabilityUnsupported:
			return capability
		}
	}
	return AgentCapabilityUnknown
}

func isFirewallUnsupported(agent FirewallAgentClient) bool {
	return firewallAgentCapability(agent) == AgentCapabilityUnsupported
}

func normalizeUnsupportedBan(item FirewallBan) (FirewallBan, bool) {
	if item.Status != BanActive && item.Status != BanAgentFailed {
		return item, false
	}
	changed := item.Status != BanActive || item.AgentState != AgentStateUnsupported || !item.FirewallAppliedAt.IsZero() || item.LastError != ErrFirewallUnsupported.Error()
	item.Status = BanActive
	item.AgentState = AgentStateUnsupported
	item.LastError = ErrFirewallUnsupported.Error()
	item.FirewallAppliedAt = time.Time{}
	return item, changed
}

func (s *BanStore) MarkUnsupported(sourceIP string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[sourceIP]
	if !ok {
		return
	}
	normalized, _ := normalizeUnsupportedBan(item)
	s.items[sourceIP] = normalized
}
