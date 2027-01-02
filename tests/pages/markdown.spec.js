// markdown(text, link), as the Runbooks page draws it. Every runbook here is made up.
const { test, expect } = require('./helper');

const RUNBOOKS = { source: '', intro: null, books: [], changes: [], repos: [] };

// draw(page, dash, text, refused) puts what markdown(text, link) makes into #drawn, in the
// real Runbooks page, and gives #drawn. Its link gives go/<href>, or '' for an
// href in refused.
async function draw(page, dash, text, refused = []) {
  await dash.open('runbooks.html', { 'api/runbooks': RUNBOOKS });
  await page.evaluate(([text, refused]) => {
    const box = document.createElement('div');
    box.id = 'drawn';
    box.append(...markdown(text, href => refused.includes(href) ? '' : `go/${href}`));
    document.querySelector('main').append(box);
  }, [text, refused]);
  return page.locator('#drawn');
}
const html = box => box.evaluate(e => e.innerHTML);

test.describe('links', () => {
  test('a named link goes where link says', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Read [the other runbook](other.md#before-you-start) first.');
    expect(await html(box)).toBe('<p>Read <a href="go/other.md#before-you-start">the other runbook</a> first.</p>');
  });

  test('an address in angle brackets becomes a link', async ({ page, dash }) => {
    const box = await draw(page, dash, 'See <https://status.example.com/page?a=1>.');
    expect(await html(box)).toBe('<p>See <a href="go/https://status.example.com/page?a=1">https://status.example.com/page?a=1</a>.</p>');
  });

  test('a bare address becomes a link, without the full stop after it', async ({ page, dash }) => {
    const box = await draw(page, dash, 'It lives at https://example.com/runbooks/disks. Open it.');
    expect(await html(box)).toBe('<p>It lives at <a href="go/https://example.com/runbooks/disks">https://example.com/runbooks/disks</a>. Open it.</p>');
  });

  test('a bare address becomes a link, without the comma after it', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Try https://example.com/runbooks/fans, then ask.');
    expect(await html(box)).toBe('<p>Try <a href="go/https://example.com/runbooks/fans">https://example.com/runbooks/fans</a>, then ask.</p>');
  });

  test('an http:// address in angle brackets becomes a link', async ({ page, dash }) => {
    const box = await draw(page, dash, 'The switch is at <http://switch.example.com/ports> today.');
    expect(await html(box)).toBe('<p>The switch is at <a href="go/http://switch.example.com/ports">http://switch.example.com/ports</a> today.</p>');
  });

  test('a bare address becomes a link, without the ), ; or : after it', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Both (see https://example.com/runbooks/ups) and https://example.com/runbooks/fans; read https://example.com/runbooks/disks: it helps.');
    expect(await html(box)).toBe('<p>Both (see <a href="go/https://example.com/runbooks/ups">https://example.com/runbooks/ups</a>)'
      + ' and <a href="go/https://example.com/runbooks/fans">https://example.com/runbooks/fans</a>;'
      + ' read <a href="go/https://example.com/runbooks/disks">https://example.com/runbooks/disks</a>: it helps.</p>');
  });

  test('a bare http:// address becomes a link', async ({ page, dash }) => {
    const box = await draw(page, dash, 'The switch is at http://switch.example.com/ports today.');
    expect(await html(box)).toBe('<p>The switch is at <a href="go/http://switch.example.com/ports">http://switch.example.com/ports</a> today.</p>');
  });

  test("a pair of parentheses in a named link's address belongs to it", async ({ page, dash }) => {
    const box = await draw(page, dash, 'Read [the page](https://example.com/a_(b)).');
    expect(await html(box)).toBe('<p>Read <a href="go/https://example.com/a_(b)">the page</a>.</p>');
  });

  test("a later ) closes a ( in a named link's address", async ({ page, dash }) => {
    const box = await draw(page, dash, 'See ([x](a(b)) first.');
    expect(await html(box)).toBe('<p>See (<a href="go/a(b)">x</a> first.</p>');
  });

  test('a named link inside parentheses ends at the first )', async ({ page, dash }) => {
    const box = await draw(page, dash, 'See ([x](a.md)) first.');
    expect(await html(box)).toBe('<p>See (<a href="go/a.md">x</a>) first.</p>');
  });

  test("a ( that nothing closes stays in a named link's address", async ({ page, dash }) => {
    const end = await draw(page, dash, 'See [x](a(b)');
    expect(await html(end)).toBe('<p>See <a href="go/a(b">x</a></p>');
    const space = await draw(page, dash, 'See [x](a(b) first.');
    expect(await html(space)).toBe('<p>See <a href="go/a(b">x</a> first.</p>');
  });

  test("a link that link refuses shows as text", async ({ page, dash }) => {
    const box = await draw(page, dash, 'Not [this one](ftp://files.example.com/x), <https://no.example.com/> or https://nope.example.com/x.',
      ['ftp://files.example.com/x', 'https://no.example.com/', 'https://nope.example.com/x']);
    expect(await html(box)).toBe('<p>Not <span>this one</span>, <span>https://no.example.com/</span> or <span>https://nope.example.com/x</span>.</p>');
  });
});

test.describe('inline', () => {
  test('bold, emphasis and code', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Stop **every app** on it, *then* run `talosctl reboot --wait`.');
    expect(await html(box)).toBe('<p>Stop <strong>every app</strong> on it, <em>then</em> run <code>talosctl reboot --wait</code>.</p>');
  });

  test('two bold parts, and two emphasised ones, stay separate', async ({ page, dash }) => {
    const box = await draw(page, dash, ['Pull **the plug** and **the cable**.', '', 'Check *this* and *that*.'].join('\n'));
    expect(await html(box)).toBe('<p>Pull <strong>the plug</strong> and <strong>the cable</strong>.</p><p>Check <em>this</em> and <em>that</em>.</p>');
  });

  test('code inside emphasis', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Then *run `talosctl health` again* and wait.');
    expect(await html(box)).toBe('<p>Then <em>run <code>talosctl health</code> again</em> and wait.</p>');
  });

  test("code inside a link's name", async ({ page, dash }) => {
    const box = await draw(page, dash, 'Read [the `disks` runbook](disks.md).');
    expect(await html(box)).toBe('<p>Read <a href="go/disks.md">the <code>disks</code> runbook</a>.</p>');
  });

  test('code inside bold', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Then **run `talosctl health` again** and wait.');
    expect(await html(box)).toBe('<p>Then <strong>run <code>talosctl health</code> again</strong> and wait.</p>');
  });

  test('emphasis inside bold, with text after it', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Then **check *both* cables** at the back.');
    expect(await html(box)).toBe('<p>Then <strong>check <em>both</em> cables</strong> at the back.</p>');
  });

  test('code in double backticks can hold a backtick', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Quote it as ``echo `hostname`x`` in the shell.');
    expect(await html(box)).toBe('<p>Quote it as <code>echo `hostname`x</code> in the shell.</p>');
  });

  test('code keeps the Markdown characters inside it', async ({ page, dash }) => {
    const box = await draw(page, dash, 'Type `**not bold** [or](a-link)`.');
    expect(await html(box)).toBe('<p>Type <code>**not bold** [or](a-link)</code>.</p>');
  });
});

test.describe('headings', () => {
  test('each is one level lower than in the file, down to h6, with its anchor in data-at', async ({ page, dash }) => {
    const box = await draw(page, dash, ['# One', '## Before you start', '### If it’s **still** down', '#### Four', '##### Five', '###### Six, and more!'].join('\n'));
    expect(await html(box)).toBe([
      '<h2 data-at="one">One</h2>',
      '<h3 data-at="before-you-start">Before you start</h3>',
      '<h4 data-at="if-its-still-down">If it’s <strong>still</strong> down</h4>',
      '<h5 data-at="four">Four</h5>',
      '<h6 data-at="five">Five</h6>',
      '<h6 data-at="six-and-more">Six, and more!</h6>',
    ].join(''));
  });
});

test.describe('lists', () => {
  test('bulleted', async ({ page, dash }) => {
    const box = await draw(page, dash, ['- The **drive**', '* The cable', '- The board'].join('\n'));
    expect(await html(box)).toBe('<ul><li>The <strong>drive</strong></li><li>The cable</li><li>The board</li></ul>');
  });

  test('numbered, keeping the first number', async ({ page, dash }) => {
    const box = await draw(page, dash, ['3. Drain the node.', '4) Take the drive out.', '5. Put the new one in.'].join('\n'));
    expect(await html(box)).toBe('<ol start="3"><li>Drain the node.</li><li>Take the drive out.</li><li>Put the new one in.</li></ol>');
  });

  test('a bulleted list directly followed by a numbered one makes two lists', async ({ page, dash }) => {
    const box = await draw(page, dash, ['- The drive', '- The cable', '1. Drain the node.', '2. Swap them.'].join('\n'));
    expect(await html(box)).toBe('<ul><li>The drive</li><li>The cable</li></ul><ol start="1"><li>Drain the node.</li><li>Swap them.</li></ol>');
  });

  test('nested', async ({ page, dash }) => {
    const box = await draw(page, dash, [
      '1. Check the board:', '   - its light', '   - its cable', '     1. at the switch', '2. Start it.',
    ].join('\n'));
    expect(await html(box)).toBe('<ol start="1"><li>Check the board:<ul><li>its light</li><li>its cable<ol start="1"><li>at the switch</li></ol></li></ul></li><li>Start it.</li></ol>');
  });

  test('a wrapped line stays in its item', async ({ page, dash }) => {
    const box = await draw(page, dash, ['- Wait until the node says it is', 'ready, which can take a while.', '- Then go on.'].join('\n'));
    expect(await html(box)).toBe('<ul><li>Wait until the node says it is ready, which can take a while.</li><li>Then go on.</li></ul>');
  });

  test('a code block inside a step', async ({ page, dash }) => {
    const box = await draw(page, dash, ['1. Restart it:', '', '   ```bash', '   kubectl rollout restart deployment/example', '   ```', '', '2. Check it.'].join('\n'));
    expect(await html(box)).toBe('<ol start="1"><li>Restart it:<div class="code"><pre tabindex="0"><code>kubectl rollout restart deployment/example</code></pre></div></li><li>Check it.</li></ol>');
  });
});

test.describe('tables', () => {
  test('a header and rows', async ({ page, dash }) => {
    const box = await draw(page, dash, ['| What you see | What to do |', '|---|:---:|', '| It’s red | Restart it |', '| It’s grey | Wait |'].join('\n'));
    expect(await html(box)).toBe('<div class="wide"><table><thead><tr><th>What you see</th><th>What to do</th></tr></thead>'
      + '<tbody><tr><td>It’s red</td><td>Restart it</td></tr><tr><td>It’s grey</td><td>Wait</td></tr></tbody></table></div>');
  });

  test('inline formatting in cells', async ({ page, dash }) => {
    const box = await draw(page, dash, ['| Setting | Why |', '|---|---|', '| `DATA_DIR` | **Needed**, see [setup](setup.md) |'].join('\n'));
    expect(await html(box.locator('tbody'))).toBe('<tr><td><code>DATA_DIR</code></td><td><strong>Needed</strong>, see <a href="go/setup.md">setup</a></td></tr>');
  });

  test('inline formatting in header cells', async ({ page, dash }) => {
    const box = await draw(page, dash, ['| `DATA_DIR` | **Needed** | See [setup](setup.md) |', '|---|---|---|', '| a | b | c |'].join('\n'));
    expect(await html(box.locator('thead'))).toBe('<tr><th><code>DATA_DIR</code></th><th><strong>Needed</strong></th><th>See <a href="go/setup.md">setup</a></th></tr>');
  });

  test('two escaped | in one cell both show as a plain |', async ({ page, dash }) => {
    const box = await draw(page, dash, ['| Command | Does |', '|---|---|', '| `a \\| b \\| c` | pipes a \\| b \\| c |'].join('\n'));
    expect(await html(box.locator('tbody'))).toBe('<tr><td><code>a | b | c</code></td><td>pipes a | b | c</td></tr>');
  });

  test('an escaped | shows as a plain |', async ({ page, dash }) => {
    const box = await draw(page, dash, ['| Command | Does |', '|---|---|', '| `a \\| b` | pipes a into b \\| c |'].join('\n'));
    expect(await html(box.locator('tbody'))).toBe('<tr><td><code>a | b</code></td><td>pipes a into b | c</td></tr>');
  });
});

test.describe('code blocks', () => {
  const lines = ['for node in one two; do', '', '    talosctl -n "$node" reboot  # **not bold**, [not](a-link)', '', '', '| not | a table |', '# not a heading', '- not a list', 'done'];

  test('keep their text exactly', async ({ page, dash }) => {
    const box = await draw(page, dash, ['```sh', ...lines, '```'].join('\n'));
    await expect(box.locator('> *')).toHaveCount(1);
    expect(await box.locator('.code > pre > code').evaluate(e => e.textContent)).toBe(lines.join('\n'));
    await expect(box.locator('.code *:not(pre, code)')).toHaveCount(0);
  });

  test('keep blank and indented lines and spaces at their start and end', async ({ page, dash }) => {
    const blank = ['', 'echo one   ', 'echo two', ''], indented = ['    echo three', 'echo four'];
    const box = await draw(page, dash, ['```', ...blank, '```', '', '```', ...indented, '```'].join('\n'));
    expect(await box.locator('.code > pre > code').evaluateAll(es => es.map(e => e.textContent))).toEqual([blank.join('\n'), indented.join('\n')]);
  });

  test('can be focused with the keyboard', async ({ page, dash }) => {
    const box = await draw(page, dash, ['Before [it](before.md).', '', '```', 'a line far too long to fit', '```'].join('\n'));
    await box.getByRole('link', { name: 'it' }).focus();
    await page.keyboard.press('Tab');
    await expect(box.locator('pre')).toBeFocused();
  });

  test("inside a step, lose the step's own indentation", async ({ page, dash }) => {
    const box = await draw(page, dash, ['1. Run:', '', '   ```', '   if true; then', '     echo "still indented"', '', '   fi', '   ```'].join('\n'));
    expect(await box.locator('li code').evaluate(e => e.textContent)).toBe('if true; then\n  echo "still indented"\n\nfi');
  });
});

test.describe('safety', () => {
  const tags = ['<img src="x.png" onerror="window.ran = true">', '<script>window.ran = true</script>'];

  test('HTML in the text shows as text and never becomes an element', async ({ page, dash }) => {
    const text = [
      `A paragraph ${tags[0]} and ${tags[1]}.`, '',
      `## A heading ${tags[0]}`, '',
      `- An item ${tags[1]}`, '',
      '| A | B |', '|---|---|', `| ${tags[0]} | **${tags[1]}** |`, '',
      '```', tags[0], '```',
    ].join('\n');
    const box = await draw(page, dash, text);
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('p').first()).toHaveText(`A paragraph ${tags[0]} and ${tags[1]}.`);
    await expect(box.locator('h3')).toHaveText(`A heading ${tags[0]}`);
    await expect(box.locator('li')).toHaveText(`An item ${tags[1]}`);
    await expect(box.locator('td')).toHaveText(tags);
    await expect(box.locator('td strong')).toHaveText(tags[1]);
    await expect(box.locator('.code code')).toHaveText(tags[0]);
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test('HTML in inline code shows as text and never becomes an element', async ({ page, dash }) => {
    const box = await draw(page, dash, `Run \`${tags[0]}\` and \`${tags[1]}\`.`);
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('code')).toHaveText(tags);
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test('HTML before bold, emphasis, inline code or a link shows as text and never becomes an element', async ({ page, dash }) => {
    const box = await draw(page, dash, [
      `${tags[0]} before **bold**.`, '',
      `${tags[1]} before *emphasis*.`, '',
      `${tags[0]} before \`code\`.`, '',
      `${tags[1]} before [a link](a.md).`,
    ].join('\n'));
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('p')).toHaveText([
      `${tags[0]} before bold.`, `${tags[1]} before emphasis.`, `${tags[0]} before code.`, `${tags[1]} before a link.`,
    ]);
    await expect(box.locator('p > :is(strong, em, code, a)')).toHaveText(['bold', 'emphasis', 'code', 'a link']);
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test('HTML after bold, emphasis, inline code or a link shows as text and never becomes an element', async ({ page, dash }) => {
    const box = await draw(page, dash, [
      `After **bold** ${tags[0]}`, '',
      `After *emphasis* ${tags[1]}`, '',
      `After \`code\` ${tags[0]}`, '',
      `After [a link](a.md) ${tags[1]}`, '',
      `Between **bold** ${tags[0]} and *emphasis*.`,
    ].join('\n'));
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('p')).toHaveText([
      `After bold ${tags[0]}`, `After emphasis ${tags[1]}`, `After code ${tags[0]}`, `After a link ${tags[1]}`, `Between bold ${tags[0]} and emphasis.`,
    ]);
    await expect(box.locator('p > :is(strong, em, code, a)')).toHaveText(['bold', 'emphasis', 'code', 'a link', 'bold', 'emphasis']);
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test('HTML before a bare address shows as text and never becomes an element', async ({ page, dash }) => {
    const box = await draw(page, dash, `${tags[0]} ${tags[1]} see https://example.com/runbooks/disks today.`);
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('p')).toHaveText(`${tags[0]} ${tags[1]} see https://example.com/runbooks/disks today.`);
    await expect(box.locator('p > a')).toHaveText('https://example.com/runbooks/disks');
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test("HTML in a table's header cell shows as text and never becomes an element", async ({ page, dash }) => {
    const box = await draw(page, dash, [`| ${tags[0]} | **${tags[1]}** |`, '|---|---|', '| a | b |'].join('\n'));
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('th')).toHaveText(tags);
    await expect(box.locator('th strong')).toHaveText(tags[1]);
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test("HTML in the name of a link that's refused shows as text and never becomes an element", async ({ page, dash }) => {
    const box = await draw(page, dash, `Not [${tags[0]}](no.md) or [${tags[1]} **here**](no.md).`, ['no.md']);
    await expect(box.locator('img, script, a')).toHaveCount(0);
    await expect(box.locator('p > span')).toHaveText([tags[0], `${tags[1]} here`]);
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test('HTML in code in double backticks shows as text and never becomes an element', async ({ page, dash }) => {
    const box = await draw(page, dash, `Run \`\`${tags[0]}\`\` and \`\`${tags[1]}\`\`.`);
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('code')).toHaveText(tags);
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });

  test("HTML inside bold, emphasis or a link's name shows as text and never becomes an element", async ({ page, dash }) => {
    const box = await draw(page, dash, `In **${tags[0]}**, *${tags[1]}* and [${tags[0]}](a.md).`);
    await expect(box.locator('img, script')).toHaveCount(0);
    await expect(box.locator('p > :is(strong, em, a)')).toHaveText([tags[0], tags[1], tags[0]]);
    await expect(box.locator('a')).toHaveAttribute('href', 'go/a.md');
    expect(await page.evaluate(() => window.ran)).toBeUndefined();
  });
});

test('one whole runbook', async ({ page, dash }) => {
  const book = [
    'Replace a drive on a worker **before** it fails. The board list is at <https://boards.example.com/>.', '',
    '## Before you start', '',
    '- Read [the `drain` notes](drain.md#why).',
    '- Check https://status.example.com/. It should be green.', '',
    '## Steps', '',
    '1. Drain the node:', '',
    '   ```bash',
    '   kubectl drain example-worker-one \\',
    '     --ignore-daemonsets',
    '   ```', '',
    '2. Take the drive out. It is held by two screws, and',
    'a clip at the back.',
    '   - Keep the *screws*.',
    '   - Don’t touch the board.',
    '3. Put the new one in.',
    '4. Note it with `echo \'<b>swapped</b>\' >> notes.html`.', '',
    '### If it won’t start', '',
    'If the log says <span class="err">no disk</span>, **stop** and read the table.', '',
    '| What you see | What to do |', '|---|---|',
    '| `no disk` | Check the cable, then see [disks](disks.md) |',
    '| a \\| in the log | Nothing |', '',
    'Ask on <https://chat.example.com/>, not https://old.example.com/.',
  ].join('\n');
  const box = await draw(page, dash, book, ['https://old.example.com/']);
  expect(await html(box)).toBe([
    '<p>Replace a drive on a worker <strong>before</strong> it fails. The board list is at <a href="go/https://boards.example.com/">https://boards.example.com/</a>.</p>',
    '<h3 data-at="before-you-start">Before you start</h3>',
    '<ul><li>Read <a href="go/drain.md#why">the <code>drain</code> notes</a>.</li>',
    '<li>Check <a href="go/https://status.example.com/">https://status.example.com/</a>. It should be green.</li></ul>',
    '<h3 data-at="steps">Steps</h3>',
    '<ol start="1"><li>Drain the node:<div class="code"><pre tabindex="0"><code>kubectl drain example-worker-one \\\n  --ignore-daemonsets</code></pre></div></li>',
    '<li>Take the drive out. It is held by two screws, and a clip at the back.<ul><li>Keep the <em>screws</em>.</li><li>Don’t touch the board.</li></ul></li>',
    '<li>Put the new one in.</li><li>Note it with <code>echo \'&lt;b&gt;swapped&lt;/b&gt;\' &gt;&gt; notes.html</code>.</li></ol>',
    '<h4 data-at="if-it-wont-start">If it won’t start</h4>',
    '<p>If the log says &lt;span class="err"&gt;no disk&lt;/span&gt;, <strong>stop</strong> and read the table.</p>',
    '<div class="wide"><table><thead><tr><th>What you see</th><th>What to do</th></tr></thead><tbody>',
    '<tr><td><code>no disk</code></td><td>Check the cable, then see <a href="go/disks.md">disks</a></td></tr>',
    '<tr><td>a | in the log</td><td>Nothing</td></tr></tbody></table></div>',
    '<p>Ask on <a href="go/https://chat.example.com/">https://chat.example.com/</a>, not <span>https://old.example.com/</span>.</p>',
  ].join(''));
});
