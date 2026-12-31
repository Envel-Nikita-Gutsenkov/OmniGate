import test from 'node:test';
import assert from 'node:assert/strict';
import { loadUI } from './helpers.mjs';

const SCRIPTS = [
  'web/static/js/core/i18n.ru.js',
  'web/static/js/core/i18n.en.js',
  'web/static/js/core/i18n.js',
  'web/static/js/core/core.js',
  'web/static/js/ui/components.js',
  'web/static/js/ui/markdown.js',
  'web/static/js/ui/status.js',
  'web/static/js/views/shared.js',
  'web/static/js/views/dashboard.js',
  'web/static/js/views/connections.js',
  'web/static/js/views/accounts.js',
  'web/static/js/views/clients.js',
  'web/static/js/views/storage.js',
  'web/static/js/views/operations.js',
  'web/static/js/views/access.js',
  'web/static/js/views/settings.js',
  'web/static/js/ai/status.js',
  'web/static/js/ai/models.js',
  'web/static/js/ai/panel.js',
  'web/static/js/ai/stats.js',
  'web/static/js/forms/forms.js',
];

function boot(lang) {
  const env = loadUI(SCRIPTS);
  const { ctx } = env;
  ctx.S.lang = lang || 'ru';
  ctx.S.data = {
    accounts: [{ id: 'acc1', name: 'Support', messenger: 'telegram', status: 'online', auth_state: 'ok', created_at: 1700000000 }],
    chats: [{ account_id: 'acc1', chat_id: 'c1', title: 'Alice', kind: 'private', unread_count: 0 }],
    aiStats: {
      master_enabled: true,
      enabled: true,
      active: true,
      configured: true,
      counts: {},
      drafts: [],
      memory_list: [],
      repo_list: [],
      site_list: [],
      events: [],
      audit: [],
      daily: [],
    },
    aiChats: [{ account_id: 'acc1', chat_id: 'c1', title: 'Alice' }],
    aiProjects: [
      {
        id: 'p1',
        name: 'Support project',
        description: 'Helps customers',
        chats: [{ account_id: 'acc1', chat_id: 'c1', title: 'Alice', source: 'manual' }],
        sites: [{ url: 'https://example.com' }],
        repos: [{ repo: 'owner/repo' }],
        knowledge_count: 40,
        memory_files_count: 2,
        test_sessions_count: 3,
      },
    ],
    aiDashboard: {
      overview: {
        yesterday: { requests: 3, replies: 2, autosent: 1, pending: 0, errors: 0, drafts: 0 },
        month: { requests: 30, replies: 20, autosent: 10, pending: 1, errors: 0, drafts: 0 },
        indicators: { projects: 1, chats: 1, knowledge_items: 40, repo_docs: 44, memory_files: 2, sites: 1, site_pages: 0, profiles: 1 },
      },
    },
    aiKnowledge: [],
    aiMemoryFiles: [],
  };
  return env;
}

test('AI overview renders one status summary and no badge pile', () => {
  const env = boot('ru');
  env.run("S.data.aiTab = 'overview'");
  const html = env.run('aiPanel()');
  assert.match(html, /ui-status/);
  assert.doesNotMatch(html, /Invalid Date/);
  assert.doesNotMatch(html, /ai_badge_active/);
  assert.doesNotMatch(html, /ai_badge_configured/);
  // Four status flags belong in diagnostics, not as header pills.
  assert.doesNotMatch(html, /class="badge[^"]*">[^<]*(Работает|Настроено|Включён)/);
});

test('AI overview gives metrics readable semantic colour tones', () => {
  const env = boot('ru');
  env.run("S.data.aiTab = 'overview'");
  const html = env.run('aiPanel()');
  assert.match(html, /ai-period-card ai-tone-accent/);
  assert.match(html, /ai-period-card ai-tone-ok/);
  assert.match(html, /ai-stat ai-stat--ok/);
  assert.match(html, /ai-stat ai-stat--warn/);
  assert.match(html, /ai-stat ai-stat--neutral/);
  assert.doesNotMatch(html, /ai-stat ai-stat--danger/);
  env.run("S.data.aiDashboard.overview.yesterday.errors = 2");
  assert.match(env.run('aiPanel()'), /ai-stat ai-stat--danger/);
});

test('AI project card uses neutral counters, not numeric pill badges', () => {
  const env = boot('ru');
  env.run("S.data.aiTab = 'projects'");
  const html = env.run('aiPanel()');
  assert.match(html, /Support project/);
  assert.match(html, /ui-count/);
  assert.doesNotMatch(html, /<span class="badge[^"]*">\s*40\s*<\/span>/);
  assert.doesNotMatch(html, /<span class="badge[^"]*">\s*2\s*<\/span>/);
});

test('AI project detail renders without Invalid Date', () => {
  const env = boot('ru');
  env.run("S.data.aiTab = 'projects'; S.data.aiProjectOpen = 'p1'");
  const html = env.run('aiPanel()');
  assert.match(html, /Support project/);
  assert.doesNotMatch(html, /Invalid Date/);
});

test('AI project files support multi-upload and file management', () => {
  const env = boot('ru');
  env.run("S.data.aiTab = 'projects'; S.data.aiProjectOpen = 'p1'");
  const settings = env.run("S.data.aiProjectTab = 'settings'; aiPanel()");
  assert.match(settings, /type="file" name="files" multiple/);
  assert.match(settings, /ai-file-manager/);
  const memory = env.run("S.data.aiProjectTab = 'memory'; aiPanel()");
  assert.match(memory, /type="file" name="files" multiple/);
});

test('English UI does not leak Cyrillic into AI project view', () => {
  const env = boot('en');
  env.run("S.data.aiTab = 'projects'");
  const html = env.run('aiPanel()');
  assert.doesNotMatch(html, /[А-Яа-яЁё]/);
});

test('shared AI model picker marks a saved model missing from the list', () => {
  const env = boot('ru');
  const html = env.run("aiModelPickerHTML('primary', ['model-a'], null, false, null, 'saved-old')");
  assert.match(html, /ai-picker-item active/);
  assert.match(html, /saved-old/);
  assert.match(env.run("aiModelInfoHTML({ ok: true, count: 3 })"), /3/);
});

test('module card shows one compact status without stacked badges', () => {
  const env = boot('ru');
  const html = env.run('moduleCardHTML')({
    id: 'browser',
    master_enabled: true,
    enabled: true,
    active: true,
    has_token: true,
    endpoint: 'https://example.test/mcp/browser',
    config: {},
  });
  assert.match(html, /ui-status/);
  assert.doesNotMatch(html, /class="badge ok"/);
});

test('auth screens render a centered card without line-break layout', () => {
  const env = boot('ru');
  for (const fn of ['setupHTML', 'loginHTML']) {
    const html = env.run(fn + '()');
    assert.match(html, /class="auth-screen"/);
    assert.match(html, /class="panel auth-card"/);
    assert.match(html, /class="auth-form"/);
    assert.match(html, /class="auth-submit"/);
    assert.doesNotMatch(html, /<br\s*\/?>/);
  }
});

test('delivery view shows sent AI replies and separates pending decisions', () => {
  const env = boot('ru');
  env.run(`
    S.data.aiDrafts = [
      { id: 'd-sent', status: 'sent', account_id: 'acc1', chat_id: 'c1', draft_text: 'Sent reply text', incoming_text: 'Client question', sent_at: 1700000100, created_at: 1700000000 },
      { id: 'd-pending', status: 'pending', account_id: 'acc1', chat_id: 'c1', draft_text: 'Pending reply', incoming_text: 'Pending question', created_at: 1700000200 }
    ];
    S.data.outbox = [{ id: 'o1', status: 'sent', account_id: 'acc1', chat_id: 'c1', operation: 'send_message', payload: { text: 'Outbox sent body' }, updated_at: 1700000150, created_at: 1700000050 }];
    S.data.approvals = [];
    S.data.deliveryTab = 'sent';
  `);
  const sent = env.run('deliveriesHTML()');
  assert.match(sent, /Sent reply text/);
  assert.match(sent, /Outbox sent body/);
  assert.match(sent, /Support/);
  assert.doesNotMatch(sent, /Pending reply/);
  env.run("S.data.deliveryTab = 'needs'");
  const needs = env.run('deliveriesHTML()');
  assert.match(needs, /Pending reply/);
  assert.doesNotMatch(needs, /Sent reply text/);
  assert.match(needs, /delivery-tab/);
});

test('chats render messenger bubbles with readable attachments', () => {
  const env = boot('ru');
  env.run(`
    S.accountId = 'acc1'; S.chatId = 'c1';
    S.data.accounts[0].messenger = 'viber-local'; S.data.accounts[0].auth_state = 'ready';
    S.data.chats = [{ id: 'c1', title: 'Alice', kind: 'private', unread_count: 2 }];
    S.data.messages = [
      { id: 1, date: 1700000000, text: 'Hello', is_outgoing: false, sender_name: 'Alice', attachments: [{ id: 'a1', file_name: 'photo.png', mime_type: 'image/png', size_bytes: 2048 }] },
      { id: 2, date: 1700000060, text: 'Reply', is_outgoing: true, sender_name: 'Support' }
    ];
  `);
  const html = env.run('chatsHTML()');
  assert.match(html, /chat-avatar/);
  assert.match(html, /chat-unread/);
  assert.match(html, /msg-row outgoing/);
  assert.match(html, /msg-bubble/);
  assert.match(html, /att-thumb/);
  assert.match(html, /photo\.png/);
  assert.match(html, /attachment-download/);
  assert.match(html, /data-form="chat-send"/);
});

test('AI test chat lists project sessions when no project filter is active', () => {
  const env = boot('ru');
  env.run(`
    S.data.aiTab = 'settings'; S.data.aiSettingsTab = 'testchat';
    S.data.aiTestProject = '';
    S.data.aiProjectOpen = '';
    S.data.aiTestSessions = [{ id: 's1', project_id: 'p1', title: 'Project session', account_id: 'acc1', chat_id: 'c1', mode_snapshot: 'approval', updated_at: 1700000000 }];
  `);
  const html = env.run('aiPanel()');
  assert.match(html, /Project session/);
  assert.match(html, /ai-test-sess/);
});

test('AI project overview uses card grid and surfaces GitHub repos', () => {
  const env = boot('ru');
  env.run("S.data.aiTab = 'projects'; S.data.aiProjectOpen = 'p1'; S.data.aiProjectTab = 'overview'");
  const html = env.run('aiPanel()');
  assert.match(html, /ai-know-grid/);
  assert.match(html, /ai-know-card/);
  assert.match(html, /ai-github-card/);
  assert.match(html, /owner\/repo/);
  assert.match(html, /data-action="ai-project-tab" data-tab="sources"/);
});

test('shared chart renders gridlines, ticks and legend', () => {
  const env = boot('ru');
  env.run("S.data.aiStats.daily = [{ day: '2026-01-01', requests: 3, drafts: 2, errors: 1 }, { day: '2026-01-02', requests: 5, drafts: 1, errors: 0 }]");
  const html = env.ctx.UI.chart({
    aria: 'test chart',
    labels: ['01-01', '01-02'],
    series: [
      { label: 'Requests', cls: 'is-req', values: [3, 5] },
      { label: 'Errors', cls: 'is-err', values: [1, 0] },
    ],
  });
  assert.match(html, /class="ui-chart"/);
  assert.match(html, /ui-chart-grid/);
  assert.match(html, /ui-chart-tick/);
  assert.match(html, /ui-chart-axis/);
  assert.match(html, /ui-chart-legend/);
  assert.match(html, /01-01/);
});

test('settings overview links to connection tabs without duplicating forms', () => {
  const env = boot('ru');
  const html = env.run('settingsHTML()');
  assert.match(html, /data-action="nav" data-view="accounts" data-accounts-tab="viber"/);
  assert.match(html, /data-accounts-tab="secretary"/);
  assert.doesNotMatch(html, /data-form="viber-local-connect"/);
  assert.doesNotMatch(html, /data-form="telegram-secretary-save"/);
});

test('markdown renderer formats docs safely', () => {
  const env = boot('ru');
  const html = env.run("markdownHTML('# Title\\n\\n<script>alert(1)</script>\\n\\n[bad](javascript:alert(1)) [ok](https://example.com) [AI](ai.md) [top](#title) **bold**\\n\\n| A | B |\\n| --- | --- |\\n| 1 | `x|y` |\\n\\n```sh\\ndocker compose up\\n```')");
  assert.match(html, /<h1 id="title">Title<\/h1>/);
  assert.doesNotMatch(html, /<script>/);
  assert.match(html, /&lt;script&gt;/);
  assert.doesNotMatch(html, /href="javascript:/);
  assert.match(html, /href="https:\/\/example.com"/);
  assert.match(html, /data-doc-name="ai.md"/);
  assert.match(html, /data-md-anchor="title"/);
  assert.match(html, /<strong>bold<\/strong>/);
  assert.match(html, /<table class="md-table">/);
  assert.match(html, /<code>x\|y<\/code>/);
  assert.match(html, /<pre class="md-code" data-lang="sh">/);
});

test('help page renders readable markdown docs and current facts', () => {
  const env = boot('ru');
  env.run(`
    S.data.docsList = [
      { name: 'ai.md', title: 'AI', updated_at: 1700000000 },
      { name: 'README.md', title: 'OmniGate — Documentation', updated_at: 1700000000 }
    ];
    S.data.docName = 'README.md';
    S.data.docContent = '# OmniGate — Documentation\\n\\nSee [AI](ai.md).\\n\\n| Port | Service |\\n| --- | --- |\\n| 8787 | UI |';
  `);
  const html = env.run('helpHTML()');
  assert.match(html, /help-layout/);
  assert.match(html, /help-doc-link active/);
  assert.match(html, /<h1 id="omnigate-documentation">/);
  assert.match(html, /<table class="md-table">/);
  assert.match(html, /data-action="doc-open" data-name="ai.md"/);
  assert.match(html, /8787/);
  assert.match(html, /compose\.home\.yaml/);
  assert.doesNotMatch(html, /8791/);
  assert.doesNotMatch(html, /192 MB/);
  assert.doesNotMatch(html, /class="doc-view"/);
});

test('auth and shell render the OmniGate logo mark', () => {
  const env = boot('ru');
  assert.match(env.run('setupHTML()'), /class="auth-logo" src="\/assets\/logo\.svg"/);
  assert.match(env.run('shellHTML()'), /class="brand-logo" src="\/assets\/logo\.svg"/);
});

test('emergency controls use a card grid with a separate save action', () => {
  const env = boot('ru');
  const html = env.run('settingsHTML()');
  assert.match(html, /class="emergency-grid"/);
  assert.match(html, /class="panel-head"><h2>[^<]+<\/h2><button data-action="save-emergency"/);
  assert.doesNotMatch(html, /class="row"><label class="emergency-card"/);
});

test('chat images render a fallback card for unavailable attachments', () => {
  const env = boot('ru');
  env.run(`
    S.accountId = 'acc1'; S.chatId = 'c1';
    S.data.accounts[0].messenger = 'viber-local'; S.data.accounts[0].auth_state = 'ready';
    S.data.chats = [{ id: 'c1', title: 'Alice', kind: 'private' }];
    S.data.messages = [{ id: 1, date: 1700000000, text: '', is_outgoing: false, sender_name: 'Alice', attachments: [{ id: 'a1', file_name: 'photo.png', mime_type: 'image/png', size_bytes: 2048 }] }];
  `);
  const html = env.run('chatsHTML()');
  assert.match(html, /class="att-image-box"/);
  assert.match(html, /class="att-image-fallback"/);
});
