// The Pi cards in the tray on the main page, drawn from made-up answers to /api/data.
const { test, expect, ago, NOW } = require('./helper');

const unix = seconds => NOW / 1000 - seconds; // a time as the readings write it

const pi = (name, more) => ({ name, controlPlane: false, ready: true, cpu: 7, mem: 8, ...more });
const reading = more => ({ temp: 55.2, peak: 64.4, cpu: 33, mem: 61, disk: 40, drive: 'NVMe drive', boot: unix(9 * 86400), ...more });

// The answer to /api/data for a cluster whose tray holds slots, in order: a
// device's name, or '' for an empty slot. Nothing else on the page has data.
function answer({ nodes, readings = {}, runs = {}, slots = nodes.map(n => n.name), lastCheck = ago(20) }) {
  return {
    now: ago(0), step: 900, historyConfigured: true, historyOk: true, links: [],
    status: { state: 'up', since: ago(86400), lastCheck, latency: 12 },
    gateway: { configured: false }, history: { points: [], uptime: null, loss: null, outages: [] },
    cluster: {
      configured: true, ok: true, updated: ago(60), metricsOk: true, pods: 0, podsReady: 0, apps: [], trouble: [],
      nodes, readings, runs,
      tray: { configured: true, ok: true, refused: false, updated: ago(60), slots: slots.map((device, i) => ({ number: i + 1, device })) },
    },
    repos: [], activity: { login: '' },
  };
}

// Opens the main page and returns its cards, in the tray's order.
async function open(page, dash, cluster) {
  await dash.open('index.html', { 'api/data': answer(cluster) });
  const cards = page.locator('#tray button');
  await expect(cards.first()).toBeVisible();
  return cards;
}
// What a card shows, a line for each thing in it.
const lines = async card => (await card.innerText()).split('\n');

test.describe('a working Pi', () => {
  test('shows its temperature, the day’s peak, CPU, memory, its drive and its apps', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('a'), pi('b'), pi('c')],
      readings: { a: reading(), b: reading({ temp: 61.6, peak: 70.5, cpu: 5, mem: 12, drive: 'SD card' }), c: reading({ drive: 'USB drive' }) },
      runs: { a: ['photos', 'music', 'notes'], b: ['photos'], c: [] },
    });
    expect(await lines(cards.nth(0))).toEqual(['a', '1', '55°', 'peak', '64°', 'CPU', '33%', 'Mem', '61%', 'NVMe', '3 apps']);
    expect(await lines(cards.nth(1))).toEqual(['b', '2', '62°', 'peak', '71°', 'CPU', '5%', 'Mem', '12%', 'SD', '1 app']);
    expect(await lines(cards.nth(2))).toEqual(['c', '3', '55°', 'peak', '64°', 'CPU', '33%', 'Mem', '61%', 'USB']);
  });

  test('with nothing listed as running on it, shows no count of apps', async ({ page, dash }) => {
    const cards = await open(page, dash, { nodes: [pi('a'), pi('b')], readings: { a: reading(), b: reading() }, runs: { a: [] } });
    for (const card of await cards.all()) expect((await lines(card)).at(-1)).toBe('NVMe');
  });

  test('marks a peak as hot when it rounds to 80° or more', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('a'), pi('b'), pi('c')],
      readings: { a: reading({ temp: 70, peak: 79.4 }), b: reading({ temp: 70, peak: 79.5 }), c: reading({ temp: 75, peak: 86 }) },
    });
    const peak = n => cards.nth(n).locator('.peak');
    await expect(peak(0)).toHaveText('peak 79°');
    await expect(peak(0)).not.toHaveClass(/\bhot\b/);
    await expect(peak(1)).toHaveText('peak 80°');
    await expect(peak(1)).toHaveClass(/\bhot\b/);
    await expect(peak(2)).toHaveClass(/\bhot\b/);
  });
});

test.describe('a dead Pi', () => {
  // b stopped answering 66 minutes ago. Its readings are from before then.
  const dead = (more = {}) => ({
    nodes: [pi('a'), pi('b', { ready: false, since: ago(4000), cpu: 5, mem: 6 }), pi('c')],
    readings: { a: reading(), b: reading({ temp: 70, peak: 75, cpu: 3, mem: 4 }), c: reading({ temp: 90, peak: 91 }) },
    ...more,
  });

  test('says Down and not answering, with none of its readings', async ({ page, dash }) => {
    const cards = await open(page, dash, dead());
    expect(await lines(cards.nth(1))).toEqual(['b', '2', 'Down', 'not answering']);
  });

  test('is in the list of what needs attention, with what was running on it', async ({ page, dash }) => {
    await open(page, dash, dead({ runs: { b: ['photos', 'music'] } }));
    await expect(page.locator('#attention li').first()).toHaveText('Slot 2 (b) stopped answering 1h 6m ago. photos and music were running on it.');
  });

  test('is in the list of what needs attention with the one thing that ran on it', async ({ page, dash }) => {
    await open(page, dash, dead({ runs: { b: ['photos'] } }));
    await expect(page.locator('#attention li').first()).toHaveText('Slot 2 (b) stopped answering 1h 6m ago. photos was running on it.');
  });

  test('is in the list of what needs attention when nothing ran on it', async ({ page, dash }) => {
    await open(page, dash, dead());
    await expect(page.locator('#attention li').first()).toHaveText('Slot 2 (b) stopped answering 1h 6m ago.');
  });

  test('isn’t in the list of what needs attention when the data is old', async ({ page, dash }) => {
    const cards = await open(page, dash, dead({ lastCheck: ago(600) }));
    expect(await lines(cards.nth(1))).toEqual(['b', '2', 'Down', 'not answering']);
    await expect(page.locator('#attention')).toBeHidden();
  });

  test('has no heat colour, though its last temperature is known', async ({ page, dash }) => {
    const cards = await open(page, dash, dead({ slots: ['a', 'b', 'c', ''] }));
    const background = card => card.evaluate(b => getComputedStyle(b).backgroundColor);
    expect(await lines(cards.nth(1))).toEqual(['b', '2', 'Down', 'not answering']);
    expect(await background(cards.nth(1))).toBe(await background(cards.nth(3)));
  });

  test('isn’t listed as too hot or with a full disk, from its last readings', async ({ page, dash }) => {
    await open(page, dash, dead({ readings: { a: reading(), b: reading({ temp: 85, peak: 86, disk: 90 }), c: reading() } }));
    await expect(page.locator('#attention li')).toHaveText(['Slot 2 (b) stopped answering 1h 6m ago.']);
  });

  test('has its details shown first, even with a hotter Pi, until another card is clicked', async ({ page, dash }) => {
    const cards = await open(page, dash, dead());
    const details = page.locator('#machine h3');
    await expect(details).toHaveText('b');
    await expect(cards.nth(1)).toHaveAttribute('aria-pressed', 'true');
    await cards.nth(0).click();
    await expect(details).toHaveText('a');
    await expect(cards.nth(1)).toHaveAttribute('aria-pressed', 'false');
  });
});

test.describe('missing readings', () => {
  const background = card => card.evaluate(b => getComputedStyle(b).backgroundColor);

  test('without a temperature, a card shows – with no peak and no heat colour', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('a'), pi('b'), pi('c')],
      readings: { a: reading({ temp: null, peak: 70 }), b: {}, c: reading() }, // c is warm
      slots: ['a', 'b', 'c', ''],
    });
    const empty = await background(cards.nth(3));
    expect(await background(cards.nth(2))).not.toBe(empty);
    for (const n of [0, 1]) {
      expect((await lines(cards.nth(n))).slice(0, 3)).toEqual([['a', 'b'][n], String(n + 1), '–']);
      await expect(cards.nth(n)).not.toContainText('peak');
      expect(await background(cards.nth(n))).toBe(empty);
    }
  });

  test('with only one of CPU and memory known, shows – for the other', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('a', { cpu: null, mem: null }), pi('b', { cpu: null, mem: null })],
      readings: { a: reading({ cpu: 33, mem: null }), b: reading({ cpu: null, mem: 61 }) },
    });
    expect(await lines(cards.nth(0))).toEqual(['a', '1', '55°', 'peak', '64°', 'CPU', '33%', 'Mem', '–', 'NVMe']);
    expect(await lines(cards.nth(1))).toEqual(['b', '2', '55°', 'peak', '64°', 'CPU', '–', 'Mem', '61%', 'NVMe']);
  });

  test('with neither CPU nor memory known, leaves out both bars', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('a', { cpu: null, mem: null }), pi('b', { cpu: undefined, mem: undefined })],
      readings: { a: reading({ cpu: null, mem: null }), b: { temp: 50, peak: 52, drive: 'SD card' } },
    });
    expect(await lines(cards.nth(0))).toEqual(['a', '1', '55°', 'peak', '64°', 'NVMe']);
    expect(await lines(cards.nth(1))).toEqual(['b', '2', '50°', 'peak', '52°', 'SD']);
  });

  test('takes CPU and memory from the node when the readings don’t have them', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('a', { cpu: 12, mem: 40 }), pi('b', { cpu: 12, mem: 40 }), pi('c', { cpu: 12, mem: 40 })],
      readings: { a: reading({ cpu: null, mem: null }), b: reading({ cpu: 33, mem: null }) }, // c has none at all
    });
    expect(await lines(cards.nth(0))).toEqual(['a', '1', '55°', 'peak', '64°', 'CPU', '12%', 'Mem', '40%', 'NVMe']);
    expect(await lines(cards.nth(1))).toEqual(['b', '2', '55°', 'peak', '64°', 'CPU', '33%', 'Mem', '40%', 'NVMe']);
    expect(await lines(cards.nth(2))).toEqual(['c', '3', '–', 'CPU', '12%', 'Mem', '40%']);
  });
});

test.describe('a recent restart', () => {
  test('shows how long a Pi has been up in place of its drive, for its first 24 hours', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('a'), pi('b'), pi('c'), pi('d')],
      readings: { a: reading({ boot: unix(3 * 3600 + 100) }), b: reading({ boot: unix(86400 - 60) }), c: reading({ boot: unix(86400) }), d: reading({ boot: unix(300) }) },
      runs: { a: ['photos', 'music'] },
    });
    expect((await lines(cards.nth(0))).slice(-2)).toEqual(['up 3h', '2 apps']);
    expect((await lines(cards.nth(1))).at(-1)).toBe('up 23h');
    expect((await lines(cards.nth(2))).at(-1)).toBe('NVMe');
    expect((await lines(cards.nth(3))).at(-1)).toBe('up 5m');
  });
});

test.describe('other slots', () => {
  test('an empty slot says Empty, with no readings', async ({ page, dash }) => {
    const cards = await open(page, dash, { nodes: [pi('a'), pi('b')], readings: { a: reading(), b: reading() }, slots: ['a', '', 'b'] });
    expect(await lines(cards.nth(1))).toEqual(['Empty', '2']);
    await expect(page.locator('#tray h3')).toHaveText(['Workers', 'Empty', 'Workers']);
  });

  test('a machine outside the cluster is under Outside when it’s the only one there', async ({ page, dash }) => {
    const cards = await open(page, dash, { nodes: [pi('a'), pi('b')], readings: { a: reading(), nas: reading({ drive: 'USB drive' }) }, slots: ['a', 'nas', 'b', 'x', 'y'] });
    await expect(page.locator('#tray h3')).toHaveText(['Workers', 'Outside', 'Workers', 'Not in the cluster']);
    expect((await lines(cards.nth(1))).slice(0, 3)).toEqual(['nas', '2', '55°']);
  });

  test('a node that isn’t in the tray is under Not in the tray', async ({ page, dash }) => {
    const cards = await open(page, dash, { nodes: [pi('a'), pi('z')], readings: { a: reading(), z: reading({ temp: 48 }) }, slots: ['a'] });
    await expect(page.locator('#tray h3')).toHaveText(['Workers', 'Not in the tray']);
    expect((await lines(cards.nth(1))).slice(0, 2)).toEqual(['z', '48°']);
  });
});

test.describe('what a screen reader gets', () => {
  test('a card’s label has its slot, its full name, its temperature and the day’s peak', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('talos-a'), pi('talos-b', { ready: false }), pi('talos-c')],
      readings: { 'talos-a': reading(), 'talos-b': reading(), 'talos-c': reading({ temp: null, peak: 70 }) },
      slots: ['talos-a', '', 'talos-b', 'talos-c'],
    });
    await expect(cards.nth(0)).toHaveAccessibleName('Slot 1, talos-a, 55 degrees, 64 at most in the last day');
    await expect(cards.nth(1)).toHaveAccessibleName('Slot 2, empty');
    await expect(cards.nth(2)).toHaveAccessibleName('Slot 3, talos-b, not answering');
    await expect(cards.nth(3)).toHaveAccessibleName('Slot 4, talos-c');
  });
});

test.describe('names', () => {
  test('nodes that share a start lose it on the card, and keep it in the label', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('talos-alpha'), pi('talos-beta'), pi('storage')],
      readings: { 'talos-alpha': reading(), 'talos-beta': reading(), storage: reading() },
    });
    expect(await Promise.all((await cards.all()).map(async c => (await lines(c))[0]))).toEqual(['alpha', 'beta', 'storage']);
    await expect(cards.nth(0)).toHaveAccessibleName(/^Slot 1, talos-alpha, /);
    await expect(cards.nth(1)).toHaveAccessibleName(/^Slot 2, talos-beta, /);
  });

  test('a clicked card’s details are headed with its full name', async ({ page, dash }) => {
    const cards = await open(page, dash, {
      nodes: [pi('talos-alpha'), pi('talos-beta')],
      readings: { 'talos-alpha': reading(), 'talos-beta': reading() },
    });
    const details = page.locator('#machine h3');
    await cards.nth(1).click();
    await expect(details).toHaveText('talos-beta');
    await cards.nth(0).click();
    await expect(details).toHaveText('talos-alpha');
  });
});

// The names on the cards, in the tray's order, for nodes with the given names
// and a machine outside the cluster for each name in outside.
async function shown(page, dash, names, outside = []) {
  const cards = await open(page, dash, {
    nodes: names.map(n => pi(n)),
    readings: Object.fromEntries([...names, ...outside].map(n => [n, reading()])),
    slots: [...names, ...outside],
  });
  return Promise.all((await cards.all()).map(async c => (await lines(c))[0]));
}

test.describe('names that would be the same', () => {
  test('nodes whose short names match show what comes after their shared start', async ({ page, dash }) => {
    expect(await shown(page, dash, ['talos-pi-one', 'talos-pi-two', 'talos-nas-x'])).toEqual(['pi-one', 'pi-two', 'nas']);
  });

  test('names that are already different stay short', async ({ page, dash }) => {
    expect(await shown(page, dash, ['talos-alpha', 'talos-beta', 'storage'])).toEqual(['alpha', 'beta', 'storage']);
  });

  test('a node whose short name is all of it after the start keeps it', async ({ page, dash }) => {
    expect(await shown(page, dash, ['talos-pi', 'talos-pi-two'])).toEqual(['pi', 'pi-two']);
  });

  test('nodes with different starts and the same rest show their full names, and only those', async ({ page, dash }) => {
    expect(await shown(page, dash, ['a-x', 'a-y', 'b-x', 'b-z'])).toEqual(['a-x', 'y', 'b-x', 'z']);
  });

  test('a node named like a machine outside the cluster shows its full name', async ({ page, dash }) => {
    expect(await shown(page, dash, ['talos-pi', 'talos-b'], ['pi'])).toEqual(['talos-pi', 'b', 'pi']);
  });

  test('a machine outside the cluster keeps the start it shares with the nodes', async ({ page, dash }) => {
    expect(await shown(page, dash, ['talos-a', 'talos-b'], ['talos-nas'])).toEqual(['a', 'b', 'talos-nas']);
  });

  test('a longer name that matches another is lengthened again', async ({ page, dash }) => {
    expect(await shown(page, dash, ['a', 'a-a', 'a-a-a'])).toEqual(['a', 'a-a', 'a-a-a']);
  });

  test('a node whose start nobody shares keeps it', async ({ page, dash }) => {
    expect(await shown(page, dash, ['rack-pi', 'talos-a', 'talos-b'])).toEqual(['rack-pi', 'a', 'b']);
  });

  test('the list of what needs attention uses the name on the card', async ({ page, dash }) => {
    await open(page, dash, {
      nodes: [pi('talos-pi-one'), pi('talos-pi-two', { ready: false, since: ago(4000) })],
      readings: { 'talos-pi-one': reading(), 'talos-pi-two': reading() },
    });
    await expect(page.locator('#attention li')).toHaveText(['Slot 2 (pi-two) stopped answering 1h 6m ago.']);
  });
});
