// The Setup tab: scan the network into NetBox, and install Talos on a Pi.
const $ = id => document.getElementById(id);
const el = (tag, props = {}, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };
const time = t => new Date(t).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', second: '2-digit' });
const day = t => new Date(t).toDateString() === new Date().toDateString() ? time(t) : new Date(t).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
const FINAL = ['done', 'failed', 'stopped', 'expired'];

let data = null, chosen = null, timer = 0;
const job = () => data.installer.status?.job;
const busy = () => { const j = job(); return !!j && !FINAL.includes(j.state); };

async function send(path, body) {
  try {
    const res = await fetch(`api/setup/${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    const got = await res.json();
    return res.ok ? '' : got.error || 'It’s busy. Try again in a moment.';
  } catch { return 'The dashboard isn’t answering.'; }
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

function renderJob() {
  const j = job();
  $('job').hidden = !j;
  if (!j) return;
  const what = j.mode === 'install' ? 'Install on' : 'Check of';
  $('job-title').textContent = `${what} ${j.name}: ${{ waiting: 'waiting for the Pi', running: 'in progress', done: 'finished', failed: 'failed', stopped: 'stopped', expired: 'gave up' }[j.state]}`;
  $('job-hint').textContent = j.state === 'waiting' ? 'Turn the Pi on now. If it still has a system on its drive, it has to be told to start from the network.'
    : j.state === 'running' && j.mode === 'install' ? 'Leave the Pi’s power on.'
    : j.state === 'done' && j.mode === 'install' ? 'Next, label it in Omni. NetBox gets its new name and role by itself, a few minutes after it joins the cluster. ' : '';
  if (data.runbooks && j.state === 'done' && j.mode === 'install') $('job-hint').append(el('a', { href: 'runbooks.html#add-a-worker', textContent: 'How to label it' }));
  $('job-log').className = `log ${['failed', 'expired'].includes(j.state) ? 'bad' : ''}`;
  $('job-log').replaceChildren(...j.log.map(l => el('li', {}, el('time', { textContent: time(l.at * 1000) }), el('span', { textContent: l.text }))));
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

function renderForm() {
  const b = data.boards.find(x => x.name === chosen), waiting = job()?.state === 'waiting';
  $('form').hidden = !b && !waiting;
  if ($('form').hidden) return;
  for (const id of ['image', 'disk', 'confirm']) $(id).closest('label').hidden = busy();
  $('check').hidden = $('erase').hidden = busy();
  $('stop').hidden = !waiting;
  if (busy() || !b) return;
  const images = Object.entries(data.installer.status.images).filter(([, i]) => b.model.startsWith(i.model));
  options($('image'), images.length ? images.map(([n, i]) => [n, `Talos ${i.talos} for ${i.model}`]) : [['', `None for a ${b.model}`]]);
  const found = job()?.name === b.name ? (job().disks || '').split(';').map(d => d.trim()).filter(Boolean) : [];
  options($('disk'), [['auto', 'The only drive in it'], ...found.map(d => [d.split(' ')[0], d])]);
  $('check').disabled = !images.length;
  $('erase').disabled = !images.length || $('confirm').value.trim() !== b.name;
}

function render() {
  const { configured, ok, status } = data.installer;
  $('book-icon').hidden = $('how').hidden = !data.runbooks;
  renderScan();
  $('install').hidden = !configured;
  const troubles = [configured && !ok && 'The installer isn’t answering.', configured && !data.boardsOk && 'NetBox isn’t answering, so the list of Pis may be missing.'].filter(Boolean);
  $('notice').hidden = !troubles.length;
  $('notice').textContent = troubles.join(' ');
  if (!configured) return;
  if (!ok) { $('job').hidden = $('form').hidden = $('pis').hidden = true; return; }
  renderJob();
  $('pis').hidden = busy();
  const pis = data.boards.filter(b => b.mac !== status.self).sort((a, b) => a.inCluster - b.inCluster);
  const shown = JSON.stringify([pis, chosen]);
  if ($('pis').dataset.shown !== shown) {
    $('pis').dataset.shown = shown;
    const at = document.activeElement?.dataset?.pi;
    $('pis').replaceChildren(...pis.map(b => {
      const k = el('button', { type: 'button', disabled: b.inCluster, ariaPressed: String(b.name === chosen), onclick: () => { chosen = b.name; $('confirm').value = ''; $('error').textContent = ''; render(); } },
        el('b', { textContent: b.name }), el('small', { textContent: b.model }), el('small', { textContent: b.inCluster ? 'In the cluster' : b.mac }));
      k.dataset.pi = b.name;
      return el('li', {}, k);
    }));
    if (at) [...$('pis').querySelectorAll('button')].find(b => b.dataset.pi === at)?.focus();
  }
  renderForm();
}

async function load() {
  clearTimeout(timer);
  try {
    const res = await fetch('api/setup', { cache: 'no-store' });
    if (!res.ok) throw new Error(res.status);
    data = await res.json();
    render();
  } catch (e) {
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
