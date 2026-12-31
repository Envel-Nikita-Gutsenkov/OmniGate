'use strict';

// Reusable AI model picker UI. Lives outside the AI panel because the picker
// renders independently inside several settings sections.
function aiModelBadge(saved, list) {
  if (!saved || !Array.isArray(list) || !list.length) return '';
  return list.indexOf(saved) >= 0 ? '' : ' <span class="badge warn">' + esc(t('ai_models_saved')) + '</span>';
}

function aiModelInfoHTML(info) {
  if (!info) return '';
  if (info.ok) return '<div class="muted small">' + esc(t('ai_models_count')) + ': ' + esc(fmtNum(info.count)) + '</div>';
  return '<div class="muted small">' + esc(t('ai_models_failed')) + (info.detail ? ' — ' + esc(String(info.detail)) : '') + '</div>';
}

// Custom collapsible model picker: native selects with very long model IDs
// clip their popup and can refuse to open inside nested cards.
function aiModelPickerHTML(role, list, info, loading, idx, selected) {
  if (loading) return '<div class="muted small ai-model-loading">' + esc(t('ai_models_loading')) + '</div>';
  let html = '';
  const cur = String(selected || '').trim();
  if (Array.isArray(list) && list.length) {
    const label = cur || (t('ai_models_pick') + ' (' + fmtNum(list.length) + ')');
    const items = [];
    if (cur && list.indexOf(cur) < 0) {
      items.push({ value: cur, label: cur + ' (' + t('ai_models_saved') + ')', saved: true });
    }
    for (const m of list) items.push({ value: m, label: m, saved: false });
    const rows = items.map(it => '<button type="button" class="ai-picker-item' + (it.value === cur ? ' active' : '') + '"' +
      ' data-action="ai-model-pick" data-role="' + esc(role) + '"' +
      (idx !== undefined && idx !== null ? ' data-index="' + esc(idx) + '"' : '') +
      ' data-value="' + esc(it.value) + '" title="' + esc(it.label) + '">' + esc(it.label) + '</button>').join('');
    html += '<details class="ai-picker"><summary class="ai-picker-toggle" title="' + esc(label) + '">' + esc(label) + '</summary>' +
      '<div class="ai-picker-list" role="listbox" aria-label="' + esc(t('ai_models_pick')) + '">' + rows + '</div></details>';
  }
  return html + aiModelInfoHTML(info);
}
