import { test, expect } from '@playwright/test';

const email = process.env.FLUTICS_E2E_EMAIL ?? 'admin@acme.test';
const password = process.env.FLUTICS_E2E_PASSWORD ?? 'flutics-e2e-pass-123';

test('signs in and loads the shell without page or console errors', async ({ page }) => {
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  const responseErrors: string[] = [];
  page.on('pageerror', (error) => pageErrors.push(error.message));
  page.on('console', (message) => {
    if (message.type() !== 'error') return;
    const text = message.text();
    // A missing favicon is noise, and /api/v1/me is expected to answer 401
    // before sign-in. Everything else is a failure.
    if (/favicon/i.test(text)) return;
    if (/Failed to load resource.*401/.test(text)) return;
    consoleErrors.push(text);
  });
  page.on('response', (response) => {
    if (response.status() < 400) return;
    const expectedProbe = response.url().endsWith('/api/v1/me') && response.status() === 401;
    if (!expectedProbe) responseErrors.push(`${response.status()} ${response.request().method()} ${response.url()}`);
  });

  await page.goto('/login');
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
  await page.getByLabel('Email').fill(email);
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Sign in with password' }).click();

  await expect(page).not.toHaveURL(/\/login/);
  await expect(page.getByText(/Good (morning|afternoon|evening)/)).toBeVisible();
  await expect(page.getByText('Recent activity')).toBeVisible();
  await page.screenshot({ path: 'test-results/shell.png', fullPage: true });

  expect(pageErrors).toEqual([]);
  expect(consoleErrors).toEqual([]);
  expect(responseErrors).toEqual([]);
});
