import { test, expect } from '@playwright/test';
import { API_URL } from '../playwright.config.js';

// CORS is a browser rule, so these check the headers Laravel sends, plus one real cross-origin call from the page.
test.describe('CORS', () => {
  test('the React origin is allowed to call the API with an Authorization header', async ({ request, baseURL }) => {
    const res = await request.fetch(`${API_URL}/api/services`, {
      method: 'OPTIONS',
      headers: { Origin: baseURL, 'Access-Control-Request-Method': 'GET', 'Access-Control-Request-Headers': 'authorization,content-type' },
    });
    // same-origin deployments (nginx proxy) have no CORS headers and don't need them
    test.skip(API_URL === baseURL, 'API is same-origin here, CORS not involved');
    expect(res.status()).toBeLessThan(300);
    expect(res.headers()['access-control-allow-origin']).toBe(baseURL);
    expect(res.headers()['access-control-allow-headers']?.toLowerCase()).toContain('authorization');
  });

  test('an unknown origin gets no CORS approval', async ({ request, baseURL }) => {
    test.skip(API_URL === baseURL, 'API is same-origin here, CORS not involved');
    const res = await request.fetch(`${API_URL}/api/services`, {
      method: 'OPTIONS',
      headers: { Origin: 'https://evil.example', 'Access-Control-Request-Method': 'GET' },
    });
    // Laravel answers with its own allowed origin, never the caller's and never '*', so the browser blocks the evil site
    const allowed = res.headers()['access-control-allow-origin'];
    expect(allowed).not.toBe('https://evil.example');
    expect(allowed).not.toBe('*');
  });

  test('the page can call the API across origins @smoke', async ({ page }) => {
    const problems = [];
    page.on('console', (m) => m.type() === 'error' && /CORS|blocked/i.test(m.text()) && problems.push(m.text()));
    await page.goto('/');
    const status = await page.evaluate(async (api) => (await fetch(`${api}/api/services?per_page=1`)).status, API_URL);
    expect(status).toBe(200);
    expect(problems).toEqual([]);
  });
});
