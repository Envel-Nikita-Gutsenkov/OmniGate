function aiPanel() {
  if (!S.data.aiStats) {
    const body = S.data.aiLoadError
      ? '<p class="muted">' + esc(S.data.aiLoadError) + '</p><button class="secondary" data-action="ai-refresh">' + esc(t('retry')) + '</button>'
      : '<div class="loading">' + esc(t('loading')) + '</div>';
    return '<div class="panel sec-panel ai-panel">' + body + '</div>';
  }
  const st = S.data.aiStats || {};
  const chats = S.data.aiChats || [];
  const accounts = S.data.accounts || [];
  const projects = S.data.aiProjects || [];
  const dash = S.data.aiDashboard || null;
  const overview = (dash && dash.overview) || null;
  const openProject = S.data.aiProjectOpen ? projects.find(p => p.id === S.data.aiProjectOpen) : null;
  const projTab = openProject ? (S.data.aiProjectTab || 'overview') : '';
  if (openProject) {
    var projChats = openProject.chats || [];
    var projChatKeys = new Set(projChats.map(c => c.account_id + '|' + c.chat_id));
    var projAccounts = new Set(projChats.map(c => c.account_id));
  }
  const counts = st.counts || {};
  const drafts = st.drafts || [];
  const memories = st.memory_list || [];
  const repos = st.repo_list || [];
  const sites = st.site_list || [];
  const events = st.events || [];
  const audit = st.audit || [];
  const daily = st.daily || [];
  const accName = {};
  for (const a of accounts) accName[a.id] = a.name || a.id;
  const accOptions = (sel) => accounts.map(a => '<option value="' + esc(a.id) + '"' + (String(a.id) === String(sel || '') ? ' selected' : '') + '>' + esc(a.name || a.id) + ' (' + esc(a.messenger || '') + ')</option>').join('');
  const fmtDur = (a, b) => {
    if (!a && !b) return '';
    const x = a ? fmtTime(a) : '';
    const y = b && b !== a ? fmtTime(b) : '';
    return y ? (x + ' — ' + y) : x;
  };
  const modeBadge = (mode) => mode === 'auto' ? '<span class="badge bad">' + esc(t('ai_chat_auto')) + '</span>' : (mode === 'learn' ? '<span class="badge">' + esc(t('ai_chat_learn')) + '</span>' : '<span class="badge ok">' + esc(t('ai_chat_approval')) + '</span>');
  const draftStatus = aiDraftStatusBadge;

  const providerList = [
    ['commandcode', 'Command Code'], ['opencode-go', 'OpenCode Go'],
    ['opencode-console', 'OpenCode Console'], ['openai-compatible', 'OpenAI-compatible'],
  ];
  const providerOpts = (sel, includeEmpty) => {
    const cur = sel || (includeEmpty ? '' : 'commandcode');
    return (includeEmpty ? '<option value=""' + (cur === '' ? ' selected' : '') + '>' + esc(t('ai_fallback_none')) + '</option>' : '') +
      providerList.map(p => '<option value="' + p[0] + '"' + (cur === p[0] ? ' selected' : '') + '>' + esc(p[1]) + '</option>').join('');
  };
  const formatOpts = (sel, includeEmpty) => {
    const cur = sel || (includeEmpty ? '' : 'auto');
    const list = includeEmpty ? ['', 'auto', 'chat', 'messages'] : ['auto', 'chat', 'messages'];
    return list.map(f => '<option value="' + f + '"' + (cur === f ? ' selected' : '') + '>' + esc(f === '' ? t('ai_format_auto') : f) + '</option>').join('');
  };
  const draft = S.data.aiModuleDraft || {};
  const dv = (key, fallback) => (draft[key] !== undefined && draft[key] !== null) ? draft[key] : fallback;
  const dStr = (key, fallback) => String(dv(key, fallback || ''));
  const dBool = (key, fallback) => !!dv(key, fallback);
  const primaryModels = S.data.aiModels || null;
  const fbModels = S.data.aiFallbackModels || null;
  const visionModels = Array.isArray(S.data.aiVisionModels) ? S.data.aiVisionModels : primaryModels;
  const chainModels = S.data.aiChainModels || {};
  const chainModelsInfo = S.data.aiChainModelsInfo || {};
  const modelInfo = S.data.aiModelsInfo || null;
  const fbModelInfo = S.data.aiFallbackModelsInfo || null;
  const visionModelInfo = S.data.aiVisionModelsInfo || null;
  const defModel = (S.data.aiDefaults && S.data.aiDefaults.default_model) || AI_DEFAULT_MODEL;
  const modelBadge = aiModelBadge;
  const modelInfoHTML = aiModelInfoHTML;
  const modelPickerHTML = aiModelPickerHTML;
  const test = S.data.aiTest;
  const testRoleBadge = (tr) => {
    if (!tr) return '';
    if (tr.role === 'fallback') return ' <span class="badge warn">' + esc(t('ai_service_fallback')) + '</span>';
    if (tr.role === 'chain') return ' <span class="badge warn">' + esc(t('ai_chain_role_chain')) + (tr.index !== undefined && tr.index !== null ? ' #' + esc(Number(tr.index) + 1) : '') + '</span>';
    return '';
  };
  const testHTML = test ? '<div class="notice ' + (test.ok ? 'ok' : 'warn') + '"><b>' + esc(test.ok ? t('ai_test_ok') : t('ai_test_fail')) + '</b>' +
    testRoleBadge(test) +
    (test.detail ? ' — ' + esc(String(test.detail)) : '') +
    (Array.isArray(test.models) && test.models.length ? '<div class="small">' + esc(t('ai_test_models')) + ': ' + esc(test.models.slice(0, 12).join(', ')) + '</div>' : '') + '</div>' : '';

  const pProvider = dStr('provider', st.provider || 'commandcode');
  const pBaseUrl = dStr('base_url', st.base_url || '');
  const pModel = dStr('model', st.model || defModel);
  const pApiFormat = dStr('api_format', st.api_format || 'auto');
  const pTimeout = dStr('timeout_sec', st.timeout_sec || 600);
  const pMaxTokens = dStr('max_tokens', st.max_tokens || 900);
  const pUserAgent = dStr('user_agent', st.user_agent || '');
  const pSystemPrompt = dStr('system_prompt', st.system_prompt || '');
  const pResponseRules = dStr('response_rules', st.response_rules || '');
  const pZdr = dBool('zdr', !!st.zdr);
  const pEnabled = dBool('enabled', !!st.enabled);
  const pVisionEnabled = dBool('vision_enabled', !!st.vision_enabled);
  const pVisionModel = dStr('vision_model', st.vision_model || '');
  const pVisionUsePrimary = dBool('vision_use_primary', !!st.vision_use_primary);
  const fProvider = dStr('fallback_provider', st.fallback_provider || '');
  const fBaseUrl = dStr('fallback_base_url', st.fallback_base_url || '');
  const fModel = dStr('fallback_model', st.fallback_model || '');
  const fApiFormat = dStr('fallback_api_format', st.fallback_api_format || 'auto');
  // Reply verification policy defaults to enabled with all checks on.
  const vReply = dBool('verify_reply', st.verify_reply !== false);
  const vSysErr = dBool('verify_system_errors', st.verify_system_errors !== false);
  const vHalluc = dBool('verify_hallucinations', st.verify_hallucinations !== false);
  const vUnsafe = dBool('verify_unsafe', st.verify_unsafe !== false);
  const vLeaks = dBool('verify_leaks', st.verify_leaks !== false);
  const vStructure = dBool('verify_structure', st.verify_structure !== false);
  const vRework = dBool('verify_rework', st.verify_rework !== false);
  const aEnabled = dBool('agent_enabled', st.agent_enabled !== false);
  const msToSec = (v, fallback) => {
    const sec = Math.round(Number(v) / 1000);
    return String(Number.isFinite(sec) && sec >= 1 ? sec : fallback);
  };
  const aTimeout = msToSec(dv('agent_timeout_ms', st.agent_timeout_ms !== undefined ? st.agent_timeout_ms : 1800000), 1800);
  const aToolTimeout = msToSec(dv('agent_tool_timeout_ms', st.agent_tool_timeout_ms !== undefined ? st.agent_tool_timeout_ms : 900000), 900);
  const aMaxTokens = dStr('agent_max_tokens', st.agent_max_tokens !== undefined ? st.agent_max_tokens : 3000000);
  const limitVal = (() => {
    const raw = dv('monthly_token_limit', st.monthly_token_limit !== undefined ? st.monthly_token_limit : AI_DEFAULT_LIMIT);
    const n = Number(raw);
    return Number.isFinite(n) && n >= 0 ? Math.floor(n) : AI_DEFAULT_LIMIT;
  })();
  const limitUsed = Number(st.monthly_tokens_used || 0);
  const limitRem = Number(st.monthly_tokens_remaining || 0);
  const limitExceeded = !!st.monthly_token_limit_exceeded;
  const limitPct = limitVal > 0 ? Math.max(0, Math.min(100, Math.round(limitUsed / limitVal * 100))) : 0;
  const chainList = Array.isArray(draft.chain) ? draft.chain : (Array.isArray(S.data.aiChain) ? S.data.aiChain : []);
  const maxChain = S.data.aiMaxChain || 8;
  const templates = Array.isArray(S.data.aiTemplates) ? S.data.aiTemplates : [];
  const tplLabel = (tp) => S.lang === 'en' ? (tp.label_en || tp.label_ru || tp.id) : (tp.label_ru || tp.label_en || tp.id);
  const tplOptions = '<option value="">' + esc(t('ai_chain_template_none')) + '</option>' +
    templates.map(tp => '<option value="' + esc(tp.id) + '">' + esc(tplLabel(tp)) + '</option>').join('');
  const pKeyPlaceholder = st.has_api_key ? t('ai_api_key_placeholder') : t('ai_api_key_enter');
  const fKeyPlaceholder = st.has_fallback_api_key ? t('ai_fallback_api_key_saved') : t('ai_fallback_api_key_enter');
  const pApiKeyVal = dStr('api_key', '');
  const fApiKeyVal = dStr('fallback_api_key', '');

  const checkBox = (name, label, on) => '<label class="check-inline"><input type="checkbox" name="' + esc(name) + '"' + (on ? ' checked' : '') + '><span>' + esc(label) + '</span></label>';
  const chainCards = chainList.map((en, i) => {
    en = en || {};
    const enModel = en.model || defModel;
    const enProvider = en.provider || '';
    const enKeyPh = en.has_api_key ? t('ai_chain_key_saved') : t('ai_chain_key_enter');
    const chainLoading = S.data.aiChainModelsLoading || {};
    return '<div class="ai-provider-card is-fallback">' +
      '<div class="ai-provider-head">' +
        '<div class="row wrap ai-provider-title">' +
          '<span class="ai-provider-order">' + esc(i + 2) + '</span>' +
          '<span class="badge warn">' + esc(t('ai_chain_role_chain')) + ' #' + esc(i + 1) + '</span>' +
          (enProvider ? '<b class="mono small">' + esc(enProvider) + '</b>' : '') +
          (enModel ? '<span class="mono small muted">' + esc(enModel) + '</span>' : '') +
        '</div>' +
        '<div class="row wrap ai-provider-actions">' +
          '<button type="button" class="secondary small" data-action="ai-chain-up" data-index="' + esc(i) + '"' + (i === 0 ? ' disabled' : '') + ' title="' + esc(t('ai_chain_up')) + '">↑ ' + esc(t('ai_chain_up')) + '</button>' +
          '<button type="button" class="secondary small" data-action="ai-chain-down" data-index="' + esc(i) + '"' + (i === chainList.length - 1 ? ' disabled' : '') + ' title="' + esc(t('ai_chain_down')) + '">↓ ' + esc(t('ai_chain_down')) + '</button>' +
          '<button type="button" class="secondary small" data-action="ai-test" data-role="chain" data-index="' + esc(i) + '">' + esc(t('ai_test_chain')) + '</button>' +
          '<button type="button" class="secondary small" data-action="ai-chain-remove" data-index="' + esc(i) + '">' + esc(t('ai_chain_remove')) + '</button>' +
        '</div>' +
      '</div>' +
      '<div class="row wrap">' +
        '<div class="field"><label>' + esc(t('ai_chain_template')) + '</label><select data-action="ai-provider-template" data-role="chain" data-idx="' + esc(i) + '" aria-label="' + esc(t('ai_chain_template')) + '">' + tplOptions + '</select></div>' +
        '<div class="field"><label>' + esc(t('ai_provider')) + '</label><select name="chain_' + esc(i) + '_provider" data-action="ai-provider-change" data-role="chain" data-index="' + esc(i) + '">' + providerOpts(enProvider || pProvider, false) + '</select></div>' +
        '<div class="field"><label>' + esc(t('ai_api_format')) + '</label><select name="chain_' + esc(i) + '_api_format">' + formatOpts(en.api_format || 'auto', false) + '</select></div>' +
      '</div>' +
      '<div class="field"><label>' + esc(t('ai_model')) + modelBadge(en.model || '', chainModels[i]) + '</label>' +
        '<div class="row ai-model-row"><input name="chain_' + esc(i) + '_model" value="' + esc(enModel) + '" title="' + esc(enModel) + '" autocomplete="off" spellcheck="false" placeholder="' + esc(defModel) + '">' +
        '<button type="button" class="secondary" data-action="ai-load-models" data-role="chain" data-index="' + esc(i) + '">' + esc(t('ai_models_load')) + '</button></div>' +
        modelPickerHTML('chain', chainModels[i], chainModelsInfo[i], !!chainLoading[i], i, enModel) +
        '<div class="muted small">' + esc(t('ai_models_hint')) + '</div></div>' +
      '<div class="row wrap">' +
        '<div class="field"><label>' + esc(t('ai_api_key')) + '</label><input name="chain_' + esc(i) + '_api_key" type="password" autocomplete="off" spellcheck="false" value="' + esc(en.api_key || '') + '" placeholder="' + esc(enKeyPh) + '"></div>' +
        '<div class="field"><label>' + esc(t('ai_base_url')) + '</label><input name="chain_' + esc(i) + '_base_url" value="' + esc(en.base_url || '') + '" autocomplete="off" spellcheck="false" placeholder="https://..."></div>' +
      '</div>' +
      '</div>';
  }).join('');

  const primaryCard = '<div class="ai-provider-card is-primary">' +
    '<div class="ai-provider-head">' +
      '<div class="row wrap ai-provider-title">' +
        '<span class="ai-provider-order">1</span>' +
        '<span class="badge ok">' + esc(t('ai_chain_role_primary')) + '</span>' +
        '<b class="mono small">' + esc(pProvider) + '</b>' +
        (pModel ? '<span class="mono small muted">' + esc(pModel) + '</span>' : '') +
        '<span class="muted small">' + esc(t('ai_provider_primary_meta')) + '</span>' +
      '</div>' +
      '<div class="row wrap ai-provider-actions">' +
        '<button type="button" class="secondary small" data-action="ai-test">' + esc(t('ai_test')) + '</button>' +
      '</div>' +
    '</div>' +
    '<div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_provider_template')) + '</label><select data-action="ai-provider-template" data-role="primary" aria-label="' + esc(t('ai_provider_template')) + '">' + tplOptions + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_provider')) + '</label><select name="provider" data-action="ai-provider-change" data-role="primary">' + providerOpts(pProvider) + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_api_format')) + '</label><select name="api_format">' + formatOpts(pApiFormat) + '</select></div>' +
    '</div>' +
    '<div class="field"><label>' + esc(t('ai_model')) + modelBadge(pModel, primaryModels) + '</label>' +
      '<div class="row ai-model-row"><input name="model" value="' + esc(pModel) + '" title="' + esc(pModel) + '" autocomplete="off" spellcheck="false" placeholder="' + esc(defModel) + '">' +
      '<button type="button" class="secondary" data-action="ai-load-models" data-role="primary">' + esc(t('ai_models_load')) + '</button></div>' +
      modelPickerHTML('primary', primaryModels, modelInfo, !!S.data.aiModelsLoading, null, pModel) +
      '<div class="muted small">' + esc(t('ai_models_hint')) + ' · ' + esc(t('ai_default_model_hint')) + '</div></div>' +
    '<div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_api_key')) + '</label><input name="api_key" type="password" autocomplete="off" spellcheck="false" value="' + esc(pApiKeyVal) + '" placeholder="' + esc(pKeyPlaceholder) + '"></div>' +
      '<div class="field"><label>' + esc(t('ai_base_url')) + '</label><input name="base_url" value="' + esc(pBaseUrl) + '" autocomplete="off" spellcheck="false" placeholder="https://..."></div>' +
    '</div>' +
    '<p class="muted small">' + esc(t('ai_auto_headers')) + '</p>' +
    '</div>';
  const chainAtMax = chainList.length >= maxChain;
  const addProviderHTML = chainList.length
    ? '<div class="ai-provider-add-row">' +
      '<button type="button" class="secondary" data-action="ai-chain-add"' + (chainAtMax ? ' disabled' : '') + '>+ ' + esc(t('ai_chain_add')) + '</button>' +
      '<span class="ai-provider-count">' + esc(t('ai_chain_count')) + ': ' + esc(chainList.length) + ' / ' + esc(maxChain) + '</span>' +
      (chainAtMax ? '<span class="muted small">' + esc(t('ai_chain_limit')) + ': ' + esc(maxChain) + '</span>' : '') +
      '</div>'
    : '<div class="ai-provider-empty">' +
      '<p class="muted">' + esc(t('ai_chain_empty')) + '</p>' +
      '<button type="button" class="secondary" data-action="ai-chain-add">+ ' + esc(t('ai_chain_add')) + '</button>' +
      '</div>';
  const fold = (key, title, meta, body) => '<details class="ai-section" data-fold-key="' + esc(key) + '"><summary><h3>' + esc(title) + '</h3>' +
    (meta ? '<span class="muted small">' + meta + '</span>' : '') +
    '</summary><div class="ai-section-body">' + body + '</div></details>';

  const requestHTML = fold('request', t('ai_section_request'),
    esc(t('ai_timeout')) + ': <b>' + esc(pTimeout) + '</b> · ' + esc(t('ai_max_tokens')) + ': <b>' + esc(pMaxTokens) + '</b>',
    '<div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_timeout')) + '</label><input name="timeout_sec" type="number" min="5" max="86400" step="1" value="' + esc(pTimeout) + '"></div>' +
      '<div class="field"><label>' + esc(t('ai_max_tokens')) + '</label><input name="max_tokens" type="number" min="64" max="1000000" step="1" value="' + esc(pMaxTokens) + '"></div>' +
    '</div>' +
    '<p class="muted small">' + esc(t('ai_limits_hint')) + '</p>' +
    '<div class="field"><label>' + esc(t('ai_user_agent')) + '</label><input name="user_agent" value="' + esc(pUserAgent) + '" autocomplete="off" spellcheck="false"></div>');

  const visionSummaryModel = pVisionUsePrimary ? pModel : pVisionModel;
  const visionHTML = fold('vision', t('ai_card_vision'),
    esc(pVisionEnabled ? t('ai_state_on') : t('ai_state_off')) + ' · ' + esc(t('ai_provider')) + ': <b>' + esc(pProvider) + '</b>' + (visionSummaryModel ? ' · <span class="mono">' + esc(visionSummaryModel) + '</span>' : ''),
    '<label class="check-inline"><input type="checkbox" name="vision_enabled"' + (pVisionEnabled ? ' checked' : '') + '><span>' + esc(t('ai_vision_enabled')) + '</span></label>' +
    '<div class="notice"><b>' + esc(t('ai_provider')) + ':</b> <span class="badge">' + esc(pProvider) + '</span>' +
      (pBaseUrl ? ' · <span class="mono">' + esc(pBaseUrl) + '</span>' : '') +
      '<br>' + esc(t('ai_vision_primary_only')) + '</div>' +
    '<label class="check-inline"><input type="checkbox" name="vision_use_primary" data-vision-use-primary="1"' + (pVisionUsePrimary ? ' checked' : '') + '><span>' + esc(t('ai_vision_use_primary')) + '</span></label>' +
    (pVisionUsePrimary
      ? '<div class="field"><label>' + esc(t('ai_vision_model')) + '</label>' +
        '<div class="muted small">' + esc(t('ai_vision_use_primary_on')) + ' <span class="mono">' + esc(pModel) + '</span></div>' +
        '<input type="hidden" name="vision_model" value="' + esc(pVisionModel) + '"></div>'
      : '<div class="field"><label>' + esc(t('ai_vision_model')) + modelBadge(pVisionModel, visionModels) + '</label>' +
        '<div class="row ai-model-row"><input name="vision_model" value="' + esc(pVisionModel) + '" title="' + esc(pVisionModel) + '" autocomplete="off" spellcheck="false" placeholder="syn:large:vision">' +
        '<button type="button" class="secondary" data-action="ai-load-models" data-role="vision">' + esc(t('ai_models_load')) + '</button></div>' +
        modelPickerHTML('vision', visionModels, visionModelInfo, !!S.data.aiVisionModelsLoading, null, pVisionModel) +
        '<div class="muted small">' + esc(t('ai_vision_hint')) + '</div></div>'));

  const verifyOn = [vSysErr, vHalluc, vUnsafe, vLeaks, vStructure, vRework].filter(Boolean).length;
  const verifyHTML = fold('verify', t('ai_verify_title'),
    esc(vReply ? t('ai_state_on') : t('ai_state_off')) + ' · ' + esc(verifyOn) + '/6',
    '<p class="muted small">' + esc(t('ai_verify_hint')) + '</p>' +
    '<label class="check-inline"><input type="checkbox" name="verify_reply"' + (vReply ? ' checked' : '') + '><span>' + esc(t('ai_verify_enable')) + '</span></label>' +
    '<div class="ai-checks">' +
      checkBox('verify_system_errors', t('ai_verify_system_errors'), vSysErr) +
      checkBox('verify_hallucinations', t('ai_verify_hallucinations'), vHalluc) +
      checkBox('verify_unsafe', t('ai_verify_unsafe'), vUnsafe) +
      checkBox('verify_leaks', t('ai_verify_leaks'), vLeaks) +
      checkBox('verify_structure', t('ai_verify_structure'), vStructure) +
      checkBox('verify_rework', t('ai_verify_rework'), vRework) +
    '</div>');

  const agentHTML = fold('agent', t('ai_agent_title'),
    esc(aEnabled ? t('ai_state_on') : t('ai_state_off')),
    '<p class="muted small">' + esc(t('ai_agent_hint')) + '</p>' +
    '<label class="check-inline"><input type="checkbox" name="agent_enabled"' + (aEnabled ? ' checked' : '') + '><span>' + esc(t('ai_agent_enable')) + '</span></label>' +
    '<div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_agent_timeout_sec')) + '</label><input name="agent_timeout_sec" type="number" min="1" max="7200" step="1" value="' + esc(aTimeout) + '"></div>' +
      '<div class="field"><label>' + esc(t('ai_agent_tool_timeout_sec')) + '</label><input name="agent_tool_timeout_sec" type="number" min="1" max="3600" step="1" value="' + esc(aToolTimeout) + '"></div>' +
    '</div>' +
    '<div class="field"><label>' + esc(t('ai_agent_max_tokens')) + '</label><input name="agent_max_tokens" type="number" min="0" step="1" value="' + esc(aMaxTokens) + '"></div>');

  const limitMeta = limitVal > 0
    ? esc(fmtNum(limitUsed)) + ' / ' + esc(fmtNum(limitVal)) + ' (' + esc(limitPct) + '%)'
    : esc(t('stats_limit_not_set'));
  const limitHTML = fold('limit', t('ai_limit_title'), limitMeta,
    '<p class="muted small">' + esc(t('ai_limit_hint')) + '</p>' +
    '<div class="field"><label>' + esc(t('ai_limit_input')) + '</label><input name="monthly_token_limit" type="number" min="0" step="1" value="' + esc(limitVal) + '"></div>' +
    '<div class="row spread wrap small"><span class="muted">' + esc(t('ai_limit_used')) + ': <b>' + esc(fmtNum(limitUsed)) + '</b></span>' +
    '<span class="muted">' + esc(t('ai_limit_remaining')) + ': <b>' + esc(fmtNum(limitRem)) + '</b></span></div>' +
    '<progress class="stats-progress' + (limitExceeded ? ' exceeded' : '') + '" max="100" value="' + esc(limitPct) + '"></progress>' +
    (limitExceeded ? '<div class="notice warn">' + esc(t('ai_limit_exceeded')) + '</div>' : ''));

  const promptsHTML = fold('prompts', t('ai_card_prompts'),
    esc(pEnabled ? t('ai_state_on') : t('ai_state_off')) + (pZdr ? ' · ZDR' : ''),
    '<div class="field"><label>' + esc(t('ai_system_prompt')) + '</label><textarea name="system_prompt" rows="6">' + esc(pSystemPrompt) + '</textarea></div>' +
    '<div class="field"><label>' + esc(t('ai_response_rules')) + '</label><textarea name="response_rules" rows="5">' + esc(pResponseRules) + '</textarea></div>' +
    '<div class="row wrap"><label class="check-inline"><input type="checkbox" name="zdr"' + (pZdr ? ' checked' : '') + '><span>' + esc(t('ai_zdr')) + '</span></label>' +
    '<label class="check-inline"><input type="checkbox" name="enabled"' + (pEnabled ? ' checked' : '') + '><span>' + esc(t('ai_module_enabled')) + '</span></label></div>' +
    '<p class="muted small">' + esc(t('ai_provider_hint')) + '</p>');

  const legacyInactive = chainList.length > 0;
  const legacyFbMeta = (legacyInactive ? '<span class="badge warn">' + esc(t('ai_legacy_inactive')) + '</span> · ' : '') +
    (fProvider
      ? '<span class="mono">' + esc(fProvider) + '</span>' + (fModel ? ' · <span class="mono">' + esc(fModel) + '</span>' : '')
      : esc(t('ai_fallback_none')));
  const legacyHTML = fold('legacy', t('ai_legacy_fallback'), legacyFbMeta,
    '<p class="muted small">' + esc(t('ai_legacy_fallback_hint')) + '</p>' +
    '<div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_provider_template')) + '</label><select data-action="ai-provider-template" data-role="fallback" aria-label="' + esc(t('ai_provider_template')) + '">' + tplOptions + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_fallback_provider')) + '</label><select name="fallback_provider" data-action="ai-provider-change" data-role="fallback">' + providerOpts(fProvider, true) + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_fallback_format')) + '</label><select name="fallback_api_format">' + formatOpts(fApiFormat, true) + '</select></div>' +
    '</div>' +
    '<div class="field"><label>' + esc(t('ai_fallback_model')) + modelBadge(fModel, fbModels) + '</label>' +
      '<div class="row ai-model-row"><input name="fallback_model" value="' + esc(fModel) + '" title="' + esc(fModel) + '" autocomplete="off" spellcheck="false" placeholder="' + esc(defModel) + '">' +
      '<button type="button" class="secondary" data-action="ai-load-models" data-role="fallback">' + esc(t('ai_models_load')) + '</button></div>' +
      modelPickerHTML('fallback', fbModels, fbModelInfo, !!S.data.aiFallbackModelsLoading, null, fModel) +
      '<div class="muted small">' + esc(t('ai_models_hint')) + '</div></div>' +
    '<div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_fallback_api_key')) + '</label><input name="fallback_api_key" type="password" autocomplete="off" spellcheck="false" value="' + esc(fApiKeyVal) + '" placeholder="' + esc(fKeyPlaceholder) + '"></div>' +
      '<div class="field"><label>' + esc(t('ai_fallback_base_url')) + '</label><input name="fallback_base_url" value="' + esc(fBaseUrl) + '" autocomplete="off" spellcheck="false" placeholder="https://..."></div>' +
    '</div>' +
    '<p class="muted small">' + esc(t('ai_fallback_hint')) + '</p>' +
    '<div class="row"><button type="button" class="secondary small" data-action="ai-test" data-role="fallback">' + esc(t('ai_test_fallback')) + '</button></div>');

  const saveBar = '<div class="row form-actions ai-save-bar wrap">' +
    '<button type="submit">' + esc(t('ai_save_module')) + '</button>' +
    '<span class="muted small">' + esc(t('ai_save_hint')) + '</span>' +
    '</div>';

  const legacyActive = chainList.length === 0 && !!fProvider && !!fModel;
  const providerTotal = chainList.length + 1 + (legacyActive ? 1 : 0);
  const moduleHTML = '<div class="sec-block ai-providers-block">' +
    '<div class="row spread wrap"><div><h3>' + esc(t('ai_providers_list_title')) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_providers_list_hint')) + '</p></div>' +
    '<span class="ui-meta">' + esc(t('ai_providers_total')) + ': ' + esc(fmtNum(providerTotal)) + '</span></div>' +
    '<form data-form="ai-save-module" class="sec-form">' +
    '<div class="ai-provider-list">' + primaryCard + chainCards + addProviderHTML + '</div>' +
    testHTML +
    requestHTML + visionHTML + verifyHTML + agentHTML + limitHTML + promptsHTML + legacyHTML +
    saveBar +
    '</form></div>';

  const target = S.data.aiChatTarget || null;
  const ec = S.data.aiChatEdit || {};
  const editing = target && ec && Object.keys(ec).length > 0;
  const ecMode = ec.mode || ec.approval_mode || 'approval';
  const tr = ec.triggers || {};
  const qh = tr.quiet_hours || {};
  const ecScope = ec.knowledge_scope || '';
  const scopeOpts = [['', t('ai_scope_default')], ['chat', t('ai_scope_chat')], ['global', t('ai_scope_global')], ['github', t('ai_scope_github')], ['site', t('ai_scope_site')], ['none', t('ai_scope_none')]]
    .map(o => '<option value="' + esc(o[0]) + '"' + (ecScope === o[0] ? ' selected' : '') + '>' + esc(o[1]) + '</option>').join('');
  const chatGroupForEdit = editing ? (S.data.aiSharedGroups || []).find(g => (g.chats || []).some(c => c.account_id === target.account_id && c.chat_id === target.chat_id)) : null;
  const kwVal = (arr) => Array.isArray(arr) ? arr.join(', ') : '';
  const modeOpts = [['approval', t('ai_chat_approval')], ['auto', t('ai_chat_auto')], ['learn', t('ai_chat_learn')]].map(o => '<option value="' + esc(o[0]) + '"' + (ecMode === o[0] ? ' selected' : '') + '>' + esc(o[1]) + '</option>').join('');
  const chatForm = '<form data-form="ai-save-chat" class="sec-form">' +
    (editing ? '<input type="hidden" name="account_id" value="' + esc(target.account_id) + '"><input type="hidden" name="chat_id" value="' + esc(target.chat_id) + '">' +
      '<p class="muted small">' + esc(accName[target.account_id] || target.account_id) + ' · <span class="mono">' + esc(target.chat_id) + '</span>' +
      (chatGroupForEdit ? ' · ' + esc(t('ai_chat_group')) + ': <b>' + esc(chatGroupForEdit.name || chatGroupForEdit.id) + '</b>' : ' · ' + esc(t('ai_chat_group_none'))) + '</p>' +
      '<p class="muted small">' + esc(t('ai_chat_group_hint')) + '</p>'
      : '<div class="row"><div class="field"><label>' + esc(t('ai_chat_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
        '<div class="field"><label>' + esc(t('ai_chat_id')) + '</label><input name="chat_id" required autocomplete="off" placeholder="123456789"></div></div>') +
    '<div class="row"><div class="field"><label>' + esc(t('ai_chat_mode')) + '</label><select name="mode">' + modeOpts + '</select></div>' +
    '<label class="check-inline"><input type="checkbox" name="enabled"' + (ec.enabled === false ? '' : ' checked') + '><span>' + esc(t('ai_chat_enabled')) + '</span></label>' +
    '<label class="check-inline"><input type="checkbox" name="always_store"' + (ec.always_store ? ' checked' : '') + '><span>' + esc(t('ai_chat_always_store')) + '</span></label></div>' +
    '<div class="row wrap"><div class="field"><label>' + esc(t('ai_chat_tags')) + ' <span class="muted">(' + esc(t('ai_shared_tags_help')) + ')</span></label><input name="tags" value="' + esc(kwVal(ec.tags)) + '" autocomplete="off" placeholder="support, exampleapp"></div></div>' +
    '<div class="row wrap"><label class="check-inline"><input type="checkbox" name="sentry_enabled"' + (ec.sentry_enabled === false ? '' : ' checked') + '><span>' + esc(t('ai_chat_sentry')) + '</span></label>' +
    '<label class="check-inline"><input type="checkbox" name="fortenlog_enabled"' + (ec.fortenlog_enabled === false ? '' : ' checked') + '><span>' + esc(t('ai_chat_fortenlog')) + '</span></label></div>' +
    '<p class="muted small">' + esc(t('ai_chat_sentry_hint')) + '</p>' +
    '<p class="muted small">' + esc(t('ai_chat_fortenlog_hint')) + '</p>' +
    '<p class="muted small">' + esc(t('ai_chat_approval_hint')) + ' ' + esc(t('ai_chat_auto_warning')) + '</p>' +
    '<div class="field"><label>' + esc(t('ai_chat_prompt')) + '</label><textarea name="system_prompt" rows="4">' + esc(ec.system_prompt || '') + '</textarea></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_rules')) + '</label><textarea name="response_rules" rows="4">' + esc(ec.response_rules || '') + '</textarea></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_context')) + '</label><textarea name="context_notes" rows="4">' + esc(ec.context_notes || '') + '</textarea></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_model_override')) + '</label><input name="model_override" value="' + esc(ec.model_override || '') + '" autocomplete="off"></div>' +
    '<div class="row"><div class="field"><label>' + esc(t('ai_chat_knowledge_scope')) + '</label><select name="knowledge_scope">' + scopeOpts + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_trigger_max_hour')) + '</label><input name="max_per_hour" type="number" min="0" value="' + esc(tr.max_per_hour || '') + '"></div></div>' +
    '<h4>' + esc(t('ai_triggers_title')) + '</h4>' +
    '<div class="row"><div class="field"><label>' + esc(t('ai_trigger_delay')) + '</label><input name="delay_sec" type="number" min="0" max="3600" value="' + esc(tr.delay_sec || '') + '"></div>' +
    '<div class="field"><label>' + esc(t('ai_trigger_cooldown')) + '</label><input name="cooldown_sec" type="number" min="0" max="86400" value="' + esc(tr.cooldown_sec || '') + '"></div>' +
    '<div class="field"><label>' + esc(t('ai_trigger_quiet_from')) + '</label><input name="quiet_from" value="' + esc(qh.from || '') + '" placeholder="23:00" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_trigger_quiet_to')) + '</label><input name="quiet_to" value="' + esc(qh.to || '') + '" placeholder="08:00" autocomplete="off"></div></div>' +
    '<div class="row"><label class="check-inline"><input type="checkbox" name="only_when_mentioned"' + (tr.only_when_mentioned ? ' checked' : '') + '><span>' + esc(t('ai_trigger_mention')) + '</span></label>' +
    '<label class="check-inline"><input type="checkbox" name="only_replies"' + (tr.only_replies ? ' checked' : '') + '><span>' + esc(t('ai_trigger_reply')) + '</span></label></div>' +
    '<div class="row"><div class="field"><label>' + esc(t('ai_trigger_kw_include')) + '</label><input name="kw_include" value="' + esc(kwVal(tr.keywords_include)) + '" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_trigger_kw_skip')) + '</label><input name="kw_skip" value="' + esc(kwVal(tr.keywords_skip)) + '" autocomplete="off"></div></div>' +
    '<button type="submit">' + esc(t('ai_chat_save')) + '</button></form>';
  const chatPg = pageSlice('chats', chats);
  const chatRows = chatPg.items.map(ch => '<tr><td>' + esc(ch.title || ch.chat_id) + '<div class="muted small mono col-nowrap">' + esc(ch.chat_id) + '</div></td>' +
    '<td>' + esc(ch.account_name || accName[ch.account_id] || ch.account_id) + '</td>' +
    '<td class="col-nowrap">' + (ch.enabled ? '<span class="badge ok">' + esc(t('enabled')) + '</span>' : '<span class="badge">' + esc(t('disabled')) + '</span>') + '</td>' +
    '<td class="col-nowrap">' + modeBadge(ch.mode || ch.approval_mode) + '</td>' +
    '<td class="col-nowrap">' + (ch.has_setting ? '<span class="badge ok">' + esc(t('saved')) + '</span>' : '<span class="muted small">' + esc(t('ai_chat_no_settings')) + '</span>') + '</td>' +
    '<td class="col-nowrap"><button type="button" class="secondary small" data-action="ai-chat-select" data-account="' + esc(ch.account_id) + '" data-chat="' + esc(ch.chat_id) + '">' + esc(t('ai_chat_edit')) + '</button></td></tr>').join('');
  const chatsHTML = '<div class="sec-block"><div class="row spread"><h3>' + esc(t('ai_chats_title')) + '</h3>' +
    '<button type="button" class="secondary small" data-action="ai-chat-new">' + esc(t('ai_chat_add')) + '</button></div>' +
    '<p class="muted small">' + esc(t('ai_chats_hint')) + '</p>' +
    (chatRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('chat')) + '</th><th>' + esc(t('ai_chat_account')) + '</th><th>' + esc(t('enabled')) + '</th><th>' + esc(t('ai_chat_mode')) + '</th><th>' + esc(t('status')) + '</th><th></th></tr>' + chatRows + '</table></div>' + pagerHTML('chats', chatPg) : '<p class="muted">' + esc(t('empty')) + '</p>') +
    '<h4>' + esc(editing ? (t('ai_chat_edit') + ': ' + target.chat_id) : t('ai_chat_add')) + '</h4>' + chatForm + '</div>';

  const pendingGroups = {};
  for (const d of drafts) {
    if (d.status !== 'pending') continue;
    const k = d.account_id + '\u0000' + d.chat_id;
    if (!pendingGroups[k]) pendingGroups[k] = { account_id: d.account_id, chat_id: d.chat_id, n: 0 };
    pendingGroups[k].n++;
  }
  const bulkButtons = Object.keys(pendingGroups).map(k => {
    const g = pendingGroups[k];
    return '<span class="badge">' + esc(g.chat_id) + ': ' + g.n + '</span> ' +
      '<button type="button" class="secondary small" data-action="ai-draft-bulk" data-op="approve" data-account="' + esc(g.account_id) + '" data-chat="' + esc(g.chat_id) + '">' + esc(t('ai_draft_bulk_approve')) + '</button> ' +
      '<button type="button" class="secondary small" data-action="ai-draft-bulk" data-op="reject" data-account="' + esc(g.account_id) + '" data-chat="' + esc(g.chat_id) + '">' + esc(t('ai_draft_bulk_reject')) + '</button>';
  }).join(' ');
  const draftCards = drafts.map(aiDraftCardHTML).join('');
  const draftsHTML = '<div class="sec-block"><h3>' + esc(t('ai_drafts_title')) + '</h3><p class="muted small">' + esc(t('ai_drafts_hint')) + '</p>' +
    (bulkButtons ? '<div class="row sec-bulk">' + bulkButtons + '</div>' : '') +
    (draftCards ? '<div class="ai-list">' + draftCards + '</div>' : '<p class="muted">' + esc(t('ai_drafts_empty')) + '</p>') + '</div>';

  const memPg = pageSlice('mem', memories);
  const memRows = memPg.items.map(m => '<tr><td class="col-nowrap">' + (m.scope === 'chat' ? '<span class="badge warn">' + esc(t('ai_mem_chat')) + ': ' + esc(m.chat_id) + '</span>' : '<span class="badge">' + esc(t('ai_mem_global')) + '</span>') + '</td>' +
    '<td class="col-nowrap"><span class="badge">' + esc(t('ai_kind_' + m.kind) === 'ai_kind_' + m.kind ? m.kind : t('ai_kind_' + m.kind)) + '</span></td>' +
    '<td class="ai-content">' + esc(m.content) + '<div class="muted small">' + esc(m.source || '') + ' · ' + esc(fmtTime(m.created_at)) + '</div></td>' +
    '<td class="col-nowrap"><label class="check-inline"><input type="checkbox" data-action="ai-memory-toggle" data-id="' + esc(m.id) + '"' + (m.active ? ' checked' : '') + '></label></td>' +
    '<td class="col-nowrap"><button type="button" class="secondary small" data-action="ai-memory-delete" data-id="' + esc(m.id) + '">' + esc(t('delete')) + '</button></td></tr>').join('');
  const kindOpts = ['rule', 'preference', 'fact', 'context'].map(k => '<option value="' + k + '">' + esc(t('ai_kind_' + k)) + '</option>').join('');
  const memHTML = '<details class="sec-block sec-fold"><summary>' + esc(t('ai_mem_title')) + ' <span class="muted small">— ' + esc(t('ai_mem_hint')) + '</span></summary>' +
    '<form data-form="ai-memory-add" class="sec-form"><div class="row"><div class="field"><label>' + esc(t('ai_mem_scope')) + '</label><select name="scope"><option value="global">' + esc(t('ai_mem_global')) + '</option><option value="chat">' + esc(t('ai_mem_chat')) + '</option></select></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_id')) + '</label><input name="chat_id" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_mem_kind')) + '</label><select name="kind">' + kindOpts + '</select></div></div>' +
    '<div class="field"><label>' + esc(t('ai_mem_content')) + '</label><textarea name="content" rows="4"></textarea></div>' +
    '<button type="submit">' + esc(t('ai_mem_add')) + '</button></form>' +
    (memRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('ai_mem_scope')) + '</th><th>' + esc(t('ai_mem_kind')) + '</th><th>' + esc(t('ai_mem_content')) + '</th><th>' + esc(t('ai_mem_active')) + '</th><th></th></tr>' + memRows + '</table></div>' + pagerHTML('mem', memPg) : '<p class="muted">' + esc(t('ai_mem_empty')) + '</p>') + '</details>';

  const repoPg = pageSlice('repos', repos);
  const repoRows = repoPg.items.map(r => '<tr><td><b>' + esc(r.repo) + '</b>' + (r.branch ? ' <span class="muted small">@ ' + esc(r.branch) + '</span>' : '') +
    (r.has_token ? ' <span class="badge">token</span>' : '') + (r.last_error ? '<div class="sec-error">' + esc(r.last_error) + '</div>' : '') + '</td>' +
    '<td class="col-nowrap">' + esc(r.docs_count || 0) + '</td>' +
    '<td class="col-nowrap">' + (r.last_sync_at ? esc(fmtTime(r.last_sync_at)) : '<span class="muted">' + esc(t('sec_never')) + '</span>') + '</td>' +
    '<td class="col-nowrap"><div class="row"><button type="button" class="secondary small" data-action="ai-repo-sync" data-id="' + esc(r.id) + '">' + esc(t('ai_repo_sync')) + '</button>' +
    '<button type="button" class="secondary small" data-action="ai-repo-delete" data-id="' + esc(r.id) + '">' + esc(t('delete')) + '</button></div></td></tr>').join('');
  const reposHTML = '<div class="sec-block"><h3>' + esc(t('ai_repos_title')) + ' ' + UI.count(st.repos || 0) + ' ' + UI.meta(t('ai_stat_docs') + ': ' + fmtNum(st.knowledge_docs || 0)) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_repos_hint')) + '</p>' +
    '<form data-form="ai-repo-add" class="sec-form"><div class="row form-row"><div class="field"><label>' + esc(t('ai_repo')) + '</label><input name="repo" required autocomplete="off" placeholder="owner/name"></div>' +
    '<div class="field"><label>' + esc(t('ai_repo_branch')) + '</label><input name="branch" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_repo_token')) + '</label><input name="token" type="password" autocomplete="off" placeholder="' + esc(t('ai_repo_token_placeholder')) + '"></div>' +
    '<button type="submit">' + esc(t('ai_repo_add')) + '</button></div>' +
    '<label class="check-inline"><input type="checkbox" name="enabled" checked><span>' + esc(t('enabled')) + '</span></label></form>' +
    (repoRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('ai_repo')) + '</th><th>' + esc(t('ai_repo_docs')) + '</th><th>' + esc(t('ai_repo_last_sync')) + '</th><th></th></tr>' + repoRows + '</table></div>' + pagerHTML('repos', repoPg) : '<p class="muted">' + esc(t('ai_repo_empty')) + '</p>') + '</div>';

  const sitePg = pageSlice('sites', sites);
  const siteRows = sitePg.items.map(s => '<tr><td><b>' + esc(s.url) + '</b>' + (s.enabled === false ? ' <span class="badge">' + esc(t('ai_site_disabled')) + '</span>' : '') +
    (s.last_error ? '<div class="sec-error">' + esc(s.last_error) + '</div>' : '') + '</td>' +
    '<td class="col-nowrap">' + esc(s.pages_count || 0) + '</td>' +
    '<td class="col-nowrap">' + esc(s.images_count || 0) + '</td>' +
    '<td class="col-nowrap">' + (s.last_sync_at ? esc(fmtTime(s.last_sync_at)) : '<span class="muted">' + esc(t('sec_never')) + '</span>') + '</td>' +
    '<td class="col-nowrap"><div class="row"><button type="button" class="secondary small" data-action="ai-site-sync" data-id="' + esc(s.id) + '">' + esc(t('ai_site_sync')) + '</button>' +
    '<button type="button" class="secondary small" data-action="ai-site-delete" data-id="' + esc(s.id) + '">' + esc(t('delete')) + '</button></div></td></tr>').join('');
  const sitesHTML = '<div class="sec-block"><h3>' + esc(t('ai_sites_title')) + ' ' + UI.count(st.sites || 0) + ' ' + UI.meta(t('ai_site_pages') + ': ' + fmtNum(st.site_pages || 0)) + ' ' + UI.meta(t('ai_site_images') + ': ' + fmtNum(st.site_images || 0)) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_sites_hint')) + '</p>' +
    '<form data-form="ai-site-add" class="sec-form"><div class="row form-row"><div class="field"><label>' + esc(t('ai_site')) + '</label><input name="url" required autocomplete="off" placeholder="https://example.com/"></div>' +
    '<button type="submit">' + esc(t('ai_site_add')) + '</button></div>' +
    '<label class="check-inline"><input type="checkbox" name="enabled" checked><span>' + esc(t('enabled')) + '</span></label></form>' +
    (siteRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('ai_site')) + '</th><th>' + esc(t('ai_site_pages')) + '</th><th>' + esc(t('ai_site_images')) + '</th><th>' + esc(t('ai_site_last_sync')) + '</th><th></th></tr>' + siteRows + '</table></div>' + pagerHTML('sites', sitePg) : '<p class="muted">' + esc(t('ai_site_empty')) + '</p>') + '</div>';

  const imp = S.data.aiImportPreview;
  const impRes = S.data.aiImportResult;
  const selIdx = S.data.aiImportSel === undefined ? 0 : Number(S.data.aiImportSel);
  let impPreviewHTML = '';
  if (imp) {
    const rows = (imp.chats || []).map((c, i) => '<tr><td><input type="radio" name="ai-import-chat" value="' + i + '"' + (i === selIdx ? ' checked' : '') + '></td>' +
      '<td>' + i + '</td><td>' + esc(c.title || c.suggested_chat_id) + '<div class="muted small mono">' + esc(c.export_id || '') + ' · ' + esc(c.type || '') + (c.username ? ' · @' + esc(c.username) : '') + '</div></td>' +
      '<td>' + esc(c.messages) + ' <span class="muted small">(' + esc(c.outgoing) + ' out, ' + esc(c.attachments) + ' files)</span></td>' +
      '<td class="small">' + esc(fmtDur(c.first_date, c.last_date)) + '</td>' +
      '<td>' + (c.already_cached ? '<span class="badge">cached</span>' : '') + '</td></tr>').join('');
    const targetOpts = '<option value="__new__">' + esc(t('ai_import_new_chat')) + '</option>' + chats.map(ch => '<option value="' + esc(ch.account_id + '|' + ch.chat_id) + '">' + esc((ch.account_name || accName[ch.account_id] || ch.account_id) + ' · ' + (ch.title || ch.chat_id) + ' · ' + ch.chat_id) + '</option>').join('');
    impPreviewHTML = '<h4>' + esc(t('ai_import_preview_title')) + '</h4>' + (rows ? '<div class="table-wrap"><table class="sec-table"><tr><th></th><th>#</th><th>' + esc(t('ai_chat_title')) + '</th><th>' + esc(t('ai_import_msgs')) + '</th><th>' + esc(t('ai_import_period')) + '</th><th></th></tr>' + rows + '</table></div>' : '<p class="muted">' + esc(t('ai_import_empty')) + '</p>') +
      '<div class="row ai-import-target"><div class="field"><label>' + esc(t('ai_import_target')) + '</label><select name="ai-import-target">' + targetOpts + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_chat_id')) + '</label><input name="ai-import-new-id" autocomplete="off" placeholder="-100... или 12345"></div>' +
      '<div class="field"><label>' + esc(t('ai_chat_title')) + '</label><input name="ai-import-new-title" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_import_purpose')) + '</label><input name="ai-import-purpose" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_import_owner')) + '</label><input name="ai-import-owner" autocomplete="off" placeholder="' + esc(imp.owner_user_id || '') + '"></div></div>' +
      '<p class="muted small">' + esc(t('ai_import_owner_hint')) + '</p>' +
      ((imp.owner_candidates && imp.owner_candidates.length) ? '<p class="muted small">' + esc(t('ai_import_owner_candidates')) + ': ' + esc(imp.owner_candidates.slice(0, 8).map(c => c.name + ' (' + c.count + ')').join(', ')) + '</p>' : '') +
      '<div class="row"><button type="button" data-action="ai-import-apply">' + esc(t('ai_import_apply_btn')) + '</button>' +
      '<button type="button" class="secondary" data-action="ai-import-analyze">' + esc(t('ai_import_analyze_btn')) + '</button></div>';
  }
  const impResHTML = impRes ? '<div class="notice ok"><b>' + esc(t('ai_import_result')) + ':</b> ' + esc(impRes.title || impRes.chat_id) + ' · ' + esc(t('ai_import_msgs')) + ': ' + esc(impRes.total_messages) + ' (new ' + esc(impRes.imported) + ', updated ' + esc(impRes.updated) + ', files ' + esc(impRes.attachments) + ')' +
    (impRes.analysis ? '<div class="small">' + esc(t('ai_import_analyzed')) + ': ' + esc(impRes.analysis.messages || 0) + ' · ' + esc(t('ai_import_rules')) + ': ' + esc(impRes.analysis.style_rules || 0) + ' · ' + esc(t('ai_import_kn_added')) + ': ' + esc(impRes.analysis.knowledge_added || 0) + ' · ' + esc(t('ai_import_kn_skipped')) + ': ' + esc(impRes.analysis.knowledge_skipped || 0) +
      ((impRes.analysis.rules && impRes.analysis.rules.length) ? '<div class="muted">' + esc(impRes.analysis.rules.join(' · ')) + '</div>' : '') + '</div>' : '') + '</div>' : '';
  const importHTML = '<details class="sec-block sec-fold"><summary>' + esc(t('ai_import_title')) + ' <span class="muted small">— ' + esc(t('ai_import_hint')) + '</span></summary>' +
    '<form data-form="ai-import-preview" class="sec-form"><div class="row"><div class="field"><label>' + esc(t('ai_import_file')) + '</label><input name="file" type="file" accept=".json,.html,application/json,text/html" required></div>' +
    '<div class="field"><label>' + esc(t('ai_import_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_import_index')) + '</label><input name="export_chat_index" type="number" min="0" step="1" value="0"></div></div>' +
    '<button type="submit">' + esc(t('ai_import_preview_btn')) + '</button></form>' + impPreviewHTML + impResHTML + '</details>';

  const testProjectID = S.data.aiTestProject || (openProject && projTab === 'testchat' ? openProject.id : '') || '';
  const testProject = testProjectID ? projects.find(p => p.id === testProjectID) : null;
  const allTestSessions = S.data.aiTestSessions || [];
  const tsessions = testProjectID ? allTestSessions.filter(s => s.project_id === testProjectID) : allTestSessions;
  const tsel = S.data.aiTestSession || null;
  const tmsgs = S.data.aiTestMessages || [];
  const tActionLabel = (a) => {
    const k = 'ai_testchat_act_' + a;
    const v = t(k);
    return v === k ? a : v;
  };
  const tActionBadge = (a) => {
    const cls = a === 'reply' ? 'ok' : (a === 'error' ? 'bad' : ((a === 'escalate' || a === 'skipped') ? 'warn' : ''));
    return '<span class="badge ' + cls + '">' + esc(tActionLabel(a || '')) + '</span>';
  };
  const tsessPg = pageSlice('testSessions', tsessions);
  const tSessionRows = tsessPg.items.map(s => {
    const active = tsel && tsel.id === s.id;
    return '<div class="ai-test-sess' + (active ? ' is-active' : '') + '">' +
      '<div class="ai-test-sess-main"><b>' + esc(s.title || t('ai_testchat_title')) + '</b>' +
      '<div class="muted small">' + esc(accName[s.account_id] || s.account_id) + (s.chat_id ? ' · <span class="mono">' + esc(s.chat_id) + '</span>' : '') +
      ' · ' + esc(fmtTime(s.updated_at)) + '</div></div>' +
      '<div class="row wrap ai-test-sess-side">' + modeBadge(s.mode_snapshot || 'approval') +
      '<button type="button" class="secondary small" data-action="ai-test-session-select" data-id="' + esc(s.id) + '">' + esc(t('ai_testchat_select')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-test-session-delete" data-id="' + esc(s.id) + '" data-title="' + esc(s.title || '') + '">' + esc(t('ai_testchat_clear')) + '</button></div></div>';
  }).join('');
  const tMsgCards = tmsgs.map(m => {
    const isClient = m.role === 'client';
    const roleLabel = isClient ? (m.sender || t('ai_testchat_role_client')) : (m.role === 'assistant' ? t('ai_testchat_role_assistant') : t('ai_testchat_role_system'));
    const roleCls = isClient ? '' : (m.role === 'system' ? ' warn' : ' ok');
    const head = '<div class="row spread"><div><span class="badge' + roleCls + '">' + esc(roleLabel) + '</span>' +
      (isClient ? '' : ' ' + tActionBadge(m.action || '')) + '</div>' +
      '<span class="muted small">' + esc(fmtTime(m.created_at)) + '</span></div>';
    let bodyText = '';
    if (isClient) {
      const imgs = (m.images && m.images.length)
        ? '<div class="ai-imgs"><span class="muted small">' + esc(t('ai_testchat_images')) + ':</span> ' +
          m.images.map(im => '<span class="badge">' + esc(im.name || 'image') + (im.size ? ' · ' + esc(Math.max(1, Math.round(im.size / 1024))) + ' KB' : '') + '</span>').join(' ') + '</div>'
        : '';
      bodyText = (m.text ? '<div class="ai-quote">' + esc(m.text) + '</div>' : '') + imgs;
    } else {
      const replyText = m.reply || m.text || '';
      const vision = m.vision_note ? '<div class="ai-quote"><div class="muted small">' + esc(t('ai_testchat_vision')) + '</div>' + esc(m.vision_note) + '</div>' : '';
      bodyText = vision + (replyText ? '<div class="ai-quote"><div class="muted small">' + esc(t('ai_testchat_reply')) + '</div>' + esc(replyText) + '</div>' : (vision ? '' : '<div class="muted small">' + esc(t('ai_testchat_none')) + '</div>'));
    }
    const diagRows = [];
    const diagHint = [];
    if (!isClient) {
      const addDiag = (labelKey, valueHTML, present) => {
        if (present === undefined || present === null || present === '' || (Array.isArray(present) && !present.length)) return;
        diagRows.push('<div class="k">' + esc(t(labelKey)) + '</div><div class="v">' + valueHTML + '</div>');
      };
      if (m.reason) addDiag('ai_testchat_reason', esc(m.reason), m.reason);
      if (m.confidence) addDiag('ai_testchat_confidence', esc(m.confidence), m.confidence);
      if (m.evidence && m.evidence.length) addDiag('ai_testchat_evidence', m.evidence.map(x => '<div>' + esc(x) + '</div>').join(''), m.evidence);
      if (m.sources && m.sources.length) addDiag('ai_testchat_sources', m.sources.map(x => '<div class="mono">' + esc(x) + '</div>').join(''), m.sources);
      if (m.checked) addDiag('ai_testchat_checked', esc(m.checked), m.checked);
      if (m.mode) addDiag('ai_testchat_mode', esc(m.mode), m.mode);
      if (m.model) addDiag('ai_testchat_model', '<span class="mono">' + esc(m.model) + '</span>', m.model);
      if (m.attempts) addDiag('ai_testchat_attempts', esc(m.attempts), m.attempts);
      if (m.latency_ms) addDiag('ai_testchat_latency', esc(m.latency_ms) + ' ms', m.latency_ms);
      if (m.tokens_in || m.tokens_out) addDiag('ai_testchat_tokens', esc(m.tokens_in || 0) + ' / ' + esc(m.tokens_out || 0), true);
      if (m.confidence) diagHint.push(t('ai_testchat_confidence') + ': ' + m.confidence);
      if (m.latency_ms) diagHint.push(m.latency_ms + ' ms');
    }
    const diagHTML = diagRows.length
      ? '<details class="sec-details ai-diag"><summary>' + esc(t('ai_testchat_details')) +
        (diagHint.length ? ' <span class="muted small">· ' + esc(diagHint.join(' · ')) + '</span>' : '') +
        '</summary><div class="ai-diag-grid">' + diagRows.join('') + '</div></details>'
      : '';
    const verifyHTML = isClient ? '' : aiVerifyBadge(m);
    const agentSteps = (!isClient && Array.isArray(m.agent_steps) && m.agent_steps.length) ?
      '<details class="sec-details small"><summary>' + esc(t('ai_agent_steps')) + ' (' + esc(m.agent_steps.length) + ')</summary>' +
      m.agent_steps.map(s => '<div>' + esc(t('ai_agent_round')) + ' ' + esc(s.round || 0) + ' · ' + esc(t('ai_agent_tool')) + ' ' + esc(s.tool || '') +
        ' · ' + esc(t('ai_agent_status')) + ' ' + esc(s.status || '') +
        (s.hits ? ' · ' + esc(t('ai_agent_hits')) + ' ' + esc(s.hits) : '') +
        (s.new ? ' · ' + esc(t('ai_agent_new')) + ' ' + esc(s.new) : '') +
        (s.ms ? ' · ' + esc(s.ms) + ' ms' : '') +
        (s.detail ? ' · ' + esc(s.detail) : '') + '</div>').join('') + '</details>' : '';
    const errHTML = m.error ? '<div class="notice warn">' + esc(t('ai_testchat_error')) + ': ' + esc(m.error) + '</div>' : '';
    return '<div class="sec-card ai-draft ai-test-msg ' + (isClient ? 'is-client' : 'is-ai') + '">' + head + bodyText + verifyHTML + diagHTML + agentSteps + errHTML + '</div>';
  }).join('');
  const tCreateForm = testProject ? '<form data-form="ai-test-session-add" class="sec-form">' +
    '<input type="hidden" name="project_id" value="' + esc(testProject.id) + '">' +
    '<div class="row"><div class="field"><label>' + esc(t('ai_chat_title')) + '</label><input name="title" autocomplete="off" placeholder="' + esc(t('ai_testchat_title')) + '"></div></div>' +
    '<button type="submit">' + esc(t('ai_testchat_create')) + '</button></form>'
    : '<form data-form="ai-test-session-add" class="sec-form">' +
    '<div class="row"><div class="field"><label>' + esc(t('ai_chat_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_id')) + ' (' + esc(t('ai_testchat_optional')) + ')</label><input name="chat_id" autocomplete="off" placeholder="123456789"></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_title')) + '</label><input name="title" autocomplete="off" placeholder="' + esc(t('ai_testchat_title')) + '"></div></div>' +
    '<button type="submit">' + esc(t('ai_testchat_create')) + '</button></form>';
  let tSelectedHTML = '';
  if (tsel) {
    const userKey = 'aiTestUsers:' + tsel.id;
    let users = S.data[userKey];
    if (!Array.isArray(users) || !users.length) users = [t('ai_test_client') + ' 1', t('ai_test_client') + ' 2'];
    const curSender = S.data.aiTestSender || users[0];
    const userChips = users.map(u => '<button type="button" class="' + (u === curSender ? 'small' : 'secondary small') + '" data-action="ai-test-user-pick" data-user="' + esc(u) + '">' + esc(u) + '</button>').join(' ') +
      ' <button type="button" class="secondary small" data-action="ai-test-user-add">' + esc(t('ai_test_user_add')) + '</button>';
    const feed = tMsgCards ? '<div class="ai-test-thread">' + tMsgCards + '</div>' : '<p class="muted">' + esc(t('ai_testchat_no_msgs')) + '</p>';
    const projLine = testProject ? ('<span class="badge">' + esc(testProject.name || testProject.id) + '</span> ') : (esc(accName[tsel.account_id] || tsel.account_id) + (tsel.chat_id ? ' · <span class="mono">' + esc(tsel.chat_id) + '</span>' : ''));
    tSelectedHTML = '<div class="ai-test-workbench"><div class="ai-test-sel-head"><h4>' + esc(tsel.title || tsel.id) + '</h4>' +
      '<div class="muted small">' + projLine + ' · ' + modeBadge(tsel.mode_snapshot || 'approval') + '</div></div>' +
      feed +
      '<form data-form="ai-test-message" class="sec-form ai-test-compose" data-session="' + esc(tsel.id) + '">' +
      '<input type="hidden" name="session_id" value="' + esc(tsel.id) + '">' +
      '<div class="field"><label>' + esc(t('ai_test_sender_pick')) + '</label><div class="row wrap" data-test-users="1">' + userChips + '</div></div>' +
      '<div class="field"><label>' + esc(t('ai_testchat_message')) + '</label><textarea name="text" rows="2" placeholder="' + esc(t('ai_testchat_message')) + '"></textarea></div>' +
      '<div class="ai-compose-row"><div class="field"><label>' + esc(t('ai_testchat_attach')) + '</label><input type="file" name="image" accept="image/png,image/jpeg,image/gif,image/webp" multiple></div>' +
      '<div class="field"><label>' + esc(t('ai_testchat_sender')) + '</label><input name="sender" value="' + esc(curSender) + '" autocomplete="off" placeholder="Client"></div>' +
      '<button type="submit">' + esc(t('ai_testchat_send')) + '</button></div></form></div>';
  } else {
    tSelectedHTML = '<p class="muted">' + esc(t('ai_testchat_no_session')) + '</p>';
  }
  const testChatHTML = '<div class="sec-block"><h3>' + esc(t('ai_testchat_title')) + (testProject ? ' <span class="badge">' + esc(testProject.name || testProject.id) + '</span>' : '') + '</h3>' +
    '<p class="muted small">' + esc(testProject ? t('ai_proj_testchat_hint') : (t('ai_testchat_hint') + ' ' + t('ai_testchat_dryrun_note'))) + '</p>' +
    '<h4>' + esc(t('ai_testchat_create')) + '</h4>' + tCreateForm +
    '<h4>' + esc(t('ai_testchat_sessions')) + '</h4>' +
    (tSessionRows ? '<div class="ai-test-sessions">' + tSessionRows + '</div>' + pagerHTML('testSessions', tsessPg) : '<p class="muted">' + esc(t('ai_testchat_empty')) + '</p>') +
    tSelectedHTML + '</div>';

  const card = (label, val) => '<div class="sec-card"><div class="muted small">' + esc(label) + '</div><b class="ai-big">' + esc(val) + '</b></div>';
  const sum = st.summary || {};
  const today = sum.today || {};
  const cardsHTML = '<h4>' + esc(t('ai_summary_today')) + '</h4><div class="sec-cards">' +
    card(t('ai_stat_calls'), today.requests || 0) + card(t('ai_stat_drafts'), today.drafts || 0) +
    card(t('ai_stat_sent'), today.sent || 0) + card(t('ai_stat_autosent'), today.autosent || 0) +
    card(t('ai_stat_approved'), today.approved || 0) + card(t('ai_stat_rejected'), today.rejected || 0) +
    card(t('ai_stat_errors'), today.errors || 0) + card(t('ai_stat_feedbacks'), today.feedbacks || 0) + '</div>' +
    '<h4>' + esc(t('ai_summary_all')) + '</h4><div class="sec-cards">' +
    card(t('ai_stat_pending'), sum.pending !== undefined ? sum.pending : (st.pending_drafts || 0)) +
    card(t('ai_stat_calls'), sum.requests !== undefined ? sum.requests : (counts.requests || 0)) +
    card(t('ai_stat_drafts'), sum.drafts !== undefined ? sum.drafts : (counts.drafts_total || 0)) +
    card(t('ai_stat_approved'), sum.approved || 0) + card(t('ai_stat_rejected'), sum.rejected || 0) +
    card(t('ai_stat_sent'), sum.sent || 0) + card(t('ai_stat_autosent'), sum.autosent || 0) +
    card(t('ai_stat_failed'), counts.draft_failed || 0) + card(t('ai_stat_errors'), sum.errors || 0) +
    card(t('ai_stat_feedbacks'), sum.feedbacks || 0) + card(t('ai_rate_drafts'), (sum.draft_rate_pct || 0) + '%') +
    card(t('ai_rate_approval'), (sum.approval_rate_pct || 0) + '%') + card(t('ai_rate_auto'), (sum.autosent_rate_pct || 0) + '%') + '</div>' +
    '<h4>' + esc(t('ai_summary_setup')) + '</h4><div class="sec-cards">' +
    card(t('ai_stat_settings'), st.chat_settings || 0) + card(t('ai_stat_memories'), st.memories || 0) +
    card(t('ai_stat_repos'), st.repos || 0) + card(t('ai_stat_docs'), st.knowledge_docs || 0) +
    card(t('ai_stat_sites'), st.sites || 0) + card(t('ai_stat_site_pages'), st.site_pages || 0) + card(t('ai_stat_site_images'), st.site_images || 0) + '</div>';
  const chartHTML = UI.chart({
    aria: t('ai_chart_aria'),
    labels: daily.map(d => String(d.day || '').slice(5)),
    series: [
      { label: t('ai_chart_requests'), cls: 'is-req', values: daily.map(d => d.requests || 0) },
      { label: t('ai_chart_drafts'), cls: 'is-draft', values: daily.map(d => d.drafts || 0) },
      { label: t('ai_chart_errors'), cls: 'is-err', values: daily.map(d => d.errors || 0) },
    ],
  });
  const dayRows = daily.map(d => '<tr><td>' + esc(d.day) + '</td><td>' + esc(d.requests) + '</td><td>' + esc(d.drafts) + '</td><td>' + esc(d.approved) + '</td><td>' + esc(d.rejected) + '</td><td>' + esc(d.sent) + '</td><td>' + esc(d.autosent) + '</td><td>' + esc(d.errors) + '</td><td>' + esc(d.feedbacks) + '</td></tr>').join('');
  const evPg = pageSlice('events', events);
  const evRows = evPg.items.map(e => '<tr><td class="col-nowrap">' + esc(fmtTime(e.ts)) + '</td><td class="col-nowrap">' + esc(e.kind) + '</td><td class="col-nowrap">' + esc(e.status || '') + '</td><td class="col-nowrap mono">' + esc(e.chat_id || '') + '</td><td class="small">' + esc(e.detail || '') + '</td></tr>').join('');
  const auditPg = pageSlice('aiAudit', audit);
  const auditRows = auditPg.items.map(a => '<tr><td class="col-nowrap">' + esc(fmtTime(a.ts)) + '</td><td class="col-nowrap">' + esc(a.operation) + '</td><td class="col-nowrap">' + esc(a.result || '') + '</td><td class="small">' + esc(a.detail || '') + '</td></tr>').join('');
  const analyticsHTML = '<details class="sec-block sec-fold"><summary>' + esc(t('ai_analytics_title')) + ' <span class="muted small">— ' + esc(t('ai_analytics_hint')) + '</span></summary>' +
    cardsHTML + '<h4>' + esc(t('ai_chart_title')) + '</h4>' + chartHTML +
    '<details class="sec-details"><summary>' + esc(t('ai_daily_title')) + '</summary><div class="table-wrap"><table><tr><th>' + esc(t('ai_day')) + '</th><th>' + esc(t('ai_stat_requests')) + '</th><th>' + esc(t('ai_stat_drafts')) + '</th><th>' + esc(t('ai_stat_approved')) + '</th><th>' + esc(t('ai_stat_rejected')) + '</th><th>' + esc(t('ai_stat_sent')) + '</th><th>' + esc(t('ai_stat_autosent')) + '</th><th>' + esc(t('ai_stat_errors')) + '</th><th>' + esc(t('ai_stat_feedbacks')) + '</th></tr>' + dayRows + '</table></div></details></div>' +
    '<div class="sec-block"><h3>' + esc(t('ai_events_title')) + '</h3><p class="muted small">' + esc(t('ai_events_hint')) + '</p>' +
    (evRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('ai_event_time')) + '</th><th>' + esc(t('ai_event_kind')) + '</th><th>' + esc(t('ai_event_status')) + '</th><th>' + esc(t('ai_event_chat')) + '</th><th>' + esc(t('ai_event_detail')) + '</th></tr>' + evRows + '</table></div>' + pagerHTML('events', evPg) : '<p class="muted">' + esc(t('ai_events_empty')) + '</p>') + '</div>' +
    '<div class="sec-block"><h3>' + esc(t('ai_audit_title')) + '</h3>' +
    (auditRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('ai_event_time')) + '</th><th>' + esc(t('operation')) + '</th><th>' + esc(t('status')) + '</th><th>' + esc(t('ai_event_detail')) + '</th></tr>' + auditRows + '</table></div>' + pagerHTML('aiAudit', auditPg) : '<p class="muted">' + esc(t('ai_audit_empty')) + '</p>') + '</details>';

  const knowledgeItems = S.data.aiKnowledge || [];
  const profiles = S.data.aiProfiles || [];
  const decisions = S.data.aiDecisions || [];
  const knKindOpts = ['fact', 'faq', 'rule', 'preference', 'context'].map(k => '<option value="' + k + '">' + esc(t('ai_kind_' + k) === 'ai_kind_' + k ? k : t('ai_kind_' + k)) + '</option>').join('');
  const knScopeLabel = (it) => it.scope === 'global' || !it.chat_id ? '<span class="badge">' + esc(t('ai_kn_global')) + '</span>' : '<span class="badge warn">' + esc(t('ai_kn_chat')) + ': ' + esc(it.chat_id) + '</span>';
  const knPg = pageSlice('aiKn', knowledgeItems);
  const knRows = knPg.items.map(it => '<tr><td>' + knScopeLabel(it) + '<div class="muted small mono">' + esc(it.account_id || '') + '</div></td>' +
    '<td class="col-nowrap"><span class="badge">' + esc(t('ai_kind_' + it.kind) === 'ai_kind_' + it.kind ? it.kind : t('ai_kind_' + it.kind)) + '</span></td>' +
    '<td class="ai-content">' + (it.title ? '<b>' + esc(it.title) + '</b><br>' : '') + esc(it.content) +
    '<div class="muted small">' + esc(t('ai_kn_source')) + ': ' + esc(it.source || '') + (it.tokens ? ' · ' + esc(t('ai_kn_tokens')) + ': ' + esc(it.tokens) : '') + ' · ' + esc(fmtTime(it.updated_at || it.created_at)) + '</div></td>' +
    '<td class="col-nowrap"><label class="check-inline"><input type="checkbox" data-action="ai-knowledge-toggle" data-id="' + esc(it.id) + '"' + (it.active ? ' checked' : '') + '></label></td>' +
    '<td class="col-nowrap"><button type="button" class="secondary small" data-action="ai-knowledge-delete" data-id="' + esc(it.id) + '">' + esc(t('delete')) + '</button></td></tr>').join('');
  const knHTML = '<div class="sec-block"><h3>' + esc(t('ai_kn_title')) + '</h3><p class="muted small">' + esc(t('ai_kn_hint')) + '</p>' +
    '<p class="muted small">' + esc(t('ai_kn_go_overview')) + ' <button type="button" class="secondary small" data-action="ai-tab" data-tab="overview">' + esc(t('ai_tab_overview')) + '</button></p>' +
    '<form data-form="ai-knowledge-add" class="sec-form"><div class="row"><div class="field"><label>' + esc(t('ai_kn_scope')) + '</label><select name="scope"><option value="global">' + esc(t('ai_kn_global')) + '</option><option value="chat">' + esc(t('ai_kn_chat')) + '</option></select></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_id')) + '</label><input name="chat_id" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_kn_kind')) + '</label><select name="kind">' + knKindOpts + '</select></div></div>' +
    '<div class="field"><label>' + esc(t('ai_kn_title_field')) + '</label><input name="title" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_kn_content')) + '</label><textarea name="content" rows="2" required></textarea></div>' +
    '<button type="submit">' + esc(t('ai_kn_add')) + '</button></form>' +
    (knRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('ai_kn_scope')) + '</th><th>' + esc(t('ai_kn_kind')) + '</th><th>' + esc(t('ai_kn_content')) + '</th><th>' + esc(t('ai_kn_active')) + '</th><th></th></tr>' + knRows + '</table></div>' + pagerHTML('aiKn', knPg) : '<p class="muted">' + esc(t('ai_kn_empty')) + '</p>') + '</div>';
  const profPg = pageSlice('profiles', profiles);
  const profileCards = profPg.items.map(p => {
    const rules = Array.isArray(p.rules) ? p.rules : [];
    const ruleList = (list) => '<ul class="ai-rules">' + list.map(r => '<li>' + esc(r) + '</li>').join('') + '</ul>';
    let rulesHTML = '';
    if (rules.length) {
      rulesHTML = '<div class="small"><b>' + esc(t('ai_profile_rules')) + ' ' + UI.count(rules.length) + '</b>' +
        (rules.length > 6 ? ruleList(rules.slice(0, 6)) + '<details><summary>' + esc(t('ai_rules_more')) + ' (+' + esc(rules.length - 6) + ')</summary>' + ruleList(rules.slice(6)) + '</details>' : ruleList(rules)) + '</div>';
    }
    return '<div class="sec-card ai-draft"><div class="row spread"><b>' + esc(p.chat_id || t('ai_profile_scope_all')) + '</b><span class="muted small col-nowrap">' + esc(fmtTime(p.updated_at)) + '</span></div>' +
      (p.summary ? '<div class="ai-quote">' + esc(p.summary) + '</div>' : '') + rulesHTML + '</div>';
  }).join('');
  const profileHTML = '<div class="sec-block"><h3>' + esc(t('ai_profile_title')) + '</h3><p class="muted small">' + esc(t('ai_profile_hint')) + '</p>' +
    '<form data-form="ai-profile-rebuild" class="sec-form"><div class="row form-row"><div class="field"><label>' + esc(t('ai_chat_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_chat_id')) + '</label><input name="chat_id" autocomplete="off"></div>' +
    '<button type="submit">' + esc(t('ai_profile_rebuild')) + '</button></div></form>' +
    (profileCards ? '<div class="ai-list">' + profileCards + '</div>' + pagerHTML('profiles', profPg) : '<p class="muted">' + esc(t('ai_profile_empty')) + '</p>') + '</div>';
  const knowledgeHTML = knHTML + profileHTML;
  const decActionBadge = (a) => '<span class="badge ' + (a === 'reply' ? 'ok' : (a === 'escalate' ? 'warn' : '')) + '">' + esc(t('ai_testchat_act_' + a) === 'ai_testchat_act_' + a ? a : t('ai_testchat_act_' + a)) + '</span>';
  const decPg = pageSlice('journal', decisions);
  const decRows = decPg.items.map(d => '<tr><td class="small col-nowrap">' + esc(fmtTime(d.created_at)) + '</td>' +
    '<td class="small">' + esc(d.chat_title || d.chat_id) + '<div class="muted mono">' + esc(d.chat_id) + '</div></td>' +
    '<td class="ai-content small">' + esc(d.incoming_sender ? d.incoming_sender + ': ' : '') + esc(d.incoming_text || '') +
    (d.draft_text ? '<div class="ai-quote">' + esc(d.draft_text) + '</div>' : '') + '</td>' +
    '<td class="col-nowrap">' + decActionBadge(d.action || 'ignore') + ' ' + draftStatus(d.status) + (d.verify_status ? ' ' + aiVerifyBadge(d) : '') + '</td>' +
    '<td class="small col-nowrap">' + esc((d.confidence || 0).toFixed ? d.confidence.toFixed(2) : d.confidence) + (d.evidence && d.evidence.length ? '<div class="muted">' + esc(d.evidence.join(', ')) + '</div>' : '') + '</td>' +
    '<td class="small">' + esc(d.reason || '') + (d.error ? '<div class="sec-error">' + esc(d.error) + '</div>' : '') + '</td>' +
    '<td class="small">' + esc(d.model || '') + '<div class="muted">' + esc(d.tokens_in) + '/' + esc(d.tokens_out) + (d.latency_ms ? ' · ' + esc(d.latency_ms) + ' ms' : '') + '</div></td></tr>').join('');
  const journalHTML = '<div class="sec-block"><h3>' + esc(t('ai_journal_title')) + '</h3><p class="muted small">' + esc(t('ai_journal_hint')) + '</p>' +
    (decRows ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('ai_event_time')) + '</th><th>' + esc(t('ai_event_chat')) + '</th><th>' + esc(t('ai_journal_incoming')) + ' / ' + esc(t('ai_draft_reply')) + '</th><th>' + esc(t('ai_journal_action')) + '</th><th>' + esc(t('ai_testchat_confidence')) + '</th><th>' + esc(t('ai_testchat_reason')) + '</th><th>' + esc(t('ai_testchat_model')) + '</th></tr>' + decRows + '</table></div>' + pagerHTML('journal', decPg) : '<p class="muted">' + esc(t('ai_journal_empty')) + '</p>') + '</div>';

  const memFiles = S.data.aiMemoryFiles || [];
  const sharedGroups = S.data.aiSharedGroups || [];
  const accOptionsBlank = (sel) => '<option value=""' + (!sel ? ' selected' : '') + '>—</option>' + accOptions(sel);
  const groupSelect = (sel, blankLabel) => '<option value=""' + (!sel ? ' selected' : '') + '>' + esc(blankLabel) + '</option>' +
    sharedGroups.map(g => '<option value="' + esc(g.id) + '"' + (String(sel || '') === String(g.id) ? ' selected' : '') + '>' + esc(g.name || g.id) + ' (' + esc(g.id) + ')</option>').join('');
  const mfScopeOpts = (sel) => ['global', 'chat', 'group'].map(sc => '<option value="' + sc + '"' + (sel === sc ? ' selected' : '') + '>' + esc(t('ai_mf_' + sc)) + '</option>').join('');
  const mfCards = memFiles.map(f => {
    const scope = f.scope || 'global';
    const scopeBadge = '<span class="badge ' + (scope === 'global' ? '' : 'warn') + '">' + esc(t('ai_mf_' + scope)) + '</span>';
    const builtin = f.source === 'builtin' ? ' <span class="badge">' + esc(t('ai_mf_builtin')) + '</span>' : '';
    return '<div class="sec-card" data-mf-id="' + esc(f.id) + '">' +
      '<div class="row spread wrap"><div class="row wrap"><b>' + esc(f.title || f.id) + '</b> ' + scopeBadge + builtin + '</div>' +
      '<span class="muted small col-nowrap">' + esc(t('ai_mf_updated')) + ': ' + esc(fmtTime(f.updated_at || f.created_at)) + '</span></div>' +
      '<div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_mf_title')) + '</label><input data-mf="title" value="' + esc(f.title || '') + '" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_scope')) + '</label><select data-mf="scope">' + mfScopeOpts(scope) + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_account')) + '</label><select data-mf="account_id">' + accOptionsBlank(f.account_id || '') + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_chat_id')) + '</label><input data-mf="chat_id" value="' + esc(f.chat_id || '') + '" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_group_sel')) + '</label><select data-mf="group_id">' + groupSelect(f.group_id || '', t('ai_mf_group_none')) + '</select></div></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_content')) + '</label><textarea data-mf="content" rows="8">' + esc(f.content || '') + '</textarea></div>' +
      '<div class="row spread wrap"><label class="check-inline"><input type="checkbox" data-action="ai-memory-file-toggle" data-id="' + esc(f.id) + '"' + (f.active ? ' checked' : '') + '><span>' + esc(t('ai_mf_active')) + '</span></label>' +
      '<div class="row"><button type="button" class="secondary small" data-action="ai-memory-file-save" data-id="' + esc(f.id) + '">' + esc(t('ai_mf_save')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-memory-file-delete" data-id="' + esc(f.id) + '">' + esc(t('ai_mf_delete')) + '</button></div></div></div>';
  }).join('');
  const mfHTML = '<div class="sec-block"><h3>' + esc(t('ai_mf_title_sec')) + ' ' + UI.count(memFiles.length) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_mf_hint')) + '</p>' +
    '<form data-form="ai-memory-file-add" class="sec-form">' +
    '<div class="field"><label>' + esc(t('ai_mf_files')) + '</label><input class="ai-file-input" type="file" name="files" multiple accept=".txt,.md,.markdown,.json,.csv,.yml,.yaml,.log,text/plain,text/markdown,application/json"><div class="muted small">' + esc(t('ai_mf_files_hint')) + '</div></div>' +
    '<div class="row wrap">' +
    '<div class="field"><label>' + esc(t('ai_mf_title')) + '</label><input name="title" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_mf_scope')) + '</label><select name="scope">' + mfScopeOpts('global') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_mf_account')) + '</label><select name="account_id">' + accOptionsBlank('') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_mf_chat_id')) + '</label><input name="chat_id" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_mf_group_sel')) + '</label><select name="group_id">' + groupSelect('', t('ai_mf_group_none')) + '</select></div></div>' +
    '<div class="field"><label>' + esc(t('ai_mf_content')) + '</label><textarea name="content" rows="8"></textarea></div>' +
    '<button type="submit">' + esc(t('ai_mf_files_add')) + '</button></form>' +
    (mfCards ? '<div class="ai-list">' + mfCards + '</div>' : '<p class="muted">' + esc(t('ai_mf_empty')) + '</p>') + '</div>';
  const allChats = (S.data.aiChats || []).map(ch => ({ account_id: ch.account_id, chat_id: ch.chat_id, title: ch.title || ch.chat_name || '' }));
  const seenChat = new Set();
  for (const g of sharedGroups) for (const c of (g.chats || [])) {
    const key = c.account_id + '|' + c.chat_id;
    if (!seenChat.has(key)) { seenChat.add(key); allChats.push({ account_id: c.account_id, chat_id: c.chat_id, title: c.title || '' }); }
  }
  const cachedChatChoices = allChats.filter(c => c.account_id && c.chat_id).map(c => {
    const title = c.title || c.chat_id;
    return '<option value="' + esc(c.account_id + '|' + c.chat_id) + '" data-title="' + esc(title) + '">' +
      esc((accName[c.account_id] || c.account_id) + ' · ' + title) + '</option>';
  }).join('');
  const repoOptions = ((S.data.aiStats || {}).repo_list || []).filter(r => r && r.repo);
  const sharedScopeOpts = (sel) => {
    const opts = [['', t('ai_scope_default')], ['chat', t('ai_scope_chat')], ['global', t('ai_scope_global')], ['github', t('ai_scope_github')], ['site', t('ai_scope_site')], ['none', t('ai_scope_none')]];
    for (const r of repoOptions) opts.push(['repo:' + r.repo, 'GitHub: ' + r.repo]);
    if (sel && !opts.some(o => o[0] === sel)) opts.push([sel, sel]);
    return opts.map(o => '<option value="' + esc(o[0]) + '"' + (sel === o[0] ? ' selected' : '') + '>' + esc(o[1]) + '</option>').join('');
  };
  const groupCards = sharedGroups.map(g => {
    const tags = Array.isArray(g.tags) ? g.tags : [];
    const chats = (g.chats || []).map(c => '<div class="ai-link-row">' +
      '<div><b>' + esc(c.title || c.chat_id) + '</b> <span class="muted small mono">' + esc(c.account_id) + ' · ' + esc(c.chat_id) + '</span>' +
      (c.source && c.source !== 'manual' ? ' <span class="badge warn">' + esc(c.source === 'auto_tag' ? t('ai_shared_source_auto') : c.source) + '</span>' : '') + '</div>' +
      '<button type="button" class="secondary small" data-action="ai-shared-unlink" data-account="' + esc(c.account_id) + '" data-chat="' + esc(c.chat_id) + '">' + esc(t('ai_shared_unlink')) + '</button></div>').join('');
    return '<div class="sec-card" data-shared-id="' + esc(g.id) + '">' +
      '<div class="row spread wrap"><div><b>' + esc(g.name || g.id) + '</b> <span class="muted small mono">' + esc(g.id) + '</span></div>' +
      '<span class="muted small">' + esc(t('ai_shared_chats')) + ': ' + esc((g.chats || []).length) + '</span></div>' +
      '<div class="row wrap small"><span class="muted">' + esc(t('ai_shared_tags')) + ':</span>' +
      (tags.length ? tags.map(tag => '<span class="badge">#' + esc(tag) + '</span>').join(' ') : '<span class="muted">—</span>') +
      (g.auto_link ? ' <span class="badge ok">' + esc(t('ai_shared_auto_on')) + '</span>' : '') +
      (g.sentry_enabled ? ' <span class="badge">' + esc(t('ai_chat_sentry')) + '</span>' : '') +
      (g.fortenlog_enabled ? ' <span class="badge">' + esc(t('ai_chat_fortenlog')) + '</span>' : '') + '</div>' +
      (chats || '<p class="muted small">' + esc(t('ai_shared_empty')) + '</p>') +
      '<details class="sec-fold ai-group-edit"' + (g.auto_link ? '' : '') + '><summary>' + esc(t('ai_shared_edit')) + '</summary>' +
      '<form data-form="ai-shared-save" data-id="' + esc(g.id) + '">' +
      '<div class="row wrap"><div class="field"><label>' + esc(t('ai_shared_name')) + '</label><input name="name" value="' + esc(g.name || '') + '" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_shared_tags')) + '</label><input name="tags" value="' + esc(tags.join(', ')) + '" autocomplete="off" placeholder="support, exampleapp"></div>' +
      '<div class="field"><label>' + esc(t('ai_shared_knowledge_scope')) + '</label><select name="knowledge_scope">' + sharedScopeOpts(g.knowledge_scope || '') + '</select></div></div>' +
      '<p class="muted small">' + esc(t('ai_shared_tags_help')) + '</p>' +
      '<div class="field"><label>' + esc(t('ai_chat_prompt')) + '</label><textarea name="system_prompt" rows="5">' + esc(g.system_prompt || '') + '</textarea></div>' +
      '<div class="field"><label>' + esc(t('ai_chat_rules')) + '</label><textarea name="response_rules" rows="4">' + esc(g.response_rules || '') + '</textarea></div>' +
      '<div class="field"><label>' + esc(t('ai_chat_context_notes')) + '</label><textarea name="context_notes" rows="4">' + esc(g.context_notes || '') + '</textarea></div>' +
      '<div class="row wrap"><label class="check-inline"><input type="checkbox" name="auto_link"' + (g.auto_link ? ' checked' : '') + '><span>' + esc(t('ai_shared_auto_link')) + '</span></label>' +
      '<label class="check-inline"><input type="checkbox" name="sentry_enabled"' + (g.sentry_enabled ? ' checked' : '') + '><span>' + esc(t('ai_shared_sentry')) + '</span></label>' +
      '<label class="check-inline"><input type="checkbox" name="fortenlog_enabled"' + (g.fortenlog_enabled ? ' checked' : '') + '><span>' + esc(t('ai_shared_fortenlog')) + '</span></label></div>' +
      '<p class="muted small">' + esc(t('ai_shared_sentry_hint')) + '</p>' +
      '<p class="muted small">' + esc(t('ai_shared_fortenlog_hint')) + '</p>' +
      '<button type="submit">' + esc(t('save')) + '</button></form></details></div>';
  }).join('');
  const linkChatPicker = cachedChatChoices
    ? '<div class="field"><label>' + esc(t('ai_shared_pick_chat')) + '</label><select name="chat_pick"><option value="">' + esc(t('ai_shared_pick_manual')) + '</option>' + cachedChatChoices + '</select></div>'
    : '';
  const sharedHTML = '<div class="sec-block"><h3>' + esc(t('ai_shared_title')) + ' ' + UI.count(sharedGroups.length) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_shared_hint')) + '</p>' +
    '<p class="muted small">' + esc(t('ai_shared_hint_tags')) + '</p>' +
    '<div class="row wrap"><button type="button" class="secondary small" data-action="ai-shared-auto-link">' + esc(t('ai_shared_auto_link_now')) + '</button></div>' +
    '<form data-form="ai-shared-link" class="sec-form"><div class="row wrap">' + linkChatPicker +
    '<div class="field"><label>' + esc(t('ai_shared_group')) + '</label><select name="group_id">' + groupSelect('', t('ai_shared_new_group')) + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_shared_name')) + '</label><input name="group_name" autocomplete="off" placeholder="' + esc(t('ai_shared_new_group')) + '"></div></div>' +
    '<details class="sec-fold"><summary>' + esc(t('ai_shared_manual_link')) + '</summary><div class="row wrap">' +
    '<div class="field"><label>' + esc(t('ai_shared_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
    '<div class="field"><label>' + esc(t('ai_shared_chat_id')) + '</label><input name="chat_id" autocomplete="off"></div>' +
    '<div class="field"><label>' + esc(t('ai_shared_chat_title')) + '</label><input name="title" autocomplete="off"></div></div></details>' +
    '<button type="submit">' + esc(t('ai_shared_link')) + '</button></form>' +
    (groupCards ? '<div class="ai-list">' + groupCards + '</div>' : '<p class="muted">' + esc(t('ai_shared_empty')) + '</p>') + '</div>';
  const memoryHTML = sharedHTML + mfHTML;

  const sn = S.data.aiSentry || {};
  const snReleases = S.data.aiSentryReleases || [];
  const snIssues = S.data.aiSentryIssues || [];
  const snDetail = S.data.aiSentryDetail || null;
  const yn = (v) => v ? ('<span class="badge ok">' + esc(t('ai_sentry_yes')) + '</span>') : ('<span class="badge">' + esc(t('ai_sentry_no')) + '</span>');
  const snRelPg = pageSlice('aiSentryRel', snReleases);
  const snRelRows = snRelPg.items.map(r => '<tr><td class="mono small col-nowrap">' + esc(r.version || '') + '</td><td class="small col-nowrap">' + esc(fmtTime(r.date_released || r.date_created)) + '</td></tr>').join('');
  const snIssuePg = pageSlice('aiSentryIssue', snIssues);
  const snIssueRows = snIssuePg.items.map(it => '<tr><td class="col-nowrap mono small">' + esc(it.short_id || it.id) + '</td>' +
    '<td class="small">' + esc(it.title || '') + (it.culprit ? '<div class="muted mono">' + esc(it.culprit) + '</div>' : '') + '</td>' +
    '<td class="col-nowrap num">' + esc(it.count || '0') + '</td><td class="col-nowrap num">' + esc(it.user_count || 0) + '</td>' +
    '<td class="small col-nowrap">' + esc(it.last_seen ? fmtTime(it.last_seen) : '—') + '</td>' +
    '<td class="col-nowrap"><div class="row ai-row-nowrap"><button type="button" class="secondary small" data-action="ai-sentry-detail" data-id="' + esc(it.id) + '">' + esc(t('ai_sentry_detail')) + '</button>' +
    '<button type="button" class="secondary small" data-action="ai-sentry-notify" data-id="' + esc(it.id) + '">' + esc(t('ai_sentry_notify')) + '</button></div></td></tr>').join('');
  let snDetailHTML = '';
  if (snDetail) {
    const ev = snDetail.latest_event || {};
    snDetailHTML = '<div class="sec-card ai-sentry-detail"><div class="row spread wrap"><b>' + esc(snDetail.short_id || snDetail.id || '') + ' — ' + esc(snDetail.title || '') + '</b>' +
      '<span class="muted small">' + esc(snDetail.project || '') + '</span></div>' +
      '<div class="muted small">' + esc(t('ai_sentry_count')) + ': ' + esc(snDetail.count || '0') + ' · ' + esc(t('ai_sentry_users')) + ': ' + esc(snDetail.user_count || 0) +
      (snDetail.first_seen ? ' · ' + esc(t('ai_sentry_first_seen')) + ': ' + esc(fmtTime(snDetail.first_seen)) : '') + (snDetail.last_seen ? ' · ' + esc(t('ai_sentry_last_seen')) + ': ' + esc(fmtTime(snDetail.last_seen)) : '') + '</div>' +
      (snDetail.culprit ? '<div class="small mono">' + esc(snDetail.culprit) + '</div>' : '') +
      (ev.summary ? '<div class="ai-quote"><div class="muted small">' + esc(ev.title || '') + (ev.release ? ' · ' + esc(ev.release) : '') + (ev.date ? ' · ' + esc(fmtTime(ev.date)) : '') + '</div>' + esc(ev.summary) + '</div>' : '') + '</div>';
  }
  const sentryHTML = '<div class="sec-block ai-sentry-block"><div class="row spread wrap"><h3>' + esc(t('ai_sentry_title')) + '</h3>' +
    '<button type="button" class="secondary small" data-action="ai-sentry-refresh">' + esc(t('ai_sentry_refresh')) + '</button></div>' +
    '<p class="muted small">' + esc(t('ai_sentry_hint')) + '</p>' +
    '<div class="ai-stat-grid ai-sentry-stats">' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_enabled')) + '</div><div class="value">' + yn(sn.enabled) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_configured')) + '</div><div class="value">' + yn(sn.configured) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_token_dsn')) + '</div><div class="value">' + yn(sn.has_auth_token) + ' ' + yn(sn.has_dsn) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_readonly')) + '</div><div class="value">' + yn(sn.read_only) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_org')) + '</div><div class="value small">' + esc(sn.org || '—') + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_project')) + '</div><div class="value small">' + esc(sn.project || '—') + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_region')) + '</div><div class="value small">' + esc(sn.region || '—') + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_latest')) + '</div><div class="value small mono">' + esc(sn.latest_release || '—') + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_sentry_unresolved')) + '</div><div class="value">' + esc(sn.unresolved_issues === undefined ? '—' : sn.unresolved_issues) + '</div></div></div>' +
    (sn.last_error ? '<div class="sec-error">' + esc(sn.last_error) + '</div>' : '') +
    '<h4>' + esc(t('ai_sentry_releases')) + ' ' + UI.count(snReleases.length) + '</h4>' +
    (snRelRows ? '<div class="table-wrap"><table class="sec-table ai-sentry-table"><tr><th class="col-nowrap">' + esc(t('ai_sentry_version')) + '</th><th class="col-nowrap">' + esc(t('ai_event_time')) + '</th></tr>' + snRelRows + '</table></div>' + pagerHTML('aiSentryRel', snRelPg) : '<p class="muted">' + esc(t('ai_sentry_releases_empty')) + '</p>') +
    '<h4>' + esc(t('ai_sentry_issues')) + ' ' + UI.count(snIssues.length) + '</h4>' +
    (snIssueRows ? '<div class="table-wrap"><table class="sec-table ai-sentry-table"><tr><th class="col-nowrap">' + esc(t('ai_sentry_short')) + '</th><th>' + esc(t('ai_kn_title')) + '</th><th class="col-nowrap">' + esc(t('ai_sentry_count')) + '</th><th class="col-nowrap">' + esc(t('ai_sentry_users')) + '</th><th class="col-nowrap">' + esc(t('ai_sentry_last_seen')) + '</th><th></th></tr>' + snIssueRows + '</table></div>' + pagerHTML('aiSentryIssue', snIssuePg) : '<p class="muted">' + esc(t('ai_sentry_issues_empty')) + '</p>') +
    snDetailHTML + '</div>';

  const fl = S.data.aiFortenlog || {};
  const flProjects = fl.projects || {};
  const flPid = (typeof fortenlogSelectedProject === 'function' ? fortenlogSelectedProject() : '') || fl.project_id || fl.resolved_project_id || Object.keys(flProjects)[0] || '';
  const flRelPage = S.data.aiFortenlogReleasesPage || null;
  const flIssPage = S.data.aiFortenlogIssuesPage || null;
  const flDetail = S.data.aiFortenlogDetail || null;
  const flEvPage = S.data.aiFortenlogEventsPage || null;
  const flEvDetail = S.data.aiFortenlogEventDetail || null;
  const flY = (v) => '<span class="badge' + (v ? ' ok' : '') + '">' + esc(t(v ? 'ai_fortenlog_yes' : 'ai_fortenlog_no')) + '</span>';
  const flSafeLink = (href, label) => (href && /^https:\/\//.test(String(href))) ? '<a href="' + esc(href) + '" target="_blank" rel="noopener noreferrer">' + esc(label || href) + '</a>' : '';
  const flPager = (kind, pg) => {
    if (!pg) return '';
    const total = Number(pg.total) || 0;
    const limit = Number(pg.limit) || 25;
    const offset = Number(pg.offset) || 0;
    if (!total) return '';
    const count = (pg.items || []).length;
    const from = count ? offset + 1 : 0;
    const to = offset + count;
    const limits = [10, 25, 50];
    const opts = limits.map(n => '<option value="' + n + '"' + (n === limit ? ' selected' : '') + '>' + n + '</option>').join('');
    const prev = Math.max(0, offset - limit);
    const next = offset + limit;
    return '<div class="row spread audit-pager">' +
      '<span class="muted small">' + esc(t('pager_total')) + ': ' + esc(fmtNum(total)) + ' (' + esc(from) + '–' + esc(to) + ')</span>' +
      '<div class="row">' +
      '<label class="muted small">' + esc(t('pager_per_page')) + ' <select data-action="ai-fortenlog-limit" data-kind="' + kind + '">' + opts + '</select></label>' +
      '<button type="button" class="secondary small" data-action="ai-fortenlog-page" data-kind="' + kind + '" data-offset="' + prev + '"' + (offset <= 0 ? ' disabled' : '') + '>' + esc(t('pager_newer')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-fortenlog-page" data-kind="' + kind + '" data-offset="' + next + '"' + (next >= total ? ' disabled' : '') + '>' + esc(t('pager_older')) + '</button>' +
      '</div></div>';
  };
  const flProjOpts = (() => {
    const ids = Object.keys(flProjects).slice(0, 50);
    if (flPid && ids.indexOf(flPid) < 0) ids.unshift(flPid);
    return ids.map(id => '<option value="' + esc(id) + '"' + (id === flPid ? ' selected' : '') + '>' + esc(flProjects[id] || id) + ' (' + esc(id) + ')</option>').join('');
  })();
  const flRelItems = (flRelPage && flRelPage.items) || [];
  const flRelRows = flRelItems.map(v => '<tr><td class="mono small col-nowrap">' + esc(v) + '</td></tr>').join('');
  const flIssItems = (flIssPage && flIssPage.items) || [];
  const flIssRows = flIssItems.map(it => {
    const links = it.links || {};
    return '<tr><td class="col-nowrap mono small">' + esc(it.id || '') + '</td>' +
      '<td class="small">' + esc(it.title || '') + (it.culprit ? '<div class="muted mono">' + esc(it.culprit) + '</div>' : '') +
        (links.issue ? '<div class="small">' + flSafeLink(links.issue, t('ai_fortenlog_open')) + '</div>' : '') + '</td>' +
      '<td class="col-nowrap small">' + esc(it.status || '') + '</td>' +
      '<td class="col-nowrap num">' + esc(it.count || 0) + '</td>' +
      '<td class="col-nowrap num">' + esc(it.users_affected || 0) + '</td>' +
      '<td class="small col-nowrap">' + esc(it.last_seen ? fmtTime(it.last_seen) : '—') + '</td>' +
      '<td class="col-nowrap"><div class="row ai-row-nowrap">' +
        '<button type="button" class="secondary small" data-action="ai-fortenlog-detail" data-id="' + esc(it.id) + '">' + esc(t('ai_fortenlog_detail')) + '</button>' +
        '<button type="button" class="secondary small" data-action="ai-fortenlog-notify" data-id="' + esc(it.id) + '">' + esc(t('ai_fortenlog_notify')) + '</button>' +
      '</div></td></tr>';
  }).join('');
  let flDetailHTML = '';
  if (flDetail) {
    const links = flDetail.links || {};
    const evItems = (flEvPage && flEvPage.items) || [];
    const evRows = evItems.map(ev => '<tr>' +
      '<td class="small col-nowrap">' + esc(ev.timestamp ? fmtTime(ev.timestamp) : '—') + '</td>' +
      '<td class="small">' + esc(ev.event_type || '') + (ev.release_version ? ' · ' + esc(ev.release_version) : '') + '</td>' +
      '<td class="small">' + esc([ev.os, ev.browser, ev.region].filter(Boolean).join(' · ')) + '</td>' +
      '<td class="col-nowrap"><div class="row ai-row-nowrap">' +
        '<button type="button" class="secondary small" data-action="ai-fortenlog-event" data-id="' + esc(ev.id) + '">' + esc(t('ai_fortenlog_event')) + '</button>' +
        (ev.link ? flSafeLink(ev.link, t('ai_fortenlog_open')) : '') +
      '</div></td></tr>').join('');
    flDetailHTML = '<div class="sec-card ai-fortenlog-detail"><div class="row spread wrap">' +
      '<b>' + esc(flDetail.id || '') + ' — ' + esc(flDetail.title || '') + '</b>' +
      '<span class="muted small">' + esc(flDetail.project_id || '') + '</span></div>' +
      '<div class="muted small">' + esc(t('ai_fortenlog_status')) + ': ' + esc(flDetail.status || '—') + ' · ' +
        esc(t('ai_fortenlog_count')) + ': ' + esc(flDetail.count || 0) + ' · ' +
        esc(t('ai_fortenlog_users')) + ': ' + esc(flDetail.users_affected || 0) +
        (flDetail.first_seen ? ' · ' + esc(t('ai_fortenlog_first_seen')) + ': ' + esc(fmtTime(flDetail.first_seen)) : '') +
        (flDetail.last_seen ? ' · ' + esc(t('ai_fortenlog_last_seen')) + ': ' + esc(fmtTime(flDetail.last_seen)) : '') + '</div>' +
      (flDetail.culprit ? '<div class="small mono">' + esc(flDetail.culprit) + '</div>' : '') +
      ((links.issue || links.project) ? '<div class="row wrap small">' + flSafeLink(links.issue, t('ai_fortenlog_open_issue')) + ' ' + flSafeLink(links.project, t('ai_fortenlog_open_project')) + '</div>' : '') +
      '<h4>' + esc(t('ai_fortenlog_events')) + ' ' + UI.count((flEvPage && flEvPage.total) || 0) + '</h4>' +
      (evRows ? '<div class="table-wrap"><table class="sec-table ai-fortenlog-table"><tr><th class="col-nowrap">' + esc(t('ai_event_time')) + '</th><th>' + esc(t('ai_fortenlog_event_type')) + '</th><th>' + esc(t('ai_fortenlog_client')) + '</th><th></th></tr>' + evRows + '</table></div>' + flPager('events', flEvPage) : '<p class="muted small">' + esc(t('ai_fortenlog_events_empty')) + '</p>');
    if (flEvDetail) {
      const preview = Array.isArray(flEvDetail.payload_preview) ? flEvDetail.payload_preview.join('\n') : '';
      flDetailHTML += '<div class="sec-card ai-fortenlog-event-detail"><div class="row spread wrap"><b>' + esc(flEvDetail.id || '') + '</b>' +
        (flEvDetail.link ? flSafeLink(flEvDetail.link, t('ai_fortenlog_open')) : '') + '</div>' +
        '<div class="muted small">' + esc(flEvDetail.timestamp ? fmtTime(flEvDetail.timestamp) : '—') +
        (flEvDetail.release_version ? ' · ' + esc(flEvDetail.release_version) : '') +
        (flEvDetail.environment ? ' · ' + esc(flEvDetail.environment) : '') + '</div>' +
        (preview ? '<pre class="json ai-fortenlog-payload">' + esc(preview) + '</pre>' : '') +
        (flEvDetail.payload_truncated ? '<p class="muted small">' + esc(t('ai_fortenlog_payload_truncated')) + '</p>' : '') +
        '</div>';
    }
    flDetailHTML += '</div>';
  }
  const fortenlogHTML = '<div class="sec-block ai-fortenlog-block"><div class="row spread wrap"><h3>' + esc(t('ai_fortenlog_title')) + '</h3>' +
    '<button type="button" class="secondary small" data-action="ai-fortenlog-refresh">' + esc(t('ai_fortenlog_refresh')) + '</button></div>' +
    '<p class="muted small">' + esc(t('ai_fortenlog_hint')) + '</p>' +
    '<div class="ai-stat-grid ai-fortenlog-stats">' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_enabled')) + '</div><div class="value">' + flY(fl.enabled) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_configured')) + '</div><div class="value">' + flY(fl.configured) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_token')) + '</div><div class="value">' + flY(fl.has_token) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_readonly')) + '</div><div class="value">' + flY(fl.read_only) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_base_url')) + '</div><div class="value small mono">' + esc(fl.base_url || '—') + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_project')) + '</div><div class="value small mono">' + esc(flPid || '—') + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_latest')) + '</div><div class="value small mono">' + esc(fl.latest_release || '—') + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_unresolved')) + '</div><div class="value">' + esc(fl.unresolved_issues === undefined ? '—' : fl.unresolved_issues) + '</div></div>' +
    '<div class="ai-stat"><div class="label">' + esc(t('ai_fortenlog_links')) + '</div><div class="value">' + flY(fl.has_link_templates) + '</div></div></div>' +
    (fl.last_error ? '<div class="sec-error">' + esc(fl.last_error) + '</div>' : '') +
    (fl.configured ? '<div class="row wrap ai-fortenlog-toolbar"><label class="muted small">' + esc(t('ai_fortenlog_project')) + ' <select data-action="ai-fortenlog-project">' + (flProjOpts || '<option value="">—</option>') + '</select></label>' +
      (fl.project_url ? ' ' + flSafeLink(fl.project_url, t('ai_fortenlog_open_project')) : '') +
      '<span class="muted small">' + esc(t('ai_fortenlog_projects_total')) + ': ' + esc(fl.accessible_projects || Object.keys(flProjects).length || 0) + '</span></div>' : '') +
    '<h4>' + esc(t('ai_fortenlog_releases')) + ' ' + UI.count((flRelPage && flRelPage.total) || 0) + '</h4>' +
    (flRelRows ? '<div class="table-wrap"><table class="sec-table ai-fortenlog-table"><tr><th>' + esc(t('ai_fortenlog_version')) + '</th></tr>' + flRelRows + '</table></div>' + flPager('releases', flRelPage) : '<p class="muted small">' + esc(t('ai_fortenlog_releases_empty')) + '</p>') +
    '<h4>' + esc(t('ai_fortenlog_issues')) + ' ' + UI.count((flIssPage && flIssPage.total) || 0) + '</h4>' +
    (flIssRows ? '<div class="table-wrap"><table class="sec-table ai-fortenlog-table"><tr><th class="col-nowrap">' + esc(t('ai_fortenlog_id')) + '</th><th>' + esc(t('ai_kn_title')) + '</th><th class="col-nowrap">' + esc(t('ai_fortenlog_status')) + '</th><th class="col-nowrap">' + esc(t('ai_fortenlog_count')) + '</th><th class="col-nowrap">' + esc(t('ai_fortenlog_users')) + '</th><th class="col-nowrap">' + esc(t('ai_fortenlog_last_seen')) + '</th><th></th></tr>' + flIssRows + '</table></div>' + flPager('issues', flIssPage) : '<p class="muted small">' + esc(t('ai_fortenlog_issues_empty')) + '</p>') +
    flDetailHTML + '</div>';

  const usage = st.usage || {};
  const usageHTML = '<h4>' + esc(t('ai_usage_title')) + '</h4><div class="sec-cards">' +
    card(t('ai_usage_calls'), usage.calls || 0) + card(t('ai_usage_tokens_in'), usage.tokens_in || 0) +
    card(t('ai_usage_tokens_out'), usage.tokens_out || 0) + card(t('ai_usage_cached'), usage.cached_tokens || 0) + '</div>';
  const svcStat = (label, value, tone) => '<div class="ai-stat' + (tone ? ' ai-stat--' + tone : '') + '"><div class="label">' + esc(label) + '</div><div class="value">' + esc(value) + '</div></div>';
  const servicesHTML = (function () {
    const allSvcs = Array.isArray(st.services) ? st.services : [];
    const hasChain = allSvcs.some((s) => s.role === 'chain');
    const raw = hasChain ? allSvcs.filter((s) => s.role !== 'fallback') : allSvcs;
    const rank = (s) => s.role === 'primary' ? 0 : (s.role === 'chain' ? 1 : 2);
    const svcs = raw.slice().sort((a, b) => rank(a) - rank(b) || (a.chain_index || 0) - (b.chain_index || 0));
    const u = st.usage || {};
    const m = u.month || {};
    let h = '<div class="sec-block ai-providers-block">' +
      '<div class="row spread wrap"><div><h3>' + esc(t('ai_services_title')) + ' ' + UI.count(svcs.length) + '</h3>' +
      '<p class="muted small">' + esc(t('ai_services_hint')) + '</p></div>' +
      '<button type="button" class="secondary small" data-action="ai-tab" data-tab="providers">' + esc(t('ai_providers_edit')) + '</button></div>';
    if (!svcs.length) {
      h += '<div class="ai-provider-empty"><p class="muted">' + esc(t('ai_service_none')) + '</p>' +
        '<button type="button" class="secondary" data-action="ai-tab" data-tab="providers">+ ' + esc(t('ai_chain_add')) + '</button></div>';
    } else {
      h += '<div class="ai-provider-list">';
      svcs.forEach((svc, order) => {
        const isFb = svc.role === 'fallback';
        const isChain = svc.role === 'chain';
        const roleBadge = isFb ? '<span class="badge warn">' + esc(t('ai_service_fallback')) + '</span>'
          : (isChain ? '<span class="badge warn">' + esc(t('ai_chain_role_chain')) + (svc.chain_index ? ' #' + esc(svc.chain_index) : '') + '</span>'
            : '<span class="badge ok">' + esc(t('ai_chain_role_primary')) + '</span>');
        const statsBody = '<div class="ai-stat-grid">' +
          svcStat(t('ai_service_calls'), fmtNum(svc.calls)) +
          svcStat(t('ai_service_errors'), fmtNum(svc.errors)) +
          svcStat(t('ai_usage_tokens_in'), fmtNum(svc.tokens_in)) +
          svcStat(t('ai_usage_tokens_out'), fmtNum(svc.tokens_out)) +
          svcStat(t('ai_usage_cached'), fmtNum(svc.cached_tokens)) +
          svcStat(t('ai_usage_cache_pct'), (svc.cache_hit_pct || 0) + '%') +
          svcStat(t('ai_usage_total_tokens'), fmtNum(svc.total_tokens)) +
          svcStat(t('ai_service_last_used'), svc.last_used_at ? fmtTime(svc.last_used_at) : '—') +
          '</div>';
        h += '<div class="ai-provider-card ' + (order === 0 ? 'is-primary' : 'is-fallback') + '">' +
          '<div class="ai-provider-head">' +
            '<div class="row wrap ai-provider-title">' +
              '<span class="ai-provider-order">' + esc(order + 1) + '</span>' +
              roleBadge +
              '<b>' + esc(svc.provider || '—') + '</b>' +
              (svc.model ? '<span class="mono small">' + esc(svc.model) + '</span>' : '') +
            '</div>' +
            '<div class="row wrap ai-provider-actions">' +
              '<span class="badge ' + (svc.configured ? 'ok' : 'warn') + '">' + esc(svc.configured ? t('ai_service_configured') : t('ai_service_not_configured')) + '</span>' +
              '<span class="badge ' + (svc.active ? 'ok' : 'warn') + '">' + esc(svc.active ? t('ai_service_active') : t('ai_service_inactive')) + '</span>' +
              '<span class="badge ' + (svc.has_api_key ? 'ok' : 'danger') + '">' + esc(svc.has_api_key ? t('ai_service_key_saved') : t('ai_service_key_missing')) + '</span>' +
              (svc.fallback_used ? '<span class="badge warn">' + esc(t('ai_service_fallback_used')) + '</span>' : '') +
              '<button type="button" class="secondary small" data-action="ai-tab" data-tab="providers">' + esc(t('ai_service_edit')) + '</button>' +
            '</div>' +
          '</div>' +
          '<div class="muted small">' + (svc.base_url ? esc(t('ai_service_base_url')) + ': <span class="mono">' + esc(svc.base_url) + '</span> · ' : '') +
          esc(t('ai_service_format')) + ': ' + esc(svc.format || 'auto') + '</div>' +
          (svc.last_error ? '<div class="notice warn">' + esc(t('ai_service_last_error')) + ': ' + esc(svc.last_error) + '</div>' : '') +
          '<details class="ai-section" data-fold-key="' + esc('service:' + (svc.role || '') + ':' + (svc.provider || '') + ':' + (svc.model || '') + ':' + (svc.chain_index || 0)) + '"><summary><h3>' + esc(t('ai_service_stats')) + '</h3>' +
          '<span class="muted small">' + esc(t('ai_service_calls')) + ': ' + esc(fmtNum(svc.calls)) +
          ' · ' + esc(t('ai_service_errors')) + ': ' + esc(fmtNum(svc.errors)) +
          ' · ' + esc(t('ai_usage_total_tokens')) + ': ' + esc(fmtNum(svc.total_tokens)) + '</span></summary>' +
          '<div class="ai-section-body">' + statsBody + '</div></details>' +
          '</div>';
      });
      h += '</div>';
    }
    const usageMeta = esc(t('ai_usage_total_tokens')) + ': <b>' + esc(fmtNum(m.total_tokens)) + '</b> · ' +
      esc(t('ai_service_calls')) + ': <b>' + esc(fmtNum(m.calls)) + '</b>' +
      (m.month ? ' · ' + esc(m.month) : '');
    let usageBody = '<h4>' + esc(t('ai_usage_month_title')) + (m.month ? ' <span class="badge">' + esc(m.month) + '</span>' : '') + '</h4>' +
      '<div class="ai-stat-grid">' +
      svcStat(t('ai_service_calls'), fmtNum(m.calls)) +
      svcStat(t('ai_usage_errors'), fmtNum(m.errors)) +
      svcStat(t('ai_usage_tokens_in'), fmtNum(m.tokens_in)) +
      svcStat(t('ai_usage_tokens_out'), fmtNum(m.tokens_out)) +
      svcStat(t('ai_usage_cached'), fmtNum(m.cached_tokens)) +
      svcStat(t('ai_usage_total_tokens'), fmtNum(m.total_tokens)) +
      svcStat(t('ai_usage_cache_pct'), (m.cache_hit_pct || 0) + '%') +
      svcStat(t('ai_usage_avg_ms'), fmtNum(m.avg_latency_ms)) +
      '</div>' +
      '<p class="muted small">' + esc(t('ai_usage_all_time')) + ': ' +
      esc(t('ai_service_calls')) + ' ' + esc(fmtNum(u.calls)) + ' · ' +
      esc(t('ai_usage_total_tokens')) + ' ' + esc(fmtNum(u.total_tokens)) + ' · ' +
      esc(t('ai_usage_cache_pct')) + ' ' + esc((u.cache_hit_pct || 0) + '%') + ' · ' +
      esc(t('ai_usage_errors')) + ' ' + esc(fmtNum(u.errors)) + ' · ' +
      esc(t('ai_usage_avg_latency')) + ' ' + esc(fmtNum(u.avg_latency_ms)) + ' ms</p>';
    const models = Array.isArray(u.by_model) ? u.by_model : [];
    if (models.length) {
      const rows = models.map(r => '<tr><td class="small">' +
        '<div class="mono">' + esc(r.model || '—') + '</div>' +
        (r.provider ? '<div class="muted">' + esc(r.provider) + '</div>' : '') + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.calls)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.errors)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.tokens_in)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.tokens_out)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.cached_tokens)) + '</td>' +
        '<td class="col-nowrap num">' + esc((r.cache_hit_pct || 0) + '%') + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.avg_latency_ms)) + '</td>' +
        '<td class="col-nowrap">' + esc(r.last_ts ? fmtTime(r.last_ts) : '—') + '</td>' +
        '<td class="small ai-last-error-cell">' + (r.last_error ?
          '<details class="ai-last-error"><summary title="' + esc(r.last_error) + '">' + esc(r.last_error) + '</summary><div>' + esc(r.last_error) + '</div></details>' :
          '<span class="muted">—</span>') + '</td></tr>').join('');
      usageBody += '<h4>' + esc(t('ai_usage_by_model')) + '</h4><div class="table-wrap"><table class="sec-table"><tr>' +
        '<th>' + esc(t('ai_provider')) + ' / ' + esc(t('ai_model')) + '</th><th>' + esc(t('ai_service_calls')) + '</th><th>' + esc(t('ai_service_errors')) + '</th>' +
        '<th>' + esc(t('ai_usage_tokens_in')) + '</th><th>' + esc(t('ai_usage_tokens_out')) + '</th><th>' + esc(t('ai_usage_cached')) + '</th>' +
        '<th>' + esc(t('ai_usage_cache_pct')) + '</th><th>' + esc(t('ai_usage_avg_ms')) + '</th><th>' + esc(t('ai_service_last_used')) + '</th>' +
        '<th>' + esc(t('ai_service_last_error')) + '</th></tr>' + rows + '</table></div>';
    }
    const kinds = Array.isArray(u.by_kind) ? u.by_kind : [];
    if (kinds.length) {
      const rows = kinds.map(k => '<tr><td class="col-nowrap">' + esc(k.kind || '—') + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(k.calls)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(k.tokens_in)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(k.tokens_out)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(k.cached_tokens)) + '</td>' +
        '<td class="col-nowrap num">' + esc(Math.round((k.latency_ms || 0) / (k.calls || 1))) + '</td></tr>').join('');
      usageBody += '<h4>' + esc(t('ai_usage_by_kind')) + '</h4><div class="table-wrap"><table class="sec-table"><tr>' +
        '<th>' + esc(t('ai_event_kind')) + '</th><th>' + esc(t('ai_service_calls')) + '</th><th>' + esc(t('ai_usage_tokens_in')) + '</th>' +
        '<th>' + esc(t('ai_usage_tokens_out')) + '</th><th>' + esc(t('ai_usage_cached')) + '</th><th>' + esc(t('ai_usage_avg_ms')) + '</th></tr>' + rows + '</table></div>';
    }
    const recent = Array.isArray(u.recent) ? u.recent.slice(0, 10) : [];
    if (recent.length) {
      const rows = recent.map(r => '<tr><td class="col-nowrap">' + esc(fmtTime(r.ts)) + '</td><td class="col-nowrap">' + esc(r.kind || '') + '</td>' +
        '<td class="mono small">' + esc(r.model || '') + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.tokens_in)) + '</td><td class="col-nowrap num">' + esc(fmtNum(r.tokens_out)) + '</td>' +
        '<td class="col-nowrap num">' + esc(fmtNum(r.cached_tokens)) + '</td><td class="col-nowrap num">' + esc(fmtNum(r.latency_ms)) + '</td></tr>').join('');
      usageBody += '<h4>' + esc(t('ai_usage_recent')) + '</h4><div class="table-wrap"><table class="sec-table"><tr>' +
        '<th>' + esc(t('ai_event_time')) + '</th><th>' + esc(t('ai_event_kind')) + '</th><th>' + esc(t('ai_model')) + '</th>' +
        '<th>' + esc(t('ai_usage_tokens_in')) + '</th><th>' + esc(t('ai_usage_tokens_out')) + '</th><th>' + esc(t('ai_usage_cached')) + '</th>' +
        '<th>' + esc(t('ai_usage_avg_ms')) + '</th></tr>' + rows + '</table></div>';
    }
    if (!u.calls) usageBody += '<p class="muted">' + esc(t('ai_usage_empty')) + '</p>';
    h += '<details class="ai-section" data-fold-key="usage"><summary><h3>' + esc(t('ai_usage_title')) + '</h3>' +
      '<span class="muted small">' + usageMeta + '</span></summary>' +
      '<div class="ai-section-body">' + usageBody + '</div></details>';
    h += '</div>';
    return h;
  })();
  const setupHTML = '<h4>' + esc(t('ai_summary_setup')) + '</h4><div class="sec-cards">' +
    card(t('ai_stat_settings'), st.chat_settings || 0) + card(t('ai_stat_memories'), st.memories || 0) +
    card(t('ai_stat_repos'), st.repos || 0) + card(t('ai_stat_docs'), st.knowledge_docs || 0) +
    card(t('ai_stat_sites'), st.sites || 0) + card(t('ai_stat_site_pages'), st.site_pages || 0) + card(t('ai_stat_site_images'), st.site_images || 0) +
    card(t('ai_stat_kn_items'), st.knowledge_items || 0) + card(t('ai_stat_profiles'), st.style_profiles || 0) + '</div>';

  // ---------- Overview (calm dashboard) ----------
  const ovi = overview ? overview.indicators : null;
  const periodCards = (p, title, tone) => {
    if (!p) return '';
    const metric = (label, value, kind) => {
      const n = Number(value) || 0;
      const metricTone = kind === 'errors' ? (n ? 'danger' : 'neutral') :
        kind === 'pending' ? (n ? 'warn' : 'neutral') :
        kind === 'autosent' ? 'ok' :
        (kind === 'requests' || kind === 'replies') ? 'accent' : 'neutral';
      return svcStat(label, fmtNum(n), metricTone);
    };
    return '<div class="sec-card ai-period-card ai-tone-' + tone + '"><h4><span class="ai-period-dot" aria-hidden="true"></span>' + esc(title) + '</h4><div class="ai-stat-grid">' +
      metric(t('ai_period_requests'), p.requests, 'requests') +
      metric(t('ai_period_replies'), p.replies, 'replies') +
      metric(t('ai_period_autosent'), p.autosent, 'autosent') +
      metric(t('ai_period_pending'), p.pending, 'pending') +
      metric(t('ai_period_errors'), p.errors, 'errors') +
      metric(t('ai_period_drafts'), p.drafts, 'drafts') + '</div></div>';
  };
  const projectStat = (label, value) => '<div class="ai-proj-stat"><div class="muted small">' + esc(label) + '</div><b>' + esc(fmtNum(value)) + '</b></div>';
  const projectCard = (p) => {
    const chats = p.chats || [];
    const plats = new Set(chats.map(c => {
      const a = accounts.find(x => x.id === c.account_id);
      return (a && a.messenger) || c.account_id || 'chat';
    }));
    const hosts = (p.sites || []).map(s => { try { return new URL(s.url).host; } catch (e) { return s.url; } });
    const repos = (p.repos || []).map(r => r.repo);
    const id = esc(p.id);
    return '<div class="ai-proj-card" data-action="ai-project-open" data-id="' + id + '">' +
      '<div class="ai-proj-card-head">' +
        '<div class="ai-proj-title"><b>' + esc(p.name || p.id) + '</b>' +
        (p.sentry_enabled ? ' ' + UI.tag(t('ai_proj_sentry_status'), 'accent') : '') +
        (p.fortenlog_enabled ? ' ' + UI.tag(t('ai_proj_fortenlog_status'), 'accent') : '') +
        (p.auto_link ? ' ' + UI.tag(t('ai_shared_auto_on')) : '') +
        '</div>' +
        '<span class="ui-meta col-nowrap">' + esc(fmtTime(p.last_activity || p.updated_at)) + '</span>' +
      '</div>' +
      (p.description ? '<p class="muted small ai-proj-desc">' + esc(p.description) + '</p>' : '') +
      '<div class="row wrap small ai-proj-tags">' +
        Array.from(plats).map(x => UI.tag(x, 'accent')).join('') +
        hosts.slice(0, 4).map(h => UI.tag(h)).join('') +
        repos.slice(0, 2).map(r => UI.tag(r)).join('') +
      '</div>' +
      '<div class="ai-proj-stats">' +
        projectStat(t('ai_proj_chats_count'), chats.length) +
        projectStat(t('ai_proj_kn'), p.knowledge_count || 0) +
        projectStat(t('ai_proj_mem'), p.memory_files_count || 0) +
        projectStat(t('ai_proj_tests'), p.test_sessions_count || 0) +
      '</div>' +
      '<div class="row wrap ai-proj-actions">' +
        '<button type="button" class="small" data-action="ai-project-open" data-id="' + id + '">' + esc(t('ai_proj_open')) + '</button>' +
        '<button type="button" class="secondary small" data-action="ai-project-test" data-id="' + id + '">' + esc(t('ai_proj_testchat')) + '</button>' +
      '</div></div>';
  };
  const overviewHTML = '<div class="sec-block ai-overview"><h3>' + esc(t('ai_overview_title')) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_overview_hint')) + '</p>' +
    '<div class="ai-period-grid">' + periodCards(overview && overview.yesterday, t('ai_overview_yesterday'), 'accent') + periodCards(overview && overview.month, t('ai_overview_month'), 'ok') + '</div>' +
    (ovi ? '<h4>' + esc(t('ai_overview_indicators')) + '</h4><div class="ai-stat-grid ai-overview-stats">' +
      svcStat(t('ai_overview_projects'), fmtNum(ovi.projects || 0), 'accent') + svcStat(t('ai_overview_chats'), fmtNum(ovi.chats || 0), 'ok') +
      svcStat(t('ai_stat_kn_items'), fmtNum(ovi.knowledge_items || 0), 'ok') + svcStat(t('ai_stat_docs'), fmtNum(ovi.repo_docs || 0), 'accent') +
      svcStat(t('ai_mf_title_sec'), fmtNum(ovi.memory_files || 0), 'accent') + svcStat(t('ai_stat_sites'), fmtNum(ovi.sites || 0), 'accent') +
      svcStat(t('ai_stat_site_pages'), fmtNum(ovi.site_pages || 0), 'ok') + svcStat(t('ai_stat_profiles'), fmtNum(ovi.profiles || 0)) + '</div>' : '') +
    '<h4>' + esc(t('ai_overview_projects')) + ' ' + UI.count(projects.length) + '</h4>' +
    (projects.length ? '<div class="ai-proj-grid">' + projects.slice(0, 8).map(projectCard).join('') + '</div>' : '<p class="muted">' + esc(t('ai_overview_no_projects')) + '</p>') +
    '<details class="sec-block sec-fold ai-overview-more"><summary>' + esc(t('ai_overview_advanced')) + '</summary>' +
    servicesHTML + analyticsHTML + setupHTML +
    '<div class="sec-guide"><h3>' + esc(t('ai_guide_title')) + '</h3><ol><li>' + esc(t('ai_guide_1')) + '</li><li>' + esc(t('ai_guide_2')) + '</li><li>' + esc(t('ai_guide_3')) + '</li><li>' + esc(t('ai_guide_4')) + '</li></ol><p class="muted small">' + esc(t('ai_guide_owner_hint')) + '</p></div>' +
    '</details></div>';

  // ---------- Projects ----------
  const projectsListHTML = '<div class="sec-block"><h3>' + esc(t('ai_proj_title')) + ' ' + UI.count(projects.length) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_proj_hint')) + '</p>' +
    '<details class="sec-fold"' + (projects.length ? '' : ' open') + '><summary>' + esc(t('ai_proj_new')) + '</summary>' +
    '<form data-form="ai-project-add" class="sec-form"><div class="row wrap">' +
    '<div class="field"><label>' + esc(t('ai_proj_name')) + '</label><input name="name" required autocomplete="off" placeholder="' + esc(t('ai_proj_name_ph')) + '"></div>' +
    '<div class="field grow"><label>' + esc(t('ai_proj_desc')) + '</label><input name="description" autocomplete="off" placeholder="' + esc(t('ai_proj_desc_ph')) + '"></div></div>' +
    '<button type="submit">' + esc(t('ai_proj_add')) + '</button></form></details>' +
    (projects.length ? '<div class="ai-proj-grid">' + projects.map(projectCard).join('') + '</div>' : '<p class="muted">' + esc(t('ai_proj_empty')) + '</p>') + '</div>';

  let projectDetailHTML = '';
  if (openProject) {
    const pChats = openProject.chats || [];
    const pSites = openProject.sites || [];
    const pRepos = openProject.repos || [];
    const pKeys = new Set(pChats.map(c => c.account_id + '|' + c.chat_id));
    const pAccs = new Set(pChats.map(c => c.account_id));
    const pKn = (S.data.aiKnowledge || []).filter(it => (it.chat_id && pKeys.has(it.account_id + '|' + it.chat_id)) || (!it.chat_id && pAccs.has(it.account_id)));
    const pMem = (S.data.aiMemoryFiles || []).filter(f => f.group_id === openProject.id);
    const pTagChats = pChats.map(c => '<div class="ai-link-row"><div><b>' + esc(c.title || c.chat_id) + '</b> <span class="muted small mono">' + esc(c.account_id) + ' · ' + esc(c.chat_id) + '</span>' +
      (c.source && c.source !== 'manual' ? ' <span class="badge warn">' + esc(c.source === 'auto_tag' ? t('ai_shared_source_auto') : c.source) + '</span>' : '') + '</div>' +
      '<button type="button" class="secondary small" data-action="ai-shared-unlink" data-account="' + esc(c.account_id) + '" data-chat="' + esc(c.chat_id) + '">' + esc(t('ai_shared_unlink')) + '</button></div>').join('');
    const linkable = allChats.filter(c => !pKeys.has(c.account_id + '|' + c.chat_id)).map(c => '<option value="' + esc(c.account_id + '|' + c.chat_id) + '" data-title="' + esc(c.title || c.chat_id) + '">' + esc((accName[c.account_id] || c.account_id) + ' · ' + (c.title || c.chat_id)) + '</option>').join('');
    const chatSection = '<div class="sec-block"><h3>' + esc(t('ai_proj_chats')) + ' ' + UI.count(pChats.length) + '</h3>' +
      (pTagChats || '<p class="muted">' + esc(t('ai_proj_no_chats')) + '</p>') +
      '<form data-form="ai-shared-link" class="sec-form"><input type="hidden" name="group_id" value="' + esc(openProject.id) + '">' +
      (linkable ? '<div class="field"><label>' + esc(t('ai_proj_link_chat')) + '</label><select name="chat_pick"><option value="">' + esc(t('ai_shared_pick_manual')) + '</option>' + linkable + '</select></div>' : '') +
      '<details class="sec-fold"><summary>' + esc(t('ai_shared_manual_link')) + '</summary><div class="row wrap">' +
      '<div class="field"><label>' + esc(t('ai_shared_account')) + '</label><select name="account_id">' + accOptions('') + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_shared_chat_id')) + '</label><input name="chat_id" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_shared_chat_title')) + '</label><input name="title" autocomplete="off"></div></div></details>' +
      '<button type="submit">' + esc(t('ai_shared_link')) + '</button></form></div>';
    const siteRows = pSites.map(s => '<div class="ai-link-row"><div><b>' + esc(s.url) + '</b>' +
      (s.enabled === false ? ' <span class="badge">' + esc(t('ai_site_disabled')) + '</span>' : '') +
      '<div class="muted small">' + esc(t('ai_site_pages')) + ': ' + esc(fmtNum(s.pages_count || 0)) +
      (s.images_count ? ' · ' + esc(t('ai_site_images')) + ': ' + esc(fmtNum(s.images_count)) : '') +
      (s.last_sync_at ? ' · ' + esc(t('ai_site_last_sync')) + ': ' + esc(fmtTime(s.last_sync_at)) : '') + '</div>' +
      (s.last_error ? '<div class="sec-error">' + esc(s.last_error) + '</div>' : '') + '</div>' +
      '<div class="row ai-row-nowrap"><button type="button" class="secondary small" data-action="ai-site-sync" data-id="' + esc(s.id) + '">' + esc(t('ai_site_sync')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-site-delete" data-id="' + esc(s.id) + '">' + esc(t('delete')) + '</button></div></div>').join('');
    const repoRows = pRepos.map(r => '<div class="ai-link-row"><div><b>' + esc(r.repo) + '</b>' +
      (r.enabled === false ? ' <span class="badge">' + esc(t('ai_proj_disabled')) + '</span>' : '') +
      '<div class="muted small">' + esc(t('ai_repo_docs')) + ': ' + esc(fmtNum(r.docs_count || 0)) +
      (r.branch ? ' · ' + esc(r.branch) : '') +
      (r.last_sync_at ? ' · ' + esc(t('ai_repo_last_sync')) + ': ' + esc(fmtTime(r.last_sync_at)) : '') + '</div>' +
      (r.last_error ? '<div class="sec-error">' + esc(r.last_error) + '</div>' : '') + '</div>' +
      '<div class="row ai-row-nowrap"><button type="button" class="secondary small" data-action="ai-repo-sync" data-id="' + esc(r.id) + '">' + esc(t('ai_repo_sync')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-repo-delete" data-id="' + esc(r.id) + '">' + esc(t('delete')) + '</button></div></div>').join('');
    const sourcesSection = '<div class="sec-block"><h3>' + esc(t('ai_proj_sources')) + '</h3>' +
      '<h4>' + esc(t('ai_proj_sites')) + ' ' + UI.count(pSites.length) + '</h4>' + (siteRows || '<p class="muted">' + esc(t('ai_site_empty')) + '</p>') +
      '<form data-form="ai-site-add" class="sec-form"><input type="hidden" name="group_id" value="' + esc(openProject.id) + '">' +
      '<div class="row form-row"><div class="field grow"><label>' + esc(t('ai_site')) + '</label><input name="url" required autocomplete="off" placeholder="https://example.com/"></div>' +
      '<button type="submit">' + esc(t('ai_proj_add_source')) + '</button></div><label class="check-inline"><input type="checkbox" name="enabled" checked><span>' + esc(t('enabled')) + '</span></label></form>' +
      '<h4>' + esc(t('ai_proj_repos')) + ' ' + UI.count(pRepos.length) + '</h4>' + (repoRows || '<p class="muted">' + esc(t('ai_repo_empty')) + '</p>') +
      '<form data-form="ai-repo-add" class="sec-form"><input type="hidden" name="group_id" value="' + esc(openProject.id) + '">' +
      '<div class="row form-row"><div class="field"><label>' + esc(t('ai_repo')) + '</label><input name="repo" required autocomplete="off" placeholder="owner/name"></div>' +
      '<div class="field"><label>' + esc(t('ai_repo_branch')) + '</label><input name="branch" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_repo_token')) + '</label><input name="token" type="password" autocomplete="off" placeholder="' + esc(t('ai_repo_token_placeholder')) + '"></div>' +
      '<button type="submit">' + esc(t('ai_proj_add_repo')) + '</button></div><label class="check-inline"><input type="checkbox" name="enabled" checked><span>' + esc(t('enabled')) + '</span></label></form></div>';
    const pChatTitle = (accountID, chatID) => {
      const c = pChats.find(x => x.account_id === accountID && x.chat_id === chatID);
      return (c && (c.title || c.chat_id)) || chatID;
    };
    const knScopeBadgeP = (it) => (it.scope === 'global' || !it.chat_id)
      ? '<span class="badge">' + esc(t('ai_kn_global')) + '</span>'
      : '<span class="badge warn">' + esc(t('ai_kn_chat')) + ': ' + esc(pChatTitle(it.account_id, it.chat_id)) + '</span>';
    const knKindLabel = (kind) => {
      const key = 'ai_kind_' + (kind || 'fact');
      const label = t(key);
      return label === key ? (kind || 'fact') : label;
    };
    const pKnSorted = pKn.slice().sort((a, b) => (Number(b.updated_at || b.created_at) || 0) - (Number(a.updated_at || a.created_at) || 0));
    const pKnPg = pageSlice('aiProjKn', pKnSorted);
    const knItemHTML = (it) => {
      const content = String(it.content || '');
      const body = content.length > 180
        ? '<details class="ai-kn-details"><summary><span class="ai-kn-preview">' + esc(clip(content, 120)) + '</span></summary><div class="ai-kn-full">' + esc(content) + '</div></details>'
        : '<div class="ai-kn-full">' + esc(content) + '</div>';
      return '<div class="ai-kn-item">' +
        '<div class="ai-kn-head">' +
          '<div class="row wrap ai-kn-title">' +
            (it.title ? '<b>' + esc(it.title) + '</b>' : '') +
            knScopeBadgeP(it) +
            '<span class="badge">' + esc(knKindLabel(it.kind)) + '</span>' +
            (it.active ? '' : '<span class="badge">' + esc(t('ai_proj_disabled')) + '</span>') +
          '</div>' +
          '<div class="row wrap ai-kn-tools">' +
            '<label class="check-inline"><input type="checkbox" data-action="ai-knowledge-toggle" data-id="' + esc(it.id) + '"' + (it.active ? ' checked' : '') + '><span>' + esc(t('ai_kn_active')) + '</span></label>' +
            '<button type="button" class="secondary small" data-action="ai-knowledge-delete" data-id="' + esc(it.id) + '">' + esc(t('delete')) + '</button>' +
          '</div>' +
        '</div>' + body +
        '<div class="muted small ai-kn-meta">' + esc(t('ai_kn_source')) + ': ' + esc(it.source || '—') +
          (it.tokens ? ' · ' + esc(t('ai_kn_tokens')) + ': ' + esc(it.tokens) : '') +
          ' · ' + esc(fmtTime(it.updated_at || it.created_at)) + '</div>' +
        '</div>';
    };
    const knRowsP = pKnPg.items.map(knItemHTML).join('');
    const knTargetOpts = pChats.map(c => '<option value="' + esc(c.account_id + '|' + c.chat_id) + '">' + esc((c.title || c.chat_id) + ' · ' + (accName[c.account_id] || c.account_id)) + '</option>').join('');
    const knSection = '<div class="sec-block"><h3>' + esc(t('ai_proj_knowledge')) + ' ' + UI.count(pKn.length) + '</h3>' +
      '<p class="muted small">' + esc(t('ai_proj_kn_hint')) + '</p>' +
      (knRowsP ? '<div class="ai-kn-list">' + knRowsP + '</div>' + pagerHTML('aiProjKn', pKnPg) : '<p class="muted">' + esc(t('ai_proj_kn_none')) + '</p>') +
      (pChats.length ? '<details class="sec-fold"' + (pKn.length ? '' : ' open') + '><summary>' + esc(t('ai_proj_kn_add')) + '</summary>' +
        '<form data-form="ai-knowledge-add" class="sec-form">' +
        '<input type="hidden" name="scope" value="chat">' +
        '<div class="row wrap"><div class="field"><label>' + esc(t('ai_kn_chat')) + '</label><select name="chat_target">' + knTargetOpts + '</select></div>' +
        '<div class="field"><label>' + esc(t('ai_kn_kind')) + '</label><select name="kind">' + knKindOpts + '</select></div>' +
        '<div class="field grow"><label>' + esc(t('ai_kn_title_field')) + '</label><input name="title" autocomplete="off"></div></div>' +
        '<div class="field"><label>' + esc(t('ai_kn_content')) + '</label><textarea name="content" rows="4" required></textarea></div>' +
        '<button type="submit">' + esc(t('ai_proj_kn_add')) + '</button></form></details>' : '') + '</div>';
    const memSortedP = pMem.slice().sort((a, b) => (Number(b.updated_at || b.created_at) || 0) - (Number(a.updated_at || a.created_at) || 0));
    const memPgP = pageSlice('aiProjMem', memSortedP);
    const memItemHTML = (f) => {
      const content = String(f.content || '');
      const body = content.length > 180
        ? '<details class="ai-kn-details"><summary><span class="ai-kn-preview">' + esc(clip(content, 120)) + '</span></summary><div class="ai-kn-full">' + esc(content) + '</div></details>'
        : '<div class="ai-kn-full">' + esc(content) + '</div>';
      return '<div class="ai-kn-item">' +
        '<div class="ai-kn-head">' +
          '<div class="row wrap ai-kn-title"><b>' + esc(f.title || f.id) + '</b>' +
            (f.source === 'builtin' ? ' <span class="badge">' + esc(t('ai_mf_builtin')) + '</span>' : '') +
            (f.active ? '' : ' <span class="badge">' + esc(t('ai_proj_disabled')) + '</span>') +
          '</div>' +
          '<div class="row wrap ai-kn-tools">' +
            '<label class="check-inline"><input type="checkbox" data-action="ai-memory-file-toggle" data-id="' + esc(f.id) + '"' + (f.active ? ' checked' : '') + '><span>' + esc(t('ai_mf_active')) + '</span></label>' +
            '<button type="button" class="secondary small" data-action="ai-memory-file-delete" data-id="' + esc(f.id) + '">' + esc(t('delete')) + '</button>' +
          '</div>' +
        '</div>' + body +
        '<div class="muted small ai-kn-meta">' + esc(t('ai_mf_updated')) + ': ' + esc(fmtTime(f.updated_at || f.created_at)) + '</div>' +
        '</div>';
    };
    const memRowsP = memPgP.items.map(memItemHTML).join('');
    const pAccOpts = Array.from(pAccs).map(aid => '<option value="' + esc(aid) + '">' + esc(accName[aid] || aid) + '</option>').join('');
    const pProfiles = profiles.filter(pr => pAccs.has(pr.account_id) && (!pr.chat_id || pKeys.has(pr.account_id + '|' + pr.chat_id)));
    const pProfCards = pProfiles.map(pr => '<div class="sec-card ai-draft"><div class="row spread wrap"><b>' + esc(pr.chat_id ? pChatTitle(pr.account_id, pr.chat_id) : t('ai_profile_scope_all')) + '</b>' +
      '<span class="muted small col-nowrap">' + esc(accName[pr.account_id] || pr.account_id) + ' · ' + esc(fmtTime(pr.updated_at)) + '</span></div>' +
      (pr.summary ? '<div class="ai-quote">' + esc(pr.summary) + '</div>' : '') + '</div>').join('');
    const memSection = '<div class="sec-block"><h3>' + esc(t('ai_proj_memory')) + ' ' + UI.count(pMem.length) + '</h3>' +
      '<p class="muted small">' + esc(t('ai_proj_mem_hint')) + '</p>' +
      (memRowsP ? '<div class="ai-kn-list">' + memRowsP + '</div>' + pagerHTML('aiProjMem', memPgP) : '<p class="muted">' + esc(t('ai_mf_empty')) + '</p>') +
      '<details class="sec-fold"><summary>' + esc(t('ai_mf_add')) + '</summary><form data-form="ai-memory-file-add" class="sec-form">' +
      '<input type="hidden" name="scope" value="group">' +
      '<div class="field"><label>' + esc(t('ai_mf_files')) + '</label><input class="ai-file-input" type="file" name="files" multiple accept=".txt,.md,.markdown,.json,.csv,.yml,.yaml,.log,text/plain,text/markdown,application/json"><div class="muted small">' + esc(t('ai_mf_files_hint')) + '</div></div>' +
      '<div class="row wrap"><div class="field"><label>' + esc(t('ai_mf_title')) + '</label><input name="title" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_group_sel')) + '</label><select name="group_id"><option value="' + esc(openProject.id) + '" selected>' + esc(openProject.name || openProject.id) + '</option></select></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_account')) + '</label><select name="account_id"><option value="" selected>—</option>' + pAccOpts + '</select></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_chat_id')) + '</label><input name="chat_id" autocomplete="off"></div></div>' +
      '<div class="field"><label>' + esc(t('ai_mf_content')) + '</label><textarea name="content" rows="8"></textarea></div>' +
      '<button type="submit">' + esc(t('ai_mf_files_add')) + '</button></form></details>' +
      (pProfCards ? '<h4>' + esc(t('ai_profile_title')) + ' ' + UI.count(pProfiles.length) + '</h4><div class="ai-list">' + pProfCards + '</div>' : '') + '</div>';
    const pFileRows = pMem.slice().sort((a, b) => (Number(b.updated_at || b.created_at) || 0) - (Number(a.updated_at || a.created_at) || 0)).map(f =>
      '<div class="ai-file-row"><div class="ai-file-meta"><b>' + esc(f.title || f.id) + '</b>' +
      (f.active ? '' : ' <span class="badge">' + esc(t('ai_proj_disabled')) + '</span>') +
      '<span class="muted small">' + esc(fmtTime(f.updated_at || f.created_at)) + '</span></div>' +
      '<div class="row ai-row-nowrap"><label class="check-inline"><input type="checkbox" data-action="ai-memory-file-toggle" data-id="' + esc(f.id) + '"' + (f.active ? ' checked' : '') + '><span>' + esc(t('ai_mf_active')) + '</span></label>' +
      '<button type="button" class="secondary small" data-action="ai-memory-file-delete" data-id="' + esc(f.id) + '">' + esc(t('delete')) + '</button></div></div>').join('');
    const settingsFiles = '<div class="ai-file-manager"><div class="row spread wrap"><h4>' + esc(t('ai_proj_files')) + ' ' + UI.count(pMem.length) + '</h4>' +
      '<button type="button" class="secondary small" data-action="ai-project-tab" data-tab="memory">' + esc(t('ai_proj_files_open')) + '</button></div>' +
      '<p class="muted small">' + esc(t('ai_proj_files_hint')) + '</p>' +
      '<form data-form="ai-memory-file-add" class="sec-form">' +
      '<input type="hidden" name="scope" value="group"><input type="hidden" name="group_id" value="' + esc(openProject.id) + '">' +
      '<input type="hidden" name="account_id" value=""><input type="hidden" name="chat_id" value="">' +
      '<div class="field"><label>' + esc(t('ai_mf_files')) + '</label><input class="ai-file-input" type="file" name="files" multiple accept=".txt,.md,.markdown,.json,.csv,.yml,.yaml,.log,text/plain,text/markdown,application/json"><div class="muted small">' + esc(t('ai_mf_files_hint')) + '</div></div>' +
      '<button type="submit">' + esc(t('ai_mf_files_add')) + '</button></form>' +
      (pFileRows ? '<div class="ai-file-list">' + pFileRows + '</div>' : '<p class="muted small">' + esc(t('ai_proj_files_none')) + '</p>') + '</div>';
    const settingsSection = '<div class="sec-block"><h3>' + esc(t('ai_proj_settings')) + '</h3>' +
      '<form data-form="ai-shared-save" data-id="' + esc(openProject.id) + '" class="sec-form">' +
      '<div class="row wrap"><div class="field"><label>' + esc(t('ai_shared_name')) + '</label><input name="name" value="' + esc(openProject.name || '') + '" autocomplete="off"></div>' +
      '<div class="field grow"><label>' + esc(t('ai_proj_desc')) + '</label><input name="description" value="' + esc(openProject.description || '') + '" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_shared_tags')) + '</label><input name="tags" value="' + esc((Array.isArray(openProject.tags) ? openProject.tags : []).join(', ')) + '" autocomplete="off"></div>' +
      '<div class="field"><label>' + esc(t('ai_shared_knowledge_scope')) + '</label><select name="knowledge_scope">' + sharedScopeOpts(openProject.knowledge_scope || '') + '</select></div></div>' +
      '<div class="field"><label>' + esc(t('ai_chat_prompt')) + '</label><textarea name="system_prompt" rows="6">' + esc(openProject.system_prompt || '') + '</textarea></div>' +
      '<div class="field"><label>' + esc(t('ai_chat_rules')) + '</label><textarea name="response_rules" rows="5">' + esc(openProject.response_rules || '') + '</textarea></div>' +
      '<div class="field"><label>' + esc(t('ai_chat_context_notes')) + '</label><textarea name="context_notes" rows="5">' + esc(openProject.context_notes || '') + '</textarea></div>' +
      '<div class="row wrap"><label class="check-inline"><input type="checkbox" name="auto_link"' + (openProject.auto_link ? ' checked' : '') + '><span>' + esc(t('ai_shared_auto_link')) + '</span></label>' +
      '<label class="check-inline"><input type="checkbox" name="sentry_enabled"' + (openProject.sentry_enabled ? ' checked' : '') + '><span>' + esc(t('ai_shared_sentry')) + '</span></label>' +
      '<label class="check-inline"><input type="checkbox" name="fortenlog_enabled"' + (openProject.fortenlog_enabled ? ' checked' : '') + '><span>' + esc(t('ai_shared_fortenlog')) + '</span></label></div>' +
      '<button type="submit">' + esc(t('ai_proj_save')) + '</button></form>' +
      settingsFiles +
      '<div class="ai-danger-zone"><h4>' + esc(t('ai_proj_danger')) + '</h4><p class="muted small">' + esc(t('ai_proj_delete_hint')) + '</p>' +
      '<button type="button" class="danger small" data-action="ai-project-delete" data-id="' + esc(openProject.id) + '" data-name="' + esc(openProject.name || '') + '">' + esc(t('ai_proj_delete')) + '</button></div></div>';
    const pSitePages = pSites.reduce((n, s) => n + (Number(s.pages_count) || 0), 0);
    const pRepoDocs = pRepos.reduce((n, r) => n + (Number(r.docs_count) || 0), 0);
    const pPlats = new Set(pChats.map(c => { const a = accounts.find(x => x.id === c.account_id); return (a && a.messenger) || c.account_id || 'chat'; }));
    const pTags = Array.isArray(openProject.tags) ? openProject.tags : [];
    const pScopeKey = openProject.knowledge_scope || '';
    const pScopeT = pScopeKey ? t('ai_scope_' + pScopeKey) : '';
    const pScopeLabel = !pScopeKey ? t('ai_scope_default') : (pScopeT === 'ai_scope_' + pScopeKey ? pScopeKey : pScopeT);
    const integTags = Array.from(pPlats).map(x => UI.tag(x, 'accent'));
    integTags.push(UI.tag(t('ai_proj_sentry_status') + ': ' + (openProject.sentry_enabled ? t('ai_proj_enabled') : t('ai_proj_disabled')), openProject.sentry_enabled ? 'ok' : 'neutral'));
    integTags.push(UI.tag(t('ai_proj_fortenlog_status') + ': ' + (openProject.fortenlog_enabled ? t('ai_proj_enabled') : t('ai_proj_disabled')), openProject.fortenlog_enabled ? 'ok' : 'neutral'));
    integTags.push(UI.tag(t('ai_shared_auto_link') + ': ' + (openProject.auto_link ? t('ai_proj_enabled') : t('ai_proj_disabled')), openProject.auto_link ? 'ok' : 'neutral'));
    integTags.push(UI.tag(t('ai_proj_scope_knowledge') + ': ' + pScopeLabel));
    pTags.forEach(tag => integTags.push(UI.tag('#' + tag)));
    const pStatHTML = '<div class="ai-stat-grid ai-proj-overview-stats">' +
      svcStat(t('ai_proj_chats_count'), fmtNum(pChats.length)) +
      svcStat(t('ai_stat_sites'), fmtNum(pSites.length)) +
      svcStat(t('ai_proj_repos'), fmtNum(pRepos.length)) +
      svcStat(t('ai_proj_kn'), fmtNum(pKn.length)) +
      svcStat(t('ai_proj_mem'), fmtNum(pMem.length)) +
      svcStat(t('ai_proj_tests'), fmtNum(openProject.test_sessions_count || 0)) +
      svcStat(t('ai_proj_site_pages_total'), fmtNum(pSitePages)) +
      svcStat(t('ai_proj_repo_docs_total'), fmtNum(pRepoDocs)) +
      svcStat(t('ai_proj_profiles'), fmtNum(pProfiles.length)) + '</div>';
    const knowsItems = [
      [t('ai_proj_knowledge'), fmtNum(pKn.length), pKn.length ? 'ok' : 'neutral'],
      [t('ai_proj_memory'), fmtNum(pMem.length), pMem.length ? 'ok' : 'neutral'],
      [t('ai_proj_profiles'), fmtNum(pProfiles.length), pProfiles.length ? 'ok' : 'neutral'],
      [t('ai_stat_sites'), fmtNum(pSites.length) + (pSitePages ? ' · ' + fmtNum(pSitePages) + ' ' + t('ai_site_pages').toLowerCase() : ''), pSites.length ? 'ok' : 'neutral'],
      [t('ai_proj_repos'), fmtNum(pRepos.length) + (pRepoDocs ? ' · ' + fmtNum(pRepoDocs) + ' ' + t('ai_repo_docs').toLowerCase() : ''), pRepos.length ? 'ok' : 'neutral'],
      [t('ai_chat_prompt'), openProject.system_prompt ? t('ai_proj_enabled') : t('ai_proj_disabled'), openProject.system_prompt ? 'ok' : 'neutral'],
      [t('ai_chat_rules'), openProject.response_rules ? t('ai_proj_enabled') : t('ai_proj_disabled'), openProject.response_rules ? 'ok' : 'neutral'],
      [t('ai_chat_context_notes'), openProject.context_notes ? t('ai_proj_enabled') : t('ai_proj_disabled'), openProject.context_notes ? 'ok' : 'neutral'],
    ];
    const githubLines = pRepos.map(r => '<div class="ai-src-row"><b>' + esc(r.repo || '') + '</b>' +
      '<span class="muted small">' + esc(t('ai_repo_docs')) + ': ' + esc(fmtNum(r.docs_count || 0)) +
      (r.branch ? ' · ' + esc(r.branch) : '') +
      (r.last_sync_at ? ' · ' + esc(t('ai_repo_last_sync')) + ': ' + esc(fmtTime(r.last_sync_at)) : '') + '</span>' +
      (r.last_error ? '<div class="sec-error">' + esc(r.last_error) + '</div>' : '') + '</div>').join('');
    const githubCard = '<div class="ai-github-card"><div class="row spread wrap"><h4>GitHub / ' + esc(t('ai_proj_sources')) + ' ' + UI.count(pRepos.length) + '</h4>' +
      '<button type="button" class="secondary small" data-action="ai-project-tab" data-tab="sources">' + esc(t('ai_proj_sources')) + ' →</button></div>' +
      (githubLines || '<p class="muted small">' + esc(t('ai_repo_empty')) + '</p>') +
      '<div class="muted small">' + esc(t('ai_proj_sites')) + ': ' + esc(fmtNum(pSites.length)) + (pSitePages ? ' · ' + esc(fmtNum(pSitePages)) + ' ' + esc(t('ai_site_pages').toLowerCase()) : '') + '</div></div>';
    const quickNav = [['chats', 'ai_proj_chats'], ['sources', 'ai_proj_sources'], ['knowledge', 'ai_proj_knowledge'], ['memory', 'ai_proj_memory'], ['testchat', 'ai_proj_testchat'], ['sentry', 'ai_tab_sentry'], ['fortenlog', 'ai_tab_fortenlog'], ['settings', 'ai_proj_settings']]
      .map(x => '<button type="button" class="secondary small" data-action="ai-project-tab" data-tab="' + x[0] + '">' + esc(t(x[1])) + '</button>').join(' ');
    const overviewTabHTML = '<div class="sec-block ai-proj-overview">' +
      (openProject.description ? '<p class="ai-proj-desc-lead">' + esc(openProject.description) + '</p>' : '') +
      '<div class="row wrap">' + integTags.join(' ') + '</div>' +
      pStatHTML +
      '<h4>' + esc(t('ai_proj_what_knows')) + '</h4>' +
      '<div class="ai-know-grid">' + knowsItems.map(it => '<div class="ai-know-card"><span class="muted small">' + esc(it[0]) + '</span><b>' + esc(it[1]) + '</b></div>').join('') + '</div>' +
      githubCard +
      '<h4>' + esc(t('ai_proj_quick')) + '</h4><div class="row wrap">' + quickNav + '</div></div>';
    const pTabBodyMap = {
      overview: overviewTabHTML,
      chats: chatSection,
      sources: sourcesSection,
      knowledge: knSection,
      memory: memSection,
      testchat: testChatHTML,
      sentry: sentryHTML,
      fortenlog: fortenlogHTML,
      settings: settingsSection,
    };
    const pTabKeys = [['overview', 'ai_tab_overview'], ['chats', 'ai_proj_chats'], ['sources', 'ai_proj_sources'], ['knowledge', 'ai_proj_knowledge'], ['memory', 'ai_proj_memory'], ['testchat', 'ai_proj_testchat'], ['sentry', 'ai_tab_sentry'], ['fortenlog', 'ai_tab_fortenlog'], ['settings', 'ai_proj_settings']];
    const pTabBody = pTabBodyMap[projTab] || pTabBodyMap.overview;
    const projTabBar = UI.tabs(pTabKeys.map(tb => ({ key: tb[0], labelKey: tb[1], action: 'ai-project-tab', tab: tb[0] })), projTab, { className: 'ai-subtabs' });
    projectDetailHTML = '<div class="ai-proj-detail">' +
      '<div class="row spread wrap ai-proj-detail-top">' +
        '<button type="button" class="secondary small" data-action="ai-project-back">' + esc(t('ai_proj_back')) + '</button>' +
        '<div class="ai-proj-meta"><span>' + esc(t('ai_overview_chats')) + ': <b>' + esc(fmtNum(pChats.length)) + '</b></span>' +
        '<span>' + esc(t('ai_proj_kn')) + ': <b>' + esc(fmtNum(pKn.length)) + '</b></span>' +
        '<span>' + esc(t('ai_proj_mem')) + ': <b>' + esc(fmtNum(pMem.length)) + '</b></span></div></div>' +
      '<h2>' + esc(openProject.name || openProject.id) + '</h2>' +
      projTabBar + '<div class="ai-ptab-body">' + pTabBody + '</div></div>';
  }
  const projectsHTML = openProject ? projectDetailHTML : projectsListHTML;

  // ---------- Connections ----------
  const connectionsHTML = '<div class="sec-block"><h3>' + esc(t('ai_conn_title')) + '</h3>' +
    '<p class="muted small">' + esc(t('ai_conn_hint')) + '</p>' +
    (accounts.length ? '<div class="table-wrap"><table class="sec-table"><tr><th>' + esc(t('name')) + '</th><th>' + esc(t('messenger')) + '</th><th>' + esc(t('ai_conn_status')) + '</th><th></th></tr>' +
      accounts.map(a => '<tr><td><b>' + esc(a.name || a.id) + '</b><div class="muted small mono">' + esc(a.id) + '</div></td>' +
        '<td>' + esc(a.messenger || '') + '</td>' +
        '<td>' + UI.status((a.status || '') + (a.auth_state ? ' · ' + a.auth_state : ''), a.status === 'running' ? 'ok' : 'neutral') + '</td>' +
        '<td><button type="button" class="secondary small" data-action="nav" data-view="accounts">' + esc(t('ai_conn_manage')) + '</button></td></tr>').join('') + '</table></div>'
      : '<p class="muted">' + esc(t('ai_conn_empty')) + '</p>') + '</div>';

  let aiTab = S.data.aiTab || 'overview';
  const legacyTabs = ['providers', 'chats', 'knowledge', 'memory', 'sentry', 'fortenlog', 'import', 'testchat'];
  if (legacyTabs.indexOf(aiTab) >= 0) { S.data.aiSettingsTab = aiTab; aiTab = 'settings'; S.data.aiTab = 'settings'; }
  const tabs = [['overview', 'ai_tab_overview'], ['projects', 'ai_tab_projects'], ['settings', 'ai_tab_settings'], ['connections', 'ai_tab_connections'], ['journal', 'ai_tab_journal']];
  const tabBar = UI.tabs(tabs.map(tb => ({ key: tb[0], labelKey: tb[1], action: 'ai-tab', tab: tb[0] })), aiTab, { className: 'ai-tabs' });
  let tabBody = '';
  if (aiTab === 'projects') tabBody = projectsHTML;
  else if (aiTab === 'settings') {
    const oldTab = S.data.aiSettingsTab || 'providers';
    tabBody = (oldTab === 'chats' ? chatsHTML + draftsHTML + memHTML : (oldTab === 'knowledge' ? knowledgeHTML : (oldTab === 'memory' ? memoryHTML : (oldTab === 'sentry' ? sentryHTML : (oldTab === 'fortenlog' ? fortenlogHTML : (oldTab === 'import' ? importHTML : (oldTab === 'testchat' ? testChatHTML : moduleHTML)))))));
    tabBody = UI.tabs([['providers', 'ai_tab_providers'], ['chats', 'ai_tab_chats'], ['knowledge', 'ai_tab_knowledge'], ['memory', 'ai_tab_memory'], ['sentry', 'ai_tab_sentry'], ['fortenlog', 'ai_tab_fortenlog'], ['import', 'ai_tab_import'], ['testchat', 'ai_tab_testchat']].map(tb => ({ key: tb[0], labelKey: tb[1], action: 'ai-settings-tab', tab: tb[0] })), oldTab) + tabBody;
  }
  else if (aiTab === 'connections') tabBody = connectionsHTML;
  else if (aiTab === 'journal') tabBody = journalHTML;
  else tabBody = overviewHTML;

  const aiState = aiStatusSummary(st);
  return '<div class="panel ai-panel">' +
    '<div class="ai-header"><div><h2>' + esc(t('ai_title')) + '</h2><p class="muted">' + esc(t('ai_subtitle')) + '</p></div>' +
    '<div class="ai-header-status">' + UI.status(aiState.label, aiState.tone) +
    '<details class="ai-status-details"><summary>' + esc(t('ai_status_details')) + '</summary>' +
    '<div class="ai-status-details-body">' + aiStatusDetailsHTML(st) + '</div></details>' +
    '<button class="secondary small" type="button" data-action="ai-refresh">' + esc(t('ai_refresh')) + '</button></div></div>' +
    tabBar + tabBody + '</div>';
}
