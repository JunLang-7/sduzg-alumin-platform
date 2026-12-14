import assert from 'node:assert/strict';
import test from 'node:test';

import { resolveE2EConfig } from './e2e-config.mjs';

function ports(config) {
  return [
    config.apiPort,
    config.webPort,
    config.mysqlPort,
    config.redisPort,
    config.minioApiPort,
    config.minioConsolePort,
  ].map(Number);
}

test('不同工作树得到不同的项目名与端口', () => {
  const first = resolveE2EConfig({}, '/repo/worktree-a');
  const second = resolveE2EConfig({}, '/repo/worktree-b');

  assert.notEqual(first.projectName, second.projectName);
  assert.notEqual(first.apiPort, second.apiPort);
  const used = ports(first);
  assert.equal(new Set(used).size, used.length);
  for (const port of used) {
    assert.ok(port > 1024 && port < 65536, `port ${port} out of range`);
  }
});

test('同一工作树得到稳定配置', () => {
  assert.deepEqual(
    resolveE2EConfig({}, '/repo/worktree-a'),
    resolveE2EConfig({}, '/repo/worktree-a'),
  );
});

test('显式 E2E_* 覆盖派生值', () => {
  const config = resolveE2EConfig(
    { E2E_COMPOSE_PROJECT: 'custom-project', E2E_API_PORT: '12345', E2E_WEB_PORT: '12346' },
    '/repo/worktree-a',
  );

  assert.equal(config.projectName, 'custom-project');
  assert.equal(config.apiPort, '12345');
  assert.equal(config.webPort, '12346');
});
