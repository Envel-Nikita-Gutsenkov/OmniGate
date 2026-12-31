
function dashboardHTML() {
  const d = S.data;
  if (!d.stats) return '<div class="panel">' + esc(t('loading')) + '</div>';
  const st = d.stats || {};
  const counts = st.counts || {};
  const metrics = st.metrics || {};
  const clients = d.dashClients || [];

  const statDefs = [
    { key: 'accounts', label: t('stat_accounts'), view: 'accounts' },
    { key: 'clients', label: t('stat_clients'), view: 'clients' },
    { key: 'chats_cached', label: t('stat_chats'), view: 'chats' },
    { key: 'messages_cached', label: t('stat_messages'), view: 'chats' },
    { key: 'approvals_pending', label: t('stat_approvals'), view: 'deliveries', tab: 'needs', attention: true },
    { key: 'outbox_queued', label: t('stat_outbox'), view: 'deliveries', tab: 'queue', attention: true },
    { key: 'exports', label: t('stat_exports'), view: 'exports' },
    { key: 'audit_events', label: t('stat_audit'), view: 'audit' },
  ];
  let cards = '';
  for (const s of statDefs) {
    const val = counts[s.key] || 0;
    const cls = (s.attention && val > 0) ? ' warn' : '';
    cards += '<button class="stat stat-card' + cls + '" data-action="nav" data-view="' + esc(s.view) + '"' + (s.tab ? ' data-tab="' + esc(s.tab) + '"' : '') + '>' +
      '<span class="label">' + esc(s.label) + '</span><span class="value">' + esc(val) + '</span></button>';
  }

  // Quick-start checklist for a fresh installation.
  const hasAccounts = (counts.accounts || 0) > 0;
  const hasClients = (counts.clients || 0) > 0;
  const hasGrants = clients.some(c => {
    const p = (c && c.policy) || {};
    return Object.keys(p.chat_permissions || {}).length > 0 || (p.allowed_chats || []).length > 0;
  });
  const steps = [
    { done: hasAccounts, title: t('step_accounts'), btn: t('start_accounts'), view: 'accounts' },
    { done: hasClients, title: t('step_clients'), btn: t('start_clients'), view: 'clients' },
    { done: hasGrants, title: t('step_access'), btn: t('start_access'), view: 'clients' },
  ];
  const doneCount = steps.filter(s => s.done).length;
  let quickStart = '';
  if (doneCount < steps.length) {
    let stepRows = '';
    steps.forEach((s, i) => {
      stepRows += '<div class="check-row ' + (s.done ? 'done' : '') + '">' +
        '<span class="check-dot">' + (s.done ? '✓' : String(i + 1)) + '</span>' +
        '<span class="check-text">' + esc(s.title) + '</span>' +
        (s.done ? '<span class="badge ok">' + esc(t('done')) + '</span>' :
          '<button class="secondary small" data-action="nav" data-view="' + esc(s.view) + '">' + esc(s.btn) + '</button>') +
        '</div>';
    });
    quickStart = '<div class="panel quick-start"><div class="row spread"><div><h2>' + esc(t('quick_start')) + '</h2>' +
      '<p class="muted">' + esc(t('quick_start_hint')) + '</p></div>' +
      '<span class="badge">' + esc(doneCount) + ' / 3</span></div>' +
      '<progress class="step-progress" value="' + doneCount + '" max="3"></progress>' +
      '<div class="check-list">' + stepRows + '</div></div>';
  }

  // Account diagnostics.
  const diagList = (d.diag && d.diag.accounts) || [];
  let diagRows = '';
  for (const a of diagList) {
    const healthCls = a.healthy ? 'ok' : (a.running ? 'warn' : 'danger');
    diagRows += '<tr><td><b>' + esc(a.account.name) + '</b><div class="muted mono">' + esc(a.account.id) + '</div></td>' +
      '<td>' + esc(a.account.messenger) + '</td>' +
      '<td><span class="badge ' + healthCls + '">' + esc(a.adapter_state || a.account.status || (a.healthy ? 'ok' : 'unknown')) + '</span></td>' +
      '<td>' + (a.running ? esc(t('enabled')) : esc(t('disabled'))) + '</td>' +
      '<td>' + (a.cooldown ? '<span class="badge warn">' + esc(a.cooldown.until || '') + '</span>' : '<span class="muted">—</span>') + '</td></tr>';
  }
  let healthPanel;
  if (diagList.length) {
    healthPanel = '<div class="panel"><h2>' + esc(t('account_health')) + '</h2><div class="table-wrap"><table>' +
      '<tr><th>' + esc(t('th_account')) + '</th><th>' + esc(t('th_messenger')) + '</th><th>' + esc(t('th_state')) + '</th><th>' + esc(t('th_running')) + '</th><th>' + esc(t('th_pause')) + '</th></tr>' + diagRows + '</table></div></div>';
  } else {
    healthPanel = '<div class="panel"><h2>' + esc(t('account_health')) + '</h2>' +
      '<div class="empty-state"><p class="muted">' + esc(t('no_accounts')) + '</p>' +
      '<button data-action="nav" data-view="accounts">' + esc(t('start_accounts')) + '</button></div></div>';
  }

  // 24h activity bars.
  const auditStats = d.auditStats || {};
  const byOp = auditStats.last_24h || {};
  const opKeys = Object.keys(byOp).sort((a, b) => byOp[b] - byOp[a]);
  let activityRows = '';
  if (opKeys.length) {
    const max = Math.max.apply(null, opKeys.map(k => byOp[k]).concat([1]));
    for (const op of opKeys.slice(0, 8)) {
      activityRows += '<div class="op-row"><span class="op-name mono">' + esc(op) + '</span>' +
        '<progress class="op-bar" value="' + esc(byOp[op]) + '" max="' + esc(max) + '"></progress>' +
        '<span class="op-count">' + esc(byOp[op]) + '</span></div>';
    }
  } else {
    activityRows = '<p class="muted">' + esc(t('no_activity')) + '</p>';
  }
  const activityPanel = '<div class="panel"><div class="row spread"><h2>' + esc(t('activity_24h')) + '</h2>' +
    '<span class="muted">' + esc(t('failed_lc')) + ': ' + esc(auditStats.failed || 0) + ' / ' + esc(auditStats.total || 0) + '</span></div>' +
    activityRows + '</div>';

  // Recent audit events.
  const recent = d.recentAudit || [];
  let recentRows = '';
  for (const ev of recent.slice(0, 8)) {
    const decision = ev.policy_decision || '';
    const cls = decision === 'deny' ? 'danger' : (decision === 'require_approval' ? 'warn' : 'ok');
    recentRows += '<tr><td class="muted nowrap">' + esc(fmtTime(ev.ts || ev.timestamp)) + '</td>' +
      '<td class="mono">' + esc(ev.operation || '') + '</td>' +
      '<td>' + (decision ? '<span class="badge ' + cls + '">' + esc(decision) + '</span>' : '') + '</td>' +
      '<td>' + esc(ev.result || '') + '</td>' +
      '<td class="muted mono">' + esc(ev.detail || '') + '</td></tr>';
  }
  const recentPanel = '<div class="panel"><h2>' + esc(t('recent_activity')) + '</h2>' +
    (recentRows ? '<div class="table-wrap"><table><tr><th>' + esc(t('th_time')) + '</th><th>' + esc(t('th_operation')) + '</th><th>' + esc(t('th_decision')) + '</th><th>' + esc(t('th_result')) + '</th><th>' + esc(t('th_details')) + '</th></tr>' +
      recentRows + '</table></div>' : '<p class="muted">' + esc(t('no_activity')) + '</p>') + '</div>';

  // Resources.
  const mem = st.memory || {};
  const resItems = [
    { label: t('uptime'), value: fmtDuration(st.uptime_seconds) },
    { label: t('memory'), value: fmtBytes(mem.alloc_bytes || 0) },
    { label: t('db_size'), value: fmtBytes(st.db_size_bytes || 0) },
    { label: t('storage_size'), value: fmtBytes(st.storage_bytes || 0) },
    { label: t('cache_hits'), value: metrics.cache_hits || 0 },
    { label: t('cache_misses'), value: metrics.cache_misses || 0 },
    { label: t('denied_count'), value: metrics.denied || 0 },
    { label: t('upstream_calls'), value: metrics.upstream_calls || 0 },
  ];
  let resCards = '';
  for (const r of resItems) {
    resCards += '<div class="mini-stat"><span class="label">' + esc(r.label) + '</span><span class="value">' + esc(r.value) + '</span></div>';
  }
  const resourcesPanel = '<div class="panel"><h2>' + esc(t('system')) + '</h2><div class="mini-grid">' + resCards + '</div></div>';

  // Personal Viber statistics.
  const vs = d.viberStats;
  let viberPanel = '';
  if (vs) {
    const ok = !!vs.configured;
    const helpers = vs.helpers || {};
    let hbadges = '';
    for (const h of ['viber_query', 'xclipset', 'xsend', 'xdotool']) {
      hbadges += '<span class="badge ' + (helpers[h] ? 'ok' : 'warn') + '">' + esc(h) + (helpers[h] ? ' ✓' : ' ✗') + '</span> ';
    }
    const vdefs = [
      { label: t('viber_chats'), value: vs.chats || 0 },
      { label: t('viber_contacts'), value: vs.contacts || 0 },
      { label: t('viber_incoming'), value: vs.incoming || 0 },
      { label: t('viber_outgoing'), value: vs.outgoing || 0 },
      { label: t('viber_photos'), value: vs.photos || 0 },
      { label: t('viber_last24h'), value: vs.last_24h || 0 },
    ];
    let vmini = '';
    for (const x of vdefs) vmini += '<div class="mini-stat"><span class="label">' + esc(x.label) + '</span><span class="value">' + esc(x.value) + '</span></div>';
    let vlast = '<p class="muted">' + esc(t('viber_no_messages')) + '</p>';
    if (vs.last_message) {
      const lm = vs.last_message;
      vlast = '<div class="viber-last"><span class="badge ' + (lm.is_outgoing ? 'ok' : '') + '">' + esc(lm.is_outgoing ? 'OUT' : 'IN') + '</span> ' +
        '<span class="muted mono">#' + esc(lm.id) + ' · chat ' + esc(lm.chat_id) + ' · ' + esc(fmtTime(lm.date)) + '</span>' +
        (lm.has_attachment ? ' <span class="badge">📎</span>' : '') +
        '<div>' + esc(lm.text || '') + '</div></div>';
    }
    let vmeta = '<div class="viber-grid">' +
      '<div><span class="muted">' + esc(t('viber_running')) + ': </span>' +
      (vs.viber_running ? '<span class="badge ok">✓</span>' : '<span class="badge warn">✗</span>') +
      (vs.viber_pid ? ' <span class="mono">PID ' + esc(vs.viber_pid) + '</span>' : '') + '</div>' +
      '<div><span class="muted">' + esc(t('viber_display')) + ': </span><span class="mono">' + esc(vs.display || '—') + '</span></div>' +
      '<div><span class="muted">' + esc(t('viber_window')) + ': </span><span class="mono">' + esc(vs.window_id || '—') + '</span></div>' +
      '<div><span class="muted">' + esc(t('viber_db')) + ': </span>' + esc(fmtBytes(vs.db_size_bytes || 0)) + '</div>' +
      '<div><span class="muted">' + esc(t('viber_mount')) + ': </span><span class="mono">' + esc(vs.mount || '—') + '</span></div>' +
      '<div><span class="muted">' + esc(t('viber_key_fp')) + ': </span><span class="mono">' + esc(vs.key_fingerprint || '—') + '</span></div>' +
      '</div>';
    viberPanel = '<div class="panel viber-panel"><div class="row spread"><h2>' + esc(t('viber_local')) + '</h2>' +
      '<span class="badge ' + (ok ? 'ok' : 'warn') + '">' + esc(ok ? t('viber_ready') : t('viber_not_ready')) + '</span></div>' +
      (vs.error ? '<div class="notice">' + esc(vs.error) + '</div>' : '') +
      '<div class="mini-grid">' + vmini + '</div>' +
      '<h3 class="mt12">' + esc(t('viber_last_msg')) + '</h3>' + vlast +
      '<h3 class="mt12">' + esc(t('viber_helpers')) + '</h3><div>' + hbadges + '</div>' +
      vmeta +
      (ok ? '' : '<div class="row mt10"><button class="secondary small" data-action="nav" data-view="accounts">' + esc(t('viber_connect')) + '</button></div>') +
      '</div>';
  }

  // Personal Telegram (TDLib) statistics.
  const tg = d.tgStats;
  let tgPanel = '';
  if (tg && tg.configured) {
    const tok = tg.auth_state === 'ready';
    const tdefs = [
      { label: t('tg_chats_cached'), value: tg.cached_chats || 0 },
      { label: t('tg_msgs_cached'), value: tg.cached_messages || 0 },
      { label: t('tg_db_size'), value: fmtBytes(tg.db_size_bytes || 0) },
    ];
    let tmini = '';
    for (const x of tdefs) tmini += '<div class="mini-stat"><span class="label">' + esc(x.label) + '</span><span class="value">' + esc(x.value) + '</span></div>';
    let tlast = '<p class="muted">' + esc(t('tg_no_messages')) + '</p>';
    if (tg.last_message) {
      const lm = tg.last_message;
      tlast = '<div class="viber-last"><span class="badge ' + (lm.is_outgoing ? 'ok' : '') + '">' + esc(lm.is_outgoing ? 'OUT' : 'IN') + '</span> ' +
        '<span class="muted mono">#' + esc(lm.id) + ' · chat ' + esc(lm.chat_id) + ' · ' + esc(fmtTime(lm.date)) + '</span>' +
        (lm.has_attachment ? ' <span class="badge">📎</span>' : '') +
        '<div>' + esc(lm.text || '') + '</div></div>';
    }
    let tmeta = '<div class="viber-grid">' +
      '<div><span class="muted">' + esc(t('account')) + ': </span><b>' + esc(tg.name || '') + '</b> <span class="mono">' + esc(tg.account_id || '') + '</span></div>' +
      '<div><span class="muted">' + esc(t('status')) + ': </span><span class="badge ' + (tok ? 'ok' : (tg.status === 'error' ? 'danger' : 'warn')) + '">' + esc(tg.status || '') + ' / ' + esc(tg.auth_state || '') + '</span></div>';
    if (tg.username) tmeta += '<div><span class="muted">' + esc(t('tg_username')) + ': </span><span class="mono">@' + esc(tg.username) + '</span></div>';
    if (tg.display_name) tmeta += '<div><span class="muted">' + esc(t('tg_display_name')) + ': </span>' + esc(tg.display_name) + '</div>';
    if (tg.phone) tmeta += '<div><span class="muted">' + esc(t('tg_phone_value')) + ': </span><span class="mono">' + esc(tg.phone) + '</span></div>';
    tmeta += '<div><span class="muted">' + esc(t('tg_api_id')) + ': </span>' + (tg.api_id_set ? '✓' : '✗') +
      ' · ' + esc(t('tg_api_hash')) + ': ' + (tg.api_hash_set ? '✓' : '✗') +
      ' · ' + esc(t('tg_phone')) + ': ' + (tg.phone_set ? '✓' : '✗') + '</div></div>';
    tgPanel = '<div class="panel tg-panel"><div class="row spread"><h2>' + esc(t('tg_personal_stats')) + '</h2>' +
      '<span class="badge ' + (tok ? 'ok' : 'warn') + '">' + esc(tok ? t('tg_ready') : t('tg_not_ready')) + '</span></div>' +
      (tg.error ? '<div class="notice">' + esc(tg.error) + '</div>' : '') +
      '<div class="mini-grid">' + tmini + '</div>' +
      '<h3 class="mt12">' + esc(t('tg_last_msg')) + '</h3>' + tlast +
      tmeta +
      (tok ? '' : '<div class="row"><button class="secondary small" data-action="nav" data-view="accounts">' + esc(t('tg_connect')) + '</button></div>') +
      '</div>';
  }

  // VK community bot statistics.
  const vk = d.vkStats;
  let vkPanel = '';
  if (vk && vk.configured) {
    const vok = vk.auth_state === 'ready';
    let vkMini = '';
    for (const x of [
      { label: t('tg_chats_cached'), value: vk.cached_chats || 0 },
      { label: t('tg_msgs_cached'), value: vk.cached_messages || 0 },
    ]) vkMini += '<div class="mini-stat"><span class="label">' + esc(x.label) + '</span><span class="value">' + esc(x.value) + '</span></div>';
    let vkLast = '<p class="muted">' + esc(t('tg_no_messages')) + '</p>';
    if (vk.last_message) {
      const lm = vk.last_message;
      vkLast = '<div class="viber-last"><span class="badge ' + (lm.is_outgoing ? 'ok' : '') + '">' + esc(lm.is_outgoing ? 'OUT' : 'IN') + '</span> ' +
        '<span class="muted mono">#' + esc(lm.id) + ' · chat ' + esc(lm.chat_id) + ' · ' + esc(fmtTime(lm.date)) + '</span>' +
        (lm.has_attachment ? ' <span class="badge">📎</span>' : '') +
        '<div>' + esc(lm.text || '') + '</div></div>';
    }
    let vkMeta = '<div class="viber-grid">' +
      '<div><span class="muted">' + esc(t('account')) + ': </span><b>' + esc(vk.name || '') + '</b> <span class="mono">' + esc(vk.account_id || '') + '</span></div>' +
      '<div><span class="muted">' + esc(t('status')) + ': </span><span class="badge ' + (vok ? 'ok' : (vk.status === 'error' ? 'danger' : 'warn')) + '">' + esc((vk.status || '') + ' / ' + (vk.auth_state || '')) + '</span></div>';
    if (vk.group_id) vkMeta += '<div><span class="muted">' + esc(t('vk_group_id')) + ': </span><span class="mono">' + esc(vk.group_id) + '</span></div>';
    if (vk.display_name) vkMeta += '<div><span class="muted">' + esc(t('vk_group')) + ': </span>' + esc(vk.display_name) + '</div>';
    if (vk.username) vkMeta += '<div><span class="muted">' + esc(t('tg_username')) + ': </span><span class="mono">' + esc(vk.username) + '</span></div>';
    vkMeta += '<div><span class="muted">' + esc(t('vk_token_set')) + ': </span>' + (vk.token_set ? '✓' : '✗') + '</div></div>';
    vkPanel = '<div class="panel vk-panel"><div class="row spread"><h2>' + esc(t('vk_stats')) + '</h2>' +
      '<span class="badge ' + (vok ? 'ok' : 'warn') + '">' + esc(vok ? t('tg_ready') : t('tg_not_ready')) + '</span></div>' +
      (vk.error ? '<div class="notice">' + esc(vk.error) + '</div>' : '') +
      '<div class="mini-grid">' + vkMini + '</div>' +
      '<h3 class="mt12">' + esc(t('tg_last_msg')) + '</h3>' + vkLast + vkMeta +
      (vok ? '' : '<div class="row"><button class="secondary small" data-action="nav" data-view="accounts">' + esc(t('vk_connect')) + '</button></div>') +
      '</div>';
  }

  // Emergency controls.
  const em = d.em || {};
  const emergencyPanel = '<div class="panel"><div class="panel-head"><h2>' + esc(t('emergency')) + '</h2>' +
    '<button data-action="save-emergency">' + esc(t('save')) + '</button></div>' +
    '<p class="muted">' + esc(t('emergency_hint')) + '</p>' +
    '<div class="emergency-grid">' +
    emergencyBox('disable_mcp', em.disable_mcp) +
    emergencyBox('disable_outgoing', em.disable_outgoing) +
    emergencyBox('disable_external', em.disable_external) +
    emergencyBox('global_read_only', em.global_read_only) +
    '</div></div>';

  return '<div class="page-head"><div><h1>' + esc(t('dash_title')) + '</h1>' +
    '<p class="muted">' + esc(t('dash_subtitle')) + '</p></div>' +
    '<button class="secondary small" data-action="dashboard-refresh">' + esc(t('refresh_data')) + '</button></div>' +
    '<div class="stat-grid">' + cards + '</div>' +
    quickStart +
    '<div class="dashboard-grid">' +
    '<div>' + healthPanel + viberPanel + tgPanel + vkPanel + activityPanel + '</div>' +
    '<div>' + resourcesPanel + emergencyPanel + '</div>' +
    '</div>' + recentPanel;
}

function emergencyBox(key, val) {
  return '<label class="emergency-card"><input type="checkbox" data-em="' + esc(key) + '" ' + (val ? 'checked' : '') + '>' +
    '<span class="emergency-text"><b>' + esc(t('em_' + key)) + '</b>' +
    '<small class="muted">' + esc(t('em_' + key + '_hint')) + '</small></span></label>';
}
