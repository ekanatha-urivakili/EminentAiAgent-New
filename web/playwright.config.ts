import { defineConfig, devices } from '@playwright/test';

// run.sh starts the gateway, the database and the fake model, and shares its network with this process,
// so the app is on localhost. Service workers and passkeys work there without https.
const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };
export default defineConfig({
  testDir: 'e2e',
  timeout: 30_000,
  expect: { timeout: 10_000 }, // the browsers share one model, so a reply can wait for the picture of another test
  workers: 2,
  fullyParallel: true,
  reporter: 'list',
  outputDir: 'test-results',
  use: { baseURL: process.env.BASE_URL ?? 'http://localhost:8080', screenshot: 'only-on-failure', trace: 'retain-on-failure' },
  projects: [
    { name: 'phone', use: { ...devices['iPhone 14'], ...phone } }, // WebKit
    { name: 'phone-chromium', use: { browserName: 'chromium', ...phone } },
    { name: 'desktop', use: { browserName: 'chromium', viewport: { width: 1280, height: 800 } } },
  ],
});
