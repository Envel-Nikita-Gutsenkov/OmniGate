function formCheckedValues(form, name) {
  const out = [];
  form.querySelectorAll('input[name="' + name + '"]:checked').forEach((el) => out.push(el.value));
  return out;
}

function formFieldValue(form, name, fallback) {
  const el = form && form.elements ? form.elements[name] : null;
  return el ? String(el.value == null ? '' : el.value) : (fallback || '');
}

function memoryFileTitle(name) {
  const base = String(name || 'file').replace(/^.*[\\/]/, '');
  const dot = base.lastIndexOf('.');
  return (dot > 0 ? base.slice(0, dot) : base) || base;
}

async function readMemoryFiles(input) {
  const files = input && input.files ? Array.from(input.files) : [];
  const out = [];
  for (const file of files) {
    const text = typeof file.text === 'function' ? await file.text() : await new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result || ''));
      reader.onerror = () => reject(new Error(t('ai_mf_no_content') + ': ' + (file.name || '')));
      reader.readAsText(file);
    });
    const content = String(text || '').trim();
    if (content) out.push({ title: memoryFileTitle(file.name), content });
  }
  return out;
}

const forms = {
  async setup(f) {
    const r = await api('POST', '/setup', { username: f.username.value, password: f.password.value });
    S.csrf = r.csrf || '';
    await loadStatus();
    S.meta = await api('GET', '/meta');
    S.view = 'dashboard';
    syncViewHash('dashboard', true);
    render(); await loadView('dashboard');
  },
  async login(f) {
    const r = await api('POST', '/login', { username: f.username.value, password: f.password.value, totp: f.totp.value });
    S.csrf = r.csrf || '';
    await loadStatus();
    S.meta = await api('GET', '/meta');
    S.view = 'dashboard';
    syncViewHash('dashboard', true);
    render(); await loadView('dashboard');
  },
  async 'chat-filter'(f) {
    S.chatFilter = {
      kind: f.kind.value,
      query: f.query.value.trim(),
      unread: !!f.unread.checked,
      excludeArchived: !!f.exclude_archived.checked,
    };
    await loadView('chats');
  },
  async 'messages-filter'(f) {
    S.msgFilter = { period: f.period.value, query: f.query.value.trim() };
    await loadView('chats');
  },
  async 'account-add'(f) {
    let cfg = {};
    try { cfg = f.config.value.trim() ? JSON.parse(f.config.value) : {}; }
    catch (e) { throw new Error('config JSON: ' + e.message); }
    await api('POST', '/accounts', { messenger: f.messenger.value, name: f.name.value, config: cfg });
    await loadView('accounts');
  },
  async 'client-add'(f) {
    const r = await api('POST', '/clients', { name: f.name.value, profile: f.profile.value });
    saveClientId(r.client.id);
    S.data.clients = null;
    S.wizard = { selected: {}, level: 'read_only', perms: {}, filter: '', manual: '', busy: false, forClient: r.client.id };
    await loadView('clients');
    showToken(r.token);
  },
  async 'storage-create'(f) {
    const r = await api('POST', '/storage/vaults', {
      name: String(f.name.value || '').trim(),
      quota_mb: Number(f.quota_mb.value),
      log_retention_days: Number(f.log_retention_days.value),
      client_ids: formCheckedValues(f, 'client_ids'),
    });
    S.data.storageVaultId = (r && r.vault && r.vault.id) || null;
    S.data.storageLogsDays = 0;
    toast(t('saved'));
    await loadView('storage');
  },
  async 'storage-save'(f) {
    const idEl = f.querySelector('input[name="vault_id"]');
    const id = idEl ? idEl.value : '';
    await api('PUT', '/storage/vaults/' + encodeURIComponent(id), {
      name: String(f.name.value || '').trim(),
      quota_mb: Number(f.quota_mb.value),
      log_retention_days: Number(f.log_retention_days.value),
      enabled: !!(f.enabled && f.enabled.checked),
      client_ids: formCheckedValues(f, 'client_ids'),
    });
    toast(t('saved'));
    await loadView('storage');
  },
  async 'policy-add'(f) {
    await api('POST', '/policies', { name: f.name.value, profile: f.profile.value });
    await loadView('policies');
  },
  async simulator(f) {
    const input = { operation: f.operation.value, chat_id: f.chat_id.value.trim(), account_id: f.account_id.value };
    S.data.simResult = await api('POST', '/simulator', { client_id: S.clientId || undefined, input });
    rerender();
  },
  async 'export-create'(f) {
    const ids = f.chat_ids.value.split(',').map(s => s.trim()).filter(Boolean);
    await api('POST', '/exports', { account_id: f.account_id.value, chat_ids: ids, format: f.format.value });
    await loadView('exports');
  },
  async 'totp-disable'(f) {
    await api('POST', '/totp/disable', { code: f.code.value });
    await loadView('settings');
  },
  async 'viber-local-connect'(f) {
    const cfg = {
      hexkey: f.hexkey.value.trim(),
      display: f.display.value.trim() || ':2',
    };
    if (f.phone.value.trim()) cfg.phone = f.phone.value.trim();
    if (f.viber_dir.value.trim()) cfg.viber_dir = f.viber_dir.value.trim();
    if (f.window_id && f.window_id.value.trim()) cfg.window_id = f.window_id.value.trim();
    if (f.viber_mount && f.viber_mount.value.trim()) cfg.viber_mount = f.viber_mount.value.trim();
    await api('POST', '/accounts', { messenger: 'viber-local', name: f.name.value.trim(), config: cfg });
    f.hexkey.value = '';
    S.data.viberDiscover = null;
    S.data.accounts = null;
    toast(t('viber_connect_ok'));
    await reloadAccountsView();
  },
  async 'telegram-local-connect'(f) {
    const existing = !!((S.data.tgStats || {}).account_id);
    const body = {
      account_id: f.account_id ? f.account_id.value.trim() : '',
      name: f.name.value.trim(),
      api_id: f.api_id.value.trim(),
      api_hash: f.api_hash.value.trim(),
      phone_number: f.phone_number.value.trim(),
      database_dir: f.database_dir.value.trim(),
      use_qr: f.use_qr.checked,
    };
    await api('POST', '/telegram-tdlib/config', body);
    f.api_hash.value = '';
    f.api_id.value = '';
    S.data.tgQR = null;
    S.data.accounts = null;
    S.data.tgStats = null;
    toast(t(existing ? 'tg_keys_saved' : 'tg_connect_ok'));
    await reloadAccountsView();
  },
  async 'vk-connect'(f) {
    const existing = !!(f.account_id && f.account_id.value.trim());
    const body = {
      account_id: f.account_id ? f.account_id.value.trim() : '',
      name: f.name.value.trim(),
      group_id: f.group_id.value.trim(),
      access_token: f.access_token.value.trim(),
      api_version: f.api_version ? f.api_version.value.trim() : '',
    };
    await api('POST', '/vk/config', body);
    f.access_token.value = '';
    S.data.accounts = null;
    S.data.vkStats = null;
    toast(t(existing ? 'vk_keys_saved' : 'vk_connect_ok'));
    await reloadAccountsView();
  },
  async 'telegram-secretary-save'(f) {
    const existing = !!(f.account_id && f.account_id.value.trim());
    const num = (input, fallback) => {
      const v = Number(input && input.value);
      return Number.isFinite(v) && v > 0 ? Math.floor(v) : fallback;
    };
    const body = {
      account_id: f.account_id ? f.account_id.value.trim() : '',
      name: f.name.value.trim(),
      enabled: !!(f.enabled && f.enabled.checked),
      bot_token: f.bot_token ? f.bot_token.value.trim() : '',
      allowed_user_ids: f.allowed_user_ids ? f.allowed_user_ids.value.trim() : '',
      poll_timeout_seconds: num(f.poll_timeout_seconds, 30),
      log_retention_days: num(f.log_retention_days, 30),
      cache_limit_mb: num(f.cache_limit_mb, 100),
    };
    const r = await api('POST', '/telegram-secretary/config', body);
    if (f.bot_token) f.bot_token.value = '';
    S.data.accounts = null;
    S.data.secretaryStats = (r && r.stats) || null;
    toast(t(existing ? 'sec_saved' : 'sec_saved'));
    await reloadAccountsView();
  },
  async 'access-client-create'(f) {
    const body = {
      name: f.name.value.trim(),
      redirect_uris: listLines(f.redirect_uris.value),
      public: !!(f.public && f.public.checked),
    };
    const r = await api('POST', '/oauth/clients', body);
    toast(t('access_client_created'));
    await loadView('access');
    if (r && r.client_secret) showSecretBox(t('access_secret_once'), r.client_secret);
  },
  async 'access-browser-config'(f) {
    const cfg = {
      cdp_url: f.cdp_url.value.trim(),
      executable: f.executable.value.trim(),
      headless: !!f.headless.checked,
      user_data_dir: f.user_data_dir.value.trim(),
      list_mode: f.list_mode.value || 'allowlist',
      hosts: listLines(f.hosts.value),
      allow_private_network: !!f.allow_private_network.checked,
      egress_mode: f.egress_mode.value || 'default',
      direct_interface: f.direct_interface.value.trim(),
      direct_proxy_url: f.direct_proxy_url.value.trim(),
      proxy_host: f.proxy_host.value.trim(),
      max_timeout_sec: intOr(f.max_timeout_sec.value, 30),
      max_response_kb: intOr(f.max_response_kb.value, 512),
      idle_close_sec: intOr(f.idle_close_sec.value, 120),
    };
    await api('PUT', '/modules/browser', { enabled: !!f.enabled.checked, config: cfg });
    toast(t('saved'));
    await loadView('access');
  },
  async 'access-drive-config'(f) {
    const shares = (S.data.driveShares || []).filter(sh => sh.name && sh.path).map(sh => ({
      name: String(sh.name || '').trim(),
      path: String(sh.path || '').trim(),
      read_only: sh.read_only !== false,
      max_file_mb: intOr(sh.max_file_mb, 50),
      allowed_extensions: listLines(sh.allowed_extensions).map(x => x.startsWith('.') ? x : '.' + x),
      max_total_mb: intOr(sh.max_total_mb, 500),
    }));
    await api('PUT', '/modules/drive', { enabled: !!f.enabled.checked, config: { shares } });
    toast(t('saved'));
    await loadView('access');
  },
  async 'access-plugin-config'(f) {
    const id = f.dataset.moduleId || '';
    let cfg = {};
    try { cfg = f.config.value.trim() ? JSON.parse(f.config.value) : {}; }
    catch (e) { throw new Error(t('access_plugin_invalid_json') + ': ' + e.message); }
    await api('PUT', '/modules/' + encodeURIComponent(id), { enabled: !!f.enabled.checked, config: cfg });
    toast(t('saved'));
    await loadView('access');
  },
  async 'telegram-auth-code'(f) {
    const id = f.dataset.account;
    await api('POST', '/accounts/' + encodeURIComponent(id) + '/auth-code', { code: f.code.value.trim() });
    f.code.value = '';
    toast(t('saved'));
    await reloadAccountsView();
  },
  async 'telegram-auth-password'(f) {
    const id = f.dataset.account;
    await api('POST', '/accounts/' + encodeURIComponent(id) + '/auth-password', { password: f.password.value });
    f.password.value = '';
    toast(t('saved'));
    await reloadAccountsView();
  },
  async 'chat-send'(f) {
    const accID = f.dataset.account;
    const chatID = f.dataset.chat;
    const text = (f.text && f.text.value || '').trim();
    const file = f.file && f.file.files && f.file.files[0];
    if (!text && !file) throw new Error(t('viber_send_empty'));
    const body = { text };
    if (file) {
      const dataURL = await readFileAsDataURL(file);
      const comma = dataURL.indexOf(',');
      body.attachment_name = file.name || 'image.png';
      body.attachment_mime = file.type || 'image/png';
      body.attachment_data_base64 = comma >= 0 ? dataURL.slice(comma + 1) : dataURL;
    }
    await api('POST', '/accounts/' + encodeURIComponent(accID) + '/chats/' + encodeURIComponent(chatID) + '/send', body);
    const m = await api('GET', '/accounts/' + encodeURIComponent(accID) + '/chats/' + encodeURIComponent(chatID) + '/messages?limit=50&refresh=true');
    S.data.messages = m.messages || [];
    S.data.messagesMeta = m;
    S.data.messagesLoadingOlder = false;
    toast(t('saved'));
    rerender();
  },
  async 'stats-filter'(f) {
    const days = Number(f.days && f.days.value) || 30;
    S.stats = {
      days,
      account: (f.account_id && f.account_id.value) || '',
      chat: ((f.chat_id && f.chat_id.value) || '').trim(),
      page: 1,
      pageSize: (S.stats && S.stats.pageSize) || 20,
    };
    await loadStatsView();
    rerender();
  },
  async 'ai-save-module'(f) {
    const d = collectAIModuleForm(f);
    const config = {
      provider: d.provider,
      api_key: d.api_key,
      base_url: d.base_url,
      model: d.model,
      api_format: d.api_format,
      zdr: d.zdr,
      timeout_sec: d.timeout_sec,
      max_tokens: d.max_tokens,
      user_agent: d.user_agent,
      system_prompt: d.system_prompt,
      response_rules: d.response_rules,
      vision_enabled: d.vision_enabled,
      vision_use_primary: d.vision_use_primary,
      vision_model: d.vision_model,
      fallback_provider: d.fallback_provider,
      fallback_base_url: d.fallback_base_url,
      fallback_api_key: d.fallback_api_key,
      fallback_model: d.fallback_model,
      fallback_api_format: d.fallback_api_format,
      verify_reply: d.verify_reply,
      verify_system_errors: d.verify_system_errors,
      verify_hallucinations: d.verify_hallucinations,
      verify_unsafe: d.verify_unsafe,
      verify_leaks: d.verify_leaks,
      verify_structure: d.verify_structure,
      verify_rework: d.verify_rework,
      agent_enabled: d.agent_enabled,
      agent_timeout_ms: d.agent_timeout_ms,
      agent_tool_timeout_ms: d.agent_tool_timeout_ms,
      agent_max_tokens: d.agent_max_tokens,
      monthly_token_limit: d.monthly_token_limit,
      chain: (Array.isArray(d.chain) ? d.chain : []).map(en => ({
        provider: en.provider || '',
        api_key: en.api_key || '',
        base_url: en.base_url || '',
        model: en.model || '',
        api_format: en.api_format || 'auto',
      })),
    };
    await api('PUT', '/modules/ai', { enabled: !!d.enabled, config });
    const keyEl = f.elements ? f.elements['api_key'] : null;
    if (keyEl) keyEl.value = '';
    const fbKeyEl = f.elements ? f.elements['fallback_api_key'] : null;
    if (fbKeyEl) fbKeyEl.value = '';
    if (Array.isArray(d.chain)) d.chain.forEach((_, i) => {
      const el = f.elements ? f.elements['chain_' + i + '_api_key'] : null;
      if (el) el.value = '';
    });
    delete S.data.aiModuleDraft;
    delete S.data.aiTest;
    delete S.data.aiChain;
    delete S.data.aiModels;
    delete S.data.aiModelsInfo;
    delete S.data.aiModelsLoading;
    delete S.data.aiVisionModels;
    delete S.data.aiVisionModelsInfo;
    delete S.data.aiVisionModelsLoading;
    delete S.data.aiFallbackModels;
    delete S.data.aiFallbackModelsInfo;
    delete S.data.aiFallbackModelsLoading;
    delete S.data.aiChainModels;
    delete S.data.aiChainModelsInfo;
    delete S.data.aiChainModelsLoading;
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-save-chat'(f) {
    const accountID = f.account_id.value;
    const chatID = String(f.chat_id.value || '').trim();
    if (!accountID || !chatID) throw new Error(t('ai_chat_account') + ' / ' + t('ai_chat_id'));
    const num = (v) => { const n = Number(v || 0); return Number.isFinite(n) && n > 0 ? Math.round(n) : 0; };
    const list = (v) => String(v || '').split(',').map(x => x.trim()).filter(Boolean);
    const trig = {};
    if (num(f.delay_sec && f.delay_sec.value)) trig.delay_sec = num(f.delay_sec.value);
    if (num(f.cooldown_sec && f.cooldown_sec.value)) trig.cooldown_sec = num(f.cooldown_sec.value);
    if (num(f.max_per_hour && f.max_per_hour.value)) trig.max_per_hour = num(f.max_per_hour.value);
    if (f.only_when_mentioned && f.only_when_mentioned.checked) trig.only_when_mentioned = true;
    if (f.only_replies && f.only_replies.checked) trig.only_replies = true;
    const kwInc = list(f.kw_include && f.kw_include.value);
    const kwSkip = list(f.kw_skip && f.kw_skip.value);
    if (kwInc.length) trig.keywords_include = kwInc;
    if (kwSkip.length) trig.keywords_skip = kwSkip;
    const qf = f.quiet_from ? f.quiet_from.value.trim() : '';
    const qt = f.quiet_to ? f.quiet_to.value.trim() : '';
    if (qf || qt) trig.quiet_hours = { from: qf, to: qt };
    const body = {
      enabled: !!f.enabled.checked,
      always_store: f.always_store ? !!f.always_store.checked : false,
      mode: f.mode.value,
      approval_mode: f.mode.value,
      system_prompt: f.system_prompt.value,
      response_rules: f.response_rules.value,
      context_notes: f.context_notes.value,
      model_override: f.model_override.value.trim(),
      knowledge_scope: f.knowledge_scope ? f.knowledge_scope.value : '',
      tags: list(f.tags && f.tags.value),
      sentry_enabled: f.sentry_enabled ? !!f.sentry_enabled.checked : true,
      fortenlog_enabled: f.fortenlog_enabled ? !!f.fortenlog_enabled.checked : true,
      triggers: trig,
    };
    await api('PUT', '/ai/chats/' + encodeURIComponent(accountID) + '/' + encodeURIComponent(chatID), body);
    S.data.aiChatTarget = null;
    S.data.aiChatEdit = null;
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-project-add'(f) {
    const name = f.name.value.trim();
    if (!name) throw new Error(t('ai_proj_name'));
    await api('POST', '/ai/projects', { name: name, description: (f.description ? f.description.value : '').trim() });
    f.name.value = '';
    if (f.description) f.description.value = '';
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-knowledge-add'(f) {
    const scope = f.scope ? f.scope.value : '';
    let account_id = '', chat_id = '';
    if (f.chat_target && f.chat_target.value) {
      const parts = f.chat_target.value.split('|');
      account_id = parts.shift() || '';
      chat_id = parts.join('|');
    } else if (f.account_id) {
      account_id = f.account_id.value;
      chat_id = scope === 'chat' && f.chat_id ? f.chat_id.value.trim() : '';
    }
    const body = {
      account_id: account_id,
      chat_id: chat_id,
      scope: scope,
      kind: f.kind.value,
      title: f.title.value.trim(),
      content: f.content.value.trim(),
      source: 'owner',
    };
    if (!body.content) throw new Error(t('ai_kn_content'));
    await api('POST', '/ai/knowledge', body);
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-profile-rebuild'(f) {
    await api('POST', '/ai/profile/rebuild', { account_id: f.account_id.value, chat_id: f.chat_id.value.trim() });
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-memory-add'(f) {
    const body = {
      scope: f.scope.value,
      account_id: f.scope.value === 'chat' ? f.account_id.value : '',
      chat_id: f.scope.value === 'chat' ? f.chat_id.value.trim() : '',
      kind: f.kind.value,
      content: f.content.value.trim(),
    };
    if (!body.content) throw new Error(t('ai_mem_content'));
    await api('POST', '/ai/memories', body);
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-memory-file-add'(f) {
    const base = {
      scope: formFieldValue(f, 'scope', 'global'),
      account_id: formFieldValue(f, 'account_id'),
      chat_id: formFieldValue(f, 'chat_id').trim(),
      group_id: formFieldValue(f, 'group_id'),
      source: 'owner',
    };
    const fileInput = f.elements ? f.elements['files'] : null;
    const items = await readMemoryFiles(fileInput);
    const title = formFieldValue(f, 'title').trim();
    const content = formFieldValue(f, 'content').trim();
    if (content) {
      if (!title) throw new Error(t('ai_mf_title'));
      items.push({ title, content });
    }
    if (!items.length) throw new Error(t('ai_mf_no_content'));
    for (const item of items) {
      await api('POST', '/ai/memory-files', Object.assign({}, base, item));
    }
    toast(items.length > 1 ? t('ai_mf_saved_many').replace('{n}', String(items.length)) : t('saved'));
    await loadView('ai');
  },
  async 'ai-shared-save'(f) {
    const id = f.dataset.id || '';
    if (!id) throw new Error('missing group');
    await api('PUT', '/ai/shared-groups/' + encodeURIComponent(id), {
      name: f.name.value.trim(),
      description: f.description ? f.description.value.trim() : '',
      tags: f.tags.value.split(/[,\n]+/).map(s => s.trim()).filter(Boolean),
      system_prompt: f.system_prompt.value.trim(),
      response_rules: f.response_rules.value.trim(),
      context_notes: f.context_notes.value.trim(),
      knowledge_scope: f.knowledge_scope.value,
      auto_link: !!f.auto_link.checked,
      sentry_enabled: !!f.sentry_enabled.checked,
      fortenlog_enabled: f.fortenlog_enabled ? !!f.fortenlog_enabled.checked : true,
    });
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-shared-link'(f) {
    let account_id = '', chat_id = '', title = '';
    if (f.chat_pick && f.chat_pick.value) {
      const picked = f.chat_pick.value.split('|');
      account_id = picked[0] || '';
      chat_id = picked.slice(1).join('|');
      const opt = f.chat_pick.selectedOptions && f.chat_pick.selectedOptions[0];
      title = (opt && opt.dataset && opt.dataset.title) || '';
    } else {
      account_id = f.account_id ? f.account_id.value : '';
      chat_id = f.chat_id ? f.chat_id.value.trim() : '';
      title = f.title ? f.title.value.trim() : '';
    }
    if (!account_id || !chat_id) throw new Error(t('ai_shared_chat_id'));
    let group_id = f.group_id.value;
    const groupName = f.group_name ? f.group_name.value.trim() : '';
    if (!group_id && groupName) {
      const created = await api('POST', '/ai/shared-groups', { name: groupName });
      group_id = created.id || '';
    }
    await api('POST', '/ai/shared-groups/link', { account_id, chat_id, title, group_id });
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-repo-add'(f) {
    await api('POST', '/ai/repos', {
      repo: f.repo.value.trim(),
      branch: f.branch.value.trim(),
      token: f.token.value,
      enabled: !!f.enabled.checked,
      group_id: f.group_id ? f.group_id.value : '',
    });
    f.token.value = '';
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-site-add'(f) {
    await api('POST', '/ai/sites', {
      url: f.url.value.trim(),
      enabled: !!f.enabled.checked,
      group_id: f.group_id ? f.group_id.value : '',
    });
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-import-preview'(f) {
    const file = f.file.files && f.file.files[0];
    if (!file) throw new Error(t('ai_import_choose'));
    S.data.aiImportFile = file;
    const fd = new FormData();
    fd.append('file', file, file.name || 'export.json');
    fd.append('account_id', f.account_id.value);
    fd.append('mode', 'preview');
    fd.append('export_chat_index', f.export_chat_index.value || '0');
    const r = await apiForm('/ai/import', fd);
    S.data.aiImportPreview = r.preview;
    S.data.aiImportResult = null;
    S.data.aiImportSel = 0;
    toast(t('saved'));
    rerender();
  },
  async 'ai-test-session-add'(f) {
    const body = {
      account_id: f.account_id ? f.account_id.value : '',
      chat_id: f.chat_id ? f.chat_id.value.trim() : '',
      project_id: f.project_id ? f.project_id.value : '',
      title: f.title.value.trim(),
    };
    if (!body.project_id && !body.account_id) throw new Error(t('ai_chat_account'));
    const s = await api('POST', '/ai/test-sessions', body);
    S.data.aiTestSession = s;
    S.data.aiTestMessages = [];
    S.data.aiTestResult = null;
    toast(t('saved'));
    await loadView('ai');
  },
  async 'ai-test-message'(f) {
    const sid = f.dataset.session || (f.session_id && f.session_id.value) || '';
    const text = (f.text.value || '').trim();
    const fileInput = f.querySelector('input[name="image"]');
    const files = fileInput && fileInput.files ? Array.from(fileInput.files) : [];
    if (!sid) throw new Error(t('ai_testchat_message'));
    if (!text && !files.length) throw new Error(t('ai_testchat_empty_input'));
    if (files.length > 2) throw new Error(t('ai_testchat_image_limit'));
    const images = [];
    for (const file of files) {
      if (file.size > 5 * 1024 * 1024) throw new Error(t('ai_testchat_image_size'));
      const dataURL = await readFileAsDataURL(file);
      const comma = dataURL.indexOf(',');
      images.push({ name: file.name || 'image', mime: file.type || 'image/png', data: comma >= 0 ? dataURL.slice(comma + 1) : dataURL });
    }
    const sender = f.sender ? f.sender.value.trim() : '';
    S.data.aiTestSender = sender || 'Client';
    const r = await api('POST', '/ai/test-sessions/' + encodeURIComponent(sid) + '/messages', { text: text, sender: sender, images: images });
    S.data.aiTestSession = r.session || S.data.aiTestSession;
    S.data.aiTestMessages = r.messages || [];
    S.data.aiTestResult = r.result || null;
    toast(t('saved'));
    await loadView('ai');
  },
};

async function runAIImport(mode, btn) {
  const file = S.data.aiImportFile;
  const imp = S.data.aiImportPreview;
  if (!file || !imp) { toast(t('ai_import_choose'), true); return; }
  const radio = document.querySelector('input[name="ai-import-chat"]:checked');
  const idx = radio ? radio.value : '0';
  const targetSel = document.querySelector('.ai-import-target select[name="ai-import-target"]');
  const newID = document.querySelector('.ai-import-target input[name="ai-import-new-id"]');
  const newTitle = document.querySelector('.ai-import-target input[name="ai-import-new-title"]');
  const target = targetSel ? targetSel.value : '__new__';
  const purpose = document.querySelector('.ai-import-target input[name="ai-import-purpose"]');
  const owner = document.querySelector('.ai-import-target input[name="ai-import-owner"]');
  const fd = new FormData();
  fd.append('file', file, file.name || 'export.json');
  fd.append('mode', mode);
  fd.append('export_chat_index', idx);
  if (target && target !== '__new__') {
    const parts = target.split('|');
    fd.append('account_id', parts[0] || imp.account_id || '');
    fd.append('target_chat_id', parts[1] || '');
  } else {
    fd.append('account_id', imp.account_id || '');
    fd.append('target_chat_id', newID ? newID.value.trim() : '');
    fd.append('target_title', newTitle ? newTitle.value.trim() : '');
  }
  fd.append('purpose', purpose ? purpose.value.trim() : '');
  if (owner) fd.append('owner_name', owner.value.trim());
  if (btn) btn.disabled = true;
  try {
    const r = await apiForm('/ai/import', fd);
    S.data.aiImportPreview = r.preview || imp;
    S.data.aiImportResult = r.result || null;
    toast(t('saved'));
    S.data.aiChatTarget = null;
    S.data.aiChatEdit = null;
    await loadView('ai');
  } finally { if (btn) btn.disabled = false; }
}

function showToken(token) {
  toast(t('token_once') + ':\n' + token);
  const v = el('view');
  const note = document.createElement('div');
  note.className = 'panel notice';
  note.innerHTML = '<b>' + esc(t('token_once')) + ':</b> <span class="mono">' + esc(token) + '</span>';
  if (v) v.prepend(note);
}

