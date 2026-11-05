import { test, expect } from '@playwright/test';

const SITE = 'http://localhost:5181';

test('captures the public product page', async ({ page }) => {
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  page.on('pageerror', (error) => pageErrors.push(error.message));
  page.on('console', (message) => {
    if (message.type() === 'error' && !/favicon/i.test(message.text())) consoleErrors.push(message.text());
  });

  await page.goto(SITE);
  await expect(page.getByRole('heading', { name: /Internal apps as code/i })).toBeVisible();
  await page.waitForTimeout(600); // let the entrance animations settle

  await page.screenshot({ path: '../docs/screenshots/25-public-site-hero.png' });
  await page.screenshot({ path: '../docs/screenshots/23-public-site.png', fullPage: true });

  const product = page.locator('#product');
  await product.scrollIntoViewIfNeeded();
  await expect(product.getByRole('heading', { name: /From manifest to a governed app/i })).toBeVisible();
  await product.screenshot({ path: '../docs/screenshots/24-public-site-product.png' });

  expect(pageErrors).toEqual([]);
  expect(consoleErrors).toEqual([]);
});
