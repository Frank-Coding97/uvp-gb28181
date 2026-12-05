package dashboard

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// 前端注册表文件相对于本包目录的位置（go test 的 cwd 就是包目录）。
const frontendRegistryPath = "../../../../web/src/views/home/dashboardRegistry.ts"

type registryEntry struct {
	X, Y       int
	Width      int
	Height     int
	Visible    bool
	MinW, MaxW int
	MinH, MaxH int
}

var frontendWidgetPattern = regexp.MustCompile(
	`widget\(\s*"([a-z0-9-]+)",\s*(\d+),\s*(\d+),\s*(\d+),\s*(\d+),\s*(true|false),\s*(\d+),\s*(\d+),\s*(\d+),\s*(\d+)\s*\)`,
)

// TestWidgetRegistryMatchesFrontend 是跨端契约守卫：后端的 widgetDefinitions 必须与前端
// DASHBOARD_WIDGET_REGISTRY 在「组件集合 / 默认几何 / 可缩放范围 / 默认是否可见」上逐项一致，
// 并且 CurrentSchemaVersion 必须等于前端 DASHBOARD_SCHEMA_VERSION。
//
// 守的就是 2026-09-02 b837f81f 那次事故：前端把版本从 7 提到 8、顺手改了右侧三张卡的尺寸，
// 后端没跟 ⇒ 前端保存布局一律被 NormalizeLayout 判成
// "unsupported dashboard schema version 8"，用户点保存必定 400，而且前后端默认布局也分叉了。
//
// 前端源码不在当前工作树时（例如只带 server 目录的构建包）跳过，不当成失败。
func TestWidgetRegistryMatchesFrontend(t *testing.T) {
	source, err := os.ReadFile(frontendRegistryPath)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skipf("前端源码不存在，跳过跨端契约校验: %s", frontendRegistryPath)
	}
	require.NoError(t, err)
	text := string(source)

	version := regexp.MustCompile(`DASHBOARD_SCHEMA_VERSION\s*=\s*(\d+)`).FindStringSubmatch(text)
	require.NotNil(t, version, "前端 dashboardRegistry.ts 里没找到 DASHBOARD_SCHEMA_VERSION")
	require.Equal(t, strconv.Itoa(CurrentSchemaVersion), version[1],
		"前端 DASHBOARD_SCHEMA_VERSION 与后端 CurrentSchemaVersion 不一致：用户保存布局会被判成不支持的版本")

	matches := frontendWidgetPattern.FindAllStringSubmatch(text, -1)
	require.NotEmpty(t, matches, "前端 dashboardRegistry.ts 里没解析到任何 widget(...) 定义")

	frontend := make(map[string]registryEntry, len(matches))
	for _, match := range matches {
		entry := registryEntry{
			X:       atoi(t, match[2]),
			Y:       atoi(t, match[3]),
			Width:   atoi(t, match[4]),
			Height:  atoi(t, match[5]),
			Visible: match[6] == "true",
			MinW:    atoi(t, match[7]),
			MaxW:    atoi(t, match[8]),
			MinH:    atoi(t, match[9]),
			MaxH:    atoi(t, match[10]),
		}
		require.NotContains(t, frontend, match[1], "前端重复声明了组件 %q", match[1])
		frontend[match[1]] = entry
	}

	backend := make(map[string]registryEntry, len(widgetDefinitions))
	for _, definition := range widgetDefinitions {
		backend[definition.ID] = registryEntry{
			X:       definition.Base.X,
			Y:       definition.Base.Y,
			Width:   definition.Base.W,
			Height:  definition.Base.H,
			Visible: definition.Base.Visible,
			MinW:    definition.MinW,
			MaxW:    definition.MaxW,
			MinH:    definition.MinH,
			MaxH:    definition.MaxH,
		}
	}

	require.Len(t, backend, len(frontend), "前后端组件数量不一致")
	require.Equal(t, backend, frontend, "前后端组件默认布局不一致")
}

func atoi(t *testing.T, value string) int {
	t.Helper()
	parsed, err := strconv.Atoi(value)
	require.NoError(t, err)
	return parsed
}
