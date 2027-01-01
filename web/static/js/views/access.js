function accessHTML() {
  const ps = S.data.publicStatus || {};
  const pub = ps.public || {};
  const oa = ps.oauth || {};
  const ep = ps.endpoints || {};
  const relay = ps.relay || {};
  let h = '<div class="panel"><h2>' + esc(t('access_title')) + '</h2><p class="muted">' + esc(t('access_hint')) + '</p>' +
    '<div class="access-status-grid">' +
    '<div class="access-status-card"><span class="muted small">' + esc(t('access_public_status')) + '</span><div class="access-status-value">' + badge(!!pub.enabled, pub.enabled ? t('enabled') : t('disabled')) + '</div>' +
    (pub.url ? '<div class="mono small">' + esc(pub.url) + '</div>' : '') + '</div>' +
    '<div class="access-status-card"><span class="muted small">' + esc(t('access_oauth_status')) + '</span><div class="access-status-value">' + badge(!!oa.enabled, oa.enabled ? t('enabled') : t('disabled')) + '</div>' +
    (oa.enabled ? '<div class="muted small">' + esc(t('access_oauth_counts').replace('%d', String((S.data.oauthClients || []).length)).replace('%g', String((S.data.oauthGrants || []).length))) + '</div>' : '') + '</div>' +
    '<div class="access-status-card"><span class="muted small">' + esc(t('access_relay')) + '</span><div class="access-status-value">' + badge(!!relay.enabled, relay.enabled ? t('enabled') : t('disabled')) + '</div></div>' +
    '</div>';
  if (!pub.enabled) h += '<div class="notice">' + esc(t('access_public_disabled')) + '</div>';
  if (pub.enabled && !oa.enabled) h += '<div class="notice">' + esc(t('access_oauth_disabled')) + '</div>';
  h += '<p class="muted small">' + esc(t('access_env_hint')) + '</p></div>';

  h += '<div class="panel"><h2>' + esc(t('access_chatgpt_title')) + '</h2>' +
    '<p class="muted">' + esc(t('access_chatgpt_hint')) + '</p>' +
    (ep.mcp
      ? '<div class="endpoint-box access-endpoint-primary"><div class="endpoint-label">' + esc(t('access_mcp_endpoint')) + '</div>' +
        '<div class="endpoint-value"><code>' + esc(ep.mcp) + '</code>' + copyButton(ep.mcp, t('access_copy_url')) + '</div></div>'
      : '<div class="notice">' + esc(t('access_no_endpoint')) + '</div>') +
    '<details class="sec-details access-endpoints" open><summary>' + esc(t('access_how_connect')) + '</summary>' +
    '<ol class="access-steps">' +
    '<li>' + esc(t('access_step_1')) + '</li>' +
    '<li>' + esc(t('access_step_2')) + '</li>' +
    '<li>' + esc(t('access_step_3')) + '</li>' +
    '<li>' + esc(t('access_step_4')) + '</li>' +
    '</ol></details>' +
    '<details class="sec-details access-endpoints"><summary>' + esc(t('access_endpoint_more')) + '</summary>' +
    urlRow(t('access_metadata'), ep.metadata) +
    urlRow(t('access_authorization'), ep.authorization) +
    urlRow(t('access_token_endpoint'), ep.token) +
    urlRow(t('access_protected_resource'), ep.protected_resource) +
    urlRow(t('access_registration'), ep.registration) +
    '</details></div>';

  if (oa.enabled) {
    const of = S.data.oauthFilters || (S.data.oauthFilters = { clientQuery: '', grantStatus: 'active', grantQuery: '', consentQuery: '' });
    const norm = (v) => String(v || '').toLowerCase();
    const hasQuery = (q, fields) => !q || fields.some(v => norm(v).includes(norm(q)));
    const clientName = (id) => {
      const hit = (S.data.oauthClients || []).find(c => c.id === id);
      return hit ? hit.name : id;
    };

    const allClients = S.data.oauthClients || [];
    const clients = allClients.filter(cl => hasQuery(of.clientQuery, [cl.name, cl.id, (cl.redirect_uris || []).join(' ')]));
    const clientPg = pageSlice('oauthClients', clients);
    let clientCards = '';
    for (const cl of clientPg.items) {
      const uris = (cl.redirect_uris || []);
      clientCards += '<div class="oauth-client-card">' +
        '<div class="row spread oauth-card-head"><div><b>' + esc(cl.name) + '</b><div class="muted mono small">' + esc(cl.id) + '</div></div>' +
        '<div class="row gap6"><span class="badge">' + esc(cl.public ? t('access_client_type_public') : t('access_client_type_confidential')) + '</span>' +
        (cl.disabled ? badge(false, t('disabled')) : badge(true, t('enabled'))) + '</div></div>' +
        '<div class="oauth-card-meta"><div><span class="muted small">' + esc(t('access_redirect_uris')) + '</span>' +
        (uris.length ? uris.map(u => '<div class="mono small oauth-uri">' + esc(u) + '</div>').join('') : '<div class="muted small">—</div>') + '</div>' +
        '<div><span class="muted small">' + esc(t('access_last_used')) + '</span><div class="small">' + esc(cl.last_used_at ? fmtTime(cl.last_used_at) : '—') + '</div></div></div>' +
        '<div class="row gap6 oauth-card-actions">' +
        '<button class="secondary small" data-action="access-client-disable" data-id="' + esc(cl.id) + '" data-disabled="' + (cl.disabled ? 'false' : 'true') + '">' + esc(cl.disabled ? t('access_enable') : t('access_disable')) + '</button>' +
        '<button class="secondary small" data-action="access-client-revoke-all" data-id="' + esc(cl.id) + '">' + esc(t('access_revoke_all')) + '</button>' +
        '<button class="danger small" data-action="access-client-delete" data-id="' + esc(cl.id) + '">' + esc(t('access_delete_client')) + '</button></div></div>';
    }
    h += '<div class="panel"><h2>' + esc(t('access_clients')) + '</h2><p class="muted">' + esc(t('access_clients_hint')) + '</p>' +
      (allClients.length ? '<div class="list-toolbar"><input id="oauth-filter-clientQuery" type="search" data-oauth-filter="clientQuery" placeholder="' + esc(t('access_search_placeholder')) + '" value="' + esc(of.clientQuery) + '">' +
        '<span class="muted small">' + esc(t('access_shown')) + ': ' + esc(clients.length) + ' / ' + esc(allClients.length) + '</span></div>' : '') +
      (clientCards ? '<div class="oauth-client-list">' + clientCards + '</div>' + pagerHTML('oauthClients', clientPg) : '<p class="muted">' + esc(allClients.length ? t('filter_no_results') : t('access_no_clients')) + '</p>') +
      '<details class="sec-details access-client-create"' + (allClients.length ? '' : ' open') + '><summary>' + esc(t('access_create_client')) + '</summary>' +
      '<form data-form="access-client-create" class="access-client-form">' +
      '<div class="access-client-fields">' +
      '<div class="field"><label>' + esc(t('access_client_name')) + '</label><input name="name" required minlength="1" maxlength="80"></div>' +
      '<div class="field"><label>' + esc(t('access_redirect_uris')) + '</label><textarea name="redirect_uris" rows="2" placeholder="https://chatgpt.com/connector_platform_oauth_redirect"></textarea><div class="muted">' + esc(t('access_redirect_hint')) + '</div></div>' +
      '</div>' +
      '<div class="access-client-actions">' +
      '<label class="check-inline"><input type="checkbox" name="public"> ' + esc(t('access_public_client')) + '</label>' +
      '<button type="submit">' + esc(t('access_create_client')) + '</button>' +
      '</div></form></details></div>';

    const allGrants = S.data.oauthGrants || [];
    const grantCounts = { all: allGrants.length, active: 0, revoked: 0 };
    for (const g of allGrants) { if (g.revoked) grantCounts.revoked++; else grantCounts.active++; }
    const grantStatus = grantCounts[of.grantStatus] !== undefined || of.grantStatus === 'all' ? of.grantStatus : 'active';
    const grants = allGrants.filter(g => {
      if (grantStatus === 'active' && g.revoked) return false;
      if (grantStatus === 'revoked' && !g.revoked) return false;
      return hasQuery(of.grantQuery, [g.id, g.kind, g.client_id, clientName(g.client_id), g.bound_client_id, clientName(g.bound_client_id), g.scope]);
    });
    const grantPg = pageSlice('oauthGrants', grants);
    let grantRows = '';
    for (const g of grantPg.items) {
      grantRows += '<tr><td class="mono">' + esc(g.id) + '</td><td>' + esc(g.kind) + '</td>' +
        '<td><div>' + esc(clientName(g.client_id)) + '</div><div class="mono muted small">' + esc(g.client_id || '') + '</div></td>' +
        '<td><div>' + esc(g.bound_client_id ? clientName(g.bound_client_id) : '—') + '</div>' + (g.bound_client_id ? '<div class="mono muted small">' + esc(g.bound_client_id) + '</div>' : '') + '</td>' +
        '<td>' + esc(g.scope || '') + '</td>' +
        '<td class="col-nowrap">' + esc(g.expires_at ? fmtTime(g.expires_at) : '—') + '</td>' +
        '<td>' + (g.revoked ? badge(false, t('revoked')) : badge(true, t('active'))) + '</td>' +
        '<td>' + (g.revoked ? '' : '<button class="danger small" data-action="access-grant-revoke" data-id="' + esc(g.id) + '">' + esc(t('access_revoke_grant')) + '</button>') + '</td></tr>';
    }
    const grantTabs = [
      { id: 'active', label: t('access_grant_active') },
      { id: 'revoked', label: t('access_grant_revoked') },
      { id: 'all', label: t('filter_all') },
    ];
    let grantTabsHTML = '<div class="tabs delivery-tabs">';
    for (const tb of grantTabs) {
      grantTabsHTML += '<button type="button" class="' + (grantStatus === tb.id ? 'active' : '') + '" data-action="oauth-grant-status" data-status="' + tb.id + '">' +
        esc(tb.label) + ' <span class="tab-count">' + esc(grantCounts[tb.id]) + '</span></button>';
    }
    grantTabsHTML += '</div>';
    h += '<div class="panel"><h2>' + esc(t('access_grants')) + '</h2><p class="muted">' + esc(t('access_grants_hint')) + '</p>' + grantTabsHTML +
      (allGrants.length ? '<div class="list-toolbar"><input id="oauth-filter-grantQuery" type="search" data-oauth-filter="grantQuery" placeholder="' + esc(t('access_search_placeholder')) + '" value="' + esc(of.grantQuery) + '">' +
        '<span class="muted small">' + esc(t('access_shown')) + ': ' + esc(grants.length) + ' / ' + esc(allGrants.length) + '</span></div>' : '') +
      (grantRows ? '<div class="table-wrap"><table><tr><th>' + esc(t('access_col_id')) + '</th><th>' + esc(t('access_col_kind')) + '</th><th>' + esc(t('access_col_client')) + '</th><th>' + esc(t('access_bound_client')) + '</th><th>' + esc(t('access_col_scope')) + '</th><th>' + esc(t('access_counter')) + '</th><th>' + esc(t('status')) + '</th><th></th></tr>' + grantRows + '</table></div>' + pagerHTML('oauthGrants', grantPg)
        : '<p class="muted">' + esc(allGrants.length ? t('filter_no_results') : t('access_no_grants')) + '</p>') + '</div>';

    const allConsents = S.data.oauthConsents || [];
    const consents = allConsents.filter(c => hasQuery(of.consentQuery, [c.client_name, c.client_id, c.subject, c.bound_client_id, clientName(c.bound_client_id), c.resource]));
    const consentPg = pageSlice('oauthConsents', consents);
    let consentRows = '';
    for (const c of consentPg.items) {
      consentRows += '<tr><td>' + esc(c.client_name || clientName(c.client_id)) + '</td><td>' + esc(c.subject) + '</td>' +
        '<td class="mono">' + esc(c.bound_client_id || '') + '</td><td class="mono">' + esc(c.resource || '') + '</td>' +
        '<td>' + esc(fmtTime(c.updated_at || c.created_at)) + '</td>' +
        '<td><button class="danger small" data-action="access-consent-delete" data-client="' + esc(c.client_id) + '" data-subject="' + esc(c.subject) + '" data-resource="' + esc(c.resource || '') + '">' + esc(t('access_revoke_consent')) + '</button></td></tr>';
    }
    h += '<div class="panel"><h2>' + esc(t('access_consents')) + '</h2>' +
      (allConsents.length ? '<div class="list-toolbar"><input id="oauth-filter-consentQuery" type="search" data-oauth-filter="consentQuery" placeholder="' + esc(t('access_search_placeholder')) + '" value="' + esc(of.consentQuery) + '">' +
        '<span class="muted small">' + esc(t('access_shown')) + ': ' + esc(consents.length) + ' / ' + esc(allConsents.length) + '</span></div>' : '') +
      (consentRows ? '<div class="table-wrap"><table><tr><th>' + esc(t('access_col_client')) + '</th><th>' + esc(t('access_col_user')) + '</th><th>' + esc(t('access_bound_client')) + '</th><th>' + esc(t('access_col_resource')) + '</th><th>' + esc(t('access_counter')) + '</th><th></th></tr>' + consentRows + '</table></div>' + pagerHTML('oauthConsents', consentPg)
        : '<p class="muted">' + esc(allConsents.length ? t('filter_no_results') : t('access_no_consents')) + '</p>') + '</div>';
  }

  const mods = S.data.modules || [];
  h += '<div class="panel"><h2>' + esc(t('access_modules')) + '</h2><p class="muted">' + esc(t('access_modules_hint')) + '</p>' +
    (mods.length ? mods.map(moduleCardHTML).join('') : '<p class="muted">' + esc(t('empty')) + '</p>') + '</div>';
  return h;
}

function moduleTestHTML(id) {
  const r = S.data.moduleTests && S.data.moduleTests[id];
  if (!r) return '';
  let rows = '';
  for (const c of (r.checks || [])) {
    rows += '<div>' + badge(!!c.ok, c.ok ? 'OK' : 'FAIL') + ' <span class="mono">' + esc(c.name || '') + '</span> ' + esc(c.detail || '') + '</div>';
  }
  return '<div class="notice"><b>' + esc(r.ok ? t('access_checks_ok') : t('access_checks_failed')) + '</b>' + rows + '</div>';
}

function moduleCardHTML(st) {
  const id = st.id;
  const cfg = st.config || {};
  const endpoint = st.endpoint || '';
  const title = id === 'browser' ? t('access_browser_title') : (id === 'drive' ? t('access_drive_title') : id);
  const hint = id === 'browser' ? t('access_browser_hint') : (id === 'drive' ? t('access_drive_hint') : '');
  const ms = moduleStatusSummary(st);
  let h = '<div class="panel"><h2>' + esc(title) + '</h2>' +
    '<p class="muted">' + esc(hint) + '</p>' +
    (st.master_enabled ? '' : '<div class="notice">' + esc(id) + ': ' + esc(t('access_module_disabled_config').replace('%s', id)) + '</div>') +
    '<div class="ui-card-status">' + UI.status(ms.label, ms.tone) +
    (st.token_created_at ? UI.meta(fmtTime(st.token_created_at)) : '') + '</div>' +
    urlRow(t('access_module_endpoint'), endpoint) +
    '<div class="row"><button class="secondary small" data-action="module-rotate" data-id="' + esc(id) + '">' + esc(t('access_module_rotate')) + '</button>' +
    '<button class="secondary small" data-action="module-revoke" data-id="' + esc(id) + '">' + esc(t('access_module_revoke')) + '</button>' +
    '<button class="secondary small" data-action="module-test" data-id="' + esc(id) + '">' + esc(t('access_module_test')) + '</button></div>' +
    moduleTestHTML(id);
  if (id === 'browser') {
    const hosts = (cfg.hosts || cfg.allowed_hosts || []).join('\n');
    const listMode = cfg.list_mode === 'blacklist' ? 'blacklist' : 'allowlist';
    const egressMode = cfg.egress_mode === 'direct' ? 'direct' : 'default';
    h += '<form data-form="access-browser-config">' +
      '<label class="muted"><input type="checkbox" name="enabled"' + (st.enabled ? ' checked' : '') + '> ' + esc(t('access_module_enabled')) + '</label>' +
      '<div class="row"><div class="field"><label>' + esc(t('access_cdp_url')) + '</label><input name="cdp_url" value="' + esc(cfg.cdp_url || '') + '" placeholder="http://127.0.0.1:9222"><div class="muted">' + esc(t('access_cdp_url_hint')) + '</div></div>' +
      '<div class="field"><label>' + esc(t('access_executable')) + '</label><input name="executable" value="' + esc(cfg.executable || '') + '"><div class="muted">' + esc(t('access_executable_hint')) + '</div></div></div>' +
      '<div class="row"><div class="field"><label>' + esc(t('access_user_data')) + '</label><input name="user_data_dir" value="' + esc(cfg.user_data_dir || '') + '"><div class="muted">' + esc(t('access_user_data_hint')) + '</div></div>' +
      '<label class="muted"><input type="checkbox" name="headless"' + (cfg.headless !== false ? ' checked' : '') + '> ' + esc(t('access_headless')) + '</label></div>' +
      '<div class="row"><div class="field"><label>' + esc(t('access_list_mode')) + '</label><select name="list_mode">' +
      '<option value="allowlist"' + (listMode === 'allowlist' ? ' selected' : '') + '>' + esc(t('access_list_mode_allow')) + '</option>' +
      '<option value="blacklist"' + (listMode === 'blacklist' ? ' selected' : '') + '>' + esc(t('access_list_mode_deny')) + '</option>' +
      '</select><div class="muted">' + esc(t('access_list_mode_hint')) + '</div></div></div>' +
      '<div class="field"><label>' + esc(t('access_hosts')) + '</label><textarea name="hosts" rows="3">' + esc(hosts) + '</textarea><div class="muted">' + esc(t('access_hosts_hint')) + '</div></div>' +
      '<div class="row"><label class="muted"><input type="checkbox" name="allow_private_network"' + (cfg.allow_private_network ? ' checked' : '') + '> ' + esc(t('access_private_network')) + '</label>' +
      '<span class="muted">' + esc(t('access_private_network_hint')) + '</span></div>' +
      '<h3>' + esc(t('access_egress_title')) + '</h3>' +
      '<div class="row"><div class="field"><label>' + esc(t('access_egress_mode')) + '</label><select name="egress_mode">' +
      '<option value="default"' + (egressMode === 'default' ? ' selected' : '') + '>' + esc(t('access_egress_default')) + '</option>' +
      '<option value="direct"' + (egressMode === 'direct' ? ' selected' : '') + '>' + esc(t('access_egress_direct')) + '</option>' +
      '</select><div class="muted">' + esc(t('access_egress_hint')) + '</div></div></div>' +
      '<div class="row"><div class="field"><label>' + esc(t('access_direct_interface')) + '</label><input name="direct_interface" value="' + esc(cfg.direct_interface || '') + '" placeholder="wlp2s0"><div class="muted">' + esc(t('access_direct_interface_hint')) + '</div></div>' +
      '<div class="field"><label>' + esc(t('access_direct_proxy')) + '</label><input name="direct_proxy_url" value="' + esc(cfg.direct_proxy_url || '') + '" placeholder="http://172.17.0.1:8898"><div class="muted">' + esc(t('access_direct_proxy_hint')) + '</div></div>' +
      '<div class="field"><label>' + esc(t('access_proxy_host')) + '</label><input name="proxy_host" value="' + esc(cfg.proxy_host || '') + '"><div class="muted">' + esc(t('access_proxy_host_hint')) + '</div></div></div>' +
      '<div class="row"><div class="field"><label>' + esc(t('access_max_timeout')) + '</label><input name="max_timeout_sec" type="number" min="1" max="300" value="' + esc(cfg.max_timeout_sec || 30) + '"></div>' +
      '<div class="field"><label>' + esc(t('access_max_response')) + '</label><input name="max_response_kb" type="number" min="16" max="8192" value="' + esc(cfg.max_response_kb || 512) + '"></div>' +
      '<div class="field"><label>' + esc(t('access_idle_close')) + '</label><input name="idle_close_sec" type="number" min="10" max="3600" value="' + esc(cfg.idle_close_sec || 120) + '"></div></div>' +
      '<button type="submit">' + esc(t('save')) + '</button></form>';
  } else if (id === 'drive') {
    const shares = S.data.driveShares || [];
    let shareHTML = '';
    shares.forEach((sh, i) => {
      shareHTML += '<div class="row" data-share-row="' + i + '">' +
        '<div class="field"><label>' + esc(t('access_share_name')) + '</label><input data-share-idx="' + i + '" data-share-field="name" value="' + esc(sh.name) + '" placeholder="docs"></div>' +
        '<div class="field grow"><label>' + esc(t('access_share_path')) + '</label><input data-share-idx="' + i + '" data-share-field="path" value="' + esc(sh.path) + '"><div class="muted">' + esc(t('access_share_path_hint')) + '</div></div>' +
        '<label class="muted"><input type="checkbox" data-share-idx="' + i + '" data-share-field="read_only"' + (sh.read_only ? ' checked' : '') + '> ' + esc(t('access_share_readonly')) + '</label>' +
        '<div class="field"><label>' + esc(t('access_share_maxfile')) + '</label><input type="number" min="1" max="2048" data-share-idx="' + i + '" data-share-field="max_file_mb" value="' + esc(sh.max_file_mb) + '"></div>' +
        '<div class="field"><label>' + esc(t('access_share_maxtotal')) + '</label><input type="number" min="1" max="10240" data-share-idx="' + i + '" data-share-field="max_total_mb" value="' + esc(sh.max_total_mb) + '"></div>' +
        '<div class="field"><label>' + esc(t('access_share_ext')) + '</label><input data-share-idx="' + i + '" data-share-field="allowed_extensions" value="' + esc(sh.allowed_extensions) + '" placeholder=".txt,.md,.pdf"><div class="muted">' + esc(t('access_share_ext_hint')) + '</div></div>' +
        '<button type="button" class="danger small" data-action="drive-share-remove" data-idx="' + i + '">' + esc(t('access_share_remove')) + '</button></div>';
    });
    h += '<form data-form="access-drive-config">' +
      '<label class="muted"><input type="checkbox" name="enabled"' + (st.enabled ? ' checked' : '') + '> ' + esc(t('access_module_enabled')) + '</label>' +
      '<h3>' + esc(t('access_shares')) + '</h3>' +
      (shareHTML || '<p class="muted">' + esc(t('access_share_none')) + '</p>') +
      '<button type="button" class="secondary small" data-action="drive-share-add">' + esc(t('access_share_add')) + '</button> ' +
      '<button type="submit">' + esc(t('save')) + '</button></form>';
  } else {
    const pretty = JSON.stringify(cfg, null, 2);
    h += '<form data-form="access-plugin-config" data-module-id="' + esc(id) + '">' +
      '<label class="muted"><input type="checkbox" name="enabled"' + (st.enabled ? ' checked' : '') + '> ' + esc(t('access_module_enabled')) + '</label>' +
      '<div class="field"><label>' + esc(t('access_module_config')) + '</label>' +
      '<textarea name="config" rows="12" spellcheck="false">' + esc(pretty) + '</textarea>' +
      '<div class="muted">' + esc(t('access_plugin_config_hint')) + '</div></div>' +
      '<button type="submit">' + esc(t('save')) + '</button></form>';
  }
  h += '</div>';
  return h;
}
