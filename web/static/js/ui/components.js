'use strict';

// Universal presentational components.
// Pure functions returning HTML strings; no DOM access, no business logic.
const UI = {
  // Status is a dot + plain-language label. Never a pile of badges.
  status(label, tone, title) {
    const allowed = ['ok', 'warn', 'danger', 'off', 'neutral'];
    const safe = allowed.indexOf(tone) >= 0 ? tone : 'neutral';
    return '<span class="ui-status ui-status--' + safe + '"' +
      (title ? ' title="' + esc(title) + '"' : '') + '>' +
      '<span class="ui-status-dot" aria-hidden="true"></span>' + esc(label) + '</span>';
  },

  // Neutral numeric counter (not a pill badge).
  count(value) {
    return '<span class="ui-count">' + esc(fmtNum(value)) + '</span>';
  },

  countLabel(value, label) {
    return '<span class="ui-count">' + esc(fmtNum(value)) + ' ' + esc(label) + '</span>';
  },

  meta(text) {
    return '<span class="ui-meta">' + esc(text) + '</span>';
  },

  // A tag is only for short categorical values: platform, source, kind, #tag.
  tag(text, tone) {
    const allowed = ['ok', 'warn', 'danger', 'neutral', 'accent'];
    const safe = allowed.indexOf(tone) >= 0 ? tone : 'neutral';
    return '<span class="ui-tag ui-tag--' + safe + '">' + esc(text) + '</span>';
  },

  tags(items) {
    return (items || []).map(function (it) { return UI.tag(it.text, it.tone); }).join('');
  },

  tabs(items, activeKey, opts) {
    opts = opts || {};
    const cls = 'ui-tabs' + (opts.className ? ' ' + opts.className : '');
    const buttons = (items || []).map(function (it) {
      const key = it.key;
      const active = key === activeKey;
      const attrs = [
        'type="button"',
        'role="tab"',
        'class="ui-tab' + (active ? ' is-active' : '') + '"',
        'aria-selected="' + (active ? 'true' : 'false') + '"',
      ];
      if (it.action) attrs.push('data-action="' + esc(it.action) + '"');
      if (it.tab !== undefined) attrs.push('data-tab="' + esc(it.tab) + '"');
      if (it.view !== undefined) attrs.push('data-view="' + esc(it.view) + '"');
      const label = it.labelKey ? t(it.labelKey) : (it.label || '');
      return '<button ' + attrs.join(' ') + '>' + esc(label) + '</button>';
    }).join('');
    return '<div class="' + cls + '" role="tablist">' + buttons + '</div>';
  },

  empty(text, actionHTML) {
    return '<div class="ui-empty"><p>' + esc(text) + '</p>' + (actionHTML || '') + '</div>';
  },

  sectionTitle(title, count) {
    return '<span class="ui-section-title">' + esc(title) + '</span>' +
      (count !== undefined && count !== null ? ' ' + UI.count(count) : '');
  },

  // Compact key/value list used for diagnostics and summaries.
  kv(rows) {
    return '<div class="ui-kv-list">' + (rows || []).map(function (r) {
      return '<div class="ui-kv"><span>' + esc(r[0]) + '</span><b>' + esc(r[1]) + '</b></div>';
    }).join('') + '</div>';
  },

  // Responsive grouped bar chart with axes, gridlines and tick labels.
  chart(opts) {
    opts = opts || {};
    const labels = opts.labels || [];
    const series = opts.series || [];
    const W = 720, H = 260, L = 46, R = 14, T = 16, B = 40;
    const pw = W - L - R, ph = H - T - B;
    let rawMax = 0;
    series.forEach(s => (s.values || []).forEach(v => { if ((v || 0) > rawMax) rawMax = v || 0; }));
    if (!rawMax) rawMax = 1;
    const mag = Math.pow(10, Math.floor(Math.log10(rawMax)));
    const norm = rawMax / mag;
    const nice = (norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 2.5 ? 2.5 : norm <= 5 ? 5 : 10) * mag;
    const y = v => T + ph - Math.min(1, (v || 0) / nice) * ph;
    const ticks = [0, 0.25, 0.5, 0.75, 1];
    let grid = '';
    ticks.forEach(f => {
      const yy = (T + ph - f * ph).toFixed(1);
      const val = nice * f;
      const txt = val >= 1000 ? (Math.round(val / 100) / 10) + 'k' : (Math.round(val * 10) / 10);
      grid += '<line class="ui-chart-grid" x1="' + L + '" y1="' + yy + '" x2="' + (W - R) + '" y2="' + yy + '"></line>' +
        '<text class="ui-chart-tick" x="' + (L - 8) + '" y="' + (Number(yy) + 4).toFixed(1) + '" text-anchor="end">' + esc(txt) + '</text>';
    });
    const n = Math.max(1, labels.length);
    const slot = pw / n;
    const groupW = Math.min(slot * 0.72, 44);
    const barW = Math.max(2, groupW / Math.max(1, series.length) - 1.5);
    let bars = '';
    labels.forEach((lab, i) => {
      const gx = L + i * slot + (slot - groupW) / 2;
      const tip = [String(lab)].concat(series.map(s => (s.label || '') + ': ' + ((s.values || [])[i] || 0))).join('\n');
      bars += '<g class="ui-chart-group"><title>' + esc(tip) + '</title>';
      bars += '<rect class="ui-chart-hit" x="' + (L + i * slot).toFixed(1) + '" y="' + T + '" width="' + slot.toFixed(1) + '" height="' + ph + '"></rect>';
      series.forEach((s, si) => {
        const v = (s.values || [])[i] || 0;
        const yy = y(v);
        const h = Math.max(0, T + ph - yy);
        const x = gx + si * (barW + 1.5);
        bars += '<rect class="ui-chart-bar ' + (s.cls || '') + '" x="' + x.toFixed(1) + '" y="' + yy.toFixed(1) + '" width="' + barW.toFixed(1) + '" height="' + h.toFixed(1) + '" rx="2"></rect>';
      });
      bars += '</g>';
    });
    const step = Math.max(1, Math.ceil(n / 8));
    let xlabels = '';
    labels.forEach((lab, i) => {
      if (i % step !== 0 && i !== labels.length - 1) return;
      const xx = (L + i * slot + slot / 2).toFixed(1);
      xlabels += '<text class="ui-chart-tick" x="' + xx + '" y="' + (H - B + 20) + '" text-anchor="middle">' + esc(String(lab)) + '</text>';
    });
    const legend = series.map(s => '<span class="ui-chart-legend-item"><span class="ui-chart-swatch ' + (s.cls || '') + '"></span>' + esc(s.label || '') + '</span>').join('');
    return '<div class="ui-chart-wrap">' +
      '<svg class="ui-chart" viewBox="0 0 ' + W + ' ' + H + '" preserveAspectRatio="xMidYMid meet" role="img"' + (opts.aria ? ' aria-label="' + esc(opts.aria) + '"' : '') + '>' +
      grid +
      '<line class="ui-chart-axis" x1="' + L + '" y1="' + (T + ph) + '" x2="' + (W - R) + '" y2="' + (T + ph) + '"></line>' +
      '<line class="ui-chart-axis" x1="' + L + '" y1="' + T + '" x2="' + L + '" y2="' + (T + ph) + '"></line>' +
      bars + xlabels + '</svg>' +
      (legend ? '<div class="ui-chart-legend">' + legend + '</div>' : '') + '</div>';
  },

  notice(text, tone) {
    const safe = ['ok', 'warn', 'danger', 'info'].indexOf(tone) >= 0 ? tone : 'info';
    return '<div class="ui-notice ui-notice--' + safe + '">' + esc(text) + '</div>';
  },
};
