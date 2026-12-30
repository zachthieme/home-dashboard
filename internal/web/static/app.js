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
let received = 0; // when data arrived, by this browser's clock
let lost = false; // the last request to the dashboard server failed
const STALE = 150; // seconds without a check before the status can't be trusted; checks are a minute apart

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

function ticks(top, parts = 4) {
  const raw = top / parts, mag = 10 ** Math.floor(Math.log10(raw));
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
  c.card = el('article', { className: 'card' }, el('div', { className: 'head' }, el('h3', { textContent: c.title }), legend), el('p', { className: 'sub', textContent: c.sub }), c.plot, c.tip, c.table);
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
  const L = 14 + 8 * Math.max(...ys.map(v => c.fmt(v).length)), R = W - 10, T = 10, B = H - 24;
  const t0 = pts[0].t, t1 = pts.at(-1).t + data.step;
  const x = t => L + (t - t0) / (t1 - t0) * (R - L), y = v => B - v / top * (B - T), mid = p => x(p.t + data.step / 2);
  const root = svg('svg', { class: 'plot', viewBox: `0 0 ${W} ${H}`, tabindex: 0, role: 'img', 'aria-label': `${c.title}, ${RANGES[range]}. Use the arrow keys to read values.` });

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

const ago = s => s < 1 ? 'just now' : s < 60 ? `${Math.floor(s)} second${s < 2 ? '' : 's'} ago` : `${span(s)} ago`;
const when = t => t.toDateString() === new Date().toDateString() ? clock(t) : dayClock(t);
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
const SPAN = { '1h': 3600, '6h': 21600, '24h': 86400, '7d': 604800 };
const during = () => `last ${{ '1h': 'hour', '6h': '6 hours', '24h': '24 hours', '7d': '7 days' }[data.range]}`;

// Seconds since the last internet check. The server's clock dates the check and
// this browser's counts on from there, so the two don't need to agree.
function age() {
  if (!data?.status.lastCheck) return null;
  return Math.max(0, (Date.parse(data.now) - Date.parse(data.status.lastCheck) + Date.now() - received) / 1000);
}
const isStale = () => lost || age() > STALE;

const SPARKS = [
  { name: 'Latency', key: 'latency', kind: 'line', fmt: ms, min: 20, check: true, value: () => data.status.state === 'down' ? 'no answer' : ms(data.status.latency) },
  { name: 'Download', key: 'rx', kind: 'area', fmt: bits, min: 1e6, value: () => bits(data.gateway.updated ? data.gateway.rx : null) },
  { name: 'Upload', key: 'tx', kind: 'area', fmt: bits, min: 1e6, value: () => bits(data.gateway.updated ? data.gateway.tx : null) },
];
for (const s of SPARKS) {
  s.number = el('b', { textContent: '–' });
  s.note = el('small');
  s.svg = svg('svg', { 'aria-hidden': 'true' }); // the note says the same in words
  s.box = el('div', {}, el('span', { textContent: s.name }), s.number, s.note);
  s.box.append(s.svg);
  $('sparks').append(s.box);
  new ResizeObserver(() => { if (data && s.width !== s.svg.clientWidth) drawSpark(s, isStale()); }).observe(s.svg);
}

// "80 Mbps" rather than "80.0 Mbps".
const short = (fmt, v) => v ? fmt(v).replace('.0', '') : '0';

// The window ends now, not when the data was sent, so missing time shows as a gap.
function drawSpark(s, stale) {
  const W = s.width = s.svg.clientWidth, H = 112, T = 7, B = H - 22, len = SPAN[data.range], step = data.step;
  if (W < 80) return;
  const end = (Date.parse(data.now) + Date.now() - received) / 1000, from = end - len;
  const pts = data.history.points.filter(p => p.t + step > from), vals = pts.map(p => p[s.key]).filter(v => v != null);
  const ys = ticks(Math.max(s.min, ...vals), 2), top = ys.at(-1);
  const L = 8 + 6.6 * Math.max(...ys.map(v => short(s.fmt, v).length)), R = W - 1;
  const x = t => L + Math.max(0, Math.min(1, (t - from) / len)) * (R - L), y = v => B - v / top * (B - T);
  s.note.textContent = vals.length ? `avg ${s.fmt(vals.reduce((a, v) => a + v, 0) / vals.length)}, peak ${s.fmt(Math.max(...vals))}` : 'no data yet';

  const parts = [], text = (str, at) => { const t = svg('text', at); t.textContent = str; parts.push(t); };
  for (const v of ys) {
    parts.push(svg('line', { class: 'spark-grid', x1: L, x2: R, y1: y(v), y2: y(v) }));
    text(short(s.fmt, v), { x: L - 6, y: y(v) + 4, 'text-anchor': 'end' });
  }
  for (const at of timeTicks(from, end, Math.max(2, Math.floor((R - L) / 41)))) {
    parts.push(svg('line', { class: 'spark-grid', x1: x(at), x2: x(at), y1: T, y2: B }));
    if (x(at) < L + 14 || x(at) > R - 18) continue; // the label would run past the edge
    const d = new Date(at * 1000);
    text(data.range === '7d' ? d.toLocaleDateString([], { weekday: 'short' }) : data.range === '1h' ? clock(d).replace(/\s?[AP]M/i, '') : d.toLocaleTimeString([], { hour: 'numeric' }), { x: x(at), y: H - 5, 'text-anchor': 'middle' });
  }
  for (const o of data.history.outages) {
    const a = x(Date.parse(o.start) / 1000), b = x(o.end ? Date.parse(o.end) / 1000 : end);
    if (b > L) parts.push(svg('rect', { class: 'spark-outage', x: Math.min(a, R - 2), y: T, width: Math.max(2, b - a), height: B - T }));
  }

  let d = '', run = [];
  const flush = () => {
    if (run.length && s.kind === 'line') d += `M${run.length === 1 ? [run[0], [run[0][0] + 1, run[0][1]]].join('L') : run.join('L')}`;
    if (run.length && s.kind === 'area') d += `M${run[0][0]},${B}L${run.join('L')}L${run.at(-1)[0]},${B}Z`;
    run = [];
  };
  for (const p of pts) {
    const v = p[s.key];
    if (v == null) { flush(); continue; }
    run.push([+x(Math.min(p.t + step / 2, end)).toFixed(1), +y(v).toFixed(1)]);
  }
  flush();
  parts.push(svg('path', { class: `spark-${s.kind}`, d }));
  if (stale && data.status.lastCheck) {
    const a = x(end - age());
    if (a < R) parts.push(svg('rect', { class: 'gap', x: a, y: T, width: R - a, height: B - T }));
  }
  parts.push(svg('rect', { class: 'spark-frame', x: L, y: T, width: R - L, height: B - T }));
  s.svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  s.svg.replaceChildren(...parts);
}

// Runs every second, so an old answer can't stay on screen as if it were current.
function renderStatus() {
  if (!data) return;
  const { status } = data, s = age(), stale = isStale(), state = stale ? 'stale' : status.state;
  const at = s == null ? null : new Date(Date.now() - s * 1000);
  const title = { stale: 'No data', up: 'Online', down: 'Offline', unknown: status.lastCheck ? 'Can’t tell' : 'Checking' }[state];
  if ($('state').textContent !== title) $('state').textContent = title;
  $('hero').className = `band ${state === 'unknown' && !status.lastCheck ? '' : state}`;
  let text = at ? `Last data ${ago(s)}` : 'Waiting for the first check';
  if (stale && at) text = `Last data at ${when(at)}, ${ago(s)}. ${{ up: 'It was online then.', down: 'It was offline then.', unknown: '' }[status.state]}`;
  else if (state === 'down') text += '. Internet is down.';
  else if (state === 'unknown' && at) text += '. The gateway isn’t answering.';
  $('updated').textContent = text;
  // A tab in the background doesn't load, so its title makes no claim once it's old.
  const icon = { up: '✓', down: '✕' }[state] || '?';
  document.title = stale && document.hidden ? 'Home network' : `${icon} Home network`;
  if (stale !== renderStatus.stale) { renderStatus.stale = stale; renderCluster(); renderOverview(); renderActivity(); renderIssues(); }
  if (stale || renderStatus.drawn !== data) { renderStatus.drawn = data; for (const p of SPARKS) drawSpark(p, stale); }
}

const whole = v => v == null ? '–' : `${Math.round(v)}%`;
function meter(cls, percent, label) {
  const g = svg('svg', { class: 'meter', viewBox: '0 0 100 12', preserveAspectRatio: 'none', 'aria-hidden': 'true' });
  g.append(svg('rect', { class: cls, width: Math.min(100, percent ?? 0), height: 12 }));
  return [g, label];
}

function renderCluster() {
  const c = data.cluster, stale = isStale() || !c.ok;
  $('cluster').hidden = !c.configured;
  if (!c.configured) return;
  $('cluster').classList.toggle('stale', stale);
  if (!c.updated) { $('cluster-title').textContent = c.ok || !data.status.lastCheck ? 'Reading the cluster' : 'The cluster isn’t answering'; $('nodes').replaceChildren(); return; }
  const up = c.nodes.filter(n => n.ready).length, all = c.nodes.length;
  const nodes = up === all ? `${stale ? '' : 'All '}${plural(all, 'node')} ready` : `${up} of ${plural(all, 'node')} ready`;
  const pods = c.podsReady === c.pods ? `${plural(c.pods, 'pod')} running` : `${c.podsReady} of ${plural(c.pods, 'pod')} running`;
  $('cluster-title').textContent = `${stale ? `At ${when(new Date(c.updated))}: ` : ''}${nodes}, ${pods}`;
  // Every node here is called talos-something, so the shared start says nothing.
  const first = all > 1 ? c.nodes[0].name.slice(0, c.nodes[0].name.indexOf('-') + 1) : '';
  const cut = c.nodes.every(n => n.name.startsWith(first)) ? first.length : 0;
  const group = (name, nodes) => {
    if (!nodes.length) return [];
    const box = el('section', {}, el('h3', { textContent: name }), el('div', {}, ...nodes.map(n => el('div', {}, el('b', { textContent: n.name.slice(cut) }),
      n.ready ? '' : el('span', { className: 'bad', textContent: 'not ready' }),
      ...meter('cpu', n.cpu, `CPU ${whole(n.cpu)}`), ...meter('mem', n.mem, `Memory ${whole(n.mem)}`)))));
    box.style.flex = `${nodes.length} 1 ${nodes.length * 130 - 20}px`; // so nodes are equally wide in both
    return [box];
  };
  $('nodes').replaceChildren(...group('Control plane', c.nodes.filter(n => n.controlPlane)), ...group('Workers', c.nodes.filter(n => !n.controlPlane)));
}

const githubTrouble = r => r.refused ? 'GitHub refused. Check the dashboard’s token.' : 'The dashboard can’t read it from GitHub.';
// What to say about a reading from GitHub that is missing or old.
const githubNote = r => !r.updated ? (r.refused ? githubTrouble(r) : 'Waiting for GitHub.') : r.ok && !lost ? '' : `From ${when(new Date(r.updated))}. ${lost ? '' : githubTrouble(r)}`;

// One square per day and one column per week, as on a GitHub profile. A narrow
// screen gets fewer weeks rather than tiny squares.
function renderActivity() {
  const a = data.activity, W = $('squares').clientWidth, shown = JSON.stringify([a, lost, W]);
  if (renderActivity.shown === shown) return;
  renderActivity.shown = shown;
  $('activity').hidden = !a.login;
  if (!a.login) return;
  const note = githubNote(a);
  $('activity-key').replaceChildren(note);
  if (!a.updated || !a.days.length) { $('activity-sum').textContent = ''; $('squares').replaceChildren(); return; }
  if (!W) { renderActivity.shown = null; return requestAnimationFrame(renderActivity); } // was hidden until now
  const L = 34, T = 20, day = d => new Date(`${d.date}T12:00`), offset = day(a.days[0]).getDay();
  const all = Math.ceil((a.days.length + offset) / 7), weeks = Math.min(all, Math.floor((W - L) / 13)), size = Math.min(22, (W - L) / weeks);
  const root = svg('svg', { viewBox: `0 0 ${W} ${T + size * 7}`, height: T + size * 7, role: 'img' });
  const text = (str, at) => { const t = svg('text', at); t.textContent = str; root.append(t); };
  for (const [i, name] of [[1, 'Mon'], [3, 'Wed'], [5, 'Fri']]) text(name, { x: 0, y: T + size * (i + .5) + 4 });
  const seen = []; let month = null, free = 0;
  a.days.forEach((d, i) => {
    const at = i + offset, col = Math.floor(at / 7) - (all - weeks), row = at % 7, date = day(d);
    if (col < 0) return;
    seen.push(d);
    if (date.getMonth() !== month) {
      const x = L + (col + (row && month != null ? 1 : 0)) * size; // the first full week of the month
      if (x >= free && x < W - 26 && (month != null || date.getDate() < 15)) { text(date.toLocaleDateString([], { month: 'short' }), { x, y: 12 }); free = x + 34; }
      month = date.getMonth();
    }
    const box = svg('rect', { class: `level${d.level}`, x: L + col * size + 1, y: T + row * size + 1, width: size - 3, height: size - 3 }), tip = svg('title');
    tip.textContent = `${plural(d.count, 'contribution')}, ${date.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' })}`;
    box.append(tip); root.append(box);
  });
  const most = seen.reduce((m, d) => d.count > m.count ? d : m), total = weeks === all ? a.total : seen.reduce((n, d) => n + d.count, 0);
  $('activity-sum').replaceChildren(el('b', { textContent: total.toLocaleString() }), ` in the last ${weeks === all ? 'year' : `${weeks} weeks`}, ${seen.at(-1).count.toLocaleString()} today`);
  root.setAttribute('aria-label', `${total} contributions in ${weeks} weeks, most on ${day(most).toLocaleDateString()}: ${most.count}`);
  $('squares').replaceChildren(root);
  const swatch = n => { const s = svg('svg', { viewBox: '0 0 12 12' }); s.append(svg('rect', { class: `level${n}`, width: 12, height: 12 })); return s; };
  $('activity-key').replaceChildren(el('span', { textContent: note || `Busiest day: ${most.count.toLocaleString()} on ${day(most).toLocaleDateString([], { month: 'long', day: 'numeric' })}` }), el('span', {}, 'Less', ...[0, 1, 2, 3, 4].map(swatch), 'More'));
}
new ResizeObserver(() => { if (data) renderActivity(); }).observe($('squares'));

// These labels say what kind of issue it is, not which part of the lab it's in.
const KINDS = new Set(['accessibility', 'bug', 'documentation', 'duplicate', 'enhancement', 'good first issue', 'help wanted', 'invalid', 'next', 'question', 'security', 'wontfix']);
const area = i => { const l = i.labels.find(l => !KINDS.has(l)); return l ? l[0].toUpperCase() + l.slice(1) : 'Other'; };
const picked = {}; // which area of each repo is open: a name, "all" or nothing

function renderIssues() {
  const shown = JSON.stringify([data.repos, lost, picked, new Date().toDateString()]);
  if (renderIssues.shown === shown) return; // so a reload doesn't move keyboard focus
  renderIssues.shown = shown;
  const focus = document.activeElement?.dataset.pick;
  $('issues').hidden = !data.repos.length;
  $('repos').replaceChildren(...data.repos.map(repoSection));
  if (focus) [...$('repos').querySelectorAll('button')].find(b => b.dataset.pick === focus)?.focus({ preventScroll: true });
}

function issueItem(i) {
  const due = i.due && new Date(`${i.due}T12:00`), late = due && due < new Date().setHours(0, 0, 0, 0);
  const about = [`#${i.number}`, ...i.labels.filter(l => l !== 'next')].join(', ');
  return el('li', {}, el('a', { href: i.url, textContent: i.title }), el('small', {}, due ? el('b', { className: late ? 'bad' : '', textContent: `${late ? 'Was due' : 'Due'} ${due.toLocaleDateString([], { month: 'short', day: 'numeric' })}. ` }) : '', about));
}

function repoSection(r) {
  const open = r.open || [], note = githubNote(r);
  const head = el('h3', {}, el('a', { href: `https://github.com/${r.name}/issues`, textContent: r.name.split('/')[1] }),
    el('span', { textContent: !r.updated ? '' : open.length ? `${open.length}${r.more ? '+' : ''} open` : 'No open issues' }));
  const box = el('section', {}, head, note ? el('p', { textContent: note }) : '');
  if (!open.length) return box;

  const areas = Object.entries(Object.groupBy(open, area)).sort((a, b) => (a[0] === 'Other') - (b[0] === 'Other') || b[1].length - a[1].length);
  const pick = name => () => { picked[r.name] = picked[r.name] === name ? undefined : name; renderIssues(); };
  const button = (name, ...kids) => { const b = el('button', { type: 'button', ariaExpanded: String(picked[r.name] === name), onclick: pick(name) }, ...kids); b.dataset.pick = `${r.name} ${name}`; return b; };
  const parts = areas.map(([name, list], n) => {
    const b = button(name, el('i', { className: `part${Math.min(n, 4)}` }), el('span', {}, `${name} `, el('b', { textContent: list.length })));
    b.style.flexGrow = list.length;
    return b;
  });

  const marked = open.filter(i => i.due || i.labels.includes('next')).sort((a, b) => (a.due || '9').localeCompare(b.due || '9'));
  const top = (marked.length ? marked : open).slice(0, 3);
  box.append(el('div', { className: 'parts' }, ...parts), el('div', { className: 'next' }, el('h4', { textContent: marked.length ? 'Next' : 'Newest' }), el('ul', {}, ...top.map(issueItem))));
  const now = picked[r.name], list = now === 'all' ? open : areas.find(([name]) => name === now)?.[1];
  if (open.length > top.length) box.append(button('all', now === 'all' ? 'Hide all' : `Show all ${open.length}`));
  if (list) box.append(el('h4', { textContent: now === 'all' ? 'All open issues' : now }), el('ul', { className: 'found' }, ...list.map(issueItem)));
  return box;
}

function closeMenus(except) {
  for (const b of $('links').querySelectorAll('button')) if (b !== except) { b.ariaExpanded = 'false'; b.nextElementSibling.hidden = true; }
}
function renderLinks() {
  const shown = JSON.stringify(data.links);
  if ($('links').dataset.shown === shown) return;
  $('links').dataset.shown = shown;
  $('links').hidden = !data.links.length && !data.alerts?.configured;
  $('links').replaceChildren(alertsMenu, ...data.links.map(g => {
    const list = el('ul', { hidden: true }, ...g.links.map(l => el('li', {}, el('a', { href: l.url }, l.name, el('small', { textContent: l.note || '' })))));
    const button = el('button', { type: 'button', textContent: g.name, ariaExpanded: 'false', onclick: () => {
      closeMenus(button);
      list.hidden = !list.hidden; button.ariaExpanded = String(!list.hidden);
      list.style.left = ''; // then pull it back in if it runs off a narrow screen
      const over = list.getBoundingClientRect().right + 8 - document.documentElement.clientWidth;
      if (over > 0) list.style.left = `${-16 - over}px`;
    } });
    return el('div', { className: 'menu' }, button, list);
  }));
}
document.addEventListener('pointerdown', e => { if (!$('links').contains(e.target)) closeMenus(); });
$('links').addEventListener('focusout', e => { if (e.relatedTarget && !$('links').contains(e.relatedTarget)) closeMenus(); });
$('links').addEventListener('keydown', e => {
  if (e.key !== 'Escape') return;
  const open = $('links').querySelector('button[aria-expanded=true]');
  closeMenus(); open?.focus();
});

const outageEnd = o => Date.parse(o.end || data.now) / 1000;

// One bar per slice of the time range: red if any outage touched it.
function uptimeStrip(outages) {
  const n = { '1h': 60, '6h': 72, '24h': 96, '7d': 84 }[data.range], end = Date.parse(data.now) / 1000, len = SPAN[data.range], slice = len / n;
  const strip = svg('svg', { class: 'strip', viewBox: `0 0 ${n * 10} 40`, preserveAspectRatio: 'none', 'aria-hidden': 'true' });
  for (let i = 0; i < n; i++) {
    const a = end - len + i * slice, b = a + slice, hit = outages.filter(o => Date.parse(o.start) / 1000 < b && outageEnd(o) > a);
    const known = data.history.points.some(p => p.loss != null && p.t < b && p.t + data.step > a);
    const bar = svg('rect', { class: hit.length ? 'out' : known ? 'ok' : 'none', x: i * 10 + 1, width: 8, height: 40 }), tip = svg('title');
    tip.textContent = `${dayClock(new Date(a * 1000))}: ${hit.length ? hit.map(o => `offline ${span(outageEnd(o) - Date.parse(o.start) / 1000)}`).join(', ') : known ? 'online' : 'no data'}`;
    bar.append(tip); strip.append(bar);
  }
  return strip;
}

function renderOverview() {
  const { gateway: g, history: h } = data, start = Date.parse(data.now) / 1000 - SPAN[data.range];
  const down = h.outages.reduce((sum, o) => sum + Math.max(0, outageEnd(o) - Math.max(start, Date.parse(o.start) / 1000)), 0);
  const panel = (title, value, note, ...kids) => el('div', {}, el('h3', { textContent: title }), el('p', {}, el('b', { textContent: value }), ` ${note}`), ...kids);
  const strip = uptimeStrip(h.outages);
  const panels = [panel('Uptime', uptime(h.uptime), h.outages.length ? `${plural(h.outages.length, 'outage')}, ${span(down)} in total` : 'no outages', strip,
    el('div', { className: 'ends' }, el('span', { textContent: `${RANGES[data.range].replace('Last hour', '1 hour')} ago` }), el('span', { textContent: strip.querySelector('.none') ? 'pale: no data' : '' }), el('span', { textContent: 'now' })))];
  if (g.updated && g.speedTest) {
    const t = g.speedTest, top = ticks(Math.max(t.down, t.up, 1)).at(-1), rate = v => `${Math.round(v)} Mbps`;
    panels.push(panel('Speed test', rate(t.down), `down, ${when(new Date(t.at))}`, ...meter('down', t.down / top * 100, `Download ${rate(t.down)}`), ...meter('up', t.up / top * 100, `Upload ${rate(t.up)}`)));
  }
  if (g.updated) {
    const old = !g.ok || isStale();
    const box = panel('Gateway', String(g.clients), `devices ${old ? `at ${when(new Date(g.updated))}` : 'connected'}`, ...meter('cpu', g.cpu, `CPU ${whole(g.cpu)}`), ...meter('mem', g.mem, `Memory ${whole(g.mem)}`));
    box.classList.toggle('stale', old);
    panels.push(box);
  }
  $('overview').replaceChildren(...panels);
}

// A bell with a count sits first in the links bar, left of the menus; clicking it opens the list.
const firedFor = s => s < 60 ? 'under a minute' : span(s).replace(/ \d+s$/, '');
const bell = () => { const g = svg('svg', { viewBox: '0 0 24 24', 'aria-hidden': 'true' }); g.append(svg('path', { d: 'M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9' }), svg('path', { d: 'M10.3 21a1.94 1.94 0 0 0 3.4 0' })); return g; };
const alertsPanel = el('div', { className: 'panel', hidden: true });
const alertsButton = el('button', { type: 'button', ariaExpanded: 'false', onclick: () => {
  closeMenus(alertsButton);
  alertsPanel.hidden = !alertsPanel.hidden; alertsButton.ariaExpanded = String(!alertsPanel.hidden);
  if (!alertsPanel.hidden) { markSeen(); renderAlerts(); }
} });
// Notifications newer than the last time the list was opened get a dot on the bell (this browser only).
const SEEN = 'bell-seen';
const seenAt = () => { try { return Number(localStorage.getItem(SEEN)) || 0; } catch { return 0; } };
const markSeen = () => { const t = Date.parse(data?.alerts?.recent?.[0]?.time || 0); if (t) try { localStorage.setItem(SEEN, String(t)); } catch { /* private mode */ } };
// An ntfy message's useful line: its title, then the first line that isn't Alertmanager boilerplate.
const BOILER = /^(Status|Receiver|Alert|Severity|Starts at|Ends at|Source|Silence):/;
const detail = m => (m.message || '').split('\n').map(l => l.trim()).find(l => l && !BOILER.test(l)) || '';
const alertsMenu = el('div', { className: 'menu alerts', hidden: true }, alertsButton, alertsPanel);
function renderAlerts() {
  const a = data.alerts;
  alertsMenu.hidden = !a?.configured;
  if (!a?.configured) return;
  const firing = a.firing || [], broken = !a.ok || lost, critical = firing.some(x => x.severity === 'critical');
  alertsMenu.classList.toggle('calm', !firing.length && !broken);
  const label = firing.length ? plural(firing.length, 'alert') + ' firing' : broken ? 'Alerts can’t be read' : 'No alerts firing';
  alertsButton.ariaLabel = label; alertsButton.title = label;
  const recent = a.recent || [], unseen = recent.length && Date.parse(recent[0].time) > seenAt();
  alertsButton.replaceChildren(bell(), ...(firing.length || broken ? [el('span', { className: `count ${critical ? 'critical' : ''}`, textContent: firing.length || '?' })]
    : unseen ? [el('span', { className: 'dot', title: 'New notifications' })] : []));
  const now = Date.parse(data.now);
  const feedNote = a.feed === 'down' ? 'The ntfy feed isn’t connected, so recent notifications may be missing.' : '';
  const note = !a.updated ? 'Waiting for Alertmanager.' : broken ? `${lost ? 'The dashboard server isn’t answering.' : 'Alertmanager isn’t answering.'} This list is from ${when(new Date(a.updated))}.` : '';
  alertsPanel.replaceChildren(
    el('div', { className: 'head' }, el('h2', { textContent: label }), ...(a.link ? [el('a', { href: a.link, textContent: 'See all' })] : [])),
    ...(note ? [el('p', { textContent: note })] : []),
    ...(feedNote ? [el('p', { textContent: feedNote })] : []),
    el('ul', {}, ...firing.map(x => el('li', {},
      el('b', {}, el('span', { className: `sev ${x.severity}`, textContent: x.severity }), x.summary || x.name),
      el('small', { textContent: [x.summary ? x.name : '', x.where, `for ${firedFor((now - Date.parse(x.since)) / 1000)}`].filter(Boolean).join(' · ') })))),
    ...(a.feed ? [el('h3', { textContent: recent.length ? 'Notifications, last 12 hours' : 'No notifications in the last 12 hours' }),
      el('ul', { className: 'recent' }, ...recent.map(m => {
        const title = m.title || detail(m) || 'Notification', more = m.title ? detail(m) : '';
        return el('li', { className: m.priority >= 4 ? 'high' : '' }, el('b', { textContent: title }),
          el('small', { textContent: [when(new Date(m.time)), more].filter(Boolean).join(' · ') }));
      }))] : []));
}

function render() {
  const { status, gateway: g, history: h } = data;
  renderLinks(); renderAlerts(); renderStatus(); renderCluster(); renderActivity(); renderIssues();
  for (const s of SPARKS) {
    s.number.textContent = s.value();
    s.box.className = s.check ? (status.state === 'down' ? 'bad' : '') : (g.updated && !g.ok ? 'old' : '');
  }
  const last = h.outages[0], label = during();
  const lasted = o => span(outageEnd(o) - Date.parse(o.start) / 1000);
  $('summary').replaceChildren(`${label[0].toUpperCase()}${label.slice(1)}. `, ...(last ? [el('i')] : []), !last ? 'No outages.' : !last.end
    ? `${plural(h.outages.length, 'outage')}, including this one.` : `${plural(h.outages.length, 'outage')}, the latest ${when(new Date(last.start))} for ${lasted(last)}.`);

  renderOverview();
  notice([g.configured && g.updated && !g.ok ? `UniFi isn’t answering. Traffic and gateway numbers are from ${when(new Date(g.updated))}.` : '',
    data.historyOk === false ? 'The history can’t be read from VictoriaMetrics right now, so the charts are empty.' : ''].filter(Boolean).join(' '));
  $('outages').replaceChildren(...(h.outages.length ? h.outages.map(o =>
    el('li', {}, el('b', { textContent: dayClock(new Date(o.start)) }), `${lasted(o)}${o.end ? '' : ' so far'}`))
    : [el('li', { textContent: 'None recorded in this time range.' })]));
  CHARTS.forEach(draw);
}

function notice(text) { if ($('notice').textContent !== text) $('notice').textContent = text; $('notice').hidden = !text; }

async function load() {
  const id = ++request, asked = range;
  try {
    const res = await fetch(`api/data?range=${asked}`, { signal: AbortSignal.timeout(8000) });
    if (!res.ok) throw new Error(res.status);
    const next = await res.json();
    if (id !== request) return; // a newer range was picked meanwhile
    data = Object.assign(next, { range: asked }); received = Date.now(); lost = false; render();
  } catch {
    if (id !== request) return;
    lost = true;
    if (data) { renderStatus(); renderAlerts(); }
    else { $('state').textContent = 'No data'; $('hero').className = 'band stale'; $('updated').textContent = 'The dashboard server isn’t answering. Trying again every 10 seconds.'; document.title = '? Home network'; }
  }
  $('charts').classList.remove('loading');
}

for (const r in RANGES) $('ranges').append(el('button', { type: 'button', textContent: RANGES[r], ariaPressed: String(r === range), onclick: e => {
  range = r; history.replaceState(null, '', `#${r}`);
  for (const b of $('ranges').children) b.ariaPressed = String(b === e.target);
  $('charts').classList.add('loading'); load();
} }));
load();
setInterval(renderStatus, 1000);
setInterval(() => { if (!document.hidden) load(); }, 10000);
// The server says when alerts or notifications change, so the bell updates at once.
if (window.EventSource) new EventSource('api/stream').onmessage = () => { if (!document.hidden) load(); };
document.addEventListener('visibilitychange', () => { if (!document.hidden) { renderStatus(); load(); } });
