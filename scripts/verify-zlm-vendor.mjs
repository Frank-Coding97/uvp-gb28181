import { createHash } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { isAbsolute, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const defaultLock = fileURLToPath(new URL('../deploy/zlm-artifacts.lock.json', import.meta.url));

export async function verifyZlmVendor({ vendorDir, target, lockPath = defaultLock }) {
  const lock = JSON.parse(await readFile(lockPath, 'utf8'));
  const artifact = lock.targets?.[target];
  if (lock.schema_version !== 1 || !artifact || !Object.keys(artifact.files ?? {}).length) {
    throw new Error(`ZLM target is not approved: ${target}`);
  }
  for (const [name, expected] of Object.entries(artifact.files)) {
    if (isAbsolute(name) || name.split(/[\\/]/).includes('..') || !/^[a-f0-9]{64}$/.test(expected)) {
      throw new Error(`Invalid ZLM artifact lock: ${name}`);
    }
    const hash = createHash('sha256');
    for await (const bytes of createReadStream(join(vendorDir, name))) hash.update(bytes);
    if (hash.digest('hex') !== expected) {
      throw new Error(`ZLM ${target} ${name} differs from approved build; rebuild/update the vendor before packaging`);
    }
  }
  const info = await readFile(join(vendorDir, 'zlm-buildinfo.txt'), 'utf8');
  if (!info.split(/\r?\n/).includes(`ZLM_PATCH_COMMIT=${lock.patch_commit}`)) {
    throw new Error(`ZLM buildinfo does not record required patch ${lock.patch_commit}`);
  }
  return { target, files: Object.keys(artifact.files).length, patchCommit: lock.patch_commit };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [target, vendorDir] = process.argv.slice(2);
  try {
    if (!target || !vendorDir) throw new Error('usage: node scripts/verify-zlm-vendor.mjs <os-arch> <vendor-dir>');
    const result = await verifyZlmVendor({ target, vendorDir });
    console.log(`ZLM verified: ${result.target}, patch ${result.patchCommit}, ${result.files} files`);
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
