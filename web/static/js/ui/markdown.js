// Small, dependency-free Markdown renderer for the built-in documentation.
// It escapes all raw HTML from the source and only allows safe link targets.
function mdEsc(s) {
  return String(s === null || s === undefined ? '' : s)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function mdSafeUrl(url) {
  const u = String(url || '').trim();
  if (!u) return '';
  if (/^(https?:\/\/|mailto:|\/|#|\.\.?\/)/i.test(u)) return u;
  if (/^[a-z][a-z0-9+.-]*:/i.test(u)) return '';
  return u;
}

function mdSlug(text) {
  const s = String(text || '').toLowerCase()
    .replace(/[`*_~[\]()]/g, '')
    .replace(/[^\p{L}\p{N}]+/gu, '-')
    .replace(/^-+|-+$/g, '');
  return s || 'section';
}

function mdInline(raw) {
  const tokens = [];
  const hold = (html) => {
    tokens.push(html);
    return '\u0000' + (tokens.length - 1) + '\u0000';
  };
  let s = String(raw === null || raw === undefined ? '' : raw);
  s = s.replace(/`([^`\n]+)`/g, (_, code) => hold('<code>' + mdEsc(code) + '</code>'));
  s = s.replace(/!\[([^\]]*)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)/g, (m, alt, url, title) => {
    const u = mdSafeUrl(url);
    if (!u) return m;
    return hold('<img src="' + mdEsc(u) + '" alt="' + mdEsc(alt) + '"' +
      (title ? ' title="' + mdEsc(title) + '"' : '') + ' loading="lazy">');
  });
  s = s.replace(/\[([^\]]+)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)/g, (m, label, url, title) => {
    const u = mdSafeUrl(url);
    if (!u) return m;
    const docMatch = u.match(/^(?:\.\/)?(?:docs\/)?([A-Za-z0-9._-]+\.md)$/);
    if (docMatch) {
      return hold('<a href="#" class="md-doc-link" data-doc-name="' + mdEsc(docMatch[1]) + '">' + mdInline(label) + '</a>');
    }
    if (u.startsWith('#')) {
      return hold('<a href="#" class="md-anchor-link" data-md-anchor="' + mdEsc(u.slice(1)) + '">' + mdInline(label) + '</a>');
    }
    return hold('<a href="' + mdEsc(u) + '" target="_blank" rel="noopener noreferrer"' +
      (title ? ' title="' + mdEsc(title) + '"' : '') + '>' + mdInline(label) + '</a>');
  });
  s = mdEsc(s);
  s = s.replace(/\*\*([^*\n]+)\*\*|__([^_\n]+)__/g, (_, a, b) => '<strong>' + (a || b) + '</strong>');
  s = s.replace(/~~([^~\n]+)~~/g, '<del>$1</del>');
  s = s.replace(/(^|[^\w])[*_]([^*_\n]+)[*_]/g, '$1<em>$2</em>');
  return s.replace(/\u0000(\d+)\u0000/g, (_, i) => tokens[Number(i)] || '');
}

function mdTableRow(line) {
  let s = String(line || '').trim();
  if (s.startsWith('|')) s = s.slice(1);
  if (s.endsWith('|')) s = s.slice(0, -1);
  const cells = [];
  let cur = '';
  let inCode = false;
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (ch === '`') inCode = !inCode;
    if (ch === '|' && !inCode) {
      cells.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  cells.push(cur.trim());
  return cells;
}

function mdIsTableSep(line) {
  return /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$/.test(String(line || ''));
}

function mdIsFence(line) {
  return /^\s*```+\s*[\w-]*\s*$/.test(line);
}

function mdIsList(line) {
  return /^\s*(?:[-*+]|\d+[.)])\s+/.test(line);
}

function mdIsBlockStart(line, next) {
  return /^\s*#{1,6}\s+/.test(line) || mdIsFence(line) || /^\s*>\s?/.test(line) ||
    mdIsList(line) || /^\s*([-*_])(\s*\1){2,}\s*$/.test(line) ||
    (/^\s* {4}/.test(line) || /^\s*\t/.test(line)) ||
    (String(line).includes('|') && mdIsTableSep(next));
}

function mdListBlock(lines, start) {
  function parseLevel(index, indent, ordered) {
    let html = ordered ? '<ol>' : '<ul>';
    let i = index;
    while (i < lines.length) {
      const m = lines[i].match(/^(\s*)([-*+]|\d+[.)])\s+(.*)$/);
      if (!m) break;
      const ind = m[1].length;
      const itemOrdered = /\d/.test(m[2]);
      if (ind < indent) break;
      if (ind > indent) {
        const nested = parseLevel(i, ind, itemOrdered);
        html = html.replace(/<\/li>$/, nested.html + '</li>');
        i = nested.i;
        continue;
      }
      if (itemOrdered !== ordered) break;
      let content = mdInline(m[3]);
      i++;
      while (i < lines.length) {
        const line = lines[i];
        if (/^\s*$/.test(line)) {
          if (i + 1 < lines.length && mdIsList(lines[i + 1])) { i++; continue; }
          break;
        }
        const nm = line.match(/^(\s*)([-*+]|\d+[.)])\s+/);
        if (nm) {
          if (nm[1].length > ind) {
            const nested = parseLevel(i, nm[1].length, /\d/.test(nm[2]));
            content += nested.html;
            i = nested.i;
            continue;
          }
          break;
        }
        const indentMatch = line.match(/^(\s+)/);
        if (indentMatch && indentMatch[1].length > ind) {
          content += ' ' + mdInline(line.trim());
          i++;
          continue;
        }
        break;
      }
      html += '<li>' + content + '</li>';
    }
    return { html: html + (ordered ? '</ol>' : '</ul>'), i };
  }
  const first = lines[start].match(/^(\s*)([-*+]|\d+[.)])\s+/);
  return parseLevel(start, first ? first[1].length : 0, !!(first && /\d/.test(first[2])));
}

function mdBlocks(text) {
  const lines = String(text === null || text === undefined ? '' : text).replace(/\r\n?/g, '\n').split('\n');
  let out = '';
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (/^\s*$/.test(line)) { i++; continue; }
    if (mdIsFence(line)) {
      const lang = (line.match(/^\s*```+\s*([\w-]*)/) || [])[1] || '';
      i++;
      const code = [];
      while (i < lines.length && !mdIsFence(lines[i])) { code.push(lines[i]); i++; }
      if (i < lines.length) i++;
      out += '<pre class="md-code"' + (lang ? ' data-lang="' + mdEsc(lang) + '"' : '') +
        '><code>' + mdEsc(code.join('\n')) + '</code></pre>';
      continue;
    }
    const heading = line.match(/^(#{1,6})\s+(.*?)\s*#*\s*$/);
    if (heading) {
      const lvl = Math.min(6, heading[1].length);
      out += '<h' + lvl + ' id="' + mdEsc(mdSlug(heading[2])) + '">' + mdInline(heading[2]) + '</h' + lvl + '>';
      i++;
      continue;
    }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      out += '<hr class="md-hr">';
      i++;
      continue;
    }
    if (line.includes('|') && i + 1 < lines.length && mdIsTableSep(lines[i + 1])) {
      const headers = mdTableRow(line);
      i += 2;
      const rows = [];
      while (i < lines.length && !/^\s*$/.test(lines[i]) && lines[i].includes('|') && !mdIsFence(lines[i])) {
        rows.push(mdTableRow(lines[i]));
        i++;
      }
      let table = '<div class="table-wrap"><table class="md-table"><thead><tr>' +
        headers.map(h => '<th>' + mdInline(h) + '</th>').join('') + '</tr></thead><tbody>';
      for (const row of rows) {
        table += '<tr>' + headers.map((_, idx) => '<td>' + mdInline(row[idx] || '') + '</td>').join('') + '</tr>';
      }
      out += table + '</tbody></table></div>';
      continue;
    }
    if (/^\s*>\s?/.test(line)) {
      const quote = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        quote.push(lines[i].replace(/^\s*>\s?/, ''));
        i++;
      }
      out += '<blockquote class="md-quote">' + mdBlocks(quote.join('\n')) + '</blockquote>';
      continue;
    }
    if (/^\s*( {4}|\t)/.test(line)) {
      const code = [];
      while (i < lines.length && (/^\s*$/.test(lines[i]) || /^\s*( {4}|\t)/.test(lines[i]))) {
        if (/^\s*$/.test(lines[i])) {
          if (i + 1 < lines.length && /^\s*( {4}|\t)/.test(lines[i + 1])) { code.push(''); i++; continue; }
          break;
        }
        code.push(lines[i].replace(/^\s*( {4}|\t)/, ''));
        i++;
      }
      out += '<pre class="md-code"><code>' + mdEsc(code.join('\n').replace(/\s+$/, '')) + '</code></pre>';
      continue;
    }
    if (mdIsList(line)) {
      const list = mdListBlock(lines, i);
      out += list.html;
      i = list.i;
      continue;
    }
    const para = [];
    while (i < lines.length && !/^\s*$/.test(lines[i]) &&
      !mdIsBlockStart(lines[i], lines[i + 1])) {
      para.push(lines[i].trim());
      i++;
    }
    if (para.length) {
      out += '<p>' + mdInline(para.join(' ')) + '</p>';
    } else {
      // Defensive fallback: never stall on an unknown line shape.
      out += '<p>' + mdInline(line) + '</p>';
      i++;
    }
  }
  return out;
}

function markdownHTML(text) {
  return '<div class="md">' + mdBlocks(text) + '</div>';
}
