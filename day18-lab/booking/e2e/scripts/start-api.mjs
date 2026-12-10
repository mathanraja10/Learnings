// Boots Laravel for the E2E run on a throwaway SQLite database: fresh schema, demo seed, then `php -S`.
// Cross-platform on purpose (Windows dev machines and the Linux CI runner).
import { spawn, spawnSync } from 'node:child_process';
import { mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const api = resolve(root, '..', 'api');
const data = resolve(root, '.data');
const dbFile = resolve(data, 'e2e.sqlite');
const port = process.env.E2E_API_PORT || '8100';
const webOrigin = process.env.E2E_WEB_ORIGIN || 'http://127.0.0.1:5199';

mkdirSync(data, { recursive: true });
rmSync(dbFile, { force: true });
writeFileSync(dbFile, '');

const env = {
  ...process.env,
  APP_ENV: 'local',
  APP_DEBUG: 'false',
  APP_TIMEZONE: 'UTC',          // browser runs in UTC too (see playwright.config.js), so "upcoming" agrees on both sides
  APP_URL: `http://127.0.0.1:${port}`,
  DB_CONNECTION: 'sqlite',
  DB_DATABASE: dbFile,
  QUEUE_CONNECTION: 'sync',
  CACHE_STORE: 'array',
  SESSION_DRIVER: 'array',
  MAIL_MAILER: 'log',
  BROADCAST_CONNECTION: 'reverb',
  REVERB_APP_ID: 'e2e', REVERB_APP_KEY: 'e2e-key', REVERB_APP_SECRET: 'e2e-secret',
  REVERB_HOST: '127.0.0.1', REVERB_PORT: process.env.E2E_REVERB_PORT || '8101', REVERB_SCHEME: 'http',
  CORS_ALLOWED_ORIGINS: webOrigin,
  APP_KEY: process.env.APP_KEY || 'base64:' + Buffer.alloc(32, 7).toString('base64'),
};

const artisan = (...args) => {
  const r = spawnSync('php', ['artisan', ...args], { cwd: api, env, stdio: 'inherit' });
  if (r.status !== 0 && args[0] !== 'storage:link') process.exit(r.status ?? 1);
};

artisan('migrate:fresh', '--seed', '--force');
artisan('storage:link'); // harmless if it already exists

const server = spawn('php', ['-S', `127.0.0.1:${port}`, '-t', 'public'], { cwd: api, env, stdio: 'inherit' });
for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => { server.kill(); process.exit(0); });
server.on('exit', (code) => process.exit(code ?? 0));
