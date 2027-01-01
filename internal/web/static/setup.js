// The Setup tab: update NetBox from a network scan, and install Talos on a Pi.
const time = t => new Date(t).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', second: '2-digit' });
const day = t => new Date(t).toDateString() === new Date().toDateString() ? time(t) : new Date(t).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
const FINAL = ['done', 'failed', 'stopped', 'expired'];

let data = null, chosen = null, timer = 0, wasBusy = false;
const job = () => data.installer.status?.job;
const boardOf = j => data.boards.find(b => b.mac === j.mac); // it may have a new name by now
const busy = () => { const j = job(); return !!j && !FINAL.includes(j.state); };

async function send(path, body) {
  try {
    const res = await fetch(`api/setup/${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    const got = await res.json();
    return res.ok ? '' : got.error || 'It’s busy. Try again in a moment.';
  } catch { return 'The dashboard isn’t answering.'; }
}

// Options are only rebuilt when they change, so a choice isn't lost on refresh.
function options(select, list) {
  const shown = JSON.stringify(list);
  if (select.dataset.shown === shown) return;
  const was = select.value;
  select.dataset.shown = shown;
  select.replaceChildren(...list.map(([value, text]) => el('option', { value, textContent: text })));
  if (list.some(([v]) => v === was)) select.value = was;
}

// A button that opens and closes the part of the page it's about.
function toggle(button, open = $(button.getAttribute('aria-controls')).hidden) {
  $(button.getAttribute('aria-controls')).hidden = !open;
  button.setAttribute('aria-expanded', open);
}
const opener = id => document.querySelector(`[aria-controls=${id}]`);

function renderScan() {
  const { configured, ok, status: s } = data.scanner;
  $('fact-scan').hidden = !configured;
  if (!configured) return;
  $('scan-now').disabled = !ok || s.running;
  // It only knows of scans since it started, not of the ones each morning.
  $('scan-state').textContent = !ok ? 'Not answering' : s.running ? 'Updating' : s.finished ? `${s.ok ? 'Updated' : 'Failed'} ${when(new Date(s.finished))}` : 'Updated daily';
  const lines = ok && !s.running ? s.lines : [];
  opener('scan').hidden = !lines.length;
  if (!lines.length) toggle(opener('scan'), false);
  $('scan-log').className = `log ${ok && !s.ok ? 'bad' : ''}`;
  $('scan-log').replaceChildren(...lines.map(l => el('li', { textContent: l })));
}

// Newest first.
const logLines = j => j.log.toReversed().map(l => el('li', {}, el('time', { textContent: time(l.at * 1000) }), el('span', { textContent: l.text })));

// A check or an install that's going on. Each stage begins with a line in the installer's log.
const STAGES = { check: [['Waiting for the Pi', /^Waiting/], ['Looking at its drives', /^Started/]],
  install: [['Waiting for the Pi', /^Waiting/], ['Starting', /^Started/], ['Downloading', /^Downloading/], ['Writing', /^Erasing/], ['Checking', /^Checking/]] };
function renderNow() {
  const j = job(), on = busy();
  $('now').hidden = !on;
  if (!on) return;
  const waiting = j.state === 'waiting', stages = STAGES[j.mode];
  const at = Math.max(0, stages.findLastIndex(([, starts]) => j.log.some(l => starts.test(l.text))));
  $('now-title').textContent = `${j.mode === 'install' ? 'Installing on' : 'Checking'} ${j.name}`;
  $('stages').replaceChildren(...stages.map(([name], i) => {
    const li = el('li', { className: i < at ? 'past' : '', textContent: name });
    if (i === at) li.setAttribute('aria-current', 'step');
    return li;
  }));
  $('now-hint').replaceChildren(...(waiting ? [
    el('strong', { textContent: 'Turn the Pi on now, then leave it plugged in. ' }),
    'It takes about a minute to load the installer, and nothing shows here until it has. If its drive already has a system on it, it has to be told to start from the network. ',
    ...(data.runbooks ? [el('a', { href: 'runbooks.html#install-over-the-network', textContent: 'How to do that' }), '. '] : []),
    `It gives up at ${time(j.deadline * 1000)}.`]
    : [el('strong', { textContent: j.mode === 'install' ? 'Leave the Pi’s power on until this is finished.' : 'Nothing is being written.' })]));
  $('now-log').replaceChildren(...logLines(j));
  $('halt').hidden = !waiting;
}

// The one before: what came of it, and what's next for that Pi.
function renderLast() {
  const j = job(), hide = !j || busy();
  $('fact-last').hidden = hide;
  $('next').hidden = true;
  if (hide) { toggle(opener('last'), false); return; }
  const b = boardOf(j), name = b?.name || j.name, install = j.mode === 'install', bad = ['failed', 'expired'].includes(j.state);
  $('last-kind').textContent = install ? 'Last install' : 'Last check';
  $('last-name').textContent = name;
  $('last-state').textContent = `${{ done: 'Finished', failed: 'Failed', stopped: 'Stopped', expired: 'Gave up' }[j.state]} ${when(new Date(j.log.at(-1).at * 1000))}`;
  $('last-title').textContent = `${install ? 'Installing on' : 'Checking'} ${j.name}${name !== j.name ? `, now ${name}` : ''}`;
  $('last-log').className = `log ${bad ? 'bad' : ''}`;
  $('last-log').replaceChildren(...logLines(j));
  const next = bad ? [el('strong', { textContent: `${name}: ` }), j.log.at(-1).text]
    : j.state === 'done' && install && data.clusterOk && !b?.inCluster ? [el('strong', { textContent: `Talos is on ${name}. ` }), 'Next, label it in Omni so that it joins the cluster. NetBox gets its new name by itself. ', book('add-a-worker', 'How to label it')] : [];
  $('next').hidden = !next.length;
  $('next').replaceChildren(...next);
}

const imagesFor = b => Object.entries(data.installer.status.images).filter(([, i]) => b.model.startsWith(i.model));
const shortModel = m => m.replace('Raspberry ', '').replace(/ Model (\w)$/, '$1');

// Cards are only rebuilt when they change, so the focus isn't lost on refresh.
function cards(box, pis) {
  const shown = JSON.stringify([pis, chosen]);
  if (box.dataset.shown === shown) return;
  box.dataset.shown = shown;
  const at = box.contains(document.activeElement) ? document.activeElement.dataset.pi : '';
  box.replaceChildren(...pis.map(b => {
    const k = el('button', { type: 'button', ariaPressed: String(b.name === chosen), onclick: () => pick(b.name) },
      el('b', { textContent: b.name }), el('small', { textContent: shortModel(b.model) }), el('small', { textContent: b.mac }));
    k.dataset.pi = b.name;
    return k;
  }));
  if (at) [...box.children].find(k => k.dataset.pi === at)?.focus();
}
function pick(name) {
  chosen = name; $('confirm').value = ''; $('error').textContent = '';
  render();
}

function renderPick() {
  const pis = data.boards.filter(b => b.mac !== data.installer.status.self), free = pis.filter(b => !b.inCluster), members = pis.length - free.length;
  $('fact-pis').hidden = !data.clusterOk;
  $('pis-count').textContent = `${members} in the cluster`;
  $('pis-ready').textContent = `${free.length || 'None'} ready to install`;
  if (!free.some(b => b.name === chosen)) chosen = null;
  if (!chosen && free.length === 1) chosen = free[0].name; // nothing to choose between
  cards($('ready'), free);
  $('none').hidden = !!free.length;
  $('none').replaceChildren('No Pis are waiting. Add a new one, or ', book('reflash-a-board', 'reinstall one from the cluster') || 'reinstall one from the cluster', ' by hand.');
  $('netbox').removeAttribute('href');
  if (data.netbox) $('netbox').href = data.netbox;
}

const book = (name, text) => data.runbooks ? el('a', { href: `runbooks.html#${name}`, textContent: text }) : '';

function renderForm() {
  const b = data.boards.find(x => x.name === chosen), images = b ? imagesFor(b) : [];
  $('blocked').hidden = !b || !!images.length;
  if (b && !images.length) $('blocked').replaceChildren(`There’s no Talos image for a ${b.model} yet. Add one to the installer first. `,
    el('a', { href: 'https://github.com/zachthieme/home-lab/blob/main/netinstall/README.md#add-an-image', textContent: 'How to add one' }));
  $('form').hidden = !images.length;
  if ($('form').hidden) return;
  options($('image'), images.map(([n, i]) => [n, `Talos ${i.talos} for ${i.model}`]));
  const checked = job()?.mac === b.mac ? (job().disks || '').split(';').map(d => d.trim()).filter(Boolean) : [];
  options($('disk'), [['auto', 'The only drive in it'], ...checked.map(d => [d.split(' ')[0], d])]);
  $('drives').textContent = checked.length ? `Found in it: ${plural(checked.length, 'drive')}.` : 'If it has more than one drive, check it first. Then you can pick one here.';
  $('confirm-label').firstElementChild.textContent = `Type ${b.name} to confirm`;
  $('check').disabled = false;
  $('erase').disabled = $('confirm').value.trim() !== b.name;
}

function render() {
  const { configured, ok } = data.installer;
  $('loading').hidden = true;
  $('how').hidden = !data.runbooks;
  renderScan();
  const troubles = [configured && !ok && 'The installer isn’t answering, so nothing can be installed right now.', configured && !data.boardsOk && 'NetBox isn’t answering, so the list of Pis may be missing or old.',
    configured && !data.clusterOk && 'The cluster isn’t answering, so it isn’t clear which Pis it’s using. Installing is off until it does.'].filter(Boolean);
  $('notice').hidden = !troubles.length;
  $('notice').textContent = troubles.join(' ');
  const on = configured && ok;
  $('install').hidden = !on || !data.clusterOk || busy();
  if (!on) { $('now').hidden = $('next').hidden = $('fact-pis').hidden = $('fact-last').hidden = true; toggle(opener('last'), false); return; }
  renderNow();
  renderLast();
  renderPick();
  renderForm();
  if (wasBusy !== busy()) { // the page changes shape: say where things are now
    wasBusy = busy();
    if (wasBusy) $('now-title').focus();
  }
}

async function load(fresh) {
  clearTimeout(timer);
  try {
    const res = await fetch(`api/setup${fresh === true ? '?fresh' : ''}`, { cache: 'no-store' });
    if (!res.ok) throw new Error(res.status);
    data = await res.json();
    render();
  } catch (e) {
    $('loading').hidden = true;
    $('notice').hidden = false;
    $('notice').textContent = 'The dashboard isn’t answering. What’s shown may be old.';
    console.error(e);
  }
  clearTimeout(timer);
  timer = setTimeout(load, data && (busy() || data.scanner.status?.running) ? 2000 : 15000);
}

async function start(mode) {
  $('check').disabled = $('erase').disabled = true;
  $('error').textContent = await send('start', { name: chosen, mode, image: $('image').value, disk: $('disk').value, password: $('password').value });
  $('confirm').value = '';
  if (!$('error').textContent) $('password').value = '';
  await load();
}

$('again').addEventListener('click', async () => {
  const had = data.boards.length;
  $('again').disabled = true; $('again-state').textContent = 'Asking NetBox…';
  await load(true);
  const more = data.boards.length - had;
  $('again').disabled = false;
  $('again-state').textContent = !data.boardsOk ? 'NetBox isn’t answering.' : more > 0 ? `Found ${plural(more, 'new Pi')}.` : 'Nothing new. Check that the MAC address is set as primary.';
});
$('scan-now').addEventListener('click', async () => {
  $('scan-now').disabled = true;
  const wrong = await send('scan', {});
  await load();
  if (wrong) $('scan-state').textContent = wrong;
});
$('form').addEventListener('submit', e => { e.preventDefault(); if (!busy()) start('check'); });
$('erase').addEventListener('click', () => { if ($('form').reportValidity()) start('install'); });
$('halt').addEventListener('submit', async e => {
  e.preventDefault();
  $('halt-error').textContent = await send('stop', { password: $('halt-password').value });
  if (!$('halt-error').textContent) $('halt-password').value = '';
  await load();
});
for (const b of document.querySelectorAll('.more, #add')) b.addEventListener('click', () => toggle(b));
$('confirm').addEventListener('input', renderForm);
document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
load();
