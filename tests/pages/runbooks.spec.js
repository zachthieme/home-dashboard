// The Runbooks page's changelogs: where "Edit on GitHub" and their links go.
// Every runbook and changelog here is made up.
const { test, expect } = require('./helper');

const RUNBOOKS_URL = 'https://github.com/example/home/blob/main/runbooks/';
const TOP = 'https://github.com/example/home/blob/main/';
const LOG = [
  '### Collected changes — December 1, 2026', '',
  '- [ops] Older changes are in [the archive](changelog/old.md).',
  '- [user] Read [the new runbook](deploy-an-app.md), and [the list below](#older).', '',
  '### Older', '',
  '- [ops] The [dashboard](https://dashboard.example.com/) is up.',
].join('\n');

// The page's answer, with the lab's changelog in the folder at source.
const runbooks = source => ({
  source: RUNBOOKS_URL, intro: null, repos: [],
  books: [{ name: 'deploy-an-app', title: 'Deploy an app', text: 'Step.' }],
  changes: [
    { name: 'CHANGELOG', title: 'Changes to the lab', text: LOG, source },
    { name: 'dashboard-changes', title: 'Changes to this dashboard', text: 'See [the notes](notes.md) and [the list](#a-list).', source: '' },
  ],
});

const href = (page, name) => page.locator('#text a', { hasText: name }).getAttribute('href');

for (const [where, folder] of [['at the top of the repo', TOP], ['in the runbooks folder', RUNBOOKS_URL]]) {
  test(`the lab's changelog ${where}`, async ({ page, dash }) => {
    await dash.open('runbooks.html#CHANGELOG', { 'api/runbooks': runbooks(folder) });
    await expect(page.locator('#title')).toHaveText('Changes to the lab');
    await expect(page.locator('#source')).toBeVisible();
    expect(await page.locator('#source').getAttribute('href')).toBe(`${folder}CHANGELOG.md`);
    expect(await href(page, 'the archive')).toBe(`${folder}changelog/old.md`);
    expect(await href(page, 'the new runbook')).toBe('#deploy-an-app'); // a runbook stays in the page
    expect(await href(page, 'the list below')).toBe('#CHANGELOG/older');
    expect(await href(page, 'dashboard')).toBe('https://dashboard.example.com/');
  });
}

test("the lab's changelog without RUNBOOKS_URL", async ({ page, dash }) => {
  await dash.open('runbooks.html#CHANGELOG', { 'api/runbooks': { ...runbooks(''), source: '' } });
  await expect(page.locator('#title')).toHaveText('Changes to the lab');
  await expect(page.locator('#source')).toBeHidden();
  await expect(page.locator('#text a', { hasText: 'the archive' })).toHaveCount(0); // shown as text
  await expect(page.locator('#text')).toContainText('Older changes are in the archive.');
  expect(await href(page, 'the new runbook')).toBe('#deploy-an-app');
});

test("the dashboard's changelog has no Edit on GitHub", async ({ page, dash }) => {
  await dash.open('runbooks.html#dashboard-changes', { 'api/runbooks': runbooks(TOP) });
  await expect(page.locator('#title')).toHaveText('Changes to this dashboard');
  await expect(page.locator('#source')).toBeHidden();
  expect(await href(page, 'the list')).toBe('#dashboard-changes/a-list');
});

test("a runbook's links still go from RUNBOOKS_URL", async ({ page, dash }) => {
  const data = runbooks(TOP);
  data.books[0].text = 'See [the script](../scripts/deploy.sh).';
  await dash.open('runbooks.html#deploy-an-app', { 'api/runbooks': data });
  await expect(page.locator('#title')).toHaveText('Deploy an app');
  expect(await page.locator('#source').getAttribute('href')).toBe(`${RUNBOOKS_URL}deploy-an-app.md`);
  expect(await href(page, 'the script')).toBe(`${TOP}scripts/deploy.sh`);
});

test('a runbook links only to http and https addresses', async ({ page, dash }) => {
  const data = runbooks(TOP);
  data.books[0].text = 'Not [the script](javascript:window.ran=true), [the page](data:text/html,hello) or [the files](ftp://files.example.com/x), but [the status](https://status.example.com/) and [the switch](http://switch.example.com/ports).';
  await dash.open('runbooks.html#deploy-an-app', { 'api/runbooks': data });
  await expect(page.locator('#title')).toHaveText('Deploy an app');
  await expect(page.locator('#text')).toHaveText('Not the script, the page or the files, but the status and the switch.');
  await expect(page.locator('#text a')).toHaveCount(2);
  expect(await href(page, 'the status')).toBe('https://status.example.com/');
  expect(await href(page, 'the switch')).toBe('http://switch.example.com/ports');
});
