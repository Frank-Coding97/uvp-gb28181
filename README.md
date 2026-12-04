<p align="center">
  <img src="web/src/assets/logo/uvp-lockup-light.png" alt="UVP 统一视频接入平台" width="460">
</p>

<h1 align="center">UVP-GB28181 · 开源国标 28181 视频接入平台</h1>

<p align="center">
  <b>不用真摄像机，5 分钟跑通国标 28181 全链路——免费开源的 GB/T 28181 平台，配手机 / 桌面模拟器。</b><br/>
  Go + Vue 3 + ZLMediaKit · GB/T 28181-2016 / 2022 · MIT 开源，完全免费
</p>

<p align="center">
  <a href="https://github.com/Frank-Coding97/uvp-gb28181/stargazers"><img src="https://img.shields.io/github/stars/Frank-Coding97/uvp-gb28181?style=flat-square" alt="GitHub stars"></a>
  <a href="https://github.com/Frank-Coding97/uvp-gb28181/releases"><img src="https://img.shields.io/github/v/release/Frank-Coding97/uvp-gb28181?style=flat-square" alt="release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-3DA639?style=flat-square" alt="License MIT"></a>
  <img src="https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white&style=flat-square" alt="Go 1.25">
  <img src="https://img.shields.io/badge/Vue-3.5-42B883?logo=vuedotjs&logoColor=white&style=flat-square" alt="Vue 3.5">
  <img src="https://img.shields.io/badge/GB%2FT%2028181-2016%20%2F%202022-1F6FEB?style=flat-square" alt="GB/T 28181-2016/2022">
  <img src="https://img.shields.io/badge/Docker-Ready-2496ED?logo=docker&logoColor=white&style=flat-square" alt="Docker Ready">
</p>

<p align="center">
  <a href="https://gb28181.uvplatform.com"><b>在线演示</b></a> ·
  <a href="https://uvplatform.com/">官网</a> ·
  <a href="https://uvplatform.com/manuals/uvp-gb28181-linux">部署手册</a> ·
  <a href="api/openapi-v1.yaml">OpenAPI</a> ·
  <a href="https://gitee.com/Frank-Coding/uvp-gb28181">Gitee 镜像</a>（国内访问更快） ·
  <a href="https://uvplatform.com/llms.txt">AI 索引（llms.txt）</a>
</p>

---

**UVP-GB28181 是 MIT 开源的国标视频接入与管理平台**：Go 后端负责 SIP 信令与业务管理，ZLMediaKit 负责媒体处理，Vue 3 管理端负责操作与播放。支持 GB/T 28181-2016 与 -2022，提供设备注册、实时点播、录像回放、云台控制、语音对讲、平台级联与链路排障。当前版本 **v1.1.33**，版本号唯一来源为根目录 [`VERSION`](VERSION)。

## 在线体验

不想先部署，也可以直接上手点一遍：演示环境已开放，覆盖设备接入、实时点播、录像回放、云台控制等主要功能。

| 项 | 值 |
| --- | --- |
| 访问地址 | <https://gb28181.uvplatform.com> |
| 账号 | `admin` |
| 口令 | `Uvp28181@2026!!!` |

> ⚠️ 演示环境是公开的共享实例，数据会定期重置，**请不要录入真实设备、真实凭据或任何敏感信息**。

<p align="center">
  <img src="docs/screenshots/dashboard-dark.jpg" alt="UVP-GB28181 管理端仪表盘：实时 SIP 事务量、点播成功率、设备与通道在线率、协议事务分布" width="100%">
</p>

## 为什么选 UVP

| 主张 | 证据 |
| --- | --- |
| **不用真摄像机，全链路跑得通** | 配套手机模拟器推真摄像头画面、桌面模拟器批量造设备，注册 → 点播 → 回放 → 压测一条链路不用真机 |
| **信令成功但没画面，能定位到哪一环** | SIP 追踪 + 流探针 + 前端 SIP 日志，把一次业务拆成 7 个可验证环节（见[可观测链路](#可观测链路)） |
| **部署有文档背书** | Linux / Windows 绿色包解压即用（SQLite + 内置 Redis + ZLM + nginx + ffmpeg 全随包），65 个端口逐个归属见 [`PORTS.md`](deploy/standalone/PORTS.md) |
| **2022 是按字段分支实现的** | `X-GB-Ver` 协商、PTZType string 化、SecurityLevelCode 仅 2022——不是贴个徽章 |
| **开放接口可直接对接** | `/openapi/v1/*` 共 **106 个操作**（HMAC-SHA256 签名），Java / Python / Go SDK 在独立仓库 [uvp-gb28181-openapi](https://github.com/Frank-Coding97/uvp-gb28181-openapi) |

**诚实说明**：本仓库不含负载测试报告与容量数字，容量取决于设备规模、并发观看、码率与媒体节点配置，评估方法见官网[资源测算](https://uvplatform.com/sizing/uvp-gb28181)。媒体节点支持 ONVIF 拉流（ZLMediaKit 提供），平台本身不做 ONVIF 设备接入。

## 快速上手（3 步出画面）

<!-- TODO-VERIFY: “5 分钟出画面”需在干净环境实测确认（计划 Q1-4），以下命令本身与现有部署文档一致 -->

**第 1 步 — 起平台（Docker Compose，host 网络）**

```bash
tar -xzf uvp-gb28181-docker-linux-amd64-<版本>.tar.gz
cd uvp-gb28181-docker-linux-amd64-<版本>
sudo ./install.sh                          # 离线：docker load 本地镜像
# sudo ./install.sh --online --registry <你的镜像仓库>/uvp --version <版本号>
# sudo ./install.sh --port-base 53000        # 端口段冲突时整段平移
```

> 容器必须用 `network_mode: host`。走 bridge 时平台会把容器内网地址（172.x）写进 SDP 发给摄像机，设备按它推流连不进来，表现为「信令全成功、就是没画面」。

现场交付也可以用绿色安装包（无需预装数据库、Redis、nginx、ZLM、ffmpeg）：`tar -xzf uvp-gb28181-*.tar.gz && cd uvp-gb28181 && ./uvp-gb28181-ctl.sh start`，首次启动自动建库约 1 分钟。详见 [`deploy/standalone/README.md`](deploy/standalone/README.md)。

**第 2 步 — 打开控制台，完成首次引导**

访问 `http://<本机IP>:51000`，初始账号 `admin` / `123456`，登录后强制修改密码，按引导页设定 SIP 身份（端口 / 服务器 ID / SIP 域 / 口令）。Linux 版端口落在 **51000–51064**，Windows 版为 **15500–15564**，可用 `config/config.env` 整段平移。

**第 3 步 — 手机扫码，当场出画面**

在平台「SIP 接入信息」页找到接入二维码，用配套模拟器 [UVP GB28181 Sim](https://github.com/Frank-Coding97/uvp-gb28181-sim) 首页左上角「扫一扫」自动回填参数 → 注册 → 点播通道出画。手上没有真机也能走通注册 → 点播 → 回放的完整链路。

## 功能一览

| 业务域 | 能力 |
| --- | --- |
| 设备接入 | 国标注册与鉴权、心跳保活、注册有效期协商、设备上下线状态、设备接入地址生成、设备导入与批量维护 |
| 目录与资源 | 目录查询与订阅、通道树、自定义业务分组、收藏、设备授权共享、部门级数据隔离 |
| 实时视频 | 单画面 / 多画面点播、主辅码流切换、WebRTC / HTTP-FLV / HLS 播放协议切换、播放会话管理 |
| 录像业务 | 设备录像检索、按时间回放、多屏同步回放、云端录像、录像计划、设备录像缓存到服务器、回放与下载日志 |
| 云台与控制 | 云台方向 / 变倍 / 聚焦控制、预置位、巡航、看守位、雨刷与辅助开关、目标跟踪框 |
| 告警与位置 | 告警接收与查询、移动位置上报、订阅与通知 |
| 语音对讲 | 设备语音对讲与语音广播 |
| 平台级联 | 上级平台级联配置、目录共享与推送、级联点播与录像回放、级联状态查看 |
| 媒体节点 | 多 ZLMediaKit 节点接入与配置、节点探活与重启、调度策略（轮询 / 加权 / 最小负载）、ZLM Hook 凭证管理 |
| 运维排障 | SIP 报文与会话追踪、实时业务日志、流媒体探针与诊断、节点健康检查、系统任务与操作日志 |
| 图像与固件 | 抓图与图像库、批量下载、固件仓库与升级任务 |
| 平台管理 | 用户 / 角色 / 菜单 / 部门 / 字典 / API 权限、登录安全（验证码、失败锁定）、安全事件、OpenAPI 客户端与凭证 |
| 系统能力 | 多数据库（MySQL / PostgreSQL / SQL Server / SQLite）、Redis 或内存缓存、服务在线升级、HTTPS 与端口可配置 |

## 界面预览

> 截图取自开发与现场部署环境；设备编码为出厂默认值，IP 与口令已脱敏。点击图片可查看原图。

<table>
<tr>
<td width="50%" align="center"><img src="docs/screenshots/dashboard-dark.jpg" alt="仪表盘（暗色）" width="100%"><br><b>仪表盘</b><br><sub>实时 SIP RPM、今日事务量、点播成功率、设备与通道在线率</sub></td>
<td width="50%" align="center"><img src="docs/screenshots/device-map-dark.jpg" alt="设备地图（暗色）" width="100%"><br><b>设备地图</b><br><sub>MapLibre 底图与国标目录树联动，经纬度聚合打点、移动轨迹</sub></td>
</tr>
<tr>
<td width="50%" align="center"><img src="docs/screenshots/device-list-dark.jpg" alt="设备列表（暗色）" width="100%"><br><b>设备列表</b><br><sub>国标目录树 + 设备卡片：在线状态、厂商型号、通道数、最近心跳</sub></td>
<td width="50%" align="center"><img src="docs/screenshots/cloud-recording.jpg" alt="云端录像" width="100%"><br><b>云端录像</b><br><sub>按设备 / 通道 / 时间检索，时长、大小、存储节点与可用性对账</sub></td>
</tr>
<tr>
<td width="50%" align="center"><img src="docs/screenshots/device-permission.jpg" alt="设备权限工作台" width="100%"><br><b>设备权限工作台</b><br><sub>设备归属部门、共享授权的可视化流程</sub></td>
<td width="50%" align="center"><img src="docs/screenshots/sip-access.jpg" alt="SIP 接入信息" width="100%"><br><b>SIP 接入信息</b><br><sub>服务地址、端口、平台 ID、域与密码集中呈现，支持扫码录入</sub></td>
</tr>
</table>

## 技术架构

信令控制面、业务管理面、媒体数据面分层：设备通过 SIP 与平台交互，媒体流由 ZLMediaKit 接收和处理，管理端通过 Web API 和浏览器播放器完成操作与预览。

```mermaid
flowchart TB
    D[国标设备<br/>IPC / NVR / 移动终端] -->|SIP REGISTER / MESSAGE / INVITE| S[Go SIP 接入层]
    D -->|RTP / PS 媒体流| Z[ZLMediaKit 媒体节点]

    S --> B[Go 业务服务层<br/>设备 / 通道 / 播放 / 回放 / 级联 / 告警]
    B --> DB[(MySQL / PostgreSQL / SQL Server)]
    B --> R[(Redis 或内存缓存)]
    B <-->|HTTP API / Hook / 探活| Z

    B --> W[Vue 3 + TypeScript 管理前端]
    Z -->|WebRTC / HTTP-FLV / HLS 等播放输出| P[EasyPlayer.js 浏览器播放器]
    W -->|REST API / SSE| B
```

| 层次 | 职责 | 技术 |
| --- | --- | --- |
| 设备与协议层 | 注册、鉴权、心跳、目录、点播、回放、控制、告警、订阅 | SIP、MANSCDP、SDP、RTP/PS、GB/T 28181-2016/2022 |
| 后端业务层 | 设备与通道管理、播放会话、录像计划、云端录像、级联、权限、安全、运维接口 | Go、Gin、GORM、Casbin、JWT |
| 媒体数据层 | RTP 接收、媒体转发、录制、协议转换、流状态、节点运行能力 | ZLMediaKit、HTTP API、Hook |
| 数据与任务层 | 业务数据持久化、缓存、异步探针、调度记录、运行状态 | MySQL / PostgreSQL / SQL Server、Redis |
| 管理与播放层 | 管理页面、设备树、播放控制台、录像工作台、节点工作台、实时状态 | Vue 3、TypeScript、Vite、Arco Design、EasyPlayer.js |

### 可观测链路

一次业务操作拆为 7 个可验证环节，播放失败时逐层定位，而不是只显示一个笼统的失败：

```text
设备是否注册
  -> SIP 请求是否收到并通过鉴权
  -> 目录或点播信令是否完成
  -> SDP 与媒体地址是否有效
  -> RTP/PS 是否到达 ZLMediaKit
  -> ZLMediaKit 是否注册并持续输出媒体
  -> 浏览器播放器是否成功解码
```

支撑代码：`server/app/gb28181/trace/`（SIP 追踪、脱敏、裁剪）+ `streamprobe/`（流探针）+ 前端 SIP 日志 v2。SIP 库是 sipgo v1.4.0 的本地 fork（`server/third_party/sipgo/`），为适配国标改过。

### 一次实时点播的基本流程

1. 用户在管理前端选设备或通道，后端校验权限并创建播放会话。
2. Go 信令层通过 SIP 向设备发起点播，解析返回的 SDP，并为媒体会话选择可用的 ZLMediaKit 节点（轮询 / 加权 / 最小负载）。
3. 设备按协商结果向 ZLMediaKit 发送 RTP/PS 流，ZLM 通过 Hook 与 API 反馈流状态。
4. 平台向前端返回播放地址与会话状态，EasyPlayer.js 在浏览器中播放。
5. 播放失败时，结合 SIP 会话、设备状态、媒体注册、流探针与节点状态逐层判断问题位置。

## 配套模拟器与生态

| 项目 | 角色 | 什么时候用 |
| --- | --- | --- |
| **UVP-GB28181**（本项目） | 国标上级平台（服务端） | 需要一套能接入、管理、分发视频的平台 |
| [UVP GB28181 Sim](https://github.com/Frank-Coding97/uvp-gb28181-sim) | 手机端单设备模拟器（Android / iOS） | 手边只有手机、出差现场，先跑通一条注册 → 点播 → 回放链路 |
| [UVP GB28181 Sim Desktop](https://github.com/Frank-Coding97/uvp-gb28181-sim-desktop) | 桌面端单设备模拟器 + 万级压测工具 | 办公室 / 机房长时间联调、抠协议细节、测平台承载上限 |
| [uvp-gb28181-openapi](https://github.com/Frank-Coding97/uvp-gb28181-openapi) | OpenAPI 接入套件（Java / Python / Go SDK） | 第三方系统对接平台 |

三者遵循同一套 GB/T 28181 协议语义，可以互相注册联调；模拟器也可直接对接 WVP-Pro、EasyGBS、LiveGBS 等第三方国标平台。

## 部署与限制（先说清楚）

- **端口段很宽**：Linux 默认占用 51000–51064 共 65 个端口，只能整段平移，不能只改单个端口；防火墙要开一整段。
- **Docker 必须 host 网络**（见快速上手第 1 步）。
- **首次启动**约 1 分钟建库，之后强制改密 + 引导页录入 SIP 配置；SIP 关键项存在 `gb_sip_config` 表里而非配置文件。
- **默认 HTTP 明文**，首次访问 `http://<本机IP>:51000`；HTTPS 需登录后手动开启（自签证书随包）。
- **Windows 包**解压目录不能含中文与空格；Windows 端口段 15500–15564 与 Linux 不同。
- **多库不完全对等**：SQL Server 在线升级当前版本不自动执行其备份或在线升级，推广时不把三库说成完全对等。
- **源码运行门槛**：Go 1.25 + Node 18.12 + pnpm 8.7；后端不服务 SPA，开发要同时起 8280 与 5177 两个端口；只想「先跑起来看看」请用绿色包。

## 常见问题

**设备注册不上线。** 确认设备侧 SIP 服务器地址与端口可达、域与鉴权账号与平台一致；跨 NAT 部署建议直接用平台首次启动生成的设备接入地址，而不是手填内网 IP。

**信令成功但没有画面。** 按「设备 ↔ 媒体节点」这一段查：SDP 中下发的媒体地址必须是设备能访问到的地址（容器部署走 bridge 时这里会变成容器内网地址）；同时确认 RTP 端口段未被防火墙拦截、ZLM 已收到流并注册成功。平台的探针与 SIP 会话追踪可以直接看到卡在哪一层。

**端口冲突或需要改端口。** 绿色包改 `config/config.env` 里的端口项；容器版用 `install.sh --port-base` 整段平移。不要只改单个端口。

**换数据库类型。** 修改 `server/config/config.yml` 的 `gormv2.usedbtype`，并用对应的基线 SQL 建库；三者基线分别位于 `server/resource/database/`。

**前端改了没生效。** 生产环境替换前端产物前先清空 nginx 站点目录再铺新文件，直接覆盖会残留旧哈希文件，页面仍加载旧代码。

## 版本与发布

- 版本号唯一来源为根目录 `VERSION`，前后端版本需与其一致；当前 **v1.1.33**（2026-12-01）。
- 每个版本的升版说明写在 `docs/releases/v<版本号>.md`，发布脚本会原样写入 Gitee / GitHub Release 与官网升级日志。
- 升版说明共 25 份，缺 v1.1.1–v1.1.4、v1.1.8–v1.1.11，版本历史有断档，补不上的会注明原因。
- 发布流程由 `scripts/publish-release.mjs` 与 `scripts/publish-upgrade-release.mjs` 驱动；仓库同时维护 Gitee 与 GitHub 两个远程，发版需两边同步；每次发版打 tag（`vX.Y.Z`）+ 写 CHANGELOG。

## 开发与质量

```bash
scripts/quality-gate.sh          # 快速档：gofmt / go vet / golangci-lint / ESLint / Vitest / Prettier / Stylelint
scripts/quality-gate.sh --full   # 完整档：追加 vue-tsc 类型检查与全量 go test
```

- 后端约 277,146 行 Go（不含测试），前端 277 个 `.vue` 文件；后端 **1,431 个 `*_test.go`**，前端 378 个 `*.test.ts`。
- 前端单测 `cd web && pnpm test:unit`，后端单测 `cd server && go test ./...`（涉及真实 Redis 的用例建议 `-p 1` 串行执行）。
- 提交前由 husky 钩子守住格式与提交信息规范；前端样式约定见 `CLAUDE.md`，新增页面复用既有的 `uvp-*` 全局类。

## 提问与反馈

遇到 Bug、想要新功能、做平台兼容性反馈，欢迎提 [Issue](https://gitee.com/Frank-Coding97/uvp-gb28181/issues)（GitHub 侧也有 [Issues](https://github.com/Frank-Coding97/uvp-gb28181/issues)）。把 SIP 报文片段、平台类型与复现步骤一起贴出来，排查会快很多；讨论留在 Issue 区也方便后来的人检索。目标首次回复时间 < 24 小时。

项目相关的技术问题会在 Issue 区一起讨论。技术合作、二次开发、设备与协议适配、私有化部署或疑难问题排查方面的需求，同样欢迎通过 Issue 联系。

## 关于作者

作者从事视频接入行业多年，长期奋战在项目一线，也是一名全栈开发者。过去这些年参与建设和运维的视频设备总量超过 8 万台，处理过局域网、公网、专网、NAT、跨网段和复杂防火墙策略下的各种接入问题，也见证了 GB/T 28181 从标准制定、行业推广到广泛落地的过程。这段经历是做这个项目的背景，不是产品的性能指标——本 README 里所有性能说法都以代码、截图与文档为准。

做这个项目的起因很具体：现场最难的往往不是把功能写出来，而是在成千上万台设备和复杂网络里，快速还原一次注册、一次点播、一次掉线的前因后果。UVP-GB28181 从设计之初就把可观测与可追溯当作核心方向：不仅告诉运维人员「失败了」，还要回答「失败在哪一步、依据是什么、下一步检查什么」。

## 联系我

加微信交流（微信号：MTudou123），扫码加我：

<img src="docs/contact/wechat-card.jpg" alt="微信名片" width="240">

技术问题请优先走 Issue，讨论过程能被后来的人检索到。

### 打赏

如果你觉得这个项目对你有帮助，欢迎打赏支持，金额随意：

<img src="docs/contact/wechat-pay.jpg" alt="微信支付" width="240">
<img src="docs/contact/alipay-pay.jpg" alt="支付宝" width="240">

## 致谢

- **[GinFast](https://github.com/tiger1103/gfast) / [ginfast-ui](https://github.com/qxkjsoft/ginfast-ui)**：后台骨架与前端工程底座（用户、角色、菜单、部门、字典、API 权限、JWT、Casbin、代码生成器、Swagger、Vue 3 + Vite + Arco Design）。
- **[ZLMediaKit](https://github.com/ZLMediaKit/ZLMediaKit)**：核心媒体能力底座（流媒体接入、分发、录制、协议转换、WebRTC 播放、Hook 回调、媒体节点管理）。
- **[EasyPlayer.js](https://github.com/EasyDarwin/EasyPlayer.js)**：浏览器端视频直播与录像回放播放器。

以上项目的名称、商标和版权归各自权利人所有，使用时请遵守其各自的许可证。

## 许可证

UVP-GB28181 基于 [MIT License](LICENSE) 开源。个人和企业均可在遵守许可证要求的前提下使用、修改、分发或用于商业项目，请在使用时保留原始版权与许可声明。第三方组件遵循各自许可证，完整信息见 [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)。

<details>
<summary>法律声明与免责</summary>

> 本项目是**技术工具**，不是使用授权，也不是合规背书。任何人使用本项目从事违法违规活动，均与作者无关，相关法律责任由使用者自行承担。

1. **合法使用是使用者的义务。** 遵守所在国家或地区的法律法规，包括网络与数据安全、个人信息保护、视频数据留存与跨境传输的行业监管要求；在涉及公共场所、办公场所或他人权益的场景中部署，应自行完成合规评估、备案与告知义务。
2. **禁止用于侵犯他人权益的行为。** 严禁将本项目用于任何未经授权的设备接入、数据获取或隐私侵害行为。
3. **按「现状」提供，不提供担保。** 本项目以 MIT 许可证按「现状」（AS IS）提供，不附带任何明示或默示的担保；因使用或无法使用本项目导致的设备损坏、数据丢失、业务中断、录像缺失或任何间接损失，作者不承担责任。
4. **安全与运维责任在部署方。** 默认口令、端口暴露、公网可达性、证书配置与权限分配等，均由部署和使用的一方负责加固。
5. **第三方组件遵循各自条款。** ZLMediaKit、EasyPlayer.js、GinFast 等组件的许可证与使用限制以各自项目为准。
6. **发现问题请联系。** 若认为本项目存在侵犯权益的内容或能力，或发现本项目被用于不当用途，欢迎通过 Issue 或联系方式告知，作者会及时评估并处理。

继续使用本项目，即表示你已阅读并同意上述声明。
</details>

---

<p align="center">
  <a href="https://github.com/Frank-Coding97/uvp-gb28181/stargazers"><img src="https://api.star-history.com/svg?repos=Frank-Coding97/uvp-gb28181&type=Date" alt="Star History" width="600"></a>
</p>

<p align="center">
  <sub>觉得有用请点 Star。国内用户请从 <a href="https://gitee.com/Frank-Coding/uvp-gb28181">Gitee 镜像</a>克隆，速度更快；英文版见 <a href="README_en.md">README_en.md</a>。</sub>
</p>
