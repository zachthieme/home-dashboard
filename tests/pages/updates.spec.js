// The updates icon in the top bar, from made-up answers to /api/header.
const { test, expect, ago, HEADER } = require('./helper');

// What /api/header says about updates when everything has been read and
// there's nothing newer: the icon isn't there.
const nothing = { on: true, tried: true, ready: [], unchecked: [], metricsOk: true, metricsRead: ago(60), checkOk: true, checked: ago(60) };
const updates = more => ({ ...nothing, ...more });
const three = [
  { app: 'Home Assistant', current: '2026.11.2', latest: '2026.12.1' },
  { app: 'jellyfin', current: '10.9.11', latest: '10.10.3' },
  { app: 'Talos', current: '1.10.2', latest: '1.11.0' },
];
const firing = { configured: true, ok: true, updated: ago(60), firing: [{ name: 'Example', severity: 'warning', summary: '', where: 'example', since: ago(300) }], recent: [] };

async function open(page, dash, up, more = {}) {
  await dash.open('index.html', { 'api/header': { ...HEADER, ...more, ...(up === undefined ? {} : { updates: up }) }, 'api/data': () => null });
  await expect(page.locator('#topbar .icon').first()).toBeVisible(); // the bar is drawn
}
const icon = page => page.locator('#updates');
const button = page => icon(page).locator('> button');
const list = page => icon(page).locator('.panel');
// Sends the page back to the foreground, which reads the top bar's answer at once.
const refresh = page => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));

test.describe('the updates icon isn’t there', () => {
  for (const [what, up] of [
    ['with nothing newer and nothing broken', nothing],
    ['when the top bar’s answer says nothing about updates', undefined],
    ['when updates are off', { on: false }],
    ['until every source has been tried', updates({ tried: false, metricsOk: false, metricsRead: undefined, checked: undefined, unchecked: [] })],
  ]) {
    test(what, async ({ page, dash }) => {
      await open(page, dash, up, { alerts: firing });
      await expect(page.locator('.menu.alerts')).toBeVisible();
      await expect(icon(page)).toBeHidden();
    });
  }
});

test.describe('with updates', () => {
  test('shows their number, beside the bell, in a colour that isn’t a fault’s', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three }), { alerts: { ...firing, ok: false, firing: [] } }); // the bell shows ?
    await expect(icon(page)).toBeVisible();
    await expect(button(page)).toHaveAccessibleName('3 updates ready');
    await expect(button(page).locator('.count')).toHaveText('3');
    await expect(page.locator('#links > .menu').nth(1)).toHaveId('updates');
    const background = l => l.evaluate(e => getComputedStyle(e).backgroundColor);
    const bells = await background(page.locator('.menu.alerts .count'));
    expect(await background(button(page).locator('.count'))).not.toBe(bells);
    expect(await background(button(page).locator('.count'))).not.toBe('rgb(224, 83, 62)'); // critical
  });

  test('sits between the bell and the link menus', async ({ page, dash }) => {
    const links = [{ name: 'Tools', links: [{ name: 'Example tool', url: 'https://tool.example.com/' }] }];
    await open(page, dash, updates({ ready: three }), { alerts: firing, links });
    await expect(page.locator('#links > .menu')).toHaveCount(3);
    await expect(page.locator('#links > .menu').nth(0)).toHaveClass(/\balerts\b/);
    await expect(page.locator('#links > .menu').nth(1)).toHaveId('updates');
    await expect(page.locator('#links > .menu').nth(2).locator('> button')).toHaveText('Tools');
  });

  test('says one update in the singular', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three.slice(0, 1) }));
    await expect(button(page)).toHaveAccessibleName('1 update ready');
    await expect(button(page)).toHaveAttribute('title', '1 update ready');
  });

  test('shows without the bell when alerts aren’t set up', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three }));
    await expect(page.locator('.menu.alerts')).toBeHidden();
    await expect(icon(page)).toBeVisible();
    await expect(button(page).locator('.dot')).toHaveCount(0);
  });

  test('opens a list of them, and what couldn’t be checked, and closes it again', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three, unchecked: ['Omni', 'zigbee2mqtt'] }));
    await expect(list(page)).toBeHidden();
    await button(page).click();
    await expect(button(page)).toHaveAttribute('aria-expanded', 'true');
    await expect(list(page).locator('h2')).toHaveText('3 updates ready');
    const rows = list(page).locator('li');
    for (const row of await rows.all()) await expect(row).toBeVisible();
    await expect(rows).toHaveText([
      'Home Assistant2026.11.2 → 2026.12.1', 'jellyfin10.9.11 → 10.10.3', 'Talos1.10.2 → 1.11.0',
      'Omni couldn’t be checked', 'zigbee2mqtt couldn’t be checked',
    ]);
    await expect(list(page).locator('p')).toHaveCount(0); // no notes
    await button(page).click();
    await expect(list(page)).toBeHidden();
    await expect(button(page)).toHaveAttribute('aria-expanded', 'false');
  });

  test('shows HTML in an app’s name as text', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: [{ app: '<i>Nightly</i>', current: '1.0', latest: '1.1' }], unchecked: ['<i>Omni</i>'] }));
    await button(page).click();
    await expect(list(page).locator('li')).toHaveText(['<i>Nightly</i>1.0 → 1.1', '<i>Omni</i> couldn’t be checked']);
    await expect(list(page).locator('i')).toHaveCount(0);
  });

  test('opening it closes the bell’s list, and the bell’s closes it', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three }), { alerts: firing });
    const bell = page.locator('.menu.alerts > button'), bellList = page.locator('.menu.alerts .panel');
    await bell.click();
    await expect(bellList).toBeVisible();
    await button(page).click();
    await expect(list(page)).toBeVisible();
    await expect(bellList).toBeHidden();
    await bell.click();
    await expect(bellList).toBeVisible();
    await expect(list(page)).toBeHidden();
  });

  test('closes its list when it goes away, so it’s closed when it comes back', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three }));
    await button(page).click();
    await expect(list(page)).toBeVisible();
    dash.answer('api/header', { ...HEADER, updates: nothing });
    await refresh(page);
    await expect(icon(page)).toBeHidden();
    dash.answer('api/header', { ...HEADER, updates: updates({ ready: three }) });
    await refresh(page);
    await expect(icon(page)).toBeVisible();
    await expect(list(page)).toBeHidden();
    await expect(button(page)).toHaveAttribute('aria-expanded', 'false');
  });

  test('keeps its number when the dashboard server stops answering, and its list says so', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three }));
    await button(page).click();
    dash.answer('api/header', () => null);
    await refresh(page);
    await expect(list(page).locator('p')).toHaveText(['The dashboard server isn’t answering.']);
    await expect(button(page).locator('.count')).toHaveText('3');
    await expect(list(page).locator('li')).toHaveCount(3);
  });
});

test.describe('when something can’t be checked', () => {
  test('with no updates, shows ? like the bell’s', async ({ page, dash }) => {
    await open(page, dash, updates({ unchecked: ['Omni'] }), { alerts: { ...firing, ok: false, firing: [] } });
    await expect(button(page)).toHaveAccessibleName('Updates can’t be checked');
    await expect(button(page)).toHaveAttribute('title', 'Updates can’t be checked');
    const count = button(page).locator('.count');
    await expect(count).toHaveText('?');
    const looks = l => l.evaluate(e => { const s = getComputedStyle(e); return [s.backgroundColor, s.color, s.fontSize, s.borderRadius]; });
    expect(await looks(count)).toEqual(await looks(page.locator('.menu.alerts .count')));
    await button(page).click();
    await expect(list(page).locator('h2')).toHaveText('Updates can’t be checked');
    await expect(list(page).locator('li')).toHaveText(['Omni couldn’t be checked']);
    await expect(list(page).locator('li')).toBeVisible();
  });

  test('when the metrics can’t be read, says when they last were', async ({ page, dash }) => {
    // The check last worked earlier than that: the note gives when they were read.
    await open(page, dash, updates({ metricsOk: false, metricsRead: ago(600), checked: ago(7200) }));
    await expect(button(page).locator('.count')).toHaveText('?');
    await button(page).click();
    await expect(list(page).locator('p')).toHaveText(['The metrics can’t be read. They were last read at 1:20 PM.']);
    await expect(list(page).locator('p')).toBeVisible();
  });

  test('when the metrics have never been read, says only that', async ({ page, dash }) => {
    await open(page, dash, updates({ metricsOk: false, metricsRead: undefined, checkOk: false, checked: undefined }));
    await button(page).click();
    await expect(list(page).locator('p')).toHaveText(['The metrics can’t be read.']);
    await expect(list(page).locator('li')).toHaveCount(0);
  });

  test('when the check isn’t working, says when it last was', async ({ page, dash }) => {
    await open(page, dash, updates({ checkOk: false, checked: ago(7200) }));
    await expect(button(page).locator('.count')).toHaveText('?');
    await button(page).click();
    await expect(list(page).locator('p')).toHaveText(['The check for updates isn’t working. It last worked at 11:30 AM.']);
    await expect(list(page).locator('p')).toBeVisible();
  });

  test('when the check has never worked, says so without a time', async ({ page, dash }) => {
    await open(page, dash, updates({ checkOk: false, checked: undefined }));
    await button(page).click();
    await expect(list(page).locator('p')).toHaveText(['The check for updates isn’t working.']);
  });

  test('with updates, shows their number, and the list says what couldn’t be checked', async ({ page, dash }) => {
    await open(page, dash, updates({ ready: three.slice(0, 1), unchecked: ['Omni'], checkOk: false, checked: ago(600) }));
    await expect(button(page).locator('.count')).toHaveText('1');
    await expect(button(page)).toHaveAccessibleName('1 update ready');
    await button(page).click();
    await expect(list(page).locator('p')).toHaveText(['The check for updates isn’t working. It last worked at 1:20 PM.']);
    await expect(list(page).locator('li')).toHaveText(['Home Assistant2026.11.2 → 2026.12.1', 'Omni couldn’t be checked']);
  });
});

test('when the dashboard server stops answering, an icon that isn’t there doesn’t appear', async ({ page, dash }) => {
  await open(page, dash, nothing, { alerts: firing });
  await expect(page.locator('.menu.alerts .count')).toHaveText('1');
  dash.answer('api/header', () => null);
  await refresh(page);
  await expect(page.locator('.menu.alerts .count')).toHaveText('1');
  await page.locator('.menu.alerts > button').click();
  await expect(page.locator('.menu.alerts .panel p').first()).toContainText('The dashboard server isn’t answering.');
  await expect(icon(page)).toBeHidden();
});
