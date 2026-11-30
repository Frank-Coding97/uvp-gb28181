import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const ctl = readFileSync(new URL('../deploy/standalone/uvp-gb28181-ctl.sh', import.meta.url), 'utf8');
const build = readFileSync(new URL('../deploy/standalone/build-redis.sh', import.meta.url), 'utf8');

function fn(name) {
  const match = ctl.match(new RegExp(`^${name}\\(\\) \\{[\\s\\S]*?^\\}`, 'm'));
  assert.ok(match, `missing ${name}`);
  return match[0];
}

test('ARM64 defaults to libc and AMD64 retains jemalloc', () => {
  const defaults = build.slice(build.indexOf('BUILD_PLATFORM='), build.indexOf('GLIBC_MAX='));
  for (const [platform, allocator] of [['linux/arm64', 'libc'], ['linux/amd64', 'jemalloc']]) {
    const result = spawnSync('bash', ['-c', `${defaults}\nprintf '%s' "$REDIS_MALLOC"`], {
      encoding: 'utf8', env: { UVP_BUILD_PLATFORM: platform },
    });
    assert.equal(result.status, 0, result.stderr);
    assert.equal(result.stdout, allocator);
  }
});

test('external Redis start checks the configured instance and stop never stops it', () => {
  const result = spawnSync('bash', ['-c', `set -eu
REDIS_MODE=external
CONF=/fixture/config.yml
SETUP_BIN=setup
REDIS_BIN=/missing/bundled
setup() { echo checked; }
log() { echo "$*"; }
ok() { echo "$*"; }
fail() { echo "$*" >&2; exit 1; }
stop_by_pidfile() { echo unexpected-stop; exit 2; }
${fn('start_redis')}
${fn('stop_redis')}
start_redis
stop_redis`], { encoding: 'utf8' });
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /checked/);
  assert.doesNotMatch(result.stdout, /unexpected-stop/);
});

test('upgrade stop succeeds with a healthy external Redis', () => {
  const stop = ctl.match(/^  stop-for-upgrade\)\n([\s\S]*?)^    ;;/m)[1];
  const result = spawnSync('bash', ['-c', `set -eu
REDIS_MODE=external
stop_backend() { :; }
stop_zlm() { :; }
stop_firewall_agent() { :; }
stop_by_pidfile() { exit 2; }
redis_healthy() { return 0; }
zlm_healthy() { return 1; }
backend_healthy() { return 1; }
log() { echo "$*"; }
fail() { echo "$*" >&2; exit 1; }
${fn('stop_redis')}
${stop}`], { encoding: 'utf8' });
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /业务服务已停止/);
});

test('external Redis connection failure does not launch bundled Redis', () => {
  const result = spawnSync('bash', ['-c', `set -eu
REDIS_MODE=external
CONF=/fixture/config.yml
SETUP_BIN=setup
setup() { return 1; }
fail() { echo "$*" >&2; exit 1; }
${fn('start_redis')}
start_redis`], { encoding: 'utf8' });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /外接 Redis 不可用/);
});
