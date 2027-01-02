// The bar at the top of every page: home, the bell, updates, the menus, runbooks and setup.
// It fills #topbar and keeps itself up to date, so a page only has to include it.
(() => {
  const ICONS = {
    home: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 10l9-7 9 7v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z"/><path d="M9 21v-8h6v8"/></svg>',
    book: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 7v14"/><path d="M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"/></svg>',
    gear: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/></svg>',
  };
  const here = location.pathname.split('/').pop().replace('index.html', '');
  const icon = (shape, href, label) => {
    const a = el('a', { className: 'icon', href, title: label, ariaLabel: label, innerHTML: ICONS[shape] });
    if (here === href.replace('.', '') || here === href) a.setAttribute('aria-current', 'page');
    return a;
  };
  const book = icon('book', 'runbooks.html', 'Runbooks'), gear = icon('gear', 'setup.html', 'Setup');
  book.id = 'book-icon'; gear.id = 'gear'; book.hidden = gear.hidden = true;
  const bar = el('nav', { id: 'links', ariaLabel: 'Tools' });
  let data = null, lost = false; // lost: the last request failed

  function closeMenus(except) {
    for (const b of bar.querySelectorAll('button')) if (b !== except) { b.ariaExpanded = 'false'; b.nextElementSibling.hidden = true; }
  }
  // Moves an open list back in if it runs off a narrow screen.
  function pullIn(list) {
    list.style.left = '';
    const over = list.getBoundingClientRect().right + 8 - document.documentElement.clientWidth;
    if (over > 0) list.style.left = `${-16 - over}px`;
  }
  function renderLinks() {
    gear.hidden = !data.setup;
    book.hidden = !data.runbooks;
    const shown = JSON.stringify(data.links);
    if (bar.dataset.shown === shown) return;
    bar.dataset.shown = shown;
    bar.replaceChildren(alertsMenu, updatesMenu, ...data.links.map(g => {
      const list = el('ul', { hidden: true }, ...g.links.map(l => el('li', {}, el('a', { href: l.url }, l.name, ...(l.note ? [el('small', { textContent: l.note })] : [])))));
      const button = el('button', { type: 'button', textContent: g.name, ariaExpanded: 'false', onclick: () => {
        closeMenus(button);
        list.hidden = !list.hidden; button.ariaExpanded = String(!list.hidden);
        pullIn(list);
      } });
      return el('div', { className: 'menu' }, button, list);
    }));
  }
  document.addEventListener('pointerdown', e => { if (!bar.contains(e.target)) closeMenus(); });
  bar.addEventListener('focusout', e => { if (e.relatedTarget && !bar.contains(e.relatedTarget)) closeMenus(); });
  bar.addEventListener('keydown', e => {
    if (e.key !== 'Escape') return;
    const open = bar.querySelector('button[aria-expanded=true]');
    closeMenus(); open?.focus();
  });

  // A bell with a count sits first in the links bar, left of the menus; clicking it opens the list.
  const firedFor = s => s < 60 ? 'under a minute' : span(s).replace(/ \d+s$/, '');
  const bell = () => { const g = svg('svg', { viewBox: '0 0 24 24', 'aria-hidden': 'true' }); g.append(svg('path', { d: 'M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9' }), svg('path', { d: 'M10.3 21a1.94 1.94 0 0 0 3.4 0' })); return g; };
  const alertsPanel = el('div', { className: 'panel', hidden: true });
  const alertsButton = el('button', { type: 'button', ariaExpanded: 'false', onclick: () => {
    closeMenus(alertsButton);
    alertsPanel.hidden = !alertsPanel.hidden; alertsButton.ariaExpanded = String(!alertsPanel.hidden);
    if (!alertsPanel.hidden) { markSeen(); renderAlerts(); pullIn(alertsPanel); }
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

  // Beside the bell, an icon with how many apps have a newer version: there only when some do, or
  // when something couldn't be checked, with ? if nothing is newer. It has no dot, and the stream
  // says nothing about it: it changes when the bar reads its answer.
  const arrow = () => { const g = svg('svg', { viewBox: '0 0 24 24', 'aria-hidden': 'true' }); g.append(svg('circle', { cx: 12, cy: 12, r: 10 }), svg('path', { d: 'M16 12l-4-4-4 4' }), svg('path', { d: 'M12 16V8' })); return g; };
  const updatesPanel = el('div', { className: 'panel', hidden: true });
  const updatesButton = el('button', { type: 'button', ariaExpanded: 'false', onclick: () => {
    closeMenus(updatesButton);
    updatesPanel.hidden = !updatesPanel.hidden; updatesButton.ariaExpanded = String(!updatesPanel.hidden);
    if (!updatesPanel.hidden) pullIn(updatesPanel);
  } });
  const updatesMenu = el('div', { className: 'menu updates', id: 'updates', hidden: true }, updatesButton, updatesPanel);
  function renderUpdates() {
    const u = data.updates;
    const ready = u?.ready || [], unchecked = u?.unchecked || [];
    // The server not answering isn't counted: the bell shows that.
    const broken = !u?.metricsOk || !u?.checkOk || unchecked.length > 0;
    const shown = Boolean(u?.on && u.tried && (ready.length || broken));
    updatesMenu.hidden = !shown;
    if (!shown) { updatesPanel.hidden = true; updatesButton.ariaExpanded = 'false'; return; }
    const label = ready.length ? plural(ready.length, 'update') + ' ready' : 'Updates can’t be checked';
    updatesButton.ariaLabel = label; updatesButton.title = label;
    updatesButton.replaceChildren(arrow(), el('span', { className: ready.length ? 'count update' : 'count', textContent: ready.length || '?' }));
    const notes = [];
    if (lost) notes.push('The dashboard server isn’t answering.');
    if (!u.metricsRead) notes.push('The metrics can’t be read.'); // and nothing else is known
    else {
      if (!u.metricsOk) notes.push(`The metrics can’t be read. They were last read at ${when(new Date(u.metricsRead))}.`);
      if (!u.checkOk) notes.push(`The check for updates isn’t working.${u.checked ? ` It last worked at ${when(new Date(u.checked))}.` : ''}`);
    }
    updatesPanel.replaceChildren(
      el('div', { className: 'head' }, el('h2', { textContent: label })),
      ...notes.map(n => el('p', { textContent: n })),
      el('ul', {},
        ...ready.map(r => el('li', {}, el('b', { textContent: r.app }), el('small', { textContent: `${r.current} → ${r.latest}` }))),
        ...(u.metricsRead ? unchecked : []).map(app => el('li', { className: 'unchecked', textContent: `${app} couldn’t be checked` }))));
  }

  // The last answer, kept for this tab, so that the bar is complete at once on the next page.
  const LAST = 'header';
  const show = () => { renderLinks(); renderAlerts(); renderUpdates(); };
  async function load() {
    try {
      const res = await fetch('api/header', { cache: 'no-store', signal: AbortSignal.timeout(8000) });
      if (!res.ok) throw new Error(res.status);
      data = await res.json(); lost = false;
      try { sessionStorage.setItem(LAST, JSON.stringify(data)); } catch { /* private mode */ }
    } catch { lost = true; }
    if (data) show();
  }
  try { data = JSON.parse(sessionStorage.getItem(LAST)); } catch { /* private mode */ }
  $('topbar').append(icon('home', '.', 'Dashboard'), bar, book, gear);
  if (data) show();
  load();
  setInterval(() => { if (!document.hidden) load(); }, 10000);
  // The server says when alerts or notifications change, so the bell updates at once.
  if (window.EventSource) new EventSource('api/stream').onmessage = () => { if (!document.hidden) load(); };
  document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
})();
