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

  test(`bundle update badge and auto-update source at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    const errs = wireErrors(page);
    await page.setViewportSize(viewport);
    const ws = await signIn(page);
    await page.route('**/api/v1/org/marketplace/listings', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          listings: [
            {
              publisher: 'pub', slug: 'suite', name: 'Suite', kind: 'bundle', latest_version: '2.0.0',
              apps: [{ publisher: 'pub', slug: 'a', version: '2.0.0' }, { publisher: 'pub', slug: 'b', version: '2.0.0' }],
              installed: true, update_available: true, update_count: 2,
            },
          ],
        }),
      });
    });
    await page.goto(`/w/${ws}/settings/org/marketplace`);
    const card = page.locator('.ac').filter({ hasText: 'Suite' });
    await expect(card.getByText('2 updates')).toBeVisible();
    await expect(card.getByText('Installed', { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1)).toBe(true);

    const slug = 'mp-shop';
    await page.route(`**/api/v1/w/*/apps/${slug}`, async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ slug, name: 'Shop', kind: 'app', version: '1.0.0', manifest: {}, can_manage: true, imports: [], exports: [], versions: [] }),
      });
    });
    await page.route('**/apps/*/auto-update', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ marketplace: true, value: 'inherit', effective: 'on', source: 'workspace' }),
      });
    });
    await page.goto(`/w/${ws}/catalog/${slug}`);
    await expect(page.getByText('on · workspace')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1)).toBe(true);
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
      if (req.method() === 'GET' && path.endsWith('/groups')) {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ groups: [{ name: 'Finance Approvers', exists: false }, { name: 'Ops', exists: true }] }),
        });
        return;
      }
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
    await expect(page.locator('#ws-switcher-menu .mi').first()).toBeVisible();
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
    await expect(page.getByText('Finance Approvers')).toBeVisible();
    await expect(page.getByText('Exists', { exact: true })).toBeVisible();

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

  test(`marketplace per-workspace actions at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    const errs = wireErrors(page);
    await page.setViewportSize(viewport);
    const ws = await signIn(page);

    await page.route('**/api/v1/me', async (route) => {
      if (route.request().method() !== 'GET' || !route.request().url().endsWith('/api/v1/me')) {
        await route.continue();
        return;
      }
      const response = await route.fetch();
      const me = (await response.json()) as {
        workspaces: { slug: string; name: string; permissions?: string[]; org?: string }[];
      };
      // Sign-in lands on the user's default workspace, which is not necessarily workspaces[0].
      const base = me.workspaces.find((w) => w.slug === ws) ?? me.workspaces[0];
      me.workspaces = [
        {
          ...base,
          permissions: ['apps:read', 'apps:create', 'apps:update', 'apps:delete', 'workspaces:update'],
        },
        {
          ...base,
          slug: 'ws-mk-b',
          name: 'MK B',
          permissions: ['apps:read'],
        },
      ];
      await route.fulfill({ response, json: me });
    });

    const publisher = 'pub';
    const slug = 'perms-app';
    const detailBody = {
      listing: {
        slug,
        kind: 'app',
        name: 'Perms App',
        publisher: { slug: publisher, display_name: 'Publisher' },
        versions: [{ version: '2.0.0' }, { version: '1.0.0' }],
      },
      installed: [
        { workspace: ws, version: '1.0.0' },
        { workspace: 'ws-mk-b', version: '1.0.0' },
      ],
      update_available: true,
    };

    await page.route('**/api/v1/org/marketplace/**', async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      if (req.method() === 'GET' && path.endsWith('/groups')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: '{"groups":[]}' });
        return;
      }
      if (req.method() === 'GET' && /\/listings\/[^/]+\/[^/]+$/.test(path)) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(detailBody) });
        return;
      }
      if (req.method() === 'GET' && path.endsWith('/listings')) {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            listings: [
              {
                publisher,
                slug,
                name: 'Perms App',
                kind: 'app',
                latest_version: '2.0.0',
                update_available: true,
              },
            ],
          }),
        });
        return;
      }
      await route.fulfill({ status: 404, body: 'unmocked marketplace route' });
    });

    await page.route('**/api/v1/me/notifications', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ notifications: [], unread: 0 }),
      });
    });

    await page.goto(`/w/${ws}/settings/org/marketplace`);
    await expect(page.getByRole('heading', { name: 'Marketplace' })).toBeVisible();
    await page.locator('.ac').filter({ hasText: 'Perms App' }).click();
    const drawer = page.locator('.ant-drawer');
    await expect(drawer.getByText(`${ws} · v1.0.0`)).toBeVisible();
    await expect(drawer.getByLabel(`Upgrade Perms App in ${ws}`)).toBeVisible();
    await expect(drawer.getByLabel(`Uninstall Perms App from ${ws}`)).toBeVisible();
    await expect(drawer.getByLabel('Upgrade Perms App in ws-mk-b')).toHaveCount(0);
    await expect(drawer.getByLabel('Uninstall Perms App from ws-mk-b')).toHaveCount(0);

    expect(errs.pageErrors).toEqual([]);
    expect(errs.consoleErrors).toEqual([]);
    expect(errs.responseErrors).toEqual([]);
  });

  test(`marketplace bundle uninstall at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    const errs = wireErrors(page);
    await page.setViewportSize(viewport);
    const ws = await signIn(page);

    const publisher = 'pub';
    const bundleSlug = 'suite';
    let deleteCalls: { workspace: string; slug: string }[] = [];
    let removed = new Set<string>();
    let failSecond = false;

    const bundleDetail = () => ({
      listing: {
        slug: bundleSlug,
        kind: 'bundle',
        name: 'Suite',
        publisher: { slug: publisher, display_name: 'Publisher' },
        versions: [
          {
            version: '1.0.0',
            apps: [
              { publisher, slug: 'member-a', version: '1.0.0' },
              { publisher, slug: 'member-b', version: '1.0.0' },
            ],
          },
        ],
      },
      bundle_installed: (() => {
        const apps = ['member-a', 'member-b']
          .filter((a) => !removed.has(a))
          .map((a) => ({ publisher, slug: a, version: '1.0.0' }));
        return apps.length ? [{ workspace: ws, apps }] : [];
      })(),
    });

    await page.route('**/api/v1/org/marketplace/**', async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      if (req.method() === 'GET' && path.endsWith('/groups')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: '{"groups":[]}' });
        return;
      }
      if (req.method() === 'GET' && /\/listings\/[^/]+\/[^/]+$/.test(path)) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(bundleDetail()) });
        return;
      }
      if (req.method() === 'GET' && path.endsWith('/listings')) {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            listings: [{ publisher, slug: bundleSlug, name: 'Suite', kind: 'bundle', latest_version: '1.0.0' }],
          }),
        });
        return;
      }
      await route.fulfill({ status: 404, body: 'unmocked marketplace route' });
    });

    await page.route('**/api/v1/w/*/apps/*', async (route) => {
      if (route.request().method() !== 'DELETE') {
        await route.continue();
        return;
      }
      const m = new URL(route.request().url()).pathname.match(/\/w\/([^/]+)\/apps\/([^/]+)/);
      const w = m?.[1] ?? '';
      const app = m?.[2] ?? '';
      deleteCalls.push({ workspace: w, slug: app });
      if (failSecond && app === 'member-b') {
        await route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ message: 'nope' }) });
        return;
      }
      removed.add(app);
      await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    });

    await page.route('**/api/v1/me/notifications', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ notifications: [], unread: 0 }),
      });
    });

    const runUninstall = async () => {
      deleteCalls = [];
      removed = new Set();
      await page.goto(`/w/${ws}/settings/org/marketplace`);
      await page.locator('.ac').filter({ hasText: 'Suite' }).click();
      const drawer = page.locator('.ant-drawer');
      await drawer.getByLabel(`Uninstall bundle from ${ws}`).click();
      await page.locator('.ant-popconfirm').getByRole('button', { name: 'Uninstall' }).click();
      return drawer;
    };

    let drawer = await runUninstall();
    await expect.poll(() => deleteCalls.length).toBe(2);
    await expect(drawer.getByLabel(`Uninstall bundle from ${ws}`)).toHaveCount(0);

    failSecond = true;
    drawer = await runUninstall();
    await expect.poll(() => deleteCalls.length).toBe(2);
    await expect(page.getByText('Some apps could not be uninstalled')).toBeVisible();
    await expect(page.getByText('member-b:')).toBeVisible();
    await expect(drawer.getByLabel(`Uninstall bundle from ${ws}`)).toBeVisible(); // member-b remains

    expect(errs.pageErrors).toEqual([]);
    expect(errs.responseErrors).toEqual([`500 DELETE ${new URL(page.url()).origin}/api/v1/w/${ws}/apps/member-b`]);
  });
}