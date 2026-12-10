import { defineConfig, devices } from '@playwright/test';

// Two ways to run:
//  - local / CI:  no env vars. Playwright boots Laravel (SQLite) and Vite, so the browser really goes
//                 React (5199) -> Laravel (8100) across origins and CORS is exercised for real.
//  - staging:     BASE_URL=https://staging.example.com  -> nothing is started, tests hit the deployed stack.
const external = process.env.BASE_URL;
const webPort = 5199;
const apiPort = 8100;
const wsPort = 8101;

export const API_URL = process.env.API_URL || (external ? external : `http://127.0.0.1:${apiPort}`);

export default defineConfig({
  testDir: './tests',
  timeout: 45_000,
  expect: { timeout: 8_000 },
  fullyParallel: false,          // `php -S` is single-threaded and tests share one database
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['github'], ['html', { open: 'never' }]] : [['list'], ['html', { open: 'never' }]],
  use: {
    timezoneId: 'UTC',
    baseURL: external || `http://127.0.0.1:${webPort}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    video: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: external ? undefined : [
    {
      command: 'node scripts/start-api.mjs',
      url: `http://127.0.0.1:${apiPort}/api/services`,
      reuseExistingServer: false,
      timeout: 120_000,
      env: { E2E_API_PORT: String(apiPort), E2E_WEB_ORIGIN: `http://127.0.0.1:${webPort}`, E2E_REVERB_PORT: String(wsPort) },
    },
    {
      // Laravel Reverb: the WebSocket server the browser listens to
      command: 'node scripts/start-reverb.mjs',
      port: wsPort,
      reuseExistingServer: false,
      timeout: 60_000,
      env: { E2E_REVERB_PORT: String(wsPort) },
    },
    {
      command: `npm run dev -- --host 127.0.0.1 --port ${webPort} --strictPort --bypass-lock`,
      cwd: '../web',
      url: `http://127.0.0.1:${webPort}`,
      reuseExistingServer: false,
      timeout: 120_000,
      env: { VITE_API_URL: `http://127.0.0.1:${apiPort}`, VITE_REVERB_KEY: 'e2e-key', VITE_REVERB_HOST: '127.0.0.1', VITE_REVERB_PORT: String(wsPort), VITE_REVERB_SCHEME: 'http' },
    },
  ],
});
