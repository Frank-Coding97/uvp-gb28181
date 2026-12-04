<p align="center">
  <img src="web/src/assets/logo/uvp-lockup-light.png" alt="UVP Unified Video Platform" width="460">
</p>

<h1 align="center">UVP-GB28181 · Open-source GB/T 28181 video access platform</h1>

<p align="center">
  <b>No real camera needed — run the full GB/T 28181 chain in 5 minutes. Free and open-source, with phone and desktop simulators.</b><br/>
  Go + Vue 3 + ZLMediaKit · GB/T 28181-2016 / 2022 · MIT license, completely free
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
  <a href="https://gb28181.uvplatform.com"><b>Live demo</b></a> ·
  <a href="https://uvplatform.com/">Website</a> ·
  <a href="api/openapi-v1.yaml">OpenAPI</a> ·
  <a href="https://gitee.com/Frank-Coding/uvp-gb28181">Gitee mirror</a> (faster in China) ·
  <a href="https://uvplatform.com/llms.txt">AI index (llms.txt)</a>
</p>

---

**UVP-GB28181 is an MIT-licensed GB/T 28181 video access and management platform**: a Go backend handles SIP signaling and business logic, ZLMediaKit handles media, and a Vue 3 console handles operations and playback. It supports GB/T 28181-2016 and -2022, covering device registration, live streaming, recording playback, PTZ control, voice intercom, cascading, and link troubleshooting. Current version **v1.1.33**; the single source of version truth is [`VERSION`](VERSION) at the repo root.

## Live demo

No need to deploy first — try it directly: the demo environment is open and covers device registration, live streaming, recording playback, PTZ control, and other core features.

| Item | Value |
| --- | --- |
| URL | <https://gb28181.uvplatform.com> |
| Username | `admin` |
| Password | `Uvp28181@2026!!!` |

> ⚠️ The live demo is a public shared instance whose data is reset regularly. **Do not enter real devices, real credentials, or any sensitive information.**

<p align="center">
  <img src="docs/screenshots/dashboard-dark.jpg" alt="UVP-GB28181 console dashboard: live SIP traffic, playback success rate, device and channel online rates, protocol transaction breakdown" width="100%">
</p>

## Why UVP

| Claim | Evidence |
| --- | --- |
| **No real camera needed — the full chain runs** | The companion phone simulator streams a real camera feed and the desktop simulator creates virtual devices, so registration → live view → playback → stress testing works with no hardware |
| **"Signaling succeeded, no picture" can be traced to one layer** | SIP tracing + stream probing + front-end SIP logs split one operation into 7 verifiable steps (see [Observability](#observability)) |
| **Deployment is documented, not guessed** | Linux / Windows green packages run out of the box (SQLite + built-in Redis + ZLM + nginx + ffmpeg included); all 65 ports are mapped one by one in [`PORTS.md`](deploy/standalone/PORTS.md) |
| **2022 is implemented field by field** | `X-GB-Ver` negotiation, PTZType as string, SecurityLevelCode only in 2022 — not a badge |
| **OpenAPI ready for integration** | `/openapi/v1/*` exposes **106 operations** (HMAC-SHA256); Java / Python / Go SDKs live in the separate repo [uvp-gb28181-openapi](https://github.com/Frank-Coding97/uvp-gb28181-openapi) |

**Honest note**: this repo contains no load-test report or capacity numbers. Capacity depends on device count, concurrent viewers, bitrate, and media-node configuration; see the [sizing calculator](https://uvplatform.com/sizing/uvp-gb28181). Media nodes support ONVIF pull (provided by ZLMediaKit); the platform itself does not do ONVIF device access.

## Quick start (3 steps to first picture)

<!-- TODO-VERIFY: the "5 minutes to first picture" claim needs a clean-environment verification run (plan Q1-4); the commands below match the existing deployment docs -->

**Step 1 — Start the platform (Docker Compose, host network)**

```bash
tar -xzf uvp-gb28181-docker-linux-amd64-<version>.tar.gz
cd uvp-gb28181-docker-linux-amd64-<version>
sudo ./install.sh                          # offline: docker load local images
# sudo ./install.sh --online --registry <your registry>/uvp --version <version>
# sudo ./install.sh --port-base 53000        # shift the whole port range on conflict
```

> Containers **must** use `network_mode: host`. On bridge mode the platform writes its container-internal address (172.x) into the SDP, cameras push to an unreachable address, and the symptom is "signaling all green, still no picture".

For on-site delivery, the green package is an alternative (no pre-installed database, Redis, nginx, ZLM, or ffmpeg needed): `tar -xzf uvp-gb28181-*.tar.gz && cd uvp-gb28181 && ./uvp-gb28181-ctl.sh start`; first start builds the database in about 1 minute. See [`deploy/standalone/README.md`](deploy/standalone/README.md).

**Step 2 — Open the console and finish the first-run guide**

Open `http://<host-IP>:51000`. The initial account is `admin` / `123456`; you are forced to change the password on first login, then the guide page sets the SIP identity (port / server ID / SIP domain / password). Linux ports fall in **51000–51064**, Windows in **15500–15564**; shift the whole range via `config/config.env`.

**Step 3 — Scan the QR code with the phone simulator and watch the picture**

On the platform's "SIP access info" page, scan the QR code with the companion simulator [UVP GB28181 Sim](https://github.com/Frank-Coding97/uvp-gb28181-sim) ("Scan" on the home page, top left) — parameters auto-fill, the phone registers, and a channel play shows the live picture. The full registration → live → playback chain works with no real camera.

## Features

| Area | Capability |
| --- | --- |
| Device access | GB registration & Digest auth, keepalive, expiry negotiation, online/offline state, access-address generation, bulk import & maintenance |
| Directory & resources | Directory query & subscription, channel tree, custom business groups, favorites, device authorization sharing, department-level data isolation |
| Live video | Single / multi-view playback, main & sub stream switching, WebRTC / HTTP-FLV / HLS switching, playback session management |
| Recording | Device recording search, time-based playback, multi-screen synchronized playback, cloud recording, recording plans, device-to-server recording cache, playback & download logs |
| PTZ & control | Pan / tilt / zoom / focus, presets, cruise, guard position, wiper & aux switches, target-tracking frame |
| Alarm & location | Alarm receiving & query, mobile position reporting, subscription & notification |
| Voice intercom | Device intercom and voice broadcast |
| Cascading | Upstream cascading config, directory sharing & push, cascaded live & playback, cascade status |
| Media nodes | Multiple ZLMediaKit nodes, config, liveness probes & restart, scheduling (round-robin / weighted / least-load), ZLM Hook credential management |
| Ops & troubleshooting | SIP message & session tracing, real-time business logs, stream probe & diagnosis, node health checks, system tasks & operation logs |
| Images & firmware | Snapshot & image library, bulk download, firmware repository & upgrade tasks |
| Platform admin | Users / roles / menus / departments / dictionaries / API permissions, login security (captcha, lockout), security events, OpenAPI clients & credentials |
| System | Multiple databases (MySQL / PostgreSQL / SQL Server / SQLite), Redis or in-memory cache, online upgrade, HTTPS & configurable ports |

## Screenshots

> Taken from development and on-site deployments; device codes are factory defaults, IPs and passwords redacted. Click to enlarge.

<table>
<tr>
<td width="50%" align="center"><img src="docs/screenshots/dashboard-dark.jpg" alt="Dashboard (dark)" width="100%"><br><b>Dashboard</b><br><sub>Live SIP RPM, daily transactions, playback success rate, device & channel online rates</sub></td>
<td width="50%" align="center"><img src="docs/screenshots/device-map-dark.jpg" alt="Device map (dark)" width="100%"><br><b>Device map</b><br><sub>MapLibre base map linked to the GB directory tree; geo-aggregated markers, movement tracks</sub></td>
</tr>
<tr>
<td width="50%" align="center"><img src="docs/screenshots/device-list-dark.jpg" alt="Device list (dark)" width="100%"><br><b>Device list</b><br><sub>GB directory tree + device cards: online state, vendor/model, channels, last heartbeat</sub></td>
<td width="50%" align="center"><img src="docs/screenshots/cloud-recording.jpg" alt="Cloud recording" width="100%"><br><b>Cloud recording</b><br><sub>Search by device / channel / time; duration, size, storage node, availability reconciliation</sub></td>
</tr>
<tr>
<td width="50%" align="center"><img src="docs/screenshots/device-permission.jpg" alt="Device permission workbench" width="100%"><br><b>Device permission workbench</b><br><sub>Which department owns a device and who else may use it, as a visible workflow</sub></td>
<td width="50%" align="center"><img src="docs/screenshots/sip-access.jpg" alt="SIP access info" width="100%"><br><b>SIP access info</b><br><sub>Server address, port, platform ID, domain, and password in one place, with QR scan-in</sub></td>
</tr>
</table>

## Architecture

Signaling control plane, business management plane, and media data plane are layered: devices talk SIP to the platform, media flows through ZLMediaKit, and the console operates and plays back over Web APIs.

```mermaid
flowchart TB
    D[GB devices<br/>IPC / NVR / mobile] -->|SIP REGISTER / MESSAGE / INVITE| S[Go SIP layer]
    D -->|RTP / PS media| Z[ZLMediaKit media nodes]

    S --> B[Go business services<br/>device / channel / play / playback / cascade / alarm]
    B --> DB[(MySQL / PostgreSQL / SQL Server)]
    B --> R[(Redis or in-memory cache)]
    B <-->|HTTP API / Hook / probes| Z

    B --> W[Vue 3 + TypeScript console]
    Z -->|WebRTC / HTTP-FLV / HLS| P[EasyPlayer.js browser player]
    W -->|REST API / SSE| B
```

| Layer | Responsibility | Technology |
| --- | --- | --- |
| Device & protocol | Registration, auth, keepalive, directory, live, playback, control, alarm, subscription | SIP, MANSCDP, SDP, RTP/PS, GB/T 28181-2016/2022 |
| Backend services | Device & channel management, playback sessions, recording plans, cloud recording, cascading, permissions, security, ops APIs | Go, Gin, GORM, Casbin, JWT |
| Media data | RTP ingest, forwarding, recording, transcoding, stream state, node runtime | ZLMediaKit, HTTP API, Hook |
| Data & tasks | Persistence, cache, async probes, scheduling records, runtime state | MySQL / PostgreSQL / SQL Server, Redis |
| Console & playback | Console pages, device tree, playback console, recording workbench, node workbench, live state | Vue 3, TypeScript, Vite, Arco Design, EasyPlayer.js |

### Observability

One operation is split into 7 verifiable steps, so a failed playback is located layer by layer instead of showing one generic error:

```text
Is the device registered?
  -> Was the SIP request received and authenticated?
  -> Did directory or live signaling complete?
  -> Are the SDP and media addresses valid?
  -> Did RTP/PS reach ZLMediaKit?
  -> Did ZLMediaKit register and keep outputting media?
  -> Did the browser player decode successfully?
```

Backing code: `server/app/gb28181/trace/` (SIP tracing, redaction, trimming) + `streamprobe/` (stream probe) + front-end SIP log v2. The SIP stack is a local fork of sipgo v1.4.0 (`server/third_party/sipgo/`), patched for GB28181.

### One live-play flow

1. The user picks a device or channel in the console; the backend checks permission and creates a playback session.
2. The Go signaling layer sends a SIP INVITE, parses the returned SDP, and picks an available ZLMediaKit node (round-robin / weighted / least-load).
3. The device pushes RTP/PS to ZLMediaKit, which reports stream state back via Hook and API.
4. The platform returns a playable URL and session state; EasyPlayer.js plays it in the browser.
5. On failure, SIP session, device state, media registration, stream probe, and node state are checked layer by layer.

## Simulators & ecosystem

| Project | Role | When to use it |
| --- | --- | --- |
| **UVP-GB28181** (this repo) | GB upstream platform (server) | You need a platform to access, manage, and distribute video |
| [UVP GB28181 Sim](https://github.com/Frank-Coding97/uvp-gb28181-sim) | Phone simulator (Android / iOS) | Only a phone at hand, or on site — run one registration → live → playback chain first |
| [UVP GB28181 Sim Desktop](https://github.com/Frank-Coding97/uvp-gb28181-sim-desktop) | Desktop simulator + large-scale stress tool | Long sessions in the office / equipment room, protocol details, platform capacity testing |
| [uvp-gb28181-openapi](https://github.com/Frank-Coding97/uvp-gb28181-openapi) | OpenAPI kit (Java / Python / Go SDKs) | Third-party systems integrating with the platform |

All three share the same GB/T 28181 protocol semantics and can register with each other; the simulators also register with third-party platforms such as WVP-Pro, EasyGBS, and LiveGBS.

## Deployment & limits (stated up front)

- **Wide port range**: Linux defaults to 51000–51064 (65 ports) — shift the whole range, never a single port; open the whole range in the firewall.
- **Docker must use host networking** (see Quick start, step 1).
- **First start** takes about 1 minute to build the database, then forces a password change and a guide page for SIP config; key SIP items live in the `gb_sip_config` table, not in a config file.
- **Plain HTTP by default**, first visit `http://<host-IP>:51000`; HTTPS is enabled manually after login (self-signed certificate included).
- **Windows package**: extraction directory must not contain Chinese characters or spaces; Windows ports are 15500–15564, different from Linux.
- **Databases are not fully equivalent**: online upgrade does not currently run backup or online upgrade for SQL Server; the three databases are not presented as fully equal.
- **Source-run bar**: Go 1.25 + Node 18.12 + pnpm 8.7; the backend does not serve the SPA, so development runs ports 8280 and 5177 together; to "just try it", use the green package.

## FAQ

**Device won't register / stay offline.** Check that the SIP server address and port are reachable from the device and that domain and auth credentials match the platform. For cross-NAT deployment, use the device access address generated at first start rather than a hand-typed LAN IP.

**Signaling succeeded, no picture.** Check the "device ↔ media node" leg: the media address in the SDP must be reachable from the device (bridge-mode containers put a container-internal address there); confirm the RTP port range is open in the firewall and ZLM has received and registered the stream. The probe and SIP session tracing show exactly which layer stops.

**Port conflict / need to change ports.** Green package: edit the port entries in `config/config.env`; container edition: `install.sh --port-base` shifts the whole range. Don't change a single port.

**Switching database type.** Set `gormv2.usedbtype` in `server/config/config.yml` and build the database from the matching baseline SQL in `server/resource/database/`.

**Front-end change not showing.** Before replacing production front-end artifacts, empty the nginx site directory first; overlaying leaves old hashed files behind and the page keeps loading old code.

## Versions & releases

- The single source of version truth is `VERSION` at the repo root; front-end and back-end versions must match it. Current **v1.1.33** (2026-12-01).
- Release notes live in `docs/releases/v<version>.md`; the release scripts write them verbatim into Gitee / GitHub Releases and the website upgrade log.
- 25 release notes exist; v1.1.1–v1.1.4 and v1.1.8–v1.1.11 are missing — the version history has gaps, and unrecoverable gaps are noted as such.
- Releases are driven by `scripts/publish-release.mjs` and `scripts/publish-upgrade-release.mjs`; the repo keeps Gitee and GitHub in sync, and every release is tagged (`vX.Y.Z`) with a CHANGELOG.

## Development & quality

```bash
scripts/quality-gate.sh          # fast: gofmt / go vet / golangci-lint / ESLint / Vitest / Prettier / Stylelint
scripts/quality-gate.sh --full   # full: adds vue-tsc type checking and full go test
```

- Back-end ~277,146 lines of Go (excluding tests), front-end 277 `.vue` files; **1,431 `*_test.go`** files, 378 `*.test.ts` files.
- Front-end tests: `cd web && pnpm test:unit`; back-end tests: `cd server && go test ./...` (use `-p 1` for tests touching real Redis).
- Husky hooks guard format and commit-message style; front-end style conventions are in `CLAUDE.md` — reuse the existing `uvp-*` global classes for new pages.

## Questions & feedback

Bugs, feature requests, and platform-compatibility reports are welcome as [Issues](https://gitee.com/Frank-Coding97/uvp-gb28181/issues) (also [GitHub Issues](https://github.com/Frank-Coding97/uvp-gb28181/issues)). Paste SIP message fragments, platform type, and reproduction steps — it makes triage much faster, and public discussion stays searchable for the next person. Target first response: < 24 hours.

## About the author

The author has worked in video access for many years as a front-line full-stack developer, and has taken part in building and operating video systems totaling over 80,000 devices — across LAN, public, private, NAT, cross-segment, and complex firewall environments — watching GB/T 28181 go from standard to wide deployment. That background is the reason this project exists, not a product performance metric: every performance claim in this README is backed by code, screenshots, or docs.

The project started from a concrete on-site pain: the hard part is rarely writing the feature, but reconstructing, across thousands of devices and messy networks, what happened during one registration, one live play, or one dropout. UVP-GB28181 was designed from day one around observability and traceability: it tells operators not just "it failed", but "which step failed, on what evidence, and what to check next".

## Contact

Add me on WeChat (ID: MTudou123) — scan the card:

<img src="docs/contact/wechat-card.jpg" alt="WeChat card" width="240">

For technical issues, please open an Issue first so the discussion stays searchable.

### Support

If this project helps you, consider a tip — any amount is welcome:

<img src="docs/contact/wechat-pay.jpg" alt="WeChat Pay" width="240">
<img src="docs/contact/alipay-pay.jpg" alt="Alipay" width="240">

## Acknowledgements

- **[GinFast](https://github.com/tiger1103/gfast) / [ginfast-ui](https://github.com/qxkjsoft/ginfast-ui)**: back-end skeleton and front-end engineering base (users, roles, menus, departments, dictionaries, API permissions, JWT, Casbin, code generator, Swagger, Vue 3 + Vite + Arco Design).
- **[ZLMediaKit](https://github.com/ZLMediaKit/ZLMediaKit)**: core media capability (ingest, distribution, recording, transcoding, WebRTC playback, Hook callbacks, media-node management).
- **[EasyPlayer.js](https://github.com/EasyDarwin/EasyPlayer.js)**: browser playback for live and recorded video.

Names, trademarks, and copyrights of the above projects belong to their owners; follow their licenses when using them.

## License

UVP-GB28181 is open source under the [MIT License](LICENSE). Individuals and companies may use, modify, distribute, or use it in commercial projects under the license terms, keeping the original copyright and license notices. Third-party components follow their own licenses; see [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).

<details>
<summary>Legal notice & disclaimer</summary>

> This project is a **technical tool**, not a usage authorization or a compliance endorsement. Anyone using it for illegal activity bears the legal consequences themselves.

1. **Lawful use is the user's duty.** Follow the laws and regulations of your jurisdiction, including network and data security, personal-information protection, and industry rules on video-data retention and cross-border transfer. For deployments involving public places, workplaces, or other people's rights, complete your own compliance assessment, filing, and notification duties.
2. **No use that infringes others' rights.** Never use this project for unauthorized device access, data acquisition, or privacy infringement.
3. **Provided "as is", no warranty.** Under the MIT license the project is provided "AS IS" without any express or implied warranty; the author is not liable for device damage, data loss, business interruption, missing recordings, or any indirect loss from using or being unable to use it.
4. **Security and operations are the deployer's responsibility.** Default passwords, exposed ports, public reachability, certificates, and permission assignments must be hardened by the deploying party.
5. **Third-party components follow their own terms.** ZLMediaKit, EasyPlayer.js, GinFast, and others are governed by their own projects.
6. **Report problems.** If you believe this project infringes rights or is being misused, tell the author via Issues; it will be assessed promptly.

Continued use means you have read and agreed to this notice.
</details>

---

<p align="center">
  <a href="https://github.com/Frank-Coding97/uvp-gb28181/stargazers"><img src="https://api.star-history.com/svg?repos=Frank-Coding97/uvp-gb28181&type=Date" alt="Star History" width="600"></a>
</p>

<p align="center">
  <sub>If it helps, please Star it. Users in China: clone from the <a href="https://gitee.com/Frank-Coding/uvp-gb28181">Gitee mirror</a> for faster access; Chinese version: <a href="README.md">README.md</a>.</sub>
</p>
