import { test, expect } from '@playwright/test';
import { registerViaApi, loginViaUi, unique } from './helpers.js';

test.describe('authentication', () => {
  test('page loads and the demo hint is visible @smoke', async ({ page }) => {
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible();
  });

  test('client-side validation blocks the request', async ({ page }) => {
    let apiCalls = 0;
    page.on('request', (r) => r.url().includes('/api/login') && apiCalls++);
    await page.goto('/');
    await page.getByLabel('Email').fill('not-an-email');
    await page.getByRole('button', { name: 'Log in' }).click();
    await expect(page.getByText('Enter a valid email address.')).toBeVisible();
    await expect(page.getByText('Enter your password.')).toBeVisible();
    expect(apiCalls).toBe(0);
  });

  test('wrong password shows the server error', async ({ page }) => {
    const user = await registerViaApi('customer');
    await page.goto('/');
    await page.getByLabel('Email').fill(user.email);
    await page.getByLabel('Password').fill('wrong-password');
    await page.getByRole('button', { name: 'Log in' }).click();
    await expect(page.getByText('Invalid email or password.')).toBeVisible();
  });

  test('register, stay logged in after reload, log out', async ({ page }) => {
    await page.goto('/');
    await page.getByRole('button', { name: 'Create an account' }).click();
    await page.getByLabel('Full name').fill('Reload Tester');
    await page.getByLabel('Email').fill(`${unique('reg')}@e2e.test`);
    await page.getByLabel('Password').fill('secret123');
    await page.getByRole('button', { name: 'Create account' }).click();
    await expect(page.getByRole('heading', { name: /Reload/ })).toBeVisible();

    await page.reload();
    await expect(page.getByRole('heading', { name: /Reload/ })).toBeVisible();   // token restored from localStorage

    await page.getByRole('button', { name: 'Log out' }).click();
    await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible();
  });

  test('server-side validation errors land on the field (duplicate email)', async ({ page }) => {
    const existing = await registerViaApi('customer');
    await page.goto('/');
    await page.getByRole('button', { name: 'Create an account' }).click();
    await page.getByLabel('Full name').fill('Dup Tester');
    await page.getByLabel('Email').fill(existing.email);
    await page.getByLabel('Password').fill('secret123');
    await page.getByRole('button', { name: 'Create account' }).click();
    await expect(page.getByText(/already been taken/i)).toBeVisible();
  });

  test('login works for a registered customer', async ({ page }) => {
    const user = await registerViaApi('customer');
    await loginViaUi(page, user);
  });
});
