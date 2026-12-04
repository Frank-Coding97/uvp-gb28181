#!/usr/bin/env bash
# UVP 绿色安装包 —— 启停脚本（start / stop / status / restart）
#
# 设计目标：目标机**零预装**。不需要 Docker、nginx、MySQL、Redis，
# 只要一个 x86_64 或 aarch64（ARM64）的 Linux + 可执行权限。
#
# ⛔⛔ 三条铁律（都是踩过的坑）：
#   1. **必须 cd 到安装目录再执行**。后端用相对路径找 config.yml、
#      version.json、SQLite 数据目录；cwd 不对就是「起了但页面打不开」。
#   2. **Redis 与后端有先后依赖**。Redis 没起来，后端启动阶段连缓存就失败。
#      但也别用固定 sleep 等—— 用「轮询 ping 通」代替，否则慢机器上必然踩空。
#   3. **启动失败要能自检**。光打一行 "start failed" 没人会知道是哪一步挂了。

set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

# 稳定入口位于安装根；升级后 current 指向 releases/<task_id>，程序和随包
# 依赖从活动版本读取，config/data/logs/run 仍固定在安装根，避免切版本丢数据。
ACTIVE_ROOT="$ROOT"
if [ -L "$ROOT/current" ]; then
  ACTIVE_ROOT="$(readlink -f "$ROOT/current" 2>/dev/null || true)"
  if [ -z "$ACTIVE_ROOT" ]; then
    printf '[uvp-gb28181][ERROR] current 版本指针不可解析\n' >&2
    exit 1
  fi
fi

# ------------------------------------------------------------ 输出样式 ----
#
# ⛔⛔ 颜色只在**交互终端**下开。输出被重定向到文件、经管道、或进 systemd journal
#   时一律不加转义序列 —— 否则日志里混进 \033[..m，grep/比对/贴给客户看全是噪声。
#   想显式关掉（比如录屏、或终端配色奇怪）：NO_COLOR=1 启动即可（见 no-color.org）。
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_TAG=$'\033[36m'   # [uvp-gb28181] 标签：青色
  C_OK=$'\033[32m'    # 成功标记：绿色
  C_ERR=$'\033[31m'   # 错误标记：红色
  C_HL=$'\033[1;32m'  # 收尾的访问地址：加粗亮绿（整个安装过程只此一处这么打）
  C_RST=$'\033[0m'
else
  C_TAG=''; C_OK=''; C_ERR=''; C_HL=''; C_RST=''
fi

log()  { printf '%s[uvp-gb28181]%s %s\n' "$C_TAG" "$C_RST" "$*"; }
fail() { printf '%s[uvp-gb28181][ERROR]%s %s\n' "$C_ERR" "$C_RST" "$*" >&2; exit 1; }

# ⭐ 三级缩进约定（改标签宽度要同步改 deploy/standalone-windows 的 ps1
#   与 server/cmd/uvp-setup 的 indent 常量，三个平台的输出才对得上）：
#   [uvp-gb28181] xxx   —— 阶段/事件行（由 log 输出）
#   IND ✓ xxx           —— 该阶段的**结果**行
#   IND · xxx           —— 结果之下的补充明细（不抢眼，长行让它自然折行）
# ⛔⛔ IND 必须**正好等于标签宽度**「[uvp-gb28181] 」= 14 格：结果行要落在阶段
#   文字的正下方，否则一路错位，比不缩进还乱（原来标签是 "[uvp] "，6 格）。
#   这么分是因为原来的输出里有的行有前缀、有的没有，读者无法判断哪一行是
#   "步骤"哪一行是"结论"，扫一眼全是等价的碎句子。
IND='              '
det()  { printf '%s%s\n' "$IND" "$*"; }
ok()   { printf '%s%s✓%s %s\n' "$IND" "$C_OK" "$C_RST" "$*"; }

# ⛔ 本脚本从 2026-10-19 起**不再内嵌任何 Python**：建库、端口同步、secret 对齐、
#   读配置、重置口令全部由包内 `bin/uvp-setup`（纯 Go、静态链接）完成。
#   原因：客户那台 CentOS 7 只带 python2.7，装 Python3 要装一堆依赖 ——
#   而"解压即用"是这个包唯一的卖点。
# ⛔ 也别再把这类逻辑写回 shell 的 heredoc：Python 有"整段一次性编译"的坑
#   （一句语法不认识 ⇒ 一行都不执行、报错行还指向那句语法），
#   而 Go 二进制没有解释器版本这一层，编译期就能发现问题。

# ------------------------------------------------------ 横幅 / 收尾汇总 ----

# print_banner 打印启动横幅（版本号从 version.json 取，取不到就不显示）。
# ⛔ 刻意**不画「左右都封口的方框」**：中文是双宽字符，bash 里没有 wcwidth，
#   任何"左边框 + 右边框"的框子在换字体/换终端后都会歪（右边线对不齐）。
#   用上下两条等长横线做边界，中间行不做右对齐 —— 怎么换都不会歪。
print_banner() {
  local ver="" title
  if [ -f "$ACTIVE_ROOT/version.json" ]; then
    ver="$(grep -m1 '"version"' "$ACTIVE_ROOT/version.json" 2>/dev/null | cut -d'"' -f4 || true)"
  fi
  title="UVP-GB28181  统一视频接入平台"
  if [ -n "$ver" ]; then title="$title  版本号 v$ver"; fi
  printf '\n%s============================================================%s\n' "$C_TAG" "$C_RST"
  printf '%s  %s%s\n' "$C_TAG" "$title" "$C_RST"
  printf '%s============================================================%s\n\n' "$C_TAG" "$C_RST"
  return 0
}

# append_log_boundary <path> <tag>
#
# ⛔⛔ 所有「把常驻进程 stdout 写进日志文件」的地方都必须用追加（>>）+ 这一行边界，
#   不能再写单箭头 `>`。单箭头在**每次启动时把历史整个截断**：现场重启一次，
#   上一次为什么起不来就永久查不到了。实测：11:18 的 SIP 保存失败，11:22 重启后
#   从 backend.log 彻底消失（只有应用自己的 app/*.log 里还剩一份，没人知道去那看）。
#   客户的原话是「出了问题日志里根本没有记录」，其中有一半就是这么丢的。
# 超过 20MB 先滚动一份 .1：这些文件是进程 stdout 的副本，不像 app/*.log 有轮转。
append_log_boundary() {
  local path="${1:-}" tag="${2:-启动}" size
  [ -n "$path" ] || return 0
  if [ -f "$path" ]; then
    size="$(wc -c <"$path" 2>/dev/null | tr -d ' ' || echo 0)"
    case "$size" in
      '' | *[!0-9]*) size=0 ;;
    esac
    if [ "${size}" -gt 20971520 ]; then
      mv -f "$path" "${path}.1" 2>/dev/null || true
    fi
  fi
  printf '\n===== %s %s =====\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$tag" >>"$path" 2>/dev/null || true
}

# detect_lan_ip 取本机**对外物理网卡**的 IPv4，用于给出"别的电脑能访问"的地址。
#
# ⛔ 不用 `hostname -I | awk '{print $1}'`：它会把 docker0 / virbr0 排在前面
#   （172.17.0.1 之类），用户照着**虚拟网卡**的地址是打不开的 —— 而且这个坑
#   在装了 Docker 的机器上几乎必然踩到。
# ⭐ 首选 `ip route get`：它问内核"去 1.1.1.1 走哪张网卡"，答的就是默认路由网卡，
#   虚拟网桥/容器网卡没有默认路由 ⇒ 天然被排除。
#   ⚠️ 但装了 VPN/隧道时默认路由**会**落到 tun/wg 上，所以还要再看一眼接口名，
#      是虚拟的就丢弃、改走枚举。
# 兜底：枚举 scope global 的地址并按接口名排除虚拟设备；再不行用 hostname -I。
# 全都取不到就返回空串（调用方据此降级成只显示 127.0.0.1，不编地址）。
detect_lan_ip() {
  local ip="" dev="" line
  if command -v ip >/dev/null 2>&1; then
    line="$(ip route get 1.1.1.1 2>/dev/null | head -1 || true)"
    dev="$(printf '%s' "$line" | awk '{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}')"
    ip="$(printf '%s' "$line"  | awk '{for(i=1;i<=NF;i++) if($i=="src"){print $(i+1); exit}}')"
    case "$dev" in
      docker*|br-*|virbr*|veth*|tun*|tap*|zt*|wg*|kube*|flannel*|dummy*) ip="" ;;
    esac
    if [ -z "$ip" ]; then
      ip="$(ip -4 -o addr show scope global 2>/dev/null \
            | awk '{print $2, $4}' \
            | awk '$1 !~ /^(docker|br-|virbr|veth|tun|tap|zt|wg|kube|flannel|dummy|lo)/ {print $2; exit}' \
            | cut -d/ -f1 || true)"
    fi
  fi
  if [ -z "$ip" ] && command -v hostname >/dev/null 2>&1; then
    # ⛔ hostname -I 会把 docker0(172.17.x) 排在**最前面** ⇒ 直接取第一个会拿到
    #   容器网段地址（用户照它访问必然打不开）。这里**优先挑 192.168./10. 这类
    #   常见内网地址**，实在没有才退回"第一个非 127"。
    #   之所以敢这么挑：能走到这一步说明机器上连 `ip` 命令都没有（极罕见），
    #   没法再按接口名精确排除虚拟网卡，只能靠地址段兜。
    ip="$(hostname -I 2>/dev/null | tr ' ' '\n' \
          | awk '/^192\.168\./ || /^10\./ {print; exit}' || true)"
    if [ -z "$ip" ]; then
      ip="$(hostname -I 2>/dev/null | tr ' ' '\n' \
            | awk '/^[0-9]+\.[0-9]/ && !/^127\./ {print; exit}' || true)"
    fi
  fi
  printf '%s' "$ip"
}

# _firewall_hint 按本机装了哪个防火墙工具，给一条**可直接粘贴**的放行命令。
# 都没装 / 认不出来就返回空串（调用方据此不打这一段，不猜）。
_firewall_hint() {
  local from="$1" to="$2"
  if command -v ufw >/dev/null 2>&1; then
    printf 'sudo ufw allow %s:%s/tcp && sudo ufw allow %s:%s/udp' "$from" "$to" "$from" "$to"
  elif command -v firewall-cmd >/dev/null 2>&1; then
    printf 'sudo firewall-cmd --permanent --add-port=%s-%s/tcp --add-port=%s-%s/udp && sudo firewall-cmd --reload' \
           "$from" "$to" "$from" "$to"
  elif command -v iptables >/dev/null 2>&1; then
    printf 'sudo iptables -I INPUT -p tcp --dport %s:%s -j ACCEPT && sudo iptables -I INPUT -p udp --dport %s:%s -j ACCEPT' \
           "$from" "$to" "$from" "$to"
  fi
  return 0
}

# port_range_bounds 输出「需要放行端口的最小值 最大值」。
#
# ⛔⛔ 为什么不能像以前那样「段首取两个 nginx 口的较小值、段尾取 RTP 段尾」：
#   那是**基于默认规划段连续**的假设。客户把 nginx/后端改到 52000 段、ZLM 留在
#   51000 段（或反过来）时，算出来就是 `52000-51064` 这种**倒挂区间**，
#   提示和 `--dport 52000:51064` 全是错的，客户照着放行 ⇒ 媒体端口一个都没开。
#   ⇒ 改成遍历全部对外端口的真实值取 min/max。端口不再连续时，范围里会带上
#   中间没用到的端口（多放行几个不影响安全边界，总比漏掉媒体端口强）。
port_range_bounds() {
  local min=65535 max=0 p
  for p in "$NGINX_HTTP_PORT" "$NGINX_HTTPS_PORT" "$HTTP_PORT" "$SIP_PORT" \
           "$ZLM_HTTP_PORT" "$ZLM_SSL_PORT" "$ZLM_RTSP_PORT" "$ZLM_RTMP_PORT" \
           "$ZLM_RTC_PORT" "$ZLM_SIGNALING_PORT" "$ZLM_SIGNALING_SSL_PORT" \
           "$ZLM_SRT_PORT" "$ZLM_ONVIF_PORT" "$ZLM_ICE_PORT" \
           "${ZLM_RTP_RANGE%-*}" "${ZLM_RTP_RANGE#*-}"; do
    if [ "$p" -lt "$min" ]; then min="$p"; fi
    if [ "$p" -gt "$max" ]; then max="$p"; fi
  done
  printf '%s %s' "$min" "$max"
}

# print_port_plan 打印**按用途分类**的端口规划 + 防火墙放行提示。
#
# ⛔ 之前端口信息散在三处（预检一行、ZLM ini 同步一坨"我改了哪 12 个键"、
#   config.yml 写入一行），而且讲的都是"我做了什么"，用户真正要知道的是
#   "现在开了哪些口、要不要在防火墙上放行"。⇒ 这里给一次**只读快照**，
#   以"是否需要对局域网开放"分类，最后附放行命令。
print_port_plan() {
  local fw="" fw_from fw_to bounds
  bounds="$(port_range_bounds)"
  fw_from="${bounds% *}"
  fw_to="${bounds#* }"
  # 国标信令端口由**引导页**录入（存 gb_sip_config 表），本脚本无从得知；
  # 这里按规划段末尾的默认位（SIP_PORT = RTP 段尾 + 1）给提示，放行命令也带上。
  local sip_hint="$SIP_PORT"

  printf '%s[uvp-gb28181]%s 端口规划（放行范围 %s-%s）\n' "$C_TAG" "$C_RST" "$fw_from" "$fw_to"
  ok "需要对局域网开放"
  if [ "$NGINX_HTTPS_ENABLED" = "1" ]; then
    det "  · 管理页面   ${NGINX_HTTPS_PORT}/tcp（HTTPS） · ${NGINX_HTTP_PORT}/tcp（HTTP 自动跳转）"
  else
    det "  · 管理页面   ${NGINX_HTTP_PORT}/tcp（HTTP；HTTPS 已关闭）"
  fi
  det "  · 后端接口   ${HTTP_PORT}/tcp（API + 设备/App 接入地址）"
  det "  · 国标信令   ${sip_hint}/udp（默认值；实际端口以引导页录入为准）"
  det "  · 媒体服务   ${ZLM_HTTP_PORT}/tcp · ${ZLM_RTSP_PORT}/tcp · ${ZLM_RTMP_PORT}/tcp · ${ZLM_SSL_PORT}/tcp"
  det "  · WebRTC     ${ZLM_RTC_PORT}/tcp · ${ZLM_SIGNALING_PORT}/tcp · ${ZLM_SIGNALING_SSL_PORT}/tcp"
  det "  · 其它媒体   ${ZLM_SRT_PORT}/udp（SRT） · ${ZLM_ONVIF_PORT}/tcp（ONVIF） · ${ZLM_ICE_PORT}/udp（STUN）"
  det "  · 媒体收流   ${ZLM_RTP_RANGE} UDP+TCP（成对占用）"
  ok "仅本机，无需放行"
  if [ "${REDIS_MODE:-bundled}" = external ]; then
    det "  · Redis      外接实例（连接信息见 config/config.yml）"
  else
    det "  · Redis      ${REDIS_PORT}/tcp（只监听 ${REDIS_BIND}）"
  fi

  fw="$(_firewall_hint "$fw_from" "$fw_to")"
  if [ -n "$fw" ]; then
    ok "防火墙放行（本机若开了防火墙，执行下面这条）"
    det "  · ${fw}"
  fi
  return 0
}

# print_start_summary 打印启动收尾：访问地址（优先给局域网地址）+ 登录信息。
#
# ⛔⛔ 这是整段安装输出**最后**一块，用户装完第一眼就找这个地址 ⇒ 用一个
#   不封口的横线框把它单独圈出来、地址行加粗（C_HL）。不能只靠颜色区分：
#   输出重定向成日志文件时（systemd journal、客户贴给我们看）颜色会被关掉，
#   那时只剩框线与空行 —— 也得一眼能看出"看到这里就装完了"。
#   框不画右边线：中文是双宽字符，bash 没有 wcwidth，封口框换字体必歪
#   （与 print_banner 同一个理由）。
print_start_summary() {
  local lan lan_url local_url rule
  local scheme="https"
  [ -x "$NGINX_BIN" ] && [ "$NGINX_HTTPS_ENABLED" = "1" ] || scheme="http"
  local plain_port="$NGINX_HTTP_PORT"
  [ -x "$NGINX_BIN" ] || plain_port="$HTTP_PORT"

  if [ "$scheme" = "https" ]; then
    local_url="https://127.0.0.1:${NGINX_HTTPS_PORT}"
  else
    local_url="http://127.0.0.1:${plain_port}"
  fi

  # 64 格：最长一行是 IND(14) + "访问地址  " + URL（局域网地址约 30 格），留余量。
  rule="----------------------------------------------------------------"

  # 前面留空行：紧接在「端口规划」之后，空一行才看得出这是收尾而不是又一项端口。
  printf '\n%s[uvp-gb28181]%s 启动完成\n\n' "$C_TAG" "$C_RST"
  printf '%s%s%s\n' "$C_TAG" "$rule" "$C_RST"

  lan="$(detect_lan_ip)"
  if [ -n "$lan" ]; then
    if [ "$scheme" = "https" ]; then
      lan_url="https://${lan}:${NGINX_HTTPS_PORT}"
    else
      lan_url="http://${lan}:${plain_port}"
    fi
    printf '%s%s访问地址  %s%s\n' "$C_HL" "$IND" "$lan_url" "$C_RST"
    printf '%s本机访问  %s\n' "$IND" "$local_url"
  else
    printf '%s%s访问地址  %s%s\n' "$C_HL" "$IND" "$local_url" "$C_RST"
    printf '%s提示      未识别到对外网卡，其它电脑请改用本机 IP 访问\n' "$IND"
  fi
  local demo_pw=""
  demo_pw="$(read_conf_scalar demoaccount defaultpassword 2>/dev/null || true)"
  # ⛔⛔ 这是 config.yml 里的**出厂值**，不是数据库里的当前口令：首次登录改密只写
  #   sys_user.password / must_change_password，**不回写 config.yml**。措辞必须说成
  #   「出厂初始口令」，否则改过密码的现场每次重启都看到旧口令，会以为口令被重置了。
  if [ -n "$demo_pw" ]; then
    printf '%s登录账号  admin / %s（出厂初始口令，首次登录会强制改密）\n' "$IND" "$demo_pw"
  else
    # ⛔ 读不到就**不编**一个口令出来：只说"见交付说明"（包的 README 里写着）。
    printf '%s登录账号  admin（出厂初始口令见 config/config.yml 的 server.demoaccount.defaultpassword）\n' "$IND"
  fi
  printf '%s已改过口令的请用你自己的；忘记口令可运行 ./uvp-gb28181-ctl.sh reset-password 重置\n' "$IND"

  printf '%s%s%s\n' "$C_TAG" "$rule" "$C_RST"
  return 0
}

# ------------------------------------------------------------ 目录布局 ----
# ⛔ 布局固定，不要再往别处塞东西（2026-10-10 整理）：
#   bin/       只有**我们自己的程序**（uvp-server）—— 不再放第三方依赖
#   vendor/    第三方运行时，每个组件自成一体（自带 conf/lib/www）；
#              升级某个组件 = 整目录替换，互不污染
#   config/    全部配置（config.yml + config.env）
#   data/      可写数据（SQLite / Redis / 运行期密钥）
#   logs/      全部日志（含 app/ 后端业务日志、zlm/ ZLM 自带滚动日志）
#   resource/  只读静态资源（前端产物 + 上传目录 + 建库 SQL）
BIN="$ACTIVE_ROOT/bin"
VENDOR="$ACTIVE_ROOT/vendor"
DATA="$ROOT/data"
LOGS="$ROOT/logs"
RUN="$ROOT/run"
CONF="$ROOT/config/config.yml"
RESOURCE="$ACTIVE_ROOT/resource"

BACKEND_PID_FILE="$RUN/backend.pid"
REDIS_PID_FILE="$RUN/redis.pid"
UPDATER_PID_FILE="$RUN/updater.pid"
UPDATER_SOCKET="$RUN/updater.sock"
UPDATER_STATE="$ROOT/updater-state"
UPDATER_GATE_PATH="$ROOT/updater-gate/gate.json"
UPDATER_REGISTRATION="$ROOT/config/updater-registration.json"
# 助手被 install 成独立 systemd 单元时的单元名，与 uvp-gb28181-service-install.sh
# 里的 UPDATER_UNIT_NAME 必须逐字一致（契约测试钉住）。
UPDATER_UNIT_NAME="uvp-gb28181-updater.service"

# ------------------------------------------------------ 端口（可在目标机改）----
# ⛔⛔ 端口必须能在**目标机上**改，而不是只在打包时。
#   打包时传进去的 UVP_HTTP_PORT / UVP_REDIS_PORT 只作用于 build脚本，
#   那些环境变量不会跟着包走 —— 现场最常见的诉求恰恰是「8080 被占了，换一个」。
#   实测踩过：220 上 6379 已被开发环境占用，包里 Redis 起在 6379 直接
#   `bind: Address already in use`，而 config.yml 里写的是另一个端口，两边不一致。
#
# 优先级：环境变量 > 包内 config.env > 默认值。
# 首次运行把最终生效的端口写进 config.env，之后 start/stop/status 都以它为准 ——
# 这样"改端口"只发生一次，不会出现"改了A 处忘了 B 处"。
#
# ⭐ 2026-10-20：**全部 16 个端口**（nginx/后端/Redis 4 个 + ZLM 12 个）都能在
#   config.env 里改，规则统一 —— 直接改值即可，**不必**再手写 UVP_USER_SET_ 标记。
#   程序靠下面的 .port-baseline 判断"这个值是不是用户改的"：
#     · 基线里记着上次写进去的值；文件里的值 ≠ 基线 ⇒ 认定用户手改 ⇒ 采纳并补标记；
#     · 老包没有基线文件 ⇒ 保留已有端口，避免升级后连接地址变化。
#   标记仍然保留作用：它一旦写上就永久生效（基线文件丢了也不会退回默认）。
ENV_FILE="$ROOT/config/config.env"
# 上次落盘的端口值（由 uvp-setup ports-sync 写）。⛔ 放在 config/ 而不是 data/：
#   它描述的是"配置",与 config.env 同生命周期；备份 config/ 时一起带走正好。
PORT_BASELINE_FILE="$ROOT/config/.port-baseline"

# ------------------------------------------------ 旧布局迁移（升级兼容）----
#
# ⛔⛔ 为什么必须有这一段：包升级 = **原地 tar 覆盖**，而 tar 不会删掉旧目录。
#   于是升级后「旧布局残留 + 新布局就位」共存，脚本只读新路径 ⇒
#   现场症状是「端口设置/密钥/历史日志像丢了」——其实文件都还在，只是没人读。
#
# ⛔ 迁移只搬「用户数据」，**不搬程序**：
#   · 程序（redis/nginx/zlm）：新包自带 vendor/ 版本 ⇒ 旧的直接删掉；
#   · 数据（config.env、历史日志、自签证书）：新包不带 ⇒ 必须搬过去。
# ⛔ 幂等：旧布局不存在时全程零动作，普通启动没有任何额外开销。

# _merge_env_file 把 $1 的键值行覆盖到 $2 上（旧键优先，新文件独有的键保留）。
# ⛔ 为什么不是直接覆盖：新包的 config.env 带**新生成的密钥**，
#   而旧的带**用户改过的端口**（带 UVP_USER_SET_ 标记）⇒ 两边都有价值，必须合。
_merge_env_file() {
  local old="$1" new="$2" tmp line k
  tmp="$(mktemp "${new}.merge.XXXXXX")"
  cp "$new" "$tmp"
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    k="${line%%=*}"
    [ -n "$k" ] || continue
    # ⛔ grep 无匹配时返回 1，在 set -e 下会把脚本带走 ⇒ 必须 || true
    grep -v "^${k}=" "$tmp" > "${tmp}.x" || true
    mv "${tmp}.x" "$tmp"
    printf '%s\n' "$line" >> "$tmp"
  done < "$old"
  mv "$tmp" "$new"
}

migrate_legacy_layout() {
  local changed=0 stamp cfg_dir
  stamp="$(date +%Y%m%d%H%M%S)"
  cfg_dir="$(dirname "$ENV_FILE")"

  # ① config.env：包根 → config/
  # ⛔ 备份也放进 config/（而不是留在包根）：顶层只该有 uvp-gb28181-ctl.sh、
  #   uvp-gb28181-service-{install,uninstall}.sh、version.json 与目录，
  #   一个游离的 config.env.legacy-* 会让人以为「这文件能删吗」。
  if [ -f "$ROOT/config.env" ]; then
    mkdir -p "$cfg_dir"
    cp -a "$ROOT/config.env" "$cfg_dir/config.env.legacy-${stamp}" 2>/dev/null || true
    if [ -f "$ENV_FILE" ]; then
      _merge_env_file "$ROOT/config.env" "$ENV_FILE"
      log "已合并旧 config.env → config/config.env（旧文件留作 config/config.env.legacy-${stamp}）"
    else
      mv "$ROOT/config.env" "$ENV_FILE"
      log "已迁移 config.env → config/config.env"
    fi
    rm -f "$ROOT/config.env"
    changed=1
  fi

  # ② 第三方程序目录 bin/* → vendor/：新包已带 vendor/ 版本，删旧件；
  #    但**运行期数据**（ZLM 历史日志、nginx 自签证书）先搬走再删。
  if [ -d "$ROOT/bin/zlm" ] && [ -x "$VENDOR/zlm/MediaServer" ]; then
    if [ -d "$ROOT/bin/zlm/log" ]; then
      mkdir -p "$LOGS/zlm"
      cp -a "$ROOT/bin/zlm/log/." "$LOGS/zlm/" 2>/dev/null || true
      log "已搬运 ZLM 历史日志 → logs/zlm/"
    fi
    rm -rf "$ROOT/bin/zlm"
    changed=1
  fi
  if [ -d "$ROOT/bin/nginx" ] && [ -x "$VENDOR/nginx/sbin/nginx" ]; then
    local f
    for f in uvp.crt uvp.key; do
      if [ -f "$ROOT/bin/nginx/conf/$f" ] && [ ! -f "$VENDOR/nginx/conf/$f" ]; then
        mkdir -p "$VENDOR/nginx/conf"
        cp -a "$ROOT/bin/nginx/conf/$f" "$VENDOR/nginx/conf/$f"
        log "已搬运自签证书 $f → vendor/nginx/conf/"
      fi
    done
    rm -rf "$ROOT/bin/nginx"
    changed=1
  fi
  # ⛔ 用 if 而不是 `[ -f x ] && rm`：后者条件为假时整条返回 1，
  #   在 set -e 下会直接把脚本带走（本项目踩过同型坑）。
  local rb
  for rb in redis-server redis-cli; do
    if [ -f "$ROOT/bin/$rb" ]; then
      rm -f "$ROOT/bin/$rb"
      changed=1
    fi
  done

  # ③ 后端业务日志 resource/logs → logs/app/
  if [ -d "$ROOT/resource/logs" ]; then
    mkdir -p "$LOGS/app"
    cp -a "$ROOT/resource/logs/." "$LOGS/app/" 2>/dev/null || true
    rm -rf "$ROOT/resource/logs"
    log "已迁移后端业务日志 → logs/app/"
    changed=1
  fi

  # ④ 空壳 scripts/（只删**空**目录，非空一律不动）
  if [ -d "$ROOT/scripts" ] && [ -z "$(ls -A "$ROOT/scripts" 2>/dev/null)" ]; then
    rmdir "$ROOT/scripts"
    changed=1
  fi

  # ⑤ 旧版入口名 uvp-ctl.sh → uvp-gb28181-ctl.sh（2026-10-10 改名）
  # ⛔ 为什么必须删：升级是原地 tar 覆盖，tar 不会删旧文件 ⇒ 老实例顶层会同时
  #   留着旧脚本和新脚本两个「看起来都能用」的入口。而旧脚本引用的是**旧布局**
  #   路径（bin/nginx、bin/zlm、包根的 config.env），迁移完成后那些路径都没了，
  #   敲它只会报一堆「找不到文件」，纯粹是误导。
  # ⛔ 删除的前提是**新入口已就位**——能跑到这里说明正在跑的就是新脚本自己。
  #   要回退只能重新解压旧版包，所以这里不留备份（留一份坏的入口比不留给的坑大）。
  if [ -f "$ROOT/uvp-ctl.sh" ]; then
    rm -f "$ROOT/uvp-ctl.sh"
    log "已删除旧版入口 uvp-ctl.sh（本包入口为 ./uvp-gb28181-ctl.sh）"
    changed=1
  fi

  if [ "$changed" = "1" ]; then
    log "旧布局迁移完成（已在 config/ 下落盘，下次启动不会再跑）"
  fi
  return 0
}

migrate_legacy_layout

upgrade_password_env_name() {
  local configured=""
  if [ -z "${UVP_UPGRADE_DB_PASSWORD_ENV:-}" ]; then
    configured="$(read_env_file UVP_UPGRADE_DB_PASSWORD_ENV 2>/dev/null || true)"
  fi
  printf '%s' "${UVP_UPGRADE_DB_PASSWORD_ENV:-${configured:-UVP_UPGRADE_DB_PASSWORD}}"
}

upgrade_external_backup_max_bytes() {
  local configured=""
  if [ -z "${UVP_UPGRADE_EXTERNAL_BACKUP_MAX_BYTES:-}" ]; then
    configured="$(read_env_file UVP_UPGRADE_EXTERNAL_BACKUP_MAX_BYTES 2>/dev/null || true)"
  fi
  printf '%s' "${UVP_UPGRADE_EXTERNAL_BACKUP_MAX_BYTES:-${configured:-8589934592}}"
}

ensure_updater_registration() {
  [ -x "$UPDATER_BIN" ] || fail "找不到升级助手：$UPDATER_BIN"
  mkdir -p "$ROOT/config" "$UPDATER_STATE" "$RUN"
  chmod 0700 "$UPDATER_STATE" "$RUN"
  local password_env max_backup_bytes
  password_env="$(upgrade_password_env_name)"
  max_backup_bytes="$(upgrade_external_backup_max_bytes)"
  case "$password_env" in
    ''|[!A-Za-z_]*|*[!A-Za-z0-9_]*) fail "外置数据库口令环境变量名无效：$password_env" ;;
  esac
  local business_uid business_gid allowed_uid
  business_uid="${UVP_UPGRADE_BUSINESS_UID:-$(id -u "${SUDO_USER:-$(id -un)}")}" \
    || fail "无法解析业务用户 UID"
  business_gid="${UVP_UPGRADE_BUSINESS_GID:-$(id -g "${SUDO_USER:-$(id -un)}")}" \
    || fail "无法解析业务用户 GID"
  allowed_uid="${UVP_UPGRADER_ALLOWED_UID:-$business_uid}"
  [[ "$business_uid" =~ ^[0-9]+$ && "$business_gid" =~ ^[0-9]+$ && "$allowed_uid" =~ ^[0-9]+$ ]] \
    || fail "升级助手业务 UID/GID 必须是数字"
  "$UPDATER_BIN" register \
    --config-dir "$ROOT/config" \
    --registration "$UPDATER_REGISTRATION" \
    --deployment standalone \
    --root "$ROOT" \
    --state "$UPDATER_STATE" \
    --control "$ROOT/uvp-gb28181-ctl.sh" \
    --allow-uid "$allowed_uid" \
    --business-uid "$business_uid" \
    --business-gid "$business_gid" \
    --password-env "$password_env" \
    --external-backup-max-bytes "$max_backup_bytes" \
    || fail "无法生成升级助手注册文件"
}

# 助手镜像只认安装根那一份（UPDATER_BIN），不随 current 切换。每个升级包都自带
# 助手，所以启动前对齐一次：
#   ① 优先用升级时落下的旁挂镜像 `updater/uvp-updater.new`（运行中的程序不能就地
#      覆盖：覆盖掉的是 inode，旧进程继续跑旧代码，看着"换了却没生效"）；
#   ② 没有旁挂镜像就直接和当前版本的 `updater/` 比，内容不同才同步。
# ⛔ 换不动只提示、绝不 fail：助手版本落后不影响业务，只是拿不到助手侧的新能力
#   （例如后台定时探测）。启动一个服务不该因为"升级助手"而失败。
install_helper_image() {
  if updater_running; then
    return 0
  fi
  local staged="$UPDATER_BIN.new" from_release=0
  if [ ! -f "$staged" ]; then
    staged="$ACTIVE_ROOT/updater/$(basename "$UPDATER_BIN")"
    [ -f "$staged" ] || return 0
    from_release=1
  fi
  # 内容一致就别动：助手有 20MB+，每次启动都重拷既慢又没必要。
  if [ "$from_release" -eq 1 ] && [ -f "$UPDATER_BIN" ] && cmp -s "$staged" "$UPDATER_BIN"; then
    return 0
  fi
  mkdir -p "$(dirname "$UPDATER_BIN")" 2>/dev/null || true
  if [ -f "$UPDATER_BIN" ]; then
    cp -p "$UPDATER_BIN" "$UPDATER_BIN.bak-$(date -u +%Y%m%d%H%M%S)" 2>/dev/null || true
    # 只留最近 3 份备份。⛔ 别写成 `for old in $(ls -1t ...)`：shellcheck 报 SC2045
    # （ls 输出按空白切分，路径带空格就错位），而出包脚本的前置门禁会因此拒绝出包。
    # 用 while read 逐行读，才是 shellcheck 认的写法。
    local keep=0 old
    while IFS= read -r old; do
      [ -n "$old" ] || continue
      keep=$((keep + 1))
      if [ "$keep" -gt 3 ]; then rm -f "$old"; fi
    done < <(ls -1t "$UPDATER_BIN".bak-* 2>/dev/null)
  fi
  local replaced=1
  if [ "$from_release" -eq 1 ]; then
    # 释放目录里那份要留着（回滚还要用），只能拷，不能 mv。
    if ! { cp -f "$staged" "$UPDATER_BIN.tmp" && chmod 0755 "$UPDATER_BIN.tmp" \
      && mv -f "$UPDATER_BIN.tmp" "$UPDATER_BIN"; }; then
      replaced=0
    fi
  else
    if ! mv -f "$staged" "$UPDATER_BIN"; then replaced=0; fi
  fi
  if [ "$replaced" -eq 1 ]; then
    chmod 0755 "$UPDATER_BIN" 2>/dev/null || true
    ok "升级助手已更新到本版本"
  else
    rm -f "$UPDATER_BIN.tmp" 2>/dev/null || true
    det "升级助手镜像更新失败（将在下次启动重试）"
  fi
}

prepare_updater() {
  # ⛔ 必须在生成注册文件之前：注册文件的"可信路径"校验就是从 / 逐层往下走，
  #   目录不可信时 `serve` 起不来（详见 check_updater_trusted_paths 的注释）。
  check_updater_trusted_paths
  # 注册文件由助手自己写 `register`，所以换镜像必须排在它前面。
  install_helper_image
  ensure_updater_registration
  # 外置数据库备份口令只通过环境变量交给独立助手；默认不从
  # config.yml 读取并导出，避免升级助手启动时把配置口令带入进程环境。
  # systemd 可用 EnvironmentFile 注入，绿色包也可在 config.env 中显式设置。
  local password_env; password_env="$(upgrade_password_env_name)"
  case "$password_env" in
    ''|[!A-Za-z_]*|*[!A-Za-z0-9_]*) fail "外置数据库口令环境变量名无效：$password_env" ;;
  esac
  if [ -z "$(printenv "$password_env" 2>/dev/null || true)" ]; then
    local configured_password; configured_password="$(read_env_file "$password_env")"
    if [ -n "$configured_password" ]; then
      export "$password_env=$configured_password"
    fi
  fi
}

# ------------------------------------------------ 升级助手的目录信任 ----
#
# ⛔⛔ 升级助手（uvp-updater）启动时做「信任路径」校验：**从 / 到 config/ 的
#   每一层目录都不能对同组/其他人可写**，且属主必须是 root 或当前用户 ——
#   因为它要以 root 身份替换程序文件，上级目录被人可写就等于能被换掉整棵树。
#   这是安全设计，不许放宽（`ReadRegistration` 的单测也锁着这个语义）。
#
# ⛔ 但它的失败表现极差：只报一句英文
#     `updater registration parent must not be group/world writable`
#   ——不说是哪一层、也不说该改什么，而且发生在**阶段 3/3**：114 张表都建完了
#   才卡住。2026-10-20 实测就是包解压在 umask 002 建出来的 775 目录里，
#   两个上级目录都"不可信"，装到一半失败，报错完全指不到"目录权限"这一层。
#   ⇒ 在这里（阶段 1）就把话说清楚：自己拥有的目录直接 go-w 修好并留日志，
#     别人的目录列出来 + 给出可直接粘贴的命令。
#
# ⛔⛔ 还有**第二类现场**（2026-10-20 客户机 CentOS 7）：目录权限位全是 755，
#   只有**属主**是 1000（包被普通用户解压，tar 默认还原归档里的属主）⇒
#   助手以 root 跑时只认 root 属主的路径：
#     `... parent "/opt/uvp/uvp-gb28181-linux-amd64-1.1.11" owner UID 1000 is not trusted`
#   属主比"组可写"更松：owner 能 chmod 自己拥有的目录，等于能换掉整棵树。
#   ⇒ root 运行时就地收回（安装根含子树 -R；祖先层只动"系统安装根的直接子
#     目录"，绝不碰 /home/<某人>），改不动才报错。
# install_root_child 判「这一层确实是本产品自己的目录」，可以放心被 root 收回。
# ⛔ 只认**系统安装根的直接子目录**（/opt/uvp、/usr/local/uvp…）。绝不能对所有
#   祖先层无条件 chown：安装目录一旦落在 /home/<某人>/... 下，就会把别人的
#   家目录改成 root 属主 —— 那是比装不上严重得多的事故。
install_root_child() {
  case "$(dirname "$1")" in
    /opt|/usr/local|/srv|/var/lib|/var/opt|/data|/app) return 0 ;;
  esac
  return 1
}

check_updater_trusted_paths() {
  [ -x "$UPDATER_BIN" ] || return 0
  local me dir mode owner blocked="" alien="" fixed=""
  me="$(id -u)"
  dir="$ROOT"
  while [ -n "$dir" ] && [ "$dir" != "/" ]; do
    if [ -L "$dir" ]; then
      blocked="${blocked}${dir}（符号链接，升级助手拒绝穿过）"$'\n'
    elif [ -d "$dir" ]; then
      # ⛔ stat 的方言不统一：GNU 是 -c，BSD/macOS 是 -f ⇒ 两个都试，
      #   都失败就当"判不了"跳过（绿色包的目标平台是 Linux，这层只是让
      #   开发机上的契约测试也能跑）。
      mode="$(stat -c '%a' "$dir" 2>/dev/null || stat -f '%Lp' "$dir" 2>/dev/null || true)"
      owner="$(stat -c '%u' "$dir" 2>/dev/null || stat -f '%u' "$dir" 2>/dev/null || true)"
      # 取末三位：setgid/sticky（如 2755、1777）不参与"可否被他人改写"的判断。
      mode="${mode: -3}"

      # ① 属主（2026-10-20 客户机 CentOS 7 现场的真凶）
      #   助手只认 root 或「当前用户」属主的路径；root 跑时**只认 root**。
      #   包被普通用户解压时 tar 会还原归档里的属主 ⇒ 安装目录属主是 1000，
      #   但目录仍是 755 ⇒ 只查"组/其他人可写"根本查不出来，一路装到阶段
      #   3/3 才报 `... owner UID 1000 is not trusted`。
      #   ⛔ 属主是普通用户其实比"组可写"更松：owner 能 chmod 自己拥有的
      #      目录，等于能换掉整棵树 —— 所以这里必须修，不能放过。
      if [ -n "$owner" ] && [ "$owner" != "0" ] && [ "$owner" != "$me" ]; then
        if [ "$me" = "0" ] && { [ "$dir" = "$ROOT" ] || install_root_child "$dir"; }; then
          # 安装根连子树一起收回：被人拥有的目录里，程序文件同样能被他替换。
          if [ "$dir" = "$ROOT" ]; then
            chown -R 0:0 "$ROOT" 2>/dev/null || true
          else
            chown 0:0 "$dir" 2>/dev/null || true
          fi
          owner="$(stat -c '%u' "$dir" 2>/dev/null || stat -f '%u' "$dir" 2>/dev/null || true)"
          if [ "$owner" = "0" ]; then
            fixed="${fixed}${dir}"$'\n'
          fi
        fi
        # 改不动（非 root、或不在可自动收回的安装根下）⇒ 只能报出来。
        if [ -n "$owner" ] && [ "$owner" != "0" ] && [ "$owner" != "$me" ]; then
          alien="${alien}${dir}（属主 UID ${owner}，不是 root）"$'\n'
        fi
      fi

      # ② 权限位
      if [ -n "$mode" ] && { [ $(( ${mode:1:1} & 2 )) -ne 0 ] || [ $(( ${mode:2:1} & 2 )) -ne 0 ]; }; then
        # root 能改任何目录；普通用户只能改自己的 ⇒ 其余的只能报出来。
        if [ "$owner" = "$me" ] || [ "$me" = "0" ]; then
          chmod go-w "$dir" 2>/dev/null \
            && det "已收紧目录权限（升级助手要求同组/其他人不可写）：$dir"
        else
          blocked="${blocked}${dir}"$'\n'
        fi
      fi
    fi
    dir="$(dirname "$dir")"
  done
  if [ -n "$fixed" ]; then
    det "已把安装目录的属主改回 root（升级助手只认 root / 当前用户属主的路径）："
    local fixed_line
    while IFS= read -r fixed_line; do
      [ -n "$fixed_line" ] || continue
      det "  $fixed_line"
    done <<< "$fixed"
  fi
  if [ -n "$alien" ]; then
    det "升级助手要求：从 / 到安装目录的每一层，属主必须是 root 或当前用户。以下不满足："
    local alien_line
    while IFS= read -r alien_line; do
      [ -n "$alien_line" ] || continue
      det "  $alien_line"
    done <<< "$alien"
    det "修法：以 root 执行 chown root:root <上面列出的每个目录>，然后重试。"
    fail "安装目录的上级目录属主不可信（升级助手拒绝在此位置运行）"
  fi
  if [ -n "$blocked" ]; then
    det "升级助手要求：从 / 到安装目录的每一层都不能对同组/其他人可写。以下目录不满足，且当前用户改不动："
    local line
    while IFS= read -r line; do
      [ -n "$line" ] || continue
      det "  $line"
    done <<< "$blocked"
    det "修法：以这些目录的属主身份执行 chmod go-w <上面列出的每个目录>，然后重试。"
    fail "安装目录的上级权限不安全（升级助手拒绝在此位置运行）"
  fi
}

start_updater() {
  # systemd starts the root-owned helper in its own unit before the business
  # unit. A non-root business process must reuse that socket and never try to
  # rewrite the administrator-owned registration or state directory.
  if [ -S "$UPDATER_SOCKET" ] && [ -f "$UPDATER_PID_FILE" ]; then
    local running_pid; running_pid="$(cat "$UPDATER_PID_FILE" 2>/dev/null || true)"
    if [ -n "$running_pid" ] && kill -0 "$running_pid" 2>/dev/null; then
      log "升级助手已在运行"
      return 0
    fi
  fi
  prepare_updater
  if [ -S "$UPDATER_SOCKET" ] && [ -f "$UPDATER_PID_FILE" ]; then
    local pid; pid="$(cat "$UPDATER_PID_FILE" 2>/dev/null || true)"
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      log "升级助手已在运行"
      return 0
    fi
  fi
  rm -f "$UPDATER_SOCKET"
  append_log_boundary "$LOGS/updater.log" "升级助手启动"
  ( "$UPDATER_BIN" serve --socket "$UPDATER_SOCKET" --state "$UPDATER_STATE" --registration "$UPDATER_REGISTRATION" >>"$LOGS/updater.log" 2>&1 & echo $! > "$UPDATER_PID_FILE" ) >/dev/null 2>&1
  for _ in $(seq 1 30); do
    if [ -S "$UPDATER_SOCKET" ]; then
      # ⛔ 这里必须有一行成功提示：阶段 3 的另外四个组件都有自己的 ✓，
      #   助手不吭声会让人以为它没起（它恰好又是最容易被忽略的常驻进程）。
      ok "升级助手启动成功（PID $(updater_pid 2>/dev/null || echo '?')）"
      return 0
    fi
    sleep 0.1
  done
  tail -30 "$LOGS/updater.log" >&2 || true
  # ⛔⛔ 这条报错现场几乎必然看不懂：`updater registration parent must not be
  #   group/world writable`。它说的是「**从 / 到 config/ 的每一层目录**都不能对
  #   同组/其他人可写」，而现场最常见的来源是「包解压在一个 775 的目录里」
  #   （自己 mkdir 的 umask、或 /opt 下 chmod 777）—— 2026-10-20 在 220 上
  #   实测就是这样卡住的，报错完全指不到"目录权限"这一层。
  #   助手这么严格是安全设计（它要以 root 身份替换程序文件），不能放宽 ⇒
  #   常规情形已由 check_updater_trusted_paths 在阶段 1 拦下并就地修好，
  #   这里只是兜底（systemd 直接拉起、跳过 ctl.sh 阶段检查的场景）。
  if grep -q "group/world writable" "$LOGS/updater.log" 2>/dev/null; then
    det "原因：安装目录的某一层上级目录对同组/其他人可写，升级助手拒绝在这种位置运行。"
    # 新版助手会把具体是哪一层写进报错（`... parent \"/path\" must not be ...`），
    # 直接把它摘出来给用户，比让用户自己逐层 stat 快得多。
    local culprit
    culprit="$(sed -n 's/.*parent "\([^"]*\)".*/\1/p' "$LOGS/updater.log" 2>/dev/null | head -1)"
    [ -n "$culprit" ] && det "定位：$culprit"
    det "修法：chmod go-w <上面那一层>（从 / 到安装目录的每一层都要去掉同组/其他人写），然后重试。"
  elif grep -q "is not trusted" "$LOGS/updater.log" 2>/dev/null; then
    # ⛔ 2026-10-20 客户机 CentOS 7 现场：包被普通用户解压（tar 默认还原归档
    #   里的属主 1000），root 启动时助手报 `... owner UID 1000 is not trusted`。
    #   目录是 755、权限位检查全过，只有属主不对 —— 单看报错完全指不到"属主"。
    det "原因：安装目录（或它的某一层上级）属主是普通用户，不是 root。"
    det "      升级助手要以 root 身份替换程序文件，只认 root 属主的路径。"
    local culprit_owner
    culprit_owner="$(sed -n 's/.*parent "\([^"]*\)".*/\1/p' "$LOGS/updater.log" 2>/dev/null | head -1)"
    [ -n "$culprit_owner" ] && det "定位：$culprit_owner"
    det "修法：chown -R root:root <安装目录>，然后重试。"
  fi
  fail "升级助手未能启动"
}

# serve_updater is the systemd entrypoint. It intentionally replaces the
# shell so Type=simple tracks the helper itself instead of a launcher that
# has already exited after backgrounding it.
serve_updater() {
  prepare_updater
  if [ -S "$UPDATER_SOCKET" ]; then
    local pid=""
    if [ -f "$UPDATER_PID_FILE" ]; then
      pid="$(cat "$UPDATER_PID_FILE" 2>/dev/null || true)"
    fi
    if [ -n "$pid" ] && [ "$pid" != "$$" ] && kill -0 "$pid" 2>/dev/null; then
      fail "升级助手已在运行（PID ${pid}）"
    fi
    rm -f "$UPDATER_SOCKET"
  fi
  printf '%s\n' "$$" > "$UPDATER_PID_FILE"
  exec "$UPDATER_BIN" serve --socket "$UPDATER_SOCKET" --state "$UPDATER_STATE" --registration "$UPDATER_REGISTRATION"
}

# ---------------------------------------------------------- 升级助手 ----
#
# ⛔⛔ **设计契约（别翻）**：业务 `stop` / `restart` **不得**停掉升级助手。
#   升级流程本身就是「先停业务 → 助手替换文件 → 再起业务」，助手被一起杀掉
#   等于升级断在半路，还会留下半成品状态。
#   ⇒ 所以 stop 只停业务四件套，助手只能由 `stop-updater` 单独停。
#
# ⛔⛔ 但「不在 stop 的管辖内」不等于「用户不需要知道它在跑」。
#   2026-10-20 在 220 上真踩到：`ctl.sh stop` 之后 51000-51064 全释放、
#   `status` 四行全是「未运行」—— 可 ps 里 `uvp-updater serve` 还在跑（ppid=1）。
#   用户以为"整套停了"，实际还剩一个后台进程占着 socket。
#   ⇒ 按「只能补维度、不能翻语义」处理：**status 必须显示它、stop 必须提示它**，
#     并补一个显式的 `stop-updater` / `stop-all` 入口 —— 不改 stop 的语义。

# updater_pid 打印助手 pid（pid 文件里那个还活着才算数）。
updater_pid() {
  local pid=""
  if [ -f "$UPDATER_PID_FILE" ]; then
    pid="$(cat "$UPDATER_PID_FILE" 2>/dev/null || true)"
  fi
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    printf '%s' "$pid"
    return 0
  fi
  return 1
}

# updater_running 判助手是否真的还活着。
# ⛔ pid 文件优先，但**不能只看它**：助手由 systemd 托管时 pid 文件由 serve_updater
#   写入，而绿色包场景下 pid 文件可能随 run/ 目录一起被清掉 ⇒ 必须有按可执行路径
#   的兜底（与 stop_by_pidfile 同一个道理）。
# ⛔ 也**不能只看 socket**：残留的 socket 文件在进程死后依然存在，只看它就会
#   永远报「运行中」。socket 仅用于 status 的兜底描述，不参与判活。
updater_running() {
  updater_pid >/dev/null 2>&1 && return 0
  local found=""
  if [ -x "$UPDATER_BIN" ]; then
    # || true：没找到进程是正常情况，而 pgrep 无匹配退出码是 1，
    # 在 set -e 下会直接杀掉脚本（与 stop_by_pidfile 里同样的坑）。
    found="$(proc_pids_by_exe "$UPDATER_BIN" || true)"
  fi
  [ -n "${found//$'\n'/ }" ]
}

# updater_systemd_managed 判断助手是不是由独立 systemd 单元托管的。
# ⛔⛔ 托管时**绝对不能直接 kill**：单元里写着 `Restart=on-failure`，SIGTERM 被判成
#   失败后 3 秒就拉回来 —— 症状就是「stop 说停了、两秒后又活了」，
#   比不停更误导人。必须走 systemctl。
updater_systemd_managed() {
  [ -f "/etc/systemd/system/${UPDATER_UNIT_NAME}" ] || return 1
  command -v systemctl >/dev/null 2>&1 || return 1
  systemctl is-active --quiet "$UPDATER_UNIT_NAME" 2>/dev/null
}

# updater_status_line 给 status 用的单行描述。
updater_status_line() {
  local pid=""
  if pid="$(updater_pid 2>/dev/null)"; then
    printf '运行中（PID %s）' "$pid"
  elif updater_systemd_managed; then
    printf '运行中（systemd 单元 %s）' "$UPDATER_UNIT_NAME"
  elif [ -S "$UPDATER_SOCKET" ]; then
    printf '运行中（socket 存在，pid 文件缺失）'
  else
    printf '未运行'
  fi
}

stop_updater() {
  if updater_systemd_managed; then
    systemctl stop "$UPDATER_UNIT_NAME" 2>/dev/null || fail "停止升级助手（${UPDATER_UNIT_NAME}）失败"
  else
    stop_by_pidfile "$UPDATER_PID_FILE" "$UPDATER_BIN" "升级助手"
  fi
  rm -f "$UPDATER_SOCKET"
  if updater_running; then
    fail "升级助手仍在运行，请检查 ${UPDATER_PID_FILE} 与 ${UPDATER_SOCKET}"
  fi
  ok "升级助手已停止"
}

# ⛔ 端口规划：整段 51000-51064 **连续无空洞**（老板 2026-10-10 定）。
#   顺序：对外在前（nginx → ZLM），内部随后，RTP 动态段收尾，末尾 51064 给 SIP。
#   ⚠️ SIP（51064）不在下面的预检清单里：它由**引导页**录入并写进 gb_sip_config 表，
#      本脚本无从知道现场最终选了哪个端口；保存时若端口被占，引导页会报 bind 失败。
HTTP_PORT_DEFAULT=51002
REDIS_PORT_DEFAULT=51003
# SIP 端口的**兜底值**：真源是引导页写进 gb_sip_config 的那条记录（本脚本读不到库），
# 这里只给「防火墙代理首次建 nft 规则表」用一个初值，平台启动后会在几秒内
# 把真实端口下发下去（见 server/app/gb28181/security/firewall_client.go 的 sipPort）。
# 51064 是 PORTS.md 里 SIP 的预留位，也是前端构建期注入的默认值。
SIP_PORT_DEFAULT=51064

read_env_file() {
  # 读 config.env 的 KEY=VALUE；忽略注释与空行；取最后一条（后写的覆盖先写的）
  [ -f "$ENV_FILE" ] || return 0
  sed -n "s/^$1=//p" "$ENV_FILE" 2>/dev/null | tail -1
}

# port_baseline_get 读「上次落盘的值」；没有基线文件就返回空（= 无基线）。
# ⛔ 基线只由 uvp-setup ports-sync 写，运维不该手改它。
port_baseline_get() {
  [ -f "$PORT_BASELINE_FILE" ] || return 0
  sed -n "s/^$1=//p" "$PORT_BASELINE_FILE" 2>/dev/null | tail -1
}

# 已落盘的 YAML/INI 手工修改也应随升级保留。同期修改 config.env 时以它为准。
port_config_override() {
  local key="$1" val="$2" base="$3" section field result="" ini
  [ -n "$base" ] && [ "$val" = "$base" ] || return 1
  case "$key" in
    UVP_HTTP_PORT) section=httpserver; field=port ;;
    UVP_REDIS_PORT) section=redis; field=port ;;
    UVP_ZLM_HTTP_PORT) section=http; field=port ;;
    UVP_ZLM_SSL_PORT) section=http; field=sslport ;;
    UVP_ZLM_RTSP_PORT) section=rtsp; field=port ;;
    UVP_ZLM_RTMP_PORT) section=rtmp; field=port ;;
    UVP_ZLM_RTC_PORT) section=rtc; field=port ;;
    UVP_ZLM_SIGNALING_PORT) section=rtc; field=signalingPort ;;
    UVP_ZLM_SIGNALING_SSL_PORT) section=rtc; field=signalingSslPort ;;
    UVP_ZLM_SRT_PORT) section=srt; field=port ;;
    UVP_ZLM_ONVIF_PORT) section=onvif; field=port ;;
    UVP_ZLM_ICE_PORT) section=rtc; field=icePort ;;
    UVP_ZLM_RTP_PROXY_PORT) section=rtp_proxy; field=port ;;
    UVP_ZLM_RTP_RANGE) section=rtp_proxy; field=port_range ;;
    *) return 1 ;;
  esac
  if [[ "$key" = UVP_ZLM_* ]]; then
    [ -n "${ROOT:-}" ] || return 1
    ini="$ROOT/config/zlm.ini"
    [ -f "$ini" ] || return 1
    result="$(awk -v section="[$section]" -v key="$field" '
      {sub(/\r$/, ""); if ($0 ~ /^\[/) active=($0==section)}
      active && index($0, key "=")==1 {print substr($0,length(key)+2); exit}' "$ini")"
  else
    [ -n "${BIN:-}" ] && [ -x "$BIN/uvp-setup" ] && [ -f "${CONF:-}" ] || return 1
    result="$("$BIN/uvp-setup" config-get --yml "$CONF" --section "$section" --key "$field" 2>/dev/null)" || return 1
  fi
  result="${result#:}"
  if [ "$key" = UVP_ZLM_RTP_RANGE ]; then
    [[ "$result" =~ ^[0-9]+-[0-9]+$ ]] && [ "$result" != "$base" ] || return 1
    printf '%s' "$result"
    return 0
  fi
  case "$result" in ''|*[!0-9]*) return 1 ;; esac
  [ "$result" != "$base" ] && [ "$result" -ge 1 ] && [ "$result" -le 65535 ] || return 1
  printf '%s' "$result"
}

# _is_fresh_install 判断「这一个包**从没启动过**」。
#
# ⛔⛔ 为什么必须单独判它（2026-11-09 在 220 上照官网教程实机演练时踩到）：
#   全新解压的包里**没有** config/.port-baseline，于是下面的判据 ② 恒不成立 ⇒
#   客户在**第一次启动之前**改掉 config.env 里的端口，脚本完全不采纳，
#   静默回退到出厂默认段。实测：把整段改成 53000 再 start，预检报的仍是 51008，
#   全程零提示 —— 客户只能断定「改了没用」。
#
#   根因不是判据写错，而是「无基线」被当成了**同一种状态**：它既可能是
#   老包升级（config.env 里全是上一版的旧默认值，绝不能采纳），
#   也可能是全新装机（config.env 里就是现场要的值，必须采纳）。
#   ⇒ 用「只有真正启动过才会生成」的两个产物把两者分开：
#       data/uvp.db（建库产物）、logs/backend.log（后端首启产物）
#   两者都不存在 ⇒ 这个包没跑过 ⇒ 判据 ③ 生效。
# ⛔ 不看目录是否为空：解压工具会建出空的 data/ logs/，那不代表跑过。
#
# ⛔⛔ 结果**必须缓存**（$_FRESH_INSTALL）：本函数会在两个时刻被调用 ——
#   ① 脚本加载时（read_port_env 判断端口要不要采纳）；
#   ② 启动阶段 sync_ports_into_config 给端口打 UVP_USER_SET_ 标记时。
#   而这两者之间 ensure_database 已经把 data/uvp.db 建出来了 ⇒ 不缓存的话 ②
#   会判成「不是全新安装」⇒ **一个标记都不打** ⇒ 下次启动时值 == 基线、判据 ②
#   不成立 ⇒ 端口自己退回出厂默认段。2026-11-09 真机就是这么崩的
#   （首启端口对、重启变回 51000），所以别把它"优化"成每次现算。
_is_fresh_install() {
  if [ -n "${_FRESH_INSTALL:-}" ]; then
    [ "$_FRESH_INSTALL" = "1" ]
    return
  fi
  if [ -n "${ROOT:-}" ] \
     && [ ! -f "${ROOT}/data/uvp.db" ] \
     && [ ! -f "${ROOT}/logs/backend.log" ]; then
    _FRESH_INSTALL=1
  else
    _FRESH_INSTALL=0
  fi
  [ "$_FRESH_INSTALL" = "1" ]
}

# ⛔⛔ 必须在**顶层**（父 shell）先算一次并缓存：
#   read_port_env 的调用点全是 `HTTP_PORT="${UVP_HTTP_PORT:-$(read_port_env …)}"`
#   ⇒ 它跑在**子 shell** 里，函数内算出的 _FRESH_INSTALL 传不回父 shell。
#   父 shell 先算好，后面每个子 shell fork 时都能继承到，结论才一致。
#   （2026-11-09 实测：不加这一行，启动阶段再问就答"不是全新"，标记全漏打。）
_is_fresh_install || true

# port_is_user_set 判断某个端口键是不是「用户显式设置过」的。判据任一成立即可：
#   ① `UVP_USER_SET_<KEY>=1` 标记（历史上手写过，或程序自动补过）；
#   ② 文件里的值 **≠** 上次落盘基线 ⇒ 说明两次启动之间有人改过它；
#   ③ 没有基线 ⇒ 保留 config.env 里的已有值。
#
# ⛔⛔ 为什么加 ②（2026-10-20，老板要"所有端口都能改，尤其 ZLM 那些"）：
#   老实现只认 ① ⇒ 客户改一个端口要写**两行**（值 + 标记），漏写标记就静默失效，
#   而且下次启动会被 ports-sync 用默认值**覆盖掉**（连痕迹都不留）。
#   要求现场记住这个规则等于把坑留给客户 ⇒ 改成程序自己记基线、自动补标记。
#
# 已有基线时，未改动的默认端口仍可跟随新包规划。
port_is_user_set() {
  local key="$1" val marker base
  [ -f "$ENV_FILE" ] || return 1
  val="$(sed -n "s/^$key=//p" "$ENV_FILE" 2>/dev/null | tail -1)"
  [ -n "$val" ] || return 1
  marker="$(sed -n "s/^UVP_USER_SET_$key=//p" "$ENV_FILE" 2>/dev/null | tail -1)"
  if [ "$marker" = "1" ]; then
    return 0
  fi
  base="$(port_baseline_get "$key")"
  if port_config_override "$key" "$val" "$base" >/dev/null; then
    return 0
  fi
  if [ -n "$base" ] && [ "$base" != "$val" ]; then
    return 0
  fi
  # ③ 没有基线可依，保留 config.env 里的已有值。
  #   ⚠️ 代价：这些值会在首次启动时被写成 UVP_USER_SET_ 标记，从而在后续升级里
  #   一直保留 —— 对现场恰恰是好事（端口不该在升级后自己变），并且基线文件丢了
  #   也不会退回默认段。
  if [ -z "$base" ]; then
    return 0
  fi
  return 1
}

# read_port_env 读端口类配置：**只有用户设置过的才采纳**（判据见 port_is_user_set）。
#
# 通过基线识别配置变更，优先保留现场端口。
read_port_env() {
  port_is_user_set "$1" || return 0
  local val base
  val="$(sed -n "s/^$1=//p" "$ENV_FILE" 2>/dev/null | tail -1)"
  base="$(port_baseline_get "$1")"
  port_config_override "$1" "$val" "$base" || printf '%s\n' "$val"
}

HTTP_PORT="${UVP_HTTP_PORT:-$(read_port_env UVP_HTTP_PORT)}"
HTTP_PORT="${HTTP_PORT:-$HTTP_PORT_DEFAULT}"
REDIS_PORT="${UVP_REDIS_PORT:-$(read_port_env UVP_REDIS_PORT)}"
REDIS_PORT="${REDIS_PORT:-$REDIS_PORT_DEFAULT}"
REDIS_MODE="$(read_env_file UVP_REDIS_MODE)"
REDIS_MODE="${REDIS_MODE:-bundled}"
case "$REDIS_MODE" in
  bundled|external) ;;
  *) fail "UVP_REDIS_MODE 仅支持 bundled 或 external，请检查 config/config.env" ;;
esac
# ⛔ Redis 只监听回环：它没有密码，暴露到公网等于把后端的会话存储敞开。
#   后端与 Redis 同机，走回环即可。
REDIS_BIND="${UVP_REDIS_BIND:-127.0.0.1}"
BACKEND_LOG="$LOGS/backend.log"
REDIS_LOG="$LOGS/redis.log"

# ---- 自家程序 / 第三方运行时（2026-10-10 起分家）----
SERVER_BIN="$BIN/uvp-server"
# 安装助手：建库 / 端口同步 / secret 对齐 / 读配置 / 证书 / 重置口令全走它。
# ⛔ 它是**纯 Go 静态二进制**（CGO_ENABLED=0），不依赖 python、openssl、libc 之外的任何东西。
SETUP_BIN="$BIN/uvp-setup"
UPDATER_BIN="$ROOT/updater/uvp-updater"
REDIS_BIN="$VENDOR/redis/redis-server"
REDIS_CLI="$VENDOR/redis/redis-cli"

# ---- 主机防火墙代理（特权进程：nftables / CAP_NET_ADMIN）----
#
# ⛔⛔ 它解决的是「国标接入安全」页面的**内核级封禁**这一层：平台判断出攻击源后，
#   由它把 IP 写进 nft 集合，在 raw/prerouting 上直接丢弃。没有它，保护模式只剩
#   **应用层拦截**（SIP 报文进到 Go 进程再丢），页面会显示"主机防火墙 降级"。
#
# ⛔ 三条硬约束：
#   1. **必须 root**：nft 需要 CAP_NET_ADMIN。非 root 启动时本脚本只提示、不失败
#      （应用层拦截照常生效，平台不该因为少一层防护就起不来）。
#   2. **socket 放包内 run/，不用 /run/uvp**：绿色包不要求先建 /run/uvp；且 socket
#      必须与后端**同用户同组**才能连（代理会 chmod 0660）。
#   3. 端口初值只是兜底：真端口由平台运行期下发（见 SIP_PORT_DEFAULT 注释）。
FIREWALL_AGENT_BIN="$BIN/uvp-firewall-agent"
FIREWALL_AGENT_SOCKET="$RUN/firewall-agent.sock"
FIREWALL_AGENT_PID_FILE="$RUN/firewall-agent.pid"
FIREWALL_AGENT_LOG="$LOGS/firewall-agent.log"
SIP_PORT="${UVP_SIP_PORT:-$SIP_PORT_DEFAULT}"
# 永不封禁的来源网段：回环 + 三段私网。与 deploy/test/uvp-firewall-agent.default 同源，
# ⛔ 别把客户现场的公网出口/共享 NAT 网关写进黑名单 —— 一封就是整机房掉线。
FIREWALL_AGENT_ALLOWLIST="${UVP_FIREWALL_ALLOWLIST:-127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16}"

# ---- ZLM（二开版，平台靠它推流/取流/录像）----
ZLM_DIR="$VENDOR/zlm"
ZLM_BIN="$ZLM_DIR/MediaServer"
ZLM_PID_FILE="$RUN/zlm.pid"
ZLM_LOG="$LOGS/zlm.log"
# ⛔ ZLM 自带日志（按天滚动的那份）由命令行 `--log-dir` 指定，
#   **不是配置文件项**（见 ZLM server/main.cpp 的 CMD_main 定义）。
#   ⚠️ 它的默认值是 `exeDir() + "log/"` —— 取的是**可执行文件所在目录**，
#   所以即使 cd 走了也照样落在 vendor/zlm/log ⇒ 必须显式指到 logs/zlm。
ZLM_NATIVE_LOG_DIR="$LOGS/zlm"
# ---- ZLM 端口 ----
# ⛔⛔ ZLM 端口的**唯一真源是配置文件**（见下面的 ZLM_INI），这些变量只是"探测用镜像"。
#   只改变量不改 ini ⇒ 脚本探测 18081、MediaServer 却仍听 80 ⇒ 报「ZLM 启动失败」，
#   而真实原因是端口没写进配置文件。⚠️ 实测踩过这个（设了 18081 仍起不来）。
#   ⇒ sync_zlm_ports_ini() 负责写进去。
#
# ---- ZLM 配置文件（两份，职责必须分开）----
#   ZLM_INI_PKG  随包发布的**模板**：$ACTIVE_ROOT/vendor/zlm/config.ini，
#                升级时随发布目录整体换新，只在首次初始化时被读一次；
#   ZLM_INI      MediaServer **真正加载**的那份：$ROOT/config/zlm.ini，
#                放在持久化目录里，升级不动它。
# ⛔⛔ 为什么必须这样分（2026-11-20 客户现场踩到）：以前 ZLM 直接读发布目录里
#   那份，而在线升级是「解包到 releases/<taskID>/ 再翻转 current」⇒ vendor/
#   整个换新，现场在平台页面里设过的 [rtc] externIP（以及其它调过的键）每次
#   升级都被重置成出厂值，表现是「升级完对讲又没声了」，而且没有任何提示。
#   Docker 版一直是持久副本（/opt/zlm/run/config.ini），单机版与之对齐。
# ⚠️ ZLM 收到 setServerConfig 会**写回它加载的那个文件**，所以只读/写这一份
#   才不会出现"页面改了、重启就没了"。
ZLM_INI_PKG="$ZLM_DIR/config.ini"
ZLM_INI="$ROOT/config/zlm.ini"
ZLM_HTTP_PORT="${UVP_ZLM_HTTP_PORT:-$(read_port_env UVP_ZLM_HTTP_PORT)}"
# ⛔ 默认值一律选**高位端口**，不用 ZLM 自带的 80/443/554。
#   1024 以下需要 CAP_NET_BIND_SERVICE，非 root 起不来（实测：
#   「Listen on :: 554 failed: permission denied」）。
#   绿色包的运行用户就是普通用户，所以默认值必须避开特权区。
ZLM_HTTP_PORT="${ZLM_HTTP_PORT:-51004}"
ZLM_SSL_PORT="${UVP_ZLM_SSL_PORT:-$(read_port_env UVP_ZLM_SSL_PORT)}"
ZLM_SSL_PORT="${ZLM_SSL_PORT:-51007}"
ZLM_RTSP_PORT="${UVP_ZLM_RTSP_PORT:-$(read_port_env UVP_ZLM_RTSP_PORT)}"
ZLM_RTSP_PORT="${ZLM_RTSP_PORT:-51005}"
# 其余对外段也统一到规划段（PORTS.md）
ZLM_RTMP_PORT="${UVP_ZLM_RTMP_PORT:-$(read_port_env UVP_ZLM_RTMP_PORT)}"
ZLM_RTMP_PORT="${ZLM_RTMP_PORT:-51006}"
ZLM_RTC_PORT="${UVP_ZLM_RTC_PORT:-$(read_port_env UVP_ZLM_RTC_PORT)}"
ZLM_RTC_PORT="${ZLM_RTC_PORT:-51008}"
# ⛔ rtp_proxy 端口必须 = RTP 动态段的起点（同一个值）。两者的一致性在下面
#   RANGE 定义之后统一处理（客户最容易只改其中一个）。
ZLM_RTP_PROXY_PORT="${UVP_ZLM_RTP_PROXY_PORT:-$(read_port_env UVP_ZLM_RTP_PROXY_PORT)}"
ZLM_RTP_PROXY_PORT="${ZLM_RTP_PROXY_PORT:-51014}"
# ⛔⛔ RTP 动态端口段必须改！ZLM 默认是 49152-65535，那是 Linux 的
#   **临时端口范围**（客户端出站 connect 随机占用它）⇒ 两者抢端口，
#   表现为「偶发 bind 失败 / 偶发推流失败」，重启就好、复现极难。
# ⭐ 段长 = 默认 50 个（UDP+TCP 成对占用 ⇒ 50 路并发收流）；不够时改这个键放大。
# ⚠️ 段尾之后紧邻的是 SIP 的默认位（SIP_PORT_DEFAULT = 段尾 + 1），
#   改段时**不要**让段尾越过 `UVP_SIP_PORT`（若你显式设过 SIP 端口）。
ZLM_RTP_RANGE="${UVP_ZLM_RTP_RANGE:-$(read_port_env UVP_ZLM_RTP_RANGE)}"
ZLM_RTP_RANGE="${ZLM_RTP_RANGE:-51014-51063}"
# WebRTC 信令（键名不是 port，按"段名+port"匹配抓不到，实测漏掉导致 ZLM 起不来）
ZLM_SIGNALING_PORT="${UVP_ZLM_SIGNALING_PORT:-$(read_port_env UVP_ZLM_SIGNALING_PORT)}"
ZLM_SIGNALING_PORT="${ZLM_SIGNALING_PORT:-51009}"
ZLM_SIGNALING_SSL_PORT="${UVP_ZLM_SIGNALING_SSL_PORT:-$(read_port_env UVP_ZLM_SIGNALING_SSL_PORT)}"
ZLM_SIGNALING_SSL_PORT="${ZLM_SIGNALING_SSL_PORT:-51010}"
# SRT / onvif：容器默认 9000/3702 在目标机上极易被占，一并挪进规划段
ZLM_SRT_PORT="${UVP_ZLM_SRT_PORT:-$(read_port_env UVP_ZLM_SRT_PORT)}"
ZLM_SRT_PORT="${ZLM_SRT_PORT:-51011}"
ZLM_ONVIF_PORT="${UVP_ZLM_ONVIF_PORT:-$(read_port_env UVP_ZLM_ONVIF_PORT)}"
ZLM_ONVIF_PORT="${ZLM_ONVIF_PORT:-51012}"
# STUN/TURN（icePort / iceTcpPort）：容器默认 3478，UDP 上极易与其它服务冲突
ZLM_ICE_PORT="${UVP_ZLM_ICE_PORT:-$(read_port_env UVP_ZLM_ICE_PORT)}"
ZLM_ICE_PORT="${ZLM_ICE_PORT:-51013}"

# ---- WebRTC 对外地址（rtc.externIP）----
# ⛔ 它决定浏览器在 SDP 里拿到的候选地址，而 ZLM 对它是**替换**语义不是追加：
#   填一个对端连不到的地址，连内网原本能直连的候选也会被换掉 ⇒ 对讲整体不可用。
# 留空 = 自动探测（uvp-setup rtc-externip）：云主机取元数据里的公网 IP，
#   其它取本机默认出口网卡 IPv4 —— 局网部署填内网地址、直连公网填公网地址。
# 现场想把这个值钉死，就在 config/config.env 里写 UVP_ZLM_EXTERN_IP=<地址>。
ZLM_EXTERN_IP="${UVP_ZLM_EXTERN_IP:-$(read_env_file UVP_ZLM_EXTERN_IP)}"

# resolve_rtp_pair 把 rtp_proxy 端口与 RTP 动态段对齐。
#
# ⛔⛔ 客户最容易踩的错法：改了 `UVP_ZLM_RTP_RANGE` 忘了改
#   `UVP_ZLM_RTP_PROXY_PORT`（或反过来）。两者脱节**不会**让 ZLM 起不来，
#   后果是"平台按段算容量、ZLM 按 proxy 端口收流"⇒ 推流偶发失败、查不出原因。
#   ⇒ 规则按"谁被显式改过"决定，绝不猜：
#     ① 两个都改过且不一致 ⇒ 直接失败（矛盾指令，替客户选哪个都是错的）
#     ② 只改段            ⇒ proxy 跟随段起点
#     ③ 只改 proxy        ⇒ 段以 proxy 为起点、**保持原段长**平移
#     ④ 都没改            ⇒ 默认值本来就一致，零动作
resolve_rtp_pair() {
  local proxy_set=0 range_set=0 from to len
  if port_is_user_set UVP_ZLM_RTP_PROXY_PORT; then proxy_set=1; fi
  if port_is_user_set UVP_ZLM_RTP_RANGE; then range_set=1; fi

  case "$ZLM_RTP_RANGE" in
    *-*) ;;
    *) fail "UVP_ZLM_RTP_RANGE 格式无效：${ZLM_RTP_RANGE}（应形如 51014-51063）" ;;
  esac
  from="${ZLM_RTP_RANGE%-*}"
  to="${ZLM_RTP_RANGE#*-}"
  case "${from}${to}" in
    ''|*[!0-9]*) fail "UVP_ZLM_RTP_RANGE 必须是纯数字范围：${ZLM_RTP_RANGE}" ;;
  esac
  if [ "$from" -lt 1024 ] || [ "$to" -gt 65535 ] || [ "$from" -gt "$to" ]; then
    fail "UVP_ZLM_RTP_RANGE 超出合法范围：${ZLM_RTP_RANGE}（要求 1024 ≤ 起点 ≤ 终点 ≤ 65535）
      ⛔ 1024 以下是特权端口：本包以普通用户运行，绑不上（会报 permission denied）。"
  fi
  len=$(( to - from + 1 ))

  if [ "$proxy_set" = "1" ] && [ "$range_set" = "1" ]; then
    if [ "$ZLM_RTP_PROXY_PORT" != "$from" ]; then
      fail "UVP_ZLM_RTP_PROXY_PORT=${ZLM_RTP_PROXY_PORT} 与 UVP_ZLM_RTP_RANGE=${ZLM_RTP_RANGE} 的起点冲突。
      两者必须是同一个端口（proxy 端口就是段内第一个）。请把其中一个改掉，或删掉其中一行用默认值推导。"
    fi
  elif [ "$range_set" = "1" ]; then
    ZLM_RTP_PROXY_PORT="$from"
    log "rtp_proxy 端口跟随 RTP 段起点：${ZLM_RTP_PROXY_PORT}"
  elif [ "$proxy_set" = "1" ]; then
    local new_to=$(( ZLM_RTP_PROXY_PORT + len - 1 ))
    if [ "$new_to" -gt 65535 ]; then
      fail "UVP_ZLM_RTP_PROXY_PORT=${ZLM_RTP_PROXY_PORT} 配上原段长 ${len} 会越过 65535（段尾 ${new_to}）。请缩短段或降低起点。"
    fi
    ZLM_RTP_RANGE="${ZLM_RTP_PROXY_PORT}-${new_to}"
    log "RTP 段跟随 rtp_proxy 端口平移：${ZLM_RTP_RANGE}"
  fi
}
resolve_rtp_pair

# SIP 的**默认位** = RTP 段尾 + 1（紧跟规划段，不占额外空洞）。
# ⛔ 2026-10-20 起由段尾派生，不再写死 51064：客户把整段平移到 52000 段时，
#   SIP 提示位自动变成 52064，防火墙放行命令才不会漏掉它。
#   ⚠️ 这只是**默认值/提示值**：SIP 端口的真值在 gb_sip_config 表里，由引导页录入。
if [ -z "${UVP_SIP_PORT:-}" ]; then
  SIP_PORT_DEFAULT=$(( ${ZLM_RTP_RANGE#*-} + 1 ))
  SIP_PORT="$SIP_PORT_DEFAULT"
fi

# ⛔⛔ TURN 一律**关掉**（`[rtc] enableTurn=0`，老板 2026-10-10 定）。
#   不是"用不到"，而是**根本没接上**：平台的 ICE 下发只有 STUN 一条路 ——
#   `app/gb28181/talk/ice.go` 的 BuildICEServers() 只构造 `"stun:" + endpoint`
#   （该文件注释原文："TURN 凭据在启用中继时再补，**当前不下发**"），
#   全仓 `server/` + `web/src/` 搜 `turn:` **零命中** ⇒ 浏览器永远拿不到
#   中继地址与凭据，ZLM 这个中继服务是**死的**，收益为 0。
#   而它的端口池 `[rtc] port_range` 默认落在 Linux **临时端口区**（49152-65535，
#   客户端出站 connect 会随机占用同一段）—— 留着就等于埋雷：哪天有人把
#   enableTurn 打开，就会和出站连接抢端口，表现为偶发 bind 失败、重启就好。
#   ⇒ 关掉后端口规划仍是 51000-51064，不必再为它划段（原「51065-51099」方案作废）。
#   ⚠️ 将来真要开中继（浏览器在严格 NAT 后面 + 必须用 WebRTC 低延迟），**三步缺一不可**：
#      ① 把 server/cmd/uvp-setup/portsync.go 里 `[rtc] enableTurn` 那条的值改成 "1"
#         （原来还有个 ZLM_ENABLE_TURN 变量在这里，但 Python 内嵌段下线后它没有消费者，
#          留着只会让人以为改它能生效 —— 实际写入 config.ini 的是 Go 里那条 edit）；
#      ② `[rtc] port_range` 挪出临时端口区（如 51065-51099）；
#      ③ 防火墙上放开该段 UDP。只做 ① 等于又埋一次同样的雷。
#   ⚠️ 不给它做 config.env 开关：config.env 里的键**不会自动成为环境变量**
#      （见本文件 392 行附近的说明），写进去会让运维以为改了却没生效。

# ⛔ ZLM 的证书文件：由 nginx 的 crt+key 合成（见 ensure_tls_material），
#   启动时用 `-s` 指给 ZLM。放在 data/secrets/ 而不是 vendor/zlm/ ——
#   vendor/ 是"整目录替换"的第三方件，不该往里写运行期生成的东西。
ZLM_SSL_PEM="$DATA/secrets/zlm-ssl.pem"

ensure_dirs() {
  # ⛔ logs/app 与 logs/zlm 必须显式建：后端与 ZLM 都不会自己创建父目录，
  #   目录不存在时后端启动阶段直接报「open log file failed」退出。
  mkdir -p "$DATA" "$LOGS" "$RUN" "$LOGS/app" "$LOGS/zlm"
}

# ------------------------------------------------------------ 端口预检 ----

# check_ports_free 在**启动任何组件之前**检查端口占用。
#
# ⛔⛔ 为什么必须有这一步（今天真实踩到）：
#   规划到 30000 段时，30000/30001 已被同机另一套服务（livesms）占着。
#   而 nginx 的健康检查只看「端口能不能连」⇒ 别人的服务在监听，
#   就被判成「我的 nginx 起来了」⇒ status 报「运行中」而实际**根本没起**。
#   症状：浏览器访问 30000 通的是**别人的服务**，页面完全不对，
#   而包这边所有自检都显示正常 —— 没有任何一处会报错。
#   ⭐ 这类「静默指向别人的服务」比直接启动失败危险得多：
#   它把**错误的响应**喂给了客户，看起来像系统有响应、只是内容不对。
#
# ⇒ 所以占用检测放在**起服务之前**，且要**明确告诉用户哪个端口被谁占了**。
#   只报「启动失败」没用 —— 用户需要知道去停掉谁、或者改哪个端口。
check_ports_free() {
  local busy="" busy_count=0
  local cannot_judge=0

  # ⛔ 缺 ss 时**必须先告知**：port_holder 一律返回 2（无法判断），下面的循环会
  #   一个占用都报不出来 —— 不说明的话，用户看到的是"预检通过"，而事实是
  #   "一个端口都没检查"（详见 note_no_ss_once 的注释）。
  #   放在这里而不是 port_holder 里：只有当前 shell 才能让"只提示一次"生效。
  note_no_ss_once
  has_ss || cannot_judge=1

  # ---- 逐个检查单端口 ----
  # 本机「已被出站连接当成本地端口」的集合（一次性抓，避免 RTP 段里循环调 ss）。
  # ⛔ 这类占用在 `ss -lnt` 里看不到（不是 LISTEN），但 bind 一定失败 ——
  #   2026-11-09 实测就是它把 ZLM 的 53004 顶掉的（详见 ip_local_port_range 注释）。
  local _nl_ports=" "
  if has_ss; then
    _nl_ports=" $(nonlisten_local_ports | tr '\n' ' ')"
  fi
  _nl_busy() {
    case "$_nl_ports" in *" $1 "*) return 0 ;; *) return 1 ;; esac
  }

  # $1=默认端口 $2=协议 tcp|udp $3=用途 $4=可覆盖的变量名
  # ⛔ 用**实际生效值**而不是默认值：用户改过 config.env 或传了环境变量时，
  #   查默认值等于查了一个没在用的端口 —— 检测形同虚设。
  _check_one() {
    local eff="${!4:-$1}" holder rc=0
    # ⛔⛔ 必须写成 `|| rc=$?`，不能写成 `; rc=$?` —— 赋值语句的退出码就是命令替换的
    #   退出码，而 port_holder「端口空闲」时返回 1 ⇒ 在 set -e 下**整脚本静默退出**
    #   （2026-11-09 实测：start 卡在「阶段 1/3 环境检查」，一行错误都没有）。
    holder="$(port_holder "$eff" "$2")" || rc=$?
    if [ "$rc" -eq 0 ]; then
      busy_count=$(( busy_count + 1 ))
      busy="${busy}
  ${eff}/$2  $3
      └─ 已被占用：${holder}"
    elif [ "$rc" -eq 1 ] && _nl_busy "$eff"; then
      busy_count=$(( busy_count + 1 ))
      busy="${busy}
  ${eff}/$2  $3
      └─ 已被占用：本机一条**出站连接**正把它当源端口用
         （看不到监听进程，但同样绑不上；等那条连接断开会自己好，重试无意义）"
    fi
  }

  # 升级时页面入口保持运行；只豁免经 pid + 可执行路径验证属于本安装的 nginx。
  local keep_frontend=0
  if nginx_healthy; then keep_frontend=1; fi

  # 顺序与 PORTS.md 的规划段一致（51000-51064 连续无空洞；51064 SIP 由引导页自检）
  #
  # ⛔⛔ 2026-10-19 端口互换：**51000 是明文入口、51001 才是 HTTPS**（上一版相反）。
  #   这里的端口字面量只是「变量为空时的兜底」，但仍必须与真实默认值一致：
  #   否则哪天变量没取到，预检就去查一个根本没人监听的端口 ⇒ 报"通过"，
  #   而真正的监听端口可能正被别的程序占着（正是这套预检要防的事）。
  if [ "$keep_frontend" = "1" ]; then
    :
  elif [ "$NGINX_HTTPS_ENABLED" = "1" ]; then
    _check_one 51000 tcp "HTTP（默认入口 + 明文 API）" NGINX_HTTP_PORT
    _check_one 51001 tcp "HTTPS（浏览器访问管理页面）" NGINX_HTTPS_PORT
  else
    _check_one 51000 tcp "HTTP（浏览器访问管理页面 + 明文 API）" NGINX_HTTP_PORT
  fi
  _check_one 51002 tcp "后端 HTTP（仅本机 nginx 转发）"   HTTP_PORT
  if [ "${REDIS_MODE:-bundled}" = bundled ]; then
    _check_one 51003 tcp "Redis（仅回环）"                REDIS_PORT
  fi
  _check_one 51004 tcp "ZLM HTTP API（平台开关流）"       ZLM_HTTP_PORT
  _check_one 51005 tcp "ZLM RTSP（设备拉流播放）"         ZLM_RTSP_PORT
  _check_one 51006 tcp "ZLM RTMP"                         ZLM_RTMP_PORT
  _check_one 51007 tcp "ZLM HTTPS"                        ZLM_SSL_PORT
  _check_one 51008 tcp "ZLM WebRTC 媒体"                  ZLM_RTC_PORT
  _check_one 51009 tcp "ZLM WebRTC 信令 WS"               ZLM_SIGNALING_PORT
  _check_one 51010 tcp "ZLM WebRTC 信令 WSS"              ZLM_SIGNALING_SSL_PORT
  _check_one 51011 udp "ZLM SRT"                          ZLM_SRT_PORT
  _check_one 51012 tcp "ZLM ONVIF"                        ZLM_ONVIF_PORT
  _check_one 51013 udp "ZLM STUN/TURN"                    ZLM_ICE_PORT

  # ---- RTP 动态段：整段都要查（UDP/TCP 成对占用）----
  # ⛔ 只查起点是不够的：段内任一端口被占，ZLM 都会在 bind 那一个时退出。
  #   （实测就栽在这类"段中间被占"上。）
  local from="${ZLM_RTP_RANGE%-*}" to="${ZLM_RTP_RANGE#*-}" i proto holder rc
  for (( i = from; i <= to; i++ )); do
    for proto in tcp udp; do
      # ⛔ 每轮必须重置 rc：`|| rc=$?` 只在**失败**时赋值，成功那轮会沿用上一轮的值
      #   ⇒ 460 轮里只要有一轮判成"空闲"，后面被占用的端口就再也报不出来。
      # ⛔ 同 _check_one：`; rc=$?` 会在端口空闲时把整个脚本带走（见上面的注释）。
      rc=0
      holder="$(port_holder "$i" "$proto")" || rc=$?
      if [ "$rc" -eq 0 ]; then
        busy_count=$(( busy_count + 1 ))
        busy="${busy}
  ${i}/${proto}  ZLM RTP 动态段
      └─ 已被占用：${holder}"
      elif [ "$rc" -eq 1 ] && _nl_busy "$i"; then
        busy_count=$(( busy_count + 1 ))
        busy="${busy}
  ${i}/${proto}  ZLM RTP 动态段
      └─ 已被占用：本机一条**出站连接**正把它当源端口用（看不到监听进程，但同样绑不上）"
      fi
    done
  done

  if [ "$busy_count" -gt 0 ]; then
    log "端口预检失败：${busy_count} 个端口已被占用"
    printf '%s\n' "$busy" >&2
    printf '\n处理办法（按推荐顺序）：\n' >&2
    printf '  0) 若上面写的是「出站连接正把它当源端口」——**没有进程在监听**，\n' >&2
    printf '     停不掉也等不到，只能让内核别再把它分给连接（见下面的「临时端口」说明），\n' >&2
    printf '     或者直接换到别的端口段。\n' >&2
    printf '  1) 停掉占用者 —— 若那不是本系统，说明机器上还有另一套服务在用这些端口。\n' >&2
    printf '  2) 换端口 —— 编辑 config.env 里的对应键，常用键名：\n' >&2
    printf '     UVP_HTTPS_PORT / UVP_HTTP_PORT / UVP_ZLM_HTTP_PORT / UVP_ZLM_RTSP_PORT ...\n' >&2
    printf '  3) 当前端口规划见 deploy/standalone/PORTS.md（规划段 51000-51064，连续无空洞）。\n' >&2
    printf '     ⚠️ SIP（51064）由引导页录入、不在此预检内：若它被占，保存引导页时会报 bind 失败。\n' >&2
    printf '\n  ⚠️ 为什么必须在启动前发现：若端口被别人占着而我们照常启动，\n' >&2
    printf '     nginx 会连到**别人的服务**上，而 status 仍报「运行中」——\n' >&2
    printf '     客户看到的是别的系统的页面，全程却没有任何报错。\n' >&2
    # 端口落在临时范围时，把"为什么停不掉"讲透 —— 这几乎必然是上面的第 0 条。
    local _eph_f
    _eph_f="$(ip_local_port_range)"
    if [ -n "$_eph_f" ]; then
      local _lo="${_eph_f% *}" _hi="${_eph_f#* }"
      printf '\n  ℹ️ 本机临时端口范围是 %s-%s。落在里面的端口会被内核临时分给出站连接，\n' "$_lo" "$_hi" >&2
      printf '     这类占用**没有进程可停**，重试也不会好。处置：\n' >&2
      printf '       sudo sysctl -w net.ipv4.ip_local_reserved_ports="<本包端口段>"\n' >&2
      printf '     或整段换到 %s 以下（如 24000 段），改 config/config.env 那 16 个键。\n' "$_lo" >&2
    fi
    fail "端口被占用，未启动任何服务"
  fi
  # ⛔ 段尾只到 RTP 段尾 —— SIP（默认 51064）**不在本预检内**：它的端口值由
  #   **引导页**录入（存 gb_sip_config 表），出包脚本与启动脚本都无从得知。
  #   完整端口清单在收尾的「端口规划」里给出，这里只报结论。
  # ⛔ 缺 ss 时**不能**报"通过"：那是把"没检查"说成"没问题" ——
  #   宁可少报一句，也不能给一个假的绿灯（上面已用 stderr 说明预检被跳过）。
  if [ "$cannot_judge" -eq 1 ]; then
    log "端口预检：已跳过（本机没有 ss，见上面那条提示）"
    return 0
  fi
  # ⛔ 区间必须按**实际生效的 min/max**算（见 port_range_bounds）：
  #   以前写 `${NGINX_HTTPS_PORT}-${ZLM_RTP_RANGE尾}`，客户只把 nginx 改高之后
  #   就成了「52001-51063」这种倒挂区间，报出来的范围毫无意义。
  local _bounds _min _max
  _bounds="$(port_range_bounds)"; _min="${_bounds% *}"; _max="${_bounds#* }"

  # ---- 与系统临时端口范围重叠：不是错误，但必须说清 ----
  # ⛔ 为什么不能沉默（2026-11-09 在 220 上实测）：默认段 51000-51064 整段落在
  #   ip_local_port_range 里 ⇒ 出站连接会随机把它当源端口，症状是「偶发 bind 失败、
  #   重启有时就好、复现极难」。这条警告让人在**第一次**出事前就知道原因。
  local _eph
  _eph="$(ip_local_port_range)"
  if [ -n "$_eph" ]; then
    local _lo="${_eph% *}" _hi="${_eph#* }"
    if [ "$_min" -le "$_hi" ] && [ "$_max" -ge "$_lo" ]; then
      log "⚠️  端口段 ${_min}-${_max} 与系统临时端口范围 ${_lo}-${_hi} 重叠"
      det "    Linux 会把这段端口临时分给**出站连接**做源端口（连 Redis / MySQL / DNS 都算）。"
      det "    被占的那一刻 ss 里看不到监听，但 ZLM / nginx 就是绑不上 —— 偶发、重试无效。"
      det "    ① 不动现有端口，把它们从临时池里预留出来（推荐，重启不丢）："
      det "       sudo sysctl -w net.ipv4.ip_local_reserved_ports=\"${_min}-${_max}\""
      det "       持久化：echo 'net.ipv4.ip_local_reserved_ports = ${_min}-${_max}' | sudo tee -a /etc/sysctl.d/99-uvp-ports.conf"
      det "    ② 或整段换到 ${_lo} 以下（如 24000 段）：改 config/config.env 里那 16 个键"
      det "    详见 deploy/standalone/PORTS.md「临时端口范围」一节。"
    fi
  fi

  ok "端口预检通过（${_min}-${_max} 无冲突）"
}

# wait_ports_released 等本包核心端口从「刚被停掉的进程 / 内核回收」里彻底释放。
#
# ⛔ 为什么 restart 必须等（2026-10-27 升级 1.1.14 实测）：`stop` 之后立刻 `start`，
#   ZLM 若是被 KILL 收掉的，监听套接字还要一小会儿才真正消失；而 check_ports_free
#   是**立即**判定的 ⇒ 报「11 个端口已被占用」并 fail。用户按提示去 `ss -p` 找占用者，
#   却什么都找不到（占用者刚死）—— 一句假警报，把真正的毛病（stop 没停干净）掩盖掉。
#   轮询上限 15 秒；**超时也放行**：让随后的预检给出具体占用者，比在这里静默干等有用。
wait_ports_released() {
  local i p busy
  local redis_wait_port=""
  if [ "${REDIS_MODE:-bundled}" = bundled ]; then redis_wait_port="$REDIS_PORT"; fi
  for i in $(seq 1 60); do
    busy=0
    for p in "$NGINX_HTTP_PORT" "$NGINX_HTTPS_PORT" "$HTTP_PORT" "$redis_wait_port" \
             "$ZLM_HTTP_PORT" "$ZLM_RTSP_PORT" "$ZLM_RTMP_PORT" "$ZLM_SSL_PORT" \
             "$ZLM_RTC_PORT" "$ZLM_SIGNALING_PORT" "$ZLM_SIGNALING_SSL_PORT" \
             "$ZLM_ONVIF_PORT"; do
      [ -n "$p" ] || continue
      if port_holder "$p" tcp >/dev/null 2>&1; then busy=1; break; fi
    done
    if [ "$busy" = 0 ]; then return 0; fi
    sleep 0.25
  done
  return 0
}

# has_ss 探测本机有没有 ss（由 iproute2 提供）。
#
# ⛔⛔ 缺它时**绝不能静默放行**：port_holder 的"查不到"会被调用方解释成"端口空闲"，
#   于是整个端口预检变成"全部通过"，而真实情况是**根本没法判断**。
#   最典型的现场是目标机没装 iproute2 —— 预检全绿，真起服务时 nginx 连到别人的
#   服务上，status 反而报「运行中」（见 check_ports_free 顶部那段）。
#   绿色包契约不要求目标机装 iproute2，所以这里只**明确告知已跳过**，不阻断安装。
has_ss() { command -v ss >/dev/null 2>&1; }

_no_ss_noted=""

# note_no_ss_once 就"缺 ss、预检已跳过"告知用户，**只告知一次**。
#
# ⛔⛔ 这个函数只能由 check_ports_free 在**当前 shell**里调，不能写在 port_holder 里：
#   所有调用点都是 `holder="$(port_holder …)"`，命令替换会 fork 子 shell ⇒
#   子 shell 里设的 `_no_ss_noted=1` **传不回父 shell**，于是每查一个端口就重复
#   打一遍（RTP 段 50 个端口 × 2 协议 ⇒ 一百多行）。这条是实测出来的。
# ⛔ 提示走 **stderr**：check_ports_free 的调用方会把 stdout 归到"明细"里，
#   而这条是"需要人看一眼"的告知，必须跳出来。
note_no_ss_once() {
  has_ss && return 0
  [ -z "$_no_ss_noted" ] || return 0
  _no_ss_noted=1
  printf '%s[uvp-gb28181]%s ℹ️  本机没有 ss（未装 iproute2），**端口预检已跳过**。\n' \
    "$C_TAG" "$C_RST" >&2
  printf '     · 不影响安装：服务照常启动，只是不再提前发现端口冲突。\n' >&2
  printf '     · 若启动后页面打不开或内容不对，请先怀疑端口被别的程序占了。\n' >&2
  printf '     · 想恢复预检：apt install iproute2（Debian/Ubuntu）或 yum install iproute（RHEL/CentOS/麒麟）。\n' >&2
}

# port_holder 返回占用某端口的进程描述；返回码 0=被占用，1=空闲，2=无法判断。
#
# ⛔ 不用 lsof：绿色包不保证目标机装了它。
# ⛔⛔ ss 非 root 时**看不到别人的进程名** —— 而"被谁占的"恰恰是用户最需要的信息
#   （今天就靠它才发现 30000 已被 livesms 占用）。所以先用 ss 判"有没有人听"
#   （这一步非 root 也可靠），再尝试用 sudo -n 拿名字；拿不到就如实说
#   "需 root 才能看到名字"，**绝不编一个名字出来**。
port_holder() {
  local port="$1" proto="$2" flag="-tln"
  [ "$proto" = "udp" ] && flag="-uln"

  # ⛔ 没有 ss 就返回"无法判断"(2)，而不是"空闲"(1)：后者会让预检假装全绿。
  #   （对应的"已跳过"提示由 check_ports_free 统一打，理由见 note_no_ss_once。）
  has_ss || return 2

  if ! ss "$flag" 2>/dev/null | awk -v pat=":$port\$" '$4 ~ pat {found=1} END{exit !found}'; then
    return 1
  fi

  # 有人听⇒ 尝试拿名字。sudo 用 -n（免密），失败就算了，不提示输密码。
  local out
  out="$(sudo -n ss "$flag" -p 2>/dev/null \
        | awk -v pat=":$port\$" '$4 ~ pat' \
        | grep -oE 'users:\(\("[^"]+"' | head -1 | sed 's/users:((\"//; s/"$//')"
  if [ -n "$out" ]; then
    printf '%s' "$out"
    return 0
  fi

  # 拿不到名字时，先判断是不是**本系统自己**（最常见的自占用，值得精确指认）
  case "$port" in
    "$HTTP_PORT")      printf '%s' "本包的后端（先执行 ./uvp-gb28181-ctl.sh stop）"; return 0 ;;
    "$REDIS_PORT")
      if [ "${REDIS_MODE:-bundled}" = bundled ]; then
        printf '%s' "本包的 Redis（先执行 ./uvp-gb28181-ctl.sh stop）"; return 0
      fi ;;
    "$ZLM_HTTP_PORT")  printf '%s' "本包的 ZLM（先执行 ./uvp-gb28181-ctl.sh stop）";    return 0 ;;
    "$NGINX_HTTPS_PORT") printf '%s' "本包的 nginx（先执行 ./uvp-gb28181-ctl.sh stop）"; return 0 ;;
  esac

  # ⛔ 格式串里有两个 %s 就必须给两个参数 —— 少给一个不会报错，
  #   只会把剩下的 %s 原样打给用户（实测输出过
  #   「看名字：sudo ss %s -p | grep %s）-tln30001」这种）。
  #   ⇒ 提示文本直接内插，不走 printf 的占位符。
  printf '某个进程（看名字：sudo ss %s -p | grep %s）' "$flag" "$port"
  return 0
}

# ---- 系统临时端口范围（内核会把这段端口临时分给出站连接当源端口）----
#
# ⛔⛔ 为什么必须知道它（2026-11-09 在 220 上实测，连试两次都复现）：
#   Linux 默认 net.ipv4.ip_local_port_range = 32768 60999，而本包的规划段
#   51000-51064 **整段落在里面** ⇒ 本机任何一条出站连接（连 Redis、MySQL、
#   DNS、NTP…）都可能把它当成**源端口**。这种占用在 `ss -lnt` 里**看不到监听**，
#   于是端口预检全绿，可是 bind 一定失败。
#   实测现场：53004 被一条「本地 53004 → 220:6379」的 ESTAB 连接占着，
#   ZLM 报 `Listen on :: 53004 failed`，重试无效（那条连接一直在）。
#   ⇒ 预检必须把「非监听占用」也查出来；整段落在临时范围里时还要给出处置办法。
ip_local_port_range() {
  local lo hi
  [ -r /proc/sys/net/ipv4/ip_local_port_range ] || return 0
  read -r lo hi < /proc/sys/net/ipv4/ip_local_port_range 2>/dev/null || return 0
  case "${lo}${hi}" in ''|*[!0-9]*) return 0 ;; esac
  printf '%s %s' "$lo" "$hi"
}

# nonlisten_local_ports 列出「正被非监听连接当成本地端口」的端口号（每行一个）。
# ⛔ 只收 ESTAB：TIME_WAIT 在有 SO_REUSEADDR 时照样能 bind，报出来是假警报，
#   会把现场引去追一个根本不存在的问题。
nonlisten_local_ports() {
  has_ss || return 0
  { ss -tan 2>/dev/null; ss -uan 2>/dev/null; } \
    | awk 'NR>1 && $1=="ESTAB" { n=split($4,a,":"); if (n>=2) print a[n] }' \
    | sort -u
}
# ------------------------------------------------------ 外部命令能力探测 ----

# has_pgrep 探测本机有没有 pgrep（由 procps / procps-ng 提供）。
#
# ⛔⛔ 为什么必须探测：绿色包契约是「目标机零预装」，而**最小化容器镜像
#   （python:*-slim / alpine 等）默认不带 procps ⇒ 没有 pgrep**。
#   2026-10-12 实测：容器里 ZLM 明明在 51004 监听（`ss -lntp` 可见），
#   脚本却报「ZLM 未能在预期时间内监听端口 51004」；紧接着 stop 报「已停止」
#   而 ZLM 还在跑 —— 两件怪事同源：判活与「找进程」都只靠 pgrep。
#   ⇒ pgrep 只是**择优路径**：缺了也能用 /proc 扫描拿到同样结论
#     （见 proc_pids_by_exe），所以缺 pgrep **不影响功能**，只影响速度。
has_pgrep() { command -v pgrep >/dev/null 2>&1; }

# proc_pids_by_exe 按**可执行文件绝对路径**列出本包进程的 pid（每行一个）。
#
# ⛔ 为什么不能只有 pgrep 一条路：ZLM 会**daemon 化**（自己 fork，pidfile 里
#   记的那个父进程 pid 随即失效），此时 stop 只能靠「按绝对路径找进程」兜底；
#   而没装 procps 的目标机/容器里根本没有 pgrep ⇒ 兜底整体失效 ⇒
#   **stop 说「已停止」、ZLM 却还在监听**，下次 start 反被端口预检拦下。
#   /proc 由内核提供、不需要任何外部命令，正好把这条路补上。
#   有 pgrep 时仍优先用 pgrep（一次调用，胜过遍历整个 /proc）。
proc_pids_by_exe() {
  local exe="$1" d pid p
  local exe_name="${exe##*/}"
  # ⛔⛔ 必须排除「调用者自身」：本函数的 argv 文本里可能就写着这个路径
  #   （例如 `bash -c '<脚本正文>'` 这种调用方式），不排除就会把自己算成
  #   目标进程 —— 判活恒为真、stop 直接自杀（2026-10-12 在 Linux 上跑契约
  #   测试时抓到：PIDS 里冒出来的正是测试进程自己的 pid）。
  #   $$ 是脚本主进程、$BASHPID 是当前（子）shell；命令替换会 fork 子 shell，
  #   两者 pid 不同，所以两个都要排。
  # ⛔⛔ `BASHPID` 是 **bash 4.0+ 才有的变量**，bash 3.2（老 macOS / 部分精简系统）
  #   里它不存在，而本脚本是 `set -u` ⇒ `$BASHPID` 直接 unbound variable 崩掉，
  #   进程查找恒为空 ⇒ 兜底静默失效（症状又是「stop 说停了、进程还在」）。
  #   ⇒ 一律写 `${BASHPID:-$$}`：有就用真值，没有就退回 $$（至少排掉主 shell）。
  local self_a="$$" self_b="${BASHPID:-$$}"
  # ⛔⛔ **祖先进程永远不是目标**（安全底线，与精确匹配无关）。
  #   2026-11-05 线上误杀的正是「调用者自己的父进程」：升级收尾的重启脚本
  #   用 `sh -c` 调 `ctl.sh stop-updater`，脚本是这次调用的父进程 ⇒ 单靠
  #   「排除自身」永远排不掉它。无论复核能不能用，这一条都必须生效。
  local ance="${PPID:-}"

  # _pbe_match <pid>：这个 pid 是不是**那个可执行文件本身**。
  # 返回码是三态：0 = 是；1 = 不是；2 = 复核不了（无 /proc 且 ps 不可用）。
  #
  # ⛔⛔ 2026-11-05 线上（1.1.13→1.1.17 在线升级）真踩到：原判据是「任一 argv
  #   包含该路径」，它会把 `sh -c "<脚本文本里写着该路径>"` 这种**纯文本命中**
  #   当成目标进程。而升级收尾的重启脚本恰好就是这个形状（脚本文本里写着
  #   `BIN=/…/updater/uvp-updater`）⇒ `stop-updater` 在杀助手的同时，把**发起
  #   这次重启的脚本自己**一起杀掉了；脚本死在 "image replaced" 之后，
  #   紧跟的 `start-updater` 永远没机会执行 ⇒ 升级任务记 succeeded、业务是新版，
  #   但助手没了 ⇒ 前端「服务升级」页全量 503「升级助手不可用」。
  #   ⇒ 判据从「任一 argv 包含」收紧成两级（脚本正文只出现在 `sh -c` 的 argv[1]，
  #     两级都不命中）：
  #       ① /proc/<pid>/exe 就指向它 —— 最准，argv[0] 被改写也照样成立；
  #       ② argv[0] **恰好**等于绝对路径或程序名（兼容 redis 把 argv[0] 改成 basename）。
  #   ⛔ 不能只留 ①：无 /proc 的平台（macOS）与 argv[0] 被改名的进程只能靠 ②。
  _pbe_match() {
    local p_pid="$1" p_link="" p_first=""
    if [ -L "/proc/$p_pid/exe" ]; then
      p_link="$(readlink "/proc/$p_pid/exe" 2>/dev/null || true)"
      # 可执行文件被删除/升级换掉后，内核会在这个链接末尾加 " (deleted)"。
      p_link="${p_link% (deleted)}"
      if [ -n "$p_link" ] && [ "$p_link" = "$exe" ]; then return 0; fi
    fi
    if [ -r "/proc/$p_pid/cmdline" ]; then
      # cmdline 是 NUL 分隔的 argv；只取**第一段**（argv[0]）。
      IFS= read -r -d '' p_first < "/proc/$p_pid/cmdline" || true
      case "$p_first" in
        "$exe"|"$exe_name") return 0 ;;
      esac
      return 1
    fi
    # 无 /proc 的平台（macOS）：comm 是内核记的短名（`exec -a` 改写的 argv[0]
    # 不会出现在这里），所以 comm 与 command 首段都要核一次。
    # ⛔ ps 跑不起来（受限环境/权限被拒）时返回 2 = "复核不了"，不能当成
    #   "不是目标" —— 那会让兜底静默失效（症状又回到「stop 说停了、进程还在」）。
    p_first="$(ps -o comm= -p "$p_pid" 2>/dev/null)" || return 2
    case "$p_first" in
      "$exe"|"$exe_name") return 0 ;;
    esac
    p_first="$(ps -o command= -p "$p_pid" 2>/dev/null)" || return 2
    case "$p_first" in
      "$exe"|"$exe "*) return 0 ;;
    esac
    return 1
  }

  # _pbe_self <pid>：自己/当前子 shell/直接父进程 —— 一律不算目标。
  _pbe_self() {
    if [ "$1" = "$self_a" ] || [ "$1" = "$self_b" ]; then return 0; fi
    if [ -n "$ance" ] && [ "$1" = "$ance" ]; then return 0; fi
    return 1
  }

  if has_pgrep; then
    while IFS= read -r p; do
      [ -n "$p" ] || continue
      if _pbe_self "$p"; then continue; fi
      # pgrep 只做**预筛**：真正算不算由 _pbe_match 复核（见上面的误杀事故）。
      # ⛔ `_pbe_match "$p"` 直接当 if 条件用不行 —— 非 0 退出码在 `set -e` 下
      #   会把脚本带走；必须先接住返回码再判。
      _pbe_rc=0; _pbe_match "$p" || _pbe_rc=$?
      if [ "$_pbe_rc" -eq 0 ] || [ "$_pbe_rc" -eq 2 ]; then printf '%s\n' "$p"; fi
    done < <(pgrep -f "$exe" 2>/dev/null || true)
    return 0
  fi
  for d in /proc/[0-9]*; do
    pid="${d#/proc/}"
    if _pbe_self "$pid"; then continue; fi
    _pbe_rc=0; _pbe_match "$pid" || _pbe_rc=$?
    if [ "$_pbe_rc" -eq 0 ]; then printf '%s\n' "$pid"; fi
  done
  return 0
}

# proc_alive_by_exe 该绝对路径的进程是否存在（判活用）。
proc_alive_by_exe() {
  local pids
  pids="$(proc_pids_by_exe "$1")"
  [ -n "$pids" ]
}

# proc_pids_under_root_by_name 按「**本安装根之下**的同名程序」列出 pid（每行一个）。
#
# ⛔⛔ 为什么在按绝对路径兜底之外还要这一路（2026-10-27 线上升级实测踩到）：
#   程序的实际位置会随版本切换而变：
#     首发就地布局   $ROOT/vendor/zlm/MediaServer
#     切 current 之后 $ROOT/releases/v1.1.14/vendor/zlm/MediaServer
#   而 proc_pids_by_exe 是按**当前** $ZLM_BIN 的绝对路径去匹配的 ——
#   「先把 current 切到新版本、再 restart」时，旧路径起的那只 ZLM
#   **永远匹配不到**：stop 全程报「已停止」，51004-51014 却仍被它占着，
#   紧接着 start 在端口预检处被拦下，服务停在「半停」状态
#   （1.1.13 → 1.1.14 那次就是这么中断的）。
#   ⇒ 兜底再补一路：命令行里出现 `$ROOT/` 且以 `/<程序名>` 结尾的进程。
#     ⛔ 只认**本安装根之内**，绝不能退化成「按程序名全局匹配」：
#       生产机上常挂着另一套部署的同名 MediaServer / redis-server，
#       全局匹配会把别人的服务杀掉（本包红线，见 stop_by_pidfile 注释）。
#     ⛔ 也不能只看 basename 就动手：nginx / redis 会改写自己的 argv[0]，
#       它们各自的 stop 函数走别的路（nginx -s quit / redis-cli shutdown），
#       这里命中不到反而是对的。
proc_pids_under_root_by_name() {
  local root="$1" name="$2" d pid p arg
  local self_a="$$" self_b="${BASHPID:-$$}"
  local prefix="${root%/}/"
  _purn_match() {
    # $1=candidate pid；只有「某个 argv 以 $prefix 开头且以 /$name 结尾」才算本包的。
    _purn_hit=0
    [ -r "/proc/$1/cmdline" ] || return 1
    while IFS= read -r -d '' arg; do
      case "$arg" in
        "$prefix"*)
          case "$arg" in
            */"$name") _purn_hit=1 ;;
          esac
          ;;
      esac
      if [ "$_purn_hit" = 1 ]; then break; fi
    done < "/proc/$1/cmdline" || true
    [ "$_purn_hit" = 1 ]
  }
  # ⛔ 排除自身（含命令替换 fork 出来的子 shell）：本函数的 argv 里就写着
  #   $ROOT 与程序名，不排会把调用者自己算进去 —— 判活恒为真、stop 自杀。
  # ⛔ 一律用 if 而不是 `[ ... ] || ... && continue`：后者在 set -e 下
  #   会以「条件为假」的退出码把整个脚本带走。
  if has_pgrep; then
    while IFS= read -r p; do
      [ -n "$p" ] || continue
      if [ "$p" = "$self_a" ] || [ "$p" = "$self_b" ]; then continue; fi
      if _purn_match "$p"; then printf '%s\n' "$p"; fi
    done < <(pgrep -f "$name" 2>/dev/null || true)
    return 0
  fi
  for d in /proc/[0-9]*; do
    pid="${d#/proc/}"
    if [ "$pid" = "$self_a" ] || [ "$pid" = "$self_b" ]; then continue; fi
    if _purn_match "$pid"; then printf '%s\n' "$pid"; fi
  done
  return 0
}

# note_no_pgrep_once 缺 pgrep 时提示**一次**（轮询里会被反复调用，不能刷屏）。
# 这是「告知」不是「告警」：功能不受影响，只是走了 /proc 慢路径。
_no_pgrep_noted=""
note_no_pgrep_once() {
  if has_pgrep; then return 0; fi
  [ -z "$_no_pgrep_noted" ] || return 0
  _no_pgrep_noted=1
  log "ℹ️  本机没有 pgrep（未装 procps/procps-ng），已改用 /proc 扫描识别本包进程。
     · 功能不受影响，仅在进程数极多的机器上略微变慢。
     · 想走更快的路径可安装：apt install procps（Debian/Ubuntu）或 yum install procps-ng（RHEL/CentOS/麒麟）。"
}

# ---------------------------------------------------------- 进程兜底查找 ----

# stop_by_pidfile 先按 pid 文件停；**停不掉时按可执行文件绝对路径兜底**。
#
# ⛔⛔ 为什么必须有兜底（实测踩过）：pid 文件在 run/ 目录里，而 run/ 会随
#   「rm -rf 后重新解压」一起消失 —— 此时进程还活着（它持有的是已删除的目录），
#   pid 文件却没了，stop 就**静默地什么都不停**，用户以为停了其实还在跑。
#   症状是：重启后端口被占⇒ 新进程起不来，而 stop 全程报「已停止」。
#
# ⛔ 匹配必须用**绝对路径 + pgrep -f**，且要排除 grep 自身。
#   只按进程名匹配会误杀别人的同named 进程（这台机器上就有别人的 redis-server /
#   MediaServer 在跑，见验收记录）；按绝对路径只命中本包启动的。
stop_by_pidfile() {
  local pid_file="$1" exe_path="$2" label="$3"
  local pid=""
  # 程序名（用于第三路兜底）；用参数展开而不是 basename，精简系统不保证有 coreutils。
  local exe_name="${exe_path##*/}"
  if [ -f "$pid_file" ]; then
    pid="$(cat "$pid_file")"
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
      for _ in $(seq 1 40); do
        kill -0 "$pid" 2>/dev/null || break
        sleep 0.25
      done
      kill -0 "$pid" 2>/dev/null && kill -KILL "$pid" 2>/dev/null || true
    fi
    rm -f "$pid_file"
    # ⛔⛔ pid 已失效时**不能直接 return** —— 必须继续往下走兜底。
    #   实测踩过：ZLM 会 **daemon 化**（自己 fork，ppid 变成 1），
    #   start_zlm 里 `echo $!` 记到的是那个短命的父进程 pid。
    #   ⇒ 第一次 stop 时 kill -0 <父pid> 已失败 ⇒ 原实现直接 return 0，
    #     而**真正在监听端口的 ZLM 永远停不掉**，
    #     症状是「stop 说已停止、端口还占着、再 start 被端口预检拦下」。
    #   ⇒ pid 文件的 pid 失效**不等于**服务停了，两种情况要分开处理。
  fi

  # 兜底：pid 文件不在、或里面那个 pid 已失效 ⇒ 按绝对路径找本包启动的进程
  #
  # ⛔⛔ 匹配用「路径**出现在**命令行里」而不是「路径**开头**」。
  #   实测 redis 被自己的守护逻辑改写了 argv[0]：
  #     /path/bin/redis-server  →  实际 cmdline 是「redis-server 127.0.0.1:16380」
  #   （只剩 basename），所以 ^绝对路径 锚定匹配不到，兜底静默失效 ——
  #   而症状又是「stop 说停了、进程还在」。
  #   ⇒ 去掉 ^ 锚定；安全性靠绝对路径本身足够独特来保证。
  if [ -n "$exe_path" ] && [ -x "$exe_path" ]; then
    local found
    # ⛔⛔ 这里**不能**依赖 pgrep 是否存在：ZLM daemon 化后 pidfile 里的 pid 失效，
    #   按路径找进程就是唯一的希望；而目标机（容器/精简系统）没装 procps 时没有
    #   pgrep ⇒ 原实现直接「找不到就走人」⇒ stop 报「已停止」而进程还活着，
    #   下次 start 反被端口预检拦下（2026-10-12 容器实测）。
    #   proc_pids_by_exe 在缺 pgrep 时改读 /proc，两种环境都能拿到结果。
    # ⛔ 必须带 `|| true`：**"没找到进程"是这里的正常情况**（服务本来就没跑），
    #   而 pgrep 无匹配时退出码是 1，`var="$(cmd)"` 这条赋值语句的退出码
    #   就等于 cmd 的⇒ `set -e` 直接把整个脚本杀掉。
    #   实测症状：stop **零输出、退出码 1**，而且恰好停在"兜底什么都没找到"这条路
    #   —— 也就是说**越是该静默的情况，它越会崩**。
    found="$(proc_pids_by_exe "${exe_path}" || true)"
    if [ -n "${found//$'\n'/ }" ]; then
      log "${label} 的 pid 文件缺失，按可执行路径找到遗留进程（${found//$'\n'/ }），正在停止"
      # shellcheck disable=SC2086  # found 是换行分隔的 pid 列表，需按 IFS 分词
      kill -TERM $found 2>/dev/null || true
      for _ in $(seq 1 40); do
        proc_alive_by_exe "${exe_path}" || break
        sleep 0.25
      done
      local still
      still="$(proc_pids_by_exe "${exe_path}" || true)"
      if [ -n "$still" ]; then
        # shellcheck disable=SC2086  # 同上，仍是换行分隔的 pid 列表
        kill -KILL $still 2>/dev/null || true
      fi
    fi
  fi

  # ---- 第三路兜底：同名程序，但跑在「切换前的路径」上 ----
  #
  # ⛔⛔ 判据是「命令行里出现 $ROOT/ 且以 /<程序名> 结尾」，不是「程序名相同」：
  #   上面两路都按**当前** $exe_path 匹配，而版本切换会让路径整体搬家
  #   （$ROOT/vendor/... → $ROOT/releases/v1.1.14/vendor/...）。
  #   实测症状（2026-10-27 升级 1.1.14）：stop 报「已停止」，ZLM 仍占 51004-51014，
  #   随后的 start 在端口预检直接失败，服务停在半停状态。
  #   ⛔ 末尾必须复核，仍然活着就**明说**：这一路的全部价值就在于
  #     「不能再让 stop 平静地撒谎」，只 kill 不校验等于没修。
  if [ -n "$exe_name" ]; then
    local stale
    stale="$(proc_pids_under_root_by_name "$ROOT" "$exe_name" || true)"
    if [ -n "${stale//$'\n'/ }" ]; then
      log "${label} 有进程运行在切换前的路径上（${stale//$'\n'/ }），按安装根兜底停止"
      # shellcheck disable=SC2086  # stale 是换行分隔的 pid 列表
      kill -TERM $stale 2>/dev/null || true
      for _ in $(seq 1 40); do
        stale="$(proc_pids_under_root_by_name "$ROOT" "$exe_name" || true)"
        if [ -z "$stale" ]; then break; fi
        sleep 0.25
      done
      if [ -n "$stale" ]; then
        # shellcheck disable=SC2086  # 同上
        kill -KILL $stale 2>/dev/null || true
        sleep 0.2
      fi
      local left
      left="$(proc_pids_under_root_by_name "$ROOT" "$exe_name" || true)"
      if [ -n "$left" ]; then
        log "⚠️  ${label} 仍无法停止（${left//$'\n'/ }）—— 下一个 start 很可能因端口被占而失败"
        det "　　手工确认：ps -o pid,cmd -p ${left//$'\n'/,}"
      else
        ok "${label} 已停止（含切换前路径上的进程）"
      fi
    fi
  fi
}

# ------------------------------------------------------ 主机防火墙代理 ----
#
# 就绪判据 = **socket 文件存在**（`-S`），不探端口、不看 pid：
#   代理是 socket 服务，socket 建好了就说明 nft 表也建成了（它先建表再 listen）。

firewall_agent_healthy() { [ -S "$FIREWALL_AGENT_SOCKET" ]; }

# 单元名与 uvp-gb28181-service-install.sh 里的 FIREWALL_UNIT_NAME 必须逐字一致。
FIREWALL_AGENT_UNIT_NAME="uvp-gb28181-firewall-agent.service"

firewall_agent_systemd_managed() {
  command -v systemctl >/dev/null 2>&1 || return 1
  systemctl is-active --quiet "$FIREWALL_AGENT_UNIT_NAME" 2>/dev/null
}

start_firewall_agent() {
  if [ ! -x "$FIREWALL_AGENT_BIN" ]; then
    # 包不完整/旧包：不阻断启动。但必须说出来，否则现场只会看到页面"主机防火墙 降级"，
    # 完全不知道是包里没这个东西。
    det "未随包提供主机防火墙代理（${FIREWALL_AGENT_BIN}），内核级封禁不可用"
    return 0
  fi
  if firewall_agent_healthy; then
    ok "主机防火墙代理已在运行（socket ${FIREWALL_AGENT_SOCKET}）"
    return 0
  fi

  # ⛔ 非 root 只提示、不失败、也不偷偷 sudo：
  #   exec 模式下 sudo 要密码会直接失败（`a terminal is required`），
  #   而且交互式弹密码会把 `start | tail` 这类用法挂死。
  if [ "$(id -u)" -ne 0 ]; then
    det "主机防火墙代理未启动：需要 root（nftables）—— 保护模式仅在应用层生效"
    det "  启用内核级封禁：sudo ./uvp-gb28181-service-install.sh --firewall-only"
    return 0
  fi

  # ⛔ 不重置 nft 表：代理自己按 DetectNftConfig 对齐（删表重建在它内部做）。
  # ⛔ 日志独立一份：它和 backend.log 混在一起时，排障会互相干扰。
  # ⛔ 追加而非截断：重启后要能看到「上一次代理为什么没起来」。
  append_log_boundary "$FIREWALL_AGENT_LOG" "防火墙代理启动"
  "$FIREWALL_AGENT_BIN" \
    --socket "$FIREWALL_AGENT_SOCKET" \
    --sip-port "$SIP_PORT" \
    --allowlist "$FIREWALL_AGENT_ALLOWLIST" \
    >>"$FIREWALL_AGENT_LOG" 2>&1 </dev/null &
  echo $! > "$FIREWALL_AGENT_PID_FILE"

  for _ in $(seq 1 50); do
    if firewall_agent_healthy; then
      ok "主机防火墙代理启动成功（socket ${FIREWALL_AGENT_SOCKET}，SIP ${SIP_PORT}）"
      return 0
    fi
    if [ -f "$FIREWALL_AGENT_PID_FILE" ]; then
      local pid; pid="$(cat "$FIREWALL_AGENT_PID_FILE")"
      if ! kill -0 "$pid" 2>/dev/null; then
        rm -f "$FIREWALL_AGENT_PID_FILE"
        break
      fi
    fi
    sleep 0.2
  done

  # ⛔ 代理起不来**绝不能 fail 整套启动**：平台核心功能不依赖它，只是少一层内核封禁。
  #   但必须把原因摆在屏幕上（通常是目标机没装 nftables，或 nft 版本不认 inet 表）。
  log "⚠️  主机防火墙代理未能启动，最后 10 行日志："
  tail -10 "$FIREWALL_AGENT_LOG" >&2 || true
  det "常见原因：目标机没装 nftables（nft 命令缺失）或当前内核不支持 inet 表"
  det "影响：保护/严格模式只在应用层生效，页面显示「主机防火墙 降级」"
  return 0
}

stop_firewall_agent() {
  # ⛔ 由 systemd 托管时**不许动**：那是 root 单元（uvp-gb28181-firewall-agent.service），
  #   本脚本通常以普通用户跑，kill 不掉它；更糟的是下面 `rm -f socket` 会把**正在
  #   运行**的代理的 socket 摘掉（探测只看文件存在）⇒ 后端误判"代理没了"，
  #   而进程还活着、规则还在，状态与事实完全对不上。
  if firewall_agent_systemd_managed; then
    log "主机防火墙代理由 systemd 托管（${FIREWALL_AGENT_UNIT_NAME}），stop 不处理它"
    return 0
  fi
  stop_by_pidfile "$FIREWALL_AGENT_PID_FILE" "$FIREWALL_AGENT_BIN" "主机防火墙代理"
  # ⛔ 杀不掉就别摘 socket：代理是 root 起的、本脚本是普通用户时 kill 会失败，
  #   此时删掉 socket 只会让进程变成"还在跑但没人连得上"，状态与事实彻底脱节。
  if proc_alive_by_exe "$FIREWALL_AGENT_BIN"; then
    log "⚠️ 主机防火墙代理仍在运行（多半是 root 启动的）—— 请用 sudo $0 stop 停止"
    return 0
  fi
  # 残留 socket 会让后端误判"代理在跑"（探测只看文件存在），必须清掉。
  rm -f "$FIREWALL_AGENT_SOCKET"
}

# serve_firewall_agent 以前台方式跑代理，供 systemd 的 root 单元调用。
#
# ⛔⛔ 为什么单元不直接 ExecStart=<绝对路径>/bin/uvp-firewall-agent：
#   绿色包升级后程序在 releases/<task_id>/bin（`current` 软链指向它），首发版本的
#   ROOT/bin 会被换掉、旧 release 目录还可能被清 ⇒ 写死的绝对路径迟早指向不存在的文件，
#   而 systemd 的表现只是「启动失败」，看不出是升级导致的。
#   走本子命令 = 与升级助手（serve-updater）同一套路：路径由 ctl 在**每次启动时**解析。
# ⛔ 必须 exec：Type=simple 跟踪的进程要是代理本身，隔一层 shell 会误判"已退出"。
serve_firewall_agent() {
  [ -x "$FIREWALL_AGENT_BIN" ] || fail "找不到主机防火墙代理：${FIREWALL_AGENT_BIN}"
  ensure_dirs
  exec "$FIREWALL_AGENT_BIN" \
    --socket "$FIREWALL_AGENT_SOCKET" \
    --sip-port "$SIP_PORT" \
    --allowlist "$FIREWALL_AGENT_ALLOWLIST"
}

# ---------------------------------------------------------------- Redis ----

redis_healthy() {
  if [ "${REDIS_MODE:-bundled}" = external ]; then
    "$SETUP_BIN" redis-check --yml "$CONF" >/dev/null 2>&1
    return
  fi
  "$REDIS_CLI" -h "$REDIS_BIND" -p "$REDIS_PORT" ping 2>/dev/null | grep -q PONG
}

start_redis() {
  if [ "${REDIS_MODE:-bundled}" = external ]; then
    local endpoint
    endpoint="$("$SETUP_BIN" redis-check --yml "$CONF")" || fail "外接 Redis 不可用，请检查 config/config.yml"
    ok "外接 Redis 连接成功（${endpoint}）"
    return 0
  fi
  if redis_healthy; then
    log "Redis 已在运行（端口 ${REDIS_PORT}）"
    return 0
  fi
  [ -x "$REDIS_BIN" ] || fail "找不到可执行的 $REDIS_BIN"

  # ⛔ AOF 必须开：默认快照策略下，Redis 被 kill -9 时最多丢 1 分钟数据。
  #   平台的登录态、字典缓存都在里面，重启丢数据 = 用户要重新登录且功能异常。
  # ⛔ 追加而非截断：Redis 起不来时，上一次的退出原因就在这个文件里。
  append_log_boundary "$REDIS_LOG" "Redis 启动"
  "$REDIS_BIN" \
    --port "$REDIS_PORT" \
    --bind "$REDIS_BIND" \
    --dir "$DATA/redis" \
    --appendonly yes \
    --appendfsync everysec \
    --save '' \
    --daemonize no \
    --protected-mode yes \
    >>"$REDIS_LOG" 2>&1 &
  echo $! > "$REDIS_PID_FILE"

  # ⛔ 用轮询而不是 sleep：慢机器上固定 sleep 3s 可能不够，
  #   而本机（容器/慢盘）固定 sleep 又白等。
  for _ in $(seq 1 50); do
    if redis_healthy; then
      ok "Redis 启动成功（端口 ${REDIS_PORT}）"
      return 0
    fi
    sleep 0.2
  done

  log "Redis 启动超时，最后 20 行日志："
  tail -20 "$REDIS_LOG" >&2 || true
  fail "Redis 未能启动"
}

stop_redis() {
  if [ "${REDIS_MODE:-bundled}" = external ]; then
    log "外接 Redis 由管理员维护"
    return 0
  fi
  # ⛔ SIGTERM 而非 kill -9：Redis 收到 SIGTERM 会先执行最后的 AOF flush
  #   再退出；kill -9 会留下需要下次启动回放的 AOF 文件。
  stop_by_pidfile "$REDIS_PID_FILE" "$REDIS_BIN" "Redis"
}

# --------------------------------------------------------------- 后端 ----

backend_healthy() {
  # 用端口探测而不是 PID 文件：进程活着但端口没起来同样是不能用。
  # curl 可能没装，这里用 bash 的 /dev/tcp（无需外部依赖）。
  (exec 3<>"/dev/tcp/127.0.0.1/$HTTP_PORT") 2>/dev/null && exec 3<&- 3>&- && return 0
  return 1
}

start_backend() {
  if backend_healthy; then
    log "后端已在运行（端口 ${HTTP_PORT}）"
    return 0
  fi
  [ -x "$SERVER_BIN" ] || fail "找不到可执行的 $SERVER_BIN"
  [ -f "$CONF" ]    || fail "找不到配置文件 $CONF"
  [ -f "$ACTIVE_ROOT/version.json" ] || fail "找不到 version.json（后端启动会读它，缺了日志里全是噪音）"

  # ---- 把「后端要读的环境变量」从 config.env 显式导出到子进程 ----
  #
  # ⛔⛔ 为什么必须显式导出：`read_env_file` 只是**按需取值**，
  #   `config.env` 里的东西并不会自动成为进程环境变量 ——
  #   而 SIP 报文诊断的加密密钥是走 `os.Getenv(envName)` 读的（trace/crypto.go），
  #   不导出 ⇒ 后端永远读不到 ⇒ 报文诊断无法落库（fail-closed，不存明文，但功能不可用）。
  #
  # ⛔ 键名与 config.yml 里的 `gb28181.trace.encryption_key_env` **必须一致**，
  #   这里只认这一条 —— 别顺手加更多变量：config.env 是明文文件，
  #   往里放不该落盘的东西会随包分发。
  #
  # 用法（config.env 里加一行，重启即生效）：
  #   UVP_SIP_TRACE_ENCRYPTION_KEY=<32 字节，原文 / base64 / hex 均可>
  # 密钥缺失时的表现：报文诊断整体不落库（安全，但菜单点进去是空的）。
  SIP_TRACE_KEY_ENV="UVP_SIP_TRACE_ENCRYPTION_KEY"
  sip_trace_key="$(read_env_file "$SIP_TRACE_KEY_ENV")"
  if [ -n "$sip_trace_key" ]; then
    export "$SIP_TRACE_KEY_ENV=$sip_trace_key"
  fi

  # ---- OpenAPI 主密钥 ----
  #⛔ 同一个坑（read_env_file 只是按需取值、不会让 config.env 成为进程环境变量）。
  #   后端用 os.Getenv 读它，缺失时 OpenAPI 装配直接 ErrUnavailable ⇒ 客户端页 503，
  #   而报错**不说是哪一道检查没过**。格式：32 字节**无填充 base64url**。
  OPENAPI_MASTER_KEY_ENV="UVP_OPENAPI_MASTER_KEY"
  openapi_master_key="$(read_env_file "$OPENAPI_MASTER_KEY_ENV")"
  if [ -n "$openapi_master_key" ]; then
    export "$OPENAPI_MASTER_KEY_ENV=$openapi_master_key"
  fi
  export UVP_STANDALONE_ROOT="$ROOT"
  export UVP_VERSION_PATH="$ACTIVE_ROOT/version.json"
  export UVP_UPDATER_SOCKET="$UPDATER_SOCKET"
  export UVP_UPDATER_STATE="$UPDATER_STATE"
  export UVP_UPDATER_GATE_PATH="$UPDATER_GATE_PATH"
  # 级联抓拍没有浏览器 HTTP 请求可反推入口；这里仅告知后端设备应使用的
  # nginx 明文监听端口，具体地址仍由后端按已注册的 SIP 本地接入地址解析。
  export UVP_DEVICE_HTTP_PORT="$NGINX_HTTP_PORT"
  # ⛔ 必须把**包内**的 socket 路径告诉后端：它默认找 /run/uvp/firewall-agent.sock
  #   （那是 systemd/compose 交付的约定），绿色包把代理放在 run/ 下。
  #   漏了这一行 ⇒ 后端连不上代理 ⇒ 页面永远显示「主机防火墙 降级」，
  #   而 ctl 这边明明显示代理启动成功。
  export UVP_GB28181_FIREWALL_SOCKET="$FIREWALL_AGENT_SOCKET"

  # ⛔⛔ 追加，不是截断：单箭头 `>` 会在每次 start 时把历史清掉（详见 append_log_boundary）。
  local backend_log_ver=""
  if [ -f "$ACTIVE_ROOT/version.json" ]; then
    backend_log_ver="$(grep -m1 '"version"' "$ACTIVE_ROOT/version.json" 2>/dev/null | cut -d'"' -f4 || true)"
  fi
  append_log_boundary "$BACKEND_LOG" "后端启动（版本 ${backend_log_ver:-未知}）"

  # ⛔ 绝不能关掉子 shell 的 stdio：`uvp-gb28181-ctl.sh start | tail` 这类用法会永远挂住
  #   （孤儿子 shell 攥着管道的写端），看起来像「启动卡死」。实测挂过 10 分钟以上。
  ( "$SERVER_BIN" >>"$BACKEND_LOG" 2>&1 </dev/null & echo $! > "$BACKEND_PID_FILE" ) >/dev/null 2>&1

  for _ in $(seq 1 150); do
    if backend_healthy; then
      ok "后端启动成功（端口 ${HTTP_PORT}）"
      return 0
    fi
    # 进程已死就别再等了
    if [ -f "$BACKEND_PID_FILE" ]; then
      local pid; pid="$(cat "$BACKEND_PID_FILE")"
      if ! kill -0 "$pid" 2>/dev/null; then
        log "后端进程已退出，最后 30 行日志："
        tail -30 "$BACKEND_LOG" >&2 || true
        rm -f "$BACKEND_PID_FILE"
        fail "后端启动失败（详见 ${BACKEND_LOG}）"
      fi
    fi
    sleep 0.2
  done

  log "后端启动超时，最后 30 行日志："
  tail -30 "$BACKEND_LOG" >&2 || true
  fail "后端未能在预期时间内监听端口 $HTTP_PORT"
}

stop_backend() {
  # ⛔ 一定要给足优雅退出时间：进程退出时要 flush SQLite 的 WAL、关闭 Redis
  #   连接。SIGKILL 会留下 -wal/-shm（下次启动能恢复，但期间数据处于
  #   「已提交、未 checkpoint」状态，出问题时难排查）。
  stop_by_pidfile "$BACKEND_PID_FILE" "$SERVER_BIN" "后端"
}

migrate_backend() {
  check_preconditions
  [ -x "$SERVER_BIN" ] || fail "找不到后端可执行文件：$SERVER_BIN"
  # Keep database migration in the application migration runner. The updater
  # invokes this fixed subcommand only after the service has stopped; it never
  # accepts SQL, paths, or command text from the upgrade request.
  ensure_database
  sync_ports_into_config
  "$SETUP_BIN" zlm-record-path --root "$ROOT" || fail "保留 ZLM 录像目录失败"
  export UVP_STANDALONE_ROOT="$ROOT"
  export UVP_VERSION_PATH="$ACTIVE_ROOT/version.json"
  export UVP_UPDATER_STATE="$UPDATER_STATE"
  export UVP_UPDATER_GATE_PATH="$UPDATER_GATE_PATH"
  export UVP_GB28181_FIREWALL_SOCKET="$FIREWALL_AGENT_SOCKET"
  log "执行应用迁移"
  "$SERVER_BIN" -migrate-up
}

# ---------------------------------------------------------------- 入口 ----

check_preconditions() {
  ensure_dirs
  # ⛔ 架构要**两头都查**，缺一头都会在现场留一个难懂的症状：
  #   ① 宿主 uname -m 必须落在本包支持的两族里（x86_64 / aarch64）；
  #   ② 包内后端二进制的 ELF e_machine 必须与宿主一致 —— 拿错架构的包时，
  #      后端起不来只会打一行 `Exec format error`，没人会往"包拿错了"想。
  #      e_machine 在 ELF 头 offset 18（2 字节，小端）：3e00=x86-64，b700=AArch64。
  #      od 读不到时（缺 coreutils 等）**只跳过 ②**，不让它把 ① 的正确判断变成误报。
  local host_arch want_elf pkg_elf
  host_arch="$(uname -m)"
  case "$host_arch" in
    x86_64|amd64)  want_elf="3e00" ;;
    aarch64|arm64) want_elf="b700" ;;
    *) fail "本包只支持 x86_64 / aarch64，当前架构 ${host_arch}" ;;
  esac
  if [ -r "$SERVER_BIN" ]; then
    pkg_elf="$(od -An -tx1 -j18 -N2 "$SERVER_BIN" 2>/dev/null | tr -d ' \n')"
    if [ -n "$pkg_elf" ] && [ "$pkg_elf" != "$want_elf" ]; then
      fail "包内后端二进制的 ELF 架构（e_machine=0x${pkg_elf}）与本机（${host_arch}）不匹配 —— 是不是拿错了架构的包？"
    fi
  fi
  [ -f "$CONF" ] || fail "缺少 $CONF —— 解压是否完整？"
  check_setup_bin
}

# check_setup_bin 确认包内安装助手可用。
#
# ⛔ 它是启动链上**唯一**的外部能力来源（建库/端口同步/secret/证书/重置口令），
#   缺了就等于整个包不可用，必须在开动任何组件之前说清楚 —— 而不是等到
#   "页面能开、登录报 no such table" 才让人去猜。
# ⛔ 不能给它 chmod +x 兜底：目标机若挂载了 noexec（不少政企的安全基线会这么做），
#   chmod 之后照样不能执行，反而把真因藏起来。这里只报清楚。
check_setup_bin() {
  [ -f "$SETUP_BIN" ] || fail "缺少 ${SETUP_BIN} —— 包不完整（请重新解压整个压缩包）"
  [ -x "$SETUP_BIN" ] || fail "${SETUP_BIN} 没有执行权限 —— 多半是解压工具丢了权限位。
      请执行：chmod +x ${SETUP_BIN} 后重试"
}

# ------------------------------------------------------------ nginx ----
# nginx 托管前端并终止 HTTPS；设备通过 nginx 的明文入口访问后端，后端仍是
# 仅本机可达的纯 HTTP @BACKEND_PORT@。
NGINX_DIR="$VENDOR/nginx"
NGINX_BIN="$NGINX_DIR/sbin/nginx"
NGINX_CONF="$RUN/nginx.conf"
NGINX_PID_FILE="$RUN/nginx.pid"
NGINX_LOG="$LOGS/nginx.log"
NGINX_CONF_TEMPLATE="$NGINX_DIR/conf/nginx.conf.template"
# Certificates belong to the installation, not an interchangeable release.
NGINX_CRT="$ROOT/vendor/nginx/conf/uvp.crt"
NGINX_KEY="$ROOT/vendor/nginx/conf/uvp.key"

# HTTPS 端口：给客户换端口时只改这里（同时也在 config.env 里）
#
# ⛔⛔ 2026-10-19 端口重排（老板定）：**HTTP 51000 / HTTPS 51001**。
#   上一版正好相反（HTTPS 51000 / HTTP 51001）。换回来不是为了好看：
#   客户拿到的地址里 51000 是最短最好记的那个，明文是默认入口，
#   该给它。⇒ 两个默认值**成对**改，只改一个就等于让两个 listen 抢同一端口。
NGINX_HTTPS_PORT_DEFAULT=51001
NGINX_HTTP_PORT_DEFAULT=51000
NGINX_HTTPS_PORT="${UVP_HTTPS_PORT:-$(read_port_env UVP_HTTPS_PORT)}"
NGINX_HTTPS_PORT="${NGINX_HTTPS_PORT:-$NGINX_HTTPS_PORT_DEFAULT}"
# ⛔ 默认不开 HTTPS：新装的管理页走明文 HTTP，由管理员在「系统配置 → HTTPS」
#   里自行开启。后端 uvp-setup https-render 首次启动会把这份默认落盘到
#   data/https/settings.json，之后的启停与端口规划都以落盘值为准。
#   （存量实例已落盘的不受影响；不要为了"默认开"改回 1。）
NGINX_HTTPS_ENABLED=0
if [ -f "$DATA/https/settings.json" ]; then
  # ⛔ 分两条语句：写成一整行时命令替换的退出码会被 read 吞掉，
  #   配置文件坏掉也会"读成 0 0"继续往下跑，最后 nginx 去监听 0 号端口。
  _https_state="$("$SETUP_BIN" https-state --root "$ROOT" --default-port "$NGINX_HTTPS_PORT")" \
    || fail "读取 HTTPS 配置失败（${DATA}/https/settings.json）"
  read -r NGINX_HTTPS_ENABLED NGINX_HTTPS_PORT <<< "$_https_state"
fi
# ⛔⛔ 变量名必须与后端的 UVP_HTTP_PORT 区分开。实测踩过：nginx 的明文端口
#   曾经也叫 UVP_HTTP_PORT，于是后端设 8390 时nginx 也去 bind 8390 ⇒
#   `bind() to 0.0.0.0:8390 failed: Address already in use`，
#   而报错完全看不出是「两个组件抢同一个端口」。
NGINX_HTTP_PORT="${UVP_NGINX_HTTP_PORT:-$(read_port_env UVP_NGINX_HTTP_PORT)}"
NGINX_HTTP_PORT="${NGINX_HTTP_PORT:-$NGINX_HTTP_PORT_DEFAULT}"

# ---- 存量实例的 HTTPS 端口迁移（端口重排的一次性收尾）----
#
# ⛔⛔ 为什么必须有这一段：`data/https/settings.json` 在**首次启动时无条件落盘**
#   （httpsconfig.RenderStartup），存量实例里存的是上一版的 HTTPS 端口 51000。
#   而 51000 现在成了本包的**明文 HTTP 端口** ⇒ 两个 listen 抢同一端口：
#     · HTTPS 开着   → nginx `duplicate listen` / bind 失败，页面直接打不开；
#     · HTTPS 关着   → Render 把两段都渲染成 51000，同样重复。
#   若交给 https-render 报错，客户看到的是「HTTPS 端口不能与 HTTP 端口相同」，
#   完全指不到"升级导致的"这一层。⇒ 在读出来之后、渲染 nginx 之前就地纠正。
#
# ⛔ 只在**落盘端口 == 本包明文端口**时才动：这是唯一无法共存的组合。
#   用户手工设过别的值（如 8443）一律不碰 —— 那是他的选择，不是历史残留。
if [ "$NGINX_HTTPS_PORT" = "$NGINX_HTTP_PORT" ]; then
  log "HTTPS 端口 ${NGINX_HTTPS_PORT} 与本包明文端口相同（旧版遗留），自动迁移到 ${NGINX_HTTPS_PORT_DEFAULT}"
  "$SETUP_BIN" https-repair-port --root "$ROOT" \
    --conflict "$NGINX_HTTP_PORT" --fallback "$NGINX_HTTPS_PORT_DEFAULT" \
    || fail "HTTPS 端口迁移失败（${DATA}/https/settings.json）—— 两个监听不能同端口"
  NGINX_HTTPS_PORT="$NGINX_HTTPS_PORT_DEFAULT"
fi

# ⛔ nginx 的目录与端口**只在上面那段定义一次**，此处不再重复
#   （原有一份完全相同的目录变量定义块，2026-10-10 删除）。
# ⛔ nginx 端口只在上面「# ---- nginx ----」段里定义一次。
# ⛔⛔ 这里曾有过第二组定义（旧版 443/80，且用 UVP_HTTP_PORT 而非
#   UVP_NGINX_HTTP_PORT）—— bash 里**后定义覆盖先定义**，于是：
#   ① nginx 的明文端口被读成**后端**的端口（UVP_HTTP_PORT）；
#   ② 改了 30000/30001 的新默认值被这组旧的重新盖回 443/80。
#   症状是「明明改了端口，nginx 还是绑443/80」且毫无提示。
#   ⇒ 端口变量必须单点定义；要改就改那一处。

# ------------------------------------------------------------ nginx ----

# resolve_nginx_worker 决定 nginx 的 `user` 指令该写什么（返回「用户 组」两个名字）。
#
# ⛔⛔ 为什么必须显式声明、且必须把**组**也写出来：
#   源码编译的 nginx 默认 user/group 都是 nobody，运行期按**名字**解析；
#   而 Debian 系（Ubuntu / 统信 UOS）里 nobody 用户的**主组叫 nogroup**，
#   系统里根本没有 nobody 这个组 ⇒ 报 `getgrnam("nobody") failed`，nginx 起不来。
#   现场症状极具误导性：ZLM / Redis / 后端全部正常，**只有 nginx 挂**。
# ⛔ 只写 `user nobody;` 同样不行：nginx 在只给一个参数时会去查
#   「与用户同名的组」（不是该用户的主组），Debian 上照样失败（2026-10-11 实测）。
# ⇒ 用 `id -gn` 问出该用户**实际的主组名**填进去，跨发行版通用：
#     RPM 系（openEuler/麒麟）  → nobody 的主组是 nobody  ⇒ `user nobody nobody;`
#     Debian 系（Ubuntu/UOS）   → nobody 的主组是 nogroup ⇒ `user nobody nogroup;`
# ⛔ 不要"猜"发行版再分支 —— 同一发行版不同版本也可能不一样，问系统才是准的。
resolve_nginx_worker() {
  local u grp
  for u in nobody nginx www-data daemon; do
    grp="$(id -gn "$u" 2>/dev/null)" || continue
    [ -n "$grp" ] || continue
    printf '%s %s' "$u" "$grp"
    return 0
  done
  return 1
}

# --------------------------------------- nginx 静态目录可达性（阶段 1）----
# ⛔⛔ 背景（2026-12-04 客户现场，Ubuntu 24）：包解压在 /root/work/uvp/... 下，
#   而 /root 默认 drwx------，nginx 的 worker 却是 nobody:nogroup ⇒ **连路径都
#   穿不过**，浏览器打开只有 403 白页（logs/nginx-error.log 满屏
#   `stat(.../resource/public/) failed (13: Permission denied)`）。
#   最坑的是 status 只验「进程在跑 + 端口在听」⇒ 全绿却打不开，客户只能看到 403。
#   ⇒ 阶段 1 就验「worker 身份到底看不看得见首页」，能修的就地修。
# ⛔ 与 check_updater_trusted_paths 同一个口径：**自己的地盘自己修，别人的只报**。
#   「自己的」= 出问题那层的属主是 root（我们也是 root）。安装根一旦落在
#   /home/<某人> 下，绝不去改别人的家目录 —— 那是比"装不上"严重得多的事故。
# ⛔ 只加 other 的 **x**（穿越），绝不加 r（列目录），改完在启动输出里明说改了什么。

# nginx_worker_run 以 nginx 运行账号执行一条命令。
# 返回 0=命令成功；1=命令失败（正是要判的"看不见"）；2=无法降权（判不了）。
# ⛔ 不用 `sudo -u`：绿色包目标机不保证装 sudo；setpriv/runuser 均为 util-linux 自带。
nginx_worker_run() {
  local pair u uid gid
  pair="$(resolve_nginx_worker 2>/dev/null || true)"
  [ -n "$pair" ] || return 1
  read -r u _ <<<"$pair" || true
  [ -n "$u" ] || return 1
  uid="$(id -u "$u" 2>/dev/null || true)"
  [ -n "$uid" ] || return 1
  # worker 本身就是 root 时不存在"看不见"，不必降权（也不该降）。
  if [ "$uid" = "0" ]; then "$@"; return $?; fi
  gid="$(id -g "$u" 2>/dev/null || true)"
  if command -v setpriv >/dev/null 2>&1; then
    # ⛔ 先带 --clear-groups（等同 worker 的真实附加组环境）。CentOS 7 的
    #   util-linux 2.23 没有这个开关 ⇒ 退一步只降 uid/gid。
    if setpriv --reuid="$uid" --regid="${gid:-$uid}" --clear-groups "$@" 2>/dev/null; then
      return 0
    fi
    if setpriv --reuid="$uid" --regid="${gid:-$uid}" "$@" 2>/dev/null; then
      return 0
    fi
    return 1
  fi
  if command -v runuser >/dev/null 2>&1; then
    runuser -u "$u" -- "$@" 2>/dev/null && return 0
    return 1
  fi
  return 2
}

# nginx_first_untraversable <目录>：从 / 逐层往下，打印第一个 worker 穿不过的目录。
# 返回 0=找到了（已打印）；1=每层都能穿；3=判不了（本机无法降权）。
nginx_first_untraversable() {
  local target="$1" rest acc="" part rc
  rest="${target#/}"
  while [ -n "$rest" ]; do
    part="${rest%%/*}"
    if [ "$part" = "$rest" ]; then rest=""; else rest="${rest#*/}"; fi
    [ -n "$part" ] || continue
    acc="$acc/$part"
    rc=0
    nginx_worker_run test -x "$acc" || rc=$?
    case "$rc" in
      0) ;;
      2) return 3 ;;
      *) printf '%s' "$acc"; return 0 ;;
    esac
  done
  return 1
}

ensure_nginx_can_serve() {
  local idx="$ACTIVE_ROOT/resource/public/index.html"
  local tmpdir="$ROOT/nginx-temp"
  local pair u rc layer owner tries=0 fixed_layers="|"

  # 非 root 时没有"降权到 worker 再看一眼"的能力，硬判只会把一过性失败当成
  # 权限不足 ⇒ 误 chmod / 误 fail。绿色包的正常部署都是 root，直接跳过。
  [ "$(id -u)" = "0" ] || return 0
  pair="$(resolve_nginx_worker 2>/dev/null || true)"
  [ -n "$pair" ] || return 0
  read -r u _ <<<"$pair" || true
  [ -n "$u" ] || return 0

  # ① 产物在不在 —— 这是另一类故障，别和权限混在一起报（两者都表现成 403）。
  if [ ! -f "$idx" ]; then
    det "前端页面缺失：${idx}"
    det "原因：安装包解压不完整，或 current 指向的版本里没有前端产物。"
    det "修法：重新完整解压安装包；升级过的先执行 ./uvp-gb28181-ctl.sh rollback。"
    fail "前端静态文件不存在（nginx 会对所有页面请求回 403）"
  fi

  # ② 读得到就过；读不到就逐层找断点，把"我们自己的"那几层放开（只加 x）。
  while [ "$tries" -lt 10 ]; do
    rc=0
    nginx_worker_run test -r "$idx" || rc=$?
    [ "$rc" = "0" ] && break
    if [ "$rc" = "2" ]; then
      det "⚠️ 本机缺少 setpriv/runuser，无法以 ${u} 身份验证页面可读性，已跳过这项检查"
      return 0
    fi
    layer="$(nginx_first_untraversable "$ACTIVE_ROOT/resource/public" || true)"
    if [ -z "$layer" ]; then
      # 路径全通 ⇒ 只剩文件自己的权限位（tar 还原成 0600 之类）。
      if chmod o+r "$idx" 2>/dev/null; then
        det "已放开前端文件读权限（${idx}）"
      fi
      tries=$((tries + 1))
      continue
    fi
    # 同一层修过还是不通 ⇒ 不是权限位的问题（ACL / chattr / 只读挂载），别再循环。
    case "$fixed_layers" in
      *"|${layer}|"*) break ;;
    esac
    owner="$(stat -c '%u' "$layer" 2>/dev/null || stat -f '%u' "$layer" 2>/dev/null || true)"
    # 属主不是 root（如 /home/<某人>）= 别人的目录，不动手，交给下面报错。
    [ "$owner" = "0" ] || break
    if chmod o+x "$layer" 2>/dev/null; then
      det "已为 nginx 放开目录穿越权限（${layer}）：只加 x 位，未放开目录浏览"
    fi
    fixed_layers="${fixed_layers}${layer}|"
    tries=$((tries + 1))
  done

  rc=0
  nginx_worker_run test -r "$idx" || rc=$?
  if [ "$rc" != "0" ]; then
    layer="$(nginx_first_untraversable "$ACTIVE_ROOT/resource/public" || true)"
    det "原因：nginx 以 ${u} 身份运行，但读不到前端页面。"
    if [ -n "$layer" ]; then
      det "      卡在目录：${layer}（该层对其他人没有 x 位，worker 穿不过去）"
      det "      修法：chmod o+x ${layer}，然后重新执行本脚本。"
    else
      det "      路径可穿越，但文件本身不可读：${idx}"
      det "      修法：chmod o+r ${idx}，然后重新执行本脚本。"
    fi
    if command -v getenforce >/dev/null 2>&1 && [ "$(getenforce 2>/dev/null || true)" = "Enforcing" ]; then
      det "      ⚠️ 本机 SELinux=Enforcing：上面改完仍 403 就是文件标签问题，执行"
      det "         chcon -R -t httpd_sys_content_t ${ACTIVE_ROOT}/resource/public"
    fi
    fail "nginx 运行账号读不到前端页面（网页会一直 403，但 status 仍报「运行中」）"
  fi

  ok "前端页面对 nginx 运行账号可读（${u}）"

  # ③ 抓拍/录像上传经 nginx-temp 落盘，worker 必须进得去。首次启动时它还没建
  #   （render_nginx_conf 才创建），所以只在已存在时验，不因此报错。
  if [ -d "$tmpdir" ]; then
    rc=0
    nginx_worker_run test -x "$tmpdir" || rc=$?
    if [ "$rc" != "0" ] && chmod o+x "$tmpdir" 2>/dev/null; then
      det "已放开 nginx 临时目录穿越权限（${tmpdir}）：抓拍/录像上传依赖它"
    fi
  fi
}

# render_nginx_conf 从模板生成实际配置：把 @ROOT@ / @BACKEND_PORT@ / 端口
# 替换成真实值。
#
# ⛔ 为什么不直接把配置写死在包里：安装目录、客户选的端口都是运行期才知道的。
#   而每次start 都重写一遍也安全 —— 模板在包里是只读的，生成物在 run/ 下。
# ⛔ 用 sed 替换 @...@ 这种带@ 的标记：nginx 配置文件里 @ 有特殊含义吗？没有。
#   但 **# 和 & 在替换串里有特殊含义**，所以只出现固定文本，不会踩到。
render_nginx_conf() {
  [ -f "$NGINX_CONF_TEMPLATE" ] || {
    log "⚠️  缺少 nginx 配置模板（${NGINX_CONF_TEMPLATE}），跳过 nginx"
    return 1
  }

  # Nginx 创建并接管各个 0700 缓冲子目录；父目录只允许 worker 穿过。
  # 不放宽 run/：其中的升级助手通信与状态仍须保持私有。
  mkdir -p "$ROOT/nginx-temp" || fail "创建 nginx 临时目录失败"
  chmod 0711 "$ROOT/nginx-temp" || fail "设置 nginx 临时目录权限失败"

  # ⛔ nginx 工作进程身份：见 resolve_nginx_worker 的注释（Debian 系缺 nobody 组）。
  #   填进去的是「整行指令」，因为取值失败时要整行换成注释（不能让
  #   `user ;` 这种半截指令进配置 —— 那会是一个与真因无关的语法错误）。
  local worker_line worker_pair
  if worker_pair="$(resolve_nginx_worker)"; then
    worker_line="user ${worker_pair};"
  else
    worker_line="# ⚠️ 未设置 user：本机没有可用的 nginx 运行账号（试过 nobody/nginx/www-data/daemon）"
    log "⚠️  未找到可用的 nginx 运行账号，将保留 nginx 编译默认值（若发行版缺 nobody 组会启动失败）"
  fi

  # ⛔⛔ 只做「@占位符@ → 字面值」这一种替换，不要去匹配 `listenNNNssl;` 这类文本。
  #   实测踩过：模式 `listen      80;` 会把 80 误换成**后端端口**（因为它同样匹配
  #   别的行），而带空格的 `listen      443 ssl;` 又匹配不上 ⇒ 一行都没换对。
  #   模板里端口已经写成 @HTTPS_PORT@ / @PLAIN_HTTP_PORT@，这里只负责填值。
  sed -e "s|@ROOT@|$ROOT|g" \
      -e "s|@ACTIVE_ROOT@|$ACTIVE_ROOT|g" \
      -e "s|@BACKEND_PORT@|$HTTP_PORT|g" \
      -e "s|@HTTPS_PORT@|$NGINX_HTTPS_PORT|g" \
      -e "s|@PLAIN_HTTP_PORT@|$NGINX_HTTP_PORT|g" \
      -e "s|@NGINX_WORKER_DIRECTIVE@|$worker_line|g" \
      "$NGINX_CONF_TEMPLATE" > "$NGINX_CONF"
  "$BIN/uvp-setup" https-render --root "$ROOT" || fail "应用 HTTPS 配置失败"


  # ⛔ 渲染后自检：模板里不该再有 @...@。有就是漏了某个占位符，
  #   而 nginx 会把它当成一个畸形的路径/指令，报的错与真因完全无关。
  if grep -q '@[A-Z_]*@' "$NGINX_CONF"; then
    log "nginx 配置里仍有未替换的占位符："
    grep -n '@[A-Z_]*@' "$NGINX_CONF" >&2 || true
    fail "nginx 配置模板与本脚本不匹配（占位符未全部替换）"
  fi
  return 0
}

# ensure_self_signed_cert 没有证书时安装证书。
#
# ⛔⛔ 2026-10-19 起：**证书随包自带**（resource/cert/uvp.crt + uvp.key），
#   安装时只做"拷贝"，不再现场生成。原因：
#   ① 客户那台 CentOS 7 上什么都可能没有，而 openssl 也不是必装件；
#   ② 现场生成 = 又一个可能失败/超时的步骤，失败了还得靠日志才看得出；
#   ③ 内置证书的**有效期起点可以写在过去**（见构建仓里那份），
#      现场机器时间不准（内网机器很常见）也不会被判"证书尚未生效"。
#   ⚠️ 代价：所有实例共用同一把私钥 ⇒ 它只能用于"内网自签、浏览器点继续"。
#   需要每台机器一把唯一私钥的客户，执行：
#       ./bin/uvp-setup certgen --dir vendor/nginx/conf --zlm-pem data/secrets/zlm-ssl.pem --force \
#         --ip <本机IP> [--ip <公网映射IP>]
#   之后 restart 即可（本函数只在证书缺失时才动手，不会覆盖它）。
#   ⭐ --ip 把地址写进证书 SAN；设备/严格客户端按「IP 直连 + 校验证书」访问时
#      必须命中 SAN 之一，公网 NAT 部署要额外把映射后的公网 IP 也传进去。
# ⛔ 生成成功**不出声**（老板 2026-10-10 定：这属于"本该就有"的步骤，
#   写在启动输出里是噪音）；失败才报，且必须先试 nginx 再报。
BUNDLED_CRT="$RESOURCE/cert/uvp.crt"
BUNDLED_KEY="$RESOURCE/cert/uvp.key"
ensure_self_signed_cert() {
  [ -f "$NGINX_CRT" ] && [ -f "$NGINX_KEY" ] && return 0
  mkdir -p "$(dirname "$NGINX_CRT")"

  # ① 包内自带（正常路径）
  if [ -f "$BUNDLED_CRT" ] && [ -f "$BUNDLED_KEY" ]; then
    cp -f "$BUNDLED_CRT" "$NGINX_CRT" || { log "⚠️  写入 ${NGINX_CRT} 失败"; return 1; }
    cp -f "$BUNDLED_KEY" "$NGINX_KEY" || { log "⚠️  写入 ${NGINX_KEY} 失败"; return 1; }
    chmod 644 "$NGINX_CRT" 2>/dev/null || true
    chmod 600 "$NGINX_KEY" 2>/dev/null || true
    return 0
  fi

  # ② 兜底：包内的 Go 助手现场签一张（老包没有 resource/cert 时走这里）。
  #    ⛔⛔ 2026-10-20 起 --ip 传本机物理网卡 IPv4：证书 SAN 若只有
  #    localhost/127.0.0.1，设备/浏览器用「IP 直连 + 校验证书」必失败
  #    （现场实测：摄像头回连 https://<公网IP>:<port> 因 SAN 不含该 IP 被拒）。
  if [ -x "$SETUP_BIN" ]; then
    local extra_ip cert_args=""
    extra_ip="$(detect_lan_ip)"
    [ -n "$extra_ip" ] && cert_args="--ip $extra_ip"
    if "$SETUP_BIN" certgen --dir "$(dirname "$NGINX_CRT")" --cn uvp-local --days 3650 $cert_args \
         >>"$NGINX_LOG" 2>&1; then
      return 0
    fi
    log "⚠️  自签证书生成失败，nginx 不会启动（详见 ${NGINX_LOG}）"
    return 1
  fi
  log "⚠️  包内既没有证书（${BUNDLED_CRT}）也没有 ${SETUP_BIN} —— 请重新解压完整安装包"
  return 1
}

# 首次初始化时由 Nginx 证书合成 ZLM 独立 PEM（私钥在前）。
# 后续证书更新由 HTTPS 管理功能显式同步，不在普通启动时自动覆盖。
ensure_tls_material() {
  # 首次初始化后独立保存，页面未选择同步时，重启不得覆盖 ZLM。
  [ -s "$ZLM_SSL_PEM" ] && return 0
  ensure_self_signed_cert || return 1
  [ -f "$NGINX_KEY" ] && [ -f "$NGINX_CRT" ] || return 0

  mkdir -p "$(dirname "$ZLM_SSL_PEM")"
  local tmp="${ZLM_SSL_PEM}.tmp"
  cat "$NGINX_KEY" "$NGINX_CRT" > "$tmp" 2>/dev/null || { rm -f "$tmp"; return 0; }
  chmod 600 "$tmp" 2>/dev/null || true
  # 幂等：内容没变就不动它（免得每次 start 都改 mtime，运维会以为配置又被动过）
  if cmp -s "$tmp" "$ZLM_SSL_PEM"; then
    rm -f "$tmp"
  else
    mv -f "$tmp" "$ZLM_SSL_PEM"
  fi
  return 0
}

# nginx_healthy 以「**HTTPS 端口能连上**」为准，不看 pid 文件。
#
# ⛔⛔ 实测：nginx 启动时若 bind 失败，master 会退出，但已经 fork 出来的 worker
#   还活着并继续持有端口 —— 此刻 pid 文件是**0 字节**（master 没来得及写），
#   而 8443 照样能curl 通。于是「按 pid 判活」会误报"未运行"，
#   而 stop 也停不掉（stop_by_pidfile 依赖 pid 文件）。
#   ⭐ 端口能连 = 真的在服务，这才是用户关心的。
# nginx_healthy 要求**端口通**且**是本包的 nginx 在服务**。
#
# ⛔⛔ 只探端口会把**别人的服务**误认成自己的（今天真实踩到）：
#   规划到 30000 段时 30000/30001 已被同机另一套服务（livesms）占着，
#   而"端口能连"对它一样成立 ⇒ status 报「运行中」而我们的 nginx 根本没起。
#   最坏情况：浏览器打开 30000，看到的是**别的系统**的页面，
#   而包这边所有自检都显示正常 —— 全程零报错，最难查的一类问题。
#   ⭐ 与 ZLM 同一个道理：端口可连≠ 服务是我们的。判据必须是**进程**。
# current 切换后，旧 master 的可执行文件仍在上一版 release；pid 文件固定在 run/。
nginx_running_exe() {
  local pid="" exe=""
  if [ -f "$NGINX_PID_FILE" ]; then
    pid="$(cat "$NGINX_PID_FILE" 2>/dev/null || true)"
    case "$pid" in ''|*[!0-9]*) return 1 ;; esac
    kill -0 "$pid" 2>/dev/null || return 1
    exe="$(readlink "/proc/$pid/exe" 2>/dev/null || true)"
    exe="${exe% (deleted)}"
    case "$exe" in
      "$ROOT"/vendor/nginx/sbin/nginx|"$ROOT"/releases/*/vendor/nginx/sbin/nginx)
        printf '%s\n' "$exe"
        return 0
        ;;
    esac
  fi
  if proc_alive_by_exe "$NGINX_BIN"; then
    printf '%s\n' "$NGINX_BIN"
    return 0
  fi
  return 1
}

nginx_healthy() {
  # ⛔⛔ 关闭 fd 必须写进**子 shell**。
  #   实测踩过：写成裸的 `exec 3<&- 3>&- 2>/dev/null || true` 时，
  #   它会把**整个脚本的 shell 替换掉** —— 在 `set -Eeuo pipefail` 下，
  #   `exec` 作用于当前 shell 且关闭一个从未打开的 fd 会中断执行，
  #   后面的语句（包括调用方 `stop_nginx` 的收尾）**全部不再执行**。
  #
  #   症状极具误导性：stop 的退出码是 1、**一行输出都没有**，
  #   而 ZLM 还在跑 —— 看起来像"stop 失败了"，实际是"stop 把自己杀了"。
  #   只有用探针插进 || 分支（发现 close 之后那句没打）才定位到。
  local entry_port="$NGINX_HTTPS_PORT"
  [ "$NGINX_HTTPS_ENABLED" = "1" ] || entry_port="$NGINX_HTTP_PORT"
  (exec 3<>"/dev/tcp/127.0.0.1/$entry_port") 2>/dev/null || {
    ( exec 3<&- 3>&- ) 2>/dev/null || true
    return 1
  }
  exec 3<&- 3>&-
  # 按可执行文件**绝对路径**匹配：按名字会命中同机其它 nginx
  # （这台机器上就Docker 里跑了 27 天的 nginx）。缺 pgrep 时自动走 /proc。
  note_no_pgrep_once
  proc_alive_by_exe "$NGINX_BIN" || nginx_running_exe >/dev/null
}

start_nginx() {
  if [ ! -x "$NGINX_BIN" ]; then
    log "⚠️  未找到 nginx（${NGINX_BIN}），跳过。系统仍可通过 http://127.0.0.1:${HTTP_PORT} 访问"
    return 0
  fi

  # Upgrade archives can carry a rendered config from their build/install path.
  # Refresh it before the health check so a reused process cannot preserve stale
  # absolute paths for the next restart.
  render_nginx_conf || return 0

  ensure_self_signed_cert || return 0

  # ⛔ 先 -t 校验再起：nginx 配置写错时的表现是「反复重启、端口时有时无」，
  #   远不如一次性报清楚。-t 失败必须把错误原样打出来。
  if ! "$NGINX_BIN" -p "$ROOT" -c "$NGINX_CONF" -t >>"$NGINX_LOG" 2>&1; then
    log "nginx 配置校验失败，最后 10 行："
    tail -10 "$NGINX_LOG" >&2 || true
    fail "nginx 配置有误（详见 ${NGINX_LOG}）"
  fi

  if nginx_healthy; then
    # 旧 master 继续提供升级进度，新配置把静态页面切到新版本；二进制留待正常重启更新。
    "$NGINX_BIN" -p "$ROOT" -c "$NGINX_CONF" -s reload >>"$NGINX_LOG" 2>&1 || fail "nginx 配置重载失败"
    log "nginx 已重载（端口 ${NGINX_HTTPS_PORT}）"
    return 0
  fi

  "$NGINX_BIN" -p "$ROOT" -c "$NGINX_CONF" >>"$NGINX_LOG" 2>&1

  for _ in $(seq 1 50); do
    if nginx_healthy; then
      ok "nginx 启动成功（HTTPS 开启=${NGINX_HTTPS_ENABLED}，HTTP ${NGINX_HTTP_PORT}，HTTPS ${NGINX_HTTPS_PORT}）"
      return 0
    fi
    sleep 0.2
  done
  log "nginx 启动超时，最后 10 行日志："
  tail -10 "$NGINX_LOG" >&2 || true
  fail "nginx 未能在预期时间内启动"
}

stop_nginx() {
  # ⛔ 必须走 nginx 自己的 \`-s quit\`：它会让 master 通知**所有 worker** 退出。
  #   直接 kill master 的话，已经 fork 的 worker 会继续占着端口变成孤儿
  #   （实测过：kill 掉 master 后 curl 8443 仍然 200）。
  if [ -x "$NGINX_BIN" ] && [ -f "$NGINX_CONF" ]; then
    "$NGINX_BIN" -p "$ROOT" -c "$NGINX_CONF" -s quit >/dev/null 2>&1 || true
    for _ in $(seq 1 40); do
      nginx_healthy || break
      sleep 0.25
    done
  fi
  # current 可能已经切换；用稳定 pid 复核本安装的实际旧路径，不能拿新版路径清旧 master。
  # 不把 pid 文件直接交给停止函数，避免过期/被复用的 pid 杀到别人的进程。
  local running_exe=""
  if nginx_healthy; then
    running_exe="$(nginx_running_exe)" || running_exe=""
    if [ -n "$running_exe" ]; then
      stop_by_pidfile "" "$running_exe" "nginx"
    fi
  fi
  rm -f "$NGINX_PID_FILE"
}

# ------------------------------------------------- ZLM 配置文件（持久副本）----

# ensure_zlm_ini 保证 $ROOT/config/zlm.ini 存在：没有就从发布包模板种子一份。
#
# ⛔ 只在**缺失**时种子，已经存在就一个字都不改 —— 里面有现场调过的端口、
#   [rtc] externIP、以及平台页面写入的其它键。这也正是"升级不再重置配置"的
#   全部秘密：持久目录里的文件根本不在升级替换范围内（升级只换 releases/）。
# ⛔ 老装机升级上来时，升级助手会先把旧发布目录里那份复制过来（见
#   server/internal/upgrade/operator_config.go），正常情况下这里不会触发。
#   只有"手工解压整包覆盖"这种不走升级助手的路径才会走种子分支。
ensure_zlm_ini() {
  [ -f "$ZLM_INI_PKG" ] || return 0        # 没有模板就让 ZLM 用它自己的默认值
  if [ -f "$ZLM_INI" ]; then
    # ⛔ 已经有了就只**补齐新键**（只增不改）：升级带来的新配置项要能到老现场，
    #   但现场改过的值一个都不能动。缺键的硬后果是 ports-sync 直接 fail
    #   （"ZLM config.ini 里没找到这些键"）⇒ 平台起不来，所以这一步不能省。
    if [ -x "$SETUP_BIN" ]; then
      "$SETUP_BIN" ini-fill --template "$ZLM_INI_PKG" --target "$ZLM_INI" \
        || det "⚠️  ZLM 配置补齐失败（不阻塞启动；新版本新增的配置项可能没生效）"
    fi
    return 0
  fi
  mkdir -p "$(dirname "$ZLM_INI")" 2>/dev/null || return 0
  if cp "$ZLM_INI_PKG" "$ZLM_INI" 2>/dev/null; then
    chmod 0644 "$ZLM_INI" 2>/dev/null || true
    det "ZLM 配置已固化为 ${ZLM_INI#"$ROOT"/}（此后升级不再覆盖）"
  else
    det "⚠️  ZLM 配置副本创建失败（${ZLM_INI}）—— 跨网段对讲/端口改动可能不生效"
  fi
}

# ------------------------------------------------------ ZLM secret 对齐 ----

# sync_zlm_secret 把平台侧与 ZLM 侧的 API secret 对齐。
#
# ⛔⛔⛔ 这是绿色包最隐蔽的一个坑（实测踩了一整轮）：
#   config.example.yml 里 zlm.secret 写的是占位符 `CHANGE_ME`，注释也明说
#   「**部署时填 ZLM 实际 secret**」—— 而绿色包**从来没做过这一步**。
#
#   为什么它比看起来严重得多：
#   · ZLM 侧 secret 在 ZLM 自己的配置文件里（构建时随机生成，现为 config/zlm.ini）；
#   · 平台侧在 config.yml 里（种子/示例给的是 CHANGE_ME）；
#   · 两者对不上 ⇒ ZLM 每次 API 调用都返回 `{"code":-100,"msg":"Please login first"}`。
#
#   症状链条极长、且每一环都不指向真因：
#     ZLM 节点配置恢复失败（error 被脱敏）→ zlmRegistry 就绪但不可用
#     → setupRecordCacheRuntime() 的四个前置条件之一不满足
#     → **录像缓存服务未装配** → 页面报 503。
#   而ZLM 进程本身活得好好的（curl getServerConfig 用对secret 就是 200）。
#
#   ⚠️ 最坑的是：这跟"录像缓存"八竿子打不着。录像缓存只是**第一个撞上**的
#   受害者，同一个 secret 还会让点播、录像查询、hook 全线失效。
#
# ⇒ 判据：**以 ZLM 自己的 config.ini 为准**（它是真正在跑的那个进程的密钥），
#   把 config.yml 里的值对齐过去。反过来（改 ZLM 的）会让已在跑的 ZLM 失联。
sync_zlm_secret() {
  [ -f "$ZLM_INI" ] || return 0
  [ -f "$CONF" ] || return 0

  # ⛔ 取值必须分成两条语句（先声明、再赋值）：写成 `local rc="$(...)"` 会把命令替换
  #   的退出码吞掉（local 自身恒返回 0），于是"对齐失败"被当成成功继续往下跑 ——
  #   而这条链一断，平台调 ZLM 全部返回 -100，症状却指向"录像缓存未装配"。
  local rc=0
  "$SETUP_BIN" secret-sync --ini "$ZLM_INI" --yml "$CONF" || rc=$?
  [ "$rc" -eq 0 ] || fail "ZLM secret 对齐失败（退出码 ${rc}）—— 平台调 ZLM 会全部被拒"
}

# ---------------------------------------------------- ZLM 端口同步到 config.ini ----

# sync_zlm_ports_ini 把端口写进 ZLM 配置文件（$ZLM_INI，持久副本）的对应段。
#
# ⛔⛔ 必须**按段落**改，绝不能全局替换 `port=` —— config.ini 里有 11 个段各带
#   port/sslport（http / rtmp / rtp_proxy / rtc / srt / rtsp / shell / onvif …），
#   全局替换会把它们全改成同一个值，表现为「一堆协议抢同一个端口」。
# ⛔ 不能用 ini 解析库：这份 ini **有重名段**（[general] 出现两次），
#   标准 ini 库会直接抛"重复段"错误（Linux 版当年用 Python configparser 实测踩过）。
#   ⇒ uvp-setup 里同样是行扫描：记住当前段名，只在目标段内改目标键
#     （实现见 server/cmd/uvp-setup/portsync.go 的 syncZLMIni）。
# zlm_template_ffmpeg_bin 读**发布模板**里的 [ffmpeg] bin。
#
# ⛔ 读模板而不是持久副本：这个值由打包脚本按**本包布局**固定
#   （Linux `./bin/ffmpeg`、Windows `./ffmpeg.exe`，见 build-standalone.sh），
#   持久副本里可能还留着老包的 `/usr/bin/ffmpeg`。不跟着包走就是
#   「升级后通道抓拍静默不可用」—— ZLM getSnap execv 失败只返回占位图，
#   平台侧只报「未返回 JPEG」，没人会想到是配置里那行老路径。
zlm_template_ffmpeg_bin() {
  [ -f "$ZLM_INI_PKG" ] || return 0
  tr -d '\r' < "$ZLM_INI_PKG" 2>/dev/null | awk '
    /^\[/ { sec=$0; gsub(/[[:space:]]/, "", sec); next }
    sec=="[ffmpeg]" && /^[[:space:]]*bin[[:space:]]*=/ {
      line=$0; sub(/^[^=]*=/, "", line); gsub(/^[[:space:]]+|[[:space:]]+$/, "", line)
      print line; exit
    }' || true
}

sync_zlm_ports_ini() {
  [ -f "$ZLM_INI" ] || return 0      # 没有 ini 就用 ZLM 默认值，不阻塞启动

  # ⛔ 这里的每个键都必须真的写进 config.ini：ZLM 只认文件，不认我们的变量。
  #   漏一个的后果是「平台按 A 端口调它、它却听 B 端口」⇒ 推流/取流静默失败。
  #   ⛔ [rtc] 的两个媒体键不叫 port（是 tcpPort / signalingPort），
  #     RTP 段的真源是 [rtp_proxy] 而不是 [rtp] —— 这些都由 uvp-setup 处理。
  # [ffmpeg] bin 属于"包内自管"，每次跟模板对齐（理由见上面那个函数）。
  local ffmpeg_bin ffmpeg_args=()
  ffmpeg_bin="$(zlm_template_ffmpeg_bin)"
  # ⛔ flag 名必须是 --zlm-ffmpeg：uvp-setup 的 ports-sync 只认这个名字
  #   （server/cmd/uvp-setup/portsync.go 的 fs.String("zlm-ffmpeg", ...)）。
  #   2026-11-26 出 1.1.28 时实测：写成 --ffmpeg-bin 会让 Go flag 直接
  #   "flag provided but not defined" ⇒ 退出码 1 ⇒ 整个启动链失败，
  #   而包内 config.ini 的 [ffmpeg] bin 一直有值（./bin/ffmpeg），
  #   所以这条路径是**每次启动都走**，不是边缘分支。
  if [ -n "$ffmpeg_bin" ]; then ffmpeg_args=(--zlm-ffmpeg "$ffmpeg_bin"); fi

  local rc=0
  "$SETUP_BIN" ports-sync --ini "$ZLM_INI" \
    --zlm-http "$ZLM_HTTP_PORT" \
    --zlm-ssl "$ZLM_SSL_PORT" \
    --zlm-rtsp "$ZLM_RTSP_PORT" \
    --zlm-rtmp "$ZLM_RTMP_PORT" \
    --zlm-rtc "$ZLM_RTC_PORT" \
    --zlm-signaling "$ZLM_SIGNALING_PORT" \
    --zlm-signaling-ssl "$ZLM_SIGNALING_SSL_PORT" \
    --zlm-srt "$ZLM_SRT_PORT" \
    --zlm-onvif "$ZLM_ONVIF_PORT" \
    --zlm-ice "$ZLM_ICE_PORT" \
    --zlm-rtp-proxy "$ZLM_RTP_PROXY_PORT" \
    --zlm-rtp-range "$ZLM_RTP_RANGE" \
    ${ffmpeg_args[@]+"${ffmpeg_args[@]}"} || rc=$?
  [ "$rc" -eq 0 ] || fail "ZLM 端口同步失败（退出码 ${rc}）—— 端口跑出规划段会导致收流全废"
}

# sync_zlm_externip 把 WebRTC 对外地址写进 ZLM 配置文件（$ZLM_INI）的 [rtc] externIP。
#
# 为什么必须由部署脚本写：这个键是跨网段/公网用 WebRTC 的**唯一开关**，
# 出厂是空值（ZLM 只能给本机网卡地址），而浏览器拿到的候选地址一旦是
# 内网 10.x/192.168.x，公网侧根本连不上 —— 表现就是"对讲点了没反应"。
#
# ⛔ 已有值就**不覆盖**（只有 config.env 显式给 UVP_ZLM_EXTERN_IP 才改写）：
#   现场在平台页面里填好的地址，不能因为一次重启/升级就被探测值顶掉。
# ⛔ 不阻断启动：对讲是附加能力，探测失败不该把"对讲不通"升级成"平台起不来"。
#   但也绝不静默 —— 否则现场只剩"没反应"这一个线索。函数内部会打一行结论。
sync_zlm_externip() {
  [ -f "$ZLM_INI" ] || return 0      # 没有 ini 就用 ZLM 默认值，不阻塞启动
  [ -x "$SETUP_BIN" ] || return 0

  local rc=0
  "$SETUP_BIN" rtc-externip --ini "$ZLM_INI" --ip "${ZLM_EXTERN_IP:-}" || rc=$?
  if [ "$rc" -ne 0 ]; then
    log "⚠️  WebRTC 对外地址（rtc.externIP）同步失败（退出码 ${rc}）"
    log "    后果：跨网段/公网访问时对讲可能连不上（同网段不受影响）。"
    log "    排查：$SETUP_BIN rtc-externip --ini $ZLM_INI --dry-run"
  fi
  return 0
}


# ---------------------------------------------------------------- ZLM ----

# port_in_use_by_other 判断某端口是否被**非本包**的进程占用。
# ⛔ 用 ss 而不是 lsof：绿色包不保证目标机装了 lsof，而 ss 是 iproute2 自带的。
#   只能看端口是否有人听（不解析进程归属，归属交给调用方自己的 pgrep 判）。
port_in_use_by_other() {
  ss -tln 2>/dev/null | awk '{print $4}' | grep -qE "[:.]${1}$"
}

# zlm_healthy 要求**端口通**且**是本包的 ZLM 在服务**。
#
# ⛔⛔ 端口通不足以证明是"我的 ZLM"：实测机器上有别人的 MediaServer 占着同一端口时，
#   我们的 ZLM 起来后bind 失败、**1 秒后正常析构退出**（日志里是 ~EventPoller/~Logger，
#   不是崩溃），而这里只探测端口 ⇒ 立刻误判"启动成功"。
#   症状最坑的地方：status 随后又报「未运行」（那时对方也退了），
#   于是**启动成功、状态未运行**，两个输出互相矛盾且都"有依据"。
#   ⇒ 必须同时确认两件事：① 端口在听 ② 本包路径的 MediaServer 进程活着。
zlm_healthy() {
  # ⛔ close 同样必须包进子 shell —— 理由见 nginx_healthy 处的注释。
  (exec 3<>"/dev/tcp/127.0.0.1/$ZLM_HTTP_PORT") 2>/dev/null || {
    ( exec 3<&- 3>&- ) 2>/dev/null || true
    return 1
  }
  exec 3<&- 3>&-
  # ⛔ 端口被谁占着也要分清：机器上可能跑着别的 MediaServer（容器内的、
  #   用相对路径 -c ../conf/config.ini 启动），按可执行文件**绝对路径**匹配
  #   只会命中本包启动的。缺 pgrep 时 proc_pids_by_exe 自动改走 /proc。
  note_no_pgrep_once
  if proc_alive_by_exe "$ZLM_BIN"; then return 0; fi
  # ⛔⛔ 再问一句「跑在本安装根之下的同名进程」：版本切换会把程序整体搬家
  #   （$ROOT/vendor/zlm → $ROOT/releases/<ver>/vendor/zlm），只按**当前**
  #   $ZLM_BIN 匹配时，切换前起的那只会被判成「没在跑」⇒ start_zlm 以为可以启，
  #   结果新进程 bind 失败。（2026-10-27 升级 1.1.14 时同一根因的第二个表现。）
  local _stale_zlm
  _stale_zlm="$(proc_pids_under_root_by_name "$ROOT" "${ZLM_BIN##*/}" || true)"
  [ -n "$_stale_zlm" ]
}

# ---- ZLM 通道抓拍的 ffmpeg 自检（2026-10-20 客户现场实锤加的）----
# 缺 ffmpeg 的现场症状极具迷惑性：ZLM 的 getSnap 每次 fork/exec 都失败
# （vendor/zlm/ffmpeg/ 下留一堆 642 字节的 `execv process failed:-2` 日志），
# 返回 1024x512 占位 PNG，平台侧只报「ZLM getSnap 未返回 JPEG」——
# 从部署当天起通道抓拍静默不可用，没人想到是少了个二进制。
# 这里启动时就把它点破（不阻断启动：老包升级 / 用户自己删了还能进页面）。
zlm_ffmpeg_check() {
  # [ffmpeg] bin 的值可能是绝对路径（老包：/usr/bin/ffmpeg）或相对路径
  # （新包：./bin/ffmpeg，按 ZLM 的 exeDir=vendor/zlm 解析）。
  local bin path ini="$ZLM_INI"
  [ -f "$ini" ] || ini="$ZLM_INI_PKG"
  bin="$(tr -d '\r' < "$ini" | awk '
    /^\[/ { sec=$0; next }
    sec=="[ffmpeg]" && /^[[:space:]]*bin[[:space:]]*=/ {
      sub(/^[^=]*=/, ""); gsub(/^[[:space:]]+|[[:space:]]+$/, ""); print; exit
    }')"
  if [ -z "$bin" ]; then
    log "⚠️  ${ini} 里没有 [ffmpeg] bin —— 通道抓拍不可用（ZLM getSnap 无执行器）"
    return 0
  fi
  case "$bin" in
    /*) path="$bin" ;;
    *)  path="$ZLM_DIR/${bin#./}" ;;
  esac
  if [ ! -x "$path" ]; then
    log "⚠️  ZLM 配置的 ffmpeg 不存在或不可执行：$bin → $path"
    log "    后果：通道抓拍（设备截图）会失败，ZLM 返回占位图、平台报「未返回 JPEG」。"
    log "    修复：把一个 ffmpeg 放到 $path（新版绿色包已随包内置，升级即自带）。"
  else
    log "ZLM ffmpeg 自检通过：$path"
  fi
  return 0
}

start_zlm() {
  if zlm_healthy; then
    log "ZLM 已在运行（HTTP 端口 ${ZLM_HTTP_PORT}）"
    zlm_ffmpeg_check
    return 0
  fi
  if [ ! -x "$ZLM_BIN" ]; then
    # ⛔ ZLM 缺失不阻断启动：平台核心（设备管理、实时预览列表、录像查询）
    #   不依赖它，但推流/取流/录像会失败。让用户能先进去看页面，别卡在这一步。
    log "⚠️  未找到 ZLM（${ZLM_BIN}），跳过启动。系统可访问，但推流/取流/录像不可用。"
    return 0
  fi

  # ⛔⛔ LD_LIBRARY_PATH 是**必须**的：MediaServer 动态链接 ffmpeg 的 7 个 .so
  #   （libavformat/libavfilter/libswscale/libpostproc 等），包内自带在 lib/。
  #   漏了它就是启动瞬间 `error while loading shared libraries: libavfilter.so.9`。
  # ⛔ 配置文件路径要**绝对路径**：MediaServer 的 WorkingDir 敏感，
  #   相对路径在不同启动方式下会解析到不同地方 ⇒ 端口/secret 全部走默认值。
  # ⛔ 仍要 `cd "$ZLM_DIR"`：config.ini 里 `[http] rootPath=./www` 是
  #   **相对工作目录**的，不 cd 就取不到 ZLM 自带的 web 页面。
  # ⛔ `--log-dir` 必须显式给：该参数默认取**可执行文件目录**（不是 cwd），
  #   不指定的话 ZLM 自带日志会一直落在 vendor/zlm/log，与"日志统一在 logs/"
  #   的约定不符（ZLM 没有这个配置项，只能走命令行）。
  # 证书独立保存；首次初始化由 Nginx 证书合成，后续仅按页面同步选项更新。
  #   不传 `-s` 时 ZLM 会去找 exeDir()/default.pem，而绿色包里没这个文件
  #   ⇒ HTTPS(51007)/WSS(51010) 握手失败。文件不存在就退化成不传（不硬给）。
  local zlm_ssl=()
  if [ -f "$ZLM_SSL_PEM" ]; then zlm_ssl=(-s "$ZLM_SSL_PEM"); fi
  # ⛔ 配置用**持久副本**（$ZLM_INI），不是发布目录里那份模板 —— 见 ZLM_INI 定义处。
  #   副本万一没建起来（模板缺失等），退回发布目录那份，别让 ZLM 起不来。
  local zlm_ini="$ZLM_INI"
  [ -f "$zlm_ini" ] || zlm_ini="$ZLM_INI_PKG"
  # ⛔ 追加而非截断：ZLM 起不来时，原因（端口占用/配置文件错）就在这里。
  append_log_boundary "$ZLM_LOG" "ZLMediaKit 启动"
  ( cd "$ZLM_DIR" && LD_LIBRARY_PATH="$ZLM_DIR/lib" \
      "$ZLM_BIN" -c "$zlm_ini" -l 0 --log-dir "$ZLM_NATIVE_LOG_DIR/" \
        ${zlm_ssl[@]+"${zlm_ssl[@]}"} >>"$ZLM_LOG" 2>&1 </dev/null &
    echo $! > "$ZLM_PID_FILE" ) >/dev/null 2>&1

  for _ in $(seq 1 100); do
    if zlm_healthy; then
      ok "ZLM 启动成功（HTTP ${ZLM_HTTP_PORT} / RTSP ${ZLM_RTSP_PORT}）"
      zlm_ffmpeg_check
      return 0
    fi
    if [ -f "$ZLM_PID_FILE" ]; then
      local pid; pid="$(cat "$ZLM_PID_FILE")"
      if ! kill -0 "$pid" 2>/dev/null; then
        rm -f "$ZLM_PID_FILE"
        # ⛔⛔ 排障体验（2026-10-12 客户 Ubuntu 16 实机踩到，查了半天）：
        #   ZLM 启动失败时，会先打一行 `E ... Start server failed: <原因>`
        #   （ZLMediaKit server/main.cpp 的 catch 分支），**然后 sleep(1)**，
        #   最后随静态对象析构刷出几十行 `~EventPoller` / `>logWriter` 收尾日志。
        #   ⇒ 只 `tail -20` 会被那堆析构日志**整整占满**，真正的原因行被挤出窗口，
        #     用户看到的就只有"一堆 poller 日志 + 一句笼统的兜底话"，无从排障。
        #   ⇒ 所以先把带错误关键字的行单独挑出来打，再补 tail 兜底。
        local zlm_err
        zlm_err="$(grep -nE 'Start server failed|Listen on .*failed|already in use|error while loading shared libraries' "$ZLM_LOG" 2>/dev/null | head -6 || true)"
        if [ -n "$zlm_err" ]; then
          log "ZLM 日志里的关键错误行（下面这句才是真正原因）："
          printf '%s\n' "$zlm_err" >&2
        fi
        log "ZLM 最后 20 行日志："
        tail -20 "$ZLM_LOG" >&2 || true
        # ⛔ 区分两种退出：端口被别人占着 vs 自身起不来。
        #   这两种的处置完全不同（前者要换端口，后者要查库），混为一谈会误导排障。
        if port_in_use_by_other "$ZLM_HTTP_PORT"; then
          fail "ZLM 端口 ${ZLM_HTTP_PORT} 已被**其他进程**占用（多半是另一套 ZLM），
   本包的 ZLM 无法 bind 而退出。处理：停掉占用者，或用 UVP_ZLM_HTTP_PORT 换一个端口。"
        fi
        # ⛔⛔ 出站连接占用（2026-11-09 在 220 上实测，连续两次复现）：
        #   端口落在系统临时范围里时，本机一条出站连接就能把它当**源端口**拿走。
        #   此时 ss 里没有监听，上面 port_in_use_by_other 判不出来，但 bind 一样失败，
        #   而且重试无意义（那条连接一直在）。不说清的话，现场只会看到一条
        #   already in use，然后去 `ss -p` 找一个**根本不存在**的进程。
        if nonlisten_local_ports | grep -qx "$ZLM_HTTP_PORT"; then
          local _eph_z; _eph_z="$(ip_local_port_range)"
          fail "ZLM 端口 ${ZLM_HTTP_PORT} 被**本机的一条出站连接**占用（不是别的程序在监听）。
   内核把它临时分给了某个 TCP/UDP 连接的源端口 —— 这是它落在临时端口范围
   （${_eph_z:-未知}）里的代价：没有进程可停，重试也不会好。
   处理（二选一）：
     · 让内核别再把它分出去（立即生效）：
         sudo sysctl -w net.ipv4.ip_local_reserved_ports=\"${ZLM_HTTP_PORT}\"
     · 换端口：改 config/config.env 里的 UVP_ZLM_*_PORT，再 restart。"
        fi
        # ⛔ 不要在这里断言"就是缺 ffmpeg 库"——那是众多可能之一，写死会把排障带偏
        #   （客户 2026-10-12 就被这句误导成"缺依赖"）。指向上面那行具体错误即可。
        # ⛔⛔ 这段消息**不能出现反引号**：它在双引号里，反引号会被当命令替换执行。
        #   2026-11-09 实测打出过「端口: No such file or directory」+「error: command
        #   not found」，把真正的错误提示冲掉了。
        fail "ZLM 启动失败（详见 ${ZLM_LOG}）。
   处理：看上面「关键错误行」——
     · 「Listen on :: <端口> failed: address already in use」⇒ 该端口被别的程序占了，
       停掉占用者，或用 UVP_ZLM_*_PORT 换一个端口后重试；
     · 「error while loading shared libraries: xxx」⇒ 这才是缺运行时库。"
      fi
    fi
    sleep 0.2
  done

  log "ZLM 启动超时，最后 20 行日志："
  tail -20 "$ZLM_LOG" >&2 || true
  fail "ZLM 未能在预期时间内监听端口 ${ZLM_HTTP_PORT}"
}

stop_zlm() {
  stop_by_pidfile "$ZLM_PID_FILE" "$ZLM_BIN" "ZLM"
}

# ------------------------------------------------------------ 自动建库 ----

# ensure_database 在启动后端**之前**建库。
#
# 为什么必须自动做，而不是让用户手动跑 init-database.sh：
#   绿色包的契约是「解压即用」。参照EasyGBS/LiveGBS 的形态，用户装完只做一件事：
#   执行 start 然后打开浏览器。多一条"记得先建库"的步骤，就有一批用户会漏掉 ——
#   而漏掉的症状是**页面能开、登录页报"no such table"**，
#   用户完全联想不到是因为少跑了一个脚本（这个坑记忆里记录过：
#   解开了、页面打不开、日志只有一行 startup failed）。
#
# ⛔ 幂等靠「sys_users 表是否存在」判断，不是「文件是否存在」：
#   建库中途断电会留下半成品文件，只看文件存在会让后续跳过建库，
#   表现是"文件在、库是空的"。
ensure_database() {
  local dialect db_path
  dialect="$(read_conf_scalar gormv2 usedbtype)"
  [ -n "$dialect" ] || fail "数据库类型未配置（gormv2.usedbtype）"
  if [ "$dialect" != sqlite ]; then
    log "使用外接数据库（${dialect}）"
    return 0
  fi
  db_path="$(read_conf_scalar sqlite database)"
  [ -n "$db_path" ] || fail "SQLite 数据库路径未配置"
  local baseline="$RESOURCE/baseline/baseline.sql"

  [ -f "$baseline" ] || fail "缺少建库脚本 ${baseline}（包不完整？请重新解压）"
  mkdir -p "$(dirname "$db_path")"

  # 幂等（看 sys_users 在不在）、进度、建库后对账、重名索引告警都在 uvp-setup 里，
  # 与 Windows 版**同一份实现**：同一份 baseline.sql、同一种语句切分、
  # 同样「PRAGMA 必须在事务外」、同样把被静默跳过的重名索引显式报出来。
  #
  # ⛔ 不接管道（tee/tail）：`set -o pipefail` 下管道会把真实退出码盖掉，
  #   而这里必须让建库失败**直接中止启动** —— 否则页面能开、登录报 no such table。
  if ! "$SETUP_BIN" db-init --baseline "$baseline" --db "$db_path"; then
    fail "数据库初始化失败（详见上面的输出；只在还没录入业务数据时才可删库重来）"
  fi
}


# _warn_legacy_zlm_port 在升级后首次启动时，告知"旧版生效值 ≠ 本包默认值"。
#
# ⛔ 只**提示**、不自动采纳：采纳旧值就等于把旧端口规划钉死（老实例升级后
#   永远跟不上新规划）。但也不能一声不响地把客户改过的端口改回去 ——
#   所以把"要保留就贴回这一行"原样打出来。
# ⛔ 判据用 read_env_file（无条件读）而不是 read_port_env：
#   这里要知道的正是"文件里写了什么"，与它算不算用户设置无关。
_warn_legacy_zlm_port() {
  local key="$1" effective="$2" current=""
  current="$(read_env_file "$key")"
  if [ -z "$current" ]; then return 0; fi
  if [ "$current" = "$effective" ]; then return 0; fi
  log "⚠️  ${key}=${current} 是旧版的生效值，本版按端口规划改用 ${effective}"
  det "     要保留 ${current}：在 config/config.env 里写 ${key}=${current}，再 start 一次"
}


sync_ports_into_config() {
  # 把生效端口写回 config.env（持久化）、config.yml（后端读）、config.ini（ZLM 真源）。
  #
  # ⛔⛔ 不做这一步就会出现"Redis 听 A 端口、后端连 B 端口"这种**静默错配**：
  #   Redis 用 --port 参数启动（读 $REDIS_PORT），而后端连哪个端口是读 config.yml 的
  #   redis.port。两者不同源 ⇒ 用户改了 env 变量后，后端连不上 Redis，
  #   症状是「启动日志只说 cache 连不上」，完全看不出是端口没同步。
  #
  # 首次运行（config.env 还不存在）用打包时写入 config.yml 的值作为权威，
  # 之后一律以 config.env 为准。
  if [ ! -f "$ENV_FILE" ]; then
    local yml_http yml_redis
    yml_http="$(sed -n 's/^[[:space:]]*port:[[:space:]]*:\([0-9]\+\).*/\1/p' "$CONF" | head -1)"
    yml_redis="$(awk '/^redis:/{f=1;next} f&&/^[^[:space:]]/{exit} f&&/^[[:space:]]+port:/{print $2;exit}' "$CONF")"
    HTTP_PORT="${yml_http:-$HTTP_PORT}"
    REDIS_PORT="${yml_redis:-$REDIS_PORT}"
  fi

  # 无基线时保留旧端口；显式环境变量造成不同值时记录提示。
  if [ ! -f "$PORT_BASELINE_FILE" ]; then
    _warn_legacy_zlm_port UVP_ZLM_HTTP_PORT     "$ZLM_HTTP_PORT"
    _warn_legacy_zlm_port UVP_ZLM_SSL_PORT      "$ZLM_SSL_PORT"
    _warn_legacy_zlm_port UVP_ZLM_RTSP_PORT     "$ZLM_RTSP_PORT"
    _warn_legacy_zlm_port UVP_ZLM_RTMP_PORT     "$ZLM_RTMP_PORT"
    _warn_legacy_zlm_port UVP_ZLM_RTC_PORT      "$ZLM_RTC_PORT"
    _warn_legacy_zlm_port UVP_ZLM_RTP_PROXY_PORT "$ZLM_RTP_PROXY_PORT"
    _warn_legacy_zlm_port UVP_ZLM_RTP_RANGE     "$ZLM_RTP_RANGE"
    _warn_legacy_zlm_port UVP_ZLM_SIGNALING_PORT "$ZLM_SIGNALING_PORT"
    _warn_legacy_zlm_port UVP_ZLM_SIGNALING_SSL_PORT "$ZLM_SIGNALING_SSL_PORT"
    _warn_legacy_zlm_port UVP_ZLM_SRT_PORT      "$ZLM_SRT_PORT"
    _warn_legacy_zlm_port UVP_ZLM_ONVIF_PORT    "$ZLM_ONVIF_PORT"
    _warn_legacy_zlm_port UVP_ZLM_ICE_PORT      "$ZLM_ICE_PORT"
  fi

  # 显式设置、基线差异和缺失基线的已有值都写入 UVP_USER_SET_ 标记。
  # ⭐ 2026-10-20：候选键**不再只有 4 个主端口**，ZLM 的 12 个键一并纳入 ——
  #   否则客户改过的媒体端口在换包时会被新默认值顶掉，而他改主端口却能保住。
  local user_set="" port_key
  for port_key in UVP_HTTP_PORT UVP_REDIS_PORT UVP_HTTPS_PORT UVP_NGINX_HTTP_PORT \
                  UVP_ZLM_HTTP_PORT UVP_ZLM_SSL_PORT UVP_ZLM_RTSP_PORT UVP_ZLM_RTMP_PORT \
                  UVP_ZLM_RTC_PORT UVP_ZLM_RTP_PROXY_PORT UVP_ZLM_RTP_RANGE \
                  UVP_ZLM_SIGNALING_PORT UVP_ZLM_SIGNALING_SSL_PORT \
                  UVP_ZLM_SRT_PORT UVP_ZLM_ONVIF_PORT UVP_ZLM_ICE_PORT; do
    if [ -n "${!port_key:-}" ] || port_is_user_set "$port_key"; then
      user_set="${user_set:+$user_set,}$port_key"
    fi
  done

  local -a args=(ports-sync
    --env "$ENV_FILE" --yml "$CONF"
    --baseline "$PORT_BASELINE_FILE"
    --http "$HTTP_PORT" --redis "$REDIS_PORT"
    --https "$NGINX_HTTPS_PORT" --nginx-http "$NGINX_HTTP_PORT"
    --zlm-http "$ZLM_HTTP_PORT" --zlm-ssl "$ZLM_SSL_PORT"
    --zlm-rtsp "$ZLM_RTSP_PORT" --zlm-rtmp "$ZLM_RTMP_PORT"
    --zlm-rtc "$ZLM_RTC_PORT" --zlm-signaling "$ZLM_SIGNALING_PORT"
    --zlm-signaling-ssl "$ZLM_SIGNALING_SSL_PORT"
    --zlm-srt "$ZLM_SRT_PORT" --zlm-onvif "$ZLM_ONVIF_PORT"
    --zlm-ice "$ZLM_ICE_PORT"
    --zlm-rtp-proxy "$ZLM_RTP_PROXY_PORT" --zlm-rtp-range "$ZLM_RTP_RANGE"
    --user-set "$user_set")
  if [ "${REDIS_MODE:-bundled}" = external ]; then
    args+=(--preserve-redis)
  fi

  local rc=0
  "$SETUP_BIN" "${args[@]}" || rc=$?
  [ "$rc" -eq 0 ] || fail "端口同步失败（退出码 ${rc}）—— 三处配置必须同源，不能只改一半"
}


# sync_process_authority_dir 把进程授权锁目录钉到**当前**安装根。
#
# ⛔⛔ 为什么非做不可：`config.yml` 的 `processauthority.state_dir` 是**写死的绝对路径**，
#   而绿色包的升级方式正是「解到新目录再起」（或切 current 软链指向 releases/<task_id>）。
#   路径还指着旧目录时，后端在**第一道闸门**就退出，日志只有：
#       ERROR startup … phase=process_authority reason=state_unavailable
#   —— `AcquireLocalLock` 里每条失败分支都返回同一个 error，光看日志推不出"路径失效"，
#   而端口同步（5 处）和 ZLM 同步（18 处）都只报"已同步"，看起来一切正常。
#   2026-11-09 在 220 上做 1.1.13→1.1.17 换目录升级时实测踩到，卡了两轮才定位。
#
# ⛔ 判据刻意收窄成「**非空 且 ≠ 目标**才写」，另三种情况一律不动：
#   · 空值   = 出厂状态，后端走用户级默认目录（~/.local/state/…），换安装目录不受影响；
#             那里可能已经有一把旧锁，此时硬塞安装根 = 新建锁 = 新 domainID
#             ⇒ 与库里绑定的旧 domain 冲突（database_domain_mismatch），比原故障更难救。
#   · 相等   = 已经是对的，别每次启动都重写文件（白白改 mtime、干扰现场比对）。
#   · 读不到 = 段/键缺失（包不完整），config-set 会拒写 —— 只告警，不阻断启动。
#
# ⛔ 目标用 `$ROOT` 而不是 `$ACTIVE_ROOT`：data/ 永远固定在安装根，
#   切 current 软链时锁文件必须留在原地（inode 变了就等于"锁被换过"，见 local_lock.go）。
sync_process_authority_dir() {
  local target="$ROOT/data/process-authority" current=""
  current="$(read_conf_scalar processauthority state_dir)" || current=""
  [ -n "$current" ] || return 0
  [ "$current" != "$target" ] || return 0
  # 已存在的自定义绝对目录属于现场配置；只修正失效的历史安装路径。
  [ -d "$current" ] && return 0
  case "$current" in
    */data/process-authority) ;;
    *) return 0 ;;
  esac
  if "$SETUP_BIN" config-set --yml "$CONF" --section processauthority \
       --key state_dir --value "$target" >/dev/null 2>&1; then
    det "进程授权目录已改指当前安装根（原值 ${current}）"
  else
    log "⚠️  进程授权目录仍指向 ${current}，而当前安装根是 ${ROOT}"
    det "后端会以 phase=process_authority reason=state_unavailable 直接退出"
    det "手工修：sed -i 's|${current}|${target}|' ${CONF}"
  fi
}


# ============================================ 忘记登录口令 ⇒ 还原出厂口令 ====
#
# 场景：客户装完包、首次登录时把 admin 的口令改成了自己的，后来忘了。
#   平台上**没有任何自助找回入口**（登录页的「忘记密码」是注释掉的死链；
#   后端也只有 PUT /users/changeInitialPassword，前提是账号仍处于「待改密」）
#   ⇒ 唯一出路是把库里的口令写回出厂值。
#
# ⛔ 语义全在 server/cmd/uvp-setup/resetadmin.go 里，**两个平台调同一份实现**
#   （Windows 版一直如此；Linux 版 2026-10-19 起也改成调它，不再各写一套 Python）：
#     ① 口令 = 出厂口令（config.yml 的 server.demoaccount.defaultpassword）；
#     ② must_change_password 置 1 ⇒ 下次登录强制改密；
#     ③ 只动指定的那一个账号；不删库、不重建库、不改 status。
#
# ⛔ 运行时挡一道：config.yml 里那个值一旦不等于本常量就**直接拒绝执行** ——
#   宁可让客户来找我们，也不能把口令重置成一个谁也猜不到的字符串
#   （"重置完还是登不进去"是最贵的一类故障）。
#   本常量与 config.example.yml 的同源关系由 scripts/standalone-factory-password.test.mjs 锁住；
#   "这个口令 ↔ baseline 里 admin 的 bcrypt 哈希"由 Go 侧
#   resource/database/password_bootstrap_contract_test.go 用真 bcrypt 锁住。
CTL_FACTORY_PASSWORD='123456'

# read_conf_scalar 读 config.yml 里某段（可嵌套）下某个键的标量值（剥引号与行尾注释）。
# ⛔ 必须按**缩进层级**定位段落：port/host 这类键在 httpserver/redis/zlm/gormv2
#   多个段下重名，全局第一个命中往往不是你要的那个（本项目反复踩）。
read_conf_scalar() {
  local section="$1" key="$2" value=""
  # ⛔⛔ 本脚本开头是 `set -Eeuo pipefail`：`value="$(cmd)"` 在命令替换**失败时会让整个
  #   脚本当场退出**（哪怕是赋值语句，它的退出码就是命令替换的退出码）。
  #   这里要的是"读不到就回空串、由调用方决定怎么办"，所以必须 `|| value=""` 兜住 ——
  #   否则 config.yml 有任何异常都会让 start 静默死在这一行，连一句报错都没有。
  value="$("$SETUP_BIN" config-get --yml "$CONF" --section "$section" --key "$key" 2>/dev/null)" || value=""
  printf '%s' "$value"
}


# reset_admin_password 把某个账号的口令还原成出厂口令，并重新标记「首次登录必须改密」。
reset_admin_password() {
  local username="$1"
  [ -n "$username" ] || username="admin"
  # ⛔ 与 ensure_database 用**同一个表达式**取库路径（包括这个相对路径）：两个函数
  #   对"库在哪"必须永远一致，否则会出现"建库建在 A、重置改的是 B"而两边都报成功。
  [ "$(read_conf_scalar gormv2 usedbtype)" = sqlite ] || fail "外接数据库请通过数据库管理员重置账号"
  local db_path
  db_path="$(read_conf_scalar sqlite database)"
  [ -n "$db_path" ] || fail "SQLite 数据库路径未配置"

  printf '\n'
  [ -f "$db_path" ] || fail "找不到数据库 ${db_path} —— 这台机器还没执行过 start（库里还没有账号）"
  [ -f "$CONF" ]    || fail "找不到配置文件 ${CONF}"

  # ⛔ 本机 config.yml 的出厂口令一旦被改过就**拒绝执行**：重置成一个谁也猜不到的
  #   字符串，等于把"登不进去"变成"永远登不进去"（这是最贵的一类故障）。
  local configured
  configured="$(read_conf_scalar demoaccount defaultpassword)"
  if [ "$configured" != "$CTL_FACTORY_PASSWORD" ]; then
    fail "本机 config.yml 的出厂口令（server.demoaccount.defaultpassword）不是本包已知的出厂口令。
      为避免把口令重置成一个谁也猜不到的字符串，这里**拒绝执行**。
      请把该值改回 ${CTL_FACTORY_PASSWORD} 后重试；若这台机器的出厂口令确实被改过，
      请联系我们处理（或参照 README「忘记了登录口令」手工处理）。"
  fi

  log "重置账号 ${username} 的口令"
  # 语义（置 must_change_password=1、写后回读校验、清 Redis 锁定键）全在
  # uvp-setup reset-admin 里 —— 与 Windows 版**同一份实现**，不允许两边各写一套。
  local rc=0
  "$SETUP_BIN" reset-admin --root "$ROOT" --db "$db_path" --username "$username" || rc=$?
  [ "$rc" -eq 0 ] || fail "重置口令失败（uvp-setup 退出码 ${rc}）"
}


case "${1:-start}" in
  start)
    print_banner
    # ⭐ 三级缩进把"阶段 → 结论 → 明细"分开（见文件顶部"输出样式"），
    #   目的是让用户扫一眼就知道**走到哪一步了、每步成没成** ——
    #   原来所有行都是同一层级的碎句子，出了错得逐行读才知道卡在哪。
    log "阶段 1/3 · 环境检查"
    check_preconditions
    if [ "$REDIS_MODE" = external ]; then start_redis; fi
    # ⛔⛔ 端口预检必须在**任何组件启动之前**：端口被别人占着而我们照常启动时，
    #   nginx 会连到别人的服务上，而 status 仍报「运行中」——
    #   客户看到的是别的系统的页面，全程却没有任何报错（今天真实踩到）。
    check_ports_free
    # ⛔⛔ 目录信任也在阶段 1 就查：升级助手的"可信路径"校验会从 / 逐层走到
    #   config/，任一层对同组/其他人可写就起不来。放在阶段 3 才炸的话，
    #   用户白等一轮建表（114 张表 · 315 个索引），报错还只有一句英文。
    check_updater_trusted_paths
    # ⛔⛔ nginx 的 worker 是 nobody，而安装根完全可能落在 /root（或任何 700 的
    #   上级目录）下 ⇒ 进程起得来、端口也在听，但**任何页面请求都是 403**
    #   （2026-12-04 客户现场，status 全绿）。与上面同一个理由：放在阶段 1，
    #   能就地修的（自己的目录）直接修好，别让客户最后只看见一个 403 白页。
    ensure_nginx_can_serve

    log "阶段 2/3 · 初始化数据与配置"
    # ⛔ 必须先建库再起 Redis/后端：后端启动时会立刻查库，
    #   库不存在就是「页面能开、登录报 no such table」。
    ensure_database
    # ⛔ 端口必须先同步进 config.yml 再起服务：Redis 读 --port 参数、
    #   后端读 config.yml，两处不同源就是「Redis 起来了但后端连不上」。
    sync_ports_into_config
    # ⛔⛔ 进程授权锁目录也必须指回**当前**安装根：换目录升级后它仍指着旧目录时，
    #   后端启动即退出且日志零信息（见函数注释）。必须排在 start_backend 之前。
    sync_process_authority_dir
    # ⛔⛔ ZLM secret 必须对齐，且必须在**后端启动之前**：
    #   不对齐时平台调 ZLM 全被拒（-100 Please login first），
    #   后端启动会「成功」但录像缓存/点播/录像查询/hook 全部装配失败，
    #   页面报的是「录像缓存服务未装配」—— 与真因完全无关。
    # ⛔ 但先要有那份**持久副本**：下面三步（secret / 端口 / 对外地址）都改它。
    ensure_zlm_ini
    "$SETUP_BIN" zlm-record-path --root "$ROOT" || fail "保留 ZLM 录像目录失败"
    sync_zlm_secret
    # ⛔ ZLM 端口也要同步：它的真源是 config.ini，不是本脚本里的变量。
    sync_zlm_ports_ini
    # ⛔ WebRTC 对外地址（rtc.externIP）同样只在 ini 里生效；
    #   必须在 start_zlm 之前写好 —— ZLM 只在启动时读一次配置，
    #   启动后再改就得走它自己的 API（我们没有那条路径的保证）。
    sync_zlm_externip
    # ⛔ TLS 证书必须在**起 ZLM 之前**备好：ZLM 的 HTTPS/WSS 要加载它。
    #   这里同时给 nginx 和 ZLM 准备同一套证书；失败不阻断（start_nginx 里
    #   还会再兜一次并给出明确报错），只是 ZLM 的 HTTPS 会用不上证书。
    ensure_tls_material || true

    log "阶段 3/3 · 启动服务"
    # 升级助手独立于业务进程，必须先启动；业务 stop 时不停止它。
    start_updater
    # ⛔ 防火墙代理要在**后端之前**起：后端起不来就会去连 socket 判能力，
    #   代理先就绪才能一上线就是「内核级封禁可用」。
    start_firewall_agent
    # ⛔ ZLM 要在**后端之前**起来：后端启动后会立即注册 hook、
    #   校验 ZLM 连通性，ZLM 没起就报连接失败。
    start_zlm
    # ⛔ nginx 在最后起：它要反代后端，后端得先在监听。
    start_nginx
    start_redis          # ⛔ 顺序不能反：后端启动时要连缓存
    start_backend

    # 收尾：先给**端口规划**（技术明细，客户要拿去开防火墙），
    # 最后才是「启动完成 + 访问地址」—— 让地址停在屏幕最后、不被一堆端口号冲掉。
    print_port_plan
    print_start_summary
    ;;
  restart-zlm)
    stop_zlm
    # ⛔ 这里也同步一次对外地址：换网卡 / 换公网 IP 之后，现场最自然的动作
    #   就是 restart-zlm，不同步的话新地址要等到下一次全量 start 才生效。
    #   幂等：已经有值就不动 ini（要改请设 config.env 的 UVP_ZLM_EXTERN_IP）。
    ensure_zlm_ini
    sync_zlm_externip
    start_zlm
    ;;
  start-updater)
    start_updater
    ;;
  stop-updater)
    stop_updater
    ;;
  serve-updater)
    serve_updater
    ;;
  # 供 systemd 的 root 单元（uvp-gb28181-firewall-agent.service）调用：
  # 以前台方式跑主机防火墙代理，路径/端口由本脚本按当前版本解析。
  serve-firewall-agent)
    serve_firewall_agent
    ;;
  stop-for-upgrade)
    stop_backend
    stop_zlm
    stop_redis
    stop_firewall_agent
    if { [ "${REDIS_MODE:-bundled}" = bundled ] && redis_healthy; } || zlm_healthy || backend_healthy; then
      fail "升级停服不完整，拒绝继续备份和迁移"
    fi
    log "业务服务已停止，管理页面与升级助手继续提供升级进度"
    ;;
  stop)
    stop_nginx
    stop_backend
    stop_zlm
    stop_redis
    # ⛔ 代理最后停：后端先退，才不会出现"代理没了、后端还在按已生效的规则封人"。
    stop_firewall_agent
    # ---- 收尾复核：不许再「平静地撒谎」----
    #
    # ⛔⛔ 上面每个 stop_* 都可能「以为停了其实没停」（pid 文件失效 / 进程跑在
    #   版本切换前的路径上）。这里用**判活函数**再问一遍，把「已停止」变成一个
    #   可验证的结论。2026-10-27 线上就是被这句假话带偏的：stop 报「已停止」，
    #   ZLM 却仍占着 51004-51014，紧接着 start 在端口预检处全线失败，
    #   而人还以为「服务已经停了，应该是别的东西占了端口」。
    # ⛔ 必须用 if，不能写 `x && y`：条件为假时 set -e 会把脚本直接带走。
    _still=""
    if [ "${REDIS_MODE:-bundled}" = bundled ] && redis_healthy; then _still="${_still} Redis"; fi
    if zlm_healthy;     then _still="${_still} ZLM"; fi
    if backend_healthy; then _still="${_still} 后端"; fi
    if nginx_healthy;   then _still="${_still} nginx"; fi
    if [ -n "$_still" ]; then
      log "⚠️  停止不完整，以下服务仍在运行：${_still# }"
      det "它们的端口仍被占用 —— 直接 start 会因预检失败而整体起不来。"
      det "排查：$0 status ／ ps -eo pid,cmd | grep -E 'uvp-server|MediaServer'"
      _stop_suffix="（有残留，见上）"
    else
      _stop_suffix=""
    fi
    # 升级助手独立运行，业务 stop/restart 不得杀掉它（契约见 stop_updater 上方）。
    # ⛔ 但它必须**被说出来**：不说的话现场只看到四行"没在跑"，以为整套停了。
    #   restart 走 `stop --quiet`，避免这行提示夹在重启流程里当噪音。
    if [ "${2:-}" != "--quiet" ] && updater_running; then
      _upid="$(updater_pid 2>/dev/null || true)"
      log "业务服务已停止${_stop_suffix}"
      det "升级助手仍在后台运行${_upid:+（PID ${_upid}）} —— 如要一并停止：$0 stop-updater"
      det "（它是升级流程的执行者，stop 不杀它是刻意的；停业务时它会继续待命）"
    else
      log "已停止${_stop_suffix}"
    fi
    ;;
  stop-all)
    stop_nginx
    stop_backend
    stop_zlm
    stop_redis
    stop_firewall_agent
    stop_updater
    log "已停止（含升级助手）"
    ;;
  migrate)
    migrate_backend
    ;;
  restart)
    # ⛔ stop 与 start 之间必须等端口真的释放：ZLM 若是被 KILL 收掉的，监听套接字
    #   还要一小会儿才消失，而 start 的端口预检是**立即**判定的 ⇒ 会报「11 个端口
    #   已被占用」并停下所有服务（见 wait_ports_released 的注释）。
    "$0" stop --quiet
    wait_ports_released
    "$0" start
    ;;
  status)
    # ⛔ 安装目录名固定是 uvp-gb28181、不带版本号（见 build-standalone.sh 顶部），
    #   所以「当前跑的是哪一版」只能从 version.json 读 —— status 必须把这一行打出来，
    #   否则现场只能靠猜（在线升级后目录名不变，这个误解是必然的）。
    cur_version=""
    if [ -f "$ACTIVE_ROOT/version.json" ]; then
      cur_version="$(grep -m1 '"version"' "$ACTIVE_ROOT/version.json" 2>/dev/null | cut -d'"' -f4 || true)"
    fi
    log "版本:   ${cur_version:-未知}（安装根 ${ROOT}）"
    if [ "$REDIS_MODE" = external ]; then
      if endpoint="$("$SETUP_BIN" redis-check --yml "$CONF" 2>/dev/null)"; then
        log "Redis:  外接实例可用（${endpoint}）"
      else
        log "Redis:  外接实例不可用（检查 config/config.yml）"
      fi
    else
      redis_healthy && log "Redis:  运行中（端口 ${REDIS_PORT}）" || log "Redis:  未运行"
    fi
    zlm_healthy      && log "ZLM:    运行中（端口 ${ZLM_HTTP_PORT}）" || log "ZLM:    未运行"
    backend_healthy && log "后端:  运行中（端口 ${HTTP_PORT}）"    || log "后端:  未运行"
    if [ -x "$NGINX_BIN" ]; then
      nginx_healthy  && log "nginx:  运行中（HTTPS 开启=${NGINX_HTTPS_ENABLED}，HTTP ${NGINX_HTTP_PORT}，HTTPS ${NGINX_HTTPS_PORT}）" || log "nginx:  未运行"
    else
      log "nginx:  未安装（可直接访问 http://127.0.0.1:${HTTP_PORT}）"
    fi
    # ⛔ 升级助手必须出现在 status 里：它不归 stop 管，不显示就等于"看不见的常驻进程"。
    if [ -x "$UPDATER_BIN" ]; then
      log "升级助手: $(updater_status_line)"
    fi
    # 主机防火墙代理同理：它是安全页「内核级封禁」的真身，不显示就没人知道它没跑。
    if [ -x "$FIREWALL_AGENT_BIN" ]; then
      if firewall_agent_healthy; then
        log "防火墙代理: 运行中（socket ${FIREWALL_AGENT_SOCKET}）"
      else
        log "防火墙代理: 未运行（保护模式只在应用层生效）"
      fi
    fi
    ;;
  reset-password)
    reset_admin_password "${2:-}"
    ;;
  *)
    echo "用法: $0 {start|stop|stop-all|restart|status|migrate|start-updater|stop-updater|serve-updater|serve-firewall-agent|reset-password [账号名]}" >&2
    echo "  stop          ：停止业务服务（Redis / ZLM / 后端 / nginx），升级助手继续待命" >&2
    echo "  stop-all      ：上面全停，再停升级助手（确实要整机下线时用）" >&2
    echo "  stop-updater  ：只停升级助手（升级进行中请勿执行）" >&2
    echo "  reset-password：忘记了登录口令时，把账号（默认 admin）的口令还原成出厂口令" >&2
    exit 2
    ;;
esac
