function clientsHTML() {
  const list = S.data.clients || [];
  const listPg = pageSlice('clients', list);
  let clientCards = '';
  for (const c of listPg.items) {
    const link = oauthLinkFor(c.id);
    const active = c.id === S.clientId;
    const oauthBadge = link.names.length ? '<span class="badge">OAuth: ' + esc(link.names.join(', ')) + '</span>' : '';
    clientCards += '<button type="button" class="client-card' + (active ? ' selected' : '') + '" data-action="client-pick" data-id="' + esc(c.id) + '">' +
      '<span class="client-card-head"><b>' + esc(c.name) + '</b>' +
      '<span class="badge ' + (c.enabled ? 'ok' : 'danger') + '">' + esc(c.enabled ? t('enabled') : t('disabled')) + '</span></span>' +
      '<span class="mono muted">' + esc(c.id) + '</span>' +
      '<span class="badge">' + esc(t('profile')) + ': ' + esc((c.policy && c.policy.profile) || '') + '</span>' +
      oauthBadge +
      '</button>';
  }
  let profiles = '';
  const prof = (S.meta && S.meta.profiles) || {};
  for (const k of Object.keys(prof)) profiles += '<option value="' + esc(k) + '">' + esc(k) + '</option>';

  let detail = '<div class="empty-state"><p class="muted">' + esc(t('select_client_hint')) + '</p></div>';
  const c = list.find(x => x.id === S.clientId);
  if (c) {
    const p = c.policy || {};
    const granted = clientGrantedChats(c);
    const grantIDs = Object.keys(granted);
    const grantPg = pageSlice('clientGrants', grantIDs);
    let grants = '';
    for (const chatID of grantPg.items) {
      const perms = granted[chatID];
      const lvl = detectChatLevel(perms);
      grants += '<tr><td><b>' + esc(chatID) + '</b></td><td><span class="badge">' + esc(levelText(lvl)) + '</span></td>' +
        '<td><button class="danger small" data-action="client-remove-access" data-chat="' + esc(chatID) + '">' + esc(t('remove')) + '</button></td></tr>';
    }
    if (!grants) grants = '<tr><td colspan="3" class="muted">' + esc(t('no_client_grants_hint')) + '</td></tr>';

    const w = S.wizard;
    const selectedCount = Object.keys(w.selected || {}).filter(k => w.selected[k]).length;

    let presets = '';
    const presetDefs = [
      { level: 'read_only', icon: '👁' },
      { level: 'read_send', icon: '💬' },
      { level: 'read_write', icon: '✍️' },
      { level: 'none', icon: '🚫' },
      { level: 'custom', icon: '⚙️' },
    ];
    for (const pr of presetDefs) {
      presets += '<button type="button" class="preset-card' + (w.level === pr.level ? ' selected' : '') + '" data-action="wizard-preset" data-level="' + esc(pr.level) + '">' +
        '<span class="preset-icon">' + pr.icon + '</span>' +
        '<b>' + esc(t('preset_' + pr.level)) + '</b>' +
        '<small class="muted">' + esc(t('preset_' + pr.level + '_hint')) + '</small></button>';
    }

    const chatListHTML = wizardChatListHTML();
    const customHTML = w.level === 'custom' ? wizardCustomPermsHTML() : '';

    const wizard = '<div class="panel wizard"><div class="row spread"><div><h2>' + esc(t('client_wizard')) + '</h2>' +
      '<p class="muted">' + esc(t('client_wizard_hint')) + '</p></div>' +
      '<button class="secondary small" data-action="wizard-refresh-chats"' + (S.data.wizardLoading ? ' disabled' : '') + '>' + esc(t('wizard_refresh_chats')) + '</button></div>' +

      '<div class="wizard-step"><div class="step-num">1</div><div class="wizard-step-body"><h3>' + esc(t('wizard_step_chats')) + '</h3>' +
      '<div class="row wizard-chat-tools">' +
      '<input id="wizard-filter" class="grow" type="search" placeholder="' + esc(t('wizard_chat_search')) + '" value="' + esc(w.filter || '') + '">' +
      '<button type="button" class="secondary small" data-action="wizard-select-all">' + esc(t('wizard_select_all')) + '</button>' +
      '<button type="button" class="secondary small" data-action="wizard-clear">' + esc(t('wizard_clear')) + '</button>' +
      '</div>' +
      '<div id="wizard-chat-list" class="wizard-chat-grid">' + chatListHTML + '</div>' +
      '<div class="row wizard-manual">' +
      '<input id="wizard-manual" class="grow mono" placeholder="' + esc(t('wizard_manual_placeholder')) + '" value="' + esc(w.manual || '') + '">' +
      '<button type="button" class="secondary small" data-action="wizard-add-manual">' + esc(t('wizard_add_manual')) + '</button>' +
      '</div></div></div>' +

      '<div class="wizard-step"><div class="step-num">2</div><div class="wizard-step-body"><h3>' + esc(t('wizard_step_rights')) + '</h3>' +
      '<div class="preset-grid">' + presets + '</div>' + customHTML + '</div></div>' +

      '<div class="wizard-actions">' +
      '<span id="wizard-selected-count" class="muted">' + esc(t('wizard_selected')) + ': ' + selectedCount + '</span>' +
      '<button type="button" data-action="wizard-apply" data-client="' + esc(c.id) + '"' + (w.busy || !selectedCount ? ' disabled' : '') + '>' +
      esc(w.busy ? t('applying') : t('wizard_apply')) + '</button></div></div>';

    const link = oauthLinkFor(c.id);
    let oauthHTML = '';
    if (link.names.length || link.grants.length || link.consents.length) {
      let gRows = '';
      for (const g of link.grants) {
        gRows += '<tr><td>' + esc(g.kind) + '</td><td>' + esc(g.scope || '') + '</td>' +
          '<td>' + (g.expires_at ? esc(fmtTime(g.expires_at)) : '—') + '</td>' +
          '<td>' + (g.revoked ? '<span class="badge danger">' + esc(t('revoked')) + '</span>' : '<span class="badge ok">' + esc(t('enabled')) + '</span>') + '</td>' +
          '<td>' + (g.revoked ? '' : '<button class="danger small" data-action="access-grant-revoke" data-id="' + esc(g.id) + '">' + esc(t('access_revoke_grant')) + '</button>') + '</td></tr>';
      }
      let cRows = '';
      for (const co of link.consents) {
        cRows += '<tr><td>' + esc(co.client_name || co.client_id) + '</td><td>' + esc(co.subject) + '</td>' +
          '<td>' + esc(fmtTime(co.updated_at || co.created_at)) + '</td>' +
          '<td><button class="danger small" data-action="access-consent-delete" data-client="' + esc(co.client_id) + '" data-subject="' + esc(co.subject) + '" data-resource="' + esc(co.resource || '') + '">' + esc(t('access_revoke_consent')) + '</button></td></tr>';
      }
      oauthHTML = '<div class="panel panel-sub"><h3>' + esc(t('clients_oauth_title')) + '</h3>' +
        '<p class="muted">' + esc(t('clients_oauth_hint')) + '</p>' +
        '<div>' + esc(t('clients_oauth_client')) + ': <b>' + esc(link.names.join(', ') || '—') + '</b></div>' +
        (gRows ? '<h3>' + esc(t('access_col_grants')) + '</h3><div class="table-wrap"><table><tr><th>' + esc(t('access_col_kind')) + '</th><th>' + esc(t('access_col_scope')) + '</th><th>' + esc(t('access_counter')) + '</th><th>' + esc(t('status')) + '</th><th></th></tr>' + gRows + '</table></div>' : '') +
        (cRows ? '<h3>' + esc(t('access_consents')) + '</h3><div class="table-wrap"><table><tr><th>' + esc(t('clients_oauth_client')) + '</th><th>' + esc(t('access_col_user')) + '</th><th>' + esc(t('access_counter')) + '</th><th></th></tr>' + cRows + '</table></div>' : '') +
        '<div class="row"><button class="secondary small" data-action="nav" data-view="access">' + esc(t('clients_oauth_manage')) + '</button></div></div>';
    } else if ((S.data.oauthClients || []).length) {
      oauthHTML = '<p class="muted">' + esc(t('clients_oauth_none')) + '</p>';
    }

    detail = '<div class="row mb10"><h2 class="flush">' + esc(c.name) + '</h2>' +
      '<span class="badge mono">' + esc(c.id) + '</span>' +
      '<span class="badge ' + (c.enabled ? 'ok' : 'danger') + '">' + (c.enabled ? esc(t('enabled')) : esc(t('disabled'))) + '</span>' +
      (link.names.length ? '<span class="badge">OAuth: ' + esc(link.names.join(', ')) + '</span>' : '') +
      '<button class="secondary small" data-action="client-rotate">' + esc(t('rotate_token')) + '</button>' +
      '<button class="danger small" data-action="client-delete">' + esc(t('delete')) + '</button></div>' +
      '<div class="panel panel-sub"><h3>' + esc(t('base_policy')) + '</h3>' +
      '<div class="muted">' + esc(t('profile')) + ': ' + esc(p.profile || '') + ' · ' + esc(t('version')) + ': ' + esc(p.version || 1) + '</div>' +
      '<div class="muted">' + esc(t('allowed_chats')) + ': ' + esc(JSON.stringify(p.allowed_chats || [])) +
      ' · ' + esc(t('denied_chats')) + ': ' + esc(JSON.stringify(p.denied_chats || [])) + '</div>' +
      '<details><summary class="muted clickable">' + esc(t('base_policy_json')) + '</summary><pre class="json">' + esc(JSON.stringify(p, null, 2)) + '</pre></details></div>' +
      oauthHTML +
      '<h3>' + esc(t('grants_current')) + '</h3>' +
      '<div class="table-wrap"><table><tr><th>' + esc(t('chat')) + '</th><th>' + esc(t('access_level')) + '</th><th></th></tr>' + grants + '</table></div>' + pagerHTML('clientGrants', grantPg) +
      '<p class="muted">' + esc(t('grants_remove_hint')) + '</p>' +
      wizard;
  }

  return '<div class="panel"><h2>' + esc(t('add_client')) + '</h2><form data-form="client-add" class="row form-row">' +
    '<div class="field"><label>' + esc(t('name')) + '</label><input name="name" placeholder="' + esc(t('client_name_placeholder')) + '" required></div>' +
    '<div class="field"><label>' + esc(t('profile')) + '</label><select name="profile">' + profiles + '</select></div>' +
    '<button type="submit" class="self-end">' + esc(t('create')) + '</button></form>' +
    '<p class="muted">' + esc(t('client_create_hint')) + '</p></div>' +
    '<div class="panel">' + (list.length ? '<div class="row mb10"><div class="field grow"><label>' + esc(t('clients')) + ' (' + list.length + ')</label>' +
    '<div class="client-grid">' + clientCards + '</div>' + pagerHTML('clients', listPg) +
    '<p class="muted">' + esc(t('clients_pick_hint')) + '</p></div>' +
    '<button class="secondary small self-start" data-action="clients-refresh">' + esc(t('clients_refresh')) + '</button></div>' + detail : '<div class="empty-state"><p class="muted">' + esc(t('empty')) + '</p></div>') + '</div>';
}

