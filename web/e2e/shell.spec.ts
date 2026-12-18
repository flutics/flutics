import { test, expect, type Page } from '@playwright/test';

const email = process.env.FLUTICS_E2E_EMAIL ?? 'admin@acme.test';
const password = process.env.FLUTICS_E2E_PASSWORD ?? 'flutics-e2e-pass-123';
const shellPages = [
  'home',
  'catalog',
  'shared',
  'users',
  'groups',
  'roles',
  'events',
  'audit',
  'settings/account/profile',
  'settings/workspace/general',
  'settings/org/marketplace',
] as const;

function wireErrors(page: Page) {
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  const responseErrors: string[] = [];
  page.on('pageerror', (error) => pageErrors.push(error.message));
  page.on('console', (message) => {
    if (message.type() !== 'error') return;
    const text = message.text();
    if (/favicon/i.test(text)) return;
    if (/Failed to load resource.*401/.test(text)) return;
    consoleErrors.push(text);
  });
  page.on('response', (response) => {
    if (response.status() < 400) return;
    const expectedProbe = response.url().endsWith('/api/v1/me') && response.status() === 401;
    if (!expectedProbe) responseErrors.push(`${response.status()} ${response.request().method()} ${response.url()}`);
  });
  return { pageErrors, consoleErrors, responseErrors };
}

async function signIn(page: Page) {
  await page.goto('/login');
  await page.getByLabel('Email').fill(email);
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Sign in with password' }).click();
  await page.waitForURL(/\/w\/[^/]+/);
  const m = page.url().match(/\/w\/([^/]+)/);
  if (!m) throw new Error('workspace slug missing from URL');
  return m[1];
}

async function assertRoute(page: Page, url: string) {
  await page.goto(url);
  await expect(page.locator('h1, h2').first()).toBeVisible();
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1),
  ).toBe(true);
}

for (const viewport of [
  { width: 1280, height: 800 },
  { width: 390, height: 844 },
] as const) {
  test(`shell pages at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    const errs = wireErrors(page);
    await page.setViewportSize(viewport);
    const ws = await signIn(page);
    const base = `/w/${ws}/`;
    for (const p of shellPages) await assertRoute(page, base + p);
    await page.locator('.cards .ac.clk').first().click();
    await expect(page.getByRole('button', { name: /Install|Update/ })).toBeVisible();
    expect(errs.pageErrors).toEqual([]);
    expect(errs.consoleErrors).toEqual([]);
    expect(errs.responseErrors).toEqual([]);
  });
}