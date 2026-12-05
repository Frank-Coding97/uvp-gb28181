#!/usr/bin/env bash
# 打 UVP-GB28181 容器版**离线交付包**
#
# 用法：
#   deploy/compose/build-images.sh --version 1.1.4 --save /tmp/uvp-images
#   deploy/compose/package-offline.sh --version 1.1.4 --images /tmp/uvp-images
#
# 产物：release-output/uvp-gb28181-docker-<os>-<arch>-<版本>.tar.gz（附 .sha256）
#
# 包结构（客户解压后直接跑 ./install.sh）：
#   install.sh                      安装入口
#   compose.yml / .env.example      编排模板与参数样例
#   images/*.tar                    docker save 出来的镜像归档（离线模式的全部来源）
#   tools/make-config.py            配置生成器（与绿色包同一个，避免两边分叉）
#   config/config.example.yml       配置源
#   docker/                         四个 Dockerfile 与入口脚本（客户要自建镜像时用）
#
# ⛔ 这个包**不含 Docker 本身**：客户机必须预装 Docker 20.10+ / Compose v2
#    （这是容器版与绿色包最大的区别 —— 绿色包是零预装）。
set -Eeuo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$REPO_ROOT"

DEPLOY_DIR="$REPO_ROOT/deploy/compose"
STANDALONE_DIR="$REPO_ROOT/deploy/standalone"
OUT_DIR="$REPO_ROOT/release-output"
ARCH="${UVP_PKG_ARCH:-amd64}"
VERSION="${UVP_VERSION:-}"
IMAGES_DIR="${UVP_IMAGES_DIR:-}"

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --arch) ARCH="$2"; shift 2 ;;
    --images) IMAGES_DIR="$2"; shift 2 ;;
    --out) OUT_DIR="$2"; shift 2 ;;
    *) printf '未知参数: %s\n' "$1" >&2; exit 2 ;;
  esac
done

fail() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
log()  { printf '[package] %s\n' "$*"; }

if [ -z "$VERSION" ]; then
  VERSION="$(grep -m1 '"version"' "$REPO_ROOT/server/version.json" | cut -d'"' -f4 || true)"
fi
[ -n "$VERSION" ] || fail "拿不到版本号：显式传 --version"

if [ -z "$IMAGES_DIR" ]; then
  IMAGES_DIR="$OUT_DIR/docker-context/$ARCH"
fi
IMAGE_ARCHIVE="$(ls "$IMAGES_DIR"/uvp-gb28181-docker-images-${ARCH}-${VERSION}.tar 2>/dev/null | head -1 || true)"
[ -n "$IMAGE_ARCHIVE" ] || fail "找不到镜像归档：$IMAGES_DIR/uvp-gb28181-docker-images-${ARCH}-${VERSION}.tar
  先跑：deploy/compose/build-images.sh --version $VERSION --arch $ARCH --save $IMAGES_DIR"

PKG_STEM="uvp-gb28181-docker-linux-${ARCH}-${VERSION}"
STAGE="$(mktemp -d "${TMPDIR:-/tmp}/uvp-docker-pkg.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT
PKG="$STAGE/$PKG_STEM"

log "组装离线包 $PKG_STEM"
mkdir -p "$PKG"/{images,tools,config,docker}

cp "$DEPLOY_DIR/install.sh"        "$PKG/install.sh"
cp "$DEPLOY_DIR/compose.yml"       "$PKG/compose.yml"
cp "$DEPLOY_DIR/.env.example"      "$PKG/.env.example"
# ⛔⛔ .env.example 的 UVP_VERSION 只是仓库里的占位符，必须改写成**本包真实版本**。
#    漏了这一步的后果：1.1.19 的包里写的还是 1.1.4，客户按样例建 .env 就去拉
#    不存在的旧镜像，报 `manifest unknown` / `pull access denied`，
#    而且镜像 `uvp-gb28181-backend:1.1.4` 若恰好在本机存在，会静默起成旧版。
#    ⛔ 用 awk 重写而不是 `sed -i`：BSD sed 的 -i 必须带后缀参数，跨平台会炸。
awk -v v="$VERSION" '/^UVP_VERSION=/ { print "UVP_VERSION=" v; next } { print }' \
  "$PKG/.env.example" > "$PKG/.env.example.tmp"
mv "$PKG/.env.example.tmp" "$PKG/.env.example"
cp "$STANDALONE_DIR/make-config.py" "$PKG/tools/make-config.py"
cp "$REPO_ROOT/server/config/config.example.yml" "$PKG/config/config.example.yml"
cp "$DEPLOY_DIR/docker"/*.Dockerfile "$DEPLOY_DIR/docker"/*.sh "$PKG/docker/"
cp "$DEPLOY_DIR/nginx/nginx.conf.template" "$PKG/docker/nginx.conf.template"
# ⛔ 包内留档的 version.json 必须与镜像里那份**同一份**（带 build_id）。
#   源码根目录那份只有 name+version，拷它会让"现场版本清单"与
#   "二进制真实身份"对不上，排查升级问题时看到的 build_id 是空的。
if [ -f "$REPO_ROOT/server/bin/version.json" ]; then
  cp "$REPO_ROOT/server/bin/version.json" "$PKG/version.json"
else
  cp "$REPO_ROOT/server/version.json" "$PKG/version.json"
fi

# ⛔⛔ 升级助手（uvp-updater）必须进包，且**不放镜像里**：
#   页面内升级要把容器 stop/recreate，干这件事的进程不能活在被停的容器里，
#   所以它由 install.sh 装到宿主机 $ROOT/updater/ 并注册成 systemd 服务。
#   缺它 ⇒「服务升级」页只会说"升级助手未运行"，任何升级都点不动。
#   这也是四件补齐工作里的第一件（原先容器版根本没这个二进制）。
[ -x "$REPO_ROOT/server/bin/uvp-updater" ] \
  || fail "缺少升级助手二进制：server/bin/uvp-updater
  先跑：deploy/compose/build-images.sh --version $VERSION --arch $ARCH（它会一并编译 updater）"
mkdir -p "$PKG/updater"
cp "$REPO_ROOT/server/bin/uvp-updater" "$PKG/updater/uvp-updater"
# 注册脚本：装服务、写 registration、校验 gate 权限，install.sh 启动前调用它。
cp "$DEPLOY_DIR/uvp-compose-upgrade-install.sh" "$PKG/tools/uvp-compose-upgrade-install.sh"

# ⛔⛔ SQLite 建库脚本必须进包，且路径与绿色包**完全一致**（resource/baseline/baseline.sql）：
#   install.sh 靠它在首次安装时建库，缺了直接 fail「找不到 baseline.sql」。
#   这条曾经漏过 —— 包能打出来、能解压、能生成配置，一路走到建库才炸，
#   而报错只提"找不到"，看不出是打包脚本根本没拷。
mkdir -p "$PKG/resource/baseline"
cp "$REPO_ROOT/server/resource/database/sqlitebaseline/baseline.sql" "$PKG/resource/baseline/baseline.sql"

# 镜像身份：升级时要用它比对 config id（离线 load 后没有 RepoDigest 可比对）
# ⛔⛔ 这个文件由 build-images.sh 写到 **--out**（默认 release-output/docker-context），
#   不一定在 --images 里。原来只认 --images，找不到就**静默跳过** ——
#   包能打出来、能装能跑，只有真做一次容器升级时才会因为"拿不到 config id"被拒。
#   1.1.32 就这么漏了一版。现在两处都找，找不到直接 fail，别再退化成"可选"。
IDENTITY=""
for candidate in \
  "$IMAGES_DIR/image-identity.json" \
  "${UVP_IMAGE_OUT:-$REPO_ROOT/release-output/docker-context}/$ARCH/image-identity.json"; do
  if [ -f "$candidate" ]; then IDENTITY="$candidate"; break; fi
done
[ -n "$IDENTITY" ] || fail "找不到镜像身份摘要 image-identity.json
  找过：$IMAGES_DIR/ 与 ${UVP_IMAGE_OUT:-$REPO_ROOT/release-output/docker-context}/$ARCH/
  先跑：deploy/compose/build-images.sh --version $VERSION --arch $ARCH --save $IMAGES_DIR"
# ⛔ 还要核对里面记的架构/版本，否则会把另一个架构的身份贴进本包
#   （两个架构共用同一个 --out 目录，后跑的那次会覆盖前一次，静默串味）。
# ⛔ 用 python3 而不是 node：本脚本本来就依赖 python3（下面建库、生成配置都在用），
#   而构建机上 node 常常不在默认 PATH 里（1.1.32 在 dev-220 上就踩到 command not found）。
python3 - "$IDENTITY" "$ARCH" "$VERSION" <<'IDENTITY_PY' || fail "镜像身份摘要与本次打包含义不一致：$IDENTITY"
import json, sys
path, arch, version = sys.argv[1], sys.argv[2], sys.argv[3]
with open(path, encoding="utf-8") as fh:
    data = json.load(fh)
if data.get("arch") != arch:
    sys.exit(f"镜像身份架构不符：文件里是 {data.get('arch')}，本包是 {arch}")
if data.get("version") != version:
    sys.exit(f"镜像身份版本不符：文件里是 {data.get('version')}，本包是 {version}")
IDENTITY_PY

cp "$IDENTITY" "$PKG/image-identity.json"

log "  复制镜像归档 $(du -h "$IMAGE_ARCHIVE" | cut -f1)"
cp "$IMAGE_ARCHIVE" "$PKG/images/"

chmod 0755 "$PKG/install.sh"
chmod 0755 "$PKG/updater/uvp-updater" "$PKG/tools/uvp-compose-upgrade-install.sh"
chmod 0755 "$PKG"/tools/make-config.py
chmod 0644 "$PKG"/compose.yml "$PKG"/.env.example "$PKG"/config/config.example.yml
chmod 0755 "$PKG"/docker/*.sh

# 自检：包内样例的版本必须与包名一致（否则回到"样例写死旧版本"的老坑）
grep -qx "UVP_VERSION=${VERSION}" "$PKG/.env.example" \
  || fail "包内 .env.example 的 UVP_VERSION 不是 ${VERSION}（上面那步 awk 注入没生效）"

# ⛔ 包内不能有软链接与绝对路径条目：解压到客户机上时它们会指向不存在的东西，
#    而安装脚本是按"包内自包含"来写的。
if find "$PKG" -type l | grep -q .; then
  fail "包内出现软链接（离线包必须自包含）：$(find "$PKG" -type l | head -5)"
fi

mkdir -p "$OUT_DIR"
ARCHIVE="$OUT_DIR/${PKG_STEM}.tar.gz"
log "打包 $ARCHIVE"
# ⛔ macOS 自带的是 bsdtar，默认会把每个文件的 `com.apple.provenance` 等 xattr
#   写成 LIBARCHIVE 扩展头；Linux 的 GNU tar 解包时会对每个条目刷一行
#      `tar: Ignoring unknown extended header keyword 'LIBARCHIVE.xattr...'`
#    客户看到一屏警告会以为包坏了。两个平台产物要一致必须**同时**给两个开关：
#    ⛔ --no-mac-metadata 只管 AppleDouble（`._*` 与 mac_metadata pax 属性），
#       管不到 xattr —— `LIBARCHIVE.xattr.*` 必须靠 --no-xattrs 才不写。
#       只加前者时包里仍有 26 条 provenance 扩展头，Linux 解包照样刷屏（实测）。
TAR_FLAGS=()
if tar --version 2>/dev/null | grep -qi bsdtar; then
  TAR_FLAGS+=(--no-mac-metadata --no-xattrs)
fi
# ⚠️ 必须写成 ${TAR_FLAGS[@]+"${TAR_FLAGS[@]}"}：macOS 自带 bash 3.2 在 set -u 下
#   展开空数组会直接 "unbound variable" 退出。
tar ${TAR_FLAGS[@]+"${TAR_FLAGS[@]}"} -czf "$ARCHIVE" -C "$STAGE" "$PKG_STEM"
( cd "$OUT_DIR" && sha256sum "$(basename "$ARCHIVE")" > "$(basename "$ARCHIVE").sha256" )

log "完成："
log "  $(du -h "$ARCHIVE" | cut -f1)  $ARCHIVE"
log "  $(cat "$ARCHIVE.sha256")"
