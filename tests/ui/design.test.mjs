import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const CSS_DIR = path.join(ROOT, 'web/static/css');
const read = (name) => fs.readFileSync(path.join(CSS_DIR, name), 'utf8');

test('index.html links modular CSS and split scripts', () => {
  const html = fs.readFileSync(path.join(ROOT, 'web/static/index.html'), 'utf8');
  assert.doesNotMatch(html, /\/style\.css/);
  for (const name of ['tokens', 'base', 'layout', 'components', 'forms', 'views', 'ai', 'responsive']) {
    assert.match(html, new RegExp('/css/' + name + '\\.css'));
  }
  assert.match(html, /\/js\/core\/i18n\.ru\.js/);
  assert.match(html, /\/js\/core\/i18n\.en\.js/);
  assert.match(html, /\/js\/core\/i18n\.js/);
  assert.match(html, /\/js\/ui\/components\.js/);
  assert.match(html, /\/js\/ai\/panel\.js/);
});

test('styles define one design-token surface and no rainbow section selectors', () => {
  const all = fs.readdirSync(CSS_DIR).filter((f) => f.endsWith('.css')).map(read).join('\n');
  assert.match(all, /:root\s*\{/);
  assert.match(all, /--surface:/);
  assert.match(all, /--accent:/);
  // The previous patchwork coloured every nth section and panel differently.
  assert.doesNotMatch(all, /nth-of-type\(4n/);
  assert.doesNotMatch(all, /nth-child\(4n/);
  assert.doesNotMatch(all, /--sec-blue/);
  assert.doesNotMatch(all, /#view\s*>\s*\.panel:nth/);
});

test('status component is a dot + label, count is plain text, badges stay subtle', () => {
  const components = read('components.css');
  assert.match(components, /\.ui-status-dot/);
  assert.match(components, /\.ui-status--ok/);
  assert.match(components, /\.ui-status--warn/);
  assert.match(components, /\.ui-status--danger/);
  assert.match(components, /\.ui-count/);
  // Tags are outlined/soft, not saturated solid blocks.
  assert.match(components, /\.badge,\s*\.ui-tag/);
  assert.match(components, /\.badge\.ok,\s*\.ui-tag--ok\s*\{[^}]*var\(--ok-soft\)/s);
});

test('every JS file parses cleanly in a browser-compatible context', async () => {
  const { execFileSync } = await import('node:child_process');
  const files = [];
  const walk = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (entry.name.endsWith('.js')) files.push(full);
    }
  };
  walk(path.join(ROOT, 'web/static/js'));
  assert.ok(files.length >= 10);
  for (const file of files) {
    execFileSync(process.execPath, ['--check', file], { stdio: 'pipe' });
  }
});
