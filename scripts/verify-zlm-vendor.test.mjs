import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { verifyZlmVendor } from './verify-zlm-vendor.mjs';

test('approved artifact lock covers all three release platforms', async () => {
  const lock = JSON.parse(await readFile(new URL('../deploy/zlm-artifacts.lock.json', import.meta.url), 'utf8'));
  for (const target of ['linux-amd64', 'linux-arm64', 'windows-amd64']) {
    const files = lock.targets[target]?.files;
    assert.ok(files, `missing release target ${target}`);
    assert.match(files[target.startsWith('windows') ? 'MediaServer.exe' : 'MediaServer'], /^[a-f0-9]{64}$/);
    if (target.startsWith('linux')) assert.ok(Object.keys(files).some(name => name.startsWith('lib/')), `${target} must lock its runtime libraries`);
  }
});

test('release gate rejects stale ZLM and altered runtime dependencies', async () => {
  const root = await mkdtemp(join(tmpdir(), 'uvp-zlm-vendor-'));
  const vendor = join(root, 'zlm');
  const digest = bytes => createHash('sha256').update(bytes).digest('hex');
  const binary = Buffer.from('verified media binary with HLS authorization');
  const dependency = Buffer.from('verified runtime library');
  const lockPath = join(root, 'lock.json');
  await mkdir(join(vendor, 'lib'), { recursive: true });
  const lock = { schema_version: 1, patch_commit: '69795fdd', targets: {
    'linux-amd64': { files: { MediaServer: digest(binary), 'lib/libavutil.so.58': digest(dependency) } }
  } };
  await writeFile(lockPath, JSON.stringify(lock));
  await writeFile(join(vendor, 'MediaServer'), 'old binary');
  await writeFile(join(vendor, 'lib/libavutil.so.58'), dependency);
  await writeFile(join(vendor, 'zlm-buildinfo.txt'), 'ZLM_PATCH_COMMIT=69795fdd\n');
  try {
    await assert.rejects(verifyZlmVendor({ vendorDir: vendor, target: 'linux-amd64', lockPath }), /MediaServer/);
    await writeFile(join(vendor, 'MediaServer'), binary);
    await verifyZlmVendor({ vendorDir: vendor, target: 'linux-amd64', lockPath });
    await writeFile(join(vendor, 'lib/libavutil.so.58'), 'wrong library');
    await assert.rejects(verifyZlmVendor({ vendorDir: vendor, target: 'linux-amd64', lockPath }), /libavutil/);
    await writeFile(join(vendor, 'lib/libavutil.so.58'), dependency);
    await writeFile(join(vendor, 'zlm-buildinfo.txt'), 'ZLM_COMMIT=old\n');
    await assert.rejects(verifyZlmVendor({ vendorDir: vendor, target: 'linux-amd64', lockPath }), /buildinfo/);
    await assert.rejects(verifyZlmVendor({ vendorDir: vendor, target: 'windows-amd64', lockPath }), /target/);
  } finally { await rm(root, { recursive: true, force: true }); }
});

test('Linux and Windows package assembly verify both vendor input and assembled output', async () => {
  const linux = await (await import('node:fs/promises')).readFile(new URL('../deploy/standalone/build-standalone.sh', import.meta.url), 'utf8');
  const windows = await (await import('node:fs/promises')).readFile(new URL('../deploy/standalone-windows/build-standalone.ps1', import.meta.url), 'utf8');
  assert.match(linux, /verify-zlm-vendor\.mjs" "linux-\$PKG_ARCH" "\$ZLM_DIR"/);
  assert.match(linux, /verify-zlm-vendor\.mjs" "linux-\$PKG_ARCH" "\$PKG\/vendor\/zlm"/);
  assert.match(windows, /verify-zlm-vendor\.mjs/);
  assert.match(windows, /Assert-ZlmVendor -Path \$VendorZlm/);
  assert.match(windows, /Assert-ZlmVendor -Path \(Join-Path \$Pkg 'vendor\\zlm'\)/);
  assert.match(windows, /'zlm-buildinfo\.txt'/);
});

test('container image assembly verifies ZLM input and copied context', async () => {
  const compose = await (await import('node:fs/promises')).readFile(new URL('../deploy/compose/build-images.sh', import.meta.url), 'utf8');
  assert.match(compose, /verify-zlm-vendor\.mjs" "linux-\$ARCH" "\$VENDOR_DIR\/zlm"/);
  assert.match(compose, /verify-zlm-vendor\.mjs" "linux-\$ARCH" "\$CTX\/zlm\/zlm"/);
});
