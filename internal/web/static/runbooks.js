// The Runbooks page: a list, and the one the address names, as
// #reflash-a-board or #reflash-a-board/a-heading-in-it.
let data = null, searching = false;

// The web address of book's folder, or '': a changelog has its own, and the
// dashboard's has none.
const folder = book => data.changes.includes(book) ? book.source : data.source;

// Links between runbooks stay here; the ones to the rest of the repo go to it,
// from base, the folder of the page they're in.
function link(href, from, base) {
  if (href.startsWith('#')) return `#${from}/${href.slice(1)}`;
  const m = /^([\w-]+)\.md(?:#(.*))?$/.exec(href);
  if (m && data.books.some(b => b.name === m[1])) return `#${m[1]}${m[2] ? `/${m[2]}` : ''}`;
  try {
    const u = new URL(href, base || undefined);
    return ['http:', 'https:'].includes(u.protocol) ? u.href : '';
  } catch { return ''; }
}

function copier(box) {
  const b = el('button', { type: 'button', textContent: 'Copy' });
  b.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(box.querySelector('code').textContent);
      b.textContent = 'Copied';
    } catch { b.textContent = 'Can’t copy'; }
    setTimeout(() => { b.textContent = 'Copy'; }, 2000);
  });
  box.prepend(b);
}

function show(moved) {
  const [name, at] = decodeURIComponent(location.hash.slice(1)).split('/');
  searching = false;
  $('results').hidden = true;
  document.body.classList.remove('searching');
  const book = [...data.books, ...data.changes].find(b => b.name === name), isLog = data.changes.includes(book);
  document.title = `${book ? book.title : 'Runbooks'}, home network`;
  document.body.classList.toggle('reading', !!book);
  for (const a of document.querySelectorAll('#books a, #changes a')) {
    if (book && a.hash === `#${book.name}`) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
  $('book').hidden = !book;
  $('to-results').hidden = !words().length;
  $('pick').hidden = !!book || !(data.books.length || data.intro);
  if (!book) return;
  if ($('book').dataset.name !== book.name) {
    $('book').dataset.name = book.name;
    $('title').textContent = book.title;
    const base = folder(book);
    $('source').hidden = !base;
    if (base) $('source').href = new URL(`${book.name}.md`, base).href;
    $('text').replaceChildren(...page(book));
    $('text').classList.toggle('changes', isLog);
    $('text').querySelectorAll('.code').forEach(copier);
  }
  for (const e of $('text').querySelectorAll('.hit')) e.classList.remove('hit');
  const nth = /^~(\d+)$/.exec(at || ''); // a search result: the nth passage
  const target = nth ? passages($('text'))[nth[1]] : at && [...$('text').querySelectorAll('[data-at]')].find(h => h.dataset.at === at);
  if (nth && target) target.classList.add('hit');
  if (target) target.scrollIntoView(nth ? { block: 'center' } : undefined);
  else if (moved) window.scrollTo(0, 0);
  if (moved) $('title').focus({ preventScroll: true });
}

// A runbook's or a changelog's text as elements.
function page(book) {
  const box = el('div', {}, ...markdown(book.text, href => link(href, book.name, folder(book))));
  if (data.changes.includes(book)) tidyLog(box);
  for (const a of box.querySelectorAll('a[href^="#"]')) { // a file's name says less than its title
    const to = data.books.find(b => a.textContent === `${b.name}.md`);
    if (to) a.textContent = to.title;
  }
  return [...box.childNodes];
}

// The smallest pieces of a page that a search finds: a paragraph, a step, a table row, a command.
const PASSAGE = 'h3, h4, h5, h6, p, li, tr, .code';
const passages = box => [...box.querySelectorAll(PASSAGE)].filter(e => !e.querySelector(PASSAGE));

const words = () => $('find').value.toLowerCase().split(/\s+/).filter(Boolean);
let index = null;
function indexed() {
  index ??= [...data.books, ...data.changes].map(book => {
    const box = el('div', {}, ...page(book));
    for (const label of box.querySelectorAll('li > small')) label.remove();
    let under = '';
    return { book, title: book.title.toLowerCase(), parts: passages(box).map((e, n) => {
      const text = [...(e.cells || [e])].map(c => c.textContent).join(' · ').replace(/\s+/g, ' ').trim(), heading = /^H\d$/.test(e.tagName);
      if (heading) under = text;
      return { n, text, low: text.toLowerCase(), heading, under: heading ? '' : under };
    }) };
  });
  return index;
}

// The text around the first match, with every match marked.
function excerpt(text, want) {
  const low = text.toLowerCase(), first = Math.min(...want.map(w => low.indexOf(w)).filter(i => i >= 0), text.length);
  const from = first > 90 ? text.indexOf(' ', first - 70) + 1 : 0;
  const cut = text.slice(from, from + 220), out = [from ? '… ' : ''];
  const any = new RegExp(want.map(w => w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).sort((a, b) => b.length - a.length).join('|'), 'gi');
  let end = 0;
  for (const m of cut.matchAll(any)) { out.push(cut.slice(end, m.index), el('mark', { textContent: m[0] })); end = m.index + m[0].length; }
  out.push(cut.slice(end), from + 220 < text.length ? ' …' : '');
  return out;
}

const SHOWN = 4; // passages from one page, before "more"
// A passage counts when it, its heading and its page's title have every word between them, and it has at least one.
function search() {
  const want = words();
  if (!want.length) { if (searching) show(false); return; }
  searching = true;
  document.body.classList.add('searching');
  document.body.classList.remove('reading');
  $('results').hidden = false;
  $('pick').hidden = $('book').hidden = true;
  const pages = indexed().map(({ book, title, parts }) => {
    const named = want.every(w => title.includes(w));
    const hits = parts.filter(p => want.some(w => p.low.includes(w)) && want.every(w => p.low.includes(w) || p.under.toLowerCase().includes(w) || title.includes(w)));
    hits.sort((a, b) => b.heading - a.heading); // stable, so otherwise in the page's order
    return { book, named, hits };
  }).filter(p => p.named || p.hits.length).sort((a, b) => b.named - a.named || data.changes.includes(a.book) - data.changes.includes(b.book) || b.hits.length - a.hits.length);
  const total = pages.reduce((n, p) => n + p.hits.length, 0);
  $('found').textContent = pages.length ? `${total ? plural(total, 'match').replace('matchs', 'matches') : 'Found'} in ${plural(pages.length, 'page')}` : `Nothing mentions “${$('find').value.trim()}”.`;
  $('hits').replaceChildren(...pages.map(({ book, hits }) => {
    const item = p => el('li', {}, el('a', { href: `#${book.name}/~${p.n}` }, ...(p.under ? [el('small', { textContent: p.under })] : []), el('span', {}, ...excerpt(p.text, want))));
    const list = el('ul', {}, ...hits.slice(0, SHOWN).map(item)), rest = hits.slice(SHOWN);
    const more = el('button', { type: 'button', textContent: `${rest.length} more`, onclick: () => { more.remove(); const added = rest.map(item); list.append(...added); added[0].firstChild.focus(); } });
    return el('section', {}, el('h3', {}, el('a', { href: `#${book.name}` }, ...excerpt(book.title, want))), list, ...(rest.length ? [more] : []));
  }));
}
$('find').addEventListener('input', () => { if (data) search(); });
$('find').addEventListener('keydown', e => {
  if (e.key === 'Enter') $('hits').querySelector('li a, h3 a')?.click();
  if (e.key === 'Escape') { $('find').value = ''; if (data) search(); }
});
$('to-results').addEventListener('click', () => { search(); window.scrollTo(0, 0); $('find').focus(); });
// The link to the page that's already open doesn't change the address, so it's handled here.
$('results').addEventListener('click', e => { const a = e.target.closest('a'); if (a && a.hash === location.hash) { e.preventDefault(); show(true); } });
document.addEventListener('keydown', e => {
  if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey && !/^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName)) { e.preventDefault(); $('find').focus(); $('find').select(); }
});

// A changelog's headings become dates, and each line's [user], [ops] or [internal] a quiet label.
function tidyLog(box) {
  for (const h of box.querySelectorAll('h4')) h.textContent = h.textContent.replace(/^Collected changes — /, '');
  for (const li of box.querySelectorAll('li')) {
    const t = li.firstChild, m = t?.nodeType === Node.TEXT_NODE && /^\[(\w+)\] /.exec(t.data);
    if (!m) continue;
    t.data = t.data.slice(m[0].length);
    li.append(' ', el('small', { textContent: m[1] }));
  }
}

// Each repository's open issues, after the introduction.
function openIssues() {
  return el('div', { id: 'open-issues' }, ...data.repos.map(r => {
    const open = r.open || [], read = !!r.updated;
    const note = r.refused ? 'GitHub refused to list these.' : !read ? 'Not read from GitHub yet.' : !r.ok ? `GitHub isn’t answering. This list is from ${when(new Date(r.updated))}.` : !open.length ? 'No open issues.' : '';
    return el('section', {}, el('h4', {}, r.name.split('/').pop(), ...(open.length ? [el('small', { textContent: `${open.length}${r.more ? '+' : ''} open` })] : [])),
      ...(note ? [el('p', { textContent: note })] : []),
      el('ul', {}, ...open.map(i => el('li', {}, el('a', { href: i.url, textContent: i.title }), el('small', { textContent: [`#${i.number}`, ...(i.labels || [])].join(' · ') })))));
  }));
}

// What's shown until a runbook is picked: the folder's README, then the open issues.
function introduction() {
  if (!data.intro) return [el('p', { textContent: 'Pick a runbook to read it here.' })];
  return [el('h2', { textContent: data.intro.title }), ...markdown(data.intro.text, href => link(href, data.intro.name, data.source)),
    ...(data.repos.length ? [el('h3', { textContent: 'What’s still open' }), openIssues()] : [])];
}

async function load() {
  try {
    const res = await fetch('api/runbooks', { cache: 'no-store' });
    if (res.status === 404) throw new Error('There are no runbooks here: neither RUNBOOKS_REPO nor RUNBOOKS_DIR is set.');
    if (!res.ok) throw new Error('The runbooks can’t be read.');
    data = await res.json();
  } catch (e) {
    $('notice').hidden = false;
    $('notice').textContent = e instanceof TypeError ? 'The dashboard isn’t answering.' : e.message;
    return;
  }
  $('books').replaceChildren(...data.books.map(b => el('li', {}, el('a', { href: `#${b.name}`, textContent: b.title }))));
  $('changes').replaceChildren(...data.changes.map(b => el('li', {}, el('a', { href: `#${b.name}`, textContent: b.title.replace('Changes to the lab', 'The lab').replace('Changes to this dashboard', 'This dashboard') }))));
  $('changes-title').hidden = !data.changes.length;
  $('notice').hidden = !!data.books.length;
  $('notice').textContent = 'There are no runbooks yet.';
  $('pick').replaceChildren(...introduction());
  show(false);
  if (words().length) search(); // typed before the runbooks arrived
}
window.addEventListener('hashchange', () => { if (data) show(true); });
load();
