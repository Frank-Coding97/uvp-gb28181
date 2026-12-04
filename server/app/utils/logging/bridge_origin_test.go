package logging

import (
	"log"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// 桥接行必须说清「是谁在说话」。
//
// 没有它，现场只会看到一句 third-party log message omitted —— 知道有第三方
// 打过日志，但不知道是哪个库，也就无从判断该不该给这个库单独放开正文。
func TestBridgeOriginPointsAtTheCaller(t *testing.T) {
	r, sink := runtimeForTest(t, nil)
	legacy := log.New(StandardWriter(r.Root), "", 0)
	legacy.Print("third-party body") // ← 这一行就是期望的 origin
	slog.New(NewSlogHandler(r.Root.Named("sipgo"))).Info("slog body")
	rows := records(t, sink)
	if len(rows) != 2 {
		t.Fatalf("bridge rows: %d", len(rows))
	}
	for _, row := range rows {
		origin, _ := row["origin"].(string)
		// ⛔ 绝不能是 bridge.go：那说明栈帧没跳过桥接层，等于没定位。
		if !strings.HasPrefix(origin, "bridge_origin_test.go:") {
			t.Fatalf("origin should be the caller, got %q in %v", origin, row)
		}
	}
}

// 同一个调用点连续刷，只应留下第一条。
func TestBridgeThrottlesRepeatedOrigin(t *testing.T) {
	r, sink := runtimeForTest(t, nil)
	legacy := log.New(StandardWriter(r.Root), "", 0)
	for i := 0; i < 5; i++ {
		legacy.Print("hostile body")
	}
	rows := records(t, sink)
	if len(rows) != 1 {
		t.Fatalf("同一 origin 的重复必须被压掉，实际 %d 行", len(rows))
	}
	if rows[0]["text_omitted"] != true || rows[0]["event"] != "legacy.log" {
		t.Fatalf("placeholder metadata lost: %v", rows[0])
	}
}

func TestBridgeLimiterEmitsSuppressedCountAfterWindow(t *testing.T) {
	limiter := newBridgeLimiter()
	now := time.Unix(1_800_000_000, 0)
	if admitted, suppressed := limiter.admit("sipgo.Trace", now); !admitted || suppressed != 0 {
		t.Fatalf("首次就该落盘: admitted=%v suppressed=%d", admitted, suppressed)
	}
	for i := 0; i < 7; i++ {
		if admitted, _ := limiter.admit("sipgo.Trace", now.Add(time.Duration(i+1)*time.Second)); admitted {
			t.Fatal("窗口内的重复不该落盘")
		}
	}
	admitted, suppressed := limiter.admit("sipgo.Trace", now.Add(time.Minute))
	if !admitted || suppressed != 7 {
		t.Fatalf("窗口到期应汇总一条并带上被压掉的条数: admitted=%v suppressed=%d", admitted, suppressed)
	}
	// 不同 origin 各算各的，别被彼此的窗口连坐。
	if admitted, _ := limiter.admit("webrtc.Read", now.Add(time.Minute)); !admitted {
		t.Fatal("新 origin 应立刻落盘")
	}
}

func TestBridgeLimiterAlwaysAdmitsWithoutState(t *testing.T) {
	// nil 判断留着：构造方可能传进一个未初始化的 limiter（例如测试桩）。
	var limiter *bridgeLimiter
	if admitted, suppressed := limiter.admit("any", time.Now()); !admitted || suppressed != 0 {
		t.Fatal("nil limiter 必须放行，不能静默丢日志")
	}
}
