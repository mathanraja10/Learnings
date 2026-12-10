import { expect, request } from '@playwright/test';
import { API_URL } from '../playwright.config.js';

let counter = 0;
export const unique = (p) => `${p}-${Date.now().toString(36)}${(counter++).toString(36)}`;

// Talking to Laravel directly keeps test setup fast; the behaviour under test goes through the UI.
export async function apiClient(token) {
  return request.newContext({ baseURL: API_URL, extraHTTPHeaders: { Accept: 'application/json', ...(token ? { Authorization: `Bearer ${token}` } : {}) } });
}

export async function registerViaApi(role, label = role) {
  const email = `${unique(label)}@e2e.test`;
  const ctx = await apiClient();
  const res = await ctx.post('/api/register', { data: { name: `E2E ${label}`, email, password: 'secret123', role } });
  expect(res.status(), await res.text()).toBe(201);
  const { token, user } = await res.json();
  await ctx.dispose();
  return { email, password: 'secret123', token, user, name: `E2E ${label}` };
}

// A provider that is open every day 00:00-23:00 can always be booked, whatever day the suite runs.
export async function createProviderWithService(overrides = {}) {
  const provider = await registerViaApi('provider', 'provider');
  const ctx = await apiClient(provider.token);
  const hours = await ctx.put('/api/availability', {
    data: { slots: [0, 1, 2, 3, 4, 5, 6].map((d) => ({ day_of_week: d, start_time: '00:00', end_time: '23:30' })) },
  });
  expect(hours.ok(), await hours.text()).toBeTruthy();
  const name = overrides.name ?? unique('Checkup');
  const res = await ctx.post('/api/services', { data: { name, description: 'E2E service', duration_minutes: 30, price: 400, ...overrides } });
  expect(res.status(), await res.text()).toBe(201);
  const { data: service } = await res.json();
  return { provider, service, name, ctx };
}

export async function loginViaUi(page, { email, password }) {
  await page.goto('/');
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Log in' }).click();
  await expect(page.getByRole('button', { name: 'Log out' })).toBeVisible();
}
