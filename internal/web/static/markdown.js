// Draws the Markdown the runbooks use. It builds elements and never parses HTML,
// so nothing in a file can run. link(href) gives a link's address, or '' for none.
function markdown(text, link) {
  const make = (tag, ...kids) => { const e = document.createElement(tag); e.append(...kids); return e; };
  const slug = s => s.toLowerCase().replace(/[^\p{L}\p{N} _-]/gu, '').trim().replace(/ /g, '-');
  const INLINE = /(`+)(.+?)\1|\*\*(.+?)\*\*|\[((?:`[^`]*`|[^\]])+)\]\(((?:\([^()\s]*\)|[^)\s])+)\)|\*([^*\s](?:[^*]*[^*\s])?)\*|<(https?:[^>\s]+)>|(https?:\/\/[^\s<>)]*[^\s<>).,;:])/;

  function anchor(href, ...kids) {
    const to = link(href);
    if (!to) return make('span', ...kids);
    const a = make('a', ...kids);
    a.href = to;
    return a;
  }
  function inline(s) {
    const out = [];
    for (let m; (m = INLINE.exec(s)); s = s.slice(m.index + m[0].length)) {
      if (m.index) out.push(s.slice(0, m.index));
      const [all, , code, bold, label, href, em, auto, bare] = m;
      out.push(code !== undefined ? make('code', code) : bold !== undefined ? make('strong', ...inline(bold))
        : label !== undefined ? anchor(href, ...inline(label)) : em !== undefined ? make('em', ...inline(em)) : anchor(auto || bare, auto || bare || all));
    }
    if (s) out.push(s);
    return out;
  }

  const FENCE = /^ {0,3}```\s*(\S*)/, HEAD = /^(#{1,6})\s+(.*)/, ITEM = /^( {0,3})(\d+[.)]|[-*])( +)/;
  const isTable = (l, i) => /^\s*\|/.test(l[i] || '') && /^\s*\|[\s:|-]+$/.test(l[i + 1] || '');
  const cells = row => row.trim().replace(/^\||\|$/g, '').split(/(?<!\\)\|/).map(c => c.trim().replace(/\\\|/g, '|'));
  const starts = (l, i) => FENCE.test(l[i]) || HEAD.test(l[i]) || ITEM.test(l[i]) || isTable(l, i);

  function blocks(l) {
    const out = [];
    for (let i = 0; i < l.length;) {
      let m;
      if (!l[i].trim()) { i++; continue; }
      if (FENCE.test(l[i])) {
        const body = [];
        for (i++; i < l.length && !/^ {0,3}```\s*$/.test(l[i]); i++) body.push(l[i]);
        i++;
        const pre = make('pre', make('code', body.join('\n')));
        pre.tabIndex = 0; // so a wide one can be scrolled with the keyboard
        const box = make('div', pre);
        box.className = 'code';
        out.push(box);
      } else if ((m = HEAD.exec(l[i]))) {
        const h = make(`h${Math.min(6, m[1].length + 1)}`, ...inline(m[2]));
        h.dataset.at = slug(h.textContent);
        out.push(h);
        i++;
      } else if (isTable(l, i)) {
        const row = (tag, r) => make('tr', ...cells(r).map(c => make(tag, ...inline(c))));
        const head = make('thead', row('th', l[i])), body = make('tbody');
        for (i += 2; i < l.length && /^\s*\|/.test(l[i]); i++) body.append(row('td', l[i]));
        const box = make('div', make('table', head, body));
        box.className = 'wide';
        out.push(box);
      } else if ((m = ITEM.exec(l[i]))) {
        const numbered = /\d/.test(m[2]), list = make(numbered ? 'ol' : 'ul');
        if (numbered) list.start = parseInt(m[2], 10);
        while (i < l.length && (m = ITEM.exec(l[i])) && /\d/.test(m[2]) === numbered) {
          const width = m[0].length, body = [l[i].slice(width)];
          for (i++; i < l.length; i++) {
            const pad = l[i].search(/\S/);
            if (pad >= width || pad < 0) body.push(l[i].slice(Math.min(width, Math.max(pad, 0))));
            else if (l[i - 1].trim() && !starts(l, i)) body.push(l[i].trim()); // a wrapped line
            else break;
          }
          const kids = blocks(body);
          if (kids[0]?.tagName === 'P') kids.splice(0, 1, ...kids[0].childNodes);
          list.append(make('li', ...kids));
        }
        out.push(list);
      } else {
        const body = [l[i++].trim()];
        while (i < l.length && l[i].trim() && !starts(l, i)) body.push(l[i++].trim());
        out.push(make('p', ...inline(body.join(' '))));
      }
    }
    return out;
  }
  return blocks(text.split('\n'));
}
