package security

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStandaloneNginxWorkerCanReachFrontend 锁住绿色包的「页面 403」阶段 1 自检。
//
// ⛔⛔ 背景（2026-12-04 客户现场，Ubuntu 24）：包解压在 /root/work/uvp/... 下，
// 而 /root 默认 drwx------、nginx 的 worker 是 nobody:nogroup ⇒ 连路径都穿不过，
// 浏览器打开只有 403 白页，而 status 全绿（它只验「进程在跑 + 端口在听」）。
// 修法 = 阶段 1 以 worker 身份试读首页，能修的就地放开"我们自己的"那几层 o+x。
//
// 这里只锁**契约**（哪几件事必须发生），不锁实现细节文本。
func TestStandaloneNginxWorkerCanReachFrontend(t *testing.T) {
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(current), "../../../.."))
	data, err := os.ReadFile(filepath.Join(repoRoot, "deploy/standalone/uvp-gb28181-ctl.sh"))
	require.NoError(t, err)
	ctl := string(data)

	// ① 检查必须存在，且真的挂在阶段 1（端口预检/目录信任那一批之后）。
	require.Contains(t, ctl, "ensure_nginx_can_serve() {")
	require.Contains(t, ctl, "\n    ensure_nginx_can_serve\n",
		"必须在阶段 1 调用：否则客户要等到最后才看见 403 白页")

	// ② 判据必须是「以 worker 身份去读」，不能只看文件权限位
	//    —— 本用例的根因（/root 700）在文件权限位上是完全看不出来的。
	require.Contains(t, ctl, "setpriv --reuid=")
	require.Contains(t, ctl, "nginx_worker_run test -r")

	// ③ 只放开穿越位（x），且只对 root 属主的目录动手：
	//    安装根落在 /home/<某人> 下时，改别人家目录的权限比"装不上"严重得多。
	require.Contains(t, ctl, `chmod o+x "$layer"`)
	require.Contains(t, ctl, `[ "$owner" = "0" ] || break`)

	// ④ 「产物缺失」和「权限不足」必须分开报 —— 两者在浏览器里都是 403，
	//    混在一起报会让现场排错方向完全跑偏。
	require.Contains(t, ctl, "前端静态文件不存在")

	// ⑤ SELinux=Enforcing 时 chmod 解决不了，必须给出文件标签的修法。
	require.Contains(t, ctl, "chcon -R -t httpd_sys_content_t")

	// ⑥ 反向断言：不许图省事一把梭（放开目录浏览 / 递归给读写执行）。
	//    ⚠️ 不能断言 "chmod 777"：注释里有"客户可能把 /opt 下 chmod 777"这句
	//    （讲升级助手为什么拒绝运行），那是说明文字不是命令，会误判。
	require.NotContains(t, ctl, "chmod -R o+rwX")
	require.NotContains(t, ctl, "chmod o+rwx")
	require.NotContains(t, ctl, "\nchmod -R 777")
}
