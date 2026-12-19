import { test, expect, type Page } from '@playwright/test';

const email = process.env.FLUTICS_E2E_EMAIL ?? 'admin@acme.test';
const password = process.env.FLUTICS_E2E_PASSWORD ?? 'flutics-e2e-pass-123';

const overflowPages = ['users', 'groups', 'roles', 'events', 'audit', 'settings/workspace/general'] as const;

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

async function assertNoOverflow(page: Page) {
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1),
  ).toBe(true);
}

for (const viewport of [
  { width: 1280, height: 800 },
  { width: 390, height: 844 },
] as const) {
  test(`admin workflows at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    const errs = wireErrors(page);
    await page.setViewportSize(viewport);
    const ws = await signIn(page);
    const base = `/w/${ws}/`;
    const runId = Date.now();

    await page.goto(base + 'users');
    await page.waitForLoadState('networkidle');
    await page.getByPlaceholder('Search users').fill(email.split('@')[0]);
    await expect(page.locator('tbody tr').filter({ hasText: email })).toBeVisible();

    await page.getByRole('button', { name: 'Add user' }).first().click();
    const newEmail = `e2e-user-${runId}@acme.test`;
    await page.getByLabel('Email').fill(newEmail);
    await page.getByLabel('Initial password').fill('short');
    await page.getByRole('button', { name: 'Add user' }).last().click();
    await expect(page.getByRole('status')).toContainText('8 characters');

    await page.getByLabel('Email').fill(newEmail);
    await page.getByLabel('Name').fill(`E2E ${runId}`);
    await page.getByLabel('Initial password').fill('valid-pass-1');
    await page.getByRole('button', { name: 'Add user' }).last().click();
    await expect(page.getByRole('status')).toContainText('added');
    await page.getByRole('button', { name: 'Cancel' }).click({ timeout: 2000 }).catch(() => {});

    await page.getByPlaceholder('Search users').fill(newEmail);
    const userRow = page.locator('tbody tr').filter({ hasText: newEmail });
    await userRow.getByRole('button', { name: '•••' }).click();
    await page.getByRole('menuitem', { name: 'Remove from workspace' }).click();
    await page.locator('.ant-modal-confirm').getByRole('button', { name: 'Remove' }).click();
    await expect(page.getByRole('status')).toContainText('removed');

    await page.goto(base + 'groups');
    await page.waitForLoadState('networkidle');
    const groupName = `e2e-grp-${runId}`;
    await page.getByRole('button', { name: 'New group' }).click();
    await page.locator('.ant-drawer').getByLabel('Name').fill(groupName);
    await page.locator('.ant-drawer').getByRole('button', { name: 'Create group' }).click();
    await expect(page.getByRole('status')).toContainText('created');

    await page.getByRole('button', { name: 'New group' }).click();
    await page.locator('.ant-drawer').getByLabel('Name').fill(groupName);
    await page.locator('.ant-drawer').getByRole('button', { name: 'Create group' }).click();
    await expect(page.getByRole('status')).toContainText('already exists');
    await page.locator('.ant-drawer').getByRole('button', { name: 'Cancel' }).click();

    await page.goto(base + 'roles');
    await page.waitForLoadState('networkidle');
    const roleName = `e2e-role-${runId}`;
    await page.getByRole('button', { name: 'New role' }).click();
    await page.getByLabel('Name').fill(roleName);
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByRole('status')).toContainText('created');

    // Assign the role to the group via the API, then deleting it must be refused (409).
    const setGroupRole = (assign: boolean) =>
      page.evaluate(
        async ({ ws, groupName, roleName, assign }) => {
          const j = async (path: string, init?: RequestInit) => (await fetch('/api/v1' + path, init)).json();
          const me = await j('/me');
          const groups = await j(`/workspaces/${ws}/groups`);
          const roles = await j(`/workspaces/${ws}/roles`);
          const gid = groups.find((g: { name: string }) => g.name === groupName).id;
          const rid = roles.find((r: { name: string }) => r.name === roleName).id;
          const res = await fetch(`/api/v1/workspaces/${ws}/groups/${gid}/roles`, {
            method: 'PUT',
            headers: { 'content-type': 'application/json', 'X-CSRF-Token': me.csrf_token },
            body: JSON.stringify({ roles: assign ? [rid] : [] }),
          });
          return res.status;
        },
        { ws, groupName, roleName, assign },
      );
    expect(await setGroupRole(true)).toBe(200);
    const openRoleDelete = async () => {
      await page.reload();
      await page.getByRole('button', { name: roleName }).click();
      await page.locator('.ant-modal').getByRole('button', { name: 'Delete', exact: true }).click();
      await page.locator('.ant-popconfirm').getByRole('button', { name: 'Delete', exact: true }).click();
    };
    await openRoleDelete();
    await expect(page.getByRole('status')).toContainText('still assigned');
    await expect(page.locator('.ant-modal')).toBeVisible();
    await page.locator('.ant-modal').getByRole('button', { name: 'Cancel' }).click();

    expect(await setGroupRole(false)).toBe(200);
    await openRoleDelete();
    await expect(page.getByRole('status')).toContainText('deleted');

    await page.goto(base + 'audit');
    await page.waitForLoadState('networkidle');
    const firstLink = page.locator('.tbl tbody tr:not(.empty-row) a').first();
    await expect(firstLink).toBeVisible();
    await firstLink.click();
    await expect(page).toHaveURL(new RegExp(`/w/${ws}/audit/\\d+`));
    await expect(page.locator('.ant-drawer')).toBeVisible();
    await page.locator('.ant-drawer-close').click();
    await expect(page).toHaveURL(new RegExp(`/w/${ws}/audit/?$`));

    await page.getByPlaceholder('Actor').fill(`nonsense-${runId}`);
    await expect(page.getByText('No entries match these filters')).toBeVisible({ timeout: 15_000 });

    await page.goto(base + 'events');
    await page.waitForLoadState('networkidle');
    await page.getByPlaceholder('Search', { exact: true }).fill(`nonsense-${runId}`);
    await expect(page.getByText('No events match these filters')).toBeVisible({ timeout: 15_000 });

    for (const p of overflowPages) {
      await page.goto(base + p);
      await page.waitForLoadState('networkidle');
      await assertNoOverflow(page);
    }

    expect(errs.pageErrors).toEqual([]);
    // The flow deliberately triggers one 400 (short password) and one 409 (duplicate group).
    expect(errs.consoleErrors.filter((e) => !/status of (400|409)/.test(e))).toEqual([]);
    expect(errs.responseErrors.filter((e) => !/^(400|409) /.test(e))).toEqual([]);
  });
}