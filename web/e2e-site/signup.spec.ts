import { test, expect } from '@playwright/test';

// 5181 is built with a waitlist destination, 5182 without. The two states are
// build-time constants, so both builds exist (see playwright.site.config.ts).
const CONFIGURED = 'http://localhost:5181';
const UNCONFIGURED = 'http://localhost:5182';
const ENDPOINT = 'https://signup.test/subscribe';

test.describe('waitlist signup', () => {
  test('configured: sends exactly one request, and never an error with a thank-you', async ({ page }) => {
    const posted: unknown[] = [];
    await page.route(`${ENDPOINT}**`, async (route) => {
      posted.push(JSON.parse(route.request().postData() || '{}'));
      await route.fulfill({ status: 204, body: '' });
    });

    await page.goto(CONFIGURED);
    const section = page.locator('#waitlist');
    await section.scrollIntoViewIfNeeded();
    await expect(section.getByRole('heading', { name: /waiting list/i })).toBeVisible();

    const email = section.getByLabel('Work email');
    const submit = section.getByRole('button', { name: /join the list/i });

    // Empty address: reported inline, focus moved there, nothing sent.
    await submit.click();
    await expect(section.getByText(/enter an email address/i)).toBeVisible();
    await expect(email).toBeFocused();
    expect(posted).toHaveLength(0);

    // A filled honeypot is a bot: success screen, nothing sent — and the error
    // raised by the attempt above must be gone. Asserting only the success
    // message would pass even if the stale error survived beside it.
    await page.locator('#waitlist .hp input').fill('bot', { force: true });
    await email.fill('ceo@example.com');
    await submit.click();
    await expect(section.getByRole('status')).toContainText(/we will email/i);
    await expect(section.locator('.field-error')).toHaveCount(0);
    await expect(email).not.toHaveAttribute('aria-invalid', 'true');
    expect(posted).toHaveLength(0);

    // The real path: one POST, exact payload.
    await page.reload();
    const again = page.locator('#waitlist');
    await again.scrollIntoViewIfNeeded();
    await again.getByLabel('Work email').fill('ceo@example.com');
    await again.getByRole('button', { name: /join the list/i }).click();
    await expect(again.getByRole('status')).toContainText(/we will email/i);
    expect(posted).toEqual([{ email: 'ceo@example.com', source: 'marketing-site' }]);
  });

  test('unconfigured: renders no form, so an address cannot be collected', async ({ page }) => {
    const posts: string[] = [];
    page.on('request', (r) => {
      if (r.method() !== 'GET') posts.push(r.method() + ' ' + r.url());
    });

    await page.goto(UNCONFIGURED);
    const section = page.locator('#waitlist');
    await section.scrollIntoViewIfNeeded();

    // The whole point of the fix: no field to type into.
    await expect(section.locator('form')).toHaveCount(0);
    await expect(section.locator('input[type="email"]')).toHaveCount(0);
    await expect(section.getByRole('button', { name: /join the list/i })).toHaveCount(0);
    // Assert the status line itself, not the lead copy, so this keeps checking
    // the unconfigured state rather than any sentence that happens to match.
    await expect(section.locator('.form-status')).toContainText(/not connected in this deployment/i);
    expect(posts).toEqual([]);
  });
});
