import { defineConfig } from '@playwright/test';

// Screenshots of the public marketing site. Builds site/ and serves the result
// with `vite preview`, so the capture matches what deploys.
//
// Two servers, two builds. `VITE_WAITLIST_ENDPOINT` is baked in at build time,
// so the configured and unconfigured states cannot both exist in one build.
// Both build outside dist/, so running the suite can never leave the test
// endpoint baked into the directory the deploy uploads.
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
  webServer: [
    {
      command: 'npm run build -- --outDir dist-e2e-conf && npm run preview -- --outDir dist-e2e-conf --port 5181 --strictPort',
      cwd: '../site',
      url: 'http://localhost:5181',
      // Reuse is a local convenience only. In CI a leftover server from an
      // earlier build would be tested instead of this commit — the same class
      // of vacuity the two builds exist to prevent.
      reuseExistingServer: !process.env.CI,
      timeout: 120_000,
      // The signup spec asserts the posted request, so the build needs a
      // destination. It is intercepted in the test; nothing leaves the machine.
      env: { VITE_WAITLIST_ENDPOINT: 'https://signup.test/subscribe' },
    },
    {
      // The unconfigured build: no form, nothing collected.
      command:
        'npm run build -- --outDir dist-e2e-unconf && npm run preview -- --outDir dist-e2e-unconf --port 5182 --strictPort',
      cwd: '../site',
      url: 'http://localhost:5182',
      reuseExistingServer: !process.env.CI,
      timeout: 120_000,
      env: { VITE_WAITLIST_ENDPOINT: '' },
    },
  ],
});
