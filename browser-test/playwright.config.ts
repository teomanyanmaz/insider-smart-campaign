import { defineConfig } from '@playwright/test'

// Sending to everyone takes about 45 seconds, so that a consent can be withdrawn in between.
export default defineConfig({
  testMatch: '*.spec.ts',
  timeout: 180_000,
  expect: { timeout: 15_000 },
  reporter: 'list',
  use: { testIdAttribute: 'data-test', baseURL: process.env.APP_URL, viewport: { width: 1280, height: 900 } },
})
