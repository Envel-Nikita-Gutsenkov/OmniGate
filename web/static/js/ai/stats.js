function statsChartTick(v) {
  const n = Number(v || 0);
  if (n >= 1e9) return (n / 1e9).toFixed(n >= 1e10 ? 0 : 1).replace(/\.0$/, '') + 'B';
  if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 0 : 1).replace(/\.0$/, '') + 'M';
  if (n >= 1e3) return (n / 1e3).toFixed(n >= 1e4 ? 0 : 1).replace(/\.0$/, '') + 'k';
  return fmtNum(Math.round(n));
}

function statsChartNiceMax(raw) {
  const maxV = Math.max(1, Number(raw || 0));
  const mag = Math.pow(10, Math.floor(Math.log10(maxV)));
  const norm = maxV / mag;
  const step = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 2.5 ? 2.5 : norm <= 5 ? 5 : 10;
  return step * mag;
}

function statsChartHTML(rows, defs, labelMode) {
  const list = Array.isArray(rows) ? rows : [];
  const W = 1200, H = 260, L = 64, R = 20, T = 18, B = 44;
  const plotW = W - L - R, plotH = H - T - B, baseY = T + plotH;
  let rawMax = 0;
  for (const r of list) for (const def of defs) rawMax = Math.max(rawMax, Number(r[def.key] || 0));
  const maxV = statsChartNiceMax(rawMax);
  let grid = '';
  for (let k = 0; k <= 4; k++) {
    const frac = k / 4;
    const yy = baseY - frac * plotH;
    grid += '<line class="stats-grid" x1="' + L + '" y1="' + yy.toFixed(1) + '" x2="' + (W - R) + '" y2="' + yy.toFixed(1) + '"></line>' +
      '<text class="stats-tick" x="' + (L - 10) + '" y="' + (yy + 4).toFixed(1) + '" text-anchor="end">' + esc(statsChartTick(maxV * frac)) + '</text>';
  }
  const n = Math.max(1, list.length);
  const slot = plotW / n;
  const groupW = Math.max(4, Math.min(slot * 0.72, 64));
  const gap = defs.length > 1 ? 2 : 0;
  const barW = Math.max(2, (groupW - gap * (defs.length - 1)) / defs.length);
  const labelEvery = Math.max(1, Math.ceil(n / 10));
  let bars = '', labels = '', hits = '';
  list.forEach((r, i) => {
    const x0 = L + i * slot;
    const startX = x0 + (slot - groupW) / 2;
    defs.forEach((def, j) => {
      const v = Number(r[def.key] || 0);
      if (v <= 0) return;
      const h = Math.max(1, (v / maxV) * plotH);
      const x = startX + j * (barW + gap);
      bars += '<rect class="stats-bar ' + def.cls + '" x="' + x.toFixed(1) + '" y="' + (baseY - h).toFixed(1) + '" width="' + barW.toFixed(1) + '" height="' + h.toFixed(1) + '" rx="2"></rect>';
    });
    const day = String(r.day || '');
    const tip = [day].concat(defs.map(def => def.label + ': ' + fmtNum(r[def.key] || 0))).join('\n');
    hits += '<rect class="stats-hit" x="' + x0.toFixed(1) + '" y="' + T + '" width="' + slot.toFixed(1) + '" height="' + plotH + '" data-tip="' + esc(tip) + '"><title>' + esc(tip) + '</title></rect>';
    if (i % labelEvery === 0 || i === list.length - 1) {
      const lab = labelMode === 'month' ? day : day.slice(5);
      labels += '<text class="stats-tick" x="' + (x0 + slot / 2).toFixed(1) + '" y="' + (H - B + 24) + '" text-anchor="middle">' + esc(lab) + '</text>';
    }
  });
  const legend = defs.map(def => '<span class="sec-legend-item"><span class="sec-swatch ' + def.sw + '"></span>' + esc(def.label) + '</span>').join('');
  const summary = defs.map(def => {
    let total = 0, peak = 0, peakDay = '';
    for (const r of list) {
      const v = Number(r[def.key] || 0);
      total += v;
      if (v > peak) { peak = v; peakDay = String(r.day || ''); }
    }
    return '<span class="stats-series-sum"><span class="sec-swatch ' + def.sw + '"></span><span>' + esc(def.label) + ': <b>' + esc(fmtNum(total)) + '</b>' +
      (peak > 0 ? ' <span class="muted">· ' + esc(t('stats_chart_peak')) + ' ' + esc(peakDay) + ': ' + esc(fmtNum(peak)) + '</span>' : '') + '</span>';
  }).join('');
  return '<div class="sec-chart-wrap stats-chart-wrap">' +
    '<svg class="sec-chart stats-chart" viewBox="0 0 ' + W + ' ' + H + '" role="img" aria-label="' + esc(t('stats_title')) + '">' +
    grid +
    '<line class="sec-chart-axis" x1="' + L + '" y1="' + baseY + '" x2="' + (W - R) + '" y2="' + baseY + '"></line>' +
    '<line class="sec-chart-axis" x1="' + L + '" y1="' + T + '" x2="' + L + '" y2="' + baseY + '"></line>' +
    bars + hits + labels + '</svg>' +
    '<div class="stats-tooltip" hidden></div>' +
    '<div class="sec-legend">' + legend + '</div>' +
    '<div class="stats-chart-summary">' + summary + '</div></div>';
}

function statsTooltipMove(e) {
  if (!e || !e.target || typeof document === 'undefined') return;
  const hit = e.target.closest ? e.target.closest('.stats-hit') : null;
  const wraps = document.querySelectorAll('.stats-chart-wrap');
  for (const wrap of wraps) {
    const tip = wrap.querySelector('.stats-tooltip');
    if (!tip) continue;
    if (!hit || !wrap.contains(hit)) {
      if (!tip.hidden) tip.hidden = true;
      continue;
    }
    tip.textContent = hit.getAttribute('data-tip') || '';
    tip.hidden = false;
    const rect = wrap.getBoundingClientRect();
    const left = Math.max(8, Math.min(rect.width - 240, e.clientX - rect.left + 14));
    const top = Math.max(8, e.clientY - rect.top + 14);
    tip.style.left = left + 'px';
    tip.style.top = top + 'px';
  }
}

if (typeof document !== 'undefined' && document.addEventListener) {
  document.addEventListener('mousemove', statsTooltipMove);
}

function statsViewHTML() {
  const d = S.data.aiDashboard;
  const st = S.stats || {};
  if (!d) return '<div class="panel sec-panel stats-panel"><h2>' + esc(t('stats_title')) + '</h2><p class="muted">' + esc(t('loading')) + '</p></div>';
  const days = Number(st.days || d.days || 30);
  const accounts = S.data.accounts || [];
  const accOpts = '<option value="">' + esc(t('stats_all')) + '</option>' + accounts.map(a =>
    '<option value="' + esc(a.id) + '"' + (String(a.id) === String(st.account || '') ? ' selected' : '') + '>' + esc(a.name || a.id) + '</option>').join('');
  const dayOpts = [[7, 'stats_range_7'], [30, 'stats_range_30'], [90, 'stats_range_90'], [365, 'stats_range_365']]
    .map(o => '<option value="' + o[0] + '"' + (days === o[0] ? ' selected' : '') + '>' + esc(t(o[1])) + '</option>').join('');
  const filters = '<div class="sec-block stats-filters"><h3>' + esc(t('stats_filters')) + '</h3>' +
    '<form data-form="stats-filter" class="sec-form"><div class="row">' +
    '<div class="field"><label>' + esc(t('stats_days')) + '</label><select name="days">' + dayOpts + '</select></div>' +
    '<div class="field"><label>' + esc(t('stats_account')) + '</label><select name="account_id">' + accOpts + '</select></div>' +
    '<div class="field"><label>' + esc(t('stats_chat')) + '</label><input name="chat_id" value="' + esc(st.chat || '') + '" autocomplete="off" spellcheck="false" placeholder="chat id"></div>' +
    '<button type="submit">' + esc(t('stats_apply')) + '</button>' +
    '<button type="button" class="secondary" data-action="stats-reset">' + esc(t('stats_reset')) + '</button>' +
    '</div></form></div>';
  const daily = Array.isArray(d.daily) ? d.daily : [];
  const monthly = Array.isArray(d.monthly) ? d.monthly : [];
  const c = d.cards || {};
  const card = (label, val, suffix) => '<div class="sec-card stats-card"><div class="muted small">' + esc(label) + '</div><b class="ai-big">' + esc(fmtNum(val) + (suffix || '')) + '</b></div>';
  const cardNum = (label, val) => '<div class="sec-card stats-card"><div class="muted small">' + esc(label) + '</div><b class="ai-big">' + esc(fmtNum(Math.round(Number(val || 0)))) + '</b></div>';
  const callsN = Number(c.calls || 0);
  const periodDays = Math.max(1, Number(days || 1));
  const cards = card(t('stats_calls'), c.calls) +
    card(t('stats_errors'), c.errors) +
    card(t('stats_tokens_in'), c.tokens_in) +
    card(t('stats_tokens_out'), c.tokens_out) +
    card(t('stats_cached_tokens'), c.cached_tokens) +
    card(t('stats_total_tokens'), c.total_tokens) +
    card(t('stats_cache_hit'), c.cache_hit_pct, '%') +
    cardNum(t('stats_avg_tokens_call'), callsN > 0 ? Number(c.total_tokens || 0) / callsN : 0) +
    cardNum(t('stats_avg_tokens_day'), Number(c.total_tokens || 0) / periodDays) +
    cardNum(t('stats_avg_requests_day'), Number(c.requests || 0) / periodDays) +
    card(t('stats_requests'), c.requests) +
    card(t('stats_drafts'), c.drafts) +
    card(t('stats_pending'), c.pending) +
    card(t('stats_blocked'), c.blocked) +
    card(t('stats_approved'), c.approved) +
    card(t('stats_rejected'), c.rejected) +
    card(t('stats_sent'), c.sent) +
    card(t('stats_autosent'), c.autosent) +
    card(t('stats_pipeline_errors'), c.pipeline_errors);

  const lim = d.limit || {};
  const limitVal = Number(lim.limit || 0);
  const hasLimit = limitVal > 0;
  const pct = hasLimit ? Math.max(0, Math.min(100, Number(lim.percent || 0))) : 0;
  const limitHTML = '<div class="sec-block stats-limit"><h3>' + esc(t('stats_limit_title')) +
    (lim.month ? ' <span class="badge">' + esc(lim.month) + '</span>' : '') + '</h3>' +
    (hasLimit
      ? '<div class="row spread wrap"><span class="muted small">' + esc(t('stats_limit_used')) + ': <b>' + esc(fmtNum(lim.used)) + '</b></span>' +
        '<span class="muted small">' + esc(t('stats_limit_remaining')) + ': <b>' + esc(fmtNum(lim.remaining)) + '</b></span>' +
        '<span class="muted small">' + esc(t('stats_limit_percent')) + ': <b>' + esc(pct) + '%</b></span></div>' +
        '<progress class="stats-progress' + (lim.exceeded ? ' exceeded' : '') + '" max="100" value="' + pct + '"></progress>' +
        (lim.exceeded ? '<div class="notice warn">' + esc(t('stats_limit_exceeded')) + '</div>' : '')
      : '<div class="notice">' + esc(t('stats_limit_not_set')) + '</div>') +
    '<div class="muted small">' + esc(t('stats_limit_month')) + ': ' + esc(lim.month || '—') + ' · ' +
    esc(t('stats_limit_calls')) + ': ' + esc(fmtNum(lim.month_calls)) + ' · ' +
    esc(t('stats_tokens_in')) + ': ' + esc(fmtNum(lim.month_tokens_in)) + ' · ' +
    esc(t('stats_tokens_out')) + ': ' + esc(fmtNum(lim.month_tokens_out)) + '</div></div>';

  const dailyTable = daily.length
    ? '<details class="sec-details stats-daily-details"><summary>' + esc(t('stats_daily_table')) + '</summary><div class="table-wrap"><table class="sec-table">' +
      '<tr><th>' + esc(t('stats_day')) + '</th><th>' + esc(t('stats_calls')) + '</th><th>' + esc(t('stats_errors')) + '</th>' +
      '<th>' + esc(t('stats_tokens_in')) + '</th><th>' + esc(t('stats_tokens_out')) + '</th><th>' + esc(t('stats_cached_tokens')) + '</th><th>' + esc(t('stats_total_tokens')) + '</th>' +
      '<th>' + esc(t('stats_requests')) + '</th><th>' + esc(t('stats_drafts')) + '</th><th>' + esc(t('stats_approved')) + '</th><th>' + esc(t('stats_rejected')) + '</th>' +
      '<th>' + esc(t('stats_sent')) + '</th><th>' + esc(t('stats_autosent')) + '</th><th>' + esc(t('stats_pipeline_errors')) + '</th></tr>' +
      daily.map(r => '<tr><td>' + esc(r.day) + '</td><td class="num">' + esc(fmtNum(r.calls)) + '</td><td class="num">' + esc(fmtNum(r.errors)) + '</td>' +
        '<td class="num">' + esc(fmtNum(r.tokens_in)) + '</td><td class="num">' + esc(fmtNum(r.tokens_out)) + '</td><td class="num">' + esc(fmtNum(r.cached_tokens)) + '</td><td class="num">' + esc(fmtNum(r.total_tokens)) + '</td>' +
        '<td class="num">' + esc(fmtNum(r.requests)) + '</td><td class="num">' + esc(fmtNum(r.drafts)) + '</td><td class="num">' + esc(fmtNum(r.approved)) + '</td><td class="num">' + esc(fmtNum(r.rejected)) + '</td>' +
        '<td class="num">' + esc(fmtNum(r.sent)) + '</td><td class="num">' + esc(fmtNum(r.autosent)) + '</td><td class="num">' + esc(fmtNum(r.pipeline_errors)) + '</td></tr>').join('') +
      '</table></div></details>'
    : '';
  const charts = daily.length
    ? '<div class="sec-block stats-charts"><h3>' + esc(t('stats_chart_tokens')) + '</h3>' +
      statsChartHTML(daily, [
        { key: 'tokens_in', cls: 'stats-bar-in', sw: 'stats-swatch-in', label: t('stats_tokens_in') },
        { key: 'tokens_out', cls: 'stats-bar-out', sw: 'stats-swatch-out', label: t('stats_tokens_out') },
        { key: 'cached_tokens', cls: 'stats-bar-cached', sw: 'stats-swatch-cached', label: t('stats_cached_tokens') },
      ], 'day') +
      '<h3>' + esc(t('stats_chart_activity')) + '</h3>' +
      statsChartHTML(daily, [
        { key: 'requests', cls: 'sec-bar-msg', sw: 'sec-swatch-msg', label: t('stats_requests') },
        { key: 'drafts', cls: 'stats-bar-draft', sw: 'stats-swatch-draft', label: t('stats_drafts') },
        { key: 'errors', cls: 'sec-bar-drop', sw: 'sec-swatch-drop', label: t('stats_errors') },
      ], 'day') +
      '<h3>' + esc(t('stats_chart_outcomes')) + '</h3>' +
      statsChartHTML(daily, [
        { key: 'approved', cls: 'stats-bar-out', sw: 'stats-swatch-out', label: t('stats_approved') },
        { key: 'rejected', cls: 'sec-bar-drop', sw: 'sec-swatch-drop', label: t('stats_rejected') },
        { key: 'sent', cls: 'stats-bar-in', sw: 'stats-swatch-in', label: t('stats_sent') },
        { key: 'autosent', cls: 'stats-bar-draft', sw: 'stats-swatch-draft', label: t('stats_autosent') },
      ], 'day') +
      dailyTable +
      '</div>'
    : '<div class="sec-block"><p class="muted">' + esc(t('stats_no_data')) + '</p></div>';
  const monthlyHTML = monthly.length
    ? '<div class="sec-block"><h3>' + esc(t('stats_chart_monthly')) + '</h3>' +
      statsChartHTML(monthly, [{ key: 'total_tokens', cls: 'stats-bar-total', sw: 'stats-swatch-total', label: t('stats_total_tokens') }], 'month') +
      '<details class="sec-details"><summary>' + esc(t('stats_monthly')) + '</summary><div class="table-wrap"><table class="sec-table">' +
      '<tr><th>' + esc(t('stats_month')) + '</th><th>' + esc(t('stats_calls')) + '</th><th>' + esc(t('stats_tokens_in')) + '</th><th>' + esc(t('stats_tokens_out')) + '</th><th>' + esc(t('stats_total_tokens')) + '</th><th>' + esc(t('stats_requests')) + '</th><th>' + esc(t('stats_drafts')) + '</th></tr>' +
      monthly.map(m => '<tr><td>' + esc(m.day) + '</td><td class="num">' + esc(fmtNum(m.calls)) + '</td><td class="num">' + esc(fmtNum(m.tokens_in)) + '</td><td class="num">' + esc(fmtNum(m.tokens_out)) + '</td><td class="num">' + esc(fmtNum(m.total_tokens)) + '</td><td class="num">' + esc(fmtNum(m.requests)) + '</td><td class="num">' + esc(fmtNum(m.drafts)) + '</td></tr>').join('') +
      '</table></div></details></div>' : '';

  const svcs = Array.isArray(d.services) ? d.services : [];
  const rank = (s) => s.role === 'primary' ? 0 : (s.role === 'chain' ? 1 : 2);
  const svcsSorted = svcs.slice().sort((a, b) => rank(a) - rank(b) || (a.chain_index || 0) - (b.chain_index || 0));
  const roleBadge = (svc) => {
    if (svc.role === 'fallback') return '<span class="badge warn">' + esc(t('ai_service_fallback')) + '</span>';
    if (svc.role === 'chain') return '<span class="badge warn">' + esc(t('ai_chain_role_chain')) + (svc.chain_index ? ' #' + esc(svc.chain_index) : '') + '</span>';
    return '<span class="badge ok">' + esc(t('ai_chain_role_primary')) + '</span>';
  };
  const chainHTML = '<div class="sec-block stats-chain"><h3>' + esc(t('stats_chain_title')) + '</h3><p class="muted small">' + esc(t('stats_chain_hint')) + '</p>' +
    (svcsSorted.length ? svcsSorted.map(svc => '<div class="sec-card ai-service-card">' +
      '<div class="row spread wrap"><div class="row wrap">' + roleBadge(svc) +
      '<b>' + esc(svc.provider || '—') + '</b>' + (svc.model ? ' <span class="mono small">' + esc(svc.model) + '</span>' : '') + '</div>' +
      '<div class="row wrap">' +
      '<span class="badge ' + (svc.configured ? 'ok' : 'warn') + '">' + esc(svc.configured ? t('ai_service_configured') : t('ai_service_not_configured')) + '</span>' +
      '<span class="badge ' + (svc.active ? 'ok' : 'warn') + '">' + esc(svc.active ? t('ai_service_active') : t('ai_service_inactive')) + '</span>' +
      '<span class="badge ' + (svc.has_api_key ? 'ok' : 'danger') + '">' + esc(svc.has_api_key ? t('ai_service_key_saved') : t('ai_service_key_missing')) + '</span>' +
      (svc.fallback_used ? '<span class="badge warn">' + esc(t('ai_service_fallback_used')) + '</span>' : '') +
      '</div></div>' +
      '<div class="muted small">' + (svc.base_url ? esc(t('ai_service_base_url')) + ': <span class="mono">' + esc(svc.base_url) + '</span> · ' : '') +
      esc(t('ai_service_format')) + ': ' + esc(svc.format || 'auto') + '</div>' +
      '<div class="ai-stat-grid">' +
      '<div class="ai-stat"><div class="label">' + esc(t('ai_service_calls')) + '</div><div class="value">' + esc(fmtNum(svc.calls)) + '</div></div>' +
      '<div class="ai-stat"><div class="label">' + esc(t('ai_service_errors')) + '</div><div class="value">' + esc(fmtNum(svc.errors)) + '</div></div>' +
      '<div class="ai-stat"><div class="label">' + esc(t('ai_usage_total_tokens')) + '</div><div class="value">' + esc(fmtNum(svc.total_tokens)) + '</div></div>' +
      '<div class="ai-stat"><div class="label">' + esc(t('ai_usage_cache_pct')) + '</div><div class="value">' + esc((svc.cache_hit_pct || 0) + '%') + '</div></div>' +
      '</div>' +
      (svc.last_error ? '<div class="notice warn">' + esc(t('ai_service_last_error')) + ': ' + esc(svc.last_error) + '</div>' : '') +
      '</div>').join('') : '<p class="muted">' + esc(t('ai_service_none')) + '</p>') + '</div>';

  const drafts = Array.isArray(d.drafts) ? d.drafts : [];
  const draftRows = drafts.map(dr => '<tr>' +
    '<td class="col-nowrap small">' + esc(fmtTime(dr.created_at)) + '</td>' +
    '<td class="small">' + esc(dr.chat_title || dr.chat_id || '') + '<div class="muted mono">' + esc(dr.chat_id || '') + '</div></td>' +
    '<td class="col-nowrap">' + aiDraftStatusBadge(dr.status) + '</td>' +
    '<td class="small">' + (dr.verify_status ? aiVerifyBadge(dr) : '<span class="muted">—</span>') + '</td>' +
    '<td class="small">' + esc(clip(dr.draft_text || '', 240)) + '</td></tr>').join('');
  const usage = Array.isArray(d.usage) ? d.usage : [];
  const usageRows = usage.map(u => '<tr><td class="col-nowrap small">' + esc(fmtTime(u.ts)) + '</td>' +
    '<td class="small">' + esc(u.account_id || '') + (u.chat_id ? '<div class="muted mono">' + esc(u.chat_id) + '</div>' : '') + '</td>' +
    '<td class="col-nowrap small">' + esc(u.kind || '') + '</td><td class="mono small">' + esc(u.model || '') + '</td>' +
    '<td class="col-nowrap num">' + esc(fmtNum(u.tokens_in)) + '</td><td class="col-nowrap num">' + esc(fmtNum(u.tokens_out)) + '</td>' +
    '<td class="col-nowrap num">' + esc(fmtNum(u.cached_tokens)) + '</td><td class="col-nowrap num">' + esc(fmtNum(u.latency_ms)) + '</td></tr>').join('');

  const page = Number(d.page || 1) || 1;
  const pageSize = Number(d.page_size || 20) || 20;
  const draftTotal = Number(d.draft_total || 0);
  const usageTotal = Number(d.usage_total || 0);
  const rowTotal = Math.max(draftTotal, usageTotal);
  const pages = Math.max(1, Math.ceil(rowTotal / pageSize));
  const sizeOpts = [20, 50, 100].map(n => '<option value="' + n + '"' + (n === pageSize ? ' selected' : '') + '>' + n + '</option>').join('');
  const pager = '<div class="row spread audit-pager stats-pager">' +
    '<span class="muted small">' + esc(t('stats_total')) + ': ' + esc(fmtNum(rowTotal)) + ' · ' + esc(t('stats_page')) + ' ' + esc(page) + '/' + esc(pages) + '</span>' +
    '<div class="row">' +
    '<label class="muted small">' + esc(t('stats_page_size')) + ' <select data-stats-size>' + sizeOpts + '</select></label>' +
    '<button type="button" class="secondary small" data-action="stats-page" data-dir="prev"' + (page <= 1 ? ' disabled' : '') + '>' + esc(t('stats_prev')) + '</button>' +
    '<button type="button" class="secondary small" data-action="stats-page" data-dir="next"' + (page >= pages ? ' disabled' : '') + '>' + esc(t('stats_next')) + '</button>' +
    '</div></div>';

  return '<div class="panel sec-panel stats-panel">' +
    '<div class="page-head"><div><h2>' + esc(t('stats_title')) + '</h2><p class="muted">' + esc(t('stats_subtitle')) + '</p></div></div>' +
    filters +
    '<div class="sec-block"><h3>' + esc(t('stats_title')) + '</h3><div class="sec-cards stats-cards">' + cards + '</div></div>' +
    limitHTML + charts + monthlyHTML + chainHTML +
    '<div class="sec-block"><h3>' + esc(t('stats_drafts_table')) + '</h3>' +
    (draftRows ? '<div class="table-wrap"><table class="sec-table">' +
      '<tr><th>' + esc(t('ai_event_time')) + '</th><th>' + esc(t('chat')) + '</th><th>' + esc(t('status')) + '</th><th>' + esc(t('ai_verify_status')) + '</th><th>' + esc(t('ai_draft_reply')) + '</th></tr>' +
      draftRows + '</table></div>' : '<p class="muted">' + esc(t('stats_no_data')) + '</p>') + '</div>' +
    '<div class="sec-block"><h3>' + esc(t('stats_usage_table')) + '</h3>' +
    (usageRows ? '<div class="table-wrap"><table class="sec-table">' +
      '<tr><th>' + esc(t('ai_event_time')) + '</th><th>' + esc(t('stats_account')) + ' / ' + esc(t('chat')) + '</th><th>' + esc(t('ai_event_kind')) + '</th><th>' + esc(t('ai_model')) + '</th><th>' + esc(t('stats_tokens_in')) + '</th><th>' + esc(t('stats_tokens_out')) + '</th><th>' + esc(t('ai_usage_cached')) + '</th><th>' + esc(t('ai_usage_avg_ms')) + '</th></tr>' +
      usageRows + '</table></div>' : '<p class="muted">' + esc(t('stats_no_data')) + '</p>') + pager + '</div>' +
    '</div>';
}

async function loadStatsView() {
  const st = S.stats || (S.stats = { days: 30, account: '', chat: '', page: 1, pageSize: 20 });
  const qs = new URLSearchParams();
  qs.set('days', String(st.days || 30));
  if (st.account) qs.set('account_id', st.account);
  if (st.chat) qs.set('chat_id', st.chat);
  qs.set('page', String(st.page || 1));
  qs.set('page_size', String(st.pageSize || 20));
  const reqs = [api('GET', '/ai/dashboard?' + qs.toString())];
  if (!S.data.accounts) reqs.push(api('GET', '/accounts').catch(() => null));
  const [dash, accountsRes] = await Promise.all(reqs);
  S.data.aiDashboard = dash || {};
  if (accountsRes) S.data.accounts = accountsRes.accounts || [];
}
