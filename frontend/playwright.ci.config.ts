import { defineConfig, devices } from '@playwright/test'

/**
 * The browser tests CI runs, against the Go binary and a made-up GitHub.
 * Start it with scripts/browser-tests.sh, which sets both addresses.
 *
 * LEFT OUT, and still run by hand with playwright.config.ts:
 *  - visual.spec.ts and modes.spec.ts compare screenshots taken on macOS. Linux
 *    draws text differently, so they would fail with nothing wrong.
 *  - axe.spec.ts counts the old templated dashboard's violations on a saved copy
 *    of it. The React pages have their own axe tests, which do run here.
 *
 * SKIPS AND KNOWN FAILURES are listed in e2e/ci-summary.mjs, which decides
 * whether the run passes: a skip or a failure that isn't listed fails it, and so
 * does a listed one that no longer happens.
 */
export default defineConfig({
  testDir: './e2e',
  testIgnore: ['visual.spec.ts', 'modes.spec.ts', 'axe.spec.ts'],
  workers: 1,
  fullyParallel: false,
  forbidOnly: true,
  retries: 0,
  reporter: [['list'], ['json', { outputFile: 'test-results/ci.json' }]],
  use: {
    ...devices['Desktop Chrome'],
    baseURL: process.env.HG_BASE_URL,
    deviceScaleFactor: 1,
    colorScheme: 'dark',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'desktop-1400', use: { viewport: { width: 1400, height: 1000 } } },
    // Three suites check for sideways scrolling only under this project's name.
    {
      name: 'mobile-390',
      testMatch: ['alerts.spec.ts', 'feed.spec.ts', 'help.spec.ts'],
      grep: /overflow/i,
      use: { viewport: { width: 390, height: 844 } },
    },
  ],
})
