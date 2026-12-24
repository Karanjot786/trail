import { defineConfig } from '@playwright/test';

// CI runs Chromium. E2E_ALL=1 adds Firefox and WebKit (install them first:
// npx playwright install firefox webkit); run it before a tracker release.
const engines = process.env.E2E_ALL ? (['chromium', 'firefox', 'webkit'] as const) : (['chromium'] as const);

export default defineConfig({
  testDir: './test',
  testMatch: 'smoke.spec.ts',
  fullyParallel: true,
  reporter: 'list',
  use: { baseURL: 'http://127.0.0.1:4173' },
  projects: engines.map((browserName) => ({ name: browserName, use: { browserName } })),
  webServer: {
    command: 'node test/server.mjs',
    url: 'http://127.0.0.1:4173/index.html',
    reuseExistingServer: false,
  },
});
