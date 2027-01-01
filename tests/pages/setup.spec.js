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
    await expect(page.locator('#pis-ready')).toHaveText('None ready to install');
    await expect(page.locator('#none')).toContainText('No Pis are waiting');
    await expect(page.locator('#form')).toBeHidden();
  });

  test("with one free Pi, it's already chosen, and the form shows", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [pi('example-board-one', '02:00:00:00:00:01')] }) });
    await expect(page.getByRole('button', { name: /example-board-one/ })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#form')).toBeVisible();
    await expect(page.locator('#confirm-label')).toContainText('Type example-board-one to confirm');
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
    await expect(page.locator('#confirm-label')).toContainText('Type example-board-two to confirm');
  });

  test("it never offers a Pi that's in the cluster, or the one the installer runs on", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({
      self: '02:00:00:00:00:09',
      boards: [pi('example-board-one', '02:00:00:00:00:01'), pi('example-worker-one', '02:00:00:00:00:02', { inCluster: true }), pi('example-installer', '02:00:00:00:00:09')],
    }) });
    await expect(page.locator('#ready button')).toHaveText([/example-board-one/]);
    await expect(page.locator('#pis-ready')).toHaveText('1 ready to install');
  });

  test("with no image for the chosen Pi's model, it says so, and shows no form", async ({ page, dash }) => {
    await dash.open('setup.html', { 'api/setup': answer({ boards: [pi('example-board-four', '02:00:00:00:00:04', { model: 'Raspberry Pi 4 Model B' })] }) });
    await expect(page.locator('#blocked')).toBeVisible();
    await expect(page.locator('#blocked')).toContainText('There’s no Talos image for a Raspberry Pi 4 Model B');
    await expect(page.locator('#form')).toBeHidden();
  });
});
