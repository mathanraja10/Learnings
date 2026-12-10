import { test, expect } from '@playwright/test';
import { registerViaApi, createProviderWithService, loginViaUi, unique } from './helpers.js';

// 1x1 transparent PNG
const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64');

test.describe('provider workflow', () => {
  test('create a service with a photo (multipart upload) @smoke', async ({ page }) => {
    const provider = await registerViaApi('provider');
    await loginViaUi(page, provider);
    await page.getByRole('link', { name: 'Services' }).click();

    const name = unique('Photo service');
    await page.getByLabel('Service name').fill(name);
    await page.getByLabel('Price (₹)').fill('250');
    await page.locator('input[type=file]').first().setInputFiles({ name: 'pic.png', mimeType: 'image/png', buffer: PNG });

    const created = page.waitForResponse((r) => r.url().endsWith('/api/services') && r.request().method() === 'POST');
    await page.getByRole('button', { name: 'Add service' }).click();
    const res = await created;
    expect(res.status()).toBe(201);
    expect(res.request().headers()['content-type']).toContain('multipart/form-data');
    expect((await res.json()).data.image_url).toMatch(/storage\/services\//);
    await expect(page.locator('article.svc', { hasText: name })).toBeVisible();
  });

  test('rejects an oversized or wrong-type file on the client', async ({ page }) => {
    const provider = await registerViaApi('provider');
    await loginViaUi(page, provider);
    await page.getByRole('link', { name: 'Services' }).click();
    await page.locator('input[type=file]').first().setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('hi') });
    await page.getByLabel('Service name').fill(unique('Bad file'));
    await page.getByLabel('Price (₹)').fill('100');
    await page.getByRole('button', { name: 'Add service' }).click();
    await expect(page.locator('.field-error, .error').filter({ hasText: /JPG|PNG|WebP|image/i }).first()).toBeVisible();
  });

  test('service form validation (client side)', async ({ page }) => {
    const provider = await registerViaApi('provider');
    await loginViaUi(page, provider);
    await page.getByRole('link', { name: 'Services' }).click();
    await page.getByLabel('Service name').fill('ab');
    await page.getByRole('button', { name: 'Add service' }).click();
    await expect(page.getByText('Enter a name with at least 3 characters.')).toBeVisible();
  });

  test('pause and delete a service', async ({ page }) => {
    const { provider, name } = await createProviderWithService();
    await loginViaUi(page, provider);
    await page.getByRole('link', { name: 'Services' }).click();
    const card = page.locator('article.svc', { hasText: name });
    await card.getByRole('button', { name: 'Pause' }).click();
    await expect(card.getByText('Paused')).toBeVisible();
    page.once('dialog', (d) => d.accept());
    await card.getByRole('button', { name: 'Delete' }).click();
    await expect(card).toHaveCount(0);
  });
});

test.describe('pagination metadata', () => {
  test('browse pages through results and the pager reflects meta', async ({ page }) => {
    const prefix = unique('PagerSvc').replace(/-/g, '');
    const { ctx } = await createProviderWithService({ name: `${prefix} 0` });
    for (let i = 1; i < 7; i++) {
      await ctx.post('/api/services', { data: { name: `${prefix} ${i}`, duration_minutes: 30, price: 100 } });
    }
    const customer = await registerViaApi('customer');
    await loginViaUi(page, customer);
    await page.getByLabel('Search services').fill(prefix);

    await expect(page.getByText('Page 1 of 2')).toBeVisible();
    await expect(page.getByText('1–6 of 7')).toBeVisible();
    await expect(page.locator('article.svc')).toHaveCount(6);
    await page.getByRole('button', { name: 'Next' }).click();
    await expect(page.getByText('Page 2 of 2')).toBeVisible();
    await expect(page.locator('article.svc')).toHaveCount(1);
    await expect(page.getByRole('button', { name: 'Next' })).toBeDisabled();
  });
});
