package logging

import (
	"context"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"io"
	"log"
	"log/slog"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 第三方日志（标准库 log / log/slog）只记「有人说过话」，正文一律不进日志。
//
// ⛔ 为什么正文不能放开：这些字符串来自任意依赖，格式我们事先无法枚举
// （不是 key=value，可能是一整段 HTML、一条带签名的 URL）。放开等于把
// 「凭证不出现在日志里」这条保证交给第三方自觉 —— 而且事后也扫不出来。
// 代价是丢信息，所以下面补了两件事，让「丢了」这件事至少是可见、可定位、
// 可控的：
//  1. origin：记下第一个不属于本包的调用帧（哪个库、哪个文件第几行）；
//  2. 限速：同一 origin 首次立刻记一条，之后每分钟汇总一条并带
//     suppressed_count —— 否则某个库在每个请求里 Print 一句，
//     这些空壳行会把日志和实时流刷满（和 casbin 权限流水是同一个病）。
const (
	bridgeWindowInterval = time.Minute
	bridgeWindowLimit    = 256
)

// bridgeLimiter 按 origin 限速。零值不可用，必须经 newBridgeLimiter 创建。
type bridgeLimiter struct {
	mu      sync.Mutex
	windows map[string]*bridgeWindow
}

type bridgeWindow struct {
	emitted    time.Time
	suppressed int
}

func newBridgeLimiter() *bridgeLimiter {
	return &bridgeLimiter{windows: make(map[string]*bridgeWindow)}
}

// admit 决定这一条要不要落成一行日志，并返回自上次落盘以来被压掉的条数。
func (l *bridgeLimiter) admit(origin string, now time.Time) (bool, int) {
	if l == nil {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	window, ok := l.windows[origin]
	if !ok {
		if len(l.windows) >= bridgeWindowLimit {
			// 超过上限说明遇到极端情况（256 个不同调用点）。此时宁可多记也不要
			// 静默丢：静默丢正是这一整套改动要消灭的东西。
			return true, 0
		}
		l.windows[origin] = &bridgeWindow{emitted: now}
		return true, 0
	}
	if now.Sub(window.emitted) >= bridgeWindowInterval {
		suppressed := window.suppressed
		window.suppressed = 0
		window.emitted = now
		return true, suppressed
	}
	window.suppressed++
	return false, 0
}

// thirdPartyOrigin 返回第一个「真正说话的人」的调用帧，形如 sipgo/server.go:372。
//
// ⛔ 只跳过桥接自身与标准库日志包的栈帧，**不按包路径过滤**：本包自己的单测
// 与被桥接的代码在同一棵树里，按包名筛会把真实调用方一起筛掉
// （踩过：origin 变成 testing.go:xxx，等于没答案）。
func thirdPartyOrigin(skip int) string {
	pcs := make([]uintptr, 24)
	n := runtime.Callers(skip, pcs)
	if n == 0 {
		return ""
	}
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		if frame.Function != "" && !bridgeInternalFrame(frame.Function) {
			if frame.File == "" {
				return ""
			}
			return filepath.Base(frame.File) + ":" + strconv.Itoa(frame.Line)
		}
		if !more {
			return ""
		}
	}
}

func bridgeInternalFrame(function string) bool {
	// ⛔ 不能用 strings.Contains(fn, "log.")：那样会把 zlog. / naglog. 这类
	//    第三方包也判成本包，答案就永远定位不到真正的调用方。
	switch {
	case strings.HasPrefix(function, "log."), strings.HasPrefix(function, "log/slog."):
		return true
	case strings.HasPrefix(function, "runtime."):
		return true
	}
	for _, suffix := range []string{
		"app/utils/logging.thirdPartyOrigin",
		"app/utils/logging.(*standardWriter).Write",
		"app/utils/logging.(*slogHandler).Handle",
	} {
		if strings.HasSuffix(function, suffix) {
			return true
		}
	}
	return false
}

type standardWriter struct {
	logger  *zap.Logger
	limiter *bridgeLimiter
}

func StandardWriter(logger *zap.Logger) io.Writer {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &standardWriter{logger: logger, limiter: newBridgeLimiter()}
}

func (w *standardWriter) Write(p []byte) (int, error) {
	origin := thirdPartyOrigin(2)
	if admitted, suppressed := w.limiter.admit(origin, time.Now()); admitted {
		fields := []zap.Field{zap.String("event", "legacy.log"), zap.String("source", "stdlib"), zap.Bool("text_omitted", true)}
		if origin != "" {
			fields = append(fields, zap.String("origin", origin))
		}
		if suppressed > 0 {
			fields = append(fields, zap.Int("suppressed_count", suppressed))
		}
		w.logger.Info("third-party log message omitted", fields...)
	}
	return len(p), nil
}

// InstallStandardBridge is one-way. It does not replace slog.Default, so the
// standard library cannot build a log -> slog -> log recursion.
func InstallStandardBridge(logger *zap.Logger) func() {
	out, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	log.SetOutput(StandardWriter(logger))
	log.SetFlags(0)
	log.SetPrefix("")
	return func() { log.SetOutput(out); log.SetFlags(flags); log.SetPrefix(prefix) }
}

type slogHandler struct {
	logger  *zap.Logger
	group   string
	limiter *bridgeLimiter
}

func NewSlogHandler(logger *zap.Logger) slog.Handler {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &slogHandler{logger: logger, limiter: newBridgeLimiter()}
}
func (h *slogHandler) Enabled(_ context.Context, l slog.Level) bool {
	return h.logger.Core().Enabled(slogLevel(l))
}
func slogLevel(l slog.Level) zapcore.Level {
	switch {
	case l >= slog.LevelError:
		return zapcore.ErrorLevel
	case l >= slog.LevelWarn:
		return zapcore.WarnLevel
	case l >= slog.LevelInfo:
		return zapcore.InfoLevel
	default:
		return zapcore.DebugLevel
	}
}
func (h *slogHandler) Handle(_ context.Context, r slog.Record) error {
	origin := slogOrigin(r.PC)
	admitted, suppressed := h.limiter.admit(origin, time.Now())
	if !admitted {
		return nil
	}
	fields := make([]zap.Field, 0, min(r.NumAttrs()+4, maxFields))
	fields = append(fields, zap.String("event", "legacy.log"), zap.String("source", "slog"), zap.Bool("text_omitted", true))
	if origin != "" {
		fields = append(fields, zap.String("origin", origin))
	}
	if suppressed > 0 {
		fields = append(fields, zap.Int("suppressed_count", suppressed))
	}
	r.Attrs(func(a slog.Attr) bool { fields = appendSlogAttr(fields, h.group, a, 0); return len(fields) < maxFields })
	h.logger.Log(slogLevel(r.Level), "third-party log message omitted", fields...)
	return nil
}

// slogOrigin 把 Record.PC 翻译成「哪个文件第几行说的」。
func slogOrigin(pc uintptr) string {
	if pc == 0 {
		return ""
	}
	frame, _ := runtime.CallersFrames([]uintptr{pc}).Next()
	if frame.File == "" {
		return ""
	}
	return filepath.Base(frame.File) + ":" + strconv.Itoa(frame.Line)
}

func (h *slogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	fields := make([]zap.Field, 0, min(len(attrs), maxFields))
	for _, a := range attrs {
		fields = appendSlogAttr(fields, h.group, a, 0)
		if len(fields) >= maxFields {
			break
		}
	}
	return &slogHandler{logger: h.logger.With(fields...), group: h.group, limiter: h.limiter}
}
func (h *slogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	name, _ = clipJSON(name, 64)
	group, _ := clipJSON(strings.TrimPrefix(h.group+"."+name, "."), 128)
	return &slogHandler{logger: h.logger, group: group, limiter: h.limiter}
}
func appendSlogAttr(fields []zap.Field, group string, a slog.Attr, depth int) []zap.Field {
	if len(fields) >= maxFields || depth >= 4 {
		return fields
	}
	key := a.Key
	if group != "" {
		key = group + "." + key
	}
	switch a.Value.Kind() {
	case slog.KindLogValuer:
		fields = append(fields, zap.Reflect(key, a.Value.Any()))
	case slog.KindGroup:
		for _, child := range a.Value.Group() {
			fields = appendSlogAttr(fields, key, child, depth+1)
		}
	case slog.KindString:
		fields = append(fields, zap.String(key, a.Value.String()))
	case slog.KindBool:
		fields = append(fields, zap.Bool(key, a.Value.Bool()))
	case slog.KindInt64:
		fields = append(fields, zap.Int64(key, a.Value.Int64()))
	case slog.KindUint64:
		fields = append(fields, zap.Uint64(key, a.Value.Uint64()))
	case slog.KindFloat64:
		fields = append(fields, zap.Float64(key, a.Value.Float64()))
	case slog.KindDuration:
		fields = append(fields, zap.Duration(key, a.Value.Duration()))
	case slog.KindTime:
		fields = append(fields, zap.Time(key, a.Value.Time()))
	default:
		// Do not call Value.Resolve: arbitrary LogValuers may expose credentials.
		value := a.Value.Any()
		if err, ok := value.(error); ok {
			fields = append(fields, zap.NamedError(key, err))
		} else {
			fields = append(fields, zap.Reflect(key, value))
		}
	}
	return fields
}
