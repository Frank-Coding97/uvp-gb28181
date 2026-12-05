// 绿色包「安装目录名」契约（老板 2026-12-01 定）。
//
// 背景：以前压缩包名和包内顶层目录共用同一个 PKG_STEM（产品-系统-架构-版本），
// 于是客户解压出来的目录叫 uvp-gb28181-linux-amd64-1.2.1。在线升级只替换目录里的
// 内容，目录名不会跟着变 —— 升级到 1.3.2 之后，目录还写着 1.2.1，现场必然误判版本。
//
// 现在的契约：
//   ① 压缩包文件名**带版本**（发布页、升级通道靠它区分版本，不能去掉）；
//   ② 包内顶层目录**固定不带版本、不带系统架构**，两平台都叫 uvp-gb28181；
//   ③ 「当前是哪一版」只能从 version.json 读，所以 status 必须把它打出来。
//
// 这三条任意一条被改回旧写法，现场就会重新出现「目录名冒充版本号」。
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const linuxBuild = readFileSync(new URL('../deploy/standalone/build-standalone.sh', import.meta.url), 'utf8');
const windowsBuild = readFileSync(new URL('../deploy/standalone-windows/build-standalone.ps1', import.meta.url), 'utf8');
const linuxCtl = readFileSync(new URL('../deploy/standalone/uvp-gb28181-ctl.sh', import.meta.url), 'utf8');
const windowsCtl = readFileSync(new URL('../deploy/standalone-windows/uvp-gb28181-ctl.ps1', import.meta.url), 'utf8');
const linuxReadme = readFileSync(new URL('../deploy/standalone/README.md', import.meta.url), 'utf8');
const windowsReadme = readFileSync(new URL('../deploy/standalone-windows/README.md', import.meta.url), 'utf8');

function assignments(source) {
  const map = new Map();
  for (const line of source.split('\n')) {
    // shell 与 PowerShell 赋值一起收：`KEY=值` / `$Key = 值`，统一按不带 $ 的名字存。
    const match = /^\s*\$?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.+?)\s*$/.exec(line);
    if (match) map.set(match[1], match[2]);
  }
  return map;
}

test('Linux 包内顶层目录固定为 uvp-gb28181，压缩包名仍带版本', () => {
  const vars = assignments(linuxBuild);
  assert.equal(vars.get('PKG_ROOT'), '"uvp-gb28181"', '包内根目录必须是固定名');
  assert.match(vars.get('PKG_STEM') ?? '', /uvp-gb28181-\$\{PKG_OS\}-\$\{PKG_ARCH\}-\$\{VERSION\}/, '压缩包名必须继续带系统/架构/版本');
  assert.equal(vars.get('PKG'), '"$STAGE/${PKG_ROOT}"', '打包用的目录必须取 PKG_ROOT');
  // tar 必须把 PKG_ROOT 作为归档根目录，否则解压后又是一层带版本的目录。
  const tarLines = linuxBuild.split('\n').filter((line) => line.includes('-czf "${ARCHIVE}"'));
  assert.ok(tarLines.length >= 2, '应能找到 GNU/bsdtar 两条归档命令');
  for (const line of tarLines) {
    assert.match(line, /-C "\$\{STAGE\}" "\$\{PKG_ROOT\}"/, `归档根目录写错了：${line.trim()}`);
  }
});

test('Windows 包内顶层目录固定为 uvp-gb28181，压缩包名仍带版本', () => {
  const vars = assignments(windowsBuild);
  assert.equal(vars.get('PkgRoot'), "'uvp-gb28181'", '包内根目录必须是固定名');
  assert.match(vars.get('PkgStem') ?? '', /uvp-gb28181-windows-amd64-\$Version/, '压缩包名必须继续带版本');
  assert.match(vars.get('Pkg') ?? '', /\$Stage \$PkgRoot/, '装配目录必须取 $PkgRoot');
});

test('两平台 status 都显示实际版本，不靠目录名判断', () => {
  const linuxStatus = linuxCtl.slice(linuxCtl.indexOf('  status)'));
  assert.match(linuxStatus.slice(0, 2000), /version\.json/, 'Linux status 必须读 version.json');
  assert.match(linuxStatus.slice(0, 2000), /log "版本:/, 'Linux status 必须打出「版本:」一行');

  const windowsStatus = windowsCtl.slice(windowsCtl.indexOf('function Invoke-Status'));
  assert.match(windowsStatus.slice(0, 1200), /Get-Version/, 'Windows status 必须读 version.json');
  assert.match(windowsStatus.slice(0, 1200), /版本/, 'Windows status 必须打出「版本」一行');
});

test('安装说明写明目录名不带版本号', () => {
  assert.match(linuxReadme, /cd uvp-gb28181\s/, '启动命令应直接 cd 固定目录，不再用 uvp-gb28181-* 通配');
  assert.match(linuxReadme, /目录名不带版本号/);
  assert.match(windowsReadme, /uvp-gb28181.*目录名/, 'Windows 说明要交代固定目录名');
  assert.match(windowsReadme, /解压出来的是\*\*固定叫/, 'Windows 说明要明确解压目录固定');
});
