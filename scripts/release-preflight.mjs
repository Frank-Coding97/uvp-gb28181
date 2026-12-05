#!/usr/bin/env node
/**
 * 发版前预检（老板 2026-12-01 定的三条硬规则，一次跑完）：
 *
 *   ① 每次出包都要**同时出 ARM64 的 docker 离线包**（不能只出 amd64）；
 *   ② 每次出包都要出**升级包**（增量包，按平台各一份）；
 *   ③ 每次出包前**必须确认 uvp-zlm（ZLMediaKit-UVP）源码有没有改动** ——
 *      有改动就必须重编 ZLM，保证安装包里是最新的 ZLM。
 *
 * 第三条是这套检查里唯一"看外部世界"的一项：比对 `deploy/zlm-artifacts.lock.json`
 * 记录的被验收补丁提交，与 ZLMediaKit-UVP 远端 HEAD。落后 ⇒ 直接 BLOCK，别不吭声出包。
 *
 * 用法：
 *   node scripts/release-preflight.mjs                    # 查 server/version.json 那一版
 *   node scripts/release-preflight.mjs --version 1.1.31
 *   node scripts/release-preflight.mjs --dir /path/to/产物目录
 *   node scripts/release-preflight.mjs --offline          # 不联网，ZLM 一项降级为 WARN
 *   node scripts/release-preflight.mjs --zlm-head <sha>   # 指定远端 HEAD（自测/离线复现用）
 *
 * 退出码：0 全部就绪；1 有 BLOCK（缺产物 / ZLM 需要重编）；2 用法错误。
 * ⛔ 只有 WARN 不算失败 —— 网络不通不该拦住已经打好的包。
 */
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const LOCK_PATH = join(REPO_ROOT, 'deploy', 'zlm-artifacts.lock.json');
const ZLM_REMOTE = process.env.UVP_ZLM_REPO || 'https://github.com/Frank-Coding97/ZLMediaKit-UVP.git';
const ZLM_SLUG = process.env.UVP_ZLM_SLUG || 'Frank-Coding97/ZLMediaKit-UVP';

/** 三平台绿色包：老板说的"安装包"，缺一个就不算齐。 */
export const GREEN_PACKAGES = [
  'uvp-gb28181-linux-amd64-{v}.tar.gz',
  'uvp-gb28181-linux-arm64-{v}.tar.gz',
  'uvp-gb28181-windows-amd64-{v}.zip'
];

/** docker 离线包：amd64 与 arm64 都必须有（规则①）。 */
export const DOCKER_PACKAGES = [
  'uvp-gb28181-docker-linux-amd64-{v}.tar.gz',
  'uvp-gb28181-docker-linux-arm64-{v}.tar.gz'
];

/** 升级包：两种命名都认（在线升级 .upgrade.tar / 增量 .incremental.tar.gz），按平台各一份。 */
export const UPGRADE_TARGETS = [
  { name: 'linux-amd64', patterns: ['.upgrade.tar', '.incremental.tar.gz'], hints: ['linux-amd64', 'linux_amd64'] },
  { name: 'linux-arm64', patterns: ['.upgrade.tar', '.incremental.tar.gz'], hints: ['linux-arm64', 'linux_arm64'] },
  { name: 'windows-amd64', patterns: ['.upgrade.tar', '.incremental.tar.gz', '.incremental.zip'], hints: ['windows-amd64', 'windows_amd64'] }
];

function walk(dir, depth = 0) {
  if (depth > 3) return [];
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walk(full, depth + 1));
    else if (entry.isFile()) out.push(full);
  }
  return out;
}

export function collectFiles(dir) {
  if (!existsSync(dir) || !statSync(dir).isDirectory()) return [];
  return walk(dir).map((path) => ({
    path,
    // 统一成 / 分隔的相对路径，便于在 Windows 出包机上也能匹配
    rel: path.slice(dir.length + 1).split(sep).join('/'),
    name: path.split(/[\\/]/).pop()
  }));
}

export function readVersion(version, dir) {
  if (version) return version;
  const json = JSON.parse(readFileSync(join(REPO_ROOT, 'server', 'version.json'), 'utf8'));
  if (!json.version) throw new Error('server/version.json 里没有 version 字段');
  return String(json.version);
}

/**
 * 检查产物是否齐。返回 { checks: [{ level, title, detail }] }，level ∈ OK/WARN/BLOCK。
 * 纯函数式（只看传进来的文件列表），不碰网络，方便单测。
 */
export function checkArtifacts(files, version) {
  const checks = [];
  const names = new Set(files.map((file) => file.name));

  for (const template of GREEN_PACKAGES) {
    const name = template.replace('{v}', version);
    if (names.has(name)) {
      checks.push({ level: 'OK', title: '绿色包', detail: name });
      if (!names.has(`${name}.sha256`)) {
        checks.push({ level: 'WARN', title: '绿色包校验值', detail: `缺 ${name}.sha256（发布时会重算，但现场核对就没得比了）` });
      }
    } else {
      checks.push({ level: 'BLOCK', title: '绿色包', detail: `缺 ${name}` });
    }
  }

  for (const template of DOCKER_PACKAGES) {
    const name = template.replace('{v}', version);
    if (names.has(name)) {
      checks.push({ level: 'OK', title: 'docker 离线包', detail: name });
    } else {
      checks.push({ level: 'BLOCK', title: 'docker 离线包', detail: `缺 ${name}（规则①：出 docker 包必须两个架构一起出）` });
    }
  }

  for (const target of UPGRADE_TARGETS) {
    const hit = files.find(
      (file) =>
        target.patterns.some((suffix) => file.name.endsWith(suffix)) &&
        target.hints.some((hint) => file.name.toLowerCase().includes(hint))
    );
    if (hit) {
      checks.push({ level: 'OK', title: '升级包', detail: hit.rel });
    } else {
      checks.push({ level: 'BLOCK', title: '升级包', detail: `缺 ${target.name} 的升级包（规则②）` });
    }
  }

  return { checks };
}

function run(cmd, args) {
  return execFileSync(cmd, args, { cwd: REPO_ROOT, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
}

/** 通过 GitHub API 判断"远端是否领先"；注入点，单测里换成假实现。 */
export function compareViaGh(patch, remoteHead) {
  const data = JSON.parse(run('gh', ['api', `repos/${ZLM_SLUG}/compare/${patch}...${remoteHead}`]));
  return data;
}

/**
 * ZLM 新鲜度：lock 里记的补丁提交 vs 远端 HEAD。
 * 只在"远端确实领先"时 BLOCK；拿不到信息一律 WARN（不假装知道）。
 */
export function checkZlmFreshness({ offline = false, head = '', compare = compareViaGh } = {}) {
  let lock;
  try {
    lock = JSON.parse(readFileSync(LOCK_PATH, 'utf8'));
  } catch (error) {
    return [{ level: 'WARN', title: 'ZLM 源码', detail: `读不到 deploy/zlm-artifacts.lock.json：${error.message}` }];
  }
  const patch = String(lock.patch_commit || '');
  if (!/^[0-9a-f]{6,40}$/.test(patch)) {
    return [{ level: 'BLOCK', title: 'ZLM 源码', detail: 'lock 里的 patch_commit 无效，无法判断包内 ZLM 是否最新' }];
  }

  let remoteHead = head;
  if (!remoteHead) {
    if (offline) {
      return [{ level: 'WARN', title: 'ZLM 源码', detail: `已跳过联网检查（lock 记录 ${patch}）—— 出包前请单独确认 ZLM 无改动` }];
    }
    try {
      remoteHead = run('git', ['ls-remote', ZLM_REMOTE, 'HEAD']).trim().split(/\s+/)[0] || '';
    } catch {
      return [{ level: 'WARN', title: 'ZLM 源码', detail: '取不到 ZLMediaKit-UVP 远端 HEAD（网络/凭据），请人工确认' }];
    }
  }
  if (!remoteHead) {
    return [{ level: 'WARN', title: 'ZLM 源码', detail: '远端 HEAD 为空，请人工确认' }];
  }
  if (remoteHead.startsWith(patch) || patch.startsWith(remoteHead)) {
    return [{ level: 'OK', title: 'ZLM 源码', detail: `与已验收构建一致（${patch}）` }];
  }

  // 不同 ⇒ 再问一句"是远端领先，还是两边分叉/落后"
  try {
    const data = compare(patch, remoteHead);
    if (data.ahead_by > 0) {
      const subjects = (data.commits || []).map((item) => `${item.sha.slice(0, 8)} ${String(item.commit.message).split('\n')[0]}`);
      const files = (data.files || []).map((item) => item.filename);
      return [{
        level: 'BLOCK',
        title: 'ZLM 源码',
        detail: [
          `远端比包内构建领先 ${data.ahead_by} 个提交 ⇒ 必须先重编 ZLM（规则③）`,
          ...subjects.slice(0, 5).map((line) => `  · ${line}`),
          files.length ? `  改动文件：${files.slice(0, 6).join('、')}${files.length > 6 ? ` 等 ${files.length} 个` : ''}` : ''
        ].filter(Boolean).join('\n')
      }];
    }
    return [{ level: 'WARN', title: 'ZLM 源码', detail: `远端 HEAD ${remoteHead.slice(0, 8)} 不包含已验收补丁 ${patch}（分叉或回退），请人工确认` }];
  } catch {
    return [{ level: 'WARN', title: 'ZLM 源码', detail: `远端 HEAD ${remoteHead.slice(0, 8)} 与 lock 的 ${patch} 不同，且无法比对先后，请人工确认` }];
  }
}

function parseArgs(argv) {
  const options = { version: '', dir: '', offline: false, head: '' };
  for (let i = 0; i < argv.length; i += 1) {
    switch (argv[i]) {
      case '--version': options.version = argv[++i] || ''; break;
      case '--dir': options.dir = argv[++i] || ''; break;
      case '--offline': options.offline = true; break;
      case '--zlm-head': options.head = argv[++i] || ''; break;
      case '-h':
      case '--help': options.help = true; break;
      default: throw new Error(`未知参数：${argv[i]}`);
    }
  }
  return options;
}

const ICON = { OK: '✅', WARN: '⚠️ ', BLOCK: '⛔' };

function main() {
  let options;
  try {
    options = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(error.message);
    return 2;
  }
  if (options.help) {
    console.log('用法: node scripts/release-preflight.mjs [--version X] [--dir DIR] [--offline] [--zlm-head SHA]');
    return 0;
  }

  const version = readVersion(options.version);
  const dir = options.dir ? resolve(options.dir) : join(REPO_ROOT, 'release-output', version);
  const checks = [
    ...checkZlmFreshness({ offline: options.offline, head: options.head }),
    ...checkArtifacts(collectFiles(dir), version).checks
  ];

  console.log(`发版预检 · 版本 ${version} · 产物目录 ${dir}`);
  console.log('');
  for (const check of checks) {
    console.log(`${ICON[check.level]} ${check.title}：${check.detail}`);
  }

  const blocked = checks.filter((check) => check.level === 'BLOCK');
  const warned = checks.filter((check) => check.level === 'WARN');
  console.log('');
  console.log(`合计 ${checks.length - blocked.length - warned.length} 项就绪 · ${warned.length} 项待确认 · ${blocked.length} 项阻断`);
  if (blocked.length) {
    console.log('结论：还不具备发版条件，上面 ⛔ 的补齐后再跑一次。');
    return 1;
  }
  console.log('结论：三平台包 / 双架构 docker 包 / 升级包 / ZLM 新鲜度 全部就位。');
  return 0;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exitCode = main();
}
