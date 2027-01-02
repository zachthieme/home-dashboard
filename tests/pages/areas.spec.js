// The row of areas under "Open issues": it fits the window, however many areas
// a repo has and however long their names, and looks as before where it fits.
const { test, expect, ago, NOW } = require('./helper');

const unix = seconds => NOW / 1000 - seconds;

// The main page with only one repo's issues in it. Each area is [label, count],
// and "bug" is a kind of issue, not an area, so its issues go under "Other".
const withAreas = areas => ({
  now: ago(0), step: 900, historyConfigured: true, historyOk: true, links: [],
  status: { state: 'up', since: ago(86400), lastCheck: ago(20), latency: 12 },
  gateway: { configured: false, ok: false },
  history: { points: [{ t: unix(0), latency: 12, latencyMax: 20, loss: 0, rx: 4e7, tx: 9e6, cpu: 20, mem: 55 }], uptime: 100, loss: 0, outages: [] },
  cluster: { configured: false, ok: false },
  activity: { login: 'example', ok: true, refused: false, updated: ago(60), total: 0, days: [] },
  repos: [{
    name: 'example/home', ok: true, refused: false, updated: ago(60), more: false,
    open: areas.flatMap(([label, count], a) => Array.from({ length: count }, (_, i) => ({
      number: 100 * (a + 1) + i, title: `Issue ${i + 1} about ${label}`, url: 'https://github.com/example', labels: [label],
    }))),
  }],
});

const SIX = [['network', 6], ['storage', 5], ['monitoring', 4], ['power', 3], ['backup', 2], ['bug', 1]];
const TEN = [...SIX.slice(0, 5), ['printers', 2], ['cameras', 1], ['lights', 1], ['heating', 1], ['bug', 1]];
const LONG_NAME = [['network', 4], ['storage', 3], ['monitoring', 2], ['authentication', 1]];
const CROWDED = { 'six areas': SIX, 'ten areas': TEN, 'four areas, one with a long name': LONG_NAME };

const sideways = page => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

const open = async (page, dash, areas) => {
  await dash.open('index.html', { 'api/data': withAreas(areas) });
  await expect(page.locator('.parts button')).toHaveCount(areas.length);
};

// How far each area's button sticks out of the window, and how far its name
// sticks out of the button: all 0 if everything fits.
const overhangs = page => page.locator('.parts button').evaluateAll(buttons => buttons.map(b => {
  const box = b.getBoundingClientRect(), name = b.querySelector('span').getBoundingClientRect(), width = document.documentElement.clientWidth;
  return {
    name: b.querySelector('span').textContent,
    outOfWindow: Math.max(0, -box.left, box.right - width),
    outOfButton: Math.max(0, box.left - name.left, name.right - box.right),
  };
}));

// Where each area's colour bar and name are, in pixels from the top left of
// the row of areas. A name is measured by a Range over its text, not by its
// <span>'s box, which can change size although the text doesn't move.
const placed = page => page.locator('.parts button').evaluateAll(buttons => buttons.map(b => {
  const row = b.parentElement.getBoundingClientRect(), box = b.getBoundingClientRect(), bar = b.querySelector('i').getBoundingClientRect();
  const text = document.createRange();
  text.selectNodeContents(b.querySelector('span'));
  const name = text.getBoundingClientRect();
  return {
    label: b.querySelector('span').textContent,
    button: { top: box.top - row.top, bottom: box.bottom - row.top, height: box.height },
    bar: { left: bar.left - row.left, top: bar.top - row.top, width: bar.width, height: bar.height },
    name: { left: name.left - row.left, top: name.top - row.top, lines: Math.round(name.height / 19) }, // a line of text is 19 pixels high
  };
}));

for (const width of [320, 375]) {
  test.describe(`at ${width} pixels`, () => {
    test.use({ viewport: { width, height: 800 } });

    for (const [what, areas] of Object.entries(CROWDED)) {
      test(`${what} fit the window`, async ({ page, dash }) => {
        await open(page, dash, areas);
        expect(await sideways(page)).toBe(0);
        for (const o of await overhangs(page)) expect(o, o.name).toMatchObject({ outOfWindow: 0, outOfButton: 0 });
      });
    }
  });
}

// Where everything fits on one row, the row looks as it did before it could
// wrap. The widths and heights were measured on the styles before #17.
const ONE_ROW = [
  { width: 375, areas: [['network', 4], ['storage', 3], ['monitoring', 2], ['bug', 1]], widths: [84, 84, 84, 84], height: 71.5 },
  { width: 375, areas: [['network', 1], ['storage', 1], ['monitoring', 1], ['bug', 1]], widths: [84, 84, 84, 84], height: 71.5 },
  { width: 1280, areas: [['network', 20], ['storage', 1], ['monitoring', 1], ['power', 1], ['backup', 1], ['bug', 1]], widths: [742.6, 84, 84, 84, 84, 84], height: 71.5 },
  { width: 1280, areas: [['network', 4], ['storage', 3], ['monitoring', 2], ['bug', 1]], widths: [467.5, 350.6, 233.7, 116.9], height: 49.75 },
];

for (const { width, areas, widths, height } of ONE_ROW) {
  const counts = areas.map(a => a[1]).join(', ');
  test.describe(`at ${width} pixels`, () => {
    test.use({ viewport: { width, height: 800 } });

    test(`${areas.length} areas with ${counts} issues stay on one row, as wide as before`, async ({ page, dash }) => {
      await open(page, dash, areas);
      const boxes = await page.locator('.parts button').evaluateAll(buttons => buttons.map(b => b.getBoundingClientRect().toJSON()));
      for (const [n, box] of boxes.entries()) {
        expect(box.top, `the top of area ${n + 1}`).toBe(boxes[0].top);
        expect(box.height, `the height of area ${n + 1}`).toBe(height);
        expect(Math.abs(box.width - widths[n]), `how much the width of area ${n + 1} changed`).toBeLessThanOrEqual(1);
        if (n) expect(box.left - boxes[n - 1].right, `the gap before area ${n + 1}`).toBeCloseTo(3, 1);
      }
    });
  });
}

test.describe('at 375 pixels', () => {
  test.use({ viewport: { width: 375, height: 800 } });

  test('the last of six areas is on the second row, and opens its issues', async ({ page, dash }) => {
    await open(page, dash, SIX);
    const first = page.locator('.parts button').first(), last = page.getByRole('button', { name: 'Other 1' });
    expect((await last.boundingBox()).y).toBeGreaterThan((await first.boundingBox()).y);
    await last.click();
    await expect(last).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator('#repos h4').last()).toHaveText('Other');
    await expect(page.locator('#repos .found li a')).toHaveText(['Issue 1 about bug']);
    expect(await sideways(page)).toBe(0);
  });

  // A button is as tall as the tallest in its row, and its bar is at its top,
  // with its name 7 pixels below the bar, as where every name fits on one line.
  test('in a row where some names take two lines, the bars and names line up', async ({ page, dash }) => {
    await open(page, dash, SIX);
    const row = (await placed(page)).filter(a => a.button.top === 0);
    expect(row.map(a => [a.label, a.name.lines])).toEqual([['Network 6', 1], ['Storage 5', 1], ['Monitoring 4', 2], ['Power 3', 1]]);
    for (const { label, button, bar, name } of row) {
      expect(button.height, `the height of ${label}`).toBe(71.5);
      expect(bar.top, `the top of ${label}'s bar`).toBe(0);
      expect(bar.height, `the height of ${label}'s bar`).toBe(22);
      expect(name.top, `the top of ${label}'s name`).toBeCloseTo(29, 1);
    }
  });

  test('the second row of areas starts 12 pixels below the first', async ({ page, dash }) => {
    await open(page, dash, SIX);
    const areas = await placed(page), first = areas.filter(a => a.button.top === 0), second = areas.filter(a => a.button.top > 0);
    expect(first.map(a => a.label)).toEqual(['Network 6', 'Storage 5', 'Monitoring 4', 'Power 3']);
    expect(second.map(a => a.label)).toEqual(['Backup 2', 'Other 1']);
    for (const { label, button } of second) expect(button.top - first[0].button.bottom, `the space above ${label}`).toBeCloseTo(12, 1);
  });
});

test.describe('at 1280 pixels', () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  // Measured on the styles before #20.
  test('where every name fits on one line, the bars and names are where they were', async ({ page, dash }) => {
    await open(page, dash, [['network', 4], ['storage', 3], ['monitoring', 2], ['bug', 1]]);
    const before = [
      { label: 'Network 4', left: 0, width: 467.453 },
      { label: 'Storage 3', left: 470.453, width: 350.594 },
      { label: 'Monitoring 2', left: 824.047, width: 233.719 },
      { label: 'Other 1', left: 1060.766, width: 116.859 },
    ];
    const areas = await placed(page);
    expect(areas.map(a => a.label)).toEqual(before.map(b => b.label));
    for (const [n, { label, left, width }] of before.entries()) {
      const { bar, name } = areas[n];
      expect(bar.left, `the left of ${label}'s bar`).toBeCloseTo(left, 1);
      expect(bar.top, `the top of ${label}'s bar`).toBeCloseTo(0, 1);
      expect(bar.width, `the width of ${label}'s bar`).toBeCloseTo(width, 1);
      expect(bar.height, `the height of ${label}'s bar`).toBe(22);
      expect(name.left, `the left of ${label}'s name`).toBeCloseTo(left, 1);
      expect(name.top, `the top of ${label}'s name`).toBeCloseTo(29, 1);
    }
  });
});
