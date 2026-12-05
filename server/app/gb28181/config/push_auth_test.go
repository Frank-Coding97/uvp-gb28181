package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 推流鉴权的默认值必须是「开」：漏判会把一次升级变成「谁都能往平台推流」。
func TestPushAuthDefaultsToEnabled(t *testing.T) {
	// 配置里根本没有这个键 —— 升级前的存量配置就属于这种，必须按安全默认处理。
	require.True(t, PushAuthSettingsFrom(&playAuthMutableSource{values: map[string]interface{}{}}).Enabled)
	require.True(t, PushAuthSettingsFrom(nil).Enabled)
}

// 「键存在且为 false」是管理员显式关闭，必须尊重，不能被默认值覆盖。
func TestPushAuthHonoursExplicitDisable(t *testing.T) {
	source := &playAuthMutableSource{values: map[string]interface{}{PushAuthEnabledConfigKey: false}}
	require.False(t, PushAuthSettingsFrom(source).Enabled)
}
