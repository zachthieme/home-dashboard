// The Runbooks page: a list, and the one the address names, as
// #reflash-a-board or #reflash-a-board/a-heading-in-it.
const $ = id => document.getElementById(id);
const el = (tag, props = {}, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };
let data = null;

// Links between runbooks stay here; the ones to the rest of the repo go to it.
function link(href, from) {
  if (href.startsWith('#')) return `#${from}/${href.slice(1)}`;
  const m = /^([\w-]+)\.md(?:#(.*))?$/.exec(href);
  if (m && data.books.some(b => b.name === m[1])) return `#${m[1]}${m[2] ? `/${m[2]}` : ''}`;
  try {
    const u = new URL(href, data.source || undefined);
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
  const book = data.books.find(b => b.name === name);
  document.title = `${book ? book.title : 'Runbooks'}, home network`;
  document.body.classList.toggle('reading', !!book);
  for (const a of $('books').querySelectorAll('a')) {
    if (book && a.hash === `#${book.name}`) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
  $('book').hidden = !book;
  $('pick').hidden = !!book || !data.books.length;
  if (!book) return;
  if ($('book').dataset.name !== book.name) {
    $('book').dataset.name = book.name;
    $('title').textContent = book.title;
    $('source').hidden = !data.source;
    if (data.source) $('source').href = new URL(`${book.name}.md`, data.source).href;
    $('text').replaceChildren(...markdown(book.text, href => link(href, book.name)));
    $('text').querySelectorAll('.code').forEach(copier);
    for (const a of $('text').querySelectorAll('a[href^="#"]')) { // a file's name says less than its title
      const to = data.books.find(b => a.textContent === `${b.name}.md`);
      if (to) a.textContent = to.title;
    }
  }
  const target = at && [...$('text').querySelectorAll('[data-at]')].find(h => h.dataset.at === at);
  if (target) target.scrollIntoView();
  else if (moved) window.scrollTo(0, 0);
  if (moved) $('title').focus({ preventScroll: true });
}

async function load() {
  try {
    const res = await fetch('api/runbooks', { cache: 'no-store' });
    if (res.status === 404) throw new Error('There are no runbooks here: RUNBOOKS_DIR isn’t set.');
    if (!res.ok) throw new Error('The runbooks can’t be read.');
    data = await res.json();
  } catch (e) {
    $('notice').hidden = false;
    $('notice').textContent = e instanceof TypeError ? 'The dashboard isn’t answering.' : e.message;
    return;
  }
  $('gear').hidden = !data.setup;
  $('books').replaceChildren(...data.books.map(b => el('li', {}, el('a', { href: `#${b.name}`, textContent: b.title }))));
  $('notice').hidden = !!data.books.length;
  $('notice').textContent = 'There are no runbooks yet.';
  show(false);
}
window.addEventListener('hashchange', () => { if (data) show(true); });
load();
