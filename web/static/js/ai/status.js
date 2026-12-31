// ---------- Shared AI status / verification helpers ----------
function aiDraftStatusBadge(s) {
  const cls = s === 'sent' ? 'ok' : (s === 'failed' || s === 'blocked' ? 'bad' : (s === 'pending' ? 'warn' : ''));
  const key = 'ai_draft_' + s;
  const label = t(key);
  return '<span class="badge ' + cls + '">' + esc(label === key ? s : label) + '</span>';
}

function aiVerifyBadge(rec) {
  if (!rec || !rec.verify_status) return '';
  const send = rec.verify_status === 'send';
  const checks = Array.isArray(rec.verify_checks) ? rec.verify_checks : [];
  const passed = checks.filter(c => c.passed).length;
  let h = '<div class="ai-verify"><div class="ai-verify-row"><span class="badge ' + (send ? 'ok' : 'bad') + ' ai-verify-badge">' +
    esc(t('ai_verify_status')) + ': ' + esc(send ? t('ai_verify_send') : t('ai_verify_revise')) + '</span></div>';
  if (rec.verify_reason || checks.length) {
    h += '<details class="sec-details ai-verify-details"><summary>' + esc(t('ai_verify_details')) +
      (checks.length ? ' <span class="muted small">' + esc(passed) + '/' + esc(checks.length) + '</span>' : '') +
      '</summary>';
    if (rec.verify_reason) h += '<div class="ai-verify-line"><span class="muted">' + esc(t('ai_verify_reason')) + ':</span> ' + esc(rec.verify_reason) + '</div>';
    if (checks.length) {
      const chips = checks.map(c => '<span class="badge ' + (c.passed ? 'ok' : 'bad') + '"' +
        (c.reason ? ' title="' + esc(c.reason) + '"' : '') + '>' + esc(c.id) + '</span>').join(' ');
      h += '<div class="ai-verify-line"><span class="muted">' + esc(t('ai_verify_checks')) + ':</span> <span class="ai-verify-checks">' + chips + '</span></div>';
    }
    h += '</details>';
  }
  return h + '</div>';
}

function aiDraftCardHTML(d) {
  const pending = d.status === 'pending';
  const blocked = d.status === 'blocked';
  const head = '<div class="row spread"><div><b>' + esc(d.chat_title || d.chat_id) + '</b> <span class="muted small mono">' + esc(d.chat_id) + '</span> ' +
    aiDraftStatusBadge(d.status) + (d.auto ? ' <span class="badge warn">' + esc(t('ai_draft_auto_badge')) + '</span>' : '') + '</div>' +
    '<span class="muted small">' + esc(fmtTime(d.created_at)) + '</span></div>';
  const incoming = '<div class="ai-quote"><div class="muted small">' + esc(t('ai_draft_incoming')) + (d.incoming_sender ? ' · ' + esc(d.incoming_sender) : '') + '</div>' + esc(d.incoming_text || '') + '</div>';
  const verifyHTML = aiVerifyBadge(d);
  const body = pending
    ? '<div class="field"><label>' + esc(t('ai_draft_reply')) + '</label><textarea rows="4" data-draft-text="' + esc(d.id) + '" data-orig="' + esc(d.draft_text || '') + '">' + esc(d.draft_text || '') + '</textarea></div>' +
      '<div class="row"><button type="button" class="small" data-action="ai-draft-approve" data-id="' + esc(d.id) + '">' + esc(t('ai_draft_approve')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-draft-reject" data-id="' + esc(d.id) + '">' + esc(t('ai_draft_reject')) + '</button>' +
      '<button type="button" class="secondary small" data-action="ai-draft-save" data-id="' + esc(d.id) + '">' + esc(t('ai_draft_save')) + '</button></div>'
    : '<div class="ai-quote"><div class="muted small">' + esc(t('ai_draft_reply')) + '</div>' + esc(d.draft_text || '') + '</div>' +
      (blocked ? '<div class="notice warn">' + esc(t('ai_draft_blocked_hint')) + '</div>' : '');
  const meta = '<div class="muted small">' + (d.model ? esc(d.model) + ' · ' : '') + (d.error ? esc(d.error) + ' · ' : '') +
    (d.decided_at ? fmtTime(d.decided_at) + ' · ' : '') + (d.sent_at ? fmtTime(d.sent_at) : '') + '</div>';
  return '<div class="sec-card ai-draft' + (pending ? ' pending' : '') + (blocked ? ' blocked' : '') + '">' + head + incoming + verifyHTML + body + meta + '</div>';
}

// ---------- Stats view (AI dashboard) ----------
