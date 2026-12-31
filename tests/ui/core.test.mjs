import test from 'node:test';
import assert from 'node:assert/strict';
import { loadUI } from './helpers.mjs';

const env = loadUI();
const { ctx } = env;

test('esc escapes HTML special characters and nullish values', () => {
  assert.equal(ctx.esc('<a href="x">&</a>'), '&lt;a href=&quot;x&quot;&gt;&amp;&lt;/a&gt;');
  assert.equal(ctx.esc(null), '');
  assert.equal(ctx.esc(undefined), '');
  assert.equal(ctx.esc("'"), '&#39;');
});

test('clip truncates long strings and leaves short strings intact', () => {
  assert.equal(ctx.clip('abcdef', 4), 'abcd…');
  assert.equal(ctx.clip('abc', 4), 'abc');
  assert.equal(ctx.clip(null, 4), '');
});

test('fmtTime handles empty, seconds, milliseconds and ISO input', () => {
  assert.equal(ctx.fmtTime(0), '');
  assert.equal(ctx.fmtTime(null), '');
  assert.equal(ctx.fmtTime(''), '');
  assert.equal(ctx.fmtTime('not-a-date'), '—');
  const sec = ctx.fmtTime(1700000000);
  const ms = ctx.fmtTime(1700000000000);
  const iso = ctx.fmtTime('2023-11-14T22:13:20Z');
  assert.equal(sec, ms);
  assert.equal(ms, iso);
  assert.notEqual(sec, '');
});

test('fmtNum formats numbers and safely handles junk', () => {
  ctx.S.lang = 'en';
  assert.equal(ctx.fmtNum(0), '0');
  assert.equal(ctx.fmtNum(1500), '1,500');
  assert.equal(ctx.fmtNum('2500'), '2,500');
  assert.equal(ctx.fmtNum(null), '0');
  ctx.S.lang = 'ru';
  assert.match(ctx.fmtNum(1500), /1\D*500/);
  ctx.S.lang = 'en';
});

test('fmtBytes and fmtDuration format human-readable values', () => {
  assert.equal(ctx.fmtBytes(0), '0 B');
  assert.match(ctx.fmtBytes(1024), /1\.0\s?KB/);
  assert.match(ctx.fmtBytes(1024 * 1024), /1\.0\s?MB/);
  assert.equal(ctx.fmtDuration(0), '0s');
  assert.match(ctx.fmtDuration(65), /1/);
});

test('pagination slices arrays and pager escapes output', () => {
  const arr = [1, 2, 3, 4, 5];
  const cfg = ctx.pageCfg('chats');
  cfg.size = 25;
  ctx.S.data.tp = arr;
  ctx.PAGE_SIZES.tp = [2, 5];
  const c = ctx.pageCfg('tp');
  c.size = 2;
  c.page = 1;
  const res = ctx.pageSlice('tp', arr);
  assert.deepEqual(Array.from(res.items), [3, 4]);
  assert.equal(res.page, 1);
  assert.equal(res.pages, 3);
  const html = ctx.pagerHTML('tp', res);
  assert.match(html, /data-action="page-prev"[^>]*data-kind="tp"/);
  assert.match(html, /data-action="page-next"[^>]*data-kind="tp"/);
  assert.match(html, /<option value="2" selected>/);
});

test('payloadSummary extracts readable text and returns empty for non-objects', () => {
  assert.equal(ctx.payloadSummary('nope'), '');
  assert.equal(ctx.payloadSummary(null), '');
  const s = ctx.payloadSummary({ text: 'hello world', attachment_name: 'a.txt' });
  assert.match(s, /hello world/);
  assert.match(s, /attachment: a\.txt/);
});

test('chat permission helpers derive level and permissions', () => {
  ctx.S.data.levels = {
    read_only: { 'messages.read': 'allow', 'messages.send': 'deny' },
    read_write: { 'messages.read': 'allow', 'messages.send': 'allow' },
  };
  const read = ctx.chatPermsForLevel('read_only');
  assert.equal(ctx.detectChatLevel(read), 'read_only');
  const full = ctx.chatPermsForLevel('read_write');
  assert.equal(ctx.detectChatLevel(full), 'read_write');
  assert.equal(ctx.detectChatLevel({}), 'custom');
  assert.equal(ctx.levelText('read_only'), ctx.t('preset_read_only'));
  assert.equal(ctx.permsEqual(read, read), true);
  assert.equal(ctx.permsEqual(read, full), false);
});

test('FortenLog volatile endpoints bypass the SPA cache and pages stay bounded', () => {
  assert.equal(ctx.apiCacheable('POST', '/ai/fortenlog/issues'), false);
  assert.equal(ctx.apiCacheable('GET', '/ai/fortenlog/status'), false);
  assert.equal(ctx.apiCacheable('GET', '/ai/fortenlog/issues?limit=25&offset=0'), false);
  assert.equal(ctx.apiCacheable('GET', '/ai/fortenlog/events?limit=25'), false);
  assert.equal(ctx.apiCacheable('GET', '/ai/fortenlog/issues/abc/events/def'), false);
  assert.equal(ctx.apiCacheable('GET', '/ai/fortenlog/projects'), true);
  assert.equal(ctx.apiCacheable('GET', '/ai/fortenlog/releases?project_id=p1&limit=25'), true);
  ctx.S.data.aiFortenlogPage = null;
  const pg = ctx.fortenlogPageState();
  assert.equal(pg.issueLimit, 25);
  assert.equal(pg.issueOffset, 0);
  assert.equal(pg.evLimit, 20);
});

test('query builders produce expected parameters', () => {
  env.file('web/static/js/views/accounts.js');
  ctx.S.chatFilter = { kind: 'group', query: 'abc', unread: true, excludeArchived: true };
  const q = ctx.chatsQuery(true);
  assert.match(q, /limit=100/);
  assert.match(q, /kind=group/);
  assert.match(q, /query=abc/);
  assert.match(q, /unread_only=true/);
  assert.match(q, /exclude_archived=true/);
  assert.match(q, /refresh=true/);
  ctx.S.msgFilter = { period: 'yesterday', query: 'hi' };
  const m = ctx.messagesQuery(false, 42);
  assert.match(m, /limit=50/);
  assert.match(m, /before_id=42/);
  assert.match(m, /query=hi/);
  assert.match(m, /date_from=/);
  assert.match(m, /date_to=/);
  const y = ctx.periodRange('yesterday');
  assert.equal(new Date(y.to) - new Date(y.from), 86400000);
  assert.deepEqual({ ...ctx.periodRange('unknown') }, {});
});
