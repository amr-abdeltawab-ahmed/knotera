import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: 'e2e',
  workers: 1, // the second test signs in with the first one's account
  timeout: 60_000,
  expect: { timeout: 10_000 },
  use: { baseURL: process.env.BASE_URL, viewport: { width: 1440, height: 850 }, screenshot: 'only-on-failure' },
  outputDir: process.env.E2E_OUTPUT ?? 'test-results',
})
