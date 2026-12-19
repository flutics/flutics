import { test, expect, type Page } from '@playwright/test';

const email = process.env.FLUTICS_E2E_EMAIL ?? 'admin@acme.test';
const password = process.env.FLUTICS_E2E_PASSWORD ?? 'flutics-e2e-pass-123';

const pages = [
  'account/profile',
  'account/appearance',
  'account/api-tokens',
  'account/connected-apps',
  'account/my-connections',
  'instance/oauth-clients',
  'instance/service-tokens',
] as const;

async function signIn(page: Page) {
  await page.goto('/login');
  await page.getByLabel('Email').fill(email);
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Sign in with password' }).click();
  await page.waitForURL(/\/w\/[^/]+/);
  return page.url().match(/\/w\/([^/]+)/)![1];
}

for (const viewport of [
  { width: 1280, height: 800 },
  { width: 390, height: 844 },
] as const) {
  test(`settings account, tokens and OAuth at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', (e) => errors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error' && !/favicon|Failed to load resource/.test(m.text())) errors.push(m.text());
    });
    await page.setViewportSize(viewport);
    const ws = await signIn(page);
    const run = Date.now();

    // Every page loads without console errors or horizontal overflow.
    for (const p of pages) {
      await page.goto(`/w/${ws}/settings/${p}`);
      await page.waitForLoadState('networkidle');
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1), p).toBe(true);
    }

    // API tokens: create shows the secret once, revoke removes the row.
    await page.goto(`/w/${ws}/settings/account/api-tokens`);
    await page.getByRole('button', { name: 'Create token' }).click();
    await page.getByPlaceholder('e.g. CI publish').fill(`e2e-token-${run}`);
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(page.getByText('Token created')).toBeVisible();
    const row = page.locator('tbody tr').filter({ hasText: `e2e-token-${run}` });
    await expect(row).toBeVisible();
    await row.getByRole('button', { name: 'Revoke' }).click();
    await expect(page.getByText('Token revoked').first()).toBeVisible();
    await expect(row).toHaveCount(0);

    // Profile: wrong current password is rejected with an error toast.
    await page.goto(`/w/${ws}/settings/account/profile`);
    await page.getByPlaceholder('Current password').fill('definitely-wrong-password');
    await page.getByPlaceholder('New password').fill('another-long-password-1');
    await page.getByRole('button', { name: 'Change password' }).click();
    await expect(page.getByRole('status').filter({ hasText: /\S/ })).toBeVisible();
    await expect(page.getByText('Password changed')).toHaveCount(0);

    // OAuth clients: a rejected create reports the error; a valid one is listed, then deleted.
    await page.goto(`/w/${ws}/settings/instance/oauth-clients`);
    await page.getByRole('button', { name: 'Register client' }).click();
    const dialog = page.getByRole('dialog');
    await dialog.locator('textarea').fill('not a url');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: /\S/ })).toBeVisible();
    await dialog.locator('textarea').fill('http://localhost:9999/cb');
    await dialog.locator('input').nth(1).fill(`e2e-client-${run}`);
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    const client = page.locator('tbody tr').filter({ hasText: `e2e-client-${run}` });
    await expect(client).toBeVisible();
    await client.getByRole('button', { name: 'Delete' }).click();
    await page.getByRole('button', { name: 'Delete', exact: true }).last().click();
    await expect(client).toHaveCount(0);

    expect(errors).toEqual([]);
  });
}
