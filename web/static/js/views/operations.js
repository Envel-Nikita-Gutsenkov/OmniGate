function policiesHTML() {
  const list = S.data.policies || [];
  const listPg = pageSlice('policies', list);
  let rows = '';
  for (const p of listPg.items) {
    rows += '<tr><td>' + esc(p.name) + '</td><td class="mono">' + esc(p.id) + '</td><td>' + esc(p.profile) + '</td><td>' + esc(p.version) + '</td></tr>';
  }
  const perms = (S.meta && S.meta.permissions) || [];
  let opOpts = '';
  for (const op of perms) opOpts += '<option value="' + esc(op) + '">' + esc(op) + '</option>';
  let profOpts = '';
  const prof = (S.meta && S.meta.profiles) || {};
  for (const k of Object.keys(prof)) profOpts += '<option value="' + esc(k) + '">' + esc(k) + '</option>';
  let accOpts = '<option value="">(any)</option>';
  for (const a of (S.data.accounts || [])) accOpts += '<option value="' + esc(a.id) + '">' + esc(a.id) + '</option>';
  return '<div class="panel"><h2>' + esc(t('policies')) + '</h2><form data-form="policy-add" class="row form-row">' +
    '<div class="field"><label>' + esc(t('name')) + '</label><input name="name" required></div>' +
    '<div class="field"><label>' + esc(t('profile')) + '</label><select name="profile">' + profOpts + '</select></div>' +
    '<button type="submit">' + esc(t('create')) + '</button></form>' +
    (rows ? '<div class="table-wrap"><table><tr><th>' + esc(t('name')) + '</th><th>' + esc(t('access_col_id')) + '</th><th>' + esc(t('profile')) + '</th><th>' + esc(t('version')) + '</th></tr>' + rows + '</table></div>' + pagerHTML('policies', listPg) : '<p class="muted">' + esc(t('empty')) + '</p>') + '</div>';
    '<div class="panel"><h2>' + esc(t('simulator')) + '</h2><form data-form="simulator" class="row form-row">' +
    '<div class="field"><label>' + esc(t('operation')) + '</label><select name="operation">' + opOpts + '</select></div>' +
    '<div class="field"><label>' + esc(t('chat')) + '</label><input name="chat_id" placeholder="chat-work"></div>' +
    '<div class="field"><label>' + esc(t('account')) + '</label><select name="account_id">' + accOpts + '</select></div>' +
    '<button type="submit">' + esc(t('evaluate')) + '</button></form>' +
    (S.data.simResult ? '<pre class="json">' + esc(JSON.stringify(S.data.simResult, null, 2)) + '</pre>' : '') + '</div>';
}

function deliveryRecipient(it) {
  const accs = S.data.accounts || [];
  let acc = it.account_id || '';
  for (const a of accs) {
    if (a.id === it.account_id) { acc = a.name + ' (' + a.id + ')'; break; }
  }
  let chat = it.chat_title || it.chat_id || '';
  if (!it.chat_title && it.chat_id) {
    const chats = S.data.aiChats || [];
    for (const c of chats) {
      if (c.account_id === it.account_id && c.chat_id === it.chat_id && c.title) { chat = c.title; break; }
    }
  }
  if (!acc && !chat) return '—';
  return (chat ? esc(chat) : '—') + (acc ? ' <span class="muted small">· ' + esc(acc) + '</span>' : '');
}

function deliveryItems() {
  const items = [];
  for (const d of (S.data.aiDrafts || [])) {
    items.push({
      kind: 'ai', id: d.id, status: d.status, account_id: d.account_id, chat_id: d.chat_id,
      chat_title: d.chat_title || '', title: d.incoming_sender || '', text: d.draft_text || '',
      incoming: d.incoming_text || '', error: d.error || '', created_at: d.created_at,
      sent_at: d.sent_at || 0, decided_at: d.decided_at || 0, auto: d.auto, raw: d,
    });
  }
  for (const o of (S.data.outbox || [])) {
    items.push({
      kind: 'outbox', id: o.id, status: o.status, account_id: o.account_id, chat_id: o.chat_id,
      operation: o.operation, payload: o.payload, text: payloadSummary(o.payload) || '',
      error: o.error || '', created_at: o.created_at, sent_at: o.status === 'sent' ? o.updated_at : 0,
      raw: o,
    });
  }
  for (const a of (S.data.approvals || [])) {
    items.push({
      kind: 'approval', id: a.id, status: a.status, account_id: a.account_id, chat_id: a.chat_id,
      operation: a.operation, payload: a.payload, text: payloadSummary(a.payload) || a.operation || '',
      error: a.status === 'rejected' ? t('reject') : '', created_at: a.created_at,
      sent_at: a.used_at || 0, client_id: a.client_id || '', raw: a,
    });
  }
  items.sort((x, y) => (Number(y.sent_at || y.created_at || 0)) - (Number(x.sent_at || x.created_at || 0)));
  return items;
}

function deliveryTabOf(status, kind) {
  if (kind === 'ai' && status === 'pending') return 'needs';
  if (kind === 'approval' && status === 'pending') return 'needs';
  if (kind === 'outbox' && (status === 'queued' || status === 'pending_approval' || status === 'draft' || status === 'sending')) return 'queue';
  if (kind === 'ai' && status === 'sent') return 'sent';
  if (kind === 'outbox' && status === 'sent') return 'sent';
  if (kind === 'outbox' && (status === 'failed' || status === 'blocked' || status === 'unknown')) return 'errors';
  if (kind === 'ai' && (status === 'failed' || status === 'blocked' || status === 'escalated')) return 'errors';
  if (kind === 'approval' && status === 'rejected') return 'errors';
  return 'all';
}

function deliveryStatusBadge(kind, status) {
  if (kind === 'ai') return aiDraftStatusBadge(status);
  const cls = status === 'sent' || status === 'approved' || status === 'completed' ? 'ok' : (status === 'failed' || status === 'rejected' || status === 'blocked' || status === 'canceled' ? 'bad' : (status === 'pending' || status === 'queued' || status === 'pending_approval' ? 'warn' : ''));
  const key = 'status_' + status;
  const label = t(key);
  return '<span class="badge ' + cls + '">' + esc(label === key ? status : label) + '</span>';
}

function deliveryCardHTML(it, tab) {
  const kindLabel = t(it.kind === 'ai' ? 'delivery_kind_ai' : (it.kind === 'outbox' ? 'delivery_kind_outbox' : 'delivery_kind_approval'));
  let body = '';
  if (it.kind === 'ai') {
    if (it.status === 'pending' && tab !== 'sent') {
      body += '<div class="field"><label>' + esc(t('ai_draft_reply')) + '</label><textarea rows="3" data-draft-text="' + esc(it.id) + '" data-orig="' + esc(it.text) + '">' + esc(it.text) + '</textarea></div>';
    } else {
      body += '<div class="delivery-message">' + esc(it.text) + '</div>';
    }
    if (it.incoming) body += '<div class="ai-quote"><div class="muted small">' + esc(t('delivery_incoming')) + (it.raw && it.raw.incoming_sender ? ' · ' + esc(it.raw.incoming_sender) : '') + '</div>' + esc(it.incoming) + '</div>';
    if (it.status === 'blocked') body += '<div class="notice warn">' + esc(t('ai_draft_blocked_hint')) + '</div>';
  } else {
    const txt = it.text || '';
    body += '<div class="delivery-message">' + esc(txt.length > 600 ? txt.slice(0, 600) + '…' : txt) + '</div>';
  }
  if (it.error) body += '<div class="notice error">' + esc(t('delivery_error')) + ': ' + esc(it.error) + '</div>';
  let actions = '';
  if (it.kind === 'ai' && it.status === 'pending') {
    actions = '<button type="button" class="small" data-action="ai-draft-approve" data-id="' + esc(it.id) + '">' + esc(t('ai_draft_approve')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-draft-reject" data-id="' + esc(it.id) + '">' + esc(t('ai_draft_reject')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-draft-save" data-id="' + esc(it.id) + '">' + esc(t('ai_draft_save')) + '</button>';
  } else if (it.kind === 'approval' && it.status === 'pending') {
    actions = '<button class="small" data-action="approval-approve" data-id="' + esc(it.id) + '">' + esc(t('approve')) + '</button>' +
      '<button class="danger small" data-action="approval-reject" data-id="' + esc(it.id) + '">' + esc(t('reject')) + '</button>';
  } else if (it.kind === 'approval' && it.status === 'approved' && !it.raw.used_at) {
    actions = '<button class="secondary small" data-action="approval-revoke" data-id="' + esc(it.id) + '">' + esc(t('revoke')) + '</button>';
  } else if (it.kind === 'outbox' && (it.status === 'queued' || it.status === 'pending_approval' || it.status === 'draft')) {
    actions = '<button class="secondary small" data-action="outbox-cancel" data-id="' + esc(it.id) + '">' + esc(t('cancel')) + '</button>';
  } else if (it.kind === 'outbox' && it.status === 'failed') {
    actions = '<button class="secondary small" data-action="outbox-retry" data-id="' + esc(it.id) + '">' + esc(t('retry')) + '</button>';
  }
  const when = it.sent_at ? t('delivery_sent_at') + ': ' + fmtTime(it.sent_at) : t('delivery_created') + ': ' + fmtTime(it.created_at);
  const details = '<details class="delivery-tech"><summary>' + esc(t('delivery_details')) + '</summary>' +
    '<div class="muted small mono">ID: ' + esc(it.id) + (it.client_id ? ' · ' + esc(t('delivery_client')) + ': ' + esc(it.client_id) : '') + (it.operation ? ' · ' + esc(it.operation) : '') + '</div>' +
    (it.kind === 'ai'
      ? '<pre class="json">' + esc(JSON.stringify(payloadForDisplay(it.raw), null, 2)) + '</pre>'
      : payloadHTML(it.payload)) + '</details>';
  return '<div class="sec-card delivery-card delivery-' + esc(it.kind) + '">' +
    '<div class="row spread delivery-head"><div class="row">' +
    '<span class="badge">' + esc(kindLabel) + '</span>' + deliveryStatusBadge(it.kind, it.status) +
    (it.auto ? ' <span class="badge warn">' + esc(t('ai_draft_auto_badge')) + '</span>' : '') +
    '<span class="delivery-to"><span class="muted small">' + esc(t('delivery_recipient')) + ':</span> ' + deliveryRecipient(it) + '</span>' +
    '</div><span class="muted small nowrap">' + esc(when) + '</span></div>' +
    body + (actions ? '<div class="row delivery-actions">' + actions + '</div>' : '') + details + '</div>';
}

function deliveriesHTML() {
  const all = deliveryItems();
  const tab = S.data.deliveryTab || 'needs';
  const tabs = [
    { id: 'needs', label: t('delivery_tab_needs') },
    { id: 'queue', label: t('delivery_tab_queue') },
    { id: 'sent', label: t('delivery_tab_sent') },
    { id: 'errors', label: t('delivery_tab_errors') },
    { id: 'all', label: t('delivery_tab_all') },
  ];
  let tabBar = '<div class="tabs delivery-tabs">';
  for (const tb of tabs) {
    const cnt = tb.id === 'all' ? all.length : all.filter(it => deliveryTabOf(it.status, it.kind) === tb.id).length;
    tabBar += '<button type="button" class="' + (tab === tb.id ? 'active' : '') + '" data-action="delivery-tab" data-tab="' + tb.id + '">' +
      esc(tb.label) + ' <span class="tab-count">' + esc(cnt) + '</span></button>';
  }
  tabBar += '</div>';
  const list = tab === 'all' ? all : all.filter(it => deliveryTabOf(it.status, it.kind) === tab);
  const pg = pageSlice('deliveries', list);
  const cards = pg.items.map(it => deliveryCardHTML(it, tab)).join('');
  return '<div class="panel"><h2>' + esc(t('deliveries_title')) + '</h2>' +
    '<p class="muted small">' + esc(t('deliveries_hint')) + '</p>' + tabBar +
    (cards ? '<div class="delivery-list">' + cards + '</div>' + pagerHTML('deliveries', pg) : '<div class="empty-state"><p class="muted">' + esc(t('delivery_empty')) + '</p></div>') + '</div>';
}

function exportsHTML() {
  const list = S.data.exports || [];
  const pg = pageSlice('exports', list);
  let rows = '';
  for (const e of pg.items) {
    rows += '<tr><td class="mono">' + esc(e.id) + '</td><td>' + esc(e.format) + '<div class="muted">' + esc((e.chat_ids || []).join(', ')) + '</div></td>' +
      '<td><span class="badge ' + (e.status === 'completed' ? 'ok' : '') + '">' + esc(e.status) + '</span></td>' +
      '<td>' + esc(e.size_bytes || 0) + ' B</td><td class="muted">' + esc(fmtTime(e.created_at)) + '</td>' +
      '<td>' + (e.status === 'completed' ? '<button class="small" data-action="export-download" data-id="' + esc(e.id) + '">' + esc(t('download')) + '</button> ' : '') +
      (e.status === 'queued' || e.status === 'pending_approval' ? '<button class="secondary small" data-action="export-cancel" data-id="' + esc(e.id) + '">' + esc(t('cancel')) + '</button> ' : '') +
      '<button class="danger small" data-action="export-delete" data-id="' + esc(e.id) + '">' + esc(t('delete')) + '</button></td></tr>';
  }
  let accOpts = '';
  const accounts = S.data.accounts || [];
  for (const a of accounts) accOpts += '<option value="' + esc(a.id) + '">' + esc(a.name + ' (' + a.id + ')') + '</option>';
  return '<div class="panel"><h2>' + esc(t('create_export')) + '</h2><form data-form="export-create" class="row form-row">' +
    '<div class="field"><label>' + esc(t('account')) + '</label><select name="account_id">' + accOpts + '</select></div>' +
    '<div class="field"><label>' + esc(t('chat')) + ' IDs (comma)</label><input name="chat_ids" placeholder="chat-work" required></div>' +
    '<div class="field"><label>' + esc(t('format')) + '</label><select name="format"><option>json</option><option>jsonl</option><option>csv</option><option>txt</option><option>markdown</option><option>html</option></select></div>' +
    '<button type="submit">' + esc(t('create_export')) + '</button></form></div>' +
    '<div class="panel"><h2>' + esc(t('exports')) + '</h2>' +
    (rows ? '<div class="table-wrap"><table><tr><th>' + esc(t('access_col_id')) + '</th><th>' + esc(t('exports_col_format')) + '</th><th>' + esc(t('status')) + '</th><th>' + esc(t('size_label')) + '</th><th>' + esc(t('created_label')) + '</th><th></th></tr>' + rows + '</table></div>' + pagerHTML('exports', pg) : '<p class="muted">' + esc(t('empty')) + '</p>') + '</div>';
}

