import test from 'node:test';
import assert from 'node:assert/strict';
import { loadUI } from './helpers.mjs';

const env = loadUI();
const { ctx } = env;

test('UI.status renders one status element with escaped text and safe tone', () => {
  const html = ctx.UI.status('<b>ok</b>', 'ok');
  assert.match(html, /ui-status--ok/);
  assert.match(html, /&lt;b&gt;ok&lt;\/b&gt;/);
  assert.doesNotMatch(html, /<b>ok<\/b>/);
  assert.match(ctx.UI.status('x', 'nonsense'), /ui-status--neutral/);
});

test('UI.count and UI.meta are neutral, not pill badges', () => {
  assert.match(ctx.UI.count(40), /class="ui-count">40</);
  assert.doesNotMatch(ctx.UI.count(40), /badge/);
  assert.match(ctx.UI.meta('a<b'), /ui-meta">a&lt;b</);
});

test('UI.tag only allows known tones and escapes text', () => {
  assert.match(ctx.UI.tag('tg', 'accent'), /ui-tag--accent/);
  assert.match(ctx.UI.tag('x', 'evil'), /ui-tag--neutral/);
  assert.match(ctx.UI.tag('<x>', 'ok'), /&lt;x&gt;/);
});

test('UI.tabs marks active tab and passes action/tab attributes', () => {
  const html = ctx.UI.tabs([
    { key: 'a', labelKey: 'ai_tab_projects', action: 'ai-tab', tab: 'a' },
    { key: 'b', labelKey: 'ai_tab_settings', action: 'ai-tab', tab: 'b' },
  ], 'b', { className: 'ai-tabs' });
  assert.match(html, /ai-tabs/);
  assert.match(html, /class="ui-tab is-active" aria-selected="true" data-action="ai-tab" data-tab="b"/);
  assert.match(html, /aria-selected="false" data-action="ai-tab" data-tab="a"/);
});

test('UI.empty, kv and notice escape arbitrary text', () => {
  assert.match(ctx.UI.empty('<none>'), /&lt;none&gt;/);
  assert.match(ctx.UI.kv([['<k>', '<v>']]), /&lt;k&gt;.*&lt;v&gt;/s);
  assert.match(ctx.UI.notice('x', 'danger'), /ui-notice--danger/);
  assert.match(ctx.UI.notice('x', 'bad'), /ui-notice--info/);
});

test('aiStatusSummary collapses flags into one state', () => {
  assert.equal(ctx.aiStatusSummary({ master_enabled: false }).tone, 'off');
  assert.equal(ctx.aiStatusSummary({ master_enabled: true, enabled: false }).tone, 'off');
  const nc = ctx.aiStatusSummary({ master_enabled: true, enabled: true, configured: false });
  assert.equal(nc.key, 'ai_status_not_configured');
  const run = ctx.aiStatusSummary({ master_enabled: true, enabled: true, configured: true, active: true });
  assert.equal(run.key, 'ai_status_running');
  assert.equal(run.tone, 'ok');
});

test('aiStatusDetailsHTML lists all four flags', () => {
  const html = ctx.aiStatusDetailsHTML({ master_enabled: true, enabled: true, configured: true, active: true });
  assert.match(html, /ui-kv-list/);
  assert.equal((html.match(/ui-kv"/g) || []).length, 4);
});

test('moduleStatusSummary reports one state per module', () => {
  assert.equal(ctx.moduleStatusSummary({ master_enabled: false }).tone, 'off');
  assert.equal(ctx.moduleStatusSummary({ master_enabled: true, enabled: false }).tone, 'off');
  assert.equal(ctx.moduleStatusSummary({ master_enabled: true, enabled: true, has_token: false }).tone, 'warn');
  assert.equal(ctx.moduleStatusSummary({ master_enabled: true, enabled: true, has_token: true, active: false }).tone, 'neutral');
  assert.equal(ctx.moduleStatusSummary({ master_enabled: true, enabled: true, has_token: true, active: true }).tone, 'ok');
});
