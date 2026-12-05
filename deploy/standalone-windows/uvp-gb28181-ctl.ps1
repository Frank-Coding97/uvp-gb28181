#Requires -Version 5.1
<#
  UVP-GB28181 统一视频接入平台 · Windows 绿色安装包 —— 控制脚本

  用法（包目录下执行）：
      .\uvp-gb28181-ctl.ps1 start      启动全部组件
      .\uvp-gb28181-ctl.ps1 stop       停止全部组件（零残留）
      .\uvp-gb28181-ctl.ps1 restart    重启
      .\uvp-gb28181-ctl.ps1 status     查看运行状态
      .\uvp-gb28181-ctl.ps1 reset-password   忘记了登录口令时，把管理员口令还原成出厂口令
  也可以直接双击同目录的 start.cmd / stop.cmd / status.cmd / reset-password.cmd。

  ⛔⛔ 本文件必须保存为 **UTF-8 with BOM**。
     Windows PowerShell 5.1 读 .ps1 时若没有 BOM，会按系统 ANSI 代码页（简中=GBK）
     解码 —— 中文注释与字符串会变成乱码，轻则输出花屏、重则**语法错误**（引号被吃掉）。
     出包脚本 build-standalone.ps1 里有硬校验，缺 BOM 直接拒绝打包。

  ⛔ 输出编码：启动时把 [Console]::OutputEncoding 设成 UTF-8，否则子进程（Go 写的
     uvp-setup.exe、后端）输出的中文会被 PowerShell 按 GBK 解码成乱码。

  与 Linux 版（deploy/standalone/uvp-gb28181-ctl.sh）的对应关系：
     - 端口规划、启动/停止顺序、目录布局、幂等语义**完全一致**；
     - 差异只在实现手段：bash→PowerShell、openssl→uvp-setup certgen、
       内嵌 Python→uvp-setup（编译好的 exe，客户机不需要 Python）。
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [string]$Action = 'start',
    # 仅供升级助手使用：migrate 要跑**新包**里的后端，而不是本目录的旧程序。
    [Parameter(Position = 1)]
    [string]$ServerBinary = ''
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false } catch { }
$OutputEncoding = [Console]::OutputEncoding

$Root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location -LiteralPath $Root
# ------------------------------------------------ 升级助手通信文件路径 ----
# ⛔⛔ Windows 的 AF_UNIX 本地通信通道对路径长度有硬限制：sun_path 共 108 字节
#    （含结尾 NUL），可用 107 字节。包内 run\updater.sock 会**随解压目录一起变长**，
#    客户把压缩包套两层、或解压到很深的用户目录就悄悄超限：助手报
#    bind: invalid argument、后端报 connect: invalid argument，「服务升级」页
#    一律 503，日志里完全看不出根因（2026-11-10 在 222 上实测，现场正好 108
#    字节，只差一个字；把内层目录改名为 app 后 79 字节，立刻恢复）。
# ⇒ 优先仍用包内路径（绿色包自包含）；超限时自动改放到**固定短目录**，
#    路径与安装根解耦、长度恒定，助手 --socket 与后端 UVP_UPDATER_SOCKET
#    都读同一个 $UpdaterSocket。文件名带安装根的短指纹，同机多套实例不串。
# ⚠️ 上限 107 必须与 Go 侧 internal/upgrade.MaxSocketPathBytes 保持一致；
#    必须有防回归测试 scripts/standalone-windows-updater-path-and-lock.test.mjs。
$script:UpdaterSocketFallback = $false
function Resolve-UpdaterSocketPath {
    param([string]$Preferred, [string]$RootPath)
    $limit = 107
    # ⛔ 按 UTF-8 **字节**数判，不是字符数：中文目录一个字占 3 字节。
    if ([System.Text.Encoding]::UTF8.GetByteCount($Preferred) -le $limit) {
        return $Preferred
    }
    $script:UpdaterSocketFallback = $true
    $programData = $env:ProgramData
    if ([string]::IsNullOrWhiteSpace($programData)) { $programData = 'C:\ProgramData' }
    $shortDir = Join-Path $programData 'uvp-updater'
    try {
        New-Item -ItemType Directory -Force -Path $shortDir -ErrorAction Stop | Out-Null
    } catch {
        throw "安装目录过深，且无法创建升级助手短路径目录 $shortDir ：$($_.Exception.Message)。请把本包移到更短的目录（例如 D:\uvp）后重试。"
    }
    # Windows 路径大小写不敏感；统一大写再取指纹，保证同一安装根每次算出同一个文件，
    # 就地升级（替换包内文件但安装根不变）前后也不会换 socket。
    $sha = [System.Security.Cryptography.SHA1]::Create()
    $hashBytes = $sha.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($RootPath.ToUpperInvariant()))
    $sha.Dispose()
    $digest = ([System.BitConverter]::ToString($hashBytes)).Replace('-', '').Substring(0, 12).ToLowerInvariant()
    $fallback = Join-Path $shortDir ("u-{0}.sock" -f $digest)
    if ([System.Text.Encoding]::UTF8.GetByteCount($fallback) -gt $limit) {
        throw "升级助手通信文件路径仍过长（$([System.Text.Encoding]::UTF8.GetByteCount($fallback)) 字节，上限 $limit 字节）：$fallback 。请把本包移到更短的目录（例如 D:\uvp），或删掉解压时多出来的同名文件夹层后重试。"
    }
    return $fallback
}


# ---------------------------------------------------------------- 目录布局 ----
$BinDir      = Join-Path $Root 'bin'
$VendorDir   = Join-Path $Root 'vendor'
$DataDir     = Join-Path $Root 'data'
$LogsDir     = Join-Path $Root 'logs'
$RunDir      = Join-Path $Root 'run'
$ConfDir     = Join-Path $Root 'config'
$ConfFile    = Join-Path $ConfDir 'config.yml'
$EnvFile     = Join-Path $ConfDir 'config.env'
# ⭐ 2026-10-20：上次落盘的端口值。端口"改没改过"靠它与 config.env 比对判定，
#   客户因此**不用**手写 UVP_USER_SET_ 标记（见 Resolve-Port 注释）。
$BaselineFile = Join-Path $ConfDir '.port-baseline'

$ServerExe   = Join-Path $BinDir 'uvp-server.exe'
$SetupExe    = Join-Path $BinDir 'uvp-setup.exe'
$RedisDir    = Join-Path $VendorDir 'redis'
$RedisExe    = Join-Path $RedisDir 'redis-server.exe'
$RedisCli    = Join-Path $RedisDir 'redis-cli.exe'
$ZlmDir      = Join-Path $VendorDir 'zlm'
$ZlmExe      = Join-Path $ZlmDir 'MediaServer.exe'
# ---- ZLM 配置文件（两份，职责必须分开）----
#   $ZlmIniPkg 随包发布的**模板**（vendor\zlm\config.ini），升级时原地覆盖；
#   $ZlmIni    MediaServer **真正加载**的那份（config\zlm.ini），在持久目录里，
#              升级不动它。
# ⛔⛔ 以前 ZLM 直接读包内那份 ⇒ 每次在线升级都被换成出厂模板，现场在平台页面里
#   设过的 [rtc] externIP（以及其它调过的键）全部被重置，表现是「升级完对讲又没声
#   了」且没有任何提示。Linux 版与 Docker 版都是持久副本，这里对齐。
# ⚠️ ZLM 收到 setServerConfig 会写回它加载的那个文件 ⇒ 只能有一份真源。
$ZlmIniPkg   = Join-Path $ZlmDir 'config.ini'
$ZlmIni      = Join-Path $ConfDir 'zlm.ini'
$NginxDir    = Join-Path $VendorDir 'nginx'
$NginxExe    = Join-Path $NginxDir 'nginx.exe'
$NginxConf   = Join-Path $NginxDir 'conf\nginx.conf'
$NginxTpl    = Join-Path $NginxDir 'conf\nginx.conf.template'
$NginxCrt    = Join-Path $NginxDir 'conf\uvp.crt'
$NginxKey    = Join-Path $NginxDir 'conf\uvp.key'
# ⛔ ZLM 的 SSL 证书刻意放在**它自己目录下**，启动时只传裸文件名：
#   MediaServer.exe 用窄字符路径开文件，包里带了中文/空格的安装目录会出问题；
#   裸文件名 + 工作目录是零路径编码风险的做法。
$ZlmSslPem   = Join-Path $ZlmDir 'uvp-ssl.pem'
$RedisConf   = Join-Path $DataDir 'redis\redis.conf'
$Baseline    = Join-Path $Root 'resource\baseline\baseline.sql'
$DbPath      = Join-Path $DataDir 'uvp.db'
$PublicDir   = Join-Path $Root 'resource\public'

$BackendPidFile = Join-Path $RunDir 'backend.pid'
$RedisPidFile   = Join-Path $RunDir 'redis.pid'
$ZlmPidFile     = Join-Path $RunDir 'zlm.pid'
$NginxPidFile   = Join-Path $RunDir 'nginx.pid'

# ---------------------------------------------------------------- 升级助手 ----
# 与 Linux 版布局一致：updater\ 固定在安装根，不随版本切换被替换。
# ⛔ 助手用 Unix 域套接字（Windows 10 1803+ 的 AF_UNIX），不是命名管道 ——
#    Go 的 net 包在 Windows 上支持 unix socket，后端 CallUnix 一行都不用改。
$UpdaterDir     = Join-Path $Root 'updater'
$UpdaterExe     = Join-Path $UpdaterDir 'uvp-updater.exe'
$UpdaterCtl     = Join-Path $Root 'uvp-gb28181-ctl.cmd'
# ⛔ 见上方 Resolve-UpdaterSocketPath：超过 107 字节会自动改用固定短目录。
$UpdaterSocket  = Resolve-UpdaterSocketPath -Preferred (Join-Path $RunDir 'updater.sock') -RootPath $Root
$UpdaterState   = Join-Path $Root 'updater-state'
$UpdaterReg     = Join-Path $ConfDir 'updater-registration.json'
$UpdaterPidFile = Join-Path $RunDir 'updater.pid'
$UpdaterLog     = Join-Path $LogsDir 'updater.log'
$UpgradeInbox   = Join-Path $DataDir 'upgrade-inbox'
$ReadinessPath  = '/internal/updater/readiness'

# ---------------------------------------------------------------- 输出样式 ----
# 三级缩进：`[uvp-gb28181] 阶段行` / `（14 格）✓ 结果行` / `（14 格）· 明细行`
# ⛔ IND 必须等于标签宽度「[uvp-gb28181] 」= 14 格，三个平台（Linux/Windows/uvp-setup）共用这个宽度。
$script:IND = '              '
$script:UseColor = (-not [Console]::IsOutputRedirected) -and (-not $env:NO_COLOR)
$C = @{ rst = ''; tag = ''; ok = ''; warn = ''; err = ''; dim = ''; hl = '' }
if ($script:UseColor) {
    $C.rst  = [char]27 + '[0m'
    $C.tag  = [char]27 + '[36m'
    $C.ok   = [char]27 + '[32m'
    $C.warn = [char]27 + '[33m'
    $C.err  = [char]27 + '[31m'
    $C.dim  = [char]27 + '[90m'
    $C.hl   = [char]27 + '[1;32m'   # 收尾的访问地址：加粗亮绿（整个安装过程只此一处）
}

function Write-UvpLog  { param([string]$Message) Write-Host ("{0}[uvp-gb28181]{1} {2}" -f $C.tag, $C.rst, $Message) }
function Write-UvpDet  { param([string]$Message) Write-Host ("{0}{1}" -f $script:IND, $Message) }
function Write-UvpOk   { param([string]$Message) Write-Host ("{0}{1}✓{2} {3}" -f $script:IND, $C.ok, $C.rst, $Message) }
function Write-UvpWarn { param([string]$Message) Write-Host ("{0}{1}!{2} {3}" -f $script:IND, $C.warn, $C.rst, $Message) }
function Write-UvpErr  { param([string]$Message) Write-Host ("{0}{1}✗{2} {3}" -f $script:IND, $C.err, $C.rst, $Message) }

function Fail {
    param([string]$Message)
    Write-Host ("{0}[uvp-gb28181][ERROR]{1} {2}" -f $C.err, $C.rst, $Message)
    exit 1
}

# 写 UTF-8 **不带 BOM**。⛔ PowerShell 5.1 的 `Set-Content -Encoding UTF8` 会**加 BOM**，
# 而 BOM 一旦落进 redis.conf 这种逐行解析的配置文件里，第一行就变成 `\ufeff#...`
# —— 有些解析器认，有些直接报错；干脆统一写成无 BOM。
function Write-Utf8NoBom {
    param([string]$Path, [string]$Text)
    [System.IO.File]::WriteAllText($Path, $Text, (New-Object System.Text.UTF8Encoding $false))
}

# 跑一个原生命令，返回合并后的输出（stdout+stderr），**且绝不因它写 stderr 而中断脚本**。
#
# ⛔⛔ 为什么不能简单地写 `& cmd *> $null` 或 `& cmd 2>&1 | Out-Null`：
#   PS 5.1 里原生命令的 stderr **只要被重定向**就会被包装成 ErrorRecord，而本脚本开头是
#   `$ErrorActionPreference = 'Stop'` ⇒ 它被升格成**终止性异常**，脚本当场中断。
#   `2>&1 | Out-Null` 也救不了 —— 合并后的 ErrorRecord 照样归 ErrorActionPreference 管
#   （这一点实测确认过，别以为加了 `2>&1` 就没事）。
#   对照：**不加任何重定向**的原生命令，stderr 直通控制台、不生成 ErrorRecord，
#   所以下面 uvp-setup 那几处调用能正常走到 `$LASTEXITCODE` 判断。
#   实测代价：stop 一上来就死在 `nginx -s quit` 上，连"管理页面已停止"都打不出来，
#   退出码却是 1，看起来像"停止功能坏了"。⇒ 唯一可靠的做法是**临时降级**再执行。
function Invoke-NativeText {
    param([string]$Exe, [string[]]$Arguments = @())
    $prev = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        return (& $Exe @Arguments 2>&1 | Out-String)
    } finally {
        $ErrorActionPreference = $prev
    }
}

# 同上，但**丢弃输出**。停止路径上的 taskkill / nginx -s quit / redis shutdown 用它。
function Invoke-NativeQuiet {
    param([string]$Exe, [string[]]$Arguments = @())
    $null = Invoke-NativeText -Exe $Exe -Arguments $Arguments
}

# 给原生命令行参数加引号。
#
# ⛔⛔ `Start-Process -ArgumentList` **不会**自动给含空格的参数加引号（它只是把数组
#   用空格拼起来），所以路径里的空格会把参数切碎 —— 必须自己加。
# ⛔⛔ 但**绝不能**对一个以反斜杠结尾的值加引号：Windows 命令行里 `"F:\a\"` 的
#   `\"` 会被读成**转义引号**，参数直接跑偏（本项目在 `nginx -s quit` 上踩过）。
#   这里的做法是把结尾的 `\` 去掉再加引号 —— nginx 的 `-p` 自己会补分隔符。
function Quote-NativeArg {
    param([string]$Value)
    return '"' + $Value.TrimEnd('\') + '"'
}

# ---------------------------------------------------------------- 端口规划 ----
# ⛔⛔ Windows 版用 **15500-15564**，与 Linux 版（51000-51064，见
#   deploy/standalone/PORTS.md）**刻意不一致** —— 这不是笔误，是被 Windows 逼出来的：
#
#   Windows 有一段「动态端口范围」（默认为 49152-65535，本机实测被改成了
#   50000-55000）。落在这段里的端口会被系统**预留**，任何程序去 bind 都直接返回
#   WSAEACCES(拒绝访问) —— 而且是**静默**的：
#     · ZLM 的 TCP 端口绑得上，一到 RTP 的 UDP 端口就 `bind sock6 permission denied`
#       ⇒ 进程起来 1 秒后自杀；
#     · SIP 的 UDP 端口同样绑不上 ⇒ 客户设备永远注册不上，而平台侧看不出任何错。
#   判断方法（管理员 CMD）：netsh int ipv4 show excludedportrange protocol=udp
#   ⇒ 打印出来的保留段里若含 50000-51064，那一整段就全废了。
#   ⚠️ 只有**不带 `*` 号**的那些段才真的挡住 bind；带 `*` 的（Administered）只影响
#     系统临时端口分配，手工 bind 照样能成——实测确认过，别拿它当"已经安全"的证据。
#
#   ⛔ 为什么是 15500 而不是 15000（本文件第一版选的就是 15000）：
#     **深信服终端软件**（SangforPromoteService.exe，政企内网机很常见）常驻监听
#     `127.0.0.1:15000` ⇒ 绿色包默认端口正好撞上它，装在那种机器上**开箱即挂**。
#     ⇒ 整段再上移 500，避开这一带。⚠️ 端口预检能拦住（会明确报"TCP 15500 被谁占"），
#       但"开箱即用"不该依赖用户先改配置。
#
#   ⇒ Windows 版整体挪到 **15500-15564**（在动态段之外，且避开常见软件占用）。
#     代价：与 Linux 版端口不同，**跨平台迁移要改 config\config.env**，
#     README 里有对照表。
#
# 结构仍是连续无空洞的 65 个端口，一条防火墙规则即可覆盖：
# ⛔⛔ 2026-10-19 端口重排（老板定）：**明文 15500 / HTTPS 15501**。
#   上一版正好相反（HTTPS 15500 / HTTP 15501）。这两个默认值必须**成对**改，
#   只改一个就等于让两个 listen 抢同一端口；且 Windows 与 Linux 的语义要一致
#   （Linux 是 51000 明文 / 51001 HTTPS），否则同一份文档两种说法。
$PortDefault = @{
    HTTP           = 15502   # 后端 HTTP
    REDIS          = 15503   # Redis（仅回环）
    HTTPS          = 15501   # nginx HTTPS（浏览器入口，默认关闭）
    NGINX_HTTP     = 15500   # nginx HTTP（默认入口；开 HTTPS 后跳转 + 明文 API）
    ZLM_HTTP       = 15504
    ZLM_SSL        = 15507
    ZLM_RTSP       = 15505
    ZLM_RTMP       = 15506
    ZLM_RTC        = 15508
    ZLM_SIGNALING  = 15509
    ZLM_SIGNALING_SSL = 15510
    ZLM_SRT        = 15511
    ZLM_ONVIF      = 15512
    ZLM_ICE        = 15513
    ZLM_RTP_PROXY  = 15514
}
$ZlmRtpRange = '15514-15563'
$SipPort     = 15564

# 用户可改的端口键：**全部 16 个**（4 主 + ZLM 的 11 个数字端口）。
# RTP 段是字符串（"15514-15563"），不能走 [int] 转换，单独在 Get-Config 里判。
# ⛔ 这份表必须与 uvp-setup/portsync.go 的 markerKeys 逐字一致。
$PortEnvKeys = @{
    HTTP       = 'UVP_HTTP_PORT'
    REDIS      = 'UVP_REDIS_PORT'
    HTTPS      = 'UVP_HTTPS_PORT'
    NGINX_HTTP = 'UVP_NGINX_HTTP_PORT'
    ZLM_HTTP           = 'UVP_ZLM_HTTP_PORT'
    ZLM_SSL            = 'UVP_ZLM_SSL_PORT'
    ZLM_RTSP           = 'UVP_ZLM_RTSP_PORT'
    ZLM_RTMP           = 'UVP_ZLM_RTMP_PORT'
    ZLM_RTC            = 'UVP_ZLM_RTC_PORT'
    ZLM_SIGNALING      = 'UVP_ZLM_SIGNALING_PORT'
    ZLM_SIGNALING_SSL  = 'UVP_ZLM_SIGNALING_SSL_PORT'
    ZLM_SRT            = 'UVP_ZLM_SRT_PORT'
    ZLM_ONVIF          = 'UVP_ZLM_ONVIF_PORT'
    ZLM_ICE            = 'UVP_ZLM_ICE_PORT'
    ZLM_RTP_PROXY      = 'UVP_ZLM_RTP_PROXY_PORT'
}
$ZlmRtpRangeKey = 'UVP_ZLM_RTP_RANGE'

function Read-EnvFileMap {
    param([string]$Path)
    $map = @{}
    if (-not (Test-Path -LiteralPath $Path)) { return $map }
    foreach ($line in (Get-Content -LiteralPath $Path -Encoding UTF8)) {
        $trimmed = $line.Trim()
        if ($trimmed -eq '' -or $trimmed.StartsWith('#')) { continue }
        $idx = $trimmed.IndexOf('=')
        if ($idx -lt 1) { continue }
        $map[$trimmed.Substring(0, $idx)] = $trimmed.Substring($idx + 1)
    }
    return $map
}

# Test-FreshInstall 判断「这个包**从没启动过**」。
#
# ⛔⛔ 为什么必须单独判（2026-11-09，与 Linux 版是同一个洞）：
#   全新解压的包里没有 config\.port-baseline，于是判据 ② 恒不成立 ⇒
#   客户在**第一次启动之前**改掉的端口完全不生效，静默回退到出厂默认段
#   （Linux 版实测：改成 53000 段后 start 仍报 51008，全程零提示）。
#   根因是「无基线」被当成同一种状态：它既可能是老包升级（config.env 里全是
#   上一版的旧默认值，绝不能采纳），也可能是全新装机（就是现场要的值，必须采纳）。
#   ⇒ 用「只有真正启动过才会生成」的两个产物区分：
#       data\uvp.db（建库产物）、logs\backend.log（后端首启产物）
function Test-FreshInstall {
    if (Test-Path -LiteralPath $DbPath) { return $false }
    if (Test-Path -LiteralPath (Join-Path $LogsDir 'backend.log')) { return $false }
    return $true
}

# Resolve-Port：环境变量 > config.env（用户设过的）> 默认值。
#
# 「用户设过」的判据（任一成立）：
#   ① `UVP_USER_SET_<KEY>=1` 标记 —— 历史机制，一旦写上就永久生效；
#   ② 文件里的值 **≠** config\.port-baseline 里记的上次落盘值；
#   ③ **全新安装**（包从没启动过、也没有基线）—— config.env 里就是现场意图。
#
# ⛔ 为什么必须看标记/基线：老包写进去的旧默认值不能当成「用户设的」，
#   否则升级包以后客户会莫名停在旧端口规划上（Linux 版为此踩过两次）。
# ⭐ 2026-10-20 加 ②（与 Linux 版同一套）：客户改端口只需改值，
#   不用再记"还要补一行 UVP_USER_SET_…=1"，漏写就静默失效并被覆盖。
#   老包没有 .port-baseline ⇒ ② 恒不成立 ⇒ 升级语义与之前完全一致。
# ⚠️ ③ 是 2026-11-09 补的（与 Linux 版同一处）：② 把「无基线」一律当升级，
#   连全新装机的第一次启动也误伤了。③ 只认"跑过才会生成"的产物，
#   因此不会让老包升级被误判成新装。
# ⛔⛔ 2026-11-10 现场事故护栏：出包一度把 16 个端口写成「KEY=」+「下一行才是数字」，
#   判据 ③（全新安装以 config.env 为准）把等号后的空值当成现场意图，启动即拒启。
#   ⇒ 空值 / 非数字 / 越界一律视为「没设」，回退出厂默认；坏配置最多让改端口失效，
#     绝不该让平台起不来。出包侧另有写盘前逐行校验，这里是第二道。
function Test-PortValue {
    param([string]$Value)
    if ($Value -notmatch '^\d{1,5}$') { return $false }
    $n = [int]$Value
    return ($n -ge 1 -and $n -le 65535)
}
function Test-RtpRangeValue {
    param([string]$Value)
    return ($Value -match '^\d{1,5}-\d{1,5}$')
}
function Test-PortLikeValue {
    param([string]$Key, [string]$Value)
    if ($Key -eq $ZlmRtpRangeKey) { return (Test-RtpRangeValue $Value) }
    return (Test-PortValue $Value)
}

function Resolve-Port {
    param([string]$Name, [hashtable]$EnvMap, [ref]$UserSetKeys, [hashtable]$Baseline)
    $envKey = $PortEnvKeys[$Name]
    $fromEnv = [Environment]::GetEnvironmentVariable($envKey)
    if ($fromEnv -and (Test-PortValue $fromEnv)) {
        $UserSetKeys.Value += $envKey
        return [int]$fromEnv
    }
    if ($EnvMap.ContainsKey('UVP_USER_SET_' + $envKey) -and $EnvMap.ContainsKey($envKey) -and
        (Test-PortValue ($EnvMap[$envKey]))) {
        $UserSetKeys.Value += $envKey
        return [int]$EnvMap[$envKey]
    }
    if ($Baseline -and $Baseline.ContainsKey($envKey) -and $EnvMap.ContainsKey($envKey) -and
        $Baseline[$envKey] -ne $EnvMap[$envKey] -and (Test-PortValue ($EnvMap[$envKey]))) {
        $UserSetKeys.Value += $envKey
        return [int]$EnvMap[$envKey]
    }
    # ③ 全新安装：没有基线可依，config.env 里的**合法**值就是现场要的值。
    if ($Baseline.Count -eq 0 -and $EnvMap.ContainsKey($envKey) -and (Test-FreshInstall) -and
        (Test-PortValue ($EnvMap[$envKey]))) {
        $UserSetKeys.Value += $envKey
        return [int]$EnvMap[$envKey]
    }
    return [int]$PortDefault[$Name]
}

function Resolve-RtpRange {
    param([hashtable]$EnvMap, [ref]$UserSetKeys, [hashtable]$Baseline)
    $fromEnv = [Environment]::GetEnvironmentVariable($ZlmRtpRangeKey)
    if ($fromEnv -and (Test-RtpRangeValue $fromEnv)) {
        $UserSetKeys.Value += $ZlmRtpRangeKey
        return $fromEnv
    }
    if ($EnvMap.ContainsKey('UVP_USER_SET_' + $ZlmRtpRangeKey) -and
        $EnvMap.ContainsKey($ZlmRtpRangeKey) -and (Test-RtpRangeValue ($EnvMap[$ZlmRtpRangeKey]))) {
        $UserSetKeys.Value += $ZlmRtpRangeKey
        return $EnvMap[$ZlmRtpRangeKey]
    }
    if ($Baseline -and $Baseline.ContainsKey($ZlmRtpRangeKey) -and
        $EnvMap.ContainsKey($ZlmRtpRangeKey) -and
        $Baseline[$ZlmRtpRangeKey] -ne $EnvMap[$ZlmRtpRangeKey] -and
        (Test-RtpRangeValue ($EnvMap[$ZlmRtpRangeKey]))) {
        $UserSetKeys.Value += $ZlmRtpRangeKey
        return $EnvMap[$ZlmRtpRangeKey]
    }
    # ③ 全新安装：段值同样要采纳（否则改了 RTP 段等于没改），但只采纳合法值。
    if ($Baseline.Count -eq 0 -and $EnvMap.ContainsKey($ZlmRtpRangeKey) -and (Test-FreshInstall) -and
        (Test-RtpRangeValue ($EnvMap[$ZlmRtpRangeKey]))) {
        $UserSetKeys.Value += $ZlmRtpRangeKey
        return $EnvMap[$ZlmRtpRangeKey]
    }
    return $script:ZlmRtpRange
}

function Get-Config {
    $envMap = Read-EnvFileMap -Path $EnvFile
    # 坏配置只提示一次（16 个端口全坏时别刷屏），把「为什么没按文件里的值走」说清楚。
    $badPortKeys = @()
    foreach ($key in (@($PortEnvKeys.Values) + $ZlmRtpRangeKey)) {
        if ($envMap.ContainsKey($key) -and
            -not (Test-PortLikeValue -Key $key -Value ($envMap[$key]))) {
            $badPortKeys += $key
        }
    }
    if ($badPortKeys.Count -gt 0) {
        Write-UvpWarn "config.env 里 $($badPortKeys.Count) 个端口值为空或非法（如 $($badPortKeys[0])），已忽略并使用出厂默认端口"
    }
    # 基线：上次落盘的端口值（uvp-setup ports-sync --baseline 写的）。
    # ⛔ 不存在是**正常**的：老包升级上来第一次启动就是这种状态
    #   ⇒ 判据 ② 不成立，全部按本包默认值走（正是"跟着新端口规划"的语义）。
    $baseline = @{}
    if (Test-Path -LiteralPath $BaselineFile) {
        $baseline = Read-EnvFileMap -Path $BaselineFile
    }
    $userSet = @()
    $ref = [ref]$userSet
    $ports = @{
        HTTP          = Resolve-Port -Name 'HTTP'       -EnvMap $envMap -UserSetKeys $ref -Baseline $baseline
        REDIS         = Resolve-Port -Name 'REDIS'      -EnvMap $envMap -UserSetKeys $ref -Baseline $baseline
        HTTPS         = Resolve-Port -Name 'HTTPS'      -EnvMap $envMap -UserSetKeys $ref -Baseline $baseline
        NGINX_HTTP    = Resolve-Port -Name 'NGINX_HTTP' -EnvMap $envMap -UserSetKeys $ref -Baseline $baseline
    }
    foreach ($key in @('ZLM_HTTP','ZLM_SSL','ZLM_RTSP','ZLM_RTMP','ZLM_RTC','ZLM_SIGNALING',
                       'ZLM_SIGNALING_SSL','ZLM_SRT','ZLM_ONVIF','ZLM_ICE','ZLM_RTP_PROXY')) {
        $ports[$key] = Resolve-Port -Name $key -EnvMap $envMap -UserSetKeys $ref -Baseline $baseline
    }
    $script:ZlmRtpRange = Resolve-RtpRange -EnvMap $envMap -UserSetKeys $ref -Baseline $baseline
    if ($script:ZlmRtpRange -notmatch '^\d+-\d+$') {
        Fail "UVP_ZLM_RTP_RANGE 格式无效：$($script:ZlmRtpRange)（应形如 15514-15563）"
    }
    $rangeParts = ([string]$script:ZlmRtpRange).Split('-')
    $rangeStart = [int]$rangeParts[0]
    $rangeEnd = [int]$rangeParts[1]
    if ($rangeStart -lt 1024 -or $rangeEnd -gt 65535 -or $rangeStart -gt $rangeEnd) {
        Fail "UVP_ZLM_RTP_RANGE 超出合法范围：$($script:ZlmRtpRange)（要求 1024 ≤ 起点 ≤ 终点 ≤ 65535）"
    }
    # ⛔⛔ 段起点必须 = rtp_proxy 端口（客户最容易只改其中一个）。规则与 Linux 版
    #   ctl.sh 的 resolve_rtp_pair **逐条一致**，不猜：
    #     ① 两个都改过且不一致 ⇒ 失败（矛盾指令，替客户选哪个都是错的）
    #     ② 只改段            ⇒ proxy 跟随段起点
    #     ③ 只改 proxy        ⇒ 段以 proxy 为起点平移、保持原段长
    $proxySet = (@($ref.Value) -contains $PortEnvKeys['ZLM_RTP_PROXY'])
    $rangeSet = (@($ref.Value) -contains $ZlmRtpRangeKey)
    if ($ports['ZLM_RTP_PROXY'] -ne $rangeStart) {
        if ($proxySet -and $rangeSet) {
            Fail "UVP_ZLM_RTP_PROXY_PORT=$($ports['ZLM_RTP_PROXY']) 与 UVP_ZLM_RTP_RANGE=$($script:ZlmRtpRange) 的起点冲突：两者必须同一个端口。"
        }
        if ($rangeSet) {
            $ports['ZLM_RTP_PROXY'] = $rangeStart
            Write-UvpLog "rtp_proxy 端口跟随 RTP 段起点：$rangeStart"
        } else {
            $len = $rangeEnd - $rangeStart + 1
            $newEnd = [int]$ports['ZLM_RTP_PROXY'] + $len - 1
            if ($newEnd -gt 65535) {
                Fail "UVP_ZLM_RTP_PROXY_PORT=$($ports['ZLM_RTP_PROXY']) 配上原段长 $len 会越过 65535（段尾 $newEnd）。"
            }
            $script:ZlmRtpRange = "$($ports['ZLM_RTP_PROXY'])-$newEnd"
            Write-UvpLog "RTP 段跟随 rtp_proxy 端口平移：$($script:ZlmRtpRange)"
        }
    }
    # ⛔ 必须 `@(...)` 包一层：`Resolve-Port` 一次都没命中时 `$ref.Value` 可能仍是
    #   空数组（也可能被 `+=` 折成单个字符串），包一层后 `.Count` 才可靠。
    # ⛔ 默认不开 HTTPS：新装的管理页走明文 HTTP，由管理员在「系统配置 → HTTPS」
    #   里自行开启。后端 uvp-setup https-render 首次启动会把这份默认落盘到
    #   data\https\settings.json，之后的启停与端口规划都以落盘值为准。
    #   （存量实例已落盘的不受影响；不要为了"默认开"改回 $true。）
    $script:HttpsEnabled = $false
    $httpsState = Join-Path $DataDir 'https\settings.json'
    if (Test-Path -LiteralPath $httpsState) {
        $savedHttps = Get-Content -LiteralPath $httpsState -Raw -Encoding UTF8 | ConvertFrom-Json
        if ($savedHttps.enabled -isnot [bool] -or $savedHttps.port -lt 1 -or $savedHttps.port -gt 65535) { Fail 'HTTPS 配置文件无效' }
        $script:HttpsEnabled = $savedHttps.enabled
        $ports.HTTPS = [int]$savedHttps.port

        # ⛔⛔ 端口重排（2026-10-19：明文 15500 / HTTPS 15501）后的存量迁移：
        #   上一版把 HTTPS 落盘成 15500，而 15500 现在是**明文端口** ⇒
        #   两个 listen 抢同一端口，nginx 直接起不来（或 https-render 报
        #   "HTTPS 端口不能与 HTTP 端口相同"），客户完全看不出是升级导致的。
        #   ⇒ 只在**撞车**时迁移；手工设过的 8443 之类一律不碰。
        if ($ports.HTTPS -eq $ports.NGINX_HTTP) {
            Write-UvpLog "HTTPS 端口 $($ports.HTTPS) 与本包明文端口相同（旧版遗留），自动迁移到 $($PortDefault.HTTPS)"
            & $SetupExe https-repair-port --root $Root `
                --conflict ([string]$ports.NGINX_HTTP) --fallback ([string]$PortDefault.HTTPS)
            if ($LASTEXITCODE -ne 0) { Fail "HTTPS 端口迁移失败（$httpsState）—— 两个监听不能同端口" }
            $ports.HTTPS = [int]$PortDefault.HTTPS
        }
    }
    return @{ Ports = $ports; EnvMap = $envMap; UserSet = @($ref.Value) }
}

# 砍掉 YAML 标量里**引号外**的行尾注释，再剥掉包裹的引号。
#   `"123456"  # 登录页默认密码`  →  `123456`
# ⛔ 两步的顺序不能反：口令里带 `#` 是合法的（客户完全可能设成 `P#ssw0rd`），
#   先剥引号就会把它当成注释起点、把口令截断。
function ConvertFrom-YamlScalar {
    param([string]$Raw)
    $value = $Raw
    $cut = $value.Length
    $quote = ''
    for ($i = 0; $i -lt $value.Length; $i++) {
        $ch = $value[$i]
        if ($quote -ne '') {
            if ($ch -eq $quote) { $quote = '' }
        } elseif ($ch -eq '"' -or $ch -eq "'") {
            $quote = $ch
        } elseif ($ch -eq '#') {
            $cut = $i
            break
        }
    }
    $value = $value.Substring(0, $cut).Trim()
    if ($value.Length -ge 2) {
        $first = $value.Substring(0, 1)
        $last = $value.Substring($value.Length - 1, 1)
        if (($first -eq '"' -and $last -eq '"') -or ($first -eq "'" -and $last -eq "'")) {
            $value = $value.Substring(1, $value.Length - 2)
        }
    }
    return $value
}

# 读 config.yml 里 `server.demoaccount` 的出厂账号与口令 —— **只用于给用户提示**，
# 不参与任何业务逻辑。
#
# ⛔⛔ 为什么要读配置、而不是继续写死（2026-10-15 修）：本文件的启动横幅原先印的是
#   `admin / admin123`，而 2026-10-08 之后出厂口令已改成由后端读
#   config.yml 的 `server.demoaccount.defaultpassword`（当前是 `123456`；seed 里 admin 的
#   bcrypt 哈希就是它的哈希，契约见 server/resource/database/password_bootstrap_contract_test.go）。
#   ⇒ 那行文案是**错的**：客户照着试会白扣两次尝试次数，第 3 次直接锁 600 秒，
#   然后来报「初始口令不对 / 登不进去」。改成从配置读之后，配置改了横幅自动跟着变。
function Get-DemoCredential {
    $user = ''
    $pass = ''
    if (-not (Test-Path -LiteralPath $ConfFile)) { return @{ User = $user; Password = $pass } }
    $inSection = $false
    $sectionIndent = 0
    foreach ($line in (Get-Content -LiteralPath $ConfFile -Encoding UTF8)) {
        $trimmed = $line.Trim()
        if ($trimmed -eq '' -or $trimmed.StartsWith('#')) { continue }
        if ($trimmed -match '^demoaccount\s*:\s*(#.*)?$') {
            # ⛔ 按**缩进层级**定位，不能只认顶格：config.yml 里 demoaccount 是嵌套段
            #   （server: → demoaccount:，2 空格缩进），认顶格的话永远找不到。
            $inSection = $true
            $sectionIndent = $line.Length - $line.TrimStart().Length
            continue
        }
        if (-not $inSection) { continue }
        $indent = $line.Length - $line.TrimStart().Length
        if ($indent -le $sectionIndent) { $inSection = $false; continue }
        if ($trimmed -match '^defaultusername\s*:\s*(.*)$') {
            $user = ConvertFrom-YamlScalar -Raw $Matches[1]
        } elseif ($trimmed -match '^defaultpassword\s*:\s*(.*)$') {
            $pass = ConvertFrom-YamlScalar -Raw $Matches[1]
        }
    }
    return @{ User = $user; Password = $pass }
}

# ---------------------------------------------------------------- 组件基元 ----
function Get-Version {
    $versionFile = Join-Path $Root 'version.json'
    if (Test-Path -LiteralPath $versionFile) {
        try {
            $json = Get-Content -LiteralPath $versionFile -Raw -Encoding UTF8 | ConvertFrom-Json
            if ($json.version) { return [string]$json.version }
        } catch { }
    }
    return ''
}

function Test-TcpPort {
    param([int]$Port, [int]$TimeoutMs = 400)
    $client = New-Object System.Net.Sockets.TcpClient
    try {
        $task = $client.ConnectAsync('127.0.0.1', $Port)
        if (-not $task.Wait($TimeoutMs)) { return $false }
        return $client.Connected
    } catch {
        return $false
    } finally {
        $client.Close()
    }
}

function Get-PidFromFile {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) { return 0 }
    $raw = (Get-Content -LiteralPath $Path -ErrorAction SilentlyContinue | Select-Object -First 1)
    $pidValue = 0
    if ([int]::TryParse(("$raw").Trim(), [ref]$pidValue)) { return $pidValue }
    return 0
}

# 端口的「真·可绑定性」探测 —— 这是端口占用扫描**看不见**的一类故障。
#
# ⛔⛔ 为什么光有 Get-NetTCPConnection / Get-NetUDPEndpoint 不够：
#   它们只能列出「**已经有进程占着**」的端口。而 Windows 另有一段「动态端口范围」
#   （默认 49152-65535，实测本机被改成了 50000-55000），落进这段的端口会被系统
#   **预留**（excluded port range）：
#     · 没有任何进程占用 ⇒ 占用扫描完全看不见；
#     · 任何程序去 bind 都直接 WSAEACCES「拒绝访问」。
#   后果（2026-10-10 实测，Windows 包的第一个产品级阻塞）：
#     ZLM 的 TCP 端口（HTTP/RTSP/RTMP）全绑得上，一到 RTP 的 UDP 就
#     `bind_sock6 | Bind socket failed: permission denied` ⇒ **进程起来 1 秒后自杀**；
#     SIP 的 UDP 端口同样绑不上 ⇒ 客户设备永远注册不上，而平台侧看不出任何错。
#   ⛔ 这种故障**换机器、重启系统都可能照样存在**（Hyper-V / WSL / Docker / 某些
#     安全软件会抢占并保留整段），所以必须能提前查出来、并说清怎么绕。
#
# 返回值：ok（能绑） / reserved（被系统保留，AccessDenied） / busy（被进程占用） / error
function Get-PortBindState {
    param([int]$Port, [ValidateSet('UDP', 'TCP')][string]$Protocol = 'UDP')
    $sock = $null
    try {
        # ⛔ 用 `[类型]::new(...)` 而不是 `New-Object -ArgumentList`：后者要靠反射去猜
        #   构造函数重载，碰上「三个枚举参数」这种签名有猜错的可能（报一堆找不到重载），
        #   而 PowerShell 5.1 已经支持 `::new()`，没有理由冒这个险。
        $af = [System.Net.Sockets.AddressFamily]::InterNetworkV6
        $sockType = if ($Protocol -eq 'UDP') {
            [System.Net.Sockets.SocketType]::Dgram
        } else {
            [System.Net.Sockets.SocketType]::Stream
        }
        $proto = if ($Protocol -eq 'UDP') {
            [System.Net.Sockets.ProtocolType]::Udp
        } else {
            [System.Net.Sockets.ProtocolType]::Tcp
        }
        # ⛔ 必须探 **IPv6 双栈**（`::`）：ZLM 起监听就是 `:::15514`，
        #   只探 127.0.0.1 会漏掉「IPv6 侧被保留」的情况。
        $sock = [System.Net.Sockets.Socket]::new($af, $sockType, $proto)
        $sock.Bind([System.Net.IPEndPoint]::new([System.Net.IPAddress]::IPv6Any, $Port))
        return 'ok'
    } catch [System.Net.Sockets.SocketException] {
        if ($_.Exception.SocketErrorCode -eq [System.Net.Sockets.SocketError]::AccessDenied) {
            return 'reserved'
        }
        return 'busy'
    } catch {
        return 'error'
    } finally {
        if ($sock) { try { $sock.Close() } catch { } }
    }
}

# 日志里有没有 ZLM「绑不上端口」的特征串。
# ⛔ ZLM 是**先绑 TCP 再绑 UDP**，UDP 一失败就整体退出 —— 所以 Wait-Port 探到 TCP
#   已经通的那一刻，进程其实已经在死了。光看端口会得出完全错误的结论。
function Test-ZlmBindFailure {
    param([string]$LogPath)
    if (-not (Test-Path -LiteralPath $LogPath)) { return $false }
    $tail = (Get-Content -LiteralPath $LogPath -Tail 80 -ErrorAction SilentlyContinue) -join "`n"
    # 硬特征串（ZLM 源码里的固定文案，出现即说明是绑定失败）
    if ($tail -match 'bind_sock|Bind socket failed|Start server failed|Unknown system error') { return $true }
    # ⚠️ `permission denied` 单看不够 —— 别的地方也可能出现这个词（例如访问某个文件被拒）。
    #   这里要求它**与 bind/listen/socket 出现在同一行**，才算端口绑定失败。
    if ($tail -match '(?i)(bind|listen|socket)[^\r\n]{0,120}permission denied') { return $true }
    return $false
}

function Test-PidAlive {
    param([int]$ProcessId)
    if ($ProcessId -le 0) { return $false }
    return [bool](Get-Process -Id $ProcessId -ErrorAction SilentlyContinue)
}

function Wait-Port {
    param([int]$Port, [int]$Tries = 100, [int]$SleepMs = 200, [string]$LogPath)
    for ($i = 0; $i -lt $Tries; $i++) {
        if (Test-TcpPort -Port $Port) { return $true }
        if ($LogPath -and (Test-Path -LiteralPath $LogPath)) {
            $tail = Get-Content -LiteralPath $LogPath -Tail 12 -ErrorAction SilentlyContinue
            if ($tail -match 'panic|FATAL|fatal error|startupFail') { return $false }
        }
        Start-Sleep -Milliseconds $SleepMs
    }
    return $false
}

function Start-Child {
    param(
        [string]$Name,
        [string]$Exe,
        [string[]]$Arguments,
        [string]$WorkDir,
        [string]$LogPath,
        [string]$PidPath
    )
    $out = $LogPath
    $err = "$LogPath.err"
    # ⛔⛔ `Start-Process -ArgumentList` 收到**空数组**会直接抛
    #   ParameterBindingValidationException：
    #   "The argument is null, empty, or an element of the argument collection contains a null value."
    #   —— 而**后端恰恰是无参数启动的**（调用点传 `-Arguments @()`），所以这条在首次启动
    #   必然命中，症状极具误导性：ZLM / nginx / Redis 全绿，一到后端整个脚本就终止、
    #   退出码 1，**却不打任何 `[uvp-gb28181][ERROR]` 行**（因为异常在 Fail 之前就抛了）。
    #   ⇒ 无参数时干脆**不传** -ArgumentList（改用 splat 组装）。
    #     数组里混进 $null 元素报的是同一句话，这里一并过滤掉。
    $argList = @($Arguments | Where-Object { $null -ne $_ })
    $sp = @{
        FilePath               = $Exe
        WorkingDirectory       = $WorkDir
        WindowStyle            = 'Hidden'
        PassThru               = $true
        RedirectStandardOutput = $out
        RedirectStandardError  = $err
    }
    if ($argList.Count -gt 0) { $sp['ArgumentList'] = $argList }
    $proc = Start-Process @sp
    if ($PidPath) { Set-Content -LiteralPath $PidPath -Value $proc.Id -Encoding ASCII }
    return $proc
}

function Stop-ProcessTree {
    param([int]$ProcessId, [int]$GraceMs = 4000, [string]$ExePath)
    # 返回 $true 表示「调用结束时这个进程确实不在了」。
    # ⛔⛔ 以前这个函数没有返回值，Stop-Component 也无条件 `$killed = $true` ——
    #   taskkill 因权限不足（服务是提权启动的，stop 是普通权限）写往 stderr 的
    #   「拒绝访问」被 Invoke-NativeQuiet 吞掉，脚本仍然打「已停止」。客户看到的是
    #   「exit 说停好了，可网页还能打开」。现在必须把「杀没杀掉」如实往上报。
    if ($ProcessId -le 0) { return $true }
    if (-not (Test-PidAlive -ProcessId $ProcessId)) { return $true }
    # ⛔ 先礼貌后强杀：Windows 没有 SIGTERM，Stop-Process 就是 TerminateProcess；
    #   用 taskkill /T 是为了把子进程（Cygwin 版 redis 的子 shell 等）一起带走。
    # ⛔⛔ 必须走 Invoke-NativeQuiet（它内部临时降 ErrorActionPreference）——
    #   直接 `& taskkill ... *> $null` 或 `2>&1 | Out-Null` 都会让 taskkill 写往 stderr 的
    #   「没有找到进程」被升格成终止性异常，详见 Invoke-NativeQuiet 的注释。
    Invoke-NativeQuiet -Exe 'taskkill.exe' -Arguments @('/PID', "$ProcessId", '/T')
    $deadline = (Get-Date).AddMilliseconds($GraceMs)
    while ((Get-Date) -lt $deadline) {
        if (-not (Test-PidAlive -ProcessId $ProcessId)) { return $true }
        Start-Sleep -Milliseconds 200
    }
    Invoke-NativeQuiet -Exe 'taskkill.exe' -Arguments @('/PID', "$ProcessId", '/T', '/F')
    # 强杀也要复核：没有权限时 taskkill /F 同样只写一行 stderr，退出码并不为 0，
    # 但这里不解析退出码（中文/英文口令不同），直接看进程还在不在最可靠。
    # ⛔ ZLM 这种大进程强杀后要几秒才真正从进程表消失，2 秒就判「没杀掉」会误报
    #   （222 实测：报失败但几秒后进程已经没了）。给到 5 秒。
    for ($i = 0; $i -lt 25; $i++) {
        if (-not (Test-PidAlive -ProcessId $ProcessId)) { return $true }
        Start-Sleep -Milliseconds 200
    }
    # pid 会被系统复用：Get-Process 只看 pid 号，可能把「别的进程」当成还没杀掉。
    # 给了 exe 路径就以「这个 exe 的实例是否还在」为准，这才是调用方关心的判据。
    if ($ExePath -and @(Get-PidByExe -ExePath $ExePath).Count -eq 0) { return $true }
    return $false
}

# 按可执行文件路径兜底找进程（pid 文件丢了的时候用）
function Get-PidByExe {
    param([string]$ExePath)
    $name = [System.IO.Path]::GetFileNameWithoutExtension($ExePath)
    $found = @()
    foreach ($p in (Get-Process -Name $name -ErrorAction SilentlyContinue)) {
        try {
            if ($p.Path -and ($p.Path -ieq $ExePath)) { $found += $p.Id }
        } catch { }
    }
    return $found
}

function Stop-Component {
    param(
        [string]$Label,
        [string]$PidPath,
        [string]$ExePath,
        # 调用方已经先做过优雅关闭（目前只有 Redis：redis-cli shutdown，会刷 AOF）。
        # ⛔⛔ 这种情况下进程会**先于本函数**退出，本函数只能看到「已经不在了」，
        #   打出来就是「Redis 未在运行」—— 而客户上一秒才看到它启动、端口也在听，
        #   会以为 stop 没生效或状态错乱。所以要把「优雅关闭前是否活着」传进来：
        #   真活着且现在没了 ⇒ 就是「已停止」，不是「未在运行」。
        [bool]$WasRunning = $false
    )
    $pidValue = Get-PidFromFile -Path $PidPath
    $killed = $false
    $failed = @()
    if ($pidValue -gt 0) {
        if (Test-PidAlive -ProcessId $pidValue) {
            if (Stop-ProcessTree -ProcessId $pidValue -ExePath $ExePath) { $killed = $true } else { $failed += $pidValue }
        }
        Remove-Item -LiteralPath $PidPath -Force -ErrorAction SilentlyContinue
    }
    # pid 文件丢了、或者上面那次没杀掉（权限不足 / pid 已被复用），都按 exe 路径再扫一遍。
    if ($ExePath -and ($failed.Count -gt 0 -or -not $killed)) {
        foreach ($extra in (Get-PidByExe -ExePath $ExePath)) {
            if (Stop-ProcessTree -ProcessId $extra -ExePath $ExePath) { $killed = $true } else { $failed += $extra }
        }
    }
    $failed = @($failed | Select-Object -Unique)
    if ($failed.Count -gt 0) {
        $script:StopFailures++
        Write-UvpErr ("$Label 停止失败（PID " + ($failed -join ',') + "）—— 进程仍在运行。" +
            "常见原因：服务由管理员或计划任务启动，当前会话权限不足；" +
            "请右键「以管理员身份运行」本目录的 stop.cmd，或用任务管理器结束该进程。")
    } elseif ($killed -or $WasRunning) {
        Write-UvpDet "$Label 已停止"
    } else {
        Write-UvpDet "$Label 未在运行"
    }
}

# ---------------------------------------------------------------- 横幅/汇总 ----
function Write-Banner {
    $version = Get-Version
    $title = 'UVP-GB28181  统一视频接入平台'
    if ($version) { $title = "$title  版本号 v$version" }
    $line = '=' * 64
    Write-Host ''
    Write-Host ("{0}{1}{2}" -f $C.dim, $line, $C.rst)
    Write-Host ("  {0}" -f $title)
    Write-Host ("{0}{1}{2}" -f $C.dim, $line, $C.rst)
    Write-Host ''
}

function Get-LanIP {
    $candidates = @()
    try {
        $route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction Stop |
            Sort-Object -Property RouteMetric | Select-Object -First 1
        if ($route) {
            $addr = Get-NetIPAddress -InterfaceIndex $route.InterfaceIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
                Where-Object { $_.IPAddress -notlike '169.254.*' } | Select-Object -First 1
            if ($addr) { $candidates += $addr.IPAddress }
        }
    } catch { }
    foreach ($addr in ([System.Net.Dns]::GetHostAddresses([System.Net.Dns]::GetHostName()))) {
        if ($addr.AddressFamily -eq [System.Net.Sockets.AddressFamily]::InterNetwork) {
            $candidates += $addr.IPAddressToString
        }
    }
    # 优先 192.168./10. 段，其次任意非回环
    foreach ($ip in $candidates) {
        if ($ip -like '192.168.*' -or $ip -like '10.*') { return $ip }
    }
    foreach ($ip in $candidates) {
        if ($ip -ne '127.0.0.1') { return $ip }
    }
    return '127.0.0.1'
}

function Write-PortPlan {
    param([hashtable]$Ports)
    Write-Host ''
    Write-UvpDet '端口规划（局域网访问需要放行）：'
    if ($script:HttpsEnabled) {
        Write-UvpDet ("  {0} 管理页面（HTTPS）      http://<本机IP>:{1}  → https://<本机IP>:{2}" -f '·', $Ports.NGINX_HTTP, $Ports.HTTPS)
    } else {
        Write-UvpDet ("  {0} 管理页面（HTTP；HTTPS 已关闭） http://<本机IP>:{1}" -f '·', $Ports.NGINX_HTTP)
    }
    Write-UvpDet ("  {0} 后端 API（仅本机）     http://127.0.0.1:{1}" -f '·', $Ports.HTTP)
    Write-UvpDet ("  {0} Redis（仅本机）        127.0.0.1:{1}" -f '·', $Ports.REDIS)
    Write-UvpDet ("  {0} 流媒体（ZLM）          {1}-{2} / RTP {3} / SIP {4}" -f '·', $Ports.ZLM_HTTP, $Ports.ZLM_ICE, $ZlmRtpRange, $SipPort)
    Write-Host ''
    $tcp = "$($Ports.HTTPS)-$SipPort"
    # ⛔ 不要把这段写成字面量：端口段一平移，文档就与脚本对不上（本文件已踩过）。
    # ⛔⛔ RTP 段的**起点**必须从 `$ZlmRtpRange` 里拆出来，绝不能再接一个 `-$SipPort`：
    #   `$ZlmRtpRange` 本身已经带连字符（`15514-15563`），拼出来会变成
    #   `15514-15563-15564` —— **不是合法的端口范围**，客户照抄这条
    #   New-NetFirewallRule 会直接报参数错。（原字面量 `51014-51064` 用的是
    #   「RTP 起点 → SIP 端口」合并成一段的写法，这里要还原同样的语义。）
    #   ⭐ 这个 bug 实测出现过一次（2026-10-10 验收输出里捞出来的），所以留个记号。
    $rtpStart = $ZlmRtpRange.Split('-')[0]
    $udp = "$($Ports.ZLM_SRT),$($Ports.ZLM_ICE),$rtpStart-$SipPort"
    Write-UvpDet '防火墙放行命令（管理员 PowerShell，只需执行一次）：'
    Write-UvpDet ("  New-NetFirewallRule -DisplayName 'UVP' -Direction Inbound -Action Allow " +
                  "-Protocol TCP -LocalPort $tcp")
    Write-UvpDet ("  New-NetFirewallRule -DisplayName 'UVP-UDP' -Direction Inbound -Action Allow " +
                  "-Protocol UDP -LocalPort $udp")
}

function Write-StartSummary {
    param([hashtable]$Ports, [string]$LanIP)
    $scheme = 'https'; $entryPort = $Ports.HTTPS
    if (-not $script:HttpsEnabled) { $scheme = 'http'; $entryPort = $Ports.NGINX_HTTP }
    # ⛔⛔ 这是整段安装输出**最后**一块，用户装完第一眼就找这个地址 ⇒ 用不封口的
    #   横线框圈出来、地址行加粗（$C.hl）。不能只靠颜色：输出重定向成日志时
    #   $script:UseColor 为假，那时只剩框线与空行，也得能看出"到这里就装完了"。
    #   不画右边线：中文双宽，PowerShell 也算不出列宽，封口框换字体必歪。
    $rule = '-' * 64
    Write-Host ''
    Write-UvpLog '启动完成'
    Write-Host ''
    Write-Host ("{0}{1}{2}" -f $C.tag, $rule, $C.rst)
    Write-Host ("{0}{1}访问地址  {2}://{3}:{4}{5}" -f $C.hl, $script:IND, $scheme, $LanIP, $entryPort, $C.rst)
    if ($LanIP -ne '127.0.0.1') {
        Write-UvpDet ("本机访问  {0}://127.0.0.1:{1}" -f $scheme, $entryPort)
    } else {
        Write-UvpDet '提示      未识别到对外网卡，其它电脑请改用本机 IP 访问'
    }
    # ⛔⛔ 这里读的是 config.yml 里的**出厂值**，不是数据库里的当前口令：
    #   首次登录改密只会写 sys_user.password / must_change_password，**不会回写 config.yml**。
    #   所以措辞必须说成「出厂初始口令」+ 生效条件，否则改过密码的现场每次重启都看到
    #   “admin / 123456（登录后请立即修改）”，会以为口令被重置回去了、或者以为平台没记住新口令。
    $demo = Get-DemoCredential
    $loginUser = if ($demo.User) { $demo.User } else { 'admin' }
    if ($demo.Password) {
        Write-UvpDet ("登录账号  {0} / {1}（出厂初始口令，首次登录会强制改密）" -f $loginUser, $demo.Password)
    } else {
        Write-UvpDet ("登录账号  {0}（出厂初始口令见 config\config.yml 的 server.demoaccount.defaultpassword）" -f $loginUser)
    }
    Write-UvpDet '            已改过口令的请用你自己的；忘记口令可运行 reset-password.cmd 重置'
    Write-Host ("{0}{1}{2}" -f $C.tag, $rule, $C.rst)
}

# ---------------------------------------------------------------- 阶段 1 ---- ----
function Test-Preconditions {
    $missing = @()
    foreach ($item in @(
            @{ Path = $ServerExe; Name = 'bin\uvp-server.exe' },
            @{ Path = $SetupExe;  Name = 'bin\uvp-setup.exe' },
            @{ Path = $ConfFile;  Name = 'config\config.yml' },
            @{ Path = $Baseline;  Name = 'resource\baseline\baseline.sql' },
            @{ Path = $RedisExe;  Name = 'vendor\redis\redis-server.exe' },
            @{ Path = $ZlmExe;    Name = 'vendor\zlm\MediaServer.exe' },
            @{ Path = $ZlmIniPkg; Name = 'vendor\zlm\config.ini' },
            @{ Path = $NginxExe;  Name = 'vendor\nginx\nginx.exe' }
        )) {
        if (-not (Test-Path -LiteralPath $item.Path)) { $missing += $item.Name }
    }
    $hasFrontend = (Test-Path -LiteralPath (Join-Path $PublicDir 'index.html'))
    if (-not $hasFrontend) { $missing += 'resource\public\index.html（前端产物）' }
    if ($missing.Count -gt 0) {
        Fail ("包不完整，缺少：`n        - " + ($missing -join "`n        - ") + "`n      请重新解压完整安装包。")
    }
    Write-UvpOk '文件完整性检查通过'

    $arch = $env:PROCESSOR_ARCHITECTURE
    if ($arch -ne 'AMD64') {
        Fail "本包只支持 64 位 Windows（当前 PROCESSOR_ARCHITECTURE=$arch）。"
    }
    Write-UvpOk "架构检查通过（$arch）"
    Write-UvpDet "（提示：SIP 端口 $SipPort 由平台内的引导页录入，不在本预检范围内）"
}

function Test-PortsFree {
    param([hashtable]$Ports)
    $tcpPorts = New-Object System.Collections.Generic.List[int]
    $udpPorts = New-Object System.Collections.Generic.List[int]
    foreach ($p in @($Ports.HTTPS, $Ports.NGINX_HTTP, $Ports.HTTP, $Ports.REDIS,
                     $Ports.ZLM_HTTP, $Ports.ZLM_RTSP, $Ports.ZLM_RTMP, $Ports.ZLM_SSL,
                     $Ports.ZLM_RTC, $Ports.ZLM_SIGNALING, $Ports.ZLM_SIGNALING_SSL,
                     $Ports.ZLM_ONVIF, $Ports.ZLM_ICE)) { $tcpPorts.Add([int]$p) }
    if (-not $script:HttpsEnabled) { $tcpPorts.Remove([int]$Ports.HTTPS) | Out-Null }
    $udpPorts.Add([int]$Ports.ZLM_SRT)
    $udpPorts.Add([int]$Ports.ZLM_ICE)
    $rtpStart = [int]($ZlmRtpRange.Split('-')[0])
    $rtpEnd = [int]($ZlmRtpRange.Split('-')[1])
    for ($p = $rtpStart; $p -le $rtpEnd; $p++) {
        $tcpPorts.Add($p)
        $udpPorts.Add($p)
    }
    # ⛔ SIP（$SipPort）**不在预检内**：它的端口由平台引导页录入（存 gb_sip_config 表），
    #   包内无从得知客户要填哪个，Linux 版同样把它排除。

    # ⛔ 占用扫描只负责「指认占用者」；能不能绑，以第二道的真绑定探测为准。
    #   两条 Get-Net* 命令在部分机器上不可用（家庭版 / 权限不足 / 旧系统）⇒
    #   扫描失败**不许把整个预检 return 掉**：真绑定探测不依赖它们，必须照跑，
    #   否则「预检通过」其实是「一个端口都没检查」（Linux 版对此有硬门禁）。
    $tcpSet = @{}
    $udpSet = @{}
    $scanOk = $true
    try {
        foreach ($c in (Get-NetTCPConnection -State Listen -ErrorAction Stop)) { $tcpSet[[int]$c.LocalPort] = $c.OwningProcess }
        foreach ($c in (Get-NetUDPEndpoint -ErrorAction Stop)) { $udpSet[[int]$c.LocalPort] = $c.OwningProcess }
    } catch {
        $scanOk = $false
        Write-UvpWarn "占用扫描不可用（$($_.Exception.Message)），改为只靠真绑定探测判端口能否使用"
    }

    $conflicts = @()
    foreach ($p in $tcpPorts) {
        if ($tcpSet.ContainsKey($p)) {
            $owner = ''
            try { $owner = (Get-Process -Id $tcpSet[$p] -ErrorAction SilentlyContinue).ProcessName } catch { }
            $conflicts += "TCP $p（被 $owner 占用）"
        }
    }
    foreach ($p in $udpPorts) {
        if ($udpSet.ContainsKey($p)) {
            $owner = ''
            try { $owner = (Get-Process -Id $udpSet[$p] -ErrorAction SilentlyContinue).ProcessName } catch { }
            $conflicts += "UDP $p（被 $owner 占用）"
        }
    }
    if ($conflicts.Count -gt 0) {
        # ⛔ 端口被别人占着而照样启动的后果：nginx 会连到别的服务上，而 status 仍报「运行中」，
        #   客户看到的是**别的系统的页面**，全程零报错。
        # ⚠️ Get-NetUDPEndpoint 会把「出站连接的本地 UDP 端点」也列进来 —— 那不是能停掉的
        #   监听进程，硬按提示去停只会白忙（与 Linux 版 11-09 补的说明是同一件事）。
        Fail ("以下端口已被占用，请先释放（或先执行本目录的 stop.cmd 停掉本平台）：`n        - " +
              (($conflicts | Select-Object -First 12) -join "`n        - ") + "`n" +
              "      若占用者是系统进程 / 查不到、且反复停不掉，多半是本机出站连接或 TIME_WAIT`n" +
              "      临时占着的本地端口（不是服务在监听）：等它自己释放，或把 config\config.env`n" +
              "      的端口段整体挪开，再执行 stop.cmd → start.cmd。")
    }

    # ------------------------------------------------------------------
    # 第二道：**真·绑定探测** —— 「这个端口现在到底能不能用」以它为准。
    #
    # ⛔⛔ 扫描只看得到「有人在监听」，看不到两类同样绑不上的情况：
    #   · 被 Windows **保留**的端口（bind 直接 WSAEACCES，ZLM 秒退）；
    #   · 出站连接 / TIME_WAIT 把端口当**本地源端口**占着（不是 LISTEN，
    #     Get-NetTCPConnection -State Listen 查不到，但 bind 一样失败）。
    #   Linux 版 2026-11-09 已补后者，Windows 版却只认 reserved、把 busy 直接丢了
    #   ⇒ 「端口预检通过 ✓」紧接着服务起不来，就是现场反馈的检测不准。
    #   ⇒ 非 ok 一律要有交代：reserved 单独说处置办法，busy 说明「停不掉」，
    #     error 是探测本身异常（不是端口占用），只告警、不拦启动。
    #   第一轮扫到冲突就直接 Fail 退出了，所以能走到这里的 busy 必然是扫描看不见的占用。
    #   ⚠️ 探测顺序固定（先 UDP 后 TCP、端口升序），失败信息可复现。
    # ------------------------------------------------------------------
    $reserved = @()
    $bindBusy = @()
    $bindErrors = @()
    foreach ($p in ($udpPorts | Sort-Object -Unique)) {
        $state = Get-PortBindState -Port $p -Protocol 'UDP'
        if ($state -eq 'reserved') { $reserved += "UDP $p" }
        elseif ($state -eq 'busy') { $bindBusy += "UDP $p" }
        elseif ($state -eq 'error') { $bindErrors += "UDP $p" }
    }
    foreach ($p in ($tcpPorts | Sort-Object -Unique)) {
        $state = Get-PortBindState -Port $p -Protocol 'TCP'
        if ($state -eq 'reserved') { $reserved += "TCP $p" }
        elseif ($state -eq 'busy') { $bindBusy += "TCP $p" }
        elseif ($state -eq 'error') { $bindErrors += "TCP $p" }
    }
    if ($reserved.Count -gt 0) {
        $shown = $reserved | Select-Object -First 8
        Fail ("以下端口被 **Windows 系统保留**，任何程序都绑不上（不是被别的软件占用）：`n        - " +
              (($shown) -join "`n        - ") + "`n" +
              "              原因：本机的「动态端口范围」覆盖了这一段。查看当前保留区（管理员 CMD）：`n" +
              "                netsh int ipv4 show excludedportrange protocol=udp`n" +
              "                netsh int ipv4 show excludedportrange protocol=tcp`n" +
              "              ⇒ 把 config\config.env 里的端口段挪出保留区（见包内 README 第四节），`n" +
              "                再执行 stop.cmd → start.cmd。")
    }
    if ($bindBusy.Count -gt 0) {
        $shown = $bindBusy | Select-Object -First 12
        Fail ("以下端口实测绑不上，但占用扫描里**找不到监听进程**：`n        - " +
              (($shown) -join "`n        - ") + "`n" +
              "      常见原因：本机一条出站连接或刚关闭的连接（TIME_WAIT）正把它当本地端口用，`n" +
              "      或端口落在 Windows 动态端口范围内。这类占用**没有进程可停**，重试往往也一样；`n" +
              "      处置：等几分钟再 start，或把 config\config.env 的端口段整体挪开。`n" +
              "      查保留段（管理员 CMD）：netsh int ipv4 show excludedportrange protocol=tcp")
    }
    if ($bindErrors.Count -gt 0) {
        Write-UvpWarn "有 $($bindErrors.Count) 个端口的真绑定探测本身异常（非端口占用），已跳过这些端口的判定"
    }
    # ⛔ 结论不许把 SIP 端口当范围终点：SIP 明确不在预检内（见上面 880 行），
    #   且改过 RTP 段后旧写法显示的范围会完全是错的。
    if ($scanOk) {
        Write-UvpOk ("端口预检通过（TCP $($tcpPorts.Count) 个 / UDP $($udpPorts.Count) 个端口，RTP 段 $ZlmRtpRange，均实测可绑定）")
    } else {
        # ⛔ 不能把「没做占用扫描」说成「预检通过」：真绑定只证明「现在能绑」，
        #   证明不了「没有别的程序正在监听」（Linux 版对此有硬测试）。
        Write-UvpWarn '端口占用扫描不可用：未核对是否有别的程序在监听，仅真绑定探测通过'
        Write-UvpOk ("真绑定探测通过（TCP $($tcpPorts.Count) 个 / UDP $($udpPorts.Count) 个端口可绑定；RTP 段 $ZlmRtpRange）")
    }

    # --------------------------------------------------------------
    # SIP 端口：只**告警**、不拦启动。
    # ⛔ 为什么不当失败：SIP 的最终端口由引导页录入（存 gb_sip_config 表），包内只知道
    #   默认值；客户完全可能填别的端口 ⇒ 拿默认值判失败会误伤。
    # ⭐ 但为什么还要查：默认值就是引导页的**预填值**，它若被系统保留，管理员点保存
    #   必然 bind 失败（SIP 用 UDP+TCP 双栈，两个都得能绑），而那条报错离"端口被保留"
    #   很远，现场很可能一路查到设备侧去。
    # --------------------------------------------------------------
    if ((Get-PortBindState -Port $SipPort -Protocol 'UDP') -eq 'reserved' -or
        (Get-PortBindState -Port $SipPort -Protocol 'TCP') -eq 'reserved') {
        Write-UvpWarn ("默认 SIP 端口 $SipPort 被 **Windows 系统保留**，绑定必失败 ——" +
                       "引导页里请改成一个可用的端口（否则国标设备永远注册不上）。")
    }
}

# ---------------------------------------------------------------- 阶段 2 ---- ----
function Invoke-DatabaseInit {
    if (Test-Path -LiteralPath $DbPath) {
        # 幂等由 uvp-setup 判（看 sys_users 表在不在），这里只提示。
        Write-UvpDet '检测到已有数据库，校验中…'
    } else {
        Write-UvpLog '      首次运行：正在初始化数据库（111 张表）…'
    }
    & $SetupExe db-init --baseline $Baseline --db $DbPath
    if ($LASTEXITCODE -ne 0) { Fail "数据库初始化失败（uvp-setup 退出码 $LASTEXITCODE）" }
}

# Initialize-ZlmIni 保证 config\zlm.ini 存在：没有就从发布包模板种子一份。
#
# ⛔ 只在**缺失**时种子，已经存在就一个字都不改 —— 里面有现场调过的端口、
#   [rtc] externIP、以及平台页面写入的其它键。这也正是"升级不再重置配置"的
#   全部秘密：持久目录不在升级替换范围内（升级只换 bin / vendor / resource 等程序目录）。
# ⛔ 老装机升级上来时，升级助手会先把旧 vendor\zlm\config.ini 复制过来
#   （见 server/internal/upgrade/operator_config.go），正常情况下不会走到种子分支。
function Initialize-ZlmIni {
    if (-not (Test-Path -LiteralPath $ZlmIniPkg)) { return }
    if (Test-Path -LiteralPath $ZlmIni) {
        # ⛔ 已经有了就只**补齐新键**（只增不改）：升级带来的新配置项要能到老现场，
        #   但现场改过的值一个都不能动。缺键的硬后果是 ports-sync 直接失败
        #   （"ZLM config.ini 里没找到这些键"）⇒ 平台起不来，所以这一步不能省。
        if (Test-Path -LiteralPath $SetupExe) {
            & $SetupExe 'ini-fill' '--template' $ZlmIniPkg '--target' $ZlmIni
            if ($LASTEXITCODE -ne 0) {
                Write-UvpWarn 'ZLM 配置补齐失败（不阻塞启动；新版本新增的配置项可能没生效）'
            }
        }
        return
    }
    if (-not (Test-Path -LiteralPath $ConfDir)) { New-Item -ItemType Directory -Force -Path $ConfDir | Out-Null }
    try {
        Copy-Item -LiteralPath $ZlmIniPkg -Destination $ZlmIni -Force
        Write-UvpDet 'ZLM 配置已固化为 config\zlm.ini（此后升级不再覆盖）'
    } catch {
        Write-UvpWarn "ZLM 配置副本创建失败（$ZlmIni）—— 跨网段对讲/端口改动可能不生效"
    }
}

function Invoke-PortsSync {
    param([hashtable]$Config)
    $ports = $Config.Ports
    $syncArgs = @(
        'ports-sync',
        '--env', $EnvFile, '--yml', $ConfFile, '--ini', $ZlmIni,
        # ⭐ 基线必须落盘：它是"客户手改了哪个端口"的唯一依据（见 Resolve-Port）。
        '--baseline', $BaselineFile,
        '--http', [string]$ports.HTTP, '--redis', [string]$ports.REDIS,
        '--https', [string]$ports.HTTPS, '--nginx-http', [string]$ports.NGINX_HTTP,
        '--zlm-http', [string]$ports.ZLM_HTTP, '--zlm-ssl', [string]$ports.ZLM_SSL,
        '--zlm-rtsp', [string]$ports.ZLM_RTSP, '--zlm-rtmp', [string]$ports.ZLM_RTMP,
        '--zlm-rtc', [string]$ports.ZLM_RTC, '--zlm-signaling', [string]$ports.ZLM_SIGNALING,
        '--zlm-signaling-ssl', [string]$ports.ZLM_SIGNALING_SSL, '--zlm-srt', [string]$ports.ZLM_SRT,
        '--zlm-onvif', [string]$ports.ZLM_ONVIF, '--zlm-ice', [string]$ports.ZLM_ICE,
        '--zlm-rtp-proxy', [string]$ports.ZLM_RTP_PROXY, '--zlm-rtp-range', $ZlmRtpRange
    )
    # [ffmpeg] bin 属于"包内自管"：出包时固定成 ./ffmpeg.exe（见 build-standalone.ps1），
    # 每次启动跟**发布模板**对齐。持久副本里可能还留着老包的路径，不覆盖就是
    # 「升级后通道抓拍静默不可用」（ZLM getSnap 只返回占位图，平台只报"未返回 JPEG"）。
    if (Test-Path -LiteralPath $ZlmIniPkg) {
        $inFfmpeg = $false
        foreach ($line in Get-Content -LiteralPath $ZlmIniPkg) {
            if ($line -match '^\[') { $inFfmpeg = ($line -match '^\[ffmpeg\]'); continue }
            if ($inFfmpeg -and $line -match '^\s*bin\s*=\s*(.+?)\s*$') {
                $syncArgs += @('--zlm-ffmpeg', $Matches[1])
                break
            }
        }
    }
    # ⛔⛔ `--user-set` 必须**非空才追加**：PowerShell 在拼原生命令行时会把
    #   **空字符串参数整条丢掉**，于是 uvp-setup 收到一个没有值的 `--user-set`，
    #   Go 的 flag 包直接报 `flag needs an argument: -user-set` 退出 ——
    #   而这一条在"用户没改过任何端口"的首次启动里**100% 命中**，
    #   表现为「数据库建好了、端口同步失败」，极容易被误判成 uvp-setup 的 bug。
    if ($Config.UserSet.Count -gt 0) {
        $syncArgs += @('--user-set', ($Config.UserSet -join ','))
    }
    & $SetupExe @syncArgs
    if ($LASTEXITCODE -ne 0) { Fail "端口同步失败（uvp-setup 退出码 $LASTEXITCODE）" }
}

# Invoke-RtcExternIP 把 WebRTC 对外地址写进 ZLM 的 config.ini（[rtc] externIP）。
#
# 为什么由部署脚本写：这个键出厂是空值，ZLM 只能把本机网卡地址写进 SDP；
# 浏览器一旦不在同一网段，拿到的候选地址就不可达 —— 表现是「对讲点了没反应」。
# 取值规则与 Linux 版完全一致（同一个 uvp-setup 子命令）：
#   显式配置 UVP_ZLM_EXTERN_IP > 云元数据公网 IP > 本机默认出口网卡 IPv4。
#
# ⛔ 失败不阻断启动：对讲是附加能力，不该把「对讲不通」升级成「平台起不来」；
#   但也绝不静默，否则现场只剩「没反应」一个线索。
function Invoke-RtcExternIP {
    if (-not (Test-Path -LiteralPath $ZlmIni)) { return }
    $explicit = ''
    $envMap = Read-EnvFileMap -Path $EnvFile
    if ($envMap.ContainsKey('UVP_ZLM_EXTERN_IP')) { $explicit = ([string]$envMap['UVP_ZLM_EXTERN_IP']).Trim() }
    $syncArgs = @('rtc-externip', '--ini', $ZlmIni)
    # ⛔ 空值不能拼进去：PowerShell 拼原生命令行时会把**空字符串参数整条丢掉**，
    #   于是 uvp-setup 收到一个没有值的 --ip 直接报错退出
    #   （与 ports-sync 的 --user-set 是同一个坑，见上面的注释）。
    if ($explicit -ne '') { $syncArgs += @('--ip', $explicit) }
    & $SetupExe @syncArgs
    if ($LASTEXITCODE -ne 0) {
        Write-UvpWarn ('WebRTC 对外地址（rtc.externIP）同步失败 —— ' +
                       '跨网段/公网访问时对讲可能连不上（同网段不受影响）')
    }
}

function Invoke-TlsMaterial {
    foreach ($dir in @((Split-Path -Parent $NginxCrt), (Split-Path -Parent $ZlmSslPem))) {
        if (-not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Force -Path $dir | Out-Null }
    }
    # ⛔ 2026-10-19 起**优先用包内自带证书**（resource\cert）：安装时只做拷贝，
    #   不再现场生成 —— 生成失败只写在日志里，现场表现就是"https 打不开"。
    # ⛔ 只在目标文件缺失时拷贝：客户上传过真证书的机器，升级后不能被内置证书盖掉。
    $bundledCrt = Join-Path $Root 'resource\cert\uvp.crt'
    $bundledKey = Join-Path $Root 'resource\cert\uvp.key'
    if ((-not (Test-Path -LiteralPath $NginxCrt)) -and (-not (Test-Path -LiteralPath $NginxKey)) -and
        (Test-Path -LiteralPath $bundledCrt) -and (Test-Path -LiteralPath $bundledKey)) {
        Copy-Item -LiteralPath $bundledCrt -Destination $NginxCrt -Force
        Copy-Item -LiteralPath $bundledKey -Destination $NginxKey -Force
    }
    $ips = @(Get-LanIP)
    # ⛔ certgen 是**幂等**的：证书已存在就跳过生成，只负责把 ZLM 要的那份
    #   "私钥+证书合一" PEM 补出来（ZLM 只认单文件）。所以内置证书就位后它也不会覆盖。
    & $SetupExe certgen --dir (Split-Path -Parent $NginxCrt) --zlm-pem $ZlmSslPem --cn 'uvp-local' --ip ($ips -join ',')
    if ($LASTEXITCODE -ne 0) { Write-UvpWarn '证书生成失败（不影响启动，但浏览器只能走 HTTP 明文端口）' }
}
function Invoke-NginxConfRender {
    if (-not (Test-Path -LiteralPath $NginxTpl)) {
        Write-UvpWarn "缺少 nginx 配置模板（$NginxTpl），沿用已有的 nginx.conf"
        return
    }
    $text = Get-Content -LiteralPath $NginxTpl -Raw -Encoding UTF8
    $config = $script:CurrentConfig
    $text = $text.Replace('@ROOT@', ($Root -replace '\\', '/'))
    $text = $text.Replace('@HTTPS_PORT@', [string]$config.Ports.HTTPS)
    $text = $text.Replace('@PLAIN_HTTP_PORT@', [string]$config.Ports.NGINX_HTTP)
    $text = $text.Replace('@BACKEND_PORT@', [string]$config.Ports.HTTP)
    # ⛔⛔ 必须写**无 BOM**（用 Write-Utf8NoBom，别用 Set-Content -Encoding UTF8）。
    #   PS 5.1 的 `-Encoding UTF8` 会往文件头塞 EF BB BF，而 nginx 不认 BOM：
    #   它把首行读成 `\ufeff# ...`，于是**第 1 行那句注释不再是注释**，词法器一路往下
    #   吞到第一个 `;` 才报错 —— 实测报的是
    #   `[emerg] unknown directive "\ufeff#" in ...\nginx.conf:22`（行号指向被吞掉的
    #   那条指令 worker_processes 的结尾），**极易误导成"第 22 行有问题"**。
    Write-Utf8NoBom -Path $NginxConf -Text $text
    & $SetupExe https-render --root $Root
    if ($LASTEXITCODE -ne 0) { Fail '应用 HTTPS 配置失败' }
    # BOM 属于"静默坏"：不主动检查就只能等 nginx 报错才暴露，所以渲染完立刻回读自检。
    $back = [System.IO.File]::ReadAllText($NginxConf, (New-Object System.Text.UTF8Encoding $false))
    if ($back.Length -gt 0 -and [int]$back[0] -eq 0xFEFF) {
        Fail "nginx.conf 渲染结果带 UTF-8 BOM，nginx 会拒绝解析（$NginxConf）"
    }
    if ($back -match '@[A-Z_]+@') {
        Fail "nginx.conf 渲染后仍有未替换的占位符（$NginxConf）"
    }
}

# ---------------------------------------------------------------- 阶段 3 ---- ----
function Start-Redis {
    param([hashtable]$Ports)
    $redisDataDir = Join-Path $DataDir 'redis'
    if (-not (Test-Path -LiteralPath $redisDataDir)) { New-Item -ItemType Directory -Force -Path $redisDataDir | Out-Null }

    # ⛔⛔ 用**配置文件**拉起 redis，而不是把一串 `--key value` 塞进命令行。
    #   理由（实测过的坑）：包内 redis 是 Cygwin 版（依赖 cygwin1.dll），它的 argv 由
    #   cygwin1.dll 自己从 Windows 命令行重解析 —— 空字符串参数（`--save ""`）、
    #   含空格/中文的绝对路径在这里都极易被解析坏，而失败表现极具误导性：
    #   **进程起来了、端口却不对 / 数据目录跑到别处**，看上去像"redis 正常"。
    #   ⇒ 配置文件 + 裸文件名 + 工作目录（`dir .`）是最稳的写法，Windows 7.2.16 已验收
    #     （见 UVP-REN/deploy/windows/redis-probe/probe.go 的 newRedisInstance）。
    $confText = (@(
            '# UVP-GB28181 Redis 配置 —— 由 uvp-gb28181-ctl.ps1 每次启动时重写',
            '# ⛔ 不要手工改这个文件；要改端口请改 config\config.env 里的 UVP_REDIS_PORT。',
            'bind 127.0.0.1',
            "port $($Ports.REDIS)",
            'protected-mode yes',
            'daemonize no',
            'supervised no',
            'loglevel notice',
            'logfile ""',
            'save ""',
            'appendonly yes',
            'appendfsync everysec',
            'appendfilename "appendonly.aof"',
            'appenddirname "appendonlydir"',
            'dbfilename "dump.rdb"',
            'maxmemory 0',
            'maxmemory-policy noeviction',
            'dir .'
        ) -join "`r`n") + "`r`n"
    Write-Utf8NoBom -Path $RedisConf -Text $confText

    $log = Join-Path $LogsDir 'redis.log'
    # ⛔ 传的是**裸文件名**、工作目录设成 data\redis：`dir .` 于是落在包内，
    #   AOF 也就写在 data\redis\ 下（不会跑到进程启动目录）。
    Start-Child -Name 'redis' -Exe $RedisExe -WorkDir $redisDataDir -LogPath $log -PidPath $RedisPidFile `
        -Arguments @([System.IO.Path]::GetFileName($RedisConf)) | Out-Null
    $ok = $false
    for ($i = 0; $i -lt 40; $i++) {
        Start-Sleep -Milliseconds 250
        # ⛔ 别用 `2>$null`：那同样会把 native stderr 包成 ErrorRecord，在本脚本的
        #   `$ErrorActionPreference = 'Stop'` 下直接中断（redis 还没起完时必然踩）。
        #   ⇒ 走 Invoke-NativeText（内部临时降级后合并输出）；连不上时 redis-cli 的
        #     报错文本里不会出现 PONG，所以判断语义与原来完全一致。
        $pong = Invoke-NativeText -Exe $RedisCli -Arguments @('-p', [string]$Ports.REDIS, 'ping')
        if ($pong -match 'PONG') { $ok = $true; break }
    }
    if (-not $ok) { Fail "Redis 启动失败，详见 $log" }
    Write-UvpOk "Redis 已启动（127.0.0.1:$($Ports.REDIS)，AOF 落盘 $redisDataDir）"
}

# 把「进程权威目录」的 ACL 收紧到只剩受信账户，并**断开权限继承**。
#
# ⛔⛔ 为什么必须在启动前做：后端 `app/openapi/processauthority/local_lock_windows.go` 的
#   `secureLocalFile()` 会遍历目录/锁文件的 DACL，**只要发现任何一个非受信 SID
#   （受信 = 当前用户 / SYSTEM / Administrators）持有写权限就直接拒绝**。
#   而 Windows 对**数据盘根目录**的默认 ACL 是
#     `NT AUTHORITY\Authenticated Users:(M)`（修改，含写/删）
#   —— 新建的子目录会**继承**它。⇒ 客户把绿色包解压到 `D:\` / `E:\` / `F:\` 这类盘上
#   （最自然的做法），后端 **100% 起不来**。故障表现极其隐晦（2026-10-10 实测）：
#     · 进程静默退出，stderr 只有一行不含 message 的 `{"event":"startup.failed","phase":"logging"}` 之后再无输出；
#     · 应用日志里只有 `phase=process_authority reason=state_unavailable`；
#     · 而此刻**配置 / 日志 / 数据库 / casbin / 调度器都已经就绪**，倒在最后一步，
#       连"是不是权限问题"都看不出来（真正的 `ErrLocalAuthorityUnavailable` 被
#       ErrorClass 刻意省略了 message）。
#   ⇒ 启动时主动断开继承、只保留 {当前用户, SYSTEM, Administrators}。
#
# ⚠️ 用**当前用户 SID**（`*S-1-5-…`）而不是 `%USERDOMAIN%\%USERNAME%`：
#   工作组机器上 `%USERDOMAIN%` 是 `WORKGROUP`，拼出来的账户名不存在，icacls 会报
#   `No mapping between account names and security IDs was done`（错误 1332）—— 实测踩过。
# ⚠️ `-S-1-5-18` = SYSTEM，`-S-1-5-32-544` = Administrators；用 SID 是为了不依赖系统语言。
# 给一个路径追加/覆盖某条 ACE，返回 icacls 是否成功。
#
# ⛔⛔ 一次 icacls 调用里**只能出现一个 /grant:r**（或 /grant）。多写一个 =
#   `无效参数 /grant:r`，退出码 87，**整条命令一个字节都不改** —— 而且 stdout 里那句
#   是本地化文本，靠正则匹配 "Failed processing" 根本抓不到，于是脚本会安静地以为
#   权限已经收紧好了。2026-11-26 在 222 上就是这么踩的：目录没动，紧随其后的
#   `/reset` 却把锁文件剥成了**空 DACL**（受保护 + 零条 ACE = 谁都不许访问），
#   普通权限双击托盘启动时后端直接 phase=process_authority state_unavailable。
function Set-ProcessAuthorityAce {
    param([string]$Path, [string]$Ace, [switch]$Recurse)
    $argv = @($Path, '/grant:r', $Ace, '/C')
    if ($Recurse) { $argv += '/T' }
    $null = Invoke-NativeText -Exe 'icacls.exe' -Arguments $argv
    return ($LASTEXITCODE -eq 0)
}

function Initialize-ProcessAuthorityDir {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) {
        New-Item -ItemType Directory -Force -Path $Path | Out-Null
    }
    try {
        $sid = [System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    } catch {
        Write-UvpWarn "取不到当前用户 SID，跳过进程权威目录的权限收紧（后端可能拒绝启动）：$($_.Exception.Message)"
        return
    }

    # 目录：先断继承，再逐条授权（每条一次调用，见上面的 87 号坑）。
    $null = Invoke-NativeText -Exe 'icacls.exe' -Arguments @($Path, '/inheritance:r', '/C')
    $ok = $true
    if (-not (Set-ProcessAuthorityAce -Path $Path -Ace ('*' + $sid + ':(OI)(CI)F'))) { $ok = $false }
    if (-not (Set-ProcessAuthorityAce -Path $Path -Ace '*S-1-5-18:(OI)(CI)F')) { $ok = $false }
    if (-not (Set-ProcessAuthorityAce -Path $Path -Ace '*S-1-5-32-544:(OI)(CI)F')) { $ok = $false }

    # 已存在的锁文件：**显式**授权，绝不 /reset。
    #
    # ⛔⛔ 2026-11-10 在 222 上踩到：/inheritance:r + (OI)(CI) 递归（/T）到**普通文件**
    #   时，带容器继承标志的 ACE 对文件不生效 ⇒ 已存在的 api-authority.lock 被剥光。
    #   ⚠️ 只在**第二次及以后启动**触发：首次启动时锁文件还不存在，后端随后创建它并
    #      继承父目录（已收紧）的三项授权，一切正常 ⇒ 极易漏测、全新安装也验不出来。
    # ⛔ 也别用 `/reset` 恢复：它沿用父目录当时的可继承 ACE，父目录一旦没给出 ACE，
    #   结果就是「受保护 + 零 ACE」的死锁文件（2026-11-26 实测）。直接 /grant:r 是
    #   加法，既能修好空 DACL，也不会碰别人的 ACE。
    # ⛔ 别删锁文件"救急"：会生成新的 domainID，接着报 database_domain_mismatch。
    $lockFile = Join-Path $Path 'api-authority.lock'
    if (Test-Path -LiteralPath $lockFile) {
        if (-not (Set-ProcessAuthorityAce -Path $lockFile -Ace ('*' + $sid + ':F'))) { $ok = $false }
        if (-not (Set-ProcessAuthorityAce -Path $lockFile -Ace '*S-1-5-18:F')) { $ok = $false }
        if (-not (Set-ProcessAuthorityAce -Path $lockFile -Ace '*S-1-5-32-544:F')) { $ok = $false }
        # 兜底复核：真的能以当前身份打开吗？打不开就明说，别让后端只留一行
        # `state_unavailable` 让人猜。
        try {
            $fs = [System.IO.File]::Open($lockFile, 'Open', 'ReadWrite', 'ReadWrite')
            $fs.Close()
        } catch {
            Write-UvpWarn "进程权威锁文件当前身份打不开（$lockFile）：$($_.Exception.Message)"
            Write-UvpWarn "  多数是它被更早的版本剥掉了权限。请**以管理员身份**运行一次 start.cmd 修复，之后即可正常启动。"
            Write-UvpWarn "  ⛔ 不要删除这个文件：那会让平台换一个授权域，接着报 database_domain_mismatch。"
        }
    }
    if (-not $ok) {
        Write-UvpWarn "进程权威目录权限收紧部分失败，后端可能拒绝启动（$Path）"
    }
}

function Start-Backend {
    param([hashtable]$Ports)
    $envMap = Read-EnvFileMap -Path $EnvFile
    # ⛔ 两个密钥只走环境变量（不进 config.yml），必须在这里显式注入子进程环境。
    if ($envMap.ContainsKey('UVP_SIP_TRACE_ENCRYPTION_KEY')) {
        $env:UVP_SIP_TRACE_ENCRYPTION_KEY = $envMap['UVP_SIP_TRACE_ENCRYPTION_KEY']
    }
    if ($envMap.ContainsKey('UVP_OPENAPI_MASTER_KEY')) {
        $env:UVP_OPENAPI_MASTER_KEY = $envMap['UVP_OPENAPI_MASTER_KEY']
    }
    # 级联抓拍没有浏览器 HTTP 请求可推导入口；运行期只提供 nginx 明文端口，
    # 具体地址由后端按 SIP 本地接入地址生成。
    $env:UVP_DEVICE_HTTP_PORT = [string]$Ports.NGINX_HTTP
    # ⛔⛔ 引导页的 SIP 默认端口必须由**部署层**下发，不能只信前端烤进去的常量。
    #   实测（1.1.20 Windows 全量包）：出包时复用了 Linux 构建的 web\dist，
    #   引导页预填 51064 —— 正好落在 Windows 动态端口保留区（netsh excludedportrange），
    #   管理员一路点「完成」→ SIP UDP bind 被系统拒绝 → 平台起不来，报错还离根因很远。
    #   后端 status 下发这个值后，前端优先采纳部署层事实，构建期常量只作兜底。
    #   ⚠️ 与下面端口预检/输出用的是同一个 $SipPort，别一处改一处不改。
    $env:UVP_DEFAULT_SIP_PORT = [string]$SipPort
    # ⛔⛔ 进程权威目录必须**显式指到包内**，绝不能让它走平台默认值。
    #   后端 `processauthority.PrepareStateDir()` 的解析顺序是：
    #     ① config.yml 的 `processauthority.state_dir`（非空则**原样返回**，不创建、不绝对化）
    #     ② 环境变量 `UVP_PROCESS_AUTHORITY_DIR`   ← 本行走这条
    #     ③ 平台默认：Windows = `%LOCALAPPDATA%\UVP-GB28181\process-authority`
    #   走 ③ 有两个真实代价（2026-10-10 实测首例）：
    #     a) **非交互会话（服务 / ssh / 计划任务）下 LOCALAPPDATA 可能取不到** ⇒ 后端报
    #        `phase=process_authority reason=state_unavailable` 退出。最坑的是时机：
    #        **配置、日志、数据库、casbin、调度器全都已经就绪**，倒在最后一步，
    #        而 stderr 只有一行不含 message 的 startup.failed JSON，日志里也只有
    #        `phase=process_authority`（真正的 errors.New("LOCALAPPDATA is unavailable")
    #        被 ErrorClass 刻意省略）—— 排查要绕很远。
    #     b) 绿色包不再自包含：状态落到用户 AppData，卸载/迁移会漏掉，与 Linux 版
    #        （数据都在包内）行为也不一致。
    #   ⚠️ 为什么不写进 config.yml：出包时不知道客户的解压路径，写不了绝对路径；
    #     而 PrepareStateDir 对**显式值不做绝对化**，塞相对路径会埋雷。⇒ 只能运行时注入。
    $env:UVP_STANDALONE_ROOT = $Root
    $env:UVP_UPDATER_GATE_PATH = Join-Path $Root 'updater-gate\gate.json'
    # 升级页把请求转发给助手（生产构建 local=false），socket 位置只能由这里告诉后端。
    $env:UVP_UPDATER_SOCKET = $UpdaterSocket
    $env:UVP_PROCESS_AUTHORITY_DIR = Join-Path $DataDir 'process-authority'
    Initialize-ProcessAuthorityDir -Path $env:UVP_PROCESS_AUTHORITY_DIR
    $log = Join-Path $LogsDir 'backend.log'
    # ⛔ 工作目录必须是包根：后端按 cwd 解析 config/config.yml 与 ./data/uvp.db。
    Start-Child -Name 'backend' -Exe $ServerExe -WorkDir $Root -LogPath $log -PidPath $BackendPidFile -Arguments @() | Out-Null
    if (-not (Wait-Port -Port $Ports.HTTP -Tries 150 -SleepMs 200 -LogPath $log)) {
        Fail "后端启动失败或未在 $($Ports.HTTP) 端口监听，详见 $log（另见 $(Join-Path $LogsDir 'backend.log.err')）"
    }
    Write-UvpOk "后端已启动（http://127.0.0.1:$($Ports.HTTP)）"
}

# Resolve-ZlmIniArg 算出「从 ZLM 的工作目录到持久副本」的**相对**路径。
#
# ⛔⛔ 必须相对，不能绝对：MediaServer.exe 用窄字符（ANSI）打路径，安装目录一旦带
#   中文或空格（客户的 `D:\接活\…` 就是），绝对路径会静默开错文件甚至起不来
#   （UVP-REN/deploy/windows/zlm-probe 专门在「含中文和空格的路径」下验收过）。
# ⛔⛔ 层级**必须按实际目录深度算，不许手写常量** —— 2026-11-24 现场事故（1.1.26，
#   `D:\uvp28181`）：这里手写成 `..\config\zlm.ini`，而工作目录是 `<根>\vendor\zlm`，
#   一个 `..` 只上到 `<根>\vendor` ⇒ 实际去开 `<根>\vendor\config\zlm.ini`（不存在）
#   ⇒ ZLM 的 `parseFile` 打开失败 → 走 catch：日志打 `dump ini file to:`，然后**静默
#   退回出厂默认端口**（80/443/554/10000…）⇒ 平台在 15504 上等 20 秒，报「流媒体服务
#   （ZLM）启动失败」。更阴的是紧随其后的 dumpFile 也写不进那个不存在的目录（ofstream
#   静默失败）⇒ 磁盘上那份 `config\zlm.ini` 毫发无损 ⇒ 现场现象是「文件明明在、就是
#   读不到」，排查很容易被引到杀软抢锁 / 文件内容写坏上去。
# ⭐ 所以算完必须**用 Test-Path 反查一次**：拼回去若不是那份真实存在的文件，就当失败
#   处理（退回包内模板 + 告警），绝不把一个自己都没验证过的路径交给 ZLM。
function Resolve-ZlmIniArg {
    if (-not (Test-Path -LiteralPath $ZlmIni)) { return $null }
    $rel = $ZlmIni.Substring($Root.Length).TrimStart('\')       # config\zlm.ini
    $sub = $ZlmDir.Substring($Root.Length).Trim('\')            # vendor\zlm
    $depth = @($sub -split '\\' | Where-Object { $_ -ne '' }).Count
    $arg = ('..\' * $depth) + $rel
    $probe = Join-Path $ZlmDir $arg
    if (-not (Test-Path -LiteralPath $probe)) {
        Write-UvpWarn "ZLM 配置相对路径算错：$arg → $probe 不存在（应为 $ZlmIni），本次改读包内模板"
        return $null
    }
    return $arg
}

# Test-ZlmIniReadFailure 判断 ZLM 是不是**打不开**配置文件（而不是起不来）。
# 判据只有一条字符串：`dump ini file to:` —— 它是 ZLM `loadIniConfig()` catch 分支的
# 唯一输出（src/Common/config.cpp:52），而那条 catch 里唯一会抛的是 mini.h:68 的
# `ifstream` 打开失败；配置内容再离谱（缺段、缺键、乱码、BOM、CRLF）它的解析器都能
# 读过去，**不会**报错。所以命中这行 = 路径/权限问题，不是配置内容问题。
function Test-ZlmIniReadFailure {
    param([string]$LogPath)
    if ([string]::IsNullOrWhiteSpace($LogPath)) { return $false }
    if (-not (Test-Path -LiteralPath $LogPath)) { return $false }
    try {
        return [bool](Select-String -LiteralPath $LogPath -Pattern 'dump ini file to' -SimpleMatch -Quiet -ErrorAction Stop)
    } catch {
        return $false
    }
}

function Start-Zlm {
    param([hashtable]$Ports)
    $log = Join-Path $LogsDir 'zlm.log'
    # ⛔⛔ 与 Redis 同一个道理：传**裸文件名** + 工作目录，别把绝对路径塞进命令行。
    #   MediaServer.exe 用窄字符（ANSI/UTF-8）打开路径，安装目录一旦带中文或空格
    #   （客户的 `D:\接活\…` 就是），绝对路径会静默开错文件甚至起不来。
    #   （UVP-REN/deploy/windows/zlm-probe 就是这么拉的，并专门在
    #     「含中文和空格的路径」下验收过。）
    # ⛔ 配置读**持久副本** config\zlm.ini（见 $ZlmIni 定义处）；没有副本时才退回包内那份。
    #   仍然只传**相对路径**（工作目录是 vendor\zlm）：MediaServer.exe 用窄字符开文件，
    #   绝对路径一旦含中文/空格就出事。
    # ⛔ 路径由 Resolve-ZlmIniArg 按目录深度算 + Test-Path 反查（见函数注释：1.1.26
    #   现场就是手写成 '..\config\zlm.ini'，少上一层，ZLM 读不到、静默跑在 80 端口）。
    $iniArg = Resolve-ZlmIniArg
    if (-not $iniArg) { $iniArg = 'config.ini' }
    $args = @('-c', $iniArg)
    # ZLM 的 SSL 只从 `-s` 指定的**单个** PEM 读（私钥+证书合一，由 certgen 合成）。
    # 同样只给裸文件名 —— 它就在 vendor\zlm\ 下。
    if (Test-Path -LiteralPath $ZlmSslPem) { $args += @('-s', [System.IO.Path]::GetFileName($ZlmSslPem)) }
    Start-Child -Name 'zlm' -Exe $ZlmExe -WorkDir $ZlmDir -LogPath $log -PidPath $ZlmPidFile -Arguments $args | Out-Null
    if (-not (Wait-Port -Port $Ports.ZLM_HTTP -Tries 100 -SleepMs 200 -LogPath $log)) {
        # ⛔ 「打不开配置文件」和「端口绑不上」在屏幕上长得一模一样（都是等不到端口），
        #   但处置完全相反：前者要改路径/清锁，后者才去挪端口段。这里必须把线索点破，
        #   否则现场只会照着我们下一句提示去查 UDP 保留段，越查越远（2026-11-24 实况）。
        $hint = ''
        if (Test-ZlmIniReadFailure -LogPath $log) {
            $hint = "`n" +
                "              判据：日志里有 `"dump ini file to:`" —— MediaServer **打不开**配置文件" +
                "（不是内容写错：ZLM 的解析器不会因格式报错）。`n" +
                "              它已静默退回出厂默认端口（80/443/554），所以 $($Ports.ZLM_HTTP) 永远等不到。`n" +
                "              本次传给 ZLM 的是：-c $iniArg（工作目录 $ZlmDir）；磁盘上本应是 $ZlmIni`n" +
                "              处置：先确认该路径真实存在；若那份文件已被写成出厂默认（无注释、port=80），`n" +
                "                    再执行一次 start.cmd —— 端口与 secret 会被自动同步回去。"
        }
        Fail ("流媒体服务（ZLM）启动失败，详见 $log" + $hint)
    }
    # ⛔⛔ 「TCP 端口通了」**不等于启动成功** —— 必须再等一拍，看它有没有立刻自杀。
    #   ZLM 的启动顺序是「先绑 TCP（HTTP/RTSP/RTMP 都绑得上）→ 再绑 RTP/SRT/ICE 的 UDP」，
    #   UDP 一失败就整体退出，全程 < 1 秒。而 Wait-Port 只探 TCP ⇒ 它返回 true 的那一刻
    #   进程其实已经在死了，ctl 却打出「✓ 流媒体服务已启动」，**1 秒后 status 就说不在了**。
    #   （2026-10-10 实测原话：「报成功却不在了」。）
    #   三条独立判据，命中任意一条即判失败（并把线索直接给出来，别让现场猜）：
    #     ① 进程没了 —— pid 文件里那个 pid 已经不存活
    #     ② TCP 端口重新连不上
    #     ③ 日志里出现 ZLM 自己的端口绑定失败特征串
    Start-Sleep -Milliseconds 1200
    $zlmPid = Get-PidFromFile -Path $ZlmPidFile
    $why = @()
    if (-not (Test-PidAlive -ProcessId $zlmPid)) { $why += '进程已退出' }
    if (-not (Test-TcpPort -Port $Ports.ZLM_HTTP)) { $why += "TCP $($Ports.ZLM_HTTP) 已不再监听" }
    if (Test-ZlmBindFailure -LogPath $log) { $why += '日志中出现端口绑定失败' }
    if ($why.Count -gt 0) {
        Fail ("流媒体服务（ZLM）启动后立即退出（$($why -join '；')），详见 $log`n" +
              "              最常见原因：RTP / SIP 那一段 **UDP 端口被 Windows 保留**——不是被别的软件占用。`n" +
              "              查：netsh int ipv4 show excludedportrange protocol=udp`n" +
              "              处理：把 config\config.env 的端口段挪出保留区（见包内 README 第四节），再 stop → start。")
    }
    Write-UvpOk "流媒体服务已启动（ZLM HTTP $($Ports.ZLM_HTTP)）"
    # ffmpeg 自检（2026-10-20 起，与 Linux 线同一天加）：缺它的现场症状极具
    # 迷惑性——ZLM getSnap 每次都 execv 失败、返回占位 PNG，平台只报
    # 「未返回 JPEG」，通道抓拍从装机起静默不可用。启动时就点破，不阻断。
    $zlmIni = $ZlmIni
    if (-not (Test-Path -LiteralPath $zlmIni)) { $zlmIni = $ZlmIniPkg }
    $bin = $null
    if (Test-Path -LiteralPath $zlmIni) {
        $inFfmpeg = $false
        foreach ($line in Get-Content -LiteralPath $zlmIni) {
            if ($line -match '^\[') { $inFfmpeg = ($line -match '^\[ffmpeg\]'); continue }
            if ($inFfmpeg -and $line -match '^\s*bin\s*=\s*(.+?)\s*$') { $bin = $Matches[1]; break }
        }
    }
    if ([string]::IsNullOrWhiteSpace($bin)) {
        Write-UvpLog "⚠️  config.ini 里没有 [ffmpeg] bin —— 通道抓拍不可用（ZLM getSnap 无执行器）"
        return
    }
    $path = if ($bin -match '^([A-Za-z]:)?[\\/]') { $bin } else { Join-Path $ZlmDir ($bin -replace '^\.[/\\]', '') }
    if (-not (Test-Path -LiteralPath $path)) {
        Write-UvpLog "⚠️  ZLM 配置的 ffmpeg 不存在：$bin → $path"
        Write-UvpLog "    后果：通道抓拍（设备截图）会失败，ZLM 返回占位图、平台报「未返回 JPEG」。"
        Write-UvpLog "    修复：把 ffmpeg.exe 放到 $path（新版包已随包内置，升级即自带）。"
    } else {
        Write-UvpLog "ZLM ffmpeg 自检通过：$path"
    }
}

function Start-Nginx {
    param([hashtable]$Ports)
    foreach ($tempDir in @('nginx-client-body', 'nginx-proxy', 'nginx-fastcgi', 'nginx-uwsgi', 'nginx-scgi')) {
        $p = Join-Path $RunDir $tempDir
        if (-not (Test-Path -LiteralPath $p)) { New-Item -ItemType Directory -Force -Path $p | Out-Null }
    }
    # ⛔ pid 文件先删：nginx 在 Windows 上不会覆盖已存在的 pid 文件。
    Remove-Item -LiteralPath $NginxPidFile -Force -ErrorAction SilentlyContinue
    # ⛔ -p / -c 给的是**绝对路径**（nginx 的 prefix 与配置文件路径没法用裸文件名规避），
    #   所以必须自己加引号，否则安装目录一带空格就被切碎（详见 Quote-NativeArg）。
    Start-Child -Name 'nginx' -Exe $NginxExe -WorkDir $NginxDir -LogPath (Join-Path $LogsDir 'nginx-console.log') `
        -PidPath $null -Arguments @('-p', (Quote-NativeArg $NginxDir), '-c', (Quote-NativeArg $NginxConf)) | Out-Null
    $entryPort = $Ports.HTTPS
    if (-not $script:HttpsEnabled) { $entryPort = $Ports.NGINX_HTTP }
    if (-not (Wait-Port -Port $entryPort -Tries 50 -SleepMs 200 -LogPath (Join-Path $LogsDir 'nginx-error.log'))) {
        $detail = ''
        $errLog = Join-Path $LogsDir 'nginx-error.log'
        if (Test-Path -LiteralPath $errLog) {
            $detail = (Get-Content -LiteralPath $errLog -Tail 8 | Out-String).Trim()
        }
        Fail "nginx 启动失败，详见 $errLog`n$detail"
    }
    Write-UvpOk "管理页面已就绪（HTTPS 开启=$script:HttpsEnabled，入口端口 $entryPort）"
}

# ---------------------------------------------------------------- 动作 ----
function Test-UpdaterRunning {
    if (-not (Test-Path -LiteralPath $UpdaterPidFile)) { return $false }
    $raw = (Get-Content -LiteralPath $UpdaterPidFile -ErrorAction SilentlyContinue | Select-Object -First 1)
    $procId = 0
    if (-not [int]::TryParse("$raw".Trim(), [ref]$procId)) { return $false }
    return (Test-PidAlive -ProcessId $procId)
}

# 升级时新包里的助手镜像只能落成 `uvp-updater.exe.new`：Windows 会锁住正在运行的
# 映像文件，就地覆盖必然失败。这里在**助手尚未启动**时把它换上去，换不动就留着下次，
# 绝不因此让启动失败（助手版本落后不影响业务）。
function Install-UpdaterImage {
    $staged = "$UpdaterExe.new"
    if (-not (Test-Path -LiteralPath $staged)) { return }
    if (Test-UpdaterRunning) { return }
    try {
        if (Test-Path -LiteralPath $UpdaterExe) {
            Remove-Item -LiteralPath $UpdaterExe -Force -ErrorAction Stop
        }
        Move-Item -LiteralPath $staged -Destination $UpdaterExe -Force -ErrorAction Stop
        Write-UvpDet '升级助手已更新到本版本'
    } catch {
        Write-UvpWarn "升级助手镜像更新失败（将在下次启动重试）：$($_.Exception.Message)"
    }
}

# 注册信息每次启动都重写：端口、安装路径、控制脚本都可能变，而助手只认这份 JSON。
# 幂等（writeRegistration 是读-改-写），且带 WithOfficialDefaults，所以升级源与可信公钥
# 不需要客户配置。
function Sync-UpdaterRegistration {
    param([hashtable]$Ports)
    if (-not (Test-Path -LiteralPath $UpdaterDir)) { New-Item -ItemType Directory -Force -Path $UpdaterDir | Out-Null }
    if (-not (Test-Path -LiteralPath $UpdaterState)) { New-Item -ItemType Directory -Force -Path $UpdaterState | Out-Null }
    if (-not (Test-Path -LiteralPath $UpgradeInbox)) { New-Item -ItemType Directory -Force -Path $UpgradeInbox | Out-Null }
    $readiness = "http://127.0.0.1:$($Ports.HTTP)$ReadinessPath"
    # ⛔ 这里**不要**用 Quote-NativeArg：`&` 调用原生命令时 PowerShell 自己会按需加引号，
    #   再加一层会变成 `--root "\"D:\uvp\""`，助手收到带引号的路径直接判定非法。
    #   （Quote-NativeArg 只用于 Start-Process 的 -ArgumentList。）
    $null = Invoke-NativeText -Exe $UpdaterExe -Arguments @(
        'register',
        '--config-dir', $ConfDir,
        '--registration', $UpdaterReg,
        '--deployment', 'standalone',
        '--root', $Root,
        '--state', $UpdaterState,
        '--control', $UpdaterCtl,
        '--staging-root', $UpgradeInbox,
        '--readiness-url', $readiness)
    if ($LASTEXITCODE -ne 0) {
        return $false
    }
    return $true
}

function Start-Updater {
    param([hashtable]$Ports)
    if (-not (Test-Path -LiteralPath $UpdaterExe)) {
        Write-UvpWarn '本包未包含升级助手（updater\uvp-updater.exe），在线升级不可用'
        return
    }
    if ($script:UpdaterSocketFallback) {
        Write-UvpWarn "安装目录较深，升级助手通信文件已改用短路径：$UpdaterSocket"
    }
    Install-UpdaterImage
    # 后端靠这个环境变量找 socket；助手不在时也设上，页面只会显示"助手不可用"，
    # 不会影响其余功能。
    $env:UVP_UPDATER_SOCKET = $UpdaterSocket
    if (Test-UpdaterRunning -and (Test-Path -LiteralPath $UpdaterSocket)) {
        Write-UvpDet '升级助手已在运行'
        return
    }
    if (-not (Sync-UpdaterRegistration -Ports $Ports)) {
        Write-UvpWarn "升级助手注册失败，在线升级不可用（详见 $(Join-Path $LogsDir 'updater.log')）"
        return
    }
    # 上次被强杀会留下失效的 socket 文件，不清掉 Listen 会失败。
    Remove-Item -LiteralPath $UpdaterSocket -Force -ErrorAction SilentlyContinue
    Start-Child -Name 'updater' -Exe $UpdaterExe -WorkDir $Root -LogPath $UpdaterLog -PidPath $UpdaterPidFile -Arguments @(
        'serve',
        '--socket', (Quote-NativeArg $UpdaterSocket),
        '--state', (Quote-NativeArg $UpdaterState),
        '--registration', (Quote-NativeArg $UpdaterReg)) | Out-Null
    for ($i = 0; $i -lt 50; $i++) {
        if (Test-Path -LiteralPath $UpdaterSocket) {
            Write-UvpOk '升级助手已启动'
            return
        }
        Start-Sleep -Milliseconds 100
    }
    Write-UvpWarn "升级助手未在 5 秒内就绪，在线升级不可用（详见 $UpdaterLog）"
}

function Stop-Updater {
    if (-not (Test-Path -LiteralPath $UpdaterPidFile)) {
        Remove-Item -LiteralPath $UpdaterSocket -Force -ErrorAction SilentlyContinue
        return
    }
    $raw = (Get-Content -LiteralPath $UpdaterPidFile -ErrorAction SilentlyContinue | Select-Object -First 1)
    $procId = 0
    if ([int]::TryParse("$raw".Trim(), [ref]$procId)) {
        if (Test-PidAlive -ProcessId $procId) {
            if (-not (Stop-ProcessTree -ProcessId $procId -ExePath $UpdaterExe)) {
                $script:StopFailures++
                Write-UvpErr ("升级助手 停止失败（PID $procId）—— 请右键「以管理员身份运行」本目录的 stop.cmd。")
            }
        }
    }
    Remove-Item -LiteralPath $UpdaterPidFile -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $UpdaterSocket -Force -ErrorAction SilentlyContinue
}

function Invoke-UpdaterStatus {
    if (Test-UpdaterRunning) {
        Write-UvpDet ('升级助手  ' + (Format-Status -Alive $true -Detail 'updater.sock'))
    } else {
        Write-UvpDet ('升级助手  ' + (Format-Status -Alive $false -Detail ''))
    }
}

# 数据库迁移：由升级助手在「停服之后、替换之前」调用，参数里带的是**新包**的后端。
# ⛔ 工作目录必须是包根 —— 后端按 cwd 解析 config/config.yml 与 data\uvp.db，
#   换成暂存目录会把迁移跑在一个空库上（看着成功，实际没动正式库）。
function Invoke-Migrate {
    param([string]$Binary)
    if ([string]::IsNullOrWhiteSpace($Binary)) { $Binary = $ServerExe }
    if (-not (Test-Path -LiteralPath $Binary)) { Fail "找不到待迁移的后端程序：$Binary" }
    $envMap = Read-EnvFileMap -Path $EnvFile
    foreach ($key in @('UVP_SIP_TRACE_ENCRYPTION_KEY', 'UVP_OPENAPI_MASTER_KEY')) {
        if ($envMap.ContainsKey($key)) { Set-Item -Path "env:$key" -Value $envMap[$key] }
    }
    Set-Location -LiteralPath $Root
    & $Binary '-migrate-up'
    if ($LASTEXITCODE -ne 0) { Fail "数据库迁移失败（退出码 $LASTEXITCODE）" }
}

function Invoke-Start {
    Write-Banner
    $config = Get-Config
    $script:CurrentConfig = $config

    Write-UvpLog '阶段 1/3 · 环境检查'
    Test-Preconditions
    Test-PortsFree -Ports $config.Ports

    Write-UvpLog '阶段 2/3 · 初始化数据与配置'
    foreach ($dir in @($LogsDir, $RunDir, $DataDir, (Join-Path $LogsDir 'app'))) {
        if (-not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Force -Path $dir | Out-Null }
    }
    Invoke-DatabaseInit
    # ⛔ 必须先有持久副本：下面的端口同步、secret 对齐、对外地址三步都改它。
    Initialize-ZlmIni
    Invoke-PortsSync -Config $config
    Invoke-RtcExternIP
    Invoke-NginxConfRender
    Invoke-TlsMaterial

    Write-UvpLog '阶段 3/3 · 启动服务'
    Start-Zlm -Ports $config.Ports
    Start-Nginx -Ports $config.Ports
    Start-Redis -Ports $config.Ports
    # 助手必须早于后端：后端启动时就会去探 socket 判断"能否在线升级"。
    Start-Updater -Ports $config.Ports
    Start-Backend -Ports $config.Ports

    # 收尾：先给**端口规划**（技术明细，客户要拿去开防火墙），
    # 最后才是「启动完成 + 访问地址」—— 让地址停在屏幕最后、不被一堆端口号冲掉。
    Write-PortPlan -Ports $config.Ports
    Write-StartSummary -Ports $config.Ports -LanIP (Get-LanIP)
    Write-Host ''
}

function Invoke-StopFrontend {
    # nginx 走 -s quit：让 master 通知 worker 收尾，避免留下占端口的孤儿 worker。
    # ⛔ 必须带 -p（否则 nginx 找不到 pid 文件，报 OpenEvent("Global\ngx_quit_…") failed (2)），
    #   且 -p 的值要去掉结尾反斜杠再加引号（见 Quote-NativeArg）。
    if (Test-Path -LiteralPath $NginxExe) {
        # ⛔⛔ 必须走 Invoke-NativeQuiet（内部临时降 ErrorActionPreference），
        #   不能写 `*> $null` 也不能写 `2>&1 | Out-Null` —— 后者实测**仍然会**把 nginx
        #   写往 stderr 的内容（如 OpenEvent failed / 配置告警）升格为终止性异常：
        #   stop 一上来就中断，连"管理页面（nginx）已停止"都打不出来，退出码却是 1。
        #   失败也不要紧 —— 紧随其后的 Get-PidByExe + Stop-ProcessTree 会按可执行文件
        #   路径兜底强杀。
        Invoke-NativeQuiet -Exe $NginxExe -Arguments @(
            '-p', (Quote-NativeArg $NginxDir), '-c', (Quote-NativeArg $NginxConf), '-s', 'quit')
    }
    Start-Sleep -Milliseconds 600
    $nginxFailed = @()
    foreach ($pidValue in (Get-PidByExe -ExePath $NginxExe)) {
        if (-not (Stop-ProcessTree -ProcessId $pidValue -ExePath $NginxExe)) { $nginxFailed += $pidValue }
    }
    Remove-Item -LiteralPath $NginxPidFile -Force -ErrorAction SilentlyContinue
    if ($nginxFailed.Count -gt 0) {
        $script:StopFailures++
        Write-UvpErr ("管理页面（nginx）停止失败（PID " + ($nginxFailed -join ',') + "）—— 进程仍在运行，" +
            "请右键「以管理员身份运行」本目录的 stop.cmd。")
    } else {
        Write-UvpDet '管理页面（nginx）已停止'
    }
}

function Invoke-Stop {
    param([switch]$ForUpgrade)
    $script:StopFailures = 0
    Write-Banner
    if ($ForUpgrade) {
        Write-UvpLog '正在停止业务服务，管理页面与升级助手继续提供升级进度'
    } else {
        Write-UvpLog '正在停止服务（顺序：管理页面 → 后端 → 流媒体 → 缓存）'
    }
    if (-not $ForUpgrade) { Invoke-StopFrontend }

    Stop-Component -Label '后端' -PidPath $BackendPidFile -ExePath $ServerExe
    Stop-Component -Label '流媒体服务（ZLM）' -PidPath $ZlmPidFile -ExePath $ZlmExe

    # Redis 先走 redis-cli shutdown（会刷 AOF），再兜底杀进程
    $envMap = Read-EnvFileMap -Path $EnvFile
    # ⛔ PowerShell 不支持 `$函数名(参数)` 这种调用形式（那是 C 系语言的写法），
    #   必须写成 `(函数名 -参数 值)`；写成前者是**解析期语法错误**，不是运行期报错。
    $redisPort = [int](PortEnvDefaultSafe -EnvMap $envMap)
    # ⛔ 优雅关闭前先记状态：`redis-cli shutdown` 成功时进程会当场退出，
    #   等到下面 Stop-Component 时它已经「不在了」，那时再判就只会得到「未在运行」。
    #   判据取「pid 文件里的进程活着」或「按 exe 路径能扫到」二者之一。
    $redisWasRunning = $false
    $redisPidValue = Get-PidFromFile -Path $RedisPidFile
    if ($redisPidValue -gt 0 -and (Test-PidAlive -ProcessId $redisPidValue)) {
        $redisWasRunning = $true
    } elseif (@(Get-PidByExe -ExePath $RedisExe).Count -gt 0) {
        $redisWasRunning = $true
    }
    if ((Test-Path -LiteralPath $RedisCli) -and (Test-TcpPort -Port $redisPort)) {
        Invoke-NativeQuiet -Exe $RedisCli -Arguments @('-p', "$redisPort", 'shutdown')
        Start-Sleep -Milliseconds 400
    }
    Stop-Component -Label 'Redis' -PidPath $RedisPidFile -ExePath $RedisExe -WasRunning $redisWasRunning

    # 助手最后停：升级任务的状态归它管，业务先走完再收它。
    if (-not $ForUpgrade) { Stop-Updater }

    # 兜底：把本包目录下的残留进程再扫一遍（pid 文件丢失场景）
    $leftover = @()
    $components = @(@($ServerExe, 'uvp-server'), @($ZlmExe, 'MediaServer'), @($RedisExe, 'redis-server'))
    if (-not $ForUpgrade) { $components += ,@($NginxExe, 'nginx') }
    foreach ($pair in $components) {
        $extra = Get-PidByExe -ExePath $pair[0]
        if ($extra.Count -gt 0) { $leftover += "$($pair[1]) (PID $($extra -join ','))" }
    }
    if ($leftover.Count -gt 0) {
        $script:StopFailures++
        Write-UvpWarn ("仍有残留进程：" + ($leftover -join ' / '))
    } elseif ($script:StopFailures -gt 0) {
        Write-UvpWarn '有组件未能停止，详见上方错误'
    } else {
        if ($ForUpgrade) { Write-UvpOk '业务服务已停止，升级进度入口保留' }
        else { Write-UvpOk '已全部停止，无残留进程' }
    }
    Write-Host ''
}

function PortEnvDefaultSafe {
    param([hashtable]$EnvMap)
    if ($EnvMap.ContainsKey('UVP_USER_SET_UVP_REDIS_PORT') -and $EnvMap.ContainsKey('UVP_REDIS_PORT')) {
        return [int]$EnvMap['UVP_REDIS_PORT']
    }
    return [int]$PortDefault['REDIS']
}

function Invoke-Status {
    $config = Get-Config
    $ports = $config.Ports
    # ⛔ 解压出来的安装目录固定叫 uvp-gb28181、不带版本号（见 build-standalone.ps1 顶部），
    #   在线升级只换目录里的文件 ⇒ 「跑的是哪一版」只能读 version.json，必须显示在这里。
    $statusVersion = Get-Version
    Write-Host ''
    if ($statusVersion) {
        Write-UvpDet ("版本        v" + $statusVersion + "（安装目录 " + $Root + "）")
    } else {
        Write-UvpDet "版本        未知（version.json 缺失）"
    }
    Write-UvpDet ("后端        " + (Format-Status -Alive (Test-TcpPort -Port $ports.HTTP) -Detail "端口 $($ports.HTTP)"))
    Write-UvpDet ("Redis       " + (Format-Status -Alive (Test-TcpPort -Port $ports.REDIS) -Detail "端口 $($ports.REDIS)"))
    Write-UvpDet ("流媒体 ZLM  " + (Format-Status -Alive (Test-TcpPort -Port $ports.ZLM_HTTP) -Detail "端口 $($ports.ZLM_HTTP)"))
    $scheme = 'https'; $entryPort = $ports.HTTPS
    if (-not $script:HttpsEnabled) { $scheme = 'http'; $entryPort = $ports.NGINX_HTTP }
    Write-UvpDet ("管理页面    " + (Format-Status -Alive (Test-TcpPort -Port $entryPort) -Detail "${scheme}://<本机IP>:$entryPort"))
    Write-Host ''
    if (-not (Test-TcpPort -Port $entryPort)) {
        Write-UvpDet "（管理页面未就绪时，可临时直连后端明文端口 http://127.0.0.1:$($ports.HTTP) 排查）"
        Write-Host ''
    }
}

function Format-Status {
    param([bool]$Alive, [string]$Detail)
    if ($Alive) { return ("{0}运行中{1}（{2}）" -f $C.ok, $C.rst, $Detail) }
    return ("{0}未运行{1}" -f $C.err, $C.rst)
}

# 忘记了登录口令时，把管理员口令还原成**出厂口令**并重新要求首次登录改密。
#
# 为什么需要它：平台上没有自助找回入口（登录页的「忘记密码」是注释掉的死链、
# 后端也没有重置接口），而管理员在首次登录时改成自己的口令后就只剩改库一条路。
# ⛔ Windows 客户机**不保证有 python3、包里也不带 sqlite3.exe** —— 以前只能让客户
#   把 data\uvp.db（含全部业务数据）发回来，或远程连进去手改；现在一条命令即可。
# 实现放在 uvp-setup.exe（纯 Go、离线、无外部依赖），本函数只负责拼参数与提示。
function Invoke-ResetPassword {
    Write-Host ''
    Write-UvpLog '重置登录口令'
    if (-not (Test-Path -LiteralPath $DbPath)) {
        Fail "找不到数据库 $DbPath —— 这台机器还没执行过 start（库里还没有账号）"
    }
    $demo = Get-DemoCredential
    # ⛔ 变量不能叫 `$args`：那是 PowerShell 的自动变量（函数实参），赋值会踩到它。
    $resetArgs = @('reset-admin', '--root', $Root, '--db', $DbPath, '--config', $ConfFile)
    if ($demo.User) { $resetArgs += @('--username', $demo.User) }
    & $SetupExe @resetArgs
    if ($LASTEXITCODE -ne 0) { Fail "重置口令失败（uvp-setup 退出码 $LASTEXITCODE）" }
    Write-Host ''
    # 口令是**每次登录现读库**的，所以不必重启；写"若仍失败再重启"是为了兜住
    # "库被占用导致写入没生效"这种极少数情况，别让现场卡在"到底要不要重启"上。
    Write-UvpDet '改完即可直接登录（无需重启）；若仍登不上，执行 .\uvp-gb28181-ctl.ps1 restart 后再试'
    Write-Host ''
}

# 供托盘程序（uvp-tray.exe）读取管理页访问地址。
# 只往 stdout 打一行 `UVP_ENTRY_URL=<scheme>://<host>:<port>`，其余诊断一律走 stderr，
# 这样托盘不必解析中文日志、也不必自己复算 HTTPS 分支 —— 地址逻辑只有这一份。
function Invoke-EntryUrl {
    $config = Get-Config
    $ports = $config.Ports
    $scheme = 'https'; $entryPort = $ports.HTTPS
    if (-not $script:HttpsEnabled) { $scheme = 'http'; $entryPort = $ports.NGINX_HTTP }
    $lanIp = Get-LanIP
    Write-Output ("UVP_ENTRY_URL={0}://{1}:{2}" -f $scheme, $lanIp, $entryPort)
}

function Show-Usage {
    Write-Banner
    Write-Host '用法: .\uvp-gb28181-ctl.ps1 <start|stop|restart|status|reset-password>'
    Write-Host '  也可以双击同目录的 start.cmd / stop.cmd / status.cmd / reset-password.cmd'
    Write-Host ''
}

switch ($Action.ToLower()) {
    'start'          { Invoke-Start }
    'stop'           { Invoke-Stop; if ($script:StopFailures -gt 0) { exit 1 } }
    'stop-for-upgrade' { Invoke-Stop -ForUpgrade; if ($script:StopFailures -gt 0) { exit 1 } }
    'stop-frontend'  { $script:StopFailures = 0; Invoke-StopFrontend; if ($script:StopFailures -gt 0) { exit 1 } }
    'restart'        { Invoke-Stop; Invoke-Start }
    'restart-zlm'    { $config = Get-Config; Stop-Component -Label 'ZLM' -PidPath $ZlmPidFile -ExePath $ZlmExe; Start-Zlm -Ports $config.Ports }
    'status'         { Invoke-Status; Invoke-UpdaterStatus }
    'reset-password' { Invoke-ResetPassword }
    # 仅供升级助手调用（停服之后、替换程序之前），客户不需要手工执行。
    'migrate'        { Invoke-Migrate -Binary $ServerBinary }
    'updater-status' { Invoke-UpdaterStatus }
    'entry-url'      { Invoke-EntryUrl }
    default          { Show-Usage; exit 2 }
}
