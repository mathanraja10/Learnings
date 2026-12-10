import { test, expect } from '@playwright/test';
import { createProviderWithService, registerViaApi, loginViaUi, apiClient } from './helpers.js';

test.describe('customer booking flow (React -> Laravel)', () => {
  test('search, book, reschedule, cancel, history @smoke', async ({ page }) => {
    const { name } = await createProviderWithService();
    const customer = await registerViaApi('customer');
    await loginViaUi(page, customer);

    // find the service with the search box (debounced, hits ?search=)
    await page.getByLabel('Search services').fill(name);
    const card = page.locator('article.svc', { hasText: name });
    await expect(card).toBeVisible();
    await card.getByRole('button', { name: 'Book' }).click();
    const drawer = page.getByRole('dialog');

    // pick a day two days out so the slot is always in the future, then book the first free time
    await drawer.locator('.day-chip').nth(2).click();
    const slot = drawer.locator('button.slot:not([disabled])').first();
    const bookedTime = (await slot.textContent()).trim();
    const posted = page.waitForResponse((r) => r.url().endsWith('/api/appointments') && r.request().method() === 'POST');
    await slot.click();
    expect((await posted).status()).toBe(201);
    await expect(drawer.locator('.notice.ok')).toContainText("You're booked");

    // it shows up under Appointments
    await drawer.getByRole('link', { name: 'View my appointments' }).click();
    const ticket = page.locator('article.ticket', { hasText: name });
    await expect(ticket).toBeVisible();
    await expect(ticket.getByText('Confirmed')).toBeVisible();
    await expect(ticket.locator('.ticket-time')).toContainText(bookedTime.replace(/^0/, ''));

    // reschedule to another slot
    await ticket.getByRole('button', { name: 'Reschedule' }).click();
    await ticket.locator('.day-chip').nth(3).click();
    const other = ticket.locator('button.slot:not([disabled])').first();
    const patched = page.waitForResponse((r) => /\/api\/appointments\/\d+$/.test(r.url()) && r.request().method() === 'PATCH');
    await other.click();
    expect((await patched).ok()).toBeTruthy();

    // cancel (confirm dialog), ticket moves to History
    page.once('dialog', (d) => d.accept());
    const cancelled = page.waitForResponse((r) => r.url().endsWith('/cancel'));
    await ticket.getByRole('button', { name: 'Cancel appointment' }).click();
    expect((await cancelled).ok()).toBeTruthy();
    await page.getByRole('tab', { name: /History/ }).click();
    await expect(page.locator('article.ticket', { hasText: name }).getByText('Cancelled')).toBeVisible();
  });

  test('two customers cannot take the same slot', async () => {
    const { service } = await createProviderWithService();
    const a = await registerViaApi('customer', 'a');
    const b = await registerViaApi('customer', 'b');
    const date = new Date(Date.now() + 2 * 86400_000).toLocaleDateString('sv');
    const ctxA = await apiClient(a.token);
    const ctxB = await apiClient(b.token);

    const slots = await (await ctxA.get(`/api/services/${service.id}/slots?date=${date}`)).json();
    const startsAt = slots.data.find((s) => s.available).starts_at;

    const first = await ctxA.post('/api/appointments', { data: { service_id: service.id, starts_at: startsAt } });
    const second = await ctxB.post('/api/appointments', { data: { service_id: service.id, starts_at: startsAt } });
    expect(first.status()).toBe(201);
    expect(second.status()).toBe(422);
  });

  test('provider is notified of a booking (bell badge)', async ({ browser }) => {
    const { provider, service } = await createProviderWithService();
    const customer = await registerViaApi('customer');
    const date = new Date(Date.now() + 3 * 86400_000).toLocaleDateString('sv');
    const ctx = await apiClient(customer.token);
    const slots = await (await ctx.get(`/api/services/${service.id}/slots?date=${date}`)).json();
    await ctx.post('/api/appointments', { data: { service_id: service.id, starts_at: slots.data.find((s) => s.available).starts_at } });

    const page = await (await browser.newContext()).newPage();
    await loginViaUi(page, provider);
    await expect(page.getByRole('button', { name: /Notifications, 1 unread/ })).toBeVisible();
    await page.getByRole('button', { name: /Notifications/ }).click();
    await expect(page.getByText(/booked/i).first()).toBeVisible();
  });
});
