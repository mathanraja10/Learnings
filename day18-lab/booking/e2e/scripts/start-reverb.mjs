// Starts the Laravel Reverb WebSocket server for the E2E run (same app credentials as start-api.mjs).
import { spawn } from 'node:child_process';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const api = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'api');
const port = process.env.E2E_REVERB_PORT || '8101';
const env = {
  ...process.env,
  APP_ENV: 'local', APP_DEBUG: 'false',
  APP_KEY: process.env.APP_KEY || 'base64:' + Buffer.alloc(32, 7).toString('base64'),
  REVERB_APP_ID: 'e2e', REVERB_APP_KEY: 'e2e-key', REVERB_APP_SECRET: 'e2e-secret',
  REVERB_SERVER_HOST: '127.0.0.1', REVERB_SERVER_PORT: port,
  CACHE_STORE: 'array', SESSION_DRIVER: 'array',
};
const server = spawn('php', ['artisan', 'reverb:start', '--host=127.0.0.1', `--port=${port}`], { cwd: api, env, stdio: 'inherit' });
for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => { server.kill(); process.exit(0); });
server.on('exit', (code) => process.exit(code ?? 0));
