// Connection managers for Telegram, Viber, VK and Telegram Secretary.
function telegramAuthBlock(a) {
  const st = a.auth_state || '';
  const cls = st === 'ready' ? 'ok' : (st === 'error' ? 'danger' : 'warn');
  let body = '';
  if (st === 'awaiting_code') {
    body = '<div class="tg-auth"><p class="muted">' + esc(t('tg_code_hint')) + '</p>' +
      '<form data-form="telegram-auth-code" data-account="' + esc(a.id) + '">' +
      '<div class="field"><label>' + esc(t('tg_code')) + '</label><input name="code" autocomplete="one-time-code" inputmode="numeric" required></div>' +
      '<button type="submit">' + esc(t('tg_submit_code')) + '</button></form></div>';
  } else if (st === 'awaiting_password') {
    body = '<div class="tg-auth"><p class="muted">' + esc(t('tg_pass_hint')) + '</p>' +
      '<form data-form="telegram-auth-password" data-account="' + esc(a.id) + '">' +
      '<div class="field"><label>' + esc(t('tg_pass')) + '</label><input name="password" type="password" autocomplete="current-password" required></div>' +
      '<button type="submit">' + esc(t('tg_submit_pass')) + '</button></form></div>';
  } else if (st === 'ready') {
    body = '';
  } else {
    let hint = t('tg_auth_hint');
    if (st === 'awaiting_qr') hint = t('tg_qr_hint');
    body = '<div class="tg-auth"><p class="muted">' + esc(hint) + '</p>' +
      '<div class="row"><button class="secondary small" type="button" data-action="telegram-auth-qr" data-id="' + esc(a.id) + '">' + esc(t('tg_get_qr')) + '</button></div></div>';
  }
  const qr = S.data.tgQR;
  if (qr && qr.id === a.id && qr.link) {
    body += '<div class="qr-box"><div class="muted">' + esc(t('tg_qr_hint')) + '</div>' +
      '<a href="' + esc(qr.link) + '" target="_blank" rel="noopener noreferrer">' + esc(t('tg_open_qr')) + '</a>' +
      '<div class="mono">' + esc(qr.link) + '</div></div>';
  }
  return '<div class="tg-item"><div class="row spread"><div><b>' + esc(a.name) + '</b> <span class="muted mono">' + esc(a.id) + '</span></div>' +
    '<div class="row"><span class="badge ' + cls + '">' + esc(a.status || '') + ' / ' + esc(st || '') + '</span>' +
    '<button class="secondary small" type="button" data-action="telegram-status" data-id="' + esc(a.id) + '">' + esc(t('tg_refresh_state')) + '</button>' +
    '<button class="secondary small" type="button" data-action="account-restart" data-id="' + esc(a.id) + '">' + esc(t('restart')) + '</button>' +
    '<button class="secondary small" type="button" data-action="account-logout" data-id="' + esc(a.id) + '">' + esc(t('logout_account')) + '</button>' +
    '<button class="danger small" type="button" data-action="account-delete" data-id="' + esc(a.id) + '">' + esc(t('delete')) + '</button></div></div>' +
    body + '</div>';
}

function viberManagerPanel() {
  const list = S.data.accounts || [];
  const vd = S.data.viberDiscover;
  let viberRows = '';
  for (const a of list.filter(x => x.messenger === 'viber-local')) {
    viberRows += '<div class="row spread viber-row"><div><b>' + esc(a.name) + '</b> <span class="muted mono">' + esc(a.id) + '</span></div>' +
      '<div class="row"><span class="badge ' + (a.auth_state === 'ready' ? 'ok' : 'warn') + '">' + esc(a.status + ' / ' + a.auth_state) + '</span>' +
      '<button class="secondary small" data-action="account-restart" data-id="' + esc(a.id) + '">' + esc(t('restart')) + '</button>' +
      '<button class="secondary small" data-action="account-logout" data-id="' + esc(a.id) + '">' + esc(t('logout_account')) + '</button>' +
      '<button class="danger small" data-action="account-delete" data-id="' + esc(a.id) + '">' + esc(t('delete')) + '</button></div></div>';
  }
  let viberDiscovery = '';
  if (vd) {
    let dirs = '';
    for (const dir of (vd.viber_dirs || [])) {
      dirs += '<div class="viber-dir"><span class="mono">' + esc(dir.dir) + '</span> <span class="muted">(' + esc(fmtBytes(dir.db_size_bytes || 0)) + ', ' + esc(fmtTime(dir.modified_at)) + ')</span></div>';
    }
    if (!dirs) dirs = '<p class="muted">' + esc(t('viber_discover_failed')) + '</p>';
    let wins = '';
    for (const w of (vd.windows || [])) wins += '<span class="badge">' + esc(w.id) + ': ' + esc(w.name) + '</span> ';
    const hsl = vd.helpers || {};
    let hb = '';
    for (const h of ['viber_query', 'xclipset', 'xsend', 'xdotool']) {
      hb += '<span class="badge ' + (hsl[h] ? 'ok' : 'warn') + '">' + esc(h) + (hsl[h] ? ' ✓' : ' ✗') + '</span> ';
    }
    viberDiscovery = '<div id="viber-discover-box" class="viber-discovery">' +
      '<div class="row">' +
      (vd.viber_running ? '<span class="badge ok">' + esc(t('viber_running')) + ' · PID ' + esc(vd.viber_pid || '') + '</span>' : '<span class="badge warn">' + esc(t('viber_not_running')) + '</span>') +
      '<span class="badge">' + esc(t('viber_display')) + ' ' + esc(vd.display || '') + '</span>' +
      (vd.window_id ? '<span class="badge">' + esc(t('viber_window')) + ' ' + esc(vd.window_id) + '</span>' : '') +
      (vd.mount ? '<span class="badge mono">' + esc(vd.mount) + '</span>' : '') +
      '</div>' +
      '<div class="muted">' + esc(t('viber_helpers')) + ':</div><div>' + hb + '</div>' +
      (wins ? '<div>' + wins + '</div>' : '') +
      '<div class="muted">' + esc(t('viber_dir')) + ':</div>' + dirs +
      '</div>';
  }
  const prePhone = (vd && vd.phone) || '';
  const preDisplay = (vd && (vd.display || (vd.windows && vd.windows.length ? vd.display : ''))) || ':2';
  const preDir = (vd && vd.selected_dir) || '';
  const preMount = (vd && vd.mount) || '';
  const preWin = (vd && vd.window_id) || '';
  return '<div class="panel viber-wizard"><div class="row spread"><div><h2>' + esc(t('viber_local')) + '</h2>' +
    '<p class="muted">' + esc(t('viber_hint')) + '</p></div>' +
    '<button class="secondary small" data-action="viber-discover">' + esc(t('viber_discover')) + '</button></div>' +
    viberDiscovery +
    (viberRows ? '<h3>' + esc(t('viber_existing')) + '</h3>' + viberRows : '') +
    '<form data-form="viber-local-connect" class="viber-form">' +
    '<div class="row">' +
    '<div class="field"><label>' + esc(t('name')) + '</label><input name="name" value="' + esc(t('viber_local')) + '" required></div>' +
    '<div class="field flex2"><label>' + esc(t('viber_hexkey')) + '</label><input name="hexkey" type="password" autocomplete="off" spellcheck="false" required minlength="64" maxlength="64"></div>' +
    '</div>' +
    '<div class="row">' +
    '<div class="field"><label>' + esc(t('viber_phone')) + '</label><input name="phone" value="' + esc(prePhone) + '" placeholder="375..."></div>' +
    '<div class="field"><label>' + esc(t('viber_display')) + '</label><input name="display" value="' + esc(preDisplay) + '"></div>' +
    '<div class="field flex2"><label>' + esc(t('viber_dir')) + '</label><input name="viber_dir" value="' + esc(preDir) + '"></div>' +
    '</div>' +
    '<input type="hidden" name="window_id" value="' + esc(preWin) + '">' +
    '<input type="hidden" name="viber_mount" value="' + esc(preMount) + '">' +
    '<p class="muted">' + esc(t('viber_hexkey_hint')) + '</p>' +
    '<button type="submit">' + esc(t('viber_connect')) + '</button>' +
    '</form></div>';
}

function telegramManagerPanel() {
  const list = S.data.accounts || [];
  const tg = S.data.tgStats || {};
  const personalTG = list.filter(isPersonalTelegram);
  const hasAccount = !!(tg.account_id || personalTG.length);
  const accountID = tg.account_id || (personalTG[0] && personalTG[0].id) || '';
  let personalTGRows = '';
  for (const a of personalTG) personalTGRows += telegramAuthBlock(a);
  const apiIDPlaceholder = tg.api_id_set ? t('tg_key_saved_placeholder') : '1234567';
  const apiHashPlaceholder = tg.api_hash_set ? t('tg_key_saved_placeholder') : '';
  const phonePlaceholder = tg.phone_set ? t('tg_key_saved_placeholder') : '+7...';
  const req = hasAccount ? '' : ' required';
  return '<div class="panel tg-panel tg-wizard"><div class="row spread"><div><h2>' + esc(t('tg_personal')) + '</h2>' +
    '<p class="muted">' + esc(t('tg_hint')) + '</p></div></div>' +
    (personalTGRows ? '<h3>' + esc(t('tg_existing')) + '</h3>' + personalTGRows : '') +
    '<form data-form="telegram-local-connect" class="tg-form">' +
    '<input type="hidden" name="account_id" value="' + esc(accountID) + '">' +
    '<div class="row">' +
    '<div class="field"><label>' + esc(t('name')) + '</label><input name="name" value="' + esc(tg.name || t('tg_personal')) + '" required></div>' +
    '<div class="field"><label>' + esc(t('tg_api_id')) + '</label><input name="api_id" inputmode="numeric" pattern="[0-9]+" autocomplete="off" placeholder="' + esc(apiIDPlaceholder) + '"' + req + '></div>' +
    '<div class="field"><label>' + esc(t('tg_api_hash')) + '</label><input name="api_hash" type="password" autocomplete="off" spellcheck="false" placeholder="' + esc(apiHashPlaceholder) + '"' + req + '></div>' +
    '</div>' +
    '<div class="row">' +
    '<div class="field"><label>' + esc(t('tg_phone')) + '</label><input name="phone_number" value="' + esc(tg.phone || '') + '" placeholder="' + esc(phonePlaceholder) + '" autocomplete="tel"></div>' +
    '<div class="field"><label>' + esc(t('tg_db_dir')) + '</label><input name="database_dir" placeholder="data/tdlib/…"></div>' +
    '</div>' +
    '<div class="row"><label class="check-inline"><input type="checkbox" name="use_qr"' + (tg.use_qr ? ' checked' : '') + '><span>' + esc(t('tg_use_qr')) + '</span></label></div>' +
    '<p class="muted">' + esc(hasAccount ? t('tg_keep_hint') : t('tg_connect_hint')) + ' <a href="https://my.telegram.org/apps" target="_blank" rel="noopener noreferrer">my.telegram.org/apps</a></p>' +
    '<button type="submit">' + esc(hasAccount ? t('tg_save_keys') : t('tg_connect')) + '</button></form></div>';
}

function vkManagerPanel() {
  const list = S.data.accounts || [];
  const vk = S.data.vkStats || {};
  const vkAccs = list.filter(x => x.messenger === 'vk');
  const hasAccount = !!(vk.account_id || vkAccs.length);
  const accountID = vk.account_id || (vkAccs[0] && vkAccs[0].id) || '';
  let vkRows = '';
  for (const a of vkAccs) {
    const cls = a.auth_state === 'ready' ? 'ok' : (a.auth_state === 'error' ? 'danger' : 'warn');
    vkRows += '<div class="row spread viber-row"><div><b>' + esc(a.name) + '</b> <span class="muted mono">' + esc(a.id) + '</span>' +
      ((a.id === accountID && vk.group_id) ? ' <span class="muted mono">group ' + esc(vk.group_id) + '</span>' : '') + '</div>' +
      '<div class="row"><span class="badge ' + cls + '">' + esc((a.status || '') + ' / ' + (a.auth_state || '')) + '</span>' +
      '<button class="secondary small" data-action="account-restart" data-id="' + esc(a.id) + '">' + esc(t('restart')) + '</button>' +
      '<button class="secondary small" data-action="account-logout" data-id="' + esc(a.id) + '">' + esc(t('logout_account')) + '</button>' +
      '<button class="danger small" data-action="account-delete" data-id="' + esc(a.id) + '">' + esc(t('delete')) + '</button></div></div>';
  }
  const tokenPlaceholder = vk.token_set ? t('tg_key_saved_placeholder') : t('vk_token_placeholder');
  const tokenReq = vk.token_set ? '' : ' required';
  let steps = '';
  for (const k of ['vk_step1', 'vk_step2', 'vk_step3', 'vk_step4', 'vk_step5', 'vk_step6']) steps += '<li>' + esc(t(k)) + '</li>';
  return '<div class="panel vk-panel vk-wizard"><div class="row spread"><div><h2>' + esc(t('vk_bot')) + '</h2>' +
    '<p class="muted">' + esc(t('vk_hint')) + '</p></div></div>' +
    (vkRows ? '<h3>' + esc(t('vk_existing')) + '</h3>' + vkRows : '') +
    '<form data-form="vk-connect" class="vk-form">' +
    '<input type="hidden" name="account_id" value="' + esc(accountID) + '">' +
    '<div class="row">' +
    '<div class="field"><label>' + esc(t('name')) + '</label><input name="name" value="' + esc(vk.name || t('vk_bot')) + '" required></div>' +
    '<div class="field"><label>' + esc(t('vk_group_id')) + '</label><input name="group_id" inputmode="numeric" pattern="[0-9]+" autocomplete="off" placeholder="' + esc(t('vk_group_id_placeholder')) + '" value="' + esc(vk.group_id || '') + '" required></div>' +
    '<div class="field"><label>' + esc(t('vk_api_version')) + '</label><input name="api_version" autocomplete="off" placeholder="' + esc(t('vk_api_version_placeholder')) + '" value="' + esc(vk.api_version || '') + '"></div>' +
    '</div>' +
    '<div class="field"><label>' + esc(t('vk_token')) + '</label><input name="access_token" type="password" autocomplete="off" spellcheck="false" placeholder="' + esc(tokenPlaceholder) + '"' + tokenReq + '></div>' +
    '<p class="muted">' + esc(hasAccount ? t('vk_keep_hint') : t('vk_connect_hint')) + '</p>' +
    '<details class="muted"><summary>' + esc(t('vk_howto')) + '</summary><ol>' + steps + '</ol><p>' + esc(t('vk_docs_hint')) + '</p></details>' +
    '<button type="submit">' + esc(hasAccount ? t('vk_save_keys') : t('vk_connect')) + '</button></form></div>';
}

function telegramSecretaryPanel() {
  const st = S.data.secretaryStats || {};
  const configured = !!st.configured;
  const tokenSet = !!st.token_set;
  const statusRaw = configured ? (st.enabled ? (st.status || 'pending_auth') : 'disabled') : 'unconfigured';
  let statusClass = '';
  if (statusRaw === 'connected') statusClass = 'ok';
  else if (statusRaw === 'error') statusClass = 'danger';
  else if (statusRaw === 'pending_auth' || statusRaw === 'pending') statusClass = 'warn';
  const statusLabel = t('sec_status_' + (statusRaw === 'pending_auth' ? 'pending' : statusRaw));
  const allowedIds = st.allowed_user_ids && st.allowed_user_ids.length ? st.allowed_user_ids : [100000001];
  const allowedNames = (st.allowed_usernames || []).map((n) => '@' + n);
  const allowedStr = allowedIds.concat(allowedNames).join(', ');
  const pollVal = st.poll_timeout_seconds || 30;
  const retVal = st.log_retention_days || 30;
  const cacheVal = st.cache_limit_mb || 100;
  const counts = st.counts || {};
  const ownerHint = esc(t('sec_hint_whitelist'));

  let steps = '';
  for (const k of ['sec_step1', 'sec_step2', 'sec_step3', 'sec_step4']) steps += '<li>' + esc(t(k)) + '</li>';

  const conns = st.connections || [];
  let connRows = '';
  for (const c of conns) {
    const ap = c.approval_status || 'pending';
    const apCls = ap === 'approved' ? 'ok' : (ap === 'rejected' ? 'danger' : 'warn');
    let actions = '';
    if (ap !== 'approved') {
      actions += '<button class="secondary small" type="button" data-action="secretary-connection-status" data-connection="' + esc(c.connection_id) + '" data-status="approved">' + esc(t('sec_approve')) + '</button>';
    }
    if (ap !== 'rejected') {
      actions += '<button class="danger small" type="button" data-action="secretary-connection-status" data-connection="' + esc(c.connection_id) + '" data-status="rejected">' + esc(t('sec_reject')) + '</button>';
    }
    const ownerBits = ['#' + esc(c.owner_user_id)];
    if (c.username) ownerBits.push('@' + esc(c.username));
    const fullName = [c.first_name, c.last_name].filter(Boolean).join(' ');
    if (fullName) ownerBits.push(esc(fullName));
    const chatBits = [];
    if (c.title) chatBits.push('<b>' + esc(c.title) + '</b>');
    if (c.chat_id) chatBits.push('<span class="muted mono">' + esc(c.chat_id) + '</span>');
    if (!c.chat_id && c.user_chat_id) chatBits.push('<span class="muted mono">' + esc(c.user_chat_id) + '</span>');
    connRows += '<tr class="sec-conn-row"><td><span class="mono small">' + esc(c.connection_id) + '</span><div><span class="badge">' + esc(t('sec_kind_' + (c.kind || 'business'))) + '</span></div></td>' +
      '<td>' + ownerBits.join('<br>') + '</td>' +
      '<td>' + (chatBits.length ? chatBits.join('<br>') : '<span class="muted">—</span>') + '</td>' +
      '<td><span class="badge ' + (c.can_reply ? 'ok' : 'warn') + '">' + esc(c.can_reply ? t('sec_can_reply') : t('sec_no_reply')) + '</span> ' +
      '<span class="badge ' + (c.is_enabled ? 'ok' : 'danger') + '">' + esc(c.is_enabled ? t('sec_conn_active') : t('sec_conn_inactive')) + '</span></td>' +
      '<td><span class="badge ' + apCls + '">' + esc(t('sec_approval_' + ap)) + '</span></td>' +
      '<td><div class="row">' + (actions || '<span class="muted">—</span>') + '</div></td></tr>';
  }
  let bulkBar = '';
  if ((st.pending_connections || 0) > 0) {
    bulkBar = '<div class="row sec-bulk"><span class="badge warn">' + esc(t('sec_approval_pending')) + ': ' + esc(st.pending_connections) + '</span>' +
      '<button class="secondary small" type="button" data-action="secretary-bulk-status" data-status="approved">' + esc(t('sec_approve_all')) + '</button>' +
      '<button class="danger small" type="button" data-action="secretary-bulk-status" data-status="rejected">' + esc(t('sec_reject_all')) + '</button></div>';
  }

  const cards = [
    ['sec_stat_messages', counts.messages || 0], ['sec_stat_outgoing', counts.outgoing || 0],
    ['sec_stat_edits', counts.edits || 0], ['sec_stat_deletes', counts.deletes || 0],
    ['sec_stat_dropped', counts.dropped || 0], ['sec_stat_events', counts.events_total || 0],
    ['sec_stat_cached_msgs', counts.messages_cached || 0], ['sec_stat_cached_chats', counts.chats_cached || 0],
    ['sec_stat_connections', counts.connections_total || 0],
  ];
  let cardsHTML = '';
  for (const [k, v] of cards) cardsHTML += '<div class="mini-stat"><span class="label">' + esc(t(k)) + '</span><span class="value">' + esc(v) + '</span></div>';

  const daily = st.daily || [];
  let dayRows = '';
  for (let i = 0; i < daily.length; i++) {
    const d = daily[i];
    dayRows += '<tr><td class="mono">' + esc(d.day || '') + '</td><td>' + esc(d.updates || 0) + '</td><td>' + esc(d.messages || 0) + '</td>' +
      '<td>' + esc(d.outgoing || 0) + '</td><td>' + esc(d.edits || 0) + '</td><td>' + esc(d.deletes || 0) + '</td>' +
      '<td>' + esc(d.dropped || 0) + '</td><td>' + esc(d.connections || 0) + '</td></tr>';
  }
  const chartHTML = UI.chart({
    aria: t('sec_chart_aria'),
    labels: daily.map(d => String(d.day || '').slice(5)),
    series: [
      { label: t('sec_chart_messages'), cls: 'is-msg', values: daily.map(d => Number(d.messages || 0)) },
      { label: t('sec_chart_dropped'), cls: 'is-drop', values: daily.map(d => Number(d.dropped || 0)) },
    ],
  });

  const events = st.events || [];
  let evRows = '';
  for (const e of events.slice(0, 50)) {
    const ids = e.message_id || ((e.message_ids || []).join(', '));
    const details = e.details && Object.keys(e.details).length ? JSON.stringify(e.details) : '';
    evRows += '<tr class="' + (e.dropped ? 'sec-event-dropped' : '') + '"><td class="muted">' + esc(fmtTime(e.ts)) + '</td>' +
      '<td><span class="badge ' + (e.dropped ? 'danger' : '') + '">' + esc(e.kind) + '</span>' + (e.dropped ? ' <span class="badge danger">' + esc(t('sec_dropped_badge')) + '</span>' : '') + '</td>' +
      '<td class="mono">' + esc(e.owner_user_id || '—') + '</td><td class="mono">' + esc(e.chat_id || '—') + '</td>' +
      '<td class="mono">' + esc(ids || '—') + '</td><td>' + esc(e.text_preview || '') + '</td>' +
      '<td class="mono small" title="' + esc(details) + '">' + esc(clip(details, 120)) + '</td></tr>';
  }

  const auditList = st.audit || [];
  let auditRows = '';
  for (const a of auditList.slice(0, 20)) {
    auditRows += '<tr><td class="muted">' + esc(fmtTime(a.ts)) + '</td><td><span class="badge">' + esc(a.operation) + '</span></td>' +
      '<td><span class="badge ' + (a.result === 'ok' ? 'ok' : 'warn') + '">' + esc(a.result) + '</span></td>' +
      '<td class="mono small" title="' + esc(a.detail || '') + '">' + esc(clip(a.detail || '', 160)) + '</td></tr>';
  }

  const lastPoll = st.last_poll_at ? fmtTime(st.last_poll_at) : t('sec_never');
  const cacheLimit = cacheVal * 1024 * 1024;
  return '<div class="panel sec-panel">' +
    '<div class="row spread"><div><h2>' + esc(t('sec_title')) + '</h2><p class="muted">' + esc(t('sec_subtitle')) + '</p></div>' +
    '<div class="row sec-status"><span class="badge ' + statusClass + '">' + esc(statusLabel) + '</span>' +
    '<span class="badge ' + (tokenSet ? 'ok' : 'warn') + '">' + esc(tokenSet ? t('sec_token_set') : t('sec_token_missing')) + '</span>' +
    '<button class="secondary small" type="button" data-action="secretary-refresh">' + esc(t('sec_refresh')) + '</button></div></div>' +
    (configured ? '' : '<div class="notice">' + esc(t('sec_configured_false')) + '</div>') +
    '<div class="sec-guide"><h3>' + esc(t('sec_guide_title')) + '</h3><ol>' + steps + '</ol>' +
    '<p class="muted small">' + ownerHint + '</p><p class="muted small">' + esc(t('sec_channel_warning')) + '</p></div>' +
    '<div class="sec-grid">' +
    '<div class="sec-card"><h3>' + esc(t('sec_status_title')) + '</h3>' +
    '<div class="sec-kv"><span>' + esc(t('sec_last_poll')) + '</span><b>' + esc(lastPoll) + '</b></div>' +
    '<div class="sec-kv"><span>' + esc(t('sec_poll_errors')) + '</span><b>' + esc(st.poll_errors || 0) + '</b></div>' +
    '<div class="sec-kv"><span>' + esc(t('sec_offset')) + '</span><b class="mono">' + esc(st.update_offset || 0) + '</b></div>' +
    '<div class="sec-kv"><span>' + esc(t('sec_cache_used')) + '</span><b>' + esc(fmtBytes(st.cache_bytes || 0)) + ' / ' + esc(cacheVal) + ' MB</b></div>' +
    '<progress class="sec-meter" max="100" value="' + esc(Math.min(100, Math.round(((st.cache_bytes || 0) / cacheLimit) * 100))) + '"></progress>' +
    (st.last_error ? '<div class="sec-error"><b>' + esc(t('sec_last_error')) + ':</b> ' + esc(st.last_error) + '</div>' : '') +
    (st.last_event ? '<div class="sec-kv"><span>' + esc(t('sec_last_event_title')) + '</span><b>' + esc(st.last_event.kind) + ' · ' + esc(fmtTime(st.last_event.ts)) + '</b></div>' : '') +
    '</div>' +
    '<div class="sec-card"><form data-form="telegram-secretary-save" class="sec-form">' +
    '<h3>' + esc(t('sec_form_title')) + '</h3><p class="muted small">' + esc(t('sec_form_hint')) + '</p>' +
    '<input type="hidden" name="account_id" value="' + esc(st.account_id || '') + '">' +
    '<div class="row"><div class="field"><label>' + esc(t('name')) + '</label><input name="name" value="' + esc(st.name || 'Telegram Secretary') + '" required></div>' +
    '<div class="field"><label>' + esc(t('sec_token')) + '</label><input name="bot_token" type="password" autocomplete="off" spellcheck="false" placeholder="' + esc(tokenSet ? t('sec_token_saved_placeholder') : t('sec_token_placeholder')) + '"' + (tokenSet ? '' : ' required') + '></div></div>' +
    '<div class="row"><div class="field"><label>' + esc(t('sec_allowed')) + '</label><input name="allowed_user_ids" value="' + esc(allowedStr) + '" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('sec_poll')) + '</label><input name="poll_timeout_seconds" type="number" min="1" max="60" step="1" value="' + esc(pollVal) + '"></div></div>' +
    '<div class="row"><div class="field"><label>' + esc(t('sec_retention')) + '</label><input name="log_retention_days" type="number" min="1" max="365" step="1" value="' + esc(retVal) + '"></div>' +
    '<div class="field"><label>' + esc(t('sec_cache')) + '</label><input name="cache_limit_mb" type="number" min="1" max="4096" step="1" value="' + esc(cacheVal) + '"></div></div>' +
    '<label class="check-inline"><input type="checkbox" name="enabled"' + ((!configured || st.enabled) ? ' checked' : '') + '><span>' + esc(t('sec_enabled')) + '</span></label>' +
    '<p class="muted small">' + esc(t('sec_allowed_hint')) + ' ' + esc(t('sec_poll_hint')) + ' ' + esc(t('sec_retention_hint')) + ' ' + esc(t('sec_cache_hint')) + '</p>' +
    '<button type="submit">' + esc(t('sec_save')) + '</button></form></div></div>' +
    '<div class="sec-block"><div class="row spread"><h3>' + esc(t('sec_conn_title')) + '</h3>' + bulkBar + '</div>' +
    '<p class="muted small">' + esc(t('sec_conn_hint')) + '</p>' +
    (connRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('sec_conn_connection')) + '</th><th>' + esc(t('sec_conn_owner')) + '</th><th>' + esc(t('sec_conn_chat')) + '</th><th>' + esc(t('sec_conn_perms')) + '</th><th>' + esc(t('sec_conn_approval')) + '</th><th>' + esc(t('sec_conn_actions')) + '</th></tr>' + connRows + '</table></div>' : '<p class="muted">' + esc(t('sec_conn_empty')) + '</p>') + '</div>' +
    '<div class="sec-block"><details class="sec-details"><summary><h3>' + esc(t('sec_audit_title')) + '</h3></summary><p class="muted small">' + esc(t('sec_audit_hint')) + '</p>' +
    (auditRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('sec_audit_time')) + '</th><th>' + esc(t('sec_audit_action')) + '</th><th>' + esc(t('sec_audit_result')) + '</th><th>' + esc(t('sec_audit_detail')) + '</th></tr>' + auditRows + '</table></div>' : '<p class="muted">' + esc(t('sec_audit_empty')) + '</p>') + '</details></div>' +
    '<div class="sec-block"><h3>' + esc(t('sec_analytics_title')) + '</h3><p class="muted small">' + esc(t('sec_analytics_hint')) + '</p>' +
    '<div class="sec-cards">' + cardsHTML + '</div>' +
    '<h4>' + esc(t('sec_chart_title')) + '</h4>' + chartHTML +
    '<details class="sec-details"><summary>' + esc(t('sec_daily_title')) + '</summary><div class="table-wrap"><table><tr><th>' + esc(t('sec_day')) + '</th><th>' + esc(t('sec_updates')) + '</th><th>' + esc(t('sec_stat_messages')) + '</th><th>' + esc(t('sec_stat_outgoing')) + '</th><th>' + esc(t('sec_stat_edits')) + '</th><th>' + esc(t('sec_stat_deletes')) + '</th><th>' + esc(t('sec_stat_dropped')) + '</th><th>' + esc(t('sec_stat_connections')) + '</th></tr>' + dayRows + '</table></div></details></div>' +
    '<div class="sec-block"><details class="sec-details"><summary><h3>' + esc(t('sec_log_title')) + '</h3></summary><p class="muted small">' + esc(t('sec_log_hint')) + '</p>' +
    (evRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('sec_log_time')) + '</th><th>' + esc(t('sec_log_kind')) + '</th><th>' + esc(t('sec_log_owner')) + '</th><th>' + esc(t('sec_log_chat')) + '</th><th>' + esc(t('sec_log_message')) + '</th><th>' + esc(t('sec_log_preview')) + '</th><th>' + esc(t('sec_log_details')) + '</th></tr>' + evRows + '</table></div>' : '<p class="muted">' + esc(t('sec_log_empty')) + '</p>') + '</details></div>' +
    '</div>';
}

