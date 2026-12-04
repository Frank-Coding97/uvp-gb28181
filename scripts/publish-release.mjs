#!/usr/bin/env node
// 发布 UVP-GB28181 独立部署包：上传 GitHub 与 Gitee Release，并回写官网下载中心数据。
//
// 用法：
//   node scripts/publish-release.mjs --version 1.1.4
//   node scripts/publish-release.mjs --version 1.1.4 --dry-run
//   node scripts/publish-release.mjs --version 1.1.4 --only gitee --skip-site
//
// 需要的环境变量（--dry-run 时不需要）：
//   GITHUB_TOKEN   GitHub 个人访问令牌，需要 repo 写权限
//   GITEE_TOKEN    Gitee 私人令牌，需要仓库写权限
// 也可以写进 ~/.workbuddy/uvp-release.env（`export GITHUB_TOKEN=...` 格式），
// 脚本会自动加载；环境变量优先，命令行里不要出现令牌。

import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync, statSync, existsSync, rmSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import os from 'node:os';
import path from 'node:path';

const REPO_ROOT = path.resolve(import.meta.dirname, '..');
const OUTPUT_DIR = path.join(REPO_ROOT, 'release-output');
const CREDENTIAL_FILE = path.join(os.homedir(), '.workbuddy', 'uvp-release.env');

function loadCredentials() {
  if (!existsSync(CREDENTIAL_FILE)) return;
  const text = readFileSync(CREDENTIAL_FILE, 'utf8');
  for (const line of text.split('\n')) {
    const match = line.match(/^\s*(?:export\s+)?([A-Z_][A-Z0-9_]*)\s*=\s*(.*?)\s*$/);
    if (!match) continue;
    const [, key, rawValue] = match;
    if (process.env[key]) continue; // 环境变量优先
    process.env[key] = rawValue.replace(/^['"]|['"]$/g, '');
  }
}

const PLATFORMS = [
  { key: 'linux-amd64', channel: 'Linux amd64 独立部署包', platform: 'Linux amd64', ext: 'tar.gz' },
  { key: 'linux-arm64', channel: 'Linux arm64 独立部署包', platform: 'Linux arm64', ext: 'tar.gz' },
  { key: 'windows-amd64', channel: 'Windows amd64 独立部署包', platform: 'Windows amd64', ext: 'zip' },
];

const DEFAULT_SITE_REPO = '/Users/menglulu/code/uvp/uvplatform-website';

// 官网自托管的大件：容器版部署包与离线升级包不进 GitHub/Gitee Release（会被附件配额和单档上限卡住），
// 而是直接放到官网服务器的 shared 目录，由 nginx 的 alias 对外提供：
//   /downloads/packages/  →  <站点根>/shared/packages/
//   /upgrades/downloads/  →  <站点根>/shared/upgrades/
// 历史上这两个入口全靠手工摆文件 + 手工加数据，所以 1.1.22 之后就断了（docker 停在 1.1.21、
// 升级包停在 1.1.15、增量包停在 1.1.24）。这里固化成发布流程的一步，缺件默认中止。
const HOSTED_EXTRAS = [
  // ⛔ platform 必须带 `· Docker` 后缀：官网数据校验要求「同一 platform 在同一 kind 下只能有一个渠道名」，
  //    容器版若也叫 `Linux amd64`，会和独立部署包撞车被判成数据错误（1.1.15/1.1.19/1.1.21 都是带后缀的）。
  { key: 'docker-linux-amd64', channel: 'Linux amd64 容器版部署包', platform: 'Linux amd64 · Docker', subdir: 'packages', urlPath: '/downloads/packages', filename: (v) => `uvp-gb28181-docker-linux-amd64-${v}.tar.gz` },
  { key: 'docker-linux-arm64', channel: 'Linux arm64 容器版部署包', platform: 'Linux arm64 · Docker', subdir: 'packages', urlPath: '/downloads/packages', filename: (v) => `uvp-gb28181-docker-linux-arm64-${v}.tar.gz` },
  // ⛔ 离线升级包必须标 kind=upgrade 且带 minVersion（下载页据此显示「≥ x 可直接升」）；
  //    不标 kind 会被当成安装包，校验证书直接判「filename 不是安装包格式」。
  { key: 'upgrade-linux-amd64', channel: 'Linux amd64 离线升级包', platform: 'Linux amd64', kind: 'upgrade', subdir: 'upgrades', urlPath: '/upgrades/downloads', filename: (v) => `uvp-${v}-linux-amd64.upgrade.tar` },
  { key: 'upgrade-linux-arm64', channel: 'Linux arm64 离线升级包', platform: 'Linux arm64', kind: 'upgrade', subdir: 'upgrades', urlPath: '/upgrades/downloads', filename: (v) => `uvp-${v}-linux-arm64.upgrade.tar` },
  { key: 'upgrade-windows-amd64', channel: 'Windows amd64 离线升级包', platform: 'Windows amd64', kind: 'upgrade', subdir: 'upgrades', urlPath: '/upgrades/downloads', filename: (v) => `uvp-${v}-windows-amd64.upgrade.tar` },
  // 容器版自己的升级包是**另一种产物**（package-upgrade.sh 出的，包内是 compose.yml + 四个镜像归档），
  // 与上面三平台 standalone 的 .upgrade.tar 不是一回事，平台名必须带 `· Docker` 才能和容器版安装包归到一起。
  // ⚠️ 它的 minVersion 会算出 1.1.21：容器版只在 1.1.15/1.1.19/1.1.20/1.1.21 发布过，
  //    官网校验要求 minVersion 那一版真的有同平台安装包，写更新的版本会被判数据错误。
  { key: 'compose-upgrade-linux-amd64', channel: 'Linux amd64 容器版离线升级包', platform: 'Linux amd64 · Docker', kind: 'upgrade', subdir: 'upgrades', urlPath: '/upgrades/downloads', filename: (v) => `uvp-${v}-linux-amd64-compose.upgrade.tar` },
  { key: 'compose-upgrade-linux-arm64', channel: 'Linux arm64 容器版离线升级包', platform: 'Linux arm64 · Docker', kind: 'upgrade', subdir: 'upgrades', urlPath: '/upgrades/downloads', filename: (v) => `uvp-${v}-linux-arm64-compose.upgrade.tar` },
];

// 官网服务器（uvplatform.com 就托管在这台）上的站点根。大件上传走原生 scp：
// ssh 技能封装在本机链路会把几十 MB 的文件传一半就返回成功（实测 143MB 只落地 14MB），
// 原生 scp 同样链路约 2MB/s，稳定可用。
const SITE_SERVER = process.env.UVP_SITE_SERVER || 'ubuntu@62.234.152.39';
const SITE_SSH_KEY = process.env.UVP_SITE_SSH_KEY || path.join(os.homedir(), '.ssh', 'id_ed25519_home_relay');
const SITE_ROOT = process.env.UVP_SITE_ROOT || '/srv/uvplatform-site';
const SITE_PUBLIC_BASE = process.env.UVP_SITE_PUBLIC_BASE || 'https://uvplatform.com';

// Gitee 仓库的「附件」总配额只有 1 GB，而一个版本三平台包 ≈263 MB ⇒ 攒到第四个版本
// 就再也传不上去了（2026-12-04 实测：983.3 MB 直接用满，1.1.34 的 amd64 被 400 拒绝）。
// 所以上传前先按版本号从新到旧保留最近 N 个版本，更早的附件删掉腾位置。
// 官网「历史版本」里指向 Gitee 的旧链接会失效 ⇒ 回写官网数据时旧版本统一留 GitHub 直链。
const GITEE_KEEP_DEFAULT = Number.parseInt(process.env.UVP_GITEE_KEEP || '3', 10) || 3;

function parseArgs(argv) {
  const args = { version: '', notes: '', siteRepo: DEFAULT_SITE_REPO, dryRun: false, only: '', host: 'gitee', skipSite: false, force: false, skipHosted: false, giteeKeep: GITEE_KEEP_DEFAULT };
  for (let i = 0; i < argv.length; i += 1) {
    const value = argv[i + 1];
    switch (argv[i]) {
      case '--version': args.version = value; i += 1; break;
      case '--force': args.force = true; break;
      case '--notes': args.notes = value; i += 1; break;
      case '--site-repo': args.siteRepo = value; i += 1; break;
      case '--dry-run': args.dryRun = true; break;
      case '--skip-site': args.skipSite = true; break;
      case '--skip-hosted': args.skipHosted = true; break;
      case '--only': args.only = value; i += 1; break;
      case '--host': args.host = value; i += 1; break;
      case '--gitee-keep': args.giteeKeep = Number.parseInt(value, 10); i += 1; break;
      case '--help': printHelp(); process.exit(0); break;
      default: break;
    }
  }
  return args;
}

function printHelp() {
  console.log(`发布 UVP-GB28181 独立部署包

  node scripts/publish-release.mjs --version <版本号> [选项]

选项：
  --version <版本号>   要发布的版本，默认读取仓库根目录 VERSION 文件
  --notes <文件路径>   升版说明，默认 docs/releases/v<版本号>.md
  --site-repo <路径>   官网仓库路径，用于回写 data/releases.json
  --host <gitee|github> 官网下载按钮使用哪个站点的直链，默认 gitee
  --only <gitee|github> 只发布到指定站点
  --skip-site          跳过回写官网数据
  --skip-hosted        跳过容器版部署包与离线升级包（默认必发，缺件会中止）
  --force              已存在同名附件也重新上传
  --gitee-keep <数量>  Gitee 上保留最近几个版本的附件，默认 ${GITEE_KEEP_DEFAULT}（配额只有 1 GB）
  --dry-run            只演练，不上传也不写文件

中断后可直接重跑：同名同体积的附件会自动跳过，不会重复传。

容器版部署包（docker）与三平台离线升级包不进 Release，直接放到官网服务器
（默认 ubuntu@62.234.152.39:<站点根>/shared/{packages,upgrades}），
并写进官网下载中心；这两类缺任何一个都会中止发布。
`);
}

function readVersion() {
  const versionFile = path.join(REPO_ROOT, 'VERSION');
  if (!existsSync(versionFile)) throw new Error('找不到 VERSION 文件，请用 --version 指定版本号');
  return readFileSync(versionFile, 'utf8').trim();
}

function resolveRemote(remoteName) {
  try {
    const url = execFileSync('git', ['-C', REPO_ROOT, 'remote', 'get-url', remoteName], { encoding: 'utf8' }).trim();
    const match = url.match(/[:/]([^/:]+)\/([^/]+?)(?:\.git)?$/);
    if (match) return { owner: match[1], repo: match[2] };
  } catch {
    /* 远端不存在时走默认值 */
  }
  return null;
}

function sha256Of(file) {
  const hash = createHash('sha256');
  hash.update(readFileSync(file));
  return hash.digest('hex');
}

function today() {
  const now = new Date();
  const pad = (n) => String(n).padStart(2, '0');
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

async function githubRequest(token, method, url, { json, binary, contentType } = {}) {
  const headers = {
    Authorization: `Bearer ${token}`,
    Accept: 'application/vnd.github+json',
    'X-GitHub-Api-Version': '2022-11-28',
  };
  let body;
  if (binary) {
    headers['Content-Type'] = contentType || 'application/octet-stream';
    body = binary;
  } else if (json) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(json);
  }
  const res = await fetch(url, { method, headers, body });
  if (!res.ok) {
    const detail = await res.text();
    throw new Error(`GitHub ${method} ${url} 失败（${res.status}）：${detail.slice(0, 400)}`);
  }
  return res.status === 204 ? null : res.json();
}

// 大附件（几十 MB）用 fetch 上传在本机会中途断连，改用 curl 走 multipart / binary 直传。
function curlRequest({ args, label, retries = 3 }) {
  let lastError;
  for (let attempt = 1; attempt <= retries; attempt += 1) {
    const headerFile = path.join(os.tmpdir(), `uvp-upload-header-${process.pid}-${Date.now()}.txt`);
    const bodyFile = path.join(os.tmpdir(), `uvp-upload-body-${process.pid}-${Date.now()}.json`);
    try {
      execFileSync('curl', ['-sS', '-D', headerFile, '-o', bodyFile, ...args], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
      const head = readFileSync(headerFile, 'utf8');
      const codes = head.match(/HTTP\/[\d.]+ (\d{3})/g) || [];
      const status = Number((codes[codes.length - 1] || '').split(' ')[1] || 0);
      const body = readFileSync(bodyFile, 'utf8');
      if (status >= 200 && status < 300) return body ? JSON.parse(body) : null;
      lastError = new Error(`${label} 失败（HTTP ${status}）：${body.slice(0, 300)}`);
    } catch (error) {
      lastError = new Error(`${label} 失败：${error.message.slice(0, 300)}`);
    } finally {
      for (const file of [headerFile, bodyFile]) { try { rmSync(file, { force: true }); } catch { /* 忽略清理失败 */ } }
    }
    if (attempt < retries) {
      console.log(`  第 ${attempt} 次上传失败，2 秒后重试：${lastError.message.slice(0, 120)}`);
      execFileSync('sleep', ['2']);
    }
  }
  throw lastError;
}

function uploadToGithub({ token, owner, repo, releaseId, asset }) {
  return curlRequest({
    label: `GitHub 上传 ${asset.filename}`,
    args: [
      '-X', 'POST',
      '-H', `Authorization: Bearer ${token}`,
      '-H', 'Accept: application/vnd.github+json',
      '-H', `Content-Type: ${asset.filename.endsWith('.zip') ? 'application/zip' : 'application/gzip'}`,
      '--data-binary', `@${asset.path}`,
      `https://uploads.github.com/repos/${owner}/${repo}/releases/${releaseId}/assets?name=${encodeURIComponent(asset.filename)}`,
    ],
  });
}

function uploadToGitee({ token, owner, repo, releaseId, asset }) {
  return curlRequest({
    label: `Gitee 上传 ${asset.filename}`,
    args: [
      '-X', 'POST',
      '-F', `access_token=${token}`,
      '-F', `file=@${asset.path}`,
      `https://gitee.com/api/v5/repos/${owner}/${repo}/releases/${releaseId}/attach_files`,
    ],
  });
}

async function giteeRequest(url, { json, form, method } = {}) {
  const options = { method: method || (form || json ? 'POST' : 'GET') };
  if (json) {
    options.headers = { 'Content-Type': 'application/json;charset=UTF-8' };
    options.body = JSON.stringify(json);
  } else if (form) {
    options.body = form;
  }
  const res = await fetch(url, options);
  if (!res.ok) {
    const detail = await res.text();
    throw new Error(`Gitee ${options.method} ${url} 失败（${res.status}）：${detail.slice(0, 400)}`);
  }
  return res.json();
}

// DELETE 可能返回 204 空体，不能直接 res.json()
async function giteeDelete(url) {
  const res = await fetch(url, { method: 'DELETE' });
  if (!res.ok) {
    const detail = await res.text();
    throw new Error(`Gitee DELETE 失败（${res.status}）：${detail.slice(0, 300)}`);
  }
  return null;
}

function compareVersionDesc(left, right) {
  const a = left.split('.').map((part) => Number.parseInt(part, 10) || 0);
  const b = right.split('.').map((part) => Number.parseInt(part, 10) || 0);
  for (let i = 0; i < Math.max(a.length, b.length); i += 1) {
    const diff = (a[i] || 0) - (b[i] || 0);
    if (diff) return -diff;
  }
  return 0;
}

// 按版本号从新到旧只留 keep 个版本，其余版本的附件逐个删掉。
// 只删附件（attach_files），Release 正文与 Gitee 自动生成的源码包不动。
async function pruneGiteeAttachments({ token, base, keep, dryRun }) {
  if (!token) {
    console.log('  配额清理：没有 Gitee 令牌，跳过');
    return [];
  }
  if (!Number.isInteger(keep) || keep < 1) {
    console.log(`  配额清理：保留份数 ${keep} 非法，跳过清理`);
    return [];
  }
  const releases = [];
  for (let page = 1; page <= 5; page += 1) {
    const list = await giteeRequest(`${base}/releases?access_token=${token}&per_page=100&page=${page}`).catch(() => null);
    if (!Array.isArray(list) || !list.length) break;
    releases.push(...list);
    if (list.length < 100) break;
  }
  const versioned = releases
    .filter((item) => /^v\d+\.\d+\.\d+$/.test(item.tag_name || ''))
    .sort((left, right) => compareVersionDesc(left.tag_name.slice(1), right.tag_name.slice(1)));
  const keepers = versioned.slice(0, keep).map((item) => item.tag_name);
  const stale = versioned.slice(keep);
  if (!stale.length) {
    console.log(`  配额清理：只有 ${versioned.length} 个版本，无需清理（保留 ${keepers.join(' / ')}）`);
    return [];
  }
  console.log(`  配额清理：保留最近 ${keep} 个版本（${keepers.join(' / ')}），清理 ${stale.map((item) => item.tag_name).join(' / ')}`);
  let freed = 0;
  const pruned = [];
  for (const release of stale) {
    const files = await giteeRequest(`${base}/releases/${release.id}/attach_files?access_token=${token}`).catch(() => []);
    if (!Array.isArray(files) || !files.length) continue;
    for (const file of files) {
      if (dryRun) {
        console.log(`  演练：删除 ${release.tag_name} 的 ${file.name}（${((Number(file.size) || 0) / 1048576).toFixed(1)} MB）`);
        continue;
      }
      await giteeDelete(`${base}/releases/${release.id}/attach_files/${file.id}?access_token=${token}`);
      freed += Number(file.size) || 0;
    }
    if (!dryRun) {
      console.log(`  已删除 ${release.tag_name} 的 ${files.length} 个附件`);
      pruned.push(release.tag_name.replace(/^v/, ''));
    }
  }
  if (!dryRun && freed) console.log(`  共释放 ${(freed / 1048576).toFixed(1)} MB 配额`);
  return pruned;
}

async function publishToGithub({ token, owner, repo, tag, notes, assets, dryRun, force }) {
  const base = `https://api.github.com/repos/${owner}/${repo}`;
  console.log(`\n[GitHub] ${owner}/${repo} ${tag}`);
  if (dryRun) {
    for (const asset of assets) console.log(`  演练：上传 ${asset.filename}（${asset.sizeMB}）`);
    return { url: `https://github.com/${owner}/${repo}/releases/tag/${tag}`, assetUrls: {} };
  }

  let release;
  try {
    release = await githubRequest(token, 'GET', `${base}/releases/tags/${tag}`);
    console.log(`  已存在 Release #${release.id}，更新说明并复用`);
    await githubRequest(token, 'PATCH', `${base}/releases/${release.id}`, { json: { body: notes } });
  } catch {
    release = await githubRequest(token, 'POST', `${base}/releases`, {
      json: { tag_name: tag, name: tag, body: notes, draft: false, prerelease: false },
    });
    console.log(`  已创建 Release #${release.id}`);
  }

  const existing = new Map((release.assets || []).map((item) => [item.name, item]));
  const assetUrls = {};
  for (const asset of assets) {
    const already = existing.get(asset.filename);
    if (already && already.size === asset.bytes && !force) {
      console.log(`  已存在同名同体积资产，跳过 ${asset.filename}`);
      assetUrls[asset.filename] = `https://github.com/${owner}/${repo}/releases/download/${tag}/${asset.filename}`;
      continue;
    }
    if (already) {
      await githubRequest(token, 'DELETE', `${base}/releases/assets/${already.id}`);
      console.log(`  已删除旧资产 ${asset.filename}`);
    }
    await uploadToGithub({ token, owner, repo, releaseId: release.id, asset });
    assetUrls[asset.filename] = `https://github.com/${owner}/${repo}/releases/download/${tag}/${asset.filename}`;
    console.log(`  已上传 ${asset.filename}（${asset.sizeMB}）`);
  }
  return { url: release.html_url, assetUrls };
}

async function publishToGitee({ token, owner, repo, tag, notes, assets, dryRun, force, keep }) {
  const base = `https://gitee.com/api/v5/repos/${owner}/${repo}`;
  console.log(`\n[Gitee] ${owner}/${repo} ${tag}`);
  if (dryRun) {
    for (const asset of assets) console.log(`  演练：上传 ${asset.filename}（${asset.sizeMB}）`);
    const sizeMB = assets.reduce((sum, asset) => sum + asset.bytes, 0) / 1048576;
    console.log(`  演练：本次共 ${sizeMB.toFixed(1)} MB，Gitee 附件配额 1024 MB`);
    await pruneGiteeAttachments({ token, base, keep, dryRun });
    return { url: `https://gitee.com/${owner}/${repo}/releases/tag/${tag}`, assetUrls: {}, prunedVersions: [] };
  }

  let release;
  try {
    release = await giteeRequest(`${base}/releases/tags/${tag}?access_token=${token}`);
    console.log(`  已存在 Release #${release.id}，复用`);
  } catch {
    // Gitee 建 Release 必须显式指定 target_commitish，缺失会报 400
    let branch = 'master';
    try {
      const repo = await giteeRequest(`${base}?access_token=${token}`);
      if (repo.default_branch) branch = repo.default_branch;
    } catch { /* 拿不到就用默认分支名兜底 */ }
    release = await giteeRequest(`${base}/releases`, {
      json: { access_token: token, tag_name: tag, name: tag, body: notes, target_commitish: branch },
    });
    console.log(`  已创建 Release #${release.id}（基于 ${branch}）`);
  }

  // 复用已有 Release 时，顺带把正文同步成最新的升版说明
  await giteeRequest(`${base}/releases/${release.id}`, {
    method: 'PATCH',
    json: { access_token: token, name: tag, body: notes },
  }).catch(() => { /* 正文更新失败不阻断附件上传 */ });

  // 先腾配额再传：Gitee 附件总量 1 GB，历史版本不清就走不动
  const prunedVersions = await pruneGiteeAttachments({ token, base, keep, dryRun });

  // ⛔⛔ releases/tags 返回的 assets 只有 name 与下载地址，**没有 size** ⇒
  //   `Number(already.size) === asset.bytes` 恒为 false，重跑一次就把同名附件再传一份，
  //   两份合计直接吃掉 Gitee 的 1GB 附件配额（2026-10-27 实测：1.1.14 的 amd64/arm64
  //   各存了两份，windows 因此永远传不上去）。附件明细必须走 attach_files 接口。
  const files = await giteeRequest(`${base}/releases/${release.id}/attach_files?access_token=${token}`).catch(() => null);
  const detail = await giteeRequest(`${base}/releases/tags/${tag}?access_token=${token}`).catch(() => null);
  const listed = Array.isArray(files) ? files : (detail && Array.isArray(detail.assets) ? detail.assets : []);
  const existing = new Map(listed.map((item) => [item.name, item]));
  const assetUrls = {};
  for (const asset of assets) {
    const already = existing.get(asset.filename);
    if (already && Number(already.size) === asset.bytes && !force) {
      console.log(`  已存在同名同体积附件，跳过 ${asset.filename}`);
      assetUrls[asset.filename] = `https://gitee.com/${owner}/${repo}/releases/download/${tag}/${asset.filename}`;
      continue;
    }
    await uploadToGitee({ token, owner, repo, releaseId: release.id, asset });
    assetUrls[asset.filename] = `https://gitee.com/${owner}/${repo}/releases/download/${tag}/${asset.filename}`;
    console.log(`  已上传 ${asset.filename}（${asset.sizeMB}）`);
  }
  return { url: release.html_url || `https://gitee.com/${owner}/${repo}/releases/tag/${tag}`, assetUrls, prunedVersions };
}

// 容器版部署包与离线升级包：不进 Release，直接摆到官网服务器的 shared 目录。
// 缺件即中止 —— 这两类历史上全靠人手记着做，断过 10 个版本没人发现，所以这里不给「悄悄跳过」的口子。
function resolveHostedTargets(version) {
  const found = [];
  const missing = [];
  for (const extra of HOSTED_EXTRAS) {
    const filename = extra.filename(version);
    const candidates = [path.join(OUTPUT_DIR, filename), path.join(OUTPUT_DIR, version, filename)];
    const filePath = candidates.find((item) => existsSync(item));
    if (!filePath) { missing.push(filename); continue; }
    const bytes = statSync(filePath).size;
    const sha256 = sha256Of(filePath);
    const sidecar = [`${filePath}.sha256`, path.join(path.dirname(filePath), `${filename}.sha256`)]
      .find((item) => existsSync(item));
    if (sidecar) {
      const recorded = readFileSync(sidecar, 'utf8').trim().split(/\s+/)[0];
      if (recorded.toLowerCase() !== sha256) {
        throw new Error(`${filename} 的 .sha256 记录为 ${recorded}，实测为 ${sha256}，不一致，已中止。`);
      }
    }
    found.push({
      ...extra,
      filename,
      path: filePath,
      bytes,
      sha256,
      sizeMB: `${(bytes / 1024 / 1024).toFixed(1)} MB`,
      url: `${SITE_PUBLIC_BASE}${extra.urlPath}/${filename}`,
    });
  }
  if (missing.length) {
    throw new Error(`缺少官网自托管产物（容器版 / 离线升级包）：\n  ${missing.join('\n  ')}\n`
      + `按发布规矩，每次出包都要带双架构容器版与三平台离线升级包；确实不发的版本请显式加 --skip-hosted。`);
  }
  return found;
}

function sshExec(remoteCommand) {
  return execFileSync('ssh', [
    '-o', 'StrictHostKeyChecking=no',
    '-o', 'ConnectTimeout=20',
    '-o', 'BatchMode=yes',
    '-i', SITE_SSH_KEY,
    SITE_SERVER,
    remoteCommand,
  ], { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024 });
}

// 传输走原生 scp（约 2MB/s）。ssh 技能的封装在同一条链路上会把大文件传一半就返回成功。
function scpToSite(localPath, remotePath) {
  execFileSync('scp', [
    '-q',
    '-o', 'StrictHostKeyChecking=no',
    '-o', 'ConnectTimeout=20',
    '-o', 'BatchMode=yes',
    '-i', SITE_SSH_KEY,
    localPath,
    `${SITE_SERVER}:${remotePath}`,
  ], { stdio: 'inherit' });
}

function remoteSha256(remotePath) {
  const out = sshExec(`sudo -n sha256sum '${remotePath}' 2>/dev/null | cut -d' ' -f1 || true`).trim();
  return out.split('\n')[0] || '';
}

function verifyPublishedUrl(url, expectedBytes) {
  const out = sshExec(`curl -sI --max-time 60 '${url}' | tr -d '\\r' | awk 'NR==1{print $2} tolower($1)=="content-length:"{print $2}'`);
  const lines = out.split('\n').map((line) => line.trim()).filter(Boolean);
  const status = lines[0] || '';
  const length = lines[lines.length - 1] || '';
  if (status !== '200') throw new Error(`发布后直链不可用（HTTP ${status}）：${url}`);
  if (Number(length) !== expectedBytes) {
    throw new Error(`发布后直链字节数不符（服务器 ${length}，本地 ${expectedBytes}）：${url}`);
  }
}

function publishHostedExtras({ targets, dryRun }) {
  console.log(`\n[官网自托管] ${SITE_SERVER}:${SITE_ROOT}/shared/`);
  for (const target of targets) {
    const remoteDir = `${SITE_ROOT}/shared/${target.subdir}`;
    const remoteFinal = `${remoteDir}/${target.filename}`;
    const remoteTmp = `/tmp/uvp-release-hosted-${target.filename}`;
    if (dryRun) {
      console.log(`  演练：上传 ${target.filename}（${target.sizeMB}）→ ${remoteDir}`);
      console.log(`  演练：写官网 ${target.channel} ${target.url}`);
      continue;
    }
    if (remoteSha256(remoteFinal) === target.sha256) {
      console.log(`  服务器已有同摘要文件，跳过 ${target.filename}`);
      verifyPublishedUrl(target.url, target.bytes);
      continue;
    }
    console.log(`  上传 ${target.filename}（${target.sizeMB}）…`);
    const started = Date.now();
    scpToSite(target.path, remoteTmp);
    sshExec(`sudo -n install -m 0644 -o root -g root '${remoteTmp}' '${remoteFinal}' && rm -f '${remoteTmp}'`);
    const uploaded = remoteSha256(remoteFinal);
    if (uploaded !== target.sha256) {
      throw new Error(`${target.filename} 上传后摘要不符（服务器 ${uploaded || '读不到'}，本地 ${target.sha256}）`);
    }
    verifyPublishedUrl(target.url, target.bytes);
    console.log(`  完成 ${target.filename}（${Math.round((Date.now() - started) / 1000)}s，直链 200）`);
  }
}

function updateSiteData({ siteRepo, version, host, targets, urls, hosted, noteBullets, dryRun, repointVersions = [], githubRepo = null }) {
  const dataFile = path.join(siteRepo, 'data/releases.json');
  if (!existsSync(dataFile)) throw new Error(`官网数据文件不存在：${dataFile}`);
  const releases = JSON.parse(readFileSync(dataFile, 'utf8'));
  const releasedOn = today();

  for (const platform of PLATFORMS) {
    const target = targets.find((item) => item.key === platform.key);
    if (!target) continue;
    const url = urls[platform.key];
    const entry = {
      productId: 'uvp-gb28181',
      status: 'available',
      channel: platform.channel,
      platform: platform.platform,
      version,
      releasedOn,
      filename: target.filename,
      bytes: target.bytes,
      sha256: target.sha256,
    };
    if (noteBullets.length) entry.notes = noteBullets; // 官网下载页「更新」区用的就是这份
    if (url) entry.url = url;
    const index = releases.findIndex((item) => item.productId === entry.productId && item.channel === entry.channel && item.version === entry.version);
    if (index >= 0) releases[index] = { ...releases[index], ...entry };
    else releases.push(entry);
  }

  // 容器版部署包与离线升级包：URL 指向官网自己的静态目录，不依赖任何 Release
  // 离线升级包要声明「≥ 哪个版本可直接导入」（下载页据此显示）。自动取该平台上一个发布过的
  // 安装包版本：只承诺紧邻的那一版，不替没验证过的更老版本背书，也省得每次手填。
  const previousInstallFor = (platform) => {
    const candidates = releases
      .filter((row) => row.productId === 'uvp-gb28181'
        && (row.kind || 'install') === 'install'
        && row.status === 'available'
        && row.platform === platform
        && row.version && row.version !== version)
      .map((row) => row.version);
    const unique = [...new Set(candidates)];
    unique.sort((left, right) => {
      const a = left.split('.').map((n) => Number.parseInt(n, 10) || 0);
      const b = right.split('.').map((n) => Number.parseInt(n, 10) || 0);
      for (let i = 0; i < Math.max(a.length, b.length); i += 1) {
        const diff = (b[i] || 0) - (a[i] || 0);
        if (diff) return diff;
      }
      return 0;
    });
    return unique[0] || version;
  };

  for (const item of hosted || []) {
    const entry = {
      productId: 'uvp-gb28181',
      status: 'available',
      channel: item.channel,
      platform: item.platform,
      version,
      releasedOn,
      filename: item.filename,
      bytes: item.bytes,
      sha256: item.sha256,
      url: item.url,
    };
    if (item.kind) entry.kind = item.kind;
    if (item.kind === 'upgrade') entry.minVersion = previousInstallFor(item.platform);
    if (noteBullets.length) entry.notes = noteBullets;
    const index = releases.findIndex((row) => row.productId === entry.productId && row.channel === entry.channel && row.version === entry.version);
    if (index >= 0) releases[index] = { ...releases[index], ...entry };
    else releases.push(entry);
  }

  // Gitee 附件被配额清理掉的旧版本，官网里的直链要改指 GitHub，
  // 否则「历史版本」下拉里的按钮会 404（GitHub 那边的附件是全量保留的）。
  if (repointVersions.length && githubRepo) {
    let moved = 0;
    for (const row of releases) {
      if (typeof row.url === 'string' && repointVersions.includes(row.version) && row.url.includes('gitee.com/')) {
        const file = row.url.split('/').pop();
        row.url = `https://github.com/${githubRepo.owner}/${githubRepo.repo}/releases/download/v${row.version}/${file}`;
        moved += 1;
      }
    }
    if (moved) console.log(`  历史版本改指 GitHub：${repointVersions.join(' / ')} 共 ${moved} 条`);
  }

  console.log(`\n[官网] ${dataFile}`);
  if (dryRun) {
    for (const platform of PLATFORMS) {
      const target = targets.find((item) => item.key === platform.key);
      if (target) console.log(`  演练：写入 ${platform.channel} ${version} ${target.sha256.slice(0, 12)}…`);
    }
    for (const item of hosted || []) console.log(`  演练：写入 ${item.channel} ${version} ${item.sha256.slice(0, 12)}…`);
    return;
  }
  writeFileSync(dataFile, `${JSON.stringify(releases, null, 2)}\n`);
  console.log(`  已写入 ${PLATFORMS.length} 个通道 + ${(hosted || []).length} 个自托管大件的 ${version} 数据，旧版本保留为历史版本`);
  console.log(`  下载直链使用：${host}（容器版与离线升级包固定走 ${SITE_PUBLIC_BASE}）`);
}

async function main() {
  loadCredentials();
  const args = parseArgs(process.argv.slice(2));
  const version = args.version || readVersion();
  const tag = version.startsWith('v') ? version : `v${version}`;
  const plainVersion = version.startsWith('v') ? version.slice(1) : version;
  const notesFile = args.notes || path.join(REPO_ROOT, 'docs', 'releases', `${tag}.md`);

  console.log(`版本号：${plainVersion}（tag ${tag}）`);

  if (!existsSync(notesFile)) {
    throw new Error(`找不到升版说明：${notesFile}\n请先按 docs/releases/README.md 的约定写好升版说明。`);
  }
  const notes = readFileSync(notesFile, 'utf8').trim();
  console.log(`升版说明：${path.relative(REPO_ROOT, notesFile)}（${notes.length} 字）`);

  const targets = [];
  for (const platform of PLATFORMS) {
    const filename = `uvp-gb28181-${platform.key}-${plainVersion}.${platform.ext}`;
    // 产物可能在 release-output/ 根目录，也可能在 release-output/<版本>/ 子目录下
    const candidates = [path.join(OUTPUT_DIR, filename), path.join(OUTPUT_DIR, plainVersion, filename)];
    const filePath = candidates.find((item) => existsSync(item));
    if (!filePath) {
      throw new Error(`缺少产物：${filename}\n已查找：\n  ${candidates.join('\n  ')}\n请先构建 ${platform.channel}，再执行发布。`);
    }
    const bytes = statSync(filePath).size;
    const sha256 = sha256Of(filePath);
    const sidecar = [path.join(OUTPUT_DIR, `${filename}.sha256`), path.join(OUTPUT_DIR, plainVersion, `${filename}.sha256`)].find((item) => existsSync(item));
    if (sidecar) {
      const recorded = readFileSync(sidecar, 'utf8').trim().split(/\s+/)[0];
      if (recorded.toLowerCase() !== sha256) {
        throw new Error(`${filename} 的 .sha256 文件记录为 ${recorded}，实测为 ${sha256}，不一致，已中止。`);
      }
    }
    targets.push({ ...platform, filename, path: filePath, bytes, sha256, sizeMB: `${(bytes / 1024 / 1024).toFixed(1)} MB` });
    console.log(`产物就绪：${filename} ${(bytes / 1024 / 1024).toFixed(1)} MB ${sha256.slice(0, 12)}…`);
  }

  const githubRepo = resolveRemote('origin') || { owner: 'Frank-Coding97', repo: 'uvp-gb28181' };
  const giteeRepo = resolveRemote('gitee') || { owner: 'Frank-Coding', repo: 'uvp-gb28181' };
  const wantGithub = args.only !== 'gitee';
  const wantGitee = args.only !== 'github';

  const githubToken = process.env.GITHUB_TOKEN || '';
  const giteeToken = process.env.GITEE_TOKEN || '';
  if (!args.dryRun) {
    const hint = `\n可写入 ${CREDENTIAL_FILE}（权限 600），或直接用环境变量传入。`;
    if (wantGithub && !githubToken) throw new Error(`缺少 GitHub 令牌 GITHUB_TOKEN。${hint}`);
    if (wantGitee && !giteeToken) throw new Error(`缺少 Gitee 令牌 GITEE_TOKEN。${hint}`);
  }

  const assetTargets = targets.map((item) => ({ ...item }));

  // 先摆大件再发 Release：大件最慢也最容易失败，失败时不要留下「Release 有了、官网却没入口」的半成品
  const hostedTargets = args.skipHosted ? [] : resolveHostedTargets(plainVersion);
  if (hostedTargets.length) {
    for (const item of hostedTargets) console.log(`自托管产物就绪：${item.filename} ${item.sizeMB} ${item.sha256.slice(0, 12)}…`);
    publishHostedExtras({ targets: hostedTargets, dryRun: args.dryRun });
  }

  let githubResult = { assetUrls: {} };
  let giteeResult = { assetUrls: {} };
  if (wantGithub) {
    githubResult = await publishToGithub({ token: githubToken, owner: githubRepo.owner, repo: githubRepo.repo, tag, notes, assets: assetTargets, dryRun: args.dryRun, force: args.force });
  }
  if (wantGitee) {
    giteeResult = await publishToGitee({ token: giteeToken, owner: giteeRepo.owner, repo: giteeRepo.repo, tag, notes, assets: assetTargets, dryRun: args.dryRun, force: args.force, keep: args.giteeKeep });
  }

  if (!args.skipSite) {
    const source = args.host === 'github' ? githubResult.assetUrls : giteeResult.assetUrls;
    const urls = {};
    for (const target of targets) {
      urls[target.key] = source[target.filename]
        || (args.host === 'github'
          ? `https://github.com/${githubRepo.owner}/${githubRepo.repo}/releases/download/${tag}/${target.filename}`
          : `https://gitee.com/${giteeRepo.owner}/${giteeRepo.repo}/releases/download/${tag}/${target.filename}`);
    }
    updateSiteData({
      siteRepo: args.siteRepo,
      version: plainVersion,
      host: args.host,
      targets,
      urls,
      hosted: hostedTargets,
      noteBullets: notes.split('\n').map((line) => line.trim()).filter((line) => line.startsWith('- ')).map((line) => line.slice(2).trim()),
      repointVersions: giteeResult.prunedVersions || [],
      githubRepo,
      dryRun: args.dryRun,
    });
  }

  console.log(`\n${args.dryRun ? '演练完成，未做任何改动。' : '发布完成。'}`);
  if (!args.dryRun) {
    if (wantGithub) console.log(`GitHub：${githubResult.url}`);
    if (wantGitee) console.log(`Gitee：${giteeResult.url}`);
  }
}

main().catch((error) => {
  console.error(`\n发布中止：${error.message}`);
  process.exit(1);
});
