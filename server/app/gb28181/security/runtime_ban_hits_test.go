package security

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPersistentRuntimeBatchesActiveBanHits(t *testing.T) {
	ctx := context.Background()
	store := NewGormStore(newSecurityStoreTestDB(t))
	start := time.Date(2026, 11, 28, 12, 0, 59, 0, time.UTC)
	clock := &fakeClock{now: start}
	source := "198.51.100.10"
	decision := BanDecision{DecisionID: "batch-test", SourceIP: source, Permanent: true, CreatedAt: start}
	require.NoError(t, store.SaveBan(ctx, FirewallBan{Decision: decision, Status: BanActive, Origin: "auto"}))
	r, err := NewPersistentRuntime(ctx, store, clock, NewUnsupportedFirewallClient(), nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, r.Close(ctx)) }()

	func() {
		r.enforcementMu.Lock()
		defer r.enforcementMu.Unlock()
		for i := 0; i < 1000; i++ {
			out, err := r.Admission().Filter(readProps(), []byte("REGISTER sip:x SIP/2.0\r\n\r\n"))
			require.NoError(t, err)
			require.Empty(t, out)
		}
		clock.now = start.Add(time.Second)
		require.True(t, r.Admission().RejectBannedSource(readProps()))
		tcp := readProps()
		tcp.Transport = "tcp"
		require.True(t, r.Admission().RejectBannedSource(tcp))
		require.Empty(t, r.Events(), "hits must stay at ingress until flushed")
	}()

	require.EqualValues(t, 1002, r.Admission().Dropped())
	require.NoError(t, r.Close(ctx))

	items, err := store.RecentEvents(ctx, 10)
	require.NoError(t, err)
	require.Len(t, items, 3)
	counts := map[string]int64{}
	for _, item := range items {
		require.Equal(t, ReasonActiveBan, item.Reason)
		require.Equal(t, source, item.SourceIP)
		require.Equal(t, "UNKNOWN", item.Method)
		require.Equal(t, item.LastSeenAt.Truncate(time.Minute), item.BucketAt)
		counts[item.Transport] += item.Count
	}
	require.Equal(t, map[string]int64{"UDP": 1001, "TCP": 1}, counts)
	require.EqualValues(t, 1002, r.Bans()[0].BlockedCountAfterBan)
	require.Equal(t, clock.now, r.Bans()[0].LastBlockedAt)
}

func BenchmarkActiveBanIngress(b *testing.B) {
	for _, name := range []string{"per_hit", "batched"} {
		b.Run(name, func(b *testing.B) {
			clock := &fakeClock{now: time.Now()}
			r := NewRuntime(DefaultPolicyWithMode(ModeApplication), clock, nil, nil)
			require.NoError(b, r.admit.Ban("198.51.100.10", time.Time{}))
			if name == "batched" {
				r.admit.banHits = make(map[banHitKey]banHit)
			}
			props := readProps()
			b.ReportAllocs()
			for b.Loop() {
				r.admit.RejectBannedSource(props)
			}
		})
	}
}

func TestPersistentRuntimeCleansUpHitCountsOnUnbanAndFlushesNewHits(t *testing.T) {
	ctx := context.Background()
	store := NewGormStore(newSecurityStoreTestDB(t))
	policy := unsupportedBanPolicy()
	policy.Mode = ModeApplication
	require.NoError(t, store.SavePolicy(ctx, policy, "operator"))
	r, err := NewPersistentRuntime(ctx, store, nil, NewUnsupportedFirewallClient(), nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, r.Close(ctx)) }()

	const source = "198.51.100.10"
	trigger := Event{SourceIP: source, Transport: "TCP", Reason: ReasonUnknownMethod}
	require.NoError(t, r.Record(trigger))
	initial := r.Bans()[0].Decision.DecisionID
	for i := range 5 {
		require.True(t, r.Admission().RejectBannedSource(readProps()), "hit %d", i)
	}
	require.NoError(t, r.Unban(initial, "operator"))
	require.Equal(t, BanUnbanned, r.Bans()[0].Status)
	require.EqualValues(t, 5, r.Bans()[0].BlockedCountAfterBan)
	require.False(t, r.Admission().RejectBannedSource(readProps()))

	require.NoError(t, r.Record(trigger))
	require.NotEqual(t, initial, r.Bans()[0].Decision.DecisionID)
	require.True(t, r.Admission().RejectBannedSource(readProps()))
	require.Eventually(t, func() bool {
		return r.Bans()[0].BlockedCountAfterBan == 1
	}, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, r.Close(ctx))

	items, err := store.RecentEvents(ctx, 10)
	require.NoError(t, err)
	var count int64
	for _, item := range items {
		if item.Reason == ReasonActiveBan {
			count += item.Count
		}
	}
	require.EqualValues(t, 6, count)
}
