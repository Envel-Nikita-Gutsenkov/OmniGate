function storageHTML() {
  const vaults = S.data.storageVaults || [];
  const clients = S.data.storageClients || [];
  const clientNameByID = {};
  for (const c of clients) clientNameByID[c.id] = c.name;

  const clientChecks = (selectedIDs) => {
    if (!clients.length) return '<p class="muted">' + esc(t('storage_no_clients')) + '</p>';
    let html = '<div class="checkbox-list">';
    for (const c of clients) {
      const on = selectedIDs.indexOf(c.id) !== -1;
      html += '<label><input type="checkbox" name="client_ids" value="' + esc(c.id) + '"' + (on ? ' checked' : '') + '>' +
        '<span>' + esc(c.name) + ' <span class="mono muted">' + esc(c.id) + '</span></span></label>';
    }
    return html + '</div>';
  };

  const vaultPg = pageSlice('storageVaults', vaults);
  let cards = '';
  for (const v of vaultPg.items) {
    const active = v.id === S.data.storageVaultId;
    const pct = v.quota_bytes > 0 ? Math.min(100, Math.round((Number(v.used_bytes || 0) / Number(v.quota_bytes)) * 100)) : 0;
    const names = (v.client_names || v.client_ids || []).map(x => clientNameByID[x] || x);
    cards += '<button type="button" class="client-card' + (active ? ' selected' : '') + '" data-action="storage-pick" data-id="' + esc(v.id) + '">' +
      '<span class="client-card-head"><b>' + esc(v.name) + '</b>' +
      '<span class="badge ' + (v.enabled ? 'ok' : 'danger') + '">' + esc(v.enabled ? t('storage_enabled') : t('storage_disabled')) + '</span></span>' +
      '<span class="mono muted">' + esc(v.id) + '</span>' +
      '<span class="badge">' + esc(t('storage_used')) + ': ' + esc(fmtBytes(v.used_bytes)) + ' / ' + esc(fmtBytes(v.quota_bytes)) + '</span>' +
      '<span class="storage-meter"><span style="width:' + pct + '%"></span></span>' +
      '<span class="badge">' + esc(t('storage_clients_count')) + ': ' + names.length + '</span>' +
      '</button>';
  }

  let detail = '<div class="empty-state"><p class="muted">' + esc(t('storage_pick_hint')) + '</p></div>';
  const selected = vaults.find(x => x.id === S.data.storageVaultId);
  if (selected) {
    const pct = selected.quota_bytes > 0 ? Math.min(100, Math.round((Number(selected.used_bytes || 0) / Number(selected.quota_bytes)) * 100)) : 0;
    const lastAccess = selected.last_access_at ? fmtTime(selected.last_access_at) : t('storage_no_access');
    const ret = S.data.storageLogsRetention || selected.log_retention_days || 14;

    let dayBtns = '';
    for (const d of [0, 1, 7, 14, 30, 90]) {
      const label = d === 0 ? t('storage_logs_all') : t('storage_days_' + d);
      const activeDay = Number(S.data.storageLogsDays || 0) === d;
      dayBtns += '<button type="button" class="secondary small' + (activeDay ? ' selected' : '') + '" data-action="storage-logs-days" data-days="' + d + '">' + esc(label) + '</button>';
    }

    const logList = S.data.storageLogs || [];
    const logPg = pageSlice('storageLogs', logList);
    let logRows = '';
    for (const lg of logPg.items) {
      const result = String(lg.result || '');
      const cls = result === 'ok' ? 'ok' : (result === 'denied' ? 'warn' : 'danger');
      logRows += '<tr><td class="col-nowrap">' + esc(fmtTime(lg.ts)) + '</td>' +
        '<td>' + esc(lg.client_name || clientNameByID[lg.client_id] || lg.client_id) + '</td>' +
        '<td><span class="badge">' + esc(lg.operation) + '</span></td>' +
        '<td class="mono">' + esc(lg.path || '') + '</td>' +
        '<td class="col-nowrap">' + esc(lg.bytes ? fmtBytes(lg.bytes) : '') + '</td>' +
        '<td><span class="badge ' + cls + '">' + esc(result) + '</span>' +
        (lg.error ? ' <span class="muted">' + esc(clip(lg.error, 80)) + '</span>' : '') + '</td></tr>';
    }

    detail = '<div class="row mb10"><h2 class="flush">' + esc(selected.name) + '</h2>' +
      '<span class="badge mono">' + esc(selected.id) + '</span>' +
      '<span class="badge ' + (selected.enabled ? 'ok' : 'danger') + '">' + esc(selected.enabled ? t('storage_enabled') : t('storage_disabled')) + '</span>' +
      '<button class="secondary small" data-action="storage-refresh">' + esc(t('storage_refresh')) + '</button>' +
      '<button class="danger small" data-action="storage-delete" data-id="' + esc(selected.id) + '">' + esc(t('storage_delete')) + '</button></div>' +
      '<div class="grid">' +
      '<div class="stat"><div class="label">' + esc(t('storage_used')) + '</div><div class="value">' + esc(fmtBytes(selected.used_bytes)) + '</div></div>' +
      '<div class="stat"><div class="label">' + esc(t('storage_quota')) + '</div><div class="value">' + esc(fmtBytes(selected.quota_bytes)) + '</div></div>' +
      '<div class="stat"><div class="label">' + esc(t('storage_available')) + '</div><div class="value">' + esc(fmtBytes(selected.available_bytes)) + '</div></div>' +
      '<div class="stat"><div class="label">' + esc(t('storage_last_access')) + '</div><div class="value" style="font-size:14px">' + esc(lastAccess) + '</div></div>' +
      '</div>' +
      '<div class="storage-meter"><span style="width:' + pct + '%"></span></div>' +
      '<div class="panel panel-sub"><h3>' + esc(t('storage_folder')) + '</h3>' +
      '<div class="mono">' + esc(selected.folder ? ('data/' + selected.folder) : '') + '</div>' +
      '<p class="muted">' + esc(t('storage_owner_hint')) + '</p></div>' +
      '<div class="panel panel-sub"><h3>' + esc(t('storage_settings')) + '</h3>' +
      '<form data-form="storage-save">' +
      '<input type="hidden" name="vault_id" value="' + esc(selected.id) + '">' +
      '<div class="row form-row">' +
      '<div class="field"><label>' + esc(t('storage_name')) + '</label><input name="name" value="' + esc(selected.name) + '" required></div>' +
      '<div class="field"><label>' + esc(t('storage_quota_mb')) + '</label><input name="quota_mb" type="number" min="1" value="' + esc(selected.quota_mb) + '" required></div>' +
      '<div class="field"><label>' + esc(t('storage_retention_days')) + '</label><input name="log_retention_days" type="number" min="1" value="' + esc(selected.log_retention_days) + '" required></div>' +
      '</div>' +
      '<div class="row"><label class="check-inline"><input type="checkbox" name="enabled"' + (selected.enabled ? ' checked' : '') + '><span>' + esc(t('storage_enabled')) + '</span></label></div>' +
      '<h3>' + esc(t('storage_clients')) + '</h3>' +
      clientChecks(selected.client_ids || []) +
      '<p class="muted">' + esc(t('storage_shared_hint')) + '</p>' +
      '<div class="row"><button type="submit">' + esc(t('storage_save')) + '</button></div></form></div>' +
      '<div class="panel panel-sub"><h3>' + esc(t('storage_logs')) + '</h3>' +
      '<p class="muted">' + esc(t('storage_logs_retention').replace('%s', String(ret))) + '</p>' +
      '<div class="row mb10">' + dayBtns + '</div>' +
      '<div class="table-wrap"><table><tr><th>' + esc(t('storage_time')) + '</th><th>' + esc(t('storage_client')) + '</th><th>' + esc(t('storage_operation')) + '</th><th>' + esc(t('storage_path')) + '</th><th>' + esc(t('storage_size')) + '</th><th>' + esc(t('storage_result')) + '</th></tr>' +
      (logRows || '<tr><td colspan="6" class="muted">' + esc(t('storage_logs_empty')) + '</td></tr>') +
      '</table></div>' + (logRows ? pagerHTML('storageLogs', logPg) : '') + '</div>';
  }

  return '<div class="panel"><h2>' + esc(t('storage_title')) + '</h2>' +
    '<p class="muted">' + esc(t('storage_hint')) + '</p></div>' +
    '<div class="panel"><h2>' + esc(t('storage_add')) + '</h2>' +
    '<form data-form="storage-create">' +
    '<div class="row form-row">' +
    '<div class="field"><label>' + esc(t('storage_name')) + '</label><input name="name" placeholder="' + esc(t('storage_name_placeholder')) + '" required></div>' +
    '<div class="field"><label>' + esc(t('storage_quota_mb')) + '</label><input name="quota_mb" type="number" min="1" value="10240" required></div>' +
    '<div class="field"><label>' + esc(t('storage_retention_days')) + '</label><input name="log_retention_days" type="number" min="1" value="14" required></div>' +
    '</div>' +
    '<h3>' + esc(t('storage_clients')) + '</h3>' +
    clientChecks([]) +
    '<p class="muted">' + esc(t('storage_shared_hint')) + '</p>' +
    '<div class="row"><button type="submit">' + esc(t('create')) + '</button></div></form></div>' +
    '<div class="panel"><div class="row mb10"><div class="field grow"><label>' + esc(t('storage_title')) + ' (' + vaults.length + ')</label>' +
    (vaults.length ? '<div class="client-grid">' + cards + '</div>' + pagerHTML('storageVaults', vaultPg) : '<div class="empty-state"><p class="muted">' + esc(t('storage_no_vaults')) + '</p></div>') +
    '</div><button class="secondary small self-start" data-action="storage-refresh">' + esc(t('storage_refresh')) + '</button></div>' +
    detail + '</div>';
}

