import { defineConfig } from '@playwright/test';

// Screenshots of the public marketing site. Builds site/ and serves dist/ with
// `vite preview`, so the capture matches what deploys.
export default defineConfig({
  testDir: './e2e-site',
  timeout: 90_000,
  fullyParallel: false,
  retries: 0,
  reporter: [['list']],
  use: {
    viewport: { width: 1440, height: 1000 },
    colorScheme: 'light',
    reducedMotion: 'reduce',
    trace: 'retain-on-failure',
  },
  webServer: {
    command: 'npm run build && npm run preview -- --port 5181 --strictPort',
    cwd: '../site',
    url: 'http://localhost:5181',
    reuseExistingServer: true,
    timeout: 120_000,
  },
});
