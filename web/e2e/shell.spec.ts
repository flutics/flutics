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
  await page.waitForLoadState('networkidle');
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
    expect(errs.pageErrors).toEqual([]);
    expect(errs.consoleErrors).toEqual([]);
    expect(errs.responseErrors).toEqual([]);
  });

  test(`shell marketplace and a11y at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    const errs = wireErrors(page);
    await page.setViewportSize(viewport);
    const ws = await signIn(page);

    const publisher = 'pub';
    const slug = 'mp-shop';
    let installedVersion: string | null = '1.0.0';
    let installPosts = 0;
    let appDeletes = 0;

    const listCard = () => ({
      publisher,
      slug,
      name: 'Shop',
      kind: 'app',
      summary: 'Test listing',
      latest_version: '1.1.0',
      installed: installedVersion !== null,
      update_available: installedVersion === '1.0.0',
    });

    const detailBody = () => ({
      listing: {
        slug,
        kind: 'app',
        name: 'Shop',
        summary: 'Test listing',
        publisher: { slug: publisher, display_name: 'Publisher', official: true },
        versions: [
          { version: '1.1.0', permissions: { query_count: 0, action_count: 0 } },
          { version: '1.0.0', permissions: { query_count: 0, action_count: 0 } },
        ],
      },
      installed: installedVersion ? [{ workspace: ws, version: installedVersion }] : [],
      update_available: installedVersion === '1.0.0',
    });

    await page.route('**/api/v1/org/marketplace/**', async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      if (req.method() === 'GET' && /\/listings\/[^/]+\/[^/]+$/.test(path)) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(detailBody()) });
        return;
      }
      if (req.method() === 'GET' && path.endsWith('/listings')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ listings: [listCard()] }) });
        return;
      }
      if (req.method() === 'POST' && path.endsWith('/install')) {
        installPosts += 1;
        installedVersion = '1.1.0';
        await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
        return;
      }
      await route.fulfill({ status: 404, body: 'unmocked marketplace route' });
    });

    await page.route('**/api/v1/w/*/apps/*', async (route) => {
      if (route.request().method() !== 'DELETE') {
        await route.continue();
        return;
      }
      appDeletes += 1;
      installedVersion = null;
      await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    });

    await page.route('**/api/v1/me/notifications', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ notifications: [], unread: 0 }),
      });
    });

    const mkUrl = `/w/${ws}/settings/org/marketplace`;
    await page.goto(mkUrl);
    await expect(page.getByRole('heading', { name: 'Marketplace' })).toBeVisible();
    await page.waitForLoadState('networkidle');

    if (viewport.width === 390) {
      await page.getByRole('button', { name: 'Menu' }).click();
    }
    const wsBtn = page.locator('#ws-switcher');
    await wsBtn.click();
    await expect(wsBtn).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator('#ws-switcher-menu')).toBeVisible();
    await expect(page.locator('#ws-switcher-menu [role="menuitem"]').first()).toBeVisible();
    await wsBtn.click();
    await expect(wsBtn).toHaveAttribute('aria-expanded', 'false');
    if (viewport.width === 390) await page.getByRole('button', { name: 'Close menu' }).click({ position: { x: 370, y: 400 } });

    await page.getByRole('button', { name: 'Notifications' }).click();
    await expect(page.getByText('No notifications')).toBeVisible();

    if (viewport.width === 390) {
      const seg = page.locator('.toolbar .seg');
      const refresh = page.getByRole('button', { name: 'Refresh' });
      const segBox = await seg.boundingBox();
      const refreshBox = await refresh.boundingBox();
      expect(segBox).not.toBeNull();
      expect(refreshBox).not.toBeNull();
      expect(Math.abs(segBox!.y + segBox!.height / 2 - (refreshBox!.y + refreshBox!.height / 2))).toBeLessThan(2); // same row
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1),
      ).toBe(true);
    }

    const card = page.locator('.ac').filter({ hasText: 'Shop' });
    await expect(card.getByRole('button', { name: 'Upgrade' })).toBeVisible();
    await card.getByRole('button', { name: 'Upgrade' }).click();
    await expect(page.getByText('v1.0.0 → v1.1.0')).toBeVisible();

    const drawerUpgrade = page.getByLabel(`Upgrade Shop in ${ws}`);
    await expect(drawerUpgrade).toBeVisible();
    await drawerUpgrade.click();
    await expect.poll(() => installPosts).toBe(1);
    await expect(page.getByText(`${ws} · v1.1.0`)).toBeVisible();
    await expect(page.getByText('v1.0.0 → v1.1.0')).toHaveCount(0);

    await page.getByLabel(`Uninstall Shop from ${ws}`).click();
    await page.locator('.ant-popconfirm').getByRole('button', { name: 'Uninstall' }).click();
    await expect.poll(() => appDeletes).toBe(1);
    await expect(card.getByText('Installed', { exact: true })).toHaveCount(0);

    expect(errs.pageErrors).toEqual([]);
    expect(errs.consoleErrors).toEqual([]);
    expect(errs.responseErrors).toEqual([]);
  });
}