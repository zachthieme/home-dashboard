// What the Setup page shows in each state, and what its buttons send.
// The network scan's part of the page, and "Look again", aren't tested here.
const { test, expect, NOW } = require('./helper');

const unix = seconds => NOW / 1000 - seconds;
const IMAGES = { 'pi5.raw': { model: 'Raspberry Pi 5', talos: 'v1.12.0' } };
const pi = (name, mac, more) => ({ name, model: 'Raspberry Pi 5 Model B', mac, inCluster: false, ...more });

// What /api/setup says when the installer, NetBox and the cluster are all
// answering, nothing is going on, and there's an image for a Pi 5.
function answer({ boards = [], job, images = IMAGES, self, ...more } = {}) {
  return {
    installer: { configured: true, ok: true, status: { images, ...(self ? { self } : {}), ...(job ? { job } : {}) } },
    scanner: { configured: false, ok: false, status: {} },
    boards, boardsOk: true, clusterOk: true, netbox: 'https://netbox.example.com/', runbooks: true,
    ...more,
  };
}

test.describe('which Pis it offers', () => {
  test('with no free Pi, it says none is ready, and shows no form', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [pi('example-worker-one', '02:00:00:00:00:01', { inCluster: true })] }) });
    await expect(page.locator('#pis-ready')).toBeVisible();
    await expect(page.locator('#pis-ready')).toHaveText('None ready to install');
    await expect(page.locator('#none')).toBeVisible();
    await expect(page.locator('#none')).toContainText('No Pis are waiting');
    await expect(page.locator('#form')).toBeHidden();
  });

  test("with one free Pi, it's already chosen, and the form shows", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [pi('example-board-one', '02:00:00:00:00:01')] }) });
    await expect(page.getByRole('button', { name: /example-board-one/ })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#form')).toBeVisible();
    await expect(page.locator('#confirm-label')).toBeVisible();
    await expect(page.locator('#confirm-label')).toContainText('Type example-board-one to confirm');
    await expect(page.locator('#confirm-label span')).toBeVisible();
    await expect(page.locator('#confirm-label span')).toHaveText('Type example-board-one to confirm');
  });

  test('with several free Pis, none is chosen, and the form shows only after one is picked', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [pi('example-board-one', '02:00:00:00:00:01'), pi('example-board-two', '02:00:00:00:00:02')] }) });
    const cards = page.locator('#ready button');
    await expect(cards).toHaveCount(2);
    for (const card of await cards.all()) await expect(card).toHaveAttribute('aria-pressed', 'false');
    await expect(page.locator('#form')).toBeHidden();
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await expect(page.getByRole('button', { name: /example-board-two/ })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#form')).toBeVisible();
    await expect(page.locator('#confirm-label')).toBeVisible();
    await expect(page.locator('#confirm-label')).toContainText('Type example-board-two to confirm');
    await expect(page.locator('#confirm-label span')).toBeVisible();
    await expect(page.locator('#confirm-label span')).toHaveText('Type example-board-two to confirm');
  });

  test("it never offers a Pi that's in the cluster, or the one the installer runs on", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({
      self: '02:00:00:00:00:09',
      boards: [pi('example-board-one', '02:00:00:00:00:01'), pi('example-worker-one', '02:00:00:00:00:02', { inCluster: true }),
        pi('example-worker-two', '02:00:00:00:00:03', { inCluster: true }), pi('example-installer', '02:00:00:00:00:09')],
    }) });
    await expect(page.locator('#ready button')).toHaveText([/example-board-one/]);
    await expect(page.locator('#pis-count')).toBeVisible();
    await expect(page.locator('#pis-count')).toHaveText('2 in the cluster');
    await expect(page.locator('#pis-ready')).toBeVisible();
    await expect(page.locator('#pis-ready')).toHaveText('1 ready to install');
  });

  test("with no image for the chosen Pi's model, it says so, and shows no form", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [pi('example-board-four', '02:00:00:00:00:04', { model: 'Raspberry Pi 4 Model B' })] }) });
    await expect(page.locator('#blocked')).toBeVisible();
    await expect(page.locator('#blocked')).toContainText('There’s no Talos image for a Raspberry Pi 4 Model B');
    await expect(page.locator('#form')).toBeHidden();
  });
});

// A check or an install of example-board-one, with these lines in its log, oldest first.
// The page treats every state but done, failed, stopped and expired as going on.
const BOARD = pi('example-board-one', '02:00:00:00:00:01');
const job = (mode, state, lines, more) => ({
  name: BOARD.name, mac: BOARD.mac, mode, state, deadline: unix(-600), disks: '',
  log: lines.map((text, i) => ({ at: unix(600 - i * 60), text })), ...more,
});

test.describe('while it waits for a Pi, or writes to it', () => {
  for (const [mode, kind, title] of [['install', 'an install', 'Installing on example-board-one'], ['check', 'a check', 'Checking example-board-one']]) {
    test(`waiting to start ${kind}, it says to turn the Pi on, offers to stop, and hides the install part`, async ({ page, dash }) => {
      await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: job(mode, 'waiting', ['Waiting for the Pi to start from the network']) }) });
      await expect(page.locator('#now-title')).toBeVisible();
      await expect(page.locator('#now-title')).toHaveText(title);
      await expect(page.locator('#now-hint')).toBeVisible();
      await expect(page.locator('#now-hint')).toContainText('Turn the Pi on now');
      await expect(page.getByRole('button', { name: 'Stop waiting' })).toBeVisible();
      await expect(page.locator('#install')).toBeHidden();
    });
  }

  test('writing, it says to leave the power on, and offers neither to stop nor to install', async ({ page, dash }) => {
    const writing = job('install', 'running', ['Waiting for the Pi to start from the network', 'Started the installer', 'Downloading Talos v1.12.0', 'Erasing /dev/nvme0n1']);
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: writing }) });
    await expect(page.locator('#now-title')).toBeVisible();
    await expect(page.locator('#now-title')).toHaveText('Installing on example-board-one');
    await expect(page.locator('#stages [aria-current="step"]')).toBeVisible();
    await expect(page.locator('#stages [aria-current="step"]')).toHaveText('Writing');
    await expect(page.locator('#now-hint')).toBeVisible();
    await expect(page.locator('#now-hint')).toHaveText('Leave the Pi’s power on until this is finished.');
    await expect(page.locator('#now')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Stop waiting' })).toBeHidden();
    await expect(page.locator('#install')).toBeHidden();
  });

  test('during a check that is running, it says nothing is being written, and hides the install part', async ({ page, dash }) => {
    const checking = job('check', 'running', ['Waiting for the Pi to start from the network', 'Started the installer']);
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: checking }) });
    await expect(page.locator('#now-title')).toBeVisible();
    await expect(page.locator('#now-title')).toHaveText('Checking example-board-one');
    await expect(page.locator('#now-hint')).toBeVisible();
    await expect(page.locator('#now-hint')).toHaveText('Nothing is being written.');
    await expect(page.locator('#install')).toBeHidden();
  });
});

test.describe('after a check or an install', () => {
  test("a finished install says so, and the next step is in Omni while the Pi isn't in the cluster", async ({ page, dash }) => {
    const done = job('install', 'done', ['Waiting for the Pi to start from the network', 'Erasing /dev/nvme0n1', 'Talos is on it']);
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: done }) });
    await expect(page.locator('#last-name')).toBeVisible();
    await expect(page.locator('#last-name')).toHaveText('example-board-one');
    await expect(page.locator('#last-state')).toBeVisible();
    await expect(page.locator('#last-state')).toContainText('Finished');
    await expect(page.locator('#next')).toBeVisible();
    await expect(page.locator('#next')).toContainText('Talos is on example-board-one. Next, label it in Omni');
  });

  test("the last job's name is its own Pi's, not the first one's or the last one's", async ({ page, dash }) => {
    const three = [BOARD, pi('example-board-two', '02:00:00:00:00:02'), pi('example-board-three', '02:00:00:00:00:03')];
    const done = job('install', 'done', ['Waiting for the Pi to start from the network', 'Erasing /dev/nvme0n1', 'Talos is on it'], { name: three[1].name, mac: three[1].mac });
    await dash.open('setup.html', { 'api/setup': answer({ boards: three, job: done }) });
    await expect(page.locator('#last-name')).toBeVisible();
    await expect(page.locator('#last-name')).toHaveText('example-board-two');
  });

  test('a finished install has no next step once the Pi is in the cluster', async ({ page, dash }) => {
    const done = job('install', 'done', ['Waiting for the Pi to start from the network', 'Erasing /dev/nvme0n1', 'Talos is on it']);
    await dash.open('setup.html', { 'api/setup': answer({ boards: [{ ...BOARD, inCluster: true }], job: done }) });
    await expect(page.locator('#last-state')).toBeVisible();
    await expect(page.locator('#last-state')).toContainText('Finished');
    await expect(page.locator('#next')).toBeHidden();
  });

  for (const [mode, state, shown] of [['check', 'done', 'Finished'], ['install', 'stopped', 'Stopped'], ['check', 'stopped', 'Stopped']]) {
    test(`a ${mode} that's ${state} says ${shown}, and has no next step`, async ({ page, dash }) => {
      await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: job(mode, state, ['Waiting for the Pi to start from the network', 'The last line']) }) });
      await expect(page.locator('#last-state')).toBeVisible();
      await expect(page.locator('#last-state')).toContainText(shown);
      await expect(page.locator('#next')).toBeHidden();
    });
  }

  for (const mode of ['install', 'check']) for (const [state, shown] of [['failed', 'Failed'], ['expired', 'Gave up']]) {
    test(`a ${mode} that's ${state} says ${shown}, and its last log line is what's next`, async ({ page, dash }) => {
      const lines = ['Waiting for the Pi to start from the network', 'It has several drives, so pick one'];
      await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: job(mode, state, lines) }) });
      await expect(page.locator('#last-state')).toBeVisible();
      await expect(page.locator('#last-state')).toContainText(shown);
      await expect(page.locator('#next')).toBeVisible();
      await expect(page.locator('#next')).toHaveText('example-board-one: It has several drives, so pick one');
    });
  }
});

test.describe("when something isn't answering", () => {
  test("without the cluster, it says installing is off, and hides the install part", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], clusterOk: false }) });
    await expect(page.locator('#notice')).toBeVisible();
    await expect(page.locator('#notice')).toContainText('Installing is off until it does.');
    await expect(page.locator('#install')).toBeHidden();
  });

  test("without the installer, it says nothing can be installed, and hides the install part", async ({ page, dash }) => {
    const given = answer({ boards: [BOARD] });
    given.installer = { configured: true, ok: false };
    await dash.open('setup.html', { 'api/setup': given });
    await expect(page.locator('#notice')).toBeVisible();
    await expect(page.locator('#notice')).toHaveText('The installer isn’t answering, so nothing can be installed right now.');
    await expect(page.locator('#install')).toBeHidden();
  });

  test('without NetBox, it says the list of Pis may be missing or old', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [], boardsOk: false }) });
    await expect(page.locator('#notice')).toBeVisible();
    await expect(page.locator('#notice')).toHaveText('NetBox isn’t answering, so the list of Pis may be missing or old.');
  });

  test("without the dashboard, it says what's shown may be old", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': () => null });
    await expect(page.locator('#notice')).toBeVisible();
    await expect(page.locator('#notice')).toHaveText('The dashboard isn’t answering. What’s shown may be old.');
  });

  test("after an error from the dashboard, it says what's shown may be old, though the answer looks right", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': () => ({ status: 500, json: answer({ boards: [BOARD] }) }) });
    await expect(page.locator('#notice')).toBeVisible();
    await expect(page.locator('#notice')).toHaveText('The dashboard isn’t answering. What’s shown may be old.');
  });
});

test.describe('when it refreshes', () => {
  // Refreshes now, not in 15 seconds, with this answer: the page refreshes whenever it's shown again.
  async function refresh(page, dash, given) {
    dash.answer('api/setup', given);
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  }
  const joined = (boards, name) => boards.map(b => b.name === name ? { ...b, inCluster: true } : b);

  test('a chosen Pi that has joined the cluster is no longer offered, and with several left, none is chosen', async ({ page, dash }) => {
    const three = [pi('example-board-one', '02:00:00:00:00:01'), pi('example-board-two', '02:00:00:00:00:02'), pi('example-board-three', '02:00:00:00:00:03')];
    await dash.open('setup.html', { 'api/setup': answer({ boards: three }) });
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await page.locator('#confirm').fill('example-board-two');
    await expect(page.getByRole('button', { name: 'Erase and install' })).toBeEnabled();
    await refresh(page, dash, answer({ boards: joined(three, 'example-board-two') }));
    await expect(page.locator('#ready button')).toHaveText([/example-board-one/, /example-board-three/]);
    await expect(page.locator('#form')).toBeHidden();
  });

  test('a chosen Pi that has joined the cluster is no longer offered, and with one left, that one is chosen', async ({ page, dash }) => {
    const two = [pi('example-board-one', '02:00:00:00:00:01'), pi('example-board-two', '02:00:00:00:00:02')];
    await dash.open('setup.html', { 'api/setup': answer({ boards: two }) });
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await page.locator('#confirm').fill('example-board-two');
    await expect(page.getByRole('button', { name: 'Erase and install' })).toBeEnabled();
    await refresh(page, dash, answer({ boards: joined(two, 'example-board-two') }));
    await expect(page.locator('#ready button')).toHaveText([/example-board-one/]);
    await expect(page.getByRole('button', { name: /example-board-one/ })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#confirm-label')).toContainText('Type example-board-one to confirm');
    await expect(page.getByRole('button', { name: 'Erase and install' })).toBeDisabled();
  });

  // The error's answer looks right but has no Pis, so a page that read it anyway would lose the one it showed.
  for (const [what, failed] of [['the dashboard stops answering', () => null], ['the dashboard answers with an error', () => ({ status: 500, json: answer({ boards: [] }) })]]) {
    test(`if ${what}, it says what's shown may be old, and still shows the Pi it showed`, async ({ page, dash }) => {
      await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD] }) });
      await expect(page.getByRole('button', { name: /example-board-one/ })).toBeVisible();
      await expect(page.locator('#notice')).toBeHidden();
      await refresh(page, dash, failed);
      await expect(page.locator('#notice')).toBeVisible();
      await expect(page.locator('#notice')).toHaveText('The dashboard isn’t answering. What’s shown may be old.');
      await expect(page.getByRole('button', { name: /example-board-one/ })).toBeVisible();
    });
  }
});

test.describe('its buttons', () => {
  // Whatever is sent is the middle one of three, so sending the first or the last in its place is noticed.
  const THREE = [BOARD, pi('example-board-two', '02:00:00:00:00:02'), pi('example-board-three', '02:00:00:00:00:03')];
  const erase = page => page.getByRole('button', { name: 'Erase and install' });
  const check = page => page.getByRole('button', { name: 'Only check it' });
  const started = dash => dash.sent.filter(s => s.path === 'api/setup/start').map(s => s.body);

  test("Erase and install is off until the chosen Pi's exact name is typed, and off again after picking another", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: THREE }) });
    await page.getByRole('button', { name: /example-board-one/ }).click();
    const confirm = page.locator('#confirm');
    await expect(erase(page)).toBeDisabled();
    for (const wrong of ['example-board', 'example-board-one-more', 'Example-Board-One', 'example-board -one', 'example-board-two']) {
      await confirm.fill(wrong);
      await expect(erase(page), `with "${wrong}" typed`).toBeDisabled();
    }
    await confirm.fill('  example-board-one ');
    await expect(erase(page)).toBeEnabled();
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await expect(confirm).toHaveValue('');
    await expect(erase(page)).toBeDisabled();
    await confirm.fill('example-board-one');
    await expect(erase(page)).toBeDisabled();
  });

  // The last job was a check of the first Pi, so sending the first Pi, the last one, or the last job's, in place of the chosen one is noticed.
  const lastOnFirst = answer({
    boards: THREE,
    job: job('check', 'done', ['Waiting for the Pi to start from the network', 'Found 2 drives'], { disks: '/dev/nvme0n1 NVMe drive; /dev/sda USB stick' }),
  });

  test("the drives found in one Pi are offered for it, and it says so, but they aren't offered for another", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': lastOnFirst });
    await page.getByRole('button', { name: /example-board-one/ }).click();
    await expect(page.locator('#disk option')).toHaveText(['The only drive in it', '/dev/nvme0n1 NVMe drive', '/dev/sda USB stick']);
    await expect(page.locator('#drives')).toBeVisible();
    await expect(page.locator('#drives')).toHaveText('Found in it: 2 drives.');
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await expect(page.locator('#disk option')).toHaveText(['The only drive in it']);
    await expect(page.locator('#drives')).toBeVisible();
    await expect(page.locator('#drives')).toHaveText('If it has more than one drive, check it first. Then you can pick one here.');
  });

  test('Erase and install sends the chosen Pi, not the first one, the last one or the last job\'s', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': lastOnFirst, 'api/setup/start': {} });
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await page.locator('#password').fill('a password');
    await page.locator('#confirm').fill('example-board-two');
    await erase(page).click();
    await expect.poll(() => started(dash)).toEqual([{ name: 'example-board-two', mode: 'install', image: 'pi5.raw', disk: 'auto', password: 'a password' }]);
  });

  test('Only check it sends the chosen Pi, not the first one, the last one or the last job\'s', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': lastOnFirst, 'api/setup/start': {} });
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await page.locator('#password').fill('a password');
    await check(page).click();
    await expect.poll(() => started(dash)).toEqual([{ name: 'example-board-two', mode: 'check', image: 'pi5.raw', disk: 'auto', password: 'a password' }]);
  });

  // Three images, and the three drives a check of example-board-two found, so that what it sends is what was chosen, not the first or the last of each.
  // The last job is on the chosen Pi here, as only then are its drives offered.
  const choices = answer({
    boards: THREE,
    images: { ...IMAGES, 'pi5-next.raw': { model: 'Raspberry Pi 5', talos: 'v1.13.0' }, 'pi5-later.raw': { model: 'Raspberry Pi 5', talos: 'v1.14.0' } },
    job: job('check', 'done', ['Waiting for the Pi to start from the network', 'Found 3 drives'],
      { name: THREE[1].name, mac: THREE[1].mac, disks: '/dev/nvme0n1 NVMe drive; /dev/sda USB stick; /dev/sdb USB drive' }),
  });
  async function choose(page) {
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await expect(page.locator('#image option')).toHaveText(['Talos v1.12.0 for Raspberry Pi 5', 'Talos v1.13.0 for Raspberry Pi 5', 'Talos v1.14.0 for Raspberry Pi 5']);
    await page.locator('#image').selectOption('pi5-next.raw');
    await expect(page.locator('#disk option')).toHaveText(['The only drive in it', '/dev/nvme0n1 NVMe drive', '/dev/sda USB stick', '/dev/sdb USB drive']);
    await page.locator('#disk').selectOption('/dev/sda');
    await page.locator('#password').fill('a password');
  }

  test('Erase and install sends the chosen Pi, image, drive and password, to install', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': choices, 'api/setup/start': {} });
    await choose(page);
    await page.locator('#confirm').fill('example-board-two');
    await erase(page).click();
    await expect.poll(() => started(dash)).toEqual([{ name: 'example-board-two', mode: 'install', image: 'pi5-next.raw', disk: '/dev/sda', password: 'a password' }]);
    // Once it has started, neither the password nor the typed name is kept.
    await expect(page.locator('#password')).toHaveValue('');
    await expect(page.locator('#confirm')).toHaveValue('');
  });

  test('Only check it sends the chosen Pi, image, drive and password, to check', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': choices, 'api/setup/start': {} });
    await choose(page);
    await check(page).click();
    await expect.poll(() => started(dash)).toEqual([{ name: 'example-board-two', mode: 'check', image: 'pi5-next.raw', disk: '/dev/sda', password: 'a password' }]);
  });

  test('with no password, neither button sends anything', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD] }), 'api/setup/start': {} });
    await page.locator('#confirm').fill('example-board-one');
    await expect(erase(page)).toBeEnabled();
    await erase(page).click();
    await check(page).click();
    // Then one that does send, so the ones before it have had their chance.
    await page.locator('#password').fill('a password');
    await check(page).click();
    await expect.poll(() => started(dash)).toEqual([{ name: 'example-board-one', mode: 'check', image: 'pi5.raw', disk: 'auto', password: 'a password' }]);
  });

  test("if Stop waiting's answer is an error, its text shows by that button", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: job('install', 'waiting', ['Waiting for the Pi to start from the network']) }),
      'api/setup/stop': () => ({ status: 403, json: { error: 'That isn’t the installer’s password.' } }) });
    await page.locator('#halt-password').fill('a wrong password');
    await page.getByRole('button', { name: 'Stop waiting' }).click();
    await expect(page.locator('#halt .error')).toBeVisible();
    await expect(page.locator('#halt .error')).toHaveText('That isn’t the installer’s password.');
  });

  test('Stop waiting sends the password to api/setup/stop, and once that worked, the password is gone', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD], job: job('install', 'waiting', ['Waiting for the Pi to start from the network']) }), 'api/setup/stop': {} });
    await page.locator('#halt-password').fill('a password');
    await page.getByRole('button', { name: 'Stop waiting' }).click();
    await expect.poll(() => dash.sent).toEqual([{ path: 'api/setup/stop', body: { password: 'a password' } }]);
    await expect(page.locator('#halt-password')).toHaveValue('');
  });

  test('if the answer is an error, its text shows by the form, and only the password is kept', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [BOARD] }), 'api/setup/start': () => ({ status: 403, json: { error: 'That isn’t the installer’s password.' } }) });
    await page.locator('#password').fill('a wrong password');
    await page.locator('#confirm').fill('example-board-one');
    await check(page).click();
    await expect(page.locator('#error')).toBeVisible();
    await expect(page.locator('#error')).toHaveText('That isn’t the installer’s password.');
    await expect(page.locator('#form')).toBeVisible();
    await expect(page.locator('#confirm')).toHaveValue('');
    await expect(page.locator('#password')).toHaveValue('a wrong password');
  });

  test('picking another Pi clears the error from the last try', async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: THREE }), 'api/setup/start': () => ({ status: 403, json: { error: 'That isn’t the installer’s password.' } }) });
    await page.getByRole('button', { name: /example-board-two/ }).click();
    await page.locator('#password').fill('a wrong password');
    await check(page).click();
    await expect(page.locator('#error')).toBeVisible();
    await expect(page.locator('#error')).toHaveText('That isn’t the installer’s password.');
    await expect.poll(() => started(dash)).toEqual([{ name: 'example-board-two', mode: 'check', image: 'pi5.raw', disk: 'auto', password: 'a wrong password' }]);
    await page.getByRole('button', { name: /example-board-three/ }).click();
    await expect(page.locator('#confirm-label')).toContainText('Type example-board-three to confirm');
    await expect(page.locator('#error')).toHaveText('');
  });
});
