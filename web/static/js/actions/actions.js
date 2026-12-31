document.addEventListener('submit', async (e) => {
  const formEl = e.target.closest('form[data-form]');
  if (!formEl) return;
  e.preventDefault();
  const fn = forms[formEl.dataset.form];
  if (!fn) return;
  const btn = e.submitter || formEl.querySelector('button[type="submit"]');
  const label = btn ? btn.textContent : '';
  if (btn && !btn.disabled) {
    btn.disabled = true;
    btn.classList.add('is-loading');
    btn.setAttribute('aria-busy', 'true');
    btn.textContent = t('saving');
  }
  try {
    await fn(formEl);
  } catch (err) {
    toast(err.message, true);
  } finally {
    if (btn && btn.isConnected) {
      btn.disabled = false;
      btn.classList.remove('is-loading');
      btn.removeAttribute('aria-busy');
      btn.textContent = label;
    }
  }
});

function rememberAIModuleDraft(tgt) {
  if (!tgt || !tgt.closest || (tgt.dataset && tgt.dataset.action)) return;
  const form = tgt.closest('form[data-form="ai-save-module"]');
  if (form) S.data.aiModuleDraft = collectAIModuleForm(form);
}
document.addEventListener('input', (e) => { rememberAIModuleDraft(e.target); });
document.addEventListener('change', (e) => { rememberAIModuleDraft(e.target); });

document.addEventListener('change', async (e) => {
  const tgt = e.target;
  const act = tgt.dataset.action;
  rememberAIModuleDraft(tgt);
  if (tgt.dataset && tgt.dataset.visionUsePrimary) {
    const vform = tgt.closest('form[data-form="ai-save-module"]');
    if (vform) S.data.aiModuleDraft = collectAIModuleForm(vform);
    rerender();
    return;
  }
  if (tgt.dataset && tgt.dataset.statsSize) {
    S.stats = S.stats || { days: 30, account: '', chat: '', page: 1, pageSize: 20 };
    S.stats.pageSize = parseInt(tgt.value, 10) || 20;
    S.stats.page = 1;
    try { await loadStatsView(); rerender(); } catch (err) { toast(err.message, true); }
    return;
  }
  if (act === 'ai-fortenlog-project') {
    S.data.aiFortenlogProject = tgt.value || '';
    const pg = fortenlogPageState();
    pg.relOffset = 0; pg.issueOffset = 0; pg.evOffset = 0;
    S.data.aiFortenlogDetail = null;
    S.data.aiFortenlogEventsPage = null;
    S.data.aiFortenlogEventDetail = null;
    try { await loadFortenlogLists(); rerender(); } catch (err) { toast(err.message, true); }
    return;
  }
  if (act === 'ai-fortenlog-limit') {
    const kind = tgt.dataset.kind || '';
    const val = Math.max(1, Math.min(100, parseInt(tgt.value, 10) || 25));
    const pg = fortenlogPageState();
    if (kind === 'releases') { pg.relLimit = val; pg.relOffset = 0; }
    else if (kind === 'issues') { pg.issueLimit = val; pg.issueOffset = 0; }
    else if (kind === 'events') { pg.evLimit = val; pg.evOffset = 0; }
    try {
      if (kind === 'events') await loadFortenlogEvents();
      else await loadFortenlogLists();
      rerender();
    } catch (err) { toast(err.message, true); }
    return;
  }
  if (act === 'ai-model-pick') {
    const form = tgt.closest('form[data-form="ai-save-module"]');
    const role = tgt.dataset.role || 'primary';
    const idx = tgt.dataset.index !== undefined ? Number(tgt.dataset.index) : undefined;
    let fieldName = 'model';
    if (role === 'vision') fieldName = 'vision_model';
    else if (role === 'fallback') fieldName = 'fallback_model';
    else if (role === 'chain' && Number.isInteger(idx)) fieldName = 'chain_' + idx + '_model';
    const input = form && form.elements ? form.elements[fieldName] : null;
    if (!input || !tgt.value) return;
    input.value = tgt.value;
    input.dispatchEvent(new Event('input', { bubbles: true }));
    if (form) S.data.aiModuleDraft = collectAIModuleForm(form);
    return;
  }
  if (act === 'ai-provider-template' || act === 'ai-chain-template') {
    const form = document.querySelector('form[data-form="ai-save-module"]');
    const d = form ? collectAIModuleForm(form) : (S.data.aiModuleDraft || {});
    const role = tgt.dataset.role || 'chain';
    const tplId = tgt.value || '';
    const tpl = tplId ? (Array.isArray(S.data.aiTemplates) ? S.data.aiTemplates : []).find(tp => tp.id === tplId) : null;
    if (tpl) {
      if (role === 'primary') {
        d.provider = tpl.id;
        d.base_url = tpl.base_url || '';
        d.api_format = tpl.api_format || 'auto';
        d.model = tpl.default_model || d.model || '';
        delete S.data.aiModels; delete S.data.aiModelsInfo;
        delete S.data.aiVisionModels; delete S.data.aiVisionModelsInfo;
      } else if (role === 'fallback') {
        d.fallback_provider = tpl.id;
        d.fallback_base_url = tpl.base_url || '';
        d.fallback_api_format = tpl.api_format || 'auto';
        d.fallback_model = tpl.default_model || d.fallback_model || '';
        delete S.data.aiFallbackModels; delete S.data.aiFallbackModelsInfo;
      } else {
        const list = Array.isArray(d.chain) ? d.chain.slice() : (Array.isArray(S.data.aiChain) ? S.data.aiChain.slice() : []);
        const idx = Number(tgt.dataset.idx !== undefined ? tgt.dataset.idx : tgt.dataset.index);
        if (Number.isInteger(idx) && idx >= 0 && idx < list.length) {
          const old = list[idx] || {};
          list[idx] = {
            provider: tpl.id,
            base_url: tpl.base_url || '',
            api_format: tpl.api_format || 'auto',
            model: tpl.default_model || old.model || '',
            api_key: old.api_key || '',
            has_api_key: !!old.has_api_key,
          };
        }
        d.chain = list;
        delete S.data.aiChainModels; delete S.data.aiChainModelsInfo;
      }
    }
    S.data.aiModuleDraft = d;
    rerender();
    return;
  }
  if (act === 'ai-provider-change') {
    const form = document.querySelector('form[data-form="ai-save-module"]');
    const d = form ? collectAIModuleForm(form) : (S.data.aiModuleDraft || {});
    const role = tgt.dataset.role || 'primary';
    const provider = (tgt.value || '').trim();
    const tpl = (Array.isArray(S.data.aiTemplates) ? S.data.aiTemplates : []).find(tp => tp.id === provider);
    if (role === 'primary') {
      d.provider = provider;
      if (tpl) {
        d.base_url = tpl.base_url || '';
        d.api_format = tpl.api_format || 'auto';
        if (!d.model && tpl.default_model) d.model = tpl.default_model;
      }
      delete S.data.aiModels; delete S.data.aiModelsInfo;
      delete S.data.aiVisionModels; delete S.data.aiVisionModelsInfo;
    } else if (role === 'fallback') {
      d.fallback_provider = provider;
      if (tpl) {
        d.fallback_base_url = tpl.base_url || '';
        d.fallback_api_format = tpl.api_format || 'auto';
        if (!d.fallback_model && tpl.default_model) d.fallback_model = tpl.default_model;
      }
      delete S.data.aiFallbackModels; delete S.data.aiFallbackModelsInfo;
    } else {
      const list = Array.isArray(d.chain) ? d.chain.slice() : (Array.isArray(S.data.aiChain) ? S.data.aiChain.slice() : []);
      const idx = Number(tgt.dataset.index !== undefined ? tgt.dataset.index : tgt.dataset.idx);
      if (Number.isInteger(idx) && idx >= 0 && idx < list.length) {
        const old = list[idx] || {};
        const next = Object.assign({}, old, { provider });
        if (tpl) {
          next.base_url = tpl.base_url || '';
          next.api_format = tpl.api_format || 'auto';
          if (!old.model && tpl.default_model) next.model = tpl.default_model;
        }
        list[idx] = next;
      }
      d.chain = list;
      delete S.data.aiChainModels; delete S.data.aiChainModelsInfo;
    }
    S.data.aiModuleDraft = d;
    rerender();
    return;
  }
  if (tgt.dataset && tgt.dataset.pageSize) {
    const kind = tgt.dataset.pageSize;
    S.data.pages = S.data.pages || {};
    S.data.pages[kind] = { size: parseInt(tgt.value, 10) || 25, page: 0 };
    rerender();
    return;
  }
  if (tgt.dataset && tgt.dataset.auditSize) {
    const size = parseInt(tgt.value, 10) || 25;
    S.auditPage = { size, cursors: [0] };
    try { await loadAudit(); rerender(); } catch (err) { toast(err.message, true); }
    return;
  }
  if (act === 'ai-memory-toggle') {
    try {
      await api('POST', '/ai/memories/' + encodeURIComponent(tgt.dataset.id) + '/active', { active: !!tgt.checked });
      toast(t('saved'));
    } catch (e) { toast(e.message, true); }
    return;
  } else if (act === 'ai-memory-file-toggle') {
    try {
      await api('POST', '/ai/memory-files/' + encodeURIComponent(tgt.dataset.id) + '/active', { active: !!tgt.checked });
      toast(t('saved'));
    } catch (e) { toast(e.message, true); }
    return;
  } else if (act === 'ai-knowledge-toggle') {
    try {
      await api('POST', '/ai/knowledge/' + encodeURIComponent(tgt.dataset.id) + '/active', { active: !!tgt.checked });
      toast(t('saved'));
    } catch (e) { toast(e.message, true); }
    return;
  } else if (act === 'chat-account') {
    S.accountId = tgt.value; S.chatId = null; S.data.messages = null; S.data.messagesLoadingOlder = false;
    await loadView('chats');
  } else if (act === 'client-select') {
    const next = tgt.value;
    saveClientId(next);
    if (S.wizard.forClient !== next) {
      S.wizard = { selected: {}, level: 'read_only', perms: {}, filter: '', manual: '', busy: false, forClient: next };
    }
    rerender();
  } else if (act === 'access-level') {
    S.accessLevel = tgt.value;
  } else if (act === 'perm-toggle') {
    S.customPerms[tgt.dataset.perm] = tgt.checked ? 'allow' : 'deny';
  } else if (act === 'wizard-chat') {
    const id = tgt.dataset.chat;
    if (tgt.checked) S.wizard.selected[id] = true; else delete S.wizard.selected[id];
    const box = tgt.closest('.chat-check');
    if (box) box.classList.toggle('selected', tgt.checked);
    updateWizardSelectedUI();
  } else if (act === 'wizard-perm') {
    ensureWizardPerms();
    const op = tgt.dataset.perm;
    S.wizard.perms[op] = tgt.checked ? 'allow' : 'deny';
    for (const g of CHAT_PERM_GROUPS) {
      if (g.ops.indexOf(op) < 0) continue;
      const ops = g.ops.filter(x => chatPermKeys().includes(x));
      const grp = document.querySelector('[data-action="wizard-group"][data-group="' + g.key + '"]');
      if (grp) grp.checked = ops.length > 0 && ops.every(x => S.wizard.perms[x] === 'allow');
    }
  } else if (act === 'wizard-group') {
    ensureWizardPerms();
    const g = CHAT_PERM_GROUPS.find(x => x.key === tgt.dataset.group);
    if (g) {
      const ops = g.ops.filter(x => chatPermKeys().includes(x));
      for (const op of ops) S.wizard.perms[op] = tgt.checked ? 'allow' : 'deny';
      document.querySelectorAll('[data-action="wizard-perm"]').forEach(cb => {
        if (ops.indexOf(cb.dataset.perm) >= 0) cb.checked = tgt.checked;
      });
    }
  } else if (tgt.dataset && tgt.dataset.shareField) {
    const idx = Number(tgt.dataset.shareIdx);
    const drafts = S.data.driveShares || [];
    if (!drafts[idx]) return;
    const field = tgt.dataset.shareField;
    if (field === 'read_only') drafts[idx][field] = !!tgt.checked;
    else if (field === 'max_file_mb' || field === 'max_total_mb') drafts[idx][field] = tgt.value;
    else drafts[idx][field] = tgt.value;
  }
});

function updateWizardSelectedUI() {
  const n = Object.keys(S.wizard.selected || {}).filter(k => S.wizard.selected[k]).length;
  const cnt = el('wizard-selected-count');
  if (cnt) cnt.textContent = t('wizard_selected') + ': ' + n;
  const apply = document.querySelector('[data-action="wizard-apply"]');
  if (apply) apply.disabled = S.wizard.busy || !n;
}

document.addEventListener('input', async (e) => {
  const tgt = e.target;
  if (tgt && tgt.id === 'wizard-filter') {
    S.wizard.filter = tgt.value;
    const list = el('wizard-chat-list');
    if (list) list.innerHTML = wizardChatListHTML();
  } else if (tgt && tgt.id === 'wizard-manual') {
    S.wizard.manual = tgt.value;
  } else if (tgt && tgt.dataset && tgt.dataset.oauthFilter) {
    const key = tgt.dataset.oauthFilter;
    const of = S.data.oauthFilters || (S.data.oauthFilters = { clientQuery: '', grantStatus: 'active', grantQuery: '', consentQuery: '' });
    of[key] = tgt.value;
    const kind = { clientQuery: 'oauthClients', grantQuery: 'oauthGrants', consentQuery: 'oauthConsents' }[key];
    if (kind) pageCfg(kind).page = 0;
    const id = tgt.id;
    const pos = tgt.selectionStart;
    rerender();
    const next = id ? document.getElementById(id) : null;
    if (next) {
      next.focus();
      try { next.setSelectionRange(pos, pos); } catch (err) { /* not supported */ }
    }
  } else if (tgt && tgt.dataset && tgt.dataset.shareField) {
    const idx = Number(tgt.dataset.shareIdx);
    const drafts = S.data.driveShares || [];
    if (!drafts[idx]) return;
    const field = tgt.dataset.shareField;
    if (field === 'read_only') drafts[idx][field] = !!tgt.checked;
    else drafts[idx][field] = tgt.value;
  }
});

document.addEventListener('click', async (e) => {
  const docLink = e.target.closest('a[data-doc-name]');
  if (docLink) {
    e.preventDefault();
    const name = docLink.dataset.docName || '';
    if (!name) return;
    try {
      const res = await api('GET', '/docs/' + encodeURIComponent(name));
      S.data.docName = res.name || name;
      S.data.docContent = res.content || '';
      rerender();
      const body = document.querySelector('.help-doc-body');
      if (body) body.scrollTop = 0;
    } catch (err) { toast(err.message, true); }
    return;
  }
  const anchor = e.target.closest('a[data-md-anchor]');
  if (anchor) {
    e.preventDefault();
    const id = anchor.dataset.mdAnchor || '';
    const root = anchor.closest('.help-doc-body');
    const escapedId = (typeof CSS !== 'undefined' && CSS.escape) ? CSS.escape(id) : id;
    const target = root && escapedId ? root.querySelector('#' + escapedId) : null;
    if (target && target.scrollIntoView) target.scrollIntoView({ behavior: 'smooth', block: 'start' });
    return;
  }
  const btn = e.target.closest('[data-action]');
  if (!btn) return;
  const action = btn.dataset.action;
  if (action === 'perm-toggle' || action === 'access-level' || action === 'chat-account' || action === 'client-select' ||
    action === 'wizard-chat' || action === 'wizard-perm' || action === 'wizard-group') return;
  try {
    if (action === 'ai-model-pick') {
      const form = btn.closest('form[data-form="ai-save-module"]');
      const role = btn.dataset.role || 'primary';
      const idx = btn.dataset.index !== undefined ? Number(btn.dataset.index) : undefined;
      let fieldName = 'model';
      if (role === 'vision') fieldName = 'vision_model';
      else if (role === 'fallback') fieldName = 'fallback_model';
      else if (role === 'chain' && Number.isInteger(idx)) fieldName = 'chain_' + idx + '_model';
      const input = form && form.elements ? form.elements[fieldName] : null;
      const value = btn.dataset.value || '';
      if (input && value) {
        input.value = value;
        input.dispatchEvent(new Event('input', { bubbles: true }));
        if (form) S.data.aiModuleDraft = collectAIModuleForm(form);
      }
      const picker = btn.closest('details.ai-picker');
      if (picker) picker.open = false;
      const summary = picker ? picker.querySelector('summary') : null;
      if (summary && value) { summary.textContent = value; summary.title = value; }
      return;
    }
    if (action === 'client-pick') {
      const next = btn.dataset.id;
      saveClientId(next);
      if (S.wizard.forClient !== next) {
        S.wizard = { selected: {}, level: 'read_only', perms: {}, filter: '', manual: '', busy: false, forClient: next };
      }
      rerender();
      return;
    }
    if (action === 'storage-pick') {
      S.data.storageVaultId = btn.dataset.id;
      S.data.storageLogsDays = 0;
      if (S.data.pages && S.data.pages.storageLogs) S.data.pages.storageLogs.page = 0;
      await loadView('storage');
      return;
    }
    if (action === 'nav') {
      clearAuthPoll();
      S.view = btn.dataset.view;
      if (btn.dataset.tab) S.data.deliveryTab = btn.dataset.tab;
      if (btn.dataset.accountsTab) S.accountsTab = btn.dataset.accountsTab;
      syncViewHash(S.view);
      render();
      await loadView(S.view);
    } else if (action === 'storage-refresh') {
      await loadView('storage', true);
    } else if (action === 'storage-delete') {
      if (!confirm(t('storage_delete_confirm'))) return;
      await api('DELETE', '/storage/vaults/' + encodeURIComponent(btn.dataset.id));
      S.data.storageVaultId = null;
      S.data.storageLogsDays = 0;
      toast(t('saved'));
      await loadView('storage');
    } else if (action === 'storage-logs-days') {
      S.data.storageLogsDays = Number(btn.dataset.days || 0);
      if (S.data.pages && S.data.pages.storageLogs) S.data.pages.storageLogs.page = 0;
      await loadView('storage');
    } else if (action === 'accounts-tab') {
      S.accountsTab = btn.dataset.tab || 'list';
      rerender();
    } else if (action === 'page-prev') {
      const c = pageCfg(btn.dataset.kind);
      if (Number(c.page) > 0) { c.page = Number(c.page) - 1; rerender(); }
    } else if (action === 'page-next') {
      const c = pageCfg(btn.dataset.kind);
      c.page = (Number(c.page) || 0) + 1;
      rerender();
    } else if (action === 'audit-prev') {
      if (S.auditPage.cursors.length > 1) {
        S.auditPage.cursors.pop();
        await loadAudit();
        rerender();
      }
    } else if (action === 'audit-next') {
      const list = S.data.audit || [];
      const last = list.length ? list[list.length - 1] : null;
      if (last && last.id) {
        S.auditPage.cursors.push(Number(last.id));
        await loadAudit();
        rerender();
      }
    } else if (action === 'dashboard-refresh') {
      await loadView('dashboard', true);
    } else if (action === 'wizard-preset') {
      S.wizard.level = btn.dataset.level || 'read_only';
      ensureWizardPerms();
      rerender();
    } else if (action === 'wizard-select-all') {
      const filter = String(S.wizard.filter || '').trim().toLowerCase();
      for (const ch of (S.data.wizardChats || [])) {
        const match = !filter || String(ch.id).toLowerCase().includes(filter) ||
          String(ch.title || '').toLowerCase().includes(filter) ||
          (ch.accounts || []).some(a => String(a).toLowerCase().includes(filter));
        if (match) S.wizard.selected[ch.id] = true;
      }
      rerender();
    } else if (action === 'wizard-clear') {
      S.wizard.selected = {};
      rerender();
    } else if (action === 'wizard-add-manual') {
      const inp = el('wizard-manual');
      const id = (inp ? inp.value : S.wizard.manual || '').trim();
      if (!id) throw new Error(t('chat_id') + ' required');
      if (!(S.data.wizardChats || []).some(ch => ch.id === id)) {
        if (!S.data.wizardChats) S.data.wizardChats = [];
        S.data.wizardChats.unshift({ id, title: id, type: '', accounts: [], account_ids: [] });
      }
      S.wizard.selected[id] = true;
      S.wizard.manual = '';
      toast(t('wizard_manual_added') + ': ' + id);
      rerender();
    } else if (action === 'wizard-refresh-chats') {
      S.data.wizardLoaded = false;
      S.data.wizardLoading = true;
      rerender();
      S.data.accounts = null;
      await loadWizardChats(true);
      rerender();
    } else if (action === 'wizard-apply') {
      const ids = Object.keys(S.wizard.selected || {}).filter(k => S.wizard.selected[k]);
      if (!ids.length) { toast(t('wizard_no_selection'), true); return; }
      const level = S.wizard.level || 'read_only';
      const clientID = btn.dataset.client || S.clientId;
      S.wizard.busy = true;
      rerender();
      let done = 0;
      try {
        for (const chatID of ids) {
          const body = { chat_id: chatID, level: level };
          if (level === 'read_send') { body.level = 'custom'; body.permissions = chatPermsForLevel('read_send'); }
          else if (level === 'custom') { body.permissions = chatPermsForLevel('custom'); }
          await api('POST', '/clients/' + encodeURIComponent(clientID) + '/chat-access', body);
          done++;
        }
        S.wizard.selected = {};
        S.wizard.busy = false;
        S.data.clients = null;
        toast(t('wizard_applied') + ': ' + done);
        await loadView('clients');
      } catch (err) {
        S.wizard.busy = false;
        S.data.clients = null;
        try { await loadView('clients'); } catch (err2) { /* ignore */ }
        throw err;
      }
    } else if (action === 'doc-open') {
      const name = btn.dataset.name || '';
      if (!name) return;
      const res = await api('GET', '/docs/' + encodeURIComponent(name));
      S.data.docName = res.name || name;
      S.data.docContent = res.content || '';
      rerender();
    } else if (action === 'theme') {
      applyTheme(S.theme === 'dark' ? 'light' : 'dark', true);
      const label = themeToggleLabel(S.theme);
      btn.textContent = themeToggleIcon(S.theme);
      btn.title = label;
      btn.setAttribute('aria-label', label);
    } else if (action === 'lang') {
      S.lang = S.lang === 'ru' ? 'en' : 'ru';
      localStorage.setItem('pgw_lang_v3', S.lang);
      document.documentElement.lang = S.lang;
      await loadView(S.view);
    } else if (action === 'logout') {
      await api('POST', '/logout', {});
      S.status = { initialized: true, authenticated: false };
      S.meta = null;
      S.csrf = '';
      S.data = {};
      S.view = 'dashboard';
      clearAuthPoll();
      try { history.replaceState(null, '', location.pathname); } catch (e) { /* ignore */ }
      render();
    } else if (action === 'save-emergency') {
      const em = {};
      document.querySelectorAll('[data-em]').forEach(cb => { em[cb.dataset.em] = cb.checked; });
      await api('PUT', '/emergency', em);
      toast(t('saved'));
      await loadView(S.view);
    } else if (action === 'viber-discover') {
      S.data.viberDiscover = await api('GET', '/viber-local/discover');
      rerender();
    } else if (action === 'attachment-download') {
      const res = await fetch(btn.dataset.url, { credentials: 'same-origin' });
      if (!res.ok) {
        let msg = 'HTTP ' + res.status;
        try { const j = await res.json(); msg = j.error || msg; } catch (err) { /* ignore */ }
        throw new Error(msg);
      }
      const blob = await res.blob();
      const cd = res.headers.get('Content-Disposition') || '';
      const fm = /filename="?([^";]+)"?/.exec(cd);
      const name = fm ? fm[1] : (btn.dataset.name || 'attachment');
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url; a.download = name; document.body.appendChild(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 5000);
    } else if (action === 'ai-test-session-select') {
      const r = await api('GET', '/ai/test-sessions/' + encodeURIComponent(btn.dataset.id));
      S.data.aiTestSession = r.session || null;
      S.data.aiTestMessages = r.messages || [];
      S.data.aiTestResult = null;
      rerender();
    } else if (action === 'stats-page') {
      const st = S.stats || (S.stats = { days: 30, account: '', chat: '', page: 1, pageSize: 20 });
      const d = S.data.aiDashboard || {};
      const ps = Number(d.page_size || st.pageSize || 20) || 20;
      const total = Math.max(Number(d.draft_total || 0), Number(d.usage_total || 0));
      const pages = Math.max(1, Math.ceil(total / ps));
      const cur = Number(d.page || st.page || 1) || 1;
      const dir = btn.dataset.dir === 'next' ? 1 : -1;
      const next = Math.max(1, Math.min(pages, cur + dir));
      if (next !== cur) {
        st.page = next;
        try { await loadStatsView(); rerender(); } catch (err) { toast(err.message, true); }
      }
    } else if (action === 'stats-reset') {
      S.stats = { days: 30, account: '', chat: '', page: 1, pageSize: (S.stats && S.stats.pageSize) || 20 };
      try { await loadStatsView(); rerender(); } catch (err) { toast(err.message, true); }
    } else if (action === 'ai-test-session-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/ai/test-sessions/' + encodeURIComponent(btn.dataset.id));
      if (S.data.aiTestSession && S.data.aiTestSession.id === btn.dataset.id) {
        S.data.aiTestSession = null;
        S.data.aiTestMessages = [];
        S.data.aiTestResult = null;
      }
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-refresh') {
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
      await loadView('ai', true);
    } else if (action === 'ai-test') {
      const role = btn.dataset.role || 'primary';
      const idx = btn.dataset.index !== undefined ? Number(btn.dataset.index) : undefined;
      const form = document.querySelector('form[data-form="ai-save-module"]');
      const d = form ? collectAIModuleForm(form) : {};
      S.data.aiModuleDraft = d;
      const body = aiOverrideBody(d, role, idx);
      if (!body) {
        S.data.aiTest = { ok: false, role, index: idx, detail: 'chain entry is not configured' };
        rerender();
        return;
      }
      try {
        const res = await api('POST', '/ai/test', body);
        const meta = { role: res.role || role };
        if (role === 'chain') meta.index = idx;
        S.data.aiTest = Object.assign({}, res, meta);
      } catch (err) {
        S.data.aiTest = { ok: false, role, index: idx, detail: err.message };
      }
      rerender();
    } else if (action === 'ai-load-models') {
      const role = btn.dataset.role || 'primary';
      const idx = btn.dataset.index !== undefined ? Number(btn.dataset.index) : undefined;
      const form = document.querySelector('form[data-form="ai-save-module"]');
      const d = form ? collectAIModuleForm(form) : {};
      S.data.aiModuleDraft = d;
      const setLoading = (state) => {
        if (role === 'fallback') S.data.aiFallbackModelsLoading = state;
        else if (role === 'vision') S.data.aiVisionModelsLoading = state;
        else if (role === 'chain') {
          if (!S.data.aiChainModelsLoading || typeof S.data.aiChainModelsLoading !== 'object') S.data.aiChainModelsLoading = {};
          if (Number.isInteger(idx)) S.data.aiChainModelsLoading[idx] = state;
        } else S.data.aiModelsLoading = state;
      };
      setLoading(true);
      rerender();
      let models = [];
      let info = { ok: false, detail: '', count: 0 };
      const body = role === 'vision' ? aiOverrideBody(d, 'primary') : aiOverrideBody(d, role, idx);
      if (body) {
        try {
          const res = await api('POST', '/ai/models', body);
          models = Array.isArray(res.models) ? res.models : [];
          info = { ok: res.ok !== false, detail: res.detail || '', count: models.length };
        } catch (err) {
          info = { ok: false, detail: err.message, count: 0 };
        }
      } else {
        info = { ok: false, detail: 'chain entry is not configured', count: 0 };
      }
      setLoading(false);
      if (role === 'fallback') { S.data.aiFallbackModels = models; S.data.aiFallbackModelsInfo = info; }
      else if (role === 'vision') { S.data.aiVisionModels = models; S.data.aiVisionModelsInfo = info; }
      else if (role === 'chain') {
        if (!S.data.aiChainModels || typeof S.data.aiChainModels !== 'object') S.data.aiChainModels = {};
        if (!S.data.aiChainModelsInfo || typeof S.data.aiChainModelsInfo !== 'object') S.data.aiChainModelsInfo = {};
        if (Number.isInteger(idx)) { S.data.aiChainModels[idx] = models; S.data.aiChainModelsInfo[idx] = info; }
      }
      else { S.data.aiModels = models; S.data.aiModelsInfo = info; }
      rerender();
    } else if (action === 'ai-chain-add' || action === 'ai-chain-remove' || action === 'ai-chain-up' || action === 'ai-chain-down') {
      const form = document.querySelector('form[data-form="ai-save-module"]');
      const d = form ? collectAIModuleForm(form) : (S.data.aiModuleDraft || {});
      const list = Array.isArray(d.chain) ? d.chain.slice() : (Array.isArray(S.data.aiChain) ? S.data.aiChain.slice() : []);
      const idx = btn.dataset.index !== undefined ? Number(btn.dataset.index) : -1;
      const maxChain = S.data.aiMaxChain || 8;
      if (action === 'ai-chain-add') {
        if (list.length < maxChain) {
          list.push({ provider: d.provider || 'openai-compatible', base_url: '', model: '', api_format: 'auto', api_key: '', has_api_key: false });
        }
      } else if (action === 'ai-chain-remove') {
        if (idx >= 0 && idx < list.length) list.splice(idx, 1);
        delete S.data.aiChainModels;
        delete S.data.aiChainModelsInfo;
      } else if (action === 'ai-chain-up') {
        if (idx > 0 && idx < list.length) {
          const tmp = list[idx - 1]; list[idx - 1] = list[idx]; list[idx] = tmp;
        }
        delete S.data.aiChainModels;
        delete S.data.aiChainModelsInfo;
      } else if (action === 'ai-chain-down') {
        if (idx >= 0 && idx < list.length - 1) {
          const tmp = list[idx + 1]; list[idx + 1] = list[idx]; list[idx] = tmp;
        }
        delete S.data.aiChainModels;
        delete S.data.aiChainModelsInfo;
      }
      d.chain = list;
      S.data.aiModuleDraft = d;
      rerender();
    } else if (action === 'ai-chat-new') {
      S.data.aiChatTarget = null;
      S.data.aiChatEdit = null;
      rerender();
    } else if (action === 'ai-chat-select') {
      const accID = btn.dataset.account || '';
      const chatID = btn.dataset.chat || '';
      S.data.aiChatTarget = { account_id: accID, chat_id: chatID };
      S.data.aiChatEdit = await api('GET', '/ai/chats/' + encodeURIComponent(accID) + '/' + encodeURIComponent(chatID));
      rerender();
    } else if (action === 'ai-draft-save') {
      const id = btn.dataset.id;
      const ta = document.querySelector('[data-draft-text="' + CSS.escape(id) + '"]');
      if (!ta) return;
      await api('POST', '/ai/drafts/' + encodeURIComponent(id) + '/edit', { text: ta.value });
      toast(t('saved'));
      await reloadAIDraftView();
    } else if (action === 'ai-draft-approve') {
      const id = btn.dataset.id;
      const ta = document.querySelector('[data-draft-text="' + CSS.escape(id) + '"]');
      if (ta && ta.value !== (ta.dataset.orig || '')) {
        await api('POST', '/ai/drafts/' + encodeURIComponent(id) + '/edit', { text: ta.value });
      }
      await api('POST', '/ai/drafts/' + encodeURIComponent(id) + '/approve', {});
      toast(t('saved'));
      await reloadAIDraftView();
    } else if (action === 'ai-draft-reject') {
      if (!confirm(t('confirm'))) return;
      await api('POST', '/ai/drafts/' + encodeURIComponent(btn.dataset.id) + '/reject', {});
      toast(t('saved'));
      await reloadAIDraftView();
    } else if (action === 'ai-draft-bulk') {
      const op = btn.dataset.op === 'reject' ? 'reject' : 'approve';
      if (op === 'reject' && !confirm(t('confirm'))) return;
      await api('POST', '/ai/drafts/bulk', { account_id: btn.dataset.account || '', chat_id: btn.dataset.chat || '', action: op });
      toast(t('saved'));
      await reloadAIDraftView();
    } else if (action === 'ai-memory-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/ai/memories/' + encodeURIComponent(btn.dataset.id));
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-memory-file-save') {
      const card = btn.closest('.sec-card');
      const val = (n) => { const el = card ? card.querySelector('[data-mf="' + n + '"]') : null; return el ? el.value.trim() : ''; };
      const body = {
        id: btn.dataset.id, title: val('title'), content: val('content'), scope: val('scope'),
        account_id: val('account_id'), chat_id: val('chat_id'), group_id: val('group_id'),
      };
      if (!body.content) throw new Error(t('ai_mf_content'));
      await api('PUT', '/ai/memory-files/' + encodeURIComponent(btn.dataset.id), body);
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-memory-file-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/ai/memory-files/' + encodeURIComponent(btn.dataset.id));
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-shared-auto-link') {
      await api('POST', '/ai/shared-groups/auto-link', {});
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-shared-unlink') {
      if (!confirm(t('confirm'))) return;
      await api('POST', '/ai/shared-groups/unlink', { account_id: btn.dataset.account || '', chat_id: btn.dataset.chat || '' });
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-sentry-refresh') {
      await loadView('ai', true);
    } else if (action === 'ai-sentry-detail') {
      try {
        S.data.aiSentryDetail = await api('GET', '/ai/sentry/issues/' + encodeURIComponent(btn.dataset.id));
        rerender();
      } catch (err) { toast(err.message, true); }
    } else if (action === 'ai-sentry-notify') {
      await api('POST', '/ai/sentry/notify', { issue_id: btn.dataset.id, note: '' });
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-fortenlog-refresh') {
      await loadView('ai', true);
    } else if (action === 'ai-fortenlog-page') {
      const kind = btn.dataset.kind || '';
      const offset = Math.max(0, parseInt(btn.dataset.offset, 10) || 0);
      const pg = fortenlogPageState();
      if (kind === 'releases') { pg.relOffset = offset; await loadFortenlogLists(); }
      else if (kind === 'issues') { pg.issueOffset = offset; await loadFortenlogLists(); }
      else if (kind === 'events') { pg.evOffset = offset; await loadFortenlogEvents(); }
      rerender();
    } else if (action === 'ai-fortenlog-detail') {
      const pid = fortenlogSelectedProject();
      const id = btn.dataset.id || '';
      if (!id) return;
      try {
        const q = pid ? '?project_id=' + encodeURIComponent(pid) : '';
        S.data.aiFortenlogDetail = await api('GET', '/ai/fortenlog/issues/' + encodeURIComponent(id) + q);
        S.data.aiFortenlogEventDetail = null;
        const pg = fortenlogPageState();
        pg.evOffset = 0;
        await loadFortenlogEvents();
        rerender();
      } catch (err) { toast(err.message, true); }
    } else if (action === 'ai-fortenlog-event') {
      const pid = fortenlogSelectedProject();
      const detail = S.data.aiFortenlogDetail || {};
      const evID = btn.dataset.id || '';
      if (!pid || !detail.id || !evID) return;
      try {
        S.data.aiFortenlogEventDetail = await api('GET', '/ai/fortenlog/issues/' + encodeURIComponent(detail.id) + '/events/' + encodeURIComponent(evID) + '?project_id=' + encodeURIComponent(pid));
        rerender();
      } catch (err) { toast(err.message, true); }
    } else if (action === 'ai-fortenlog-notify') {
      const pid = fortenlogSelectedProject();
      const body = { issue_id: btn.dataset.id, note: '' };
      if (pid) body.project_id = pid;
      await api('POST', '/ai/fortenlog/notify', body);
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-tab') {
      const tab = btn.dataset.tab || 'overview';
      const legacy = ['providers', 'chats', 'knowledge', 'memory', 'sentry', 'fortenlog', 'import', 'testchat'];
      if (legacy.indexOf(tab) >= 0) {
        S.data.aiTab = 'settings';
        S.data.aiSettingsTab = tab;
      } else {
        S.data.aiTab = tab;
        if (tab !== 'projects') { S.data.aiProjectOpen = ''; S.data.aiProjectTab = 'overview'; S.data.aiTestProject = ''; }
      }
      delete S.data.aiTest;
      rerender();
    } else if (action === 'ai-settings-tab') {
      S.data.aiSettingsTab = btn.dataset.tab || 'providers';
      S.data.aiTab = 'settings';
      rerender();
    } else if (action === 'ai-project-open') {
      S.data.aiTab = 'projects';
      S.data.aiProjectOpen = btn.dataset.id || '';
      S.data.aiProjectTab = 'overview';
      S.data.aiTestProject = '';
      S.data.aiTestSession = null;
      S.data.aiTestMessages = [];
      rerender();
    } else if (action === 'ai-project-tab') {
      S.data.aiTab = 'projects';
      S.data.aiProjectTab = btn.dataset.tab || 'overview';
      if (S.data.aiProjectOpen) {
        if (S.data.aiProjectTab === 'testchat') {
          S.data.aiTestProject = S.data.aiProjectOpen;
        } else if (S.data.aiTestProject === S.data.aiProjectOpen) {
          S.data.aiTestProject = '';
        }
      }
      S.data.aiTestSession = null;
      S.data.aiTestMessages = [];
      rerender();
    } else if (action === 'ai-project-back') {
      S.data.aiProjectOpen = '';
      S.data.aiProjectTab = 'overview';
      S.data.aiTestProject = '';
      S.data.aiTestSession = null;
      S.data.aiTestMessages = [];
      delete S.data.aiTest;
      rerender();
    } else if (action === 'ai-project-test') {
      S.data.aiTab = 'projects';
      S.data.aiProjectOpen = btn.dataset.id || '';
      S.data.aiProjectTab = 'testchat';
      S.data.aiTestProject = btn.dataset.id || '';
      S.data.aiTestSession = null;
      S.data.aiTestMessages = [];
      rerender();
    } else if (action === 'ai-project-delete') {
      if (!confirm(t('ai_proj_delete') + ': ' + (btn.dataset.name || '') + '?')) return;
      await api('DELETE', '/ai/projects/' + encodeURIComponent(btn.dataset.id));
      if (S.data.aiProjectOpen === btn.dataset.id) {
        S.data.aiProjectOpen = '';
        S.data.aiProjectTab = 'overview';
      }
      if (S.data.aiTestProject === btn.dataset.id) S.data.aiTestProject = '';
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-test-user-pick') {
      S.data.aiTestSender = btn.dataset.user || 'Client';
      rerender();
    } else if (action === 'ai-test-user-add') {
      const name = (prompt(t('ai_test_user_ph')) || '').trim();
      if (!name) return;
      const sid = (S.data.aiTestSession && S.data.aiTestSession.id) || '';
      if (sid) {
        const key = 'aiTestUsers:' + sid;
        const users = Array.isArray(S.data[key]) && S.data[key].length ? S.data[key] : [t('ai_test_client') + ' 1', t('ai_test_client') + ' 2'];
        if (users.indexOf(name) < 0) users.push(name);
        S.data[key] = users;
      }
      S.data.aiTestSender = name;
      rerender();
    } else if (action === 'ai-knowledge-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/ai/knowledge/' + encodeURIComponent(btn.dataset.id));
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-import-apply' || action === 'ai-import-analyze') {
      await runAIImport(action === 'ai-import-analyze' ? 'analyze' : 'apply', btn);
    } else if (action === 'ai-repo-sync') {
      btn.disabled = true;
      try {
        await api('POST', '/ai/repos/' + encodeURIComponent(btn.dataset.id) + '/sync', {});
        toast(t('saved'));
        await loadView('ai');
      } finally { btn.disabled = false; }
    } else if (action === 'ai-repo-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/ai/repos/' + encodeURIComponent(btn.dataset.id));
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'ai-site-sync') {
      btn.disabled = true;
      try {
        await api('POST', '/ai/sites/' + encodeURIComponent(btn.dataset.id) + '/sync', {});
        toast(t('saved'));
        await loadView('ai');
      } finally { btn.disabled = false; }
    } else if (action === 'ai-site-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/ai/sites/' + encodeURIComponent(btn.dataset.id));
      toast(t('saved'));
      await loadView('ai');
    } else if (action === 'secretary-refresh') {
      await loadView(S.view, true);
    } else if (action === 'secretary-connection-status') {
      const status = btn.dataset.status || 'approved';
      if (status === 'rejected' && !confirm(t('sec_confirm_reject'))) return;
      const r = await api('POST', '/telegram-secretary/connections/status', { connection_id: btn.dataset.connection || '', status });
      S.data.secretaryStats = (r && r.stats) || null;
      toast(t('sec_status_updated'));
      await reloadAccountsView();
    } else if (action === 'secretary-bulk-status') {
      const status = btn.dataset.status || 'approved';
      if (status === 'rejected' && !confirm(t('sec_confirm_reject'))) return;
      const r = await api('POST', '/telegram-secretary/connections/bulk', { status });
      S.data.secretaryStats = (r && r.stats) || null;
      toast(t('sec_bulk_updated'));
      await reloadAccountsView();
    } else if (action === 'telegram-auth-qr') {
      const id = btn.dataset.id;
      const r = await api('POST', '/accounts/' + encodeURIComponent(id) + '/auth-qr', {});
      S.data.tgQR = { id, link: (r && r.qr) || '' };
      if (!S.data.tgQR.link) throw new Error(t('tg_error'));
      toast(t('tg_qr_hint'));
      rerender();
    } else if (action === 'telegram-status') {
      await reloadAccountsView();
    } else if (action === 'account-restart') {
      await api('POST', '/accounts/' + encodeURIComponent(btn.dataset.id) + '/restart', {});
      await reloadAccountsView();
    } else if (action === 'account-logout') {
      if (!confirm(t('confirm'))) return;
      await api('POST', '/accounts/' + encodeURIComponent(btn.dataset.id) + '/logout', {});
      await reloadAccountsView();
    } else if (action === 'account-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/accounts/' + encodeURIComponent(btn.dataset.id));
      if (S.accountId === btn.dataset.id) S.accountId = null;
      await reloadAccountsView();
    } else if (action === 'chats-refresh') {
      S.data.chats = (await api('GET', '/accounts/' + encodeURIComponent(S.accountId) + '/chats?' + chatsQuery(true))).chats || [];
      S.data.messagesLoadingOlder = false;
      rerender();
    } else if (action === 'chats-filter-reset') {
      S.chatFilter = { kind: '', query: '', unread: false, excludeArchived: false };
      S.msgFilter = { period: '', query: '' };
      await loadView('chats');
    } else if (action === 'chat-select') {
      S.chatId = btn.dataset.id;
      S.data.messages = [];
      S.data.messagesLoadingOlder = false;
      rerender();
      await loadView('chats');
    } else if (action === 'chat-refresh') {
      const m = await api('GET', '/accounts/' + encodeURIComponent(S.accountId) + '/chats/' + encodeURIComponent(S.chatId) + '/messages?' + messagesQuery(true));
      S.data.messages = m.messages || []; S.data.messagesMeta = m; S.data.messagesLoadingOlder = false; rerender();
    } else if (action === 'chat-load-older') {
      if (S.data.messagesLoadingOlder) return;
      const accID = S.accountId, chatID = S.chatId;
      const cur = S.data.messages || [];
      const beforeId = cur.length ? cur[cur.length - 1].id : '';
      if (!accID || !chatID || !beforeId) return;
      S.data.messagesLoadingOlder = true;
      rerender();
      try {
        const m = await api('GET', '/accounts/' + encodeURIComponent(accID) + '/chats/' + encodeURIComponent(chatID) + '/messages?' + messagesQuery(false, beforeId));
        if (S.accountId !== accID || S.chatId !== chatID) return;
        const seen = {};
        for (const x of cur) seen[x.id] = true;
        const older = (m.messages || []).filter(x => !seen[x.id]);
        S.data.messages = cur.concat(older);
        S.data.messagesMeta = Object.assign({}, S.data.messagesMeta || {}, { has_more: !!m.has_more });
      } finally {
        S.data.messagesLoadingOlder = false;
        rerender();
      }
    } else if (action === 'chat-delete') {
      const accID = S.accountId, chatID = S.chatId;
      if (!accID || !chatID) return;
      if (!confirm(t('chat_delete_confirm') + '\n' + (btn.dataset.title || chatID))) return;
      await api('DELETE', '/accounts/' + encodeURIComponent(accID) + '/chats/' + encodeURIComponent(chatID));
      if (S.accountId === accID && S.chatId === chatID) {
        S.chatId = null;
        S.data.messages = [];
        S.data.messagesMeta = {};
      }
      toast(t('chat_deleted'));
      await loadView('chats');
    } else if (action === 'chat-mark-read') {
      await api('POST', '/accounts/' + encodeURIComponent(S.accountId) + '/chats/' + encodeURIComponent(S.chatId) + '/mark-read', {});
      toast('OK');
      await loadView('chats');
    } else if (action === 'clients-refresh') {
      S.data.clients = null;
      S.data.oauthClients = null;
      await loadView('clients', true);
    } else if (action === 'client-rotate') {
      const r = await api('POST', '/clients/' + encodeURIComponent(S.clientId) + '/rotate-token', {});
      showToken(r.token);
    } else if (action === 'client-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/clients/' + encodeURIComponent(S.clientId));
      saveClientId(null); S.data.clients = null;
      await loadView('clients');
    } else if (action === 'client-grant-access') {
      const chatID = el('grant-chat-id').value.trim();
      const level = el('grant-level').value;
      if (!chatID) throw new Error('chat_id required');
      const body = { chat_id: chatID, level };
      if (level === 'custom') {
        body.permissions = {};
        for (const op of ((S.meta && S.meta.permissions) || [])) {
          body.permissions[op] = S.customPerms[op] === 'allow' ? 'allow' : 'deny';
        }
      }
      await api('POST', '/clients/' + encodeURIComponent(S.clientId) + '/chat-access', body);
      S.data.clients = null;
      toast(t('saved'));
      await loadView('clients');
    } else if (action === 'client-remove-access') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/clients/' + encodeURIComponent(S.clientId) + '/chat-access/' + encodeURIComponent(btn.dataset.chat));
      S.data.clients = null;
      await loadView('clients');
    } else if (action === 'delivery-tab') {
      S.data.deliveryTab = btn.dataset.tab || 'needs';
      if (S.data.pages && S.data.pages.deliveries) S.data.pages.deliveries.page = 0;
      rerender();
    } else if (action === 'approval-approve' || action === 'approval-reject') {
      await api('POST', '/approvals/' + encodeURIComponent(btn.dataset.id) + '/decide', { approve: action === 'approval-approve' });
      await loadView('deliveries');
    } else if (action === 'approval-revoke') {
      await api('POST', '/approvals/' + encodeURIComponent(btn.dataset.id) + '/revoke', {});
      await loadView('deliveries');
    } else if (action === 'outbox-cancel') {
      await api('POST', '/outbox/' + encodeURIComponent(btn.dataset.id) + '/cancel', {});
      await loadView('deliveries');
    } else if (action === 'outbox-retry') {
      await api('POST', '/outbox/' + encodeURIComponent(btn.dataset.id) + '/retry', {});
      await loadView('deliveries');
    } else if (action === 'export-download') {
      const res = await fetch('/api/exports/' + encodeURIComponent(btn.dataset.id) + '/download', { credentials: 'same-origin' });
      if (!res.ok) {
        let msg = 'HTTP ' + res.status;
        try { const j = await res.json(); msg = j.error || msg; } catch (err) { /* ignore */ }
        throw new Error(msg);
      }
      const blob = await res.blob();
      const cd = res.headers.get('Content-Disposition') || '';
      const m = /filename="?([^";]+)"?/.exec(cd);
      const name = m ? m[1] : (btn.dataset.id + '.json');
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url; a.download = name; document.body.appendChild(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 5000);
    } else if (action === 'export-cancel') {
      await api('POST', '/exports/' + encodeURIComponent(btn.dataset.id) + '/cancel', {});
      await loadView('exports');
    } else if (action === 'export-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/exports/' + encodeURIComponent(btn.dataset.id));
      await loadView('exports');
    } else if (action === 'totp-setup') {
      const r = await api('POST', '/totp/setup', {});
      const box = el('totp-box');
      if (box) {
        box.innerHTML = '<div class="notice"><div class="totp-box-inner">' +
          (r.qr_png ? '<img class="totp-qr" alt="' + esc(t('totp_qr_alt')) + '" src="' + esc(r.qr_png) + '">' : '') +
          '<div class="totp-details">' +
          '<div class="totp-secret"><span>' + esc(t('totp_secret_label')) + ':</span> <code>' + esc(r.secret) + '</code> ' + copyButton(r.secret) + '</div>' +
          '<div class="row"><span class="muted small">' + esc(t('totp_otpauth_label')) + ':</span> ' + copyButton(r.otpauth_url) + '</div>' +
          (r.qr_png ? '<p class="muted small">' + esc(t('totp_qr_hint')) + '</p>' : '') +
          '<form data-form="totp-enable" class="row form-row"><div class="field"><label>' + esc(t('totp_code_label')) + '</label><input name="code" inputmode="numeric" autocomplete="one-time-code" required></div>' +
          '<button type="submit">' + esc(t('totp_enable_btn')) + '</button></form>' +
          '</div></div></div>';
      }
    } else if (action === 'copy-text') {
      await copyText(btn.dataset.text || '');
    } else if (action === 'access-client-disable') {
      await api('POST', '/oauth/clients/' + encodeURIComponent(btn.dataset.id) + '/disabled', { disabled: btn.dataset.disabled === 'true' });
      await reloadOAuthView();
    } else if (action === 'access-client-revoke-all') {
      if (!confirm(t('confirm'))) return;
      await api('POST', '/oauth/clients/' + encodeURIComponent(btn.dataset.id) + '/revoke-all', {});
      toast(t('saved'));
      await reloadOAuthView();
    } else if (action === 'access-client-delete') {
      if (!confirm(t('confirm'))) return;
      await api('DELETE', '/oauth/clients/' + encodeURIComponent(btn.dataset.id));
      await reloadOAuthView();
    } else if (action === 'access-grant-revoke') {
      if (!confirm(t('confirm'))) return;
      await api('POST', '/oauth/grants/' + encodeURIComponent(btn.dataset.id) + '/revoke', {});
      await reloadOAuthView();
    } else if (action === 'oauth-grant-status') {
      const of = S.data.oauthFilters || (S.data.oauthFilters = { clientQuery: '', grantStatus: 'active', grantQuery: '', consentQuery: '' });
      of.grantStatus = btn.dataset.status || 'active';
      pageCfg('oauthGrants').page = 0;
      rerender();
    } else if (action === 'access-consent-delete') {
      if (!confirm(t('confirm'))) return;
      await api('POST', '/oauth/consents/delete', { client_id: btn.dataset.client, subject: btn.dataset.subject, resource: btn.dataset.resource });
      await reloadOAuthView();
    } else if (action === 'module-rotate') {
      if (!confirm(t('access_module_rotate_confirm'))) return;
      const r = await api('POST', '/modules/' + encodeURIComponent(btn.dataset.id) + '/rotate-credential', {});
      await loadView('access');
      if (r && r.credential) showSecretBox(t('access_module_credential_once'), r.credential);
    } else if (action === 'module-revoke') {
      if (!confirm(t('confirm'))) return;
      await api('POST', '/modules/' + encodeURIComponent(btn.dataset.id) + '/revoke-credential', {});
      toast(t('saved'));
      await loadView('access');
    } else if (action === 'module-test') {
      const r = await api('POST', '/modules/' + encodeURIComponent(btn.dataset.id) + '/test', {});
      if (!S.data.moduleTests) S.data.moduleTests = {};
      S.data.moduleTests[btn.dataset.id] = r;
      rerender();
    } else if (action === 'drive-share-add') {
      if (!S.data.driveShares) S.data.driveShares = [];
      S.data.driveShares.push({ name: '', path: '', read_only: true, max_file_mb: 50, allowed_extensions: '', max_total_mb: 500 });
      rerender();
    } else if (action === 'drive-share-remove') {
      const idx = Number(btn.dataset.idx);
      if (S.data.driveShares && S.data.driveShares[idx] !== undefined) S.data.driveShares.splice(idx, 1);
      rerender();
    } else if (action === 'copied') { /* no-op */ }
  } catch (err) {
    toast(err.message, true);
  }
});

forms['totp-enable'] = async (f) => {
  const r = await api('POST', '/totp/enable', { code: f.code.value });
  S.data.totpRecovery = Array.isArray(r.recovery_codes) ? r.recovery_codes : [];
  toast(t('totp_enabled'));
  await loadView('settings');
};

boot();
