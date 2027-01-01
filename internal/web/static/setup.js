// The Setup tab: scan the network into NetBox, and install Talos on a Pi.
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

function renderScan() {
  const { configured, ok, status: s } = data.scanner;
  $('scan').hidden = !configured;
  if (!configured) return;
  $('scan-now').disabled = !ok || s.running;
  $('scan-state').textContent = !ok ? 'The scanner isn’t answering.' : s.running ? `Scanning since ${time(s.started)}` : s.finished ? `${s.ok ? 'Finished' : 'Failed'} at ${day(s.finished)}` : '';
  const lines = ok && !s.running ? s.lines : [];
  $('scan-log').hidden = !lines.length;
  $('scan-log').className = `log ${ok && !s.ok ? 'bad' : ''}`;
  $('scan-log').replaceChildren(...lines.map(l => el('li', { textContent: l })));
}

const logLines = j => j.log.map(l => el('li', {}, el('time', { textContent: time(l.at * 1000) }), el('span', { textContent: l.text })));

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
}

// The one before: what came of it, and what's next for that Pi.
function renderLast() {
  const j = job();
  $('last').hidden = !j || busy();
  if ($('last').hidden) return;
  const b = boardOf(j), now = b && b.name !== j.name ? `, now ${b.name}` : '';
  $('last-title').textContent = `${j.mode === 'install' ? 'Install on' : 'Check of'} ${j.name}${now}: ${{ done: 'finished', failed: 'failed', stopped: 'stopped', expired: 'gave up' }[j.state]}, ${day(j.log.at(-1).at * 1000)}.`;
  const label = j.state === 'done' && j.mode === 'install' && !b?.inCluster;
  $('last-hint').replaceChildren(...(j.state === 'done' && j.mode === 'install' ? (label
    ? ['Next, label it in Omni so that it joins the cluster. NetBox gets its new name by itself. ', ...(data.runbooks ? [el('a', { href: 'runbooks.html#add-a-worker', textContent: 'How to label it' })] : [])]
    : ['It’s in the cluster.']) : j.state === 'done' ? [`Drives: ${(j.disks || 'none found').replace(/;\s*$/, '')}`] : [j.log.at(-1).text]));
  $('last-log').className = `log ${['failed', 'expired'].includes(j.state) ? 'bad' : ''}`;
  $('last-log').replaceChildren(...logLines(j));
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
  for (const id of ['blocked', 'form']) if (!$(id).hidden) $(id).scrollIntoView({ block: 'nearest' });
}

function renderPick() {
  const pis = data.boards.filter(b => b.mac !== data.installer.status.self), free = pis.filter(b => !b.inCluster), members = pis.filter(b => b.inCluster);
  if (!pis.some(b => b.name === chosen)) chosen = null;
  if (!chosen && free.length === 1) chosen = free[0].name; // nothing to choose between
  cards($('ready'), free);
  cards($('inside'), members);
  if (!free.length && $('none').hidden) $('new').open = true; // nothing else to do here
  $('none').hidden = !!free.length;
  $('none').textContent = members.length ? `None is free: all ${members.length} Pis that NetBox knows are in the cluster. Add a new one, or take one out of the cluster first.` : 'NetBox has no Raspberry Pi with a MAC address yet.';
  $('members').hidden = !members.length;
  $('members').querySelector('summary').textContent = `Reinstall one that’s in the cluster (${members.length})`;
  $('netbox').removeAttribute('href');
  if (data.netbox) $('netbox').href = data.netbox;
}

const book = (name, text) => data.runbooks ? el('a', { href: `runbooks.html#${name}`, textContent: text }) : text;

// What stands in the way of installing the chosen Pi, if anything.
function renderBlocked(b) {
  const steps = [];
  if (b?.inCluster) steps.push(['Take it out of the cluster, and remove it from Omni. ', book('reflash-a-board', 'How to do that')],
    ['Flash its drive by hand, as that runbook says. A Pi that already runs Talos keeps starting from its own drive, so it can’t be reinstalled from this page yet.']);
  else if (b && !imagesFor(b).length) steps.push([`There’s no Talos image for a ${b.model} yet. Add one to the installer, then come back. `,
    el('a', { href: 'https://github.com/zachthieme/home-lab/blob/main/netinstall/README.md#add-an-image', textContent: 'How to add one' })]);
  $('blocked').hidden = !steps.length;
  $('blocked-title').textContent = b?.inCluster ? `${b.name} is in the cluster` : 'An image is missing';
  $('blocked-steps').replaceChildren(...steps.map(s => el('li', {}, ...s)));
  return steps.length > 0;
}

function renderForm() {
  const b = data.boards.find(x => x.name === chosen), waiting = job()?.state === 'waiting';
  const blocked = !busy() && renderBlocked(b);
  if (busy()) $('blocked').hidden = true;
  $('form').hidden = busy() ? !waiting : !b || blocked;
  if ($('form').hidden) return;
  $('what').hidden = $('choices').hidden = busy();
  $('stop').hidden = !waiting;
  $('go').classList.toggle('only', busy());
  $('go-title').textContent = busy() ? 'Changed your mind?' : 'Check it, then install';
  if (busy()) return;
  options($('image'), imagesFor(b).map(([n, i]) => [n, `Talos ${i.talos} for ${i.model}`]));
  const checked = job()?.mac === b.mac ? (job().disks || '').split(';').map(d => d.trim()).filter(Boolean) : [];
  options($('disk'), [['auto', 'The only drive in it'], ...checked.map(d => [d.split(' ')[0], d])]);
  $('erases').textContent = 'Erases everything on the drive, then writes Talos to it.';
  $('confirm-label').firstElementChild.textContent = `Type ${b.name} to confirm`;
  $('check').disabled = false;
  $('erase').disabled = $('confirm').value.trim() !== b.name;
}

function render() {
  const { configured, ok } = data.installer;
  $('loading').hidden = true;
  $('how').hidden = !data.runbooks;
  renderScan();
  $('install').hidden = !configured;
  const troubles = [configured && !ok && 'The installer isn’t answering, so nothing can be installed right now.', configured && !data.boardsOk && 'NetBox isn’t answering, so the list of Pis may be missing or old.',
    configured && !data.clusterOk && 'The cluster isn’t answering, so it isn’t clear which Pis it’s using. Installing is off until it does.'].filter(Boolean);
  $('notice').hidden = !troubles.length;
  $('notice').textContent = troubles.join(' ');
  $('steps').hidden = !ok || !(data.clusterOk || busy());
  if (!configured || !ok) { $('now').hidden = $('last').hidden = true; return; }
  renderNow();
  renderLast();
  $('steps').firstElementChild.hidden = busy();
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
$('stop').addEventListener('click', async () => {
  if (!$('form').reportValidity()) return;
  $('error').textContent = await send('stop', { password: $('password').value });
  await load();
});
$('confirm').addEventListener('input', renderForm);
document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
load();
