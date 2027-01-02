// Every page, full of data and long names, at the width of a phone and of a desktop.
const { test, expect, ago, HEADER, NOW } = require('./helper');

const LONG = 'a-service-with-quite-a-long-name';
const unix = seconds => NOW / 1000 - seconds;

const header = {
  ...HEADER, setup: true, runbooks: true,
  links: ['Network', 'Monitoring', 'Everything else'].map(name => ({
    name, links: [1, 2, 3].map(n => ({ name: `${name} tool ${n}`, url: `https://tool${n}.example.com/`, note: 'What this one is for, in a few more words than fit' })),
  })),
  alerts: {
    configured: true, ok: true, updated: ago(60), link: 'https://alerts.example.com/', feed: 'ok',
    firing: [
      { name: 'KubePersistentVolumeFillingUp', severity: 'critical', summary: 'A volume has less than three percent of its space left', where: `storage/${LONG}-7d9c5b8f6-x2x4z`, since: ago(7200) },
      { name: 'NodeClockNotSynchronising', severity: 'warning', summary: '', where: 'example-worker-four', since: ago(300) },
    ],
    recent: [
      { id: 'a', time: ago(300), title: 'A notification with a title that is longer than the list is wide', message: 'What it says, which also goes on for a while', priority: 4 },
      { id: 'b', time: ago(9000), message: `https://alerts.example.com/${LONG}/${LONG}` },
    ],
  },
  updates: {
    on: true, tried: true, metricsOk: true, metricsRead: ago(60), checkOk: false, checked: ago(7200),
    ready: [{ app: LONG, current: '2026.11.2', latest: '2026.12.1' }, { app: 'Talos', current: '1.10.2', latest: '1.11.0' }],
    unchecked: [`${LONG}-${LONG}`],
  },
};

const node = (name, more) => ({ name, controlPlane: false, ready: true, cpu: 12, mem: 40, ...more });
const workers = ['one', 'two', 'three', 'four', 'five'].map(n => `example-worker-${n}`);
const reading = (temp, more) => ({ temp, peak: temp + 9, cpu: 33, mem: 61, disk: 48, drive: 'NVMe drive', boot: unix(9 * 86400), ...more });
const points = Array.from({ length: 96 }, (_, i) => ({
  t: unix((95 - i) * 900), latency: 12 + i % 7, latencyMax: 30 + i % 11, loss: i % 20 ? 0 : 12, rx: 4e7 + i * 1e6, tx: 9e6, cpu: 20 + i % 5, mem: 55,
}));
const main = {
  now: ago(0), step: 900, historyConfigured: true, historyOk: true, links: header.links,
  status: { state: 'up', since: ago(86400), lastCheck: ago(20), latency: 12.4 },
  gateway: { configured: true, ok: true, updated: ago(60), rx: 1.2e8, tx: 2e7, cpu: 23, mem: 58, clients: 84, speedTest: { at: ago(20000), down: 941, up: 887, ping: 4 } },
  history: { points, uptime: 99.87, loss: 0.3, outages: [{ start: ago(40000), end: ago(39400) }, { start: ago(70000), end: ago(69000) }] },
  cluster: {
    configured: true, ok: true, updated: ago(60), pods: 80, podsReady: 78, metricsOk: true,
    nodes: [node('example-control-plane', { controlPlane: true }), ...workers.map(n => node(n, n.endsWith('two') ? { ready: false, since: ago(4000) } : {}))],
    readings: {
      'example-control-plane': reading(52), 'example-worker-one': reading(83), 'example-worker-three': reading(61, { boot: unix(3 * 3600) }),
      'example-worker-four': reading(48, { disk: 91 }), 'example-worker-five': { temp: null, peak: null, cpu: null, mem: null, disk: null, boot: null }, storage: reading(44),
    },
    runs: { 'example-worker-one': [LONG, 'photos', 'music', 'notes', 'recipes', 'books', 'maps'], 'example-worker-two': [LONG, 'search'] },
    apps: [{ name: LONG, note: 'A note about what this app is for and who uses it', status: 'partly', mem: 2.4e9 }, { name: 'photos', status: 'up', mem: 9e8 }, { name: 'search', status: 'down', mem: null }],
    memory: { nodes: 5, total: 4.8e10, used: 2.1e10, shares: [{ name: LONG, bytes: 9e9 }, { name: 'photos', bytes: 5e9 }, { name: 'Everything else', bytes: 7e9 }] },
    trouble: [{ namespace: 'a-namespace-with-a-long-name', name: `${LONG}-7d9c5b8f6-x2x4z`, reason: 'CreateContainerConfigError' }],
    tray: { configured: true, ok: true, refused: false, updated: ago(60), slots: ['example-control-plane', ...workers, 'storage', ''].map((device, i) => ({ number: i + 1, device })) },
  },
  repos: ['example/home', `example/${LONG}`].map(name => ({
    name, ok: true, refused: false, updated: ago(60), more: true,
    open: ['network', 'storage', 'monitoring', 'bug'].map((label, i) => ({ number: 120 + i, title: `An issue about ${label} with a title that takes more than one line on a phone`, url: 'https://github.com/example', labels: [label, 'enhancement'], ...(i ? {} : { due: '2026-12-10' }) })),
  })),
  activity: {
    login: 'example', ok: true, refused: false, updated: ago(60), total: 1234,
    days: Array.from({ length: 365 }, (_, i) => ({ date: new Date(NOW - (364 - i) * 86400e3).toISOString().slice(0, 10), count: i % 9, level: i % 5 })),
  },
};

const board = (name, more) => ({ name, model: 'Raspberry Pi 5 Model B', mac: '02:00:00:00:00:01', inCluster: false, ...more });
const setup = {
  installer: { configured: true, ok: true, status: {
    images: { 'pi5.raw': { model: 'Raspberry Pi 5', talos: 'v1.12.0' } },
    job: { name: 'example-board-one', mac: '02:00:00:00:00:01', mode: 'check', state: 'failed', deadline: unix(0), disks: '',
      log: [{ at: unix(900), text: 'Waiting for the Pi to start from the network' }, { at: unix(600), text: `It has several drives: /dev/disk/by-id/${LONG}-${LONG}` }] },
  } },
  scanner: { configured: true, ok: true, status: { running: false, ok: true, finished: ago(3600), lines: [`Added ${LONG}.example.com with the address 192.0.2.17`] } },
  boards: [board('example-board-one'), board(`example-board-${LONG}`, { mac: '02:00:00:00:00:02' }), board('example-worker-one', { mac: '02:00:00:00:00:03', inCluster: true })],
  boardsOk: true, clusterOk: true, netbox: 'https://netbox.example.com/', runbooks: true,
};

const waiting = structuredClone(setup);
Object.assign(waiting.installer.status.job, { name: `example-board-${LONG}`, mode: 'install', state: 'waiting' });

const book = [
  'How to do it, with a link to [another runbook](another-runbook.md) and `some --code` in the text.', '',
  '## Before you start', '', '1. Do this first:', '', '   ```bash',
  `   kubectl --namespace example rollout restart deployment/${LONG} && kubectl --namespace example rollout status deployment/${LONG}`, '   ```', '',
  '2. Then this.', '', '## What can go wrong', '', '| What you see | Why | What to do | How long it takes |', '|---|---|---|---|',
  '| The page says that it cannot be read | `a-long-setting-name-that-does-not-wrap` is missing | Set it, then restart the app | A few minutes |',
].join('\n');
const runbooks = {
  source: 'https://github.com/example/home/blob/main/runbooks/', intro: { name: 'README', title: 'Runbooks', text: 'What to do when something breaks.' },
  books: [{ name: 'a-runbook', title: 'Replace a drive that is failing without losing what is on it', text: book }, { name: 'another-runbook', title: 'Another runbook', text: 'Short.' }],
  changes: [{ name: 'CHANGELOG', title: 'Changes to the lab', text: '### Collected changes — December 14, 2026\n\n#### Improvements\n\n- [ops] Something is better now (#12).' }],
  repos: main.repos,
};

const PAGES = [
  { name: 'the main page', file: 'index.html', answers: { 'api/data': main }, shown: '#squares svg' },
  { name: 'Setup', file: 'setup.html', answers: { 'api/setup': setup }, shown: '#install', before: page => page.getByRole('button', { name: LONG }).click() },
  { name: 'Setup while it waits for a Pi', file: 'setup.html', answers: { 'api/setup': waiting }, shown: '#halt' },
  { name: 'the list of runbooks', file: 'runbooks.html', answers: { 'api/runbooks': runbooks }, shown: '#open-issues' },
  { name: 'a runbook', file: 'runbooks.html#a-runbook', answers: { 'api/runbooks': runbooks }, shown: '#text table' },
];
const WIDTHS = { phone: 375, desktop: 1280 };

// How far the page, or an element, sticks out of the window: 0 if it doesn't.
const sideways = page => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
const outside = box => box.evaluate(e => { const r = e.getBoundingClientRect(); return Math.max(0, -r.left, r.right - document.documentElement.clientWidth); });

for (const [size, width] of Object.entries(WIDTHS)) {
  test.describe(`on a ${size}`, () => {
    test.use({ viewport: { width, height: 800 } });
    for (const { name, file, answers, shown, before } of PAGES) {
      test(`${name} doesn't scroll sideways`, async ({ page, dash }) => {
        await dash.open(file, { 'api/header': header, ...answers });
        await expect(page.locator(shown)).toBeVisible();
        await before?.(page);
        expect(await sideways(page)).toBe(0);
      });
    }
  });
}

test.describe('in the bar on a phone', () => {
  test.use({ viewport: { width: WIDTHS.phone, height: 800 } });
  for (const { name, file, answers } of PAGES) {
    test(`every list on ${name} opens inside the window`, async ({ page, dash }) => {
      await dash.open(file, { 'api/header': header, ...answers });
      const menus = page.locator('#links .menu');
      await expect(menus).toHaveCount(2 + header.links.length); // the bell, updates, then the links
      await expect(page.locator('#updates .count')).toHaveText('2');
      for (const menu of await menus.all()) {
        await menu.locator('> button').click();
        const list = menu.locator('> button + *');
        await expect(list).toBeVisible();
        expect(await outside(list)).toBe(0);
        expect(await sideways(page)).toBe(0);
        await page.keyboard.press('Escape'); // an open list can cover the next button
        await expect(list).toBeHidden();
      }
    });
  }
});
