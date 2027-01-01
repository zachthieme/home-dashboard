// Tests of the pages in a real browser: make test-pages.
const fs = require('fs');
const { chromium, defineConfig } = require('@playwright/test');

// CHROMIUM if it's set, else the system's, else the one Playwright downloads.
function browser() {
  const path = process.env.CHROMIUM || ['/usr/bin/chromium', chromium.executablePath()].find(p => fs.existsSync(p));
  if (path && fs.existsSync(path)) return path;
  throw new Error(process.env.CHROMIUM ? `CHROMIUM is ${process.env.CHROMIUM}, which isn't there.`
    : 'The page tests need Chromium. Install it, run "npx playwright install chromium", or set CHROMIUM to its path.');
}

module.exports = defineConfig({
  testDir: 'tests/pages',
  fullyParallel: true,
  workers: 4, // several agents can run these at once on one machine
  forbidOnly: true,
  reporter: 'list',
  timeout: 15_000,
  use: {
    launchOptions: { executablePath: browser() },
    locale: 'en-US',
    timezoneId: 'America/New_York',
  },
});
