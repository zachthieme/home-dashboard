// Opens the real page files with made-up answers from the dashboard's API.
// Nothing leaves the test: a request without an answer fails it.
const fs = require('fs');
const path = require('path');
const { test: base, expect } = require('@playwright/test');

const STATIC = path.join(__dirname, '../../internal/web/static');
const TYPES = { '.css': 'text/css', '.html': 'text/html', '.js': 'text/javascript', '.svg': 'image/svg+xml', '.woff2': 'font/woff2' };
const HOST = 'http://dashboard.test/';
const NOW = new Date('2026-12-15T18:30:00Z'); // what the page's clock says; it stands still

// ago(90) is the time 90 seconds before NOW, as the API writes it.
const ago = seconds => new Date(NOW - seconds * 1000).toISOString();

// What /api/header says when there's nothing in the bar but the links home.
const HEADER = { now: ago(0), links: [], alerts: { configured: false, ok: false, firing: [], recent: null }, setup: false, runbooks: false };

const test = base.extend({
  // dash.open('setup.html', { 'api/setup': {...} }) opens a page. An answer is
  // what to send as JSON, with status 200, or a function of the request. The
  // function returns what to send, such as { status, json }, or null to fail
  // the request as if the dashboard weren't there. Only a function can fail a
  // request or send an error: a plain null is sent as JSON, as a successful
  // answer of null, and so is { status: 500, json: ... } unless a function
  // returns it.
  // Calling dash.answer changes one while the page is open.
  // dash.sent lists what the page posted, as { path, body }.
  dash: async ({ page }, use) => {
    const wrong = [], sent = [];
    const answers = {
      'api/header': HEADER,
      'api/stream': () => ({ contentType: 'text/event-stream', body: 'retry: 3600000\n\n' }), // says nothing
    };
    page.on('pageerror', e => wrong.push(`script error: ${e}`));
    await page.clock.setFixedTime(NOW);
    await page.context().route('**/*', async route => {
      const request = route.request(), url = new URL(request.url()), name = url.pathname.slice(1);
      if (url.href.startsWith(HOST)) {
        if (request.method() === 'POST') sent.push({ path: name, body: request.postDataJSON() });
        if (Object.hasOwn(answers, name)) {
          const answer = answers[name];
          const reply = typeof answer === 'function' ? await answer(request) : { json: answer };
          return reply ? route.fulfill(reply) : route.abort();
        }
        const file = path.join(STATIC, name || 'index.html');
        if (!name.startsWith('api/') && fs.existsSync(file)) return route.fulfill({ body: fs.readFileSync(file), contentType: TYPES[path.extname(file)] });
      }
      wrong.push(`no answer for ${request.method()} ${request.url()}`);
      return route.abort();
    });
    await use({
      sent,
      answer: (name, value) => { answers[name] = value; },
      open: async (file, given = {}) => {
        Object.assign(answers, given);
        await page.goto(HOST + file);
        await page.evaluate(() => document.fonts.ready);
      },
    });
    expect(wrong, 'script errors, and requests the test has no answer for').toEqual([]);
  },
});

module.exports = { test, expect, ago, HEADER, NOW };
