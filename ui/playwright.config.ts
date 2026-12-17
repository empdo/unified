import { defineConfig, devices } from '@playwright/test'
import { freePort } from './e2e/ports'

// A free web port and a free torrent port for the scratch unified (see
// e2e/global-setup.ts). Workers load this file again, so the choice is kept
// in the environment, which they inherit.
process.env.E2E_WEB_PORT ??= String(await freePort())
process.env.E2E_TORRENT_PORT ??= String(await freePort())
const baseURL = `http://127.0.0.1:${process.env.E2E_WEB_PORT}/`

// Phone and desktop are equal (PRODUCT.md), so every role runs on both.
const sizes = {
  desktop: devices['Desktop Chrome'],
  phone: { ...devices['Pixel 7'] },
}

export default defineConfig({
  testDir: './e2e',
  outputDir: './test-results',
  globalSetup: './e2e/global-setup.ts',
  // One server holds everything, and the tests only read from it.
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : [['list']],
  use: { baseURL, trace: 'retain-on-failure', screenshot: 'only-on-failure' },
  projects: [
    // Signs each role in once and keeps the browser's cookies for its tests.
    { name: 'setup', testMatch: /auth\.setup\.ts/, use: sizes.desktop },
    ...Object.entries(sizes).flatMap(([size, device]) =>
      (['admin', 'jellyfin-admin', 'member'] as const).map((role) => ({
        name: `${role}-${size}`,
        testMatch: `**/${role}.spec.ts`,
        dependencies: ['setup'],
        use: { ...device, storageState: `e2e/.auth/${role}.json` },
      })),
    ),
  ],
})
