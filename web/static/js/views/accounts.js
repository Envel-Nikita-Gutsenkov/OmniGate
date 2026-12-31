
function accountsHTML() {
  const list = S.data.accounts || [];
  const listPg = pageSlice('accountsList', list);
  let rows = '';
  for (const a of listPg.items) {
    rows += '<tr><td>' + esc(a.name) + '<div class="muted mono">' + esc(a.id) + '</div></td>' +
      '<td>' + esc(a.messenger) + '</td>' +
      '<td><span class="badge">' + esc(a.status) + ' / ' + esc(a.auth_state) + '</span></td>' +
      '<td class="muted">' + esc(fmtTime(a.created_at)) + '</td>' +
      '<td><div class="row">' +
      '<button class="secondary small" data-action="account-restart" data-id="' + esc(a.id) + '">' + esc(t('restart')) + '</button>' +
      '<button class="secondary small" data-action="account-logout" data-id="' + esc(a.id) + '">' + esc(t('logout_account')) + '</button>' +
      '<button class="danger small" data-action="account-delete" data-id="' + esc(a.id) + '">' + esc(t('delete')) + '</button>' +
      '</div></td></tr>';
  }
  const messengers = ((S.meta && S.meta.messengers) || ['telegram', 'viber', 'vk']).filter(m => m !== 'mock');
  let opts = '';
  for (const m of messengers) opts += '<option value="' + esc(m) + '">' + esc(m) + '</option>';

  const tabs = [
    ['list', 'accounts_tab_list'],
    ['tg', 'accounts_tab_tg'],
    ['viber', 'accounts_tab_viber'],
    ['vk', 'accounts_tab_vk'],
    ['secretary', 'accounts_tab_secretary'],
  ];
  let tab = S.accountsTab || 'list';
  if (tab !== 'add' && !tabs.some(x => x[0] === tab)) tab = 'list';
  let tabButtons = '';
  for (const [key, label] of tabs) {
    tabButtons += '<button type="button" class="accounts-tab' + (tab === key ? ' active' : '') + '" data-action="accounts-tab" data-tab="' + key + '">' + esc(t(label)) + '</button>';
  }
  const addButton = '<button type="button" class="accounts-add-btn' + (tab === 'add' ? ' active' : '') + '" data-action="accounts-tab" data-tab="add">+ ' + esc(t('accounts_tab_add')) + '</button>';

  let body = '';
  if (tab === 'list') {
    body = '<div class="panel"><h2>' + esc(t('accounts')) + '</h2>' +
      (rows ? '<div class="table-wrap"><table><tr><th>' + esc(t('name')) + '</th><th>' + esc(t('messenger')) + '</th><th>' + esc(t('status')) + '</th><th>' + esc(t('created_label')) + '</th><th></th></tr>' + rows + '</table></div>' + pagerHTML('accountsList', listPg) : '<p class="muted">' + esc(t('empty')) + '</p>') + '</div>';
  } else if (tab === 'tg') {
    body = telegramManagerPanel();
  } else if (tab === 'viber') {
    body = viberManagerPanel();
  } else if (tab === 'vk') {
    body = vkManagerPanel();
  } else if (tab === 'secretary') {
    body = telegramSecretaryPanel();
  } else if (tab === 'add') {
    body = '<div class="panel"><h2>' + esc(t('add_account')) + '</h2><form data-form="account-add" class="row form-row">' +
      '<div class="field"><label>' + esc(t('messenger')) + '</label><select name="messenger">' + opts + '</select></div>' +
      '<div class="field"><label>' + esc(t('name')) + '</label><input name="name" required></div>' +
      '<div class="field grow"><label>' + esc(t('config_json')) + '</label><input name="config" placeholder=\'{"bot_token":"..."}\'></div>' +
      '<button type="submit">' + esc(t('add_account')) + '</button></form>' +
      '<p class="muted">' + esc(t('tg_new_flow')) + '</p></div>';
  }
  return '<div class="panel accounts-tabs"><div class="row spread wrap accounts-tab-row">' +
    '<div class="row accounts-tab-list">' + tabButtons + '</div>' + addButton + '</div></div>' + body;
}

function periodRange(period) {
  const now = new Date();
  const start = new Date(now.getTime());
  if (period === 'today') {
    start.setUTCHours(0, 0, 0, 0);
  } else if (period === 'yesterday') {
    start.setUTCHours(0, 0, 0, 0);
    start.setUTCDate(start.getUTCDate() - 1);
    return { from: start.toISOString(), to: new Date(start.getTime() + 86400000).toISOString() };
  } else if (period === 'last_24h') {
    start.setTime(now.getTime() - 24 * 3600 * 1000);
  } else if (period === 'last_7_days') {
    start.setTime(now.getTime() - 7 * 24 * 3600 * 1000);
  } else if (period === 'last_30_days') {
    start.setTime(now.getTime() - 30 * 24 * 3600 * 1000);
  } else {
    return {};
  }
  return { from: start.toISOString() };
}

function chatsQuery(refresh) {
  const f = S.chatFilter || {};
  const p = new URLSearchParams();
  p.set('limit', '100');
  if (f.kind) p.set('kind', f.kind);
  if (f.query) p.set('query', f.query);
  if (f.unread) p.set('unread_only', 'true');
  if (f.excludeArchived) p.set('exclude_archived', 'true');
  if (refresh) p.set('refresh', 'true');
  return p.toString();
}

function messagesQuery(refresh, beforeId) {
  const f = S.msgFilter || {};
  const p = new URLSearchParams();
  p.set('limit', '50');
  if (beforeId) p.set('before_id', beforeId);
  if (f.query) p.set('query', f.query);
  const r = periodRange(f.period || '');
  if (r.from) p.set('date_from', r.from);
  if (r.to) p.set('date_to', r.to);
  if (refresh) p.set('refresh', 'true');
  return p.toString();
}

function chatInitial(title) {
  const s = String(title || '?').trim();
  return s ? s.slice(0, 1).toUpperCase() : '?';
}

function chatsHTML() {
  const accounts = S.data.accounts || [];
  if (!accounts.length) return '<div class="panel"><h2>' + esc(t('chats')) + '</h2><p class="muted">' + esc(t('empty')) + '</p></div>';
  let accOpts = '';
  for (const a of accounts) {
    accOpts += '<option value="' + esc(a.id) + '" ' + (a.id === S.accountId ? 'selected' : '') + '>' + esc(a.name + ' (' + a.messenger + ')') + '</option>';
  }
  const chats = S.data.chats || [];
  const chatsPg = pageSlice('fileChats', chats);
  let chatItems = '';
  for (const c of chatsPg.items) {
    const active = c.id === S.chatId;
    const unread = Number(c.unread_count || 0);
    chatItems += '<button type="button" class="chat-item' + (active ? ' active' : '') + '" data-action="chat-select" data-id="' + esc(c.id) + '">' +
      '<span class="chat-avatar">' + esc(chatInitial(c.title || c.id)) + '</span>' +
      '<span class="chat-item-body"><span class="chat-item-title">' + esc(c.title || c.id) +
      (c.kind && c.kind !== 'private' ? ' <span class="badge">' + esc(c.kind) + '</span>' : '') + '</span>' +
      '<span class="chat-item-meta mono">' + esc(c.id) + '</span></span>' +
      (unread > 0 ? '<span class="chat-unread" title="' + esc(t('filter_unread')) + '">' + esc(unread) + '</span>' : '') +
      '</button>';
  }
  let msgHTML = '<div class="chat-empty"><p class="muted">' + esc(t('select_chat')) + '</p></div>';
  let composeHTML = '';
  if (S.chatId) {
    const msgs = S.data.messages || [];
    const curChat = chats.find(c => c.id === S.chatId);
    let items = '';
    for (const m of msgs) {
      const accID = m.account_id || S.accountId || '';
      let attHTML = '';
      for (const att of (m.attachments || [])) {
        const url = '/api/accounts/' + encodeURIComponent(accID) + '/chats/' + encodeURIComponent(S.chatId) +
          '/messages/' + encodeURIComponent(m.id) + '/attachments/' + encodeURIComponent(att.id);
        const isImg = String(att.mime_type || '').indexOf('image/') === 0;
        const name = att.file_name || att.id;
        const dl = '<button class="secondary small" data-action="attachment-download" data-url="' + esc(url) + '" data-name="' + esc(name) + '">' + esc(t('viber_download')) + '</button>';
        const fileChip = '<span class="file-chip">📎 ' + esc(name) + (att.size_bytes ? ' · ' + esc(fmtBytes(att.size_bytes)) : '') + '</span>';
        if (isImg) {
          attHTML += '<div class="att-row att-image"><div class="att-image-box">' +
            '<img class="att-thumb" loading="lazy" alt="" src="' + esc(url + '?inline=1') + '">' +
            '<div class="att-image-fallback"><span>🖼</span><span>' + esc(t('image_unavailable')) + '</span></div></div>' +
            '<div class="att-row">' + fileChip + dl + '</div></div>';
        } else {
          attHTML += '<div class="att-row">' + fileChip + dl + '</div>';
        }
      }
      const out = !!m.is_outgoing;
      const sender = m.sender_name || m.sender_id || (out ? t('viber_send') : '');
      items += '<div class="msg-row' + (out ? ' outgoing' : '') + '"><div class="msg-bubble">' +
        '<div class="msg-meta">' + (sender ? '<b>' + esc(sender) + '</b> · ' : '') + esc(fmtTime(m.date)) + ' · #' + esc(m.id) +
        (out ? ' <span class="badge ok">OUT</span>' : '') + '</div>' +
        (m.text ? '<div class="msg-text">' + esc(m.text || '') + '</div>' : '') +
        (attHTML ? '<div class="att-list">' + attHTML + '</div>' : '') + '</div></div>';
    }
    if (!items) items = '<div class="chat-empty"><p class="muted">' + esc(t('empty')) + '</p></div>';
    const meta = S.data.messagesMeta || {};
    const mf = S.msgFilter || {};
    const periodOpts = [['', 'period_all'], ['today', 'period_today'], ['yesterday', 'period_yesterday'],
      ['last_24h', 'period_24h'], ['last_7_days', 'period_7d'], ['last_30_days', 'period_30d']]
      .map(([v, k]) => '<option value="' + v + '" ' + ((mf.period || '') === v ? 'selected' : '') + '>' + esc(t(k)) + '</option>').join('');
    msgHTML = '<div class="chat-thread-head">' +
      '<div class="chat-thread-title"><b>' + esc((curChat && curChat.title) || S.chatId) + '</b>' +
      '<span class="muted small mono">' + esc(S.chatId) + '</span></div>' +
      '<div class="row chat-thread-actions">' +
      '<span class="badge">' + esc(meta.freshness || '') + ' / ' + esc(meta.source || '') + '</span>' +
      '<span class="badge">' + esc(t('messages')) + ': ' + esc(msgs.length) + '</span>' +
      '<button class="secondary small" data-action="chat-refresh">' + esc(t('refresh')) + '</button>' +
      '<button class="secondary small" data-action="chat-mark-read">' + esc(t('mark_read')) + '</button>' +
      '<button class="danger small" data-action="chat-delete" data-title="' + esc((curChat && curChat.title) || S.chatId) + '">' + esc(t('chat_delete')) + '</button></div></div>' +
      '<form data-form="messages-filter" class="row form-row mb10">' +
      '<div class="field"><label>' + esc(t('msg_period')) + '</label><select name="period">' + periodOpts + '</select></div>' +
      '<div class="field"><label>' + esc(t('msg_search')) + '</label><input name="query" value="' + esc(mf.query || '') + '"></div>' +
      '<button type="submit" class="secondary small">' + esc(t('filter_apply')) + '</button></form>' +
      '<div class="messages chat-thread-scroll">' + items + '</div>' +
      (meta.has_more && msgs.length
        ? '<div class="row mt10"><button class="secondary small" data-action="chat-load-older"' + (S.data.messagesLoadingOlder ? ' disabled' : '') + '>' + esc(S.data.messagesLoadingOlder ? t('loading') : t('chat_load_older')) + '</button></div>'
        : (msgs.length ? '<p class="muted small">' + esc(t('chat_history_end')) + '</p>' : ''));
    const acc = accounts.find(a => a.id === S.accountId);
    if (acc && ((acc.messenger === 'viber-local' && acc.auth_state === 'ready') ||
      (isPersonalTelegram(acc) && acc.auth_state === 'ready') ||
      (acc.messenger === 'vk' && acc.auth_state === 'ready'))) {
      const textOnly = acc.messenger === 'vk';
      composeHTML = '<form class="compose chat-compose" data-form="chat-send" data-account="' + esc(acc.id) + '" data-chat="' + esc(S.chatId) + '">' +
        '<textarea name="text" placeholder="' + esc(t('viber_send_placeholder')) + '"></textarea>' +
        '<div class="row chat-compose-row">' +
        (textOnly ? '' : '<label class="file-chip"><input type="file" name="file" accept="image/png,image/jpeg,image/gif,image/webp"><span>' + esc(t('viber_attach')) + '</span></label>') +
        '<button type="submit">' + esc(t('viber_send')) + '</button>' +
        '</div></form>';
    }
  }
  const f = S.chatFilter || {};
  const kindOpts = [['', 'filter_any'], ['private', 'filter_private'], ['group', 'filter_group'], ['channel', 'filter_channel']]
    .map(([v, k]) => '<option value="' + v + '" ' + ((f.kind || '') === v ? 'selected' : '') + '>' + esc(t(k)) + '</option>').join('');
  return '<div class="panel"><div class="row"><div class="field maxw420"><label>' + esc(t('accounts')) + '</label>' +
    '<select data-action="chat-account">' + accOpts + '</select></div>' +
    '<button data-action="chats-refresh">' + esc(t('refresh')) + '</button></div>' +
    '<form data-form="chat-filter" class="row form-row">' +
    '<div class="field"><label>' + esc(t('filter_kind')) + '</label><select name="kind">' + kindOpts + '</select></div>' +
    '<div class="field"><label>' + esc(t('filter_query')) + '</label><input name="query" value="' + esc(f.query || '') + '"></div>' +
    '<label class="row gap6"><input type="checkbox" name="unread" ' + (f.unread ? 'checked' : '') + '> ' + esc(t('filter_unread')) + '</label>' +
    '<label class="row gap6"><input type="checkbox" name="exclude_archived" ' + (f.excludeArchived ? 'checked' : '') + '> ' + esc(t('filter_hide_archived')) + '</label>' +
    '<button type="submit" class="secondary small">' + esc(t('filter_apply')) + '</button>' +
    '<button type="button" class="secondary small" data-action="chats-filter-reset">' + esc(t('filter_reset')) + '</button></form></div>' +
    '<div class="panel split chats-layout"><div class="chats-pane"><h3>' + esc(t('chats')) + '</h3><div class="chat-list chat-items">' + (chatItems || '<p class="muted">' + esc(t('empty')) + '</p>') + '</div>' + pagerHTML('fileChats', chatsPg) + '</div>' +
    '<div class="chat-main"><h3>' + esc(t('messages')) + '</h3>' + msgHTML + composeHTML + '</div></div>';
}

function clientGrantedChats(c) {
  const p = (c && c.policy) || {};
  const cp = p.chat_permissions || {};
  const out = {};
  for (const id of Object.keys(cp)) out[id] = cp[id] || {};
  for (const id of (p.allowed_chats || [])) if (!out[id]) out[id] = {};
  return out;
}

function wizardChatListHTML() {
  const w = S.wizard;
  const all = S.data.wizardChats || [];
  const filter = String(w.filter || '').trim().toLowerCase();
  const c = (S.data.clients || []).find(x => x.id === S.clientId);
  const granted = clientGrantedChats(c);
  const rows = all.filter(ch => {
    if (!filter) return true;
    if (String(ch.id).toLowerCase().includes(filter)) return true;
    if (String(ch.title || '').toLowerCase().includes(filter)) return true;
    return (ch.accounts || []).some(a => String(a).toLowerCase().includes(filter));
  });
  if (S.data.wizardLoading) return '<p class="muted">' + esc(t('wizard_loading_chats')) + '</p>';
  if (S.data.wizardError) return '<p class="muted">' + esc(S.data.wizardError) + '</p>';
  if (!all.length) return '<div class="empty-state"><p class="muted">' + esc(t('wizard_no_chats')) + '</p>' +
    '<button class="secondary small" data-action="wizard-refresh-chats">' + esc(t('wizard_refresh_chats')) + '</button></div>';
  if (!rows.length) return '<p class="muted">' + esc(t('empty')) + '</p>';
  let html = '';
  for (const ch of rows) {
    const checked = !!w.selected[ch.id];
    const cur = Object.prototype.hasOwnProperty.call(granted, ch.id);
    const curLabel = cur ? levelText(detectChatLevel(granted[ch.id])) : '';
    const accs = (ch.accounts || []).join(', ');
    html += '<label class="chat-check' + (checked ? ' selected' : '') + '">' +
      '<input type="checkbox" data-action="wizard-chat" data-chat="' + esc(ch.id) + '" ' + (checked ? 'checked' : '') + '>' +
      '<span class="chat-check-body"><b>' + esc(ch.title || ch.id) + '</b>' +
      '<span class="muted mono">' + esc(ch.id) + '</span>' +
      (accs ? '<span class="muted chat-accounts">' + esc(accs) + '</span>' : '') +
      (cur ? '<span class="badge ok">' + esc(t('wizard_current')) + ': ' + esc(curLabel) + '</span>' : '') +
      '</span></label>';
  }
  return html;
}

function wizardCustomPermsHTML() {
  ensureWizardPerms();
  const perms = S.wizard.perms || {};
  let groups = '';
  for (const g of CHAT_PERM_GROUPS) {
    const ops = g.ops.filter(op => chatPermKeys().includes(op));
    if (!ops.length) continue;
    const allAllow = ops.every(op => perms[op] === 'allow');
    let opsHTML = '';
    for (const op of ops) {
      const checked = perms[op] === 'allow';
      opsHTML += '<label class="perm-op"><input type="checkbox" data-action="wizard-perm" data-perm="' + esc(op) + '" ' + (checked ? 'checked' : '') + '>' +
        '<span class="mono">' + esc(op) + '</span></label>';
    }
    groups += '<div class="perm-group"><label class="perm-group-head"><input type="checkbox" data-action="wizard-group" data-group="' + esc(g.key) + '" ' + (allAllow ? 'checked' : '') + '>' +
      '<span><b>' + esc(t('group_' + g.key)) + '</b><small class="muted">' + esc(t('group_' + g.key + '_hint')) + '</small></span></label>' +
      '<div class="perm-advanced">' + opsHTML + '</div></div>';
  }
  return '<div class="wizard-custom"><h3>' + esc(t('custom_groups')) + '</h3>' + groups + '</div>';
}

