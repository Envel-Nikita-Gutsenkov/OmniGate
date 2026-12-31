function badge(ok, text) {
  return '<span class="badge ' + (ok ? 'ok' : 'danger') + '">' + esc(text) + '</span>';
}
function copyButton(text, label) {
  return '<button type="button" class="secondary small" data-action="copy-text" data-text="' + esc(text) + '">' + esc(label || t('copy')) + '</button>';
}
function urlRow(label, url) {
  if (!url) return '';
  return '<div class="row"><span class="muted">' + esc(label) + ':</span> <span class="mono">' + esc(url) + '</span> ' + copyButton(url) + '</div>';
}
function intOr(v, def) {
  const n = parseInt(String(v || '').trim(), 10);
  return Number.isFinite(n) ? n : def;
}
function listLines(v) {
  return String(v || '').split(/[\n,]+/).map(x => x.trim()).filter(Boolean);
}
async function copyText(text) {
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(text);
    } else {
      const ta = document.createElement('textarea');
      ta.value = text; ta.setAttribute('readonly', '');
      ta.style.position = 'fixed'; ta.style.opacity = '0';
      document.body.appendChild(ta); ta.select(); document.execCommand('copy'); ta.remove();
    }
    toast(t('copied'));
  } catch (e) { toast(String(text)); }
}
function showSecretBox(title, value) {
  const v = el('view');
  if (!v) { toast(title + ': ' + value); return; }
  const note = document.createElement('div');
  note.className = 'panel notice';
  note.innerHTML = '<b>' + esc(title) + ':</b> <span class="mono">' + esc(value) + '</span> ' + copyButton(value);
  v.prepend(note);
}


// ---------- Event handling ----------
function readFileAsDataURL(file) {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result || ''));
    fr.onerror = () => reject(fr.error || new Error('read failed'));
    fr.readAsDataURL(file);
  });
}

function collectAIModuleForm(form) {
  const val = (name, def) => {
    const elm = form && form.elements ? form.elements[name] : null;
    return elm && elm.value !== undefined ? String(elm.value) : (def || '');
  };
  const chk = (name, def) => {
    const elm = form && form.elements ? form.elements[name] : null;
    return elm ? !!elm.checked : !!def;
  };
  const hasEl = (name) => !!(form && form.elements && form.elements[name]);
  const chain = [];
  for (let i = 0; i < 64; i++) {
    if (!hasEl('chain_' + i + '_provider')) break;
    const prevChain = (S.data.aiModuleDraft && Array.isArray(S.data.aiModuleDraft.chain)) ? S.data.aiModuleDraft.chain
      : (Array.isArray(S.data.aiChain) ? S.data.aiChain : []);
    const prev = prevChain[i] || {};
    chain.push({
      provider: val('chain_' + i + '_provider', '').trim(),
      api_key: val('chain_' + i + '_api_key', ''),
      base_url: val('chain_' + i + '_base_url', '').trim(),
      model: val('chain_' + i + '_model', '').trim(),
      api_format: val('chain_' + i + '_api_format', 'auto'),
      has_api_key: !!prev.has_api_key,
    });
  }
  const limitRaw = Number(val('monthly_token_limit', String(AI_DEFAULT_LIMIT)));
  const monthlyTokenLimit = Number.isFinite(limitRaw) && limitRaw >= 0 ? Math.floor(limitRaw) : AI_DEFAULT_LIMIT;
  return {
    provider: val('provider', 'commandcode').trim(),
    api_key: val('api_key', ''),
    base_url: val('base_url', '').trim(),
    model: val('model', '').trim(),
    api_format: val('api_format', 'auto'),
    zdr: chk('zdr', false),
    timeout_sec: Number(val('timeout_sec', '600')) || 600,
    max_tokens: Number(val('max_tokens', '900')) || 900,
    user_agent: val('user_agent', '').trim(),
    system_prompt: val('system_prompt', ''),
    response_rules: val('response_rules', ''),
    vision_enabled: chk('vision_enabled', false),
    vision_use_primary: chk('vision_use_primary', false),
    vision_model: val('vision_model', '').trim(),
    fallback_provider: val('fallback_provider', '').trim(),
    fallback_base_url: val('fallback_base_url', '').trim(),
    fallback_api_key: val('fallback_api_key', ''),
    fallback_model: val('fallback_model', '').trim(),
    fallback_api_format: val('fallback_api_format', ''),
    verify_reply: chk('verify_reply', true),
    verify_system_errors: chk('verify_system_errors', true),
    verify_hallucinations: chk('verify_hallucinations', true),
    verify_unsafe: chk('verify_unsafe', true),
    verify_leaks: chk('verify_leaks', true),
    verify_structure: chk('verify_structure', true),
    verify_rework: chk('verify_rework', true),
    agent_enabled: chk('agent_enabled', true),
    agent_timeout_ms: Math.round((Number(val('agent_timeout_sec', '1800')) || 1800) * 1000),
    agent_tool_timeout_ms: Math.round((Number(val('agent_tool_timeout_sec', '900')) || 900) * 1000),
    agent_max_tokens: (() => { const n = Number(val('agent_max_tokens', '3000000')); return Number.isFinite(n) && n >= 0 ? Math.floor(n) : 3000000; })(),
    monthly_token_limit: monthlyTokenLimit,
    chain,
    enabled: chk('enabled', false),
  };
}
function aiOverrideBody(d, role, index) {
  if (role === 'chain') {
    const list = (d && Array.isArray(d.chain)) ? d.chain : [];
    const idx = Number(index);
    const en = Number.isInteger(idx) && idx >= 0 ? list[idx] : null;
    if (!en) return null;
    return {
      role: 'chain',
      chain_index: idx,
      provider: en.provider || '',
      base_url: en.base_url || '',
      api_key: en.api_key || '',
      api_format: en.api_format || 'auto',
      model: en.model || '',
    };
  }
  if (role === 'fallback') {
    return {
      role: 'fallback',
      fallback_provider: d.fallback_provider || '',
      fallback_base_url: d.fallback_base_url || '',
      fallback_api_key: d.fallback_api_key || '',
      fallback_api_format: d.fallback_api_format || 'auto',
      fallback_model: d.fallback_model || '',
    };
  }
  return {
    role: 'primary',
    provider: d.provider || '',
    base_url: d.base_url || '',
    api_key: d.api_key || '',
    api_format: d.api_format || 'auto',
    model: d.model || '',
  };
}

