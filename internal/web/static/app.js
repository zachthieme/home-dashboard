'use strict';
const $ = id => document.getElementById(id);
const el = (tag, props = {}, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };
const svg = (tag, attrs = {}) => { const e = document.createElementNS('http://www.w3.org/2000/svg', tag); for (const k in attrs) e.setAttribute(k, attrs[k]); return e; };

const ms = v => v == null ? '–' : `${v < 10 ? v.toFixed(1) : Math.round(v)} ms`;
const pct = v => v == null ? '–' : `${v > 0 && v < 10 ? v.toFixed(1) : Math.round(v)}%`;
// Floor to two decimals, so anything short of perfect never shows as 100%.
const uptime = v => v == null ? '–' : v === 100 ? '100%' : `${(Math.floor(v * 100) / 100).toFixed(2)}%`;
const bits = v => v == null ? '–' : v >= 1e9 ? `${(v / 1e9).toFixed(1)} Gbps` : v >= 1e6 ? `${(v / 1e6).toFixed(v < 1e7 ? 1 : 0)} Mbps` : `${Math.round(v / 1e3)} kbps`;
const span = s => { s = Math.max(0, Math.round(s)); const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60); return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : m ? `${m}m ${s % 60}s` : `${s}s`; };
const clock = t => t.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
const dayClock = t => `${t.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric' })}, ${clock(t)}`;

const RANGES = { '1h': 'Last hour', '6h': '6 hours', '24h': '24 hours', '7d': '7 days' };
let range = RANGES[location.hash.slice(1)] ? location.hash.slice(1) : '24h';
let data = null, request = 0;

const CHARTS = [
  { title: 'Latency', sub: 'Round trip to public servers, averaged. Red bands are outages.', fmt: ms, outages: true, min: 20,
    series: [{ key: 'latency', name: 'Average', cls: 's1' }], extra: [{ key: 'latencyMax', name: 'Slowest' }] },
  { title: 'Failed checks', sub: 'Share of checks that got no answer.', fmt: pct, bars: true, min: 5, cap: 100,
    series: [{ key: 'loss', name: 'Failed', cls: 's1' }] },
  { title: 'Internet traffic', sub: 'Average rate through the gateway.', fmt: bits, unifi: true, min: 1e6,
    series: [{ key: 'rx', name: 'Download', cls: 's1' }, { key: 'tx', name: 'Upload', cls: 's2' }] },
  { title: 'Gateway load', sub: 'How busy the UDM Pro is.', fmt: pct, unifi: true, min: 100, cap: 100,
    series: [{ key: 'cpu', name: 'CPU', cls: 's1' }, { key: 'mem', name: 'Memory', cls: 's2' }] },
];

function ticks(top) {
  const raw = top / 4, mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map(m => m * mag).find(s => s >= raw * 0.999);
  const out = [];
  for (let i = 0; i <= Math.ceil(top / step - 0.001); i++) out.push(i * step);
  return out;
}

// Round local times (every 15 minutes, 6 hours, midnight...), at most max of them.
function timeTicks(t0, t1, max) {
  const mins = [10, 15, 30, 60, 120, 180, 240, 360, 720, 1440, 2880].find(m => (t1 - t0) / 60 / m <= max) || 2880;
  const d = new Date(t0 * 1000), out = [];
  d.setHours(0, 0, 0, 0);
  while (d / 1000 <= t1) { // setMinutes steps in local time, so clock changes don't shift the ticks
    if (d / 1000 >= t0) out.push(d / 1000);
    d.setMinutes(d.getMinutes() + mins);
  }
  return out;
}

for (const c of CHARTS) {
  c.plot = el('div');
  c.tip = el('div', { className: 'tip', hidden: true });
  c.body = el('tbody');
  const cols = [...c.series, ...(c.extra || [])];
  const legend = el('div', { className: 'legend' });
  if (c.series.length > 1) for (const s of c.series) legend.append(el('span', {}, el('i', { className: `key ${s.cls}` }), s.name));
  c.table = el('details', {}, el('summary', { textContent: 'Show as table' }),
    el('div', { className: 'scroll' }, el('table', {}, el('thead', {}, el('tr', {}, el('th', { textContent: 'Time' }), ...cols.map(s => el('th', { textContent: s.name })))), c.body)));
  c.table.addEventListener('toggle', () => fillTable(c));
  c.card = el('article', { className: 'card' }, el('div', { className: 'head' }, el('h2', { textContent: c.title }), legend), el('p', { className: 'sub', textContent: c.sub }), c.plot, c.tip, c.table);
  $('charts').append(c.card);
  new ResizeObserver(() => { if (data && c.width !== c.plot.clientWidth) draw(c); }).observe(c.plot);
}

function fillTable(c) {
  if (!data || !c.table.open) return;
  const cols = [...c.series, ...(c.extra || [])];
  c.body.replaceChildren(...data.history.points.filter(p => cols.some(s => p[s.key] != null)).reverse()
    .map(p => el('tr', {}, el('td', { textContent: dayClock(new Date(p.t * 1000)) }), ...cols.map(s => el('td', { textContent: c.fmt(p[s.key]) })))));
}

function draw(c) {
  const pts = data.history.points, W = c.width = c.plot.clientWidth, H = 200;
  fillTable(c);
  const vals = pts.flatMap(p => c.series.map(s => p[s.key])).filter(v => v != null);
  if (!vals.length || W < 50) {
    c.svg = null; c.tip.hidden = true;
    c.plot.replaceChildren(el('div', { className: 'empty', textContent: c.unifi && !data.gateway.configured ? 'Add a UniFi API key to see this.' : 'No data for this time range yet.' }));
    return;
  }
  const ys = ticks(Math.max(c.min, ...vals)).filter(v => !c.cap || v <= c.cap), top = ys.at(-1);
  const L = 12 + 7 * Math.max(...ys.map(v => c.fmt(v).length)), R = W - 10, T = 10, B = H - 24;
  const t0 = pts[0].t, t1 = pts.at(-1).t + data.step;
  const x = t => L + (t - t0) / (t1 - t0) * (R - L), y = v => B - v / top * (B - T), mid = p => x(p.t + data.step / 2);
  const root = svg('svg', { viewBox: `0 0 ${W} ${H}`, tabindex: 0, role: 'img', 'aria-label': `${c.title}, ${RANGES[range]}. Use the arrow keys to read values.` });

  for (const v of ys) {
    root.append(svg('line', { class: v ? 'grid' : 'axis', x1: L, x2: R, y1: y(v), y2: y(v) }));
    const t = svg('text', { x: L - 8, y: y(v) + 4, 'text-anchor': 'end' }); t.textContent = v ? c.fmt(v) : '0'; root.append(t);
  }
  for (const at of timeTicks(t0, t1, Math.max(2, Math.floor((R - L) / 80)))) {
    if (x(at) < L + 15 || x(at) > R - 20) continue; // would run past the edge
    const d = new Date(at * 1000), t = svg('text', { x: x(at), y: H - 6, 'text-anchor': 'middle' });
    t.textContent = range === '7d' ? d.toLocaleDateString([], { weekday: 'short', day: 'numeric' }) : clock(d); root.append(t);
  }
  if (c.outages) for (const o of data.history.outages) {
    const a = Math.max(t0, Date.parse(o.start) / 1000), b = Math.min(t1, o.end ? Date.parse(o.end) / 1000 : Date.parse(data.now) / 1000);
    if (b > a) root.append(svg('rect', { class: 'outage', x: x(a), y: T, width: Math.max(2, x(b) - x(a)), height: B - T }));
  }
  for (const s of c.series) {
    const g = svg('g', { class: s.cls });
    if (c.bars) {
      const w = Math.max(1, Math.min(24, (R - L) / pts.length - 2));
      for (const p of pts) if (p[s.key] > 0) {
        const h = Math.max(1, B - y(p[s.key])), r = Math.min(4, w / 2, h), l = mid(p) - w / 2;
        g.append(svg('path', { class: 'bar', d: `M${l},${B}v${r - h}q0,${-r} ${r},${-r}h${w - 2 * r}q${r},0 ${r},${r}v${h - r}z` }));
      }
    } else {
      let run = [], prev = null;
      const flush = () => {
        if (run.length === 1) g.append(svg('circle', { class: 'dot', cx: run[0][0], cy: run[0][1], r: 4 }));
        else if (run.length) g.append(svg('path', { class: 'line', d: 'M' + run.map(q => q.map(v => v.toFixed(1)).join(',')).join('L') }));
        run = [];
      };
      for (const p of pts) { // a missing value breaks the line
        if (p[s.key] == null) flush(); else { run.push([mid(p), y(p[s.key])]); prev = run.at(-1); }
      }
      flush();
      if (prev) g.append(svg('circle', { class: 'dot', cx: prev[0], cy: prev[1], r: 4 }));
    }
    root.append(g);
  }
  const cross = svg('line', { class: 'cross', y1: T, y2: B, visibility: 'hidden' });
  root.append(cross);

  c.hide = () => { c.sel = null; c.tip.hidden = true; cross.setAttribute('visibility', 'hidden'); };
  c.show = i => {
    c.sel = i = Math.max(0, Math.min(pts.length - 1, i));
    const p = pts[i], px = mid(p);
    cross.setAttribute('x1', px); cross.setAttribute('x2', px); cross.setAttribute('visibility', 'visible');
    c.tip.replaceChildren(el('div', { textContent: dayClock(new Date(p.t * 1000)) }), ...[...c.series, ...(c.extra || [])].map(s =>
      el('div', {}, ...(s.cls ? [el('i', { className: `key ${s.cls}` })] : []), el('b', { textContent: c.fmt(p[s.key]) }), s.name)));
    c.tip.hidden = false;
    const left = c.plot.offsetLeft + px, w = c.tip.offsetWidth;
    c.tip.style.left = `${Math.max(4, left + 12 + w > c.card.clientWidth ? left - w - 12 : left + 12)}px`;
    c.tip.style.top = `${c.plot.offsetTop + 8}px`;
  };
  root.addEventListener('pointermove', e => c.show(Math.floor((e.clientX - root.getBoundingClientRect().left - L) / (R - L) * pts.length)));
  root.addEventListener('pointerleave', () => c.hide());
  root.addEventListener('blur', () => c.hide());
  root.addEventListener('focus', () => { if (c.sel == null) c.show(pts.length - 1); });
  root.addEventListener('keydown', e => {
    const d = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
    if (d) { e.preventDefault(); c.show((c.sel ?? pts.length - 1) + d); }
  });
  const focused = c.svg && c.svg === document.activeElement, sel = c.sel;
  c.plot.replaceChildren(root); c.svg = root;
  if (sel != null) c.show(sel);
  if (focused) root.focus({ preventScroll: true });
}

function tile(label, value, note = '') {
  return el('div', { className: 'tile' }, el('span', { textContent: label }), el('b', { textContent: value }), el('small', { textContent: note }));
}

function render() {
  const { status, gateway: g, history: h } = data, now = Date.parse(data.now);
  const since = status.since ? Date.parse(status.since) : 0;
  $('state').textContent = { up: 'Online', down: 'Offline', unknown: status.lastCheck ? 'Can’t tell' : 'Checking…' }[status.state];
  $('state-icon').className = status.state;
  $('state-icon').textContent = { up: '✓', down: '✕', unknown: '?' }[status.state];
  $('state-detail').textContent = status.state === 'unknown'
    ? (status.lastCheck ? 'The dashboard can’t reach the gateway either, so the fault is inside the network.' : 'First check is running.')
    : `for ${span((now - since) / 1000)}, since ${dayClock(new Date(since))}`;
  document.title = `${{ up: '✓', down: '✕', unknown: '?' }[status.state]} Home network`;

  const label = RANGES[range].toLowerCase().replace(/^(\d)/, 'last $1');
  const tiles = [tile('Latency', ms(status.latency), 'last check'), tile('Uptime', uptime(h.uptime), label), tile('Failed checks', pct(h.loss), label)];
  if (g.updated) {
    const age = g.ok ? 'now' : `stale, from ${clock(new Date(g.updated))}`;
    tiles.push(tile('Download', bits(g.rx), age), tile('Upload', bits(g.tx), age));
    if (g.cpu != null) tiles.push(tile('Gateway CPU', pct(g.cpu), `memory ${pct(g.mem)}`));
    tiles.push(tile('Clients', String(g.clients), age));
    if (g.speedTest) tiles.push(tile('Speed test', `${Math.round(g.speedTest.down)} / ${Math.round(g.speedTest.up)}`, `Mbps down / up, ${dayClock(new Date(g.speedTest.at))}`));
  }
  $('tiles').replaceChildren(...tiles);

  const links = JSON.stringify(data.links);
  if ($('links').dataset.shown !== links) {
    $('links').dataset.shown = links;
    $('links').replaceChildren(...data.links.map(l => el('a', { href: l.url, textContent: l.name })));
  }
  notice(g.configured && !g.ok ? 'UniFi isn’t answering, so traffic and gateway load are out of date. The internet checks still work.' : '');
  $('outages').replaceChildren(...(h.outages.length ? h.outages.map(o => {
    const a = Date.parse(o.start), b = o.end ? Date.parse(o.end) : now;
    return el('li', { textContent: `${dayClock(new Date(a))}: ${span((b - a) / 1000)}${o.end ? '' : ' so far'}` });
  }) : [el('li', { textContent: 'None recorded in this time range.' })]));
  CHARTS.forEach(draw);
}

function notice(text) { if ($('notice').textContent !== text) $('notice').textContent = text; $('notice').hidden = !text; }

async function load() {
  const id = ++request;
  try {
    const res = await fetch(`api/data?range=${range}`, { signal: AbortSignal.timeout(8000) });
    if (!res.ok) throw new Error(res.status);
    const next = await res.json();
    if (id !== request) return; // a newer range was picked meanwhile
    data = next; render();
  } catch {
    if (id !== request) return;
    notice('Lost contact with the dashboard server. Numbers below may be out of date.');
    $('state').textContent = 'No data'; $('state-icon').className = 'unknown'; $('state-icon').textContent = '?';
    $('state-detail').textContent = 'Trying again every 10 seconds.'; document.title = '? Home network';
  }
  $('charts').classList.remove('loading');
}

for (const r in RANGES) $('ranges').append(el('button', { type: 'button', textContent: RANGES[r], ariaPressed: String(r === range), onclick: e => {
  range = r; history.replaceState(null, '', `#${r}`);
  for (const b of $('ranges').children) b.ariaPressed = String(b === e.target);
  $('charts').classList.add('loading'); load();
} }));
load();
setInterval(() => { if (!document.hidden) load(); }, 10000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
