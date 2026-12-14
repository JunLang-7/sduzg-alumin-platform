import { createHash } from 'node:crypto';

// 每个工作树使用独立的 Compose 项目与端口段，避免并行会话互删容器。
// 显式 E2E_* 环境变量仍然优先，CI 也可以按需覆盖。
const BASE_PORT = 20000;
const SLOT_COUNT = 200;
const PORT_STRIDE = 20;

export function deriveE2ESlot(cwd) {
  const hash = createHash('sha1').update(String(cwd)).digest('hex');
  return {
    hash: hash.slice(0, 8),
    slot: Number.parseInt(hash.slice(0, 4), 16) % SLOT_COUNT,
  };
}

export function resolveE2EConfig(env = process.env, cwd = process.cwd()) {
  const { hash, slot } = deriveE2ESlot(cwd);
  const base = BASE_PORT + slot * PORT_STRIDE;
  const value = (name, fallback) => {
    const raw = env[name];
    return raw === undefined || String(raw).trim() === '' ? String(fallback) : String(raw);
  };

  return {
    projectName: value('E2E_COMPOSE_PROJECT', `sdu-alumni-e2e-${hash}`),
    apiPort: value('E2E_API_PORT', base),
    webPort: value('E2E_WEB_PORT', base + 1),
    mysqlPort: value('E2E_MYSQL_PORT', base + 2),
    redisPort: value('E2E_REDIS_PORT', base + 3),
    minioApiPort: value('E2E_MINIO_API_PORT', base + 4),
    minioConsolePort: value('E2E_MINIO_CONSOLE_PORT', base + 5),
  };
}
