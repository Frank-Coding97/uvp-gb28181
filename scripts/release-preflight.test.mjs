// 发版预检的三条硬规则（老板 2026-12-01 定）：
//   ① 出 docker 包必须同时出 arm64；② 每次出包都要出升级包；
//   ③ 出包前确认 ZLM 源码没改动，有改动先重编。
// 这些检查的价值全在"缺了就拦"，所以这里逐条造缺失场景，确认真的会 BLOCK。
import assert from 'node:assert/strict';
import test from 'node:test';

import {
  checkArtifacts,
  checkZlmFreshness,
  collectFiles
} from './release-preflight.mjs';

const VERSION = '9.9.9';

const complete = [
  `uvp-gb28181-linux-amd64-${VERSION}.tar.gz`,
  `uvp-gb28181-linux-amd64-${VERSION}.tar.gz.sha256`,
  `uvp-gb28181-linux-arm64-${VERSION}.tar.gz`,
  `uvp-gb28181-linux-arm64-${VERSION}.tar.gz.sha256`,
  `uvp-gb28181-windows-amd64-${VERSION}.zip`,
  `uvp-gb28181-windows-amd64-${VERSION}.zip.sha256`,
  `uvp-gb28181-docker-linux-amd64-${VERSION}.tar.gz`,
  `uvp-gb28181-docker-linux-arm64-${VERSION}.tar.gz`,
  `uvp-${VERSION}-linux-amd64.upgrade.tar`,
  `uvp-${VERSION}-linux-arm64.upgrade.tar`,
  `uvp-${VERSION}-windows-amd64.upgrade.tar`
];

const asFiles = (names) => names.map((name) => ({ name, rel: name, path: `/tmp/${name}` }));
const levels = (checks) => checks.map((check) => `${check.level}:${check.title}`);

test('产物齐全时一条都不报错', () => {
  const { checks } = checkArtifacts(asFiles(complete), VERSION);
  assert.deepEqual(checks.filter((check) => check.level !== 'OK'), []);
});

test('规则①：docker 只出了 amd64、漏了 arm64 必须 BLOCK', () => {
  const files = complete.filter((name) => !name.includes('docker-linux-arm64'));
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.match(blocked[0].detail, /docker-linux-arm64/);
});

test('规则②：缺任一平台的升级包都要 BLOCK', () => {
  const files = complete.filter((name) => !name.includes('windows-amd64.upgrade'));
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.match(blocked[0].detail, /windows-amd64/);
});

test('增量包命名（.incremental.tar.gz）也认，不必强求 .upgrade.tar', () => {
  const files = complete
    .filter((name) => !name.endsWith('.upgrade.tar'))
    .concat([
      `uvp-1.1.30-to-${VERSION}-linux-amd64.incremental.tar.gz`,
      `uvp-1.1.30-to-${VERSION}-linux-arm64.incremental.tar.gz`,
      `uvp-1.1.30-to-${VERSION}-windows-amd64.incremental.zip`
    ]);
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  assert.equal(checks.filter((check) => check.level === 'BLOCK').length, 0);
});

test('三平台绿色包缺一个也不放过', () => {
  const files = complete.filter((name) => !name.includes('linux-arm64-9.9.9.tar.gz'));
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  assert.ok(checks.some((check) => check.level === 'BLOCK' && /linux-arm64/.test(check.detail)));
});

test('规则③：远端 HEAD 与已验收补丁一致才 OK', () => {
  const checks = checkZlmFreshness({ head: '69795fdd0000000000000000000000000000000' });
  assert.equal(checks[0].level, 'OK');
});

test('规则③：远端领先就必须 BLOCK，并把领先的提交列出来', () => {
  const checks = checkZlmFreshness({
    head: 'cfe7c7333e494576df27af81fcfd73ed5afb3366',
    compare: () => ({
      ahead_by: 2,
      commits: [
        { sha: 'ed003205aaaa', commit: { message: 'fix(api): pauseStream 新增 pause 参数\n\n正文' } },
        { sha: 'edb4e002bbbb', commit: { message: 'fix(rtmp): 禁止聚合消息嵌套递归，防止 OOM' } }
      ],
      files: [{ filename: 'server/WebApi.cpp' }, { filename: 'src/Rtmp/RtmpProtocol.cpp' }]
    })
  });
  assert.equal(checks[0].level, 'BLOCK');
  assert.match(checks[0].detail, /领先 2 个提交/);
  assert.match(checks[0].detail, /pauseStream/);
  assert.match(checks[0].detail, /RtmpProtocol\.cpp/);
});

test('规则③：拿不到远端信息只 WARN，不假装知道', () => {
  const offline = checkZlmFreshness({ offline: true });
  assert.equal(offline[0].level, 'WARN');
  const broke = checkZlmFreshness({
    head: 'cfe7c7333e494576df27af81fcfd73ed5afb3366',
    compare: () => {
      throw new Error('gh: not authenticated');
    }
  });
  assert.equal(broke[0].level, 'WARN');
});

test('collectFiles 递归收集并给出相对路径（docker 包放在子目录也能找到）', async () => {
  const { mkdtempSync, mkdirSync, writeFileSync, rmSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const root = mkdtempSync(join(tmpdir(), 'uvp-preflight-'));
  try {
    mkdirSync(join(root, 'docker-arm64-candidate'), { recursive: true });
    writeFileSync(join(root, 'docker-arm64-candidate', `uvp-gb28181-docker-linux-arm64-${VERSION}.tar.gz`), 'x');
    const files = collectFiles(root);
    assert.equal(files.length, 1);
    assert.equal(files[0].rel, `docker-arm64-candidate/uvp-gb28181-docker-linux-arm64-${VERSION}.tar.gz`);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('levels 辅助函数可读（避免将来断言写错位置）', () => {
  assert.deepEqual(levels([{ level: 'OK', title: 'x' }]), ['OK:x']);
});
