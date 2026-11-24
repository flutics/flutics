import { test, expect, type Page } from '@playwright/test';

// The configured build (5181) has a waitlist destination, so the modal exists.
// Without one the component renders nothing — same rule as the inline form.
const CONFIGURED = 'http://localhost:5181';
const ENDPOINT = 'https://signup.test/subscribe';

// A pointer leaving through the top edge. Real mouse coordinates cannot go
// negative, so dispatch exactly what the handler listens for.
async function exitIntent(page: Page) {
  await page.evaluate(() => {
    document.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, clientY: -1, relatedTarget: null }));
  });
}

test.describe('exit-intent modal', () => {
  test('opens on exit intent, posts once, and stays dismissed after reload', async ({ page }) => {
    const posted: unknown[] = [];
    await page.route(`${ENDPOINT}**`, async (route) => {
      posted.push(JSON.parse(route.request().postData() || '{}'));
      await route.fulfill({ status: 204, body: '' });
    });

    await page.goto(CONFIGURED);
    await exitIntent(page);

    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog).toHaveAttribute('aria-modal', 'true');
    const heading = dialog.getByRole('heading');
    await expect(heading).toBeVisible();
    // Labelled by the heading, and focus already inside the dialog.
    await expect(dialog).toHaveAccessibleName(await heading.innerText());
    await expect(dialog.getByLabel('Work email')).toBeFocused();

    // A second exit intent while it is open must not multiply anything.
    await exitIntent(page);
    await expect(dialog).toHaveCount(1);

    await dialog.getByLabel('Work email').fill('ceo@example.com');
    await dialog.getByRole('button', { name: /keep me posted/i }).click();
    await expect(dialog.getByRole('status')).toContainText(/on the list/i);
    expect(posted).toEqual([{ email: 'ceo@example.com', source: 'marketing-site' }]);

    // Close, then drop the other flags BEFORE reloading. Order matters: the
    // component reads the signed-up flag while mounting, so clearing it after
    // the reload would leave the modal disarmed for a reason other than the
    // dismissal record — exactly the vacuity this test exists to rule out.
    await dialog.getByRole('button', { name: /^close$/i }).first().click();
    await expect(page.getByRole('dialog')).toHaveCount(0);

    await page.evaluate(() => {
      sessionStorage.clear();
      localStorage.removeItem('flutics-site-signed-up');
      // The dismissal record must survive: it is the only thing under test.
      if (!localStorage.getItem('flutics-site-exit-dismissed')) {
        throw new Error('the dismissal record was never written');
      }
    });
    await page.reload();
    await exitIntent(page);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  // The bug this guards: the mount-time guard alone let the modal open at a
  // visitor who had signed up inline moments earlier.
  test('does not open when the visitor signs up inline after load', async ({ page }) => {
    await page.route(`${ENDPOINT}**`, (route) => route.fulfill({ status: 204, body: '' }));
    await page.goto(CONFIGURED);

    const inline = page.locator('#waitlist');
    await inline.scrollIntoViewIfNeeded();
    await inline.getByLabel('Work email').fill('ceo@example.com');
    await inline.getByRole('button', { name: /join the list/i }).click();
    await expect(inline.getByRole('status')).toContainText(/we will email/i);

    // Same page, no reload: the modal must notice the new flag at fire time.
    await exitIntent(page);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  test('Escape closes it and restores focus', async ({ page }) => {
    await page.goto(CONFIGURED);
    const skip = page.getByRole('link', { name: /skip to content/i });
    await skip.focus();
    await exitIntent(page);

    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(skip).toBeFocused();
  });

  test('does not open when the visitor already signed up inline', async ({ page }) => {
    await page.route(`${ENDPOINT}**`, (route) => route.fulfill({ status: 204, body: '' }));
    // Before the app mounts: the effect reads the flag once.
    await page.addInitScript(() => localStorage.setItem('flutics-site-signed-up', '1'));
    await page.goto(CONFIGURED);

    await exitIntent(page);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  test('unconfigured build renders no modal', async ({ page }) => {
    await page.goto('http://localhost:5182');
    await exitIntent(page);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  // A 503 means no provider is wired up. Telling the visitor to "try again"
  // invites a retry that cannot work.
  test('says signup is not connected when the endpoint is unconfigured', async ({ page }) => {
    await page.route(`${ENDPOINT}**`, (route) =>
      route.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"not configured"}' }),
    );
    await page.goto(CONFIGURED);
    await exitIntent(page);

    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Work email').fill('ceo@example.com');
    await dialog.getByRole('button', { name: /keep me posted/i }).click();
    await expect(dialog.getByRole('status')).toContainText(/not connected in this deployment/i);
    await expect(dialog.getByRole('status')).not.toContainText(/try again/i);
    // It must still be open and focusable: the dialog cannot strand the user.
    await expect(dialog).toBeVisible();
  });
});
