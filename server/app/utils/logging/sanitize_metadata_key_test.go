package logging

import (
	"testing"

	"go.uber.org/zap"
)

// 这条锁的是「凭证元数据不许被打码」这个边界。
//
// 现场（2026-12-04 线上）：一整天 1MB 日志里 `[REDACTED]` 只出现 20 次，
// 20 次全是 `credential_source`。而它是注册鉴权日志里唯一的分叉 ——
// device = 该设备配了独立密码（要改设备端），platform = 用的是平台统一密码
// （要改平台 SIP 配置）。打码把这个答案抹掉，等于让排障只能靠猜。
//
// 判据只看尾词：`*_source/_kind/_type/_mode/_name` 这类描述性后缀放行，
// password / secret_key / api_key / token / cookie 本身照旧打码。
func TestSanitizeCredentialMetadataIsRetained(t *testing.T) {
	r, b := runtimeForTest(t, nil)
	r.Root.Named("gb28181.register").Info("注册鉴权通过",
		zap.String("event", "gb28181.register.authentication_succeeded"),
		zap.String("credential_source", "platform"),
		zap.String("credential_kind", "digest"),
		zap.String("token_type", "Bearer"),
		zap.String("secret_provider", "config"))
	rows := records(t, b)
	if len(rows) != 1 {
		t.Fatalf("rows %d", len(rows))
	}
	for key, want := range map[string]string{
		"credential_source": "platform",
		"credential_kind":   "digest",
		"token_type":        "Bearer",
		"secret_provider":   "config",
	} {
		if got := rows[0][key]; got != want {
			t.Errorf("%s 是凭证元数据，不该打码：%v", key, got)
		}
	}
}

// 反向断言：真的凭证一个都不许漏。放行名单只认尾词，不能顺手把包含关系的键也放了。
func TestSanitizeRealCredentialsStayRedacted(t *testing.T) {
	r, b := runtimeForTest(t, nil)
	r.Root.Info("guarded",
		zap.String("event", "guard.check"),
		zap.String("credential", "raw-credential"),
		zap.String("sip_password", "raw-sip-password"),
		zap.String("password_hash", "raw-hash"),
		zap.String("secret_key", "raw-secret"),
		zap.String("api_key", "raw-api-key"),
		zap.String("access_token", "raw-token"),
		zap.String("authorization", "raw-auth"),
		zap.String("cookie", "raw-cookie"))
	rows := records(t, b)
	if len(rows) != 1 {
		t.Fatalf("rows %d", len(rows))
	}
	for _, key := range []string{"credential", "sip_password", "password_hash", "secret_key", "api_key", "access_token", "authorization", "cookie"} {
		if got := rows[0][key]; got != "[REDACTED]" {
			t.Errorf("%s 是凭证本体，必须打码：%v", key, got)
		}
	}
}
