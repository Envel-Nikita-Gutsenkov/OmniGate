'use strict';

const S = {
  status: null, meta: null, csrf: '',
  lang: localStorage.getItem('pgw_lang_v3') || 'en',
  view: 'dashboard',
  data: {},
  accountId: null,
  chatId: null,
  chatFilter: { kind: '', query: '', unread: false, excludeArchived: false },
  msgFilter: { period: '', query: '' },
  accountsTab: 'list',
  auditPage: { size: 25, cursors: [0] },
  clientId: localStorage.getItem('og_client_id') || null,
  theme: localStorage.getItem('og_theme_v1') || '',
  customPerms: {},
  accessLevel: 'read_only',
  pollTimer: null,
  authPollTimer: null,
  stats: { days: 30, account: '', chat: '', page: 1, pageSize: 20 },
  wizard: {
    selected: {},
    level: 'read_only',
    perms: {},
    filter: '',
    manual: '',
    busy: false,
    forClient: null,
  },
};

function preferredTheme() {
  const saved = String(S.theme || '').toLowerCase();
  if (saved === 'light' || saved === 'dark') return saved;
  try {
    if (window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches) return 'light';
  } catch (e) { /* ignore */ }
  return 'dark';
}

function applyTheme(theme, persist) {
  const next = theme === 'light' ? 'light' : 'dark';
  S.theme = next;
  document.documentElement.setAttribute('data-theme', next);
  if (persist) {
    try { localStorage.setItem('og_theme_v1', next); } catch (e) { /* storage may be unavailable */ }
  }
}

function themeToggleLabel(theme) {
  return theme === 'dark' ? t('theme_light') : t('theme_dark');
}

function themeToggleIcon(theme) {
  return theme === 'dark' ? '☀' : '☾';
}

applyTheme(preferredTheme(), false);


const I18N = { ru: I18N_RU, en: I18N_EN };
