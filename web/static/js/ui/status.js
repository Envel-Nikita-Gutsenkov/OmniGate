'use strict';

// Pure status derivation: backend flag soup -> one human-readable state.
// Kept independent from DOM so it is easy to unit test.

function aiStatusSummary(st) {
  st = st || {};
  const flags = {
    master: !!st.master_enabled,
    runtime: !!st.enabled,
    configured: !!st.configured,
    active: !!st.active,
  };
  let key = 'ai_status_inactive';
  let tone = 'warn';
  if (!flags.master) { key = 'ai_status_disabled_config'; tone = 'off'; }
  else if (!flags.runtime) { key = 'ai_status_disabled_runtime'; tone = 'off'; }
  else if (!flags.configured) { key = 'ai_status_not_configured'; tone = 'warn'; }
  else if (!flags.active) { key = 'ai_status_inactive'; tone = 'warn'; }
  else { key = 'ai_status_running'; tone = 'ok'; }
  return { key: key, label: t(key), tone: tone, flags: flags };
}

function aiStatusDetailsHTML(st) {
  const s = aiStatusSummary(st);
  const row = function (labelKey, value) {
    return '<div class="ui-kv"><span>' + esc(t(labelKey)) + '</span><b>' + esc(value) + '</b></div>';
  };
  const state = function (ok) { return ok ? t('ai_proj_enabled') : t('ai_proj_disabled'); };
  return '<div class="ui-kv-list">' +
    row('ai_flag_master', state(s.flags.master)) +
    row('ai_flag_runtime', state(s.flags.runtime)) +
    row('ai_flag_configured', state(s.flags.configured)) +
    row('ai_flag_active', state(s.flags.active)) +
    '</div>';
}

function moduleStatusSummary(st) {
  st = st || {};
  if (!st.master_enabled) return { key: 'access_module_config_off', label: t('access_module_config_off'), tone: 'off' };
  if (!st.enabled) return { key: 'disabled', label: t('disabled'), tone: 'off' };
  if (!st.has_token) return { key: 'access_module_no_token', label: t('access_module_no_token'), tone: 'warn' };
  if (!st.active) return { key: 'access_module_inactive', label: t('access_module_inactive'), tone: 'neutral' };
  return { key: 'access_module_active', label: t('access_module_active'), tone: 'ok' };
}
