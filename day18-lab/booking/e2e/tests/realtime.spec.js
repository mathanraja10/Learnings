import { test, expect } from '@playwright/test';
import { createProviderWithService, registerViaApi, loginViaUi, apiClient } from './helpers.js';

// Two real browsers, two people. Nobody refreshes: every change must arrive over the WebSocket.
const live = (page) => expect(page.locator('.live-live')).toBeVisible({ timeout: 15_000 });

test.describe('realtime (Laravel Reverb -> React) @smoke', () => {
  test('provider sees a booking, and the customer sees the provider cancel, without reloading', async ({ browser }) => {
    const { provider, name } = await createProviderWithService();
    const customer = await registerViaApi('customer');

    const providerPage = await (await browser.newContext()).newPage();
    await loginViaUi(providerPage, provider);
    await live(providerPage);

    const customerPage = await (await browser.newContext()).newPage();
    await loginViaUi(customerPage, customer);
    await live(customerPage);

    // customer books (two days out) with a note
    await customerPage.getByLabel('Search services').fill(name);
    const card = customerPage.locator('article.svc', { hasText: name });
    await card.getByRole('button', { name: 'Book' }).click();
    const drawer = customerPage.getByRole('dialog');
    await drawer.getByPlaceholder(/Anything they should know/).fill('Window seat please');
    await drawer.locator('.day-chip').nth(2).click();
    await drawer.locator('button.slot:not([disabled])').first().click();
    await expect(drawer.locator('.notice.ok')).toContainText("You're booked");

    // provider: toast + badge + the ticket with the note, all pushed
    await expect(providerPage.locator('.toast')).toContainText(/booked/i);
    await expect(providerPage.getByRole('button', { name: /Notifications, 1 unread/ })).toBeVisible();
    await providerPage.getByRole('link', { name: /Appointments/ }).click();
    const pTicket = providerPage.locator('article.ticket', { hasText: name });
    await expect(pTicket).toBeVisible();
    await expect(pTicket).toContainText('Window seat please');

    // provider cancels -> customer's ticket flips to Cancelled by itself
    await drawer.getByRole('link', { name: 'View my appointments' }).click();
    providerPage.once('dialog', (d) => d.accept());
    await pTicket.getByRole('button', { name: 'Cancel appointment' }).click();
    await expect(customerPage.locator('.toast-bad')).toContainText(/cancelled/i);
    await customerPage.getByRole('tab', { name: /History/ }).click();
    await expect(customerPage.locator('article.ticket', { hasText: name }).getByText('Cancelled')).toBeVisible();
  });

  test('a slot taken by someone else disappears from another customer\'s open picker', async ({ browser }) => {
    const { service, name } = await createProviderWithService();
    const watcher = await registerViaApi('customer', 'watcher');
    const booker = await registerViaApi('customer', 'booker');

    const page = await (await browser.newContext()).newPage();
    await loginViaUi(page, watcher);
    await live(page);
    await page.getByLabel('Search services').fill(name);
    const card = page.locator('article.svc', { hasText: name });
    await card.getByRole('button', { name: 'Book' }).click();
    const drawer = page.getByRole('dialog');
    await drawer.locator('.day-chip').nth(2).click();

    const first = drawer.locator('button.slot:not([disabled])').first();
    const label = (await first.textContent()).trim();
    const dateIso = new Date(Date.now() + 2 * 86400_000).toLocaleDateString('sv');
    const slots = await (await (await apiClient(booker.token)).get(`/api/services/${service.id}/slots?date=${dateIso}`)).json();
    const startsAt = slots.data.find((s) => s.available).starts_at;

    // someone else books it through the API; the watcher's page was never touched
    const res = await (await apiClient(booker.token)).post('/api/appointments', { data: { service_id: service.id, starts_at: startsAt } });
    expect(res.status()).toBe(201);

    await expect(drawer.locator('button.slot[disabled]', { hasText: label }).first()).toBeVisible();
    await expect(drawer.getByText('Times just updated')).toBeVisible();
  });
});
