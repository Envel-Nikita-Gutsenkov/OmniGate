async function loadAudit() {
  const pg = S.auditPage || (S.auditPage = { size: 25, cursors: [0] });
  const cur = pg.cursors[pg.cursors.length - 1] || 0;
  const q = new URLSearchParams();
  q.set('limit', String(pg.size));
  if (cur > 0) q.set('before_id', String(cur));
  const [res, stats] = await Promise.all([
    api('GET', '/audit?' + q.toString()),
    api('GET', '/audit/stats'),
  ]);
  S.data.audit = (res && res.events) || [];
  S.data.auditTotal = (stats && stats.total) || 0;
  S.data.auditStats = stats;
}

function auditHTML() {
  const list = S.data.audit || [];
  const pg = S.auditPage || { size: 25, cursors: [0] };
  const pageNo = pg.cursors.length;
  const total = Number(S.data.auditTotal || 0);
  const size = pg.size;
  const from = list.length ? (pageNo - 1) * size + 1 : 0;
  const to = list.length ? from + list.length - 1 : 0;
  let rows = '';
  for (const ev of list) {
    rows += '<tr><td class="muted">' + esc(fmtTime(ev.ts || ev.timestamp)) + '</td><td>' + esc(ev.client_id) + '</td>' +
      '<td>' + esc(ev.operation) + '</td><td><span class="badge">' + esc(ev.policy_decision) + '</span></td>' +
      '<td>' + esc(ev.result) + '</td><td class="mono" title="' + esc(ev.detail || '') + '">' + esc(clip(ev.detail || '', 160)) + '</td></tr>';
  }
  const hasNewer = pageNo > 1;
  const hasOlder = total > 0 ? to < total : list.length >= size;
  let sizeOpts = '';
  for (const n of [25, 50, 100, 200]) {
    sizeOpts += '<option value="' + n + '"' + (n === size ? ' selected' : '') + '>' + n + '</option>';
  }
  const pager = '<div class="row spread audit-pager">' +
    '<span class="muted small">' + esc(t('audit_events_total')) + ': ' + esc(total) + ' · ' +
    esc(t('audit_page_info')) + ' ' + esc(pageNo) + ' (' + esc(from) + '–' + esc(to) + ')</span>' +
    '<div class="row">' +
    '<label class="muted small">' + esc(t('audit_per_page')) + ' <select data-audit-size="1">' + sizeOpts + '</select></label>' +
    '<button class="secondary small" data-action="audit-prev"' + (hasNewer ? '' : ' disabled') + '>' + esc(t('audit_page_newer')) + '</button>' +
    '<button class="secondary small" data-action="audit-next"' + (hasOlder ? '' : ' disabled') + '>' + esc(t('audit_page_older')) + '</button>' +
    '</div></div>';
  return '<div class="panel"><h2>' + esc(t('audit')) + '</h2>' + pager +
    (rows ? '<div class="table-wrap"><table><tr><th>' + esc(t('audit_col_time')) + '</th><th>' + esc(t('audit_col_client')) + '</th><th>' + esc(t('audit_col_operation')) + '</th><th>' + esc(t('audit_col_decision')) + '</th><th>' + esc(t('audit_col_result')) + '</th><th>' + esc(t('audit_col_detail')) + '</th></tr>' + rows + '</table></div>' : '<p class="muted">' + esc(t('empty')) + '</p>') +
    '</div>';
}

function settingsConnectionSummary(id, title, stats, key) {
  const list = (S.data.accounts || []).filter(a => a.messenger === key);
  const ready = list.filter(a => a.auth_state === 'ready' || a.auth_state === 'ok').length;
  const configured = stats && (stats.configured || stats.account_id);
  const badge = ready || configured
    ? '<span class="badge ok">' + esc(t('enabled')) + '</span>'
    : '<span class="badge">' + esc(t('disabled')) + '</span>';
  return '<div class="sec-card settings-conn">' +
    '<div class="row spread"><b>' + esc(title) + '</b>' + badge + '</div>' +
    '<div class="muted small">' + esc(t('settings_accounts_count')) + ': ' + esc(list.length) +
    (key === 'vk' && stats && stats.group_id ? ' · group ' + esc(stats.group_id) : '') + '</div>' +
    '<div class="row"><button class="secondary small" data-action="nav" data-view="accounts" data-accounts-tab="' + esc(id) + '">' +
    esc(t('settings_open_accounts')) + '</button></div></div>';
}

function settingsHTML() {
  const d = S.data.settings || {};
  const cfg = d.config || {};
  const totp = S.data.totp || {};
  const em = d.emergency || {};
  return '<div class="page-head"><div><h1>' + esc(t('settings')) + '</h1>' +
    '<p class="muted">' + esc(t('settings_overview_hint')) + '</p></div></div>' +
    '<div class="panel"><h2>' + esc(t('personal_connections')) + '</h2>' +
    '<div class="sec-grid settings-conn-grid">' +
    settingsConnectionSummary('viber', t('viber_local'), null, 'viber-local') +
    settingsConnectionSummary('tg', t('tg_personal'), S.data.tgStats || {}, 'telegram') +
    settingsConnectionSummary('vk', t('vk_bot'), S.data.vkStats || {}, 'vk') +
    settingsConnectionSummary('secretary', t('sec_title'), S.data.secretaryStats || {}, 'telegram-secretary') +
    '</div></div>' +
    '<div class="panel"><div class="panel-head"><h2>' + esc(t('emergency')) + '</h2>' +
    '<button data-action="save-emergency">' + esc(t('save')) + '</button></div>' +
    '<p class="muted">' + esc(t('emergency_hint')) + '</p>' +
    '<div class="emergency-grid">' +
    emergencyBox('disable_mcp', em.disable_mcp) + emergencyBox('disable_outgoing', em.disable_outgoing) +
    emergencyBox('disable_external', em.disable_external) + emergencyBox('global_read_only', em.global_read_only) +
    '</div></div>' +
    '<div class="panel"><h2>' + esc(t('mfa')) + '</h2>' +
    '<p>' + esc(t('status')) + ': <span class="badge ' + (totp.enabled ? 'ok' : '') + '">' + (totp.enabled ? esc(t('enabled')) : esc(t('disabled'))) + '</span></p>' +
    (totp.enabled ? '<form data-form="totp-disable" class="row form-row"><div class="field"><label>' + esc(t('totp_disable_label')) + '</label><input name="code" required></div><button class="danger" type="submit">' + esc(t('totp_disable_btn')) + '</button></form>' :
      '<button data-action="totp-setup" class="secondary">' + esc(t('totp_setup_btn')) + '</button> <div id="totp-box" class="totp-setup"></div>') +
    (S.data.totpRecovery && S.data.totpRecovery.length ? '<div class="notice totp-recovery"><b>' + esc(t('totp_recovery_title')) + '</b><div>' + S.data.totpRecovery.map(c => '<code>' + esc(c) + '</code>').join('') + '</div><p class="muted small">' + esc(t('totp_recovery_hint')) + '</p></div>' : '') + '</div>' +
    '<div class="panel"><h2>' + esc(t('settings')) + '</h2><details class="sec-details"><summary>' + esc(t('delivery_details')) + '</summary>' +
    '<pre class="json">' + esc(JSON.stringify(cfg, null, 2)) + '</pre></details></div>';
}

// ---------- On-site documentation / help ----------
function helpHTML() {
  const docs = (S.data.docsList || []).slice();
  const priority = ['README.md', 'installation.md', 'configuration.md', 'architecture.md', 'operations.md',
    'troubleshooting.md', 'ai.md', 'adapters.md', 'mcp.md', 'api.md', 'policies.md', 'security.md'];
  docs.sort((a, b) => {
    const ai = priority.indexOf(a.name), bi = priority.indexOf(b.name);
    if (ai !== -1 || bi !== -1) return (ai === -1 ? 999 : ai) - (bi === -1 ? 999 : bi);
    return String(a.title || a.name).localeCompare(String(b.title || b.name));
  });
  const current = docs.find(d => d.name === S.data.docName) || docs[0] || null;
  const nav = docs.map(d => {
    const active = current && d.name === current.name;
    return '<button type="button" class="help-doc-link' + (active ? ' active' : '') + '" data-action="doc-open" data-name="' + esc(d.name) + '" aria-current="' + (active ? 'true' : 'false') + '">' +
      '<span class="help-doc-title">' + esc(d.title || d.name) + '</span>' +
      '<span class="help-doc-file">' + esc(d.name) + (d.updated_at ? ' · ' + esc(fmtTime(d.updated_at)) : '') + '</span></button>';
  }).join('');
  const docBody = current && S.data.docContent
    ? '<div class="help-doc-head"><div><h2>' + esc(current.title || current.name) + '</h2>' +
      '<div class="help-doc-meta"><code>' + esc(current.name) + '</code>' +
      (current.updated_at ? ' · ' + esc(t('help_updated')) + ' ' + esc(fmtTime(current.updated_at)) : '') + '</div></div></div>' +
      '<article class="help-doc-body">' + markdownHTML(S.data.docContent) + '</article>'
    : '<div class="help-doc-empty">' + esc(t(current ? 'help_docs_pick' : 'help_docs_empty')) + '</div>';
  return '<div class="page-head"><div><h1>' + esc(t('help_title')) + '</h1>' +
    '<p class="muted">' + esc(t('help_subtitle')) + '</p></div></div>' +
    '<div class="help-layout">' +
    '<aside class="panel help-nav" aria-label="' + esc(t('help_docs_title')) + '">' +
    '<h2>' + esc(t('help_docs_title')) + '</h2>' +
    '<p class="muted small">' + esc(t('help_docs_hint')) + '</p>' +
    '<div class="help-doc-list">' + (nav || '<p class="muted small">' + esc(t('help_docs_empty')) + '</p>') + '</div></aside>' +
    '<section class="panel help-doc-panel">' + docBody + '</section></div>' +
    '<h2 class="help-guides-title">' + esc(t('help_guides_title')) + '</h2>' +
    '<div class="help-guides">' + helpGuidesHTML() + '</div>';
}

function helpGuidesHTML() {
  const ru = S.lang === 'ru';
  const h = (title, body) => '<div class="panel help-panel"><h2>' + title + '</h2>' + body + '</div>';
  const steps = (items) => '<ol class="help-steps">' + items.map(x => '<li>' + x + '</li>').join('') + '</ol>';
  const table = (rows) => '<div class="table-wrap"><table class="help-table"><tbody>' + rows.map(r => '<tr><th>' + r[0] + '</th><td>' + r[1] + '</td></tr>').join('') + '</tbody></table></div>';
  if (ru) {
    return h('Быстрый старт', steps([
      'Полная документация идёт слева: вкладки <b>Обзор</b>, <b>Установка</b>, <b>Настройка</b>, <b>Операции</b>, <b>ИИ</b>, <b>Адаптеры</b> и остальные разделы открываются в читаемом виде.',
      'Подключения служат в <b>Аккаунты</b>: вкладки «Список аккаунтов», Telegram (TDLib), Viber, VK-бот, Telegram Секретарь и «Добавить аккаунт».',
      'В <b>Чаты</b> выберите аккаунт и чат: видны история, вложения и компоузер там, где адаптер поддерживает отправку (Viber local, личный Telegram, VK).',
      'В <b>Правила</b> задайте политики и лимиты, в <b>Доступы</b> создайте MCP-клиента и его токен (по умолчанию запрет всего).',
      'В <b>Отправка</b> есть вкладки «Ждут решения», «Очередь», «Отправлено», «Ошибки», «Все». В «Отправлено» попадают и ответы ИИ, и сообщения outbox.',
      'В <b>Настройки</b> — сводка сервисов, аварийные переключатели, MFA/TOTP и технический конфиг; сами подключения редактируются в «Аккаунтах».'
    ])) +
      h('Telegram Секретарь и ИИ-помощник', steps([
        'Создайте бота в @BotFather и добавьте его в <b>Аккаунты → Telegram Секретарь</b>. Укажите токен, свой numeric ID в whitelist владельца и разрешённые чаты.',
        'Whitelist нужен только для команд владельца и личных уведомлений; доступ к переписке дают одобренные подключения и группы в веб-интерфейсе.',
        'В <b>ИИ-помощник → Настройки ИИ</b> включите модуль (по умолчанию выключен), выберите провайдера (Command Code, OpenCode Go/Console, OpenAI-compatible), сохраните API-ключ и модель, нажмите «Проверить».',
        'Создайте <b>проект</b> и привяжите к нему чаты, источники GitHub/сайты, правила, файлы памяти и тестовый чат.',
        'Режимы чата: <b>learn</b> — только анализ без ответов, <b>approval</b> — черновик ждёт подтверждения, <b>auto</b> — автоотправка. Новый чат безопаснее начинать с approval/learn.',
        'Обучение: напишите боту в личку правило/факт или ответьте (Reply) на черновик исправлением вроде «никогда так не пиши».',
        'Основные команды владельца: /help, /status, /stats, /chats, /chat ID, /pending, /approve ID, /reject ID, /approveall ID, /rejectall ID, /mode ID learn|approval|auto, /enable ID, /disable ID, /rule текст, /remember текст, /context текст, /memories, /forget ID, /events.'
      ])) +
      h('Знания, файлы и импорт истории', steps([
        'В проекте ИИ вкладка <b>Источники</b> — GitHub-репозитории и сайты. Синхронизация складывает документацию и страницы в локальную базу знаний проекта.',
        'Вкладки <b>Знания</b> и <b>Память</b> хранят правила, факты, профили и текстовые файлы. Файлы можно загрузить сразу несколько: имя файла станет названием, текст — содержимым.',
        'Вкладка <b>Чаты</b> управляет привязкой диалогов, триггерами и режимами; <b>Тест-чат</b> проверяет ответы и агентские шаги без отправки в реальный чат.',
        'Импорт истории Telegram: в Telegram Desktop экспортируйте чат в JSON (result.json) или HTML и загрузите в <b>ИИ-помощник → Импорт истории</b>. Импорт идемпотентен.',
        'Импортированные сообщения хранятся в SQLite и не удаляются 30-дневной очисткой, но учитываются в лимите кэша 100 МБ.'
      ])) +
      h('Безопасность и доступ', table([
        ['Whitelist владельцев', 'Только ID/username из <code>allowed_user_ids</code> / <code>allowed_usernames</code>. Остальные сообщения боту отбрасываются без записи текста и ID.'],
        ['Секреты', 'Токены ботов, API-ключи ИИ и GitHub-токены шифруются в БД и не возвращаются в API/логах.'],
        ['Аудит', 'Действия администратора и события безопасности пишутся в раздел <b>Аудит</b>.'],
        ['Медиа-кэш', 'Входящие фото и документы-картинки кэшируются в data/media в пределах cache_limit_mb и удаляются вместе с сообщениями и по retention.'],
        ['Публичный доступ', 'Панель и MCP по умолчанию слушают loopback/LAN. Для внешнего доступа нужны OAuth/TLS или reverse proxy; не открывайте порты напрямую в интернет.'],
      ])) +
      h('Docker и обновление', steps([
        'Панель по умолчанию: <code>http://127.0.0.1:8787</code>, MCP HTTP: <code>http://127.0.0.1:8788</code>. Адрес и порты меняются в конфиге и compose-файле.',
        'Запуск из корня репозитория: <code>docker compose up -d --build</code>. Для домашнего сервера есть отдельные <code>compose.home.yaml</code> и <code>compose.home.local.yaml</code>.',
        'Лимиты ресурсов задаются выбранным compose-файлом: базовый <code>compose.yaml</code> — 256 MB, <code>compose.home.yaml</code> — 1 GB для шлюза и 64 MB для relay.',
        'Данные и SQLite лежат в volume <code>gateway-data</code>; перед обновлением сделайте резервную копию <code>gateway.db</code>.',
        'После обновления: <code>docker compose -f compose.home.yaml up -d --build</code> и проверка <code>docker compose -f compose.home.yaml logs -f --tail=200</code>.',
        'Первый администратор создаётся на странице входа; реквизиты не хранятся в открытом виде в репозитории.'
      ])) +
      h('Частые проблемы', table([
        ['Бот не видит чат', 'Telegram Bot API не отдаёт список чатов. Сообщение должно прийти после подключения; для групп отключите Group Privacy в BotFather.'],
        ['Бот не отвечает в группе', 'Проверьте, что подключение группы одобрено в интерфейсе, бот добавлен в группу и privacy mode выключен.'],
        ['ИИ-помощник не активен', 'Проверьте: модуль ИИ включён, провайдер сохранён, API-ключ задан, модель выбрана, тест подключения успешен.'],
        ['Панель недоступна по LAN', 'Проверьте порт 8787, <code>allowed_origins</code> и что контейнер запущен: <code>docker ps</code>.'],
        ['В «Отправке» не видно ответов ИИ', 'Откройте вкладку «Отправлено»: туда попадают и исходящие outbox, и отправленные черновики ИИ. Для очереди смотрите «Ждут решения» и «Очередь».'],
      ]));
  }
  return h('Quick start', steps([
    'The full documentation is on the left: Overview, Installation, Configuration, Operations, AI, Adapters and other sections open in a readable layout.',
    'Connections are configured in <b>Accounts</b>: account list, Telegram (TDLib), Viber, VK bot, Telegram Secretary and Add account tabs.',
    'In <b>Chats</b> pick an account and a chat to see history, attachments and the composer where the adapter supports sending (Viber local, personal Telegram, VK).',
    'Set policies and limits in <b>Rules</b>; create MCP clients and tokens in <b>Access</b> (deny-by-default).',
    'In <b>Delivery</b> use tabs Needs decision, Queue, Sent, Errors and All. Sent contains both AI replies and outbox messages.',
    'In <b>Settings</b> find the service overview, emergency switches, MFA/TOTP and technical config; connection forms live in Accounts.'
  ])) +
    h('Telegram Secretary & AI Assistant', steps([
      'Create a bot in @BotFather and add it in <b>Accounts → Telegram Secretary</b> with the token, your numeric owner ID and the allowed chats.',
      'The owner whitelist only controls owner commands and private alerts; chat access is granted by approved connections and groups in the web UI.',
      'In <b>AI Assistant → AI settings</b> enable the module (off by default), choose a provider (Command Code, OpenCode Go/Console, OpenAI-compatible), save the API key and model, then press Test.',
      'Create a <b>project</b> and attach chats, GitHub/site sources, rules, memory files and the test chat.',
      'Chat modes: <b>learn</b> analyzes only, <b>approval</b> drafts wait for confirmation, <b>auto</b> sends automatically. Start with learn or approval.',
      'Learning: DM the bot a rule/fact or reply to a draft notification with a correction such as “never write that”.',
      'Owner commands: /help, /status, /stats, /chats, /chat ID, /pending, /approve ID, /reject ID, /approveall ID, /rejectall ID, /mode ID learn|approval|auto, /enable ID, /disable ID, /rule text, /remember text, /context text, /memories, /forget ID, /events.'
    ])) +
    h('Knowledge, files and history import', steps([
      'The project <b>Sources</b> tab manages GitHub repositories and websites. Syncing stores documentation and pages in the project knowledge base.',
      'The <b>Knowledge</b> and <b>Memory</b> tabs keep rules, facts, profiles and text files. You can upload several files at once: the file name becomes the title and the text becomes the content.',
      'The <b>Chats</b> tab controls chat links, triggers and modes; <b>Test chat</b> checks replies and agent steps without sending to a real chat.',
      'Telegram history import: export a chat from Telegram Desktop as JSON (result.json) or HTML and upload it in <b>AI Assistant → Import history</b>. Import is idempotent.',
      'Imported messages live in SQLite and are not removed by the 30-day cleanup, but count toward the 100 MB cache limit.'
    ])) +
    h('Security & access', table([
      ['Owner whitelist', 'Only IDs/usernames from <code>allowed_user_ids</code> / <code>allowed_usernames</code>. Other bot messages are dropped without storing text or IDs.'],
      ['Secrets', 'Bot tokens, AI API keys and GitHub tokens are encrypted in the DB and never returned by the API or logged.'],
      ['Audit', 'Administrative actions and security events are written to <b>Audit</b>.'],
      ['Media cache', 'Incoming photos and image documents are cached in data/media within cache_limit_mb and removed with deleted messages and retention.'],
      ['Public access', 'Panel and MCP listen on loopback/LAN by default. External access needs OAuth/TLS or a reverse proxy; do not expose ports directly to the internet.'],
    ])) +
    h('Docker & updates', steps([
      'Default panel: <code>http://127.0.0.1:8787</code>, MCP HTTP: <code>http://127.0.0.1:8788</code>. Address and ports are set in the config and compose file.',
      'Start from the repo root: <code>docker compose up -d --build</code>. For a home server use <code>compose.home.yaml</code> or <code>compose.home.local.yaml</code>.',
      'Resource limits come from the compose file: the base <code>compose.yaml</code> allows 256 MB, <code>compose.home.yaml</code> gives 1 GB to the gateway and 64 MB to the relay.',
      'Data and SQLite live in the <code>gateway-data</code> volume; back up <code>gateway.db</code> before updating.',
      'After an update: <code>docker compose -f compose.home.yaml up -d --build</code> and check <code>docker compose -f compose.home.yaml logs -f --tail=200</code>.',
      'The first administrator is created on the login screen; credentials are not stored in plain text in the repository.'
    ])) +
    h('Common issues', table([
      ['Bot does not see a chat', 'Telegram Bot API does not expose the chat list. A message must arrive after connecting; for groups turn off Group Privacy in BotFather.'],
      ['Bot does not reply in a group', 'Make sure the group connection is approved in the UI, the bot is in the group and privacy mode is off.'],
      ['AI assistant inactive', 'Check: AI module enabled, provider saved, API key set, model selected, connection test successful.'],
      ['Panel unreachable over LAN', 'Check port 8787, <code>allowed_origins</code> and that the container is running: <code>docker ps</code>.'],
      ['AI replies missing in Delivery', 'Open the Sent tab: it includes both outbox messages and sent AI drafts. Pending items are under Needs decision and Queue.'],
    ]));
}
