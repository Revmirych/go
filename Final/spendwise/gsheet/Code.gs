/**
 * Spendwise × Google Sheets — UI-слой поверх HTTP-шлюза Spendwise.
 *
 * Скрипт привязан к таблице (Extensions → Apps Script) и даёт меню «Spendwise»:
 *   • Вход (проверить API)          — логин по EMAIL/PASSWORD, токен кэшируется;
 *   • Отправить транзакции          — POST /api/transactions для новых строк;
 *   • Отправить бюджеты             — POST /api/budgets (создание/обновление);
 *   • Обновить отчёт                — GET /api/reports/summary → лист Report;
 *   • Экспорт CSV в лист            — GET /api/transactions/export.csv;
 *   • Настроить листы (setup)       — создание и оформление четырёх листов.
 *
 * Настройки хранятся в свойствах скрипта (PropertiesService.getScriptProperties):
 *   API_URL  — публичный адрес шлюза, например https://xxxx.ngrok-free.app
 *   EMAIL    — e-mail пользователя Spendwise
 *   PASSWORD — пароль пользователя Spendwise
 *
 * JWT кэшируется в свойствах пользователя (PropertiesService.getUserProperties)
 * под ключом SPENDWISE_TOKEN вместе со сроком действия SPENDWISE_TOKEN_EXPIRES_AT,
 * поэтому вход выполняется один раз, а при 401 — автоматически повторяется.
 *
 * Синтаксис сознательно ES5 (var/function, без стрелок, шаблонных строк и fetch),
 * чтобы код одинаково работал в старом и новом редакторе Apps Script.
 */

// ---------------------------------------------------------------------------
// Константы: имена листов, ключи свойств, цвета.
// ---------------------------------------------------------------------------

var SHEET_TRANSACTIONS = 'Transactions';
var SHEET_BUDGETS = 'Budgets';
var SHEET_REPORT = 'Report';
var SHEET_SETTINGS = 'Settings';
var SHEET_CSV_EXPORT = 'CSV Export';

var PROP_API_URL = 'API_URL';
var PROP_EMAIL = 'EMAIL';
var PROP_PASSWORD = 'PASSWORD';

var TOKEN_KEY = 'SPENDWISE_TOKEN';
var TOKEN_EXPIRES_KEY = 'SPENDWISE_TOKEN_EXPIRES_AT';

var COLOR_HEADER_BG = '#1f3864';
var COLOR_HEADER_FG = '#ffffff';
var COLOR_TOTAL_BG = '#e8f0fe';
var COLOR_EXCEEDED_BG = '#fce8e6';
var COLOR_OK = '#0f9d58';
var COLOR_ERROR = '#d93025';
var COLOR_WARN = '#b26a00';

// Запас в миллисекундах: токен, который истечёт в ближайшую минуту, не используем.
var TOKEN_SAFETY_MS = 60000;

// Статусы, при которых строка считается уже обработанной и пропускается.
var DONE_TRANSACTION_STATUSES = ['OK', 'REJECTED'];
var DONE_BUDGET_STATUSES = ['CREATED', 'UPDATED'];

// ---------------------------------------------------------------------------
// Публичные функции. Именно они вызываются из меню и из редактора.
// ---------------------------------------------------------------------------

/**
 * Создаёт пользовательское меню «Spendwise» при открытии таблицы.
 * Простая встроенная точка входа Apps Script (устанавливается автоматически).
 */
function onOpen() {
  try {
    SpreadsheetApp.getUi()
      .createMenu('Spendwise')
      .addItem('Вход (проверить API)', 'verifyLogin')
      .addItem('Отправить транзакции', 'sendTransactions')
      .addItem('Отправить бюджеты', 'sendBudgets')
      .addItem('Обновить отчёт', 'refreshReport')
      .addItem('Экспорт CSV в лист', 'exportCsvToSheet')
      .addSeparator()
      .addItem('Настроить листы (setup)', 'setupSheets')
      .addToUi();
  } catch (e) {
    console.log('onOpen: не удалось построить меню: ' + e);
  }
}

/**
 * Сохраняет настройки в свойствах скрипта.
 *
 * Варианты вызова:
 *   setConfig('https://xxxx.ngrok-free.app', 'user@example.com', 'пароль');
 *   setConfig();  // спросит все три значения диалогами (только из таблицы)
 *
 * Повторный вызов без аргументов меняет только заполненные поля; пустой ответ
 * означает «оставить как было». После сохранения кэш токена сбрасывается.
 */
function setConfig(apiUrl, email, password) {
  try {
    var props = PropertiesService.getScriptProperties();
    var updated = {};

    if (apiUrl) {
      updated[PROP_API_URL] = String(apiUrl).trim();
    }
    if (email) {
      updated[PROP_EMAIL] = String(email).trim();
    }
    if (password) {
      updated[PROP_PASSWORD] = String(password);
    }

    // Аргументов нет — спрашиваем значения диалогами, как это делает пользователь.
    if (!apiUrl && !email && !password) {
      var prompted = askConfigValues_(props);
      if (prompted === null) {
        return null; // пользователь нажал «Отмена»
      }
      updated = prompted;
    }

    var url = updated[PROP_API_URL];
    if (url) {
      if (!/^https?:\/\//i.test(url)) {
        alert_('Spendwise: настройка', 'API_URL должен начинаться с http:// или https://');
        return null;
      }
      updated[PROP_API_URL] = normalizeUrl_(url);
    }
    if (updated[PROP_PASSWORD] && updated[PROP_PASSWORD].length < 8) {
      alert_('Spendwise: настройка', 'Пароль Spendwise должен быть не короче 8 символов.');
      return null;
    }

    var saved = [];
    for (var key in updated) {
      if (Object.prototype.hasOwnProperty.call(updated, key) && updated[key]) {
        props.setProperty(key, updated[key]);
        saved.push(key);
      }
    }

    if (saved.length === 0) {
      alert_('Spendwise: настройка', 'Ничего не сохранено — все поля пустые.');
      return null;
    }

    // Старый токен мог быть выдан под другим пользователем или адресом.
    clearToken_();
    console.log('setConfig: сохранены свойства ' + saved.join(', '));

    var message = 'Сохранено: ' + saved.join(', ') + '.\nТеперь выполните «Вход (проверить API)».';
    alert_('Spendwise: настройка', message);
    return saved;
  } catch (e) {
    fail_('Настройка', e);
    return null;
  }
}

/**
 * Создаёт (или дооформляет) четыре листа: Transactions, Budgets, Report, Settings.
 * Вызывается вручную один раз после вставки кода; повторный вызов безопасен.
 */
function setupSheets() {
  try {
    var ss = SpreadsheetApp.getActiveSpreadsheet();
    if (!ss) {
      throw new Error('Скрипт не привязан к таблице. Откройте таблицу → Extensions → Apps Script.');
    }

    setupTransactionsSheet_(getOrCreateSheet_(ss, SHEET_TRANSACTIONS));
    setupBudgetsSheet_(getOrCreateSheet_(ss, SHEET_BUDGETS));
    setupReportSheet_(getOrCreateSheet_(ss, SHEET_REPORT));
    setupSettingsSheet_(getOrCreateSheet_(ss, SHEET_SETTINGS), ss);

    console.log('setupSheets: листы готовы');

    var message = 'Готово. Созданы/оформлены листы:\n'
      + '  • ' + SHEET_TRANSACTIONS + ' — строки расходов и доходов;\n'
      + '  • ' + SHEET_BUDGETS + ' — лимиты по категориям и месяцам;\n'
      + '  • ' + SHEET_REPORT + ' — сюда пишется отчёт;\n'
      + '  • ' + SHEET_SETTINGS + ' — подсказки и текущие настройки.\n\n'
      + 'Дальше: заполните API_URL/EMAIL/PASSWORD в свойствах скрипта и нажмите «Вход (проверить API)».';
    alert_('Spendwise: setup', message);
    return true;
  } catch (e) {
    fail_('Настройка листов', e);
    return null;
  }
}

/**
 * Проверка доступности шлюза: GET /ping без авторизации.
 * Полезно до настройки EMAIL/PASSWORD — endpoint публичный.
 */
function testApi() {
  try {
    var cfg = getConfig_();
    var response = UrlFetchApp.fetch(cfg.apiUrl + '/ping', {
      method: 'get',
      muteHttpExceptions: true
    });

    var code = response.getResponseCode();
    var text = response.getContentText() || '';
    var data = null;
    try {
      data = JSON.parse(text);
    } catch (parseError) {
      data = null;
    }

    var message = 'GET ' + cfg.apiUrl + '/ping → HTTP ' + code;
    if (data) {
      message += '\nstatus: ' + data.status
        + '\nservice: ' + data.service
        + '\nversion: ' + data.version
        + '\ntime: ' + data.time;
    } else {
      message += '\n' + String(text).slice(0, 400);
    }

    console.log('testApi: ' + message);
    alert_('Spendwise: проверка API', message);
    return data;
  } catch (e) {
    fail_('Проверка API', e);
    return null;
  }
}

/**
 * Пункт меню «Вход (проверить API)»: принудительный логин + GET /api/auth/me.
 * Показывает, что токен сохранён и принимается шлюзом.
 */
function verifyLogin() {
  try {
    clearToken_();
    login_();
    var res = apiRequest('GET', '/api/auth/me');

    var message = 'Токен получен и сохранён в свойствах пользователя.';
    if (res.ok && res.data && res.data.user) {
      message += '\nПользователь: ' + res.data.user.email;
      if (res.data.user.name) {
        message += ' (' + res.data.user.name + ')';
      }
    } else {
      message += '\nПроверка /api/auth/me: HTTP ' + res.code + ' — ' + res.message;
    }

    var expiresAt = Number(PropertiesService.getUserProperties().getProperty(TOKEN_EXPIRES_KEY) || 0);
    if (expiresAt > 0) {
      message += '\nДействует до (UTC): ' + new Date(expiresAt).toISOString();
    }

    console.log('verifyLogin: ' + message);
    alert_('Spendwise: вход', message);
    return message;
  } catch (e) {
    fail_('Проверка входа', e);
    return null;
  }
}

/**
 * Отправляет строки листа Transactions, у которых заполнена дата и статус
 * пустой (или не OK/rejected). Одна плохая строка не останавливает остальные:
 * для каждой пишется свой статус и человекочитаемое сообщение.
 *
 * Колонки: A date | B category | C amount | D description | E kind |
 *          F source | G status | H message
 */
function sendTransactions() {
  try {
    var sheet = SpreadsheetApp.getActiveSpreadsheet().getSheetByName(SHEET_TRANSACTIONS);
    if (!sheet) {
      alert_('Spendwise: транзакции', 'Лист Transactions не найден. Запустите «Настроить листы (setup)».');
      return null;
    }

    var lastRow = sheet.getLastRow();
    if (lastRow < 2) {
      alert_('Spendwise: транзакции', 'На листе Transactions нет строк для отправки.');
      return null;
    }

    var values = sheet.getRange(2, 1, lastRow - 1, 8).getValues();
    var out = [];       // значения для колонок F:H
    var colored = [];   // строки, которым нужно покрасить статус
    var stats = { total: 0, ok: 0, rejected: 0, invalid: 0, failed: 0, skipped: 0 };

    for (var i = 0; i < values.length; i++) {
      var row = values[i];
      var outRow = [row[5], row[6], row[7]];
      var existingStatus = String(row[6] === null || row[6] === undefined ? '' : row[6]).trim();

      // Пустая дата — это черновик, его не отправляем.
      if (isEmpty_(row[0])) {
        stats.skipped++;
        out.push(outRow);
        continue;
      }
      // Уже обработанные строки повторно не отправляем.
      if (indexOfUpper_(DONE_TRANSACTION_STATUSES, existingStatus) >= 0) {
        stats.skipped++;
        out.push(outRow);
        continue;
      }

      stats.total++;

      var status = '';
      var message = '';

      try {
        var date = toIsoDate_(row[0]);
        var category = String(row[1] === null || row[1] === undefined ? '' : row[1]).trim();
        var amount = parseAmount_(row[2]);
        var description = String(row[3] === null || row[3] === undefined ? '' : row[3]).trim();
        var kind = String(row[4] === null || row[4] === undefined ? '' : row[4]).trim().toLowerCase();

        if (!kind) {
          kind = 'expense'; // по умолчанию расход
        }

        // Локальная проверка: экономит запросы и даёт понятные сообщения.
        if (!date) {
          status = 'invalid';
          message = 'дата не распознана: «' + cellText_(row[0]) + '», нужен формат YYYY-MM-DD';
          stats.invalid++;
        } else if (!category) {
          status = 'invalid';
          message = 'не заполнена категория (колонка B)';
          stats.invalid++;
        } else if (amount === null || amount <= 0) {
          status = 'invalid';
          message = 'сумма должна быть числом больше 0 (колонка C)';
          stats.invalid++;
        } else if (kind !== 'expense' && kind !== 'income') {
          status = 'invalid';
          message = 'kind должен быть expense или income, получено «' + kind + '»';
          stats.invalid++;
        } else {
          var payload = {
            amount: amount,
            category: category,
            description: description,
            date: date,
            kind: kind,
            source: 'sheets'
          };

          var res = apiRequest('POST', '/api/transactions', payload);

          if (res.ok) {
            status = 'OK';
            outRow[0] = 'sheets'; // источник транзакции
            message = 'проведена';
            var budgetStatus = res.data ? res.data.budget_status : null;
            if (budgetStatus && budgetStatus.has_budget) {
              message += '; бюджет ' + formatMoney_(budgetStatus.spent)
                + ' из ' + formatMoney_(budgetStatus.limit)
                + ' (' + formatPercent_(budgetStatus.usage_percent) + ')';
            }
            stats.ok++;
          } else if (res.code === 409 && res.error && res.error.code === 'budget_exceeded') {
            status = 'budget_exceeded';
            message = res.message;
            stats.rejected++;
          } else if (res.code === 400) {
            status = 'invalid';
            message = res.message;
            stats.invalid++;
          } else {
            status = String(res.code);
            message = res.message;
            stats.failed++;
          }
        }
      } catch (rowError) {
        // Сетевая ошибка или исключение: помечаем строку и идём дальше.
        status = 'error';
        message = 'исключение: ' + errorText_(rowError);
        stats.failed++;
        console.log('sendTransactions: строка ' + (i + 2) + ': ' + errorText_(rowError));
      }

      outRow[1] = status;
      outRow[2] = message;
      out.push(outRow);
      colored.push({ row: i + 2, status: status });
    }

    if (out.length > 0) {
      sheet.getRange(2, 6, out.length, 3).setValues(out);
    }

    // Красим статусы: зелёный — успех, красный — превышение бюджета, янтарный — остальное.
    for (var c = 0; c < colored.length; c++) {
      var cell = sheet.getRange(colored[c].row, 7);
      if (colored[c].status === 'OK') {
        cell.setFontColor(COLOR_OK);
      } else if (colored[c].status === 'budget_exceeded') {
        cell.setFontColor(COLOR_ERROR).setFontWeight('bold');
      } else {
        cell.setFontColor(COLOR_WARN);
      }
    }

    var summary = 'Обработано строк: ' + stats.total + ' из ' + values.length + '.\n'
      + 'Успешно: ' + stats.ok + '\n'
      + 'Превышение бюджета (409): ' + stats.rejected + '\n'
      + 'Отклонено проверкой (400/локально): ' + stats.invalid + '\n'
      + 'Прочие ошибки: ' + stats.failed + '\n'
      + 'Пропущено (нет даты или уже отправлено): ' + stats.skipped + '.';

    console.log('sendTransactions: ' + summary);
    alert_('Spendwise: транзакции', summary);
    return stats;
  } catch (e) {
    fail_('Отправка транзакций', e);
    return null;
  }
}

/**
 * Отправляет строки листа Budgets: POST /api/budgets.
 * Период по умолчанию — текущий месяц. Пустой статус = строка к отправке;
 * created/updated пропускаются, ошибки можно переотправить.
 *
 * Колонки: A period | B category | C amount | D status | E message
 */
function sendBudgets() {
  try {
    var sheet = SpreadsheetApp.getActiveSpreadsheet().getSheetByName(SHEET_BUDGETS);
    if (!sheet) {
      alert_('Spendwise: бюджеты', 'Лист Budgets не найден. Запустите «Настроить листы (setup)».');
      return null;
    }

    var lastRow = sheet.getLastRow();
    if (lastRow < 2) {
      alert_('Spendwise: бюджеты', 'На листе Budgets нет строк для отправки.');
      return null;
    }

    var values = sheet.getRange(2, 1, lastRow - 1, 5).getValues();
    var out = [];
    var colored = [];
    var stats = { total: 0, created: 0, updated: 0, failed: 0, skipped: 0 };
    var currentPeriod = toPeriod_(new Date());

    for (var i = 0; i < values.length; i++) {
      var row = values[i];
      var outRow = [row[3], row[4]];
      var existingStatus = String(row[3] === null || row[3] === undefined ? '' : row[3]).trim();

      // Категория обязательна; полностью пустую строку пропускаем молча.
      if (isEmpty_(row[1]) && isEmpty_(row[2])) {
        stats.skipped++;
        out.push(outRow);
        continue;
      }
      if (indexOfUpper_(DONE_BUDGET_STATUSES, existingStatus) >= 0) {
        stats.skipped++;
        out.push(outRow);
        continue;
      }

      stats.total++;

      var status = '';
      var message = '';

      try {
        var period = isEmpty_(row[0]) ? currentPeriod : toPeriod_(row[0]);
        var category = String(row[1] === null || row[1] === undefined ? '' : row[1]).trim();
        var amount = parseAmount_(row[2]);

        if (!period) {
          status = 'error';
          message = 'период не распознан: «' + cellText_(row[0]) + '», нужен формат YYYY-MM';
          stats.failed++;
        } else if (!category) {
          status = 'error';
          message = 'не заполнена категория (колонка B)';
          stats.failed++;
        } else if (amount === null || amount <= 0) {
          status = 'error';
          message = 'лимит должен быть числом больше 0 (колонка C)';
          stats.failed++;
        } else {
          var payload = { category: category, period: period, amount: amount };
          var res = apiRequest('POST', '/api/budgets', payload);

          if (res.ok) {
            var created = res.data ? res.data.created === true : res.code === 201;
            status = created ? 'created' : 'updated';
            var budget = res.data ? res.data.budget : null;
            message = (created ? 'создан' : 'обновлён') + ': ' + period + ', лимит ' + formatMoney_(amount);
            if (budget) {
              message += ', потрачено ' + formatMoney_(budget.spent)
                + ' (' + formatPercent_(budget.usage_percent) + ')';
            }
            if (created) {
              stats.created++;
            } else {
              stats.updated++;
            }
          } else {
            // Любой отказ API — статус error; причина (HTTP-код и код шлюза) в сообщении.
            status = 'error';
            message = 'HTTP ' + res.code + (res.error && res.error.code ? ' ' + res.error.code : '')
              + ': ' + res.message;
            stats.failed++;
          }
        }
      } catch (rowError) {
        status = 'error';
        message = 'исключение: ' + errorText_(rowError);
        stats.failed++;
        console.log('sendBudgets: строка ' + (i + 2) + ': ' + errorText_(rowError));
      }

      outRow[0] = status;
      outRow[1] = message;
      out.push(outRow);
      colored.push({ row: i + 2, status: status });
    }

    if (out.length > 0) {
      sheet.getRange(2, 4, out.length, 2).setValues(out);
    }

    for (var c = 0; c < colored.length; c++) {
      var cell = sheet.getRange(colored[c].row, 4);
      if (colored[c].status === 'created' || colored[c].status === 'updated') {
        cell.setFontColor(COLOR_OK);
      } else {
        cell.setFontColor(COLOR_WARN);
      }
    }

    var summary = 'Обработано строк: ' + stats.total + ' из ' + values.length + '.\n'
      + 'Создано: ' + stats.created + '\n'
      + 'Обновлено: ' + stats.updated + '\n'
      + 'Ошибок: ' + stats.failed + '\n'
      + 'Пропущено (пустые или уже отправленные): ' + stats.skipped + '.';

    console.log('sendBudgets: ' + summary);
    alert_('Spendwise: бюджеты', summary);
    return stats;
  } catch (e) {
    fail_('Отправка бюджетов', e);
    return null;
  }
}

/**
 * Запрашивает сводный отчёт и перерисовывает лист Report:
 * шапку (период, расходы, доходы, бюджет, кэш), таблицу категорий и строку ИТОГО.
 */
function refreshReport() {
  try {
    var bounds = monthBounds_();
    var range = askRange_('Spendwise: обновить отчёт', bounds.from, bounds.to);
    if (!range) {
      return null; // отмена
    }

    var path = '/api/reports/summary?from=' + encodeURIComponent(range.from)
      + '&to=' + encodeURIComponent(range.to)
      + '&refresh=true';
    var res = apiRequest('GET', path);

    if (!res.ok) {
      alert_('Spendwise: отчёт', 'Не удалось получить отчёт (HTTP ' + res.code + ').\n' + res.message);
      return null;
    }

    var data = res.data || {};
    var categories = data.categories || [];
    var currency = data.currency || 'RUB';
    var moneyFormat = moneyFormat_(currency);

    var sheet = SpreadsheetApp.getActiveSpreadsheet().getSheetByName(SHEET_REPORT);
    if (!sheet) {
      alert_('Spendwise: отчёт', 'Лист Report не найден. Запустите «Настроить листы (setup)».');
      return null;
    }
    sheet.clear();

    // --- Шапка отчёта -------------------------------------------------------
    var cache = headerValue_(res.headers, 'X-Cache');
    if (!cache) {
      cache = data.cached ? 'HIT' : 'MISS';
    }

    var totalSpent = toNumber_(data.total_spent);
    var totalIncome = toNumber_(data.total_income);
    var budgetLimit = toNumber_(data.budget ? data.budget.limit : 0);
    var budgetSpent = toNumber_(data.budget ? data.budget.spent : 0);
    var budgetUsage = toNumber_(data.budget ? data.budget.usage_percent : 0);

    var rows = [];
    rows.push(['Spendwise — отчёт по расходам', '', '', '', '', '', '']);
    rows.push(['Период', dateOnly_(data.from) + ' — ' + dateOnly_(data.to), '', '', '', '', '']);
    rows.push(['Всего расходов', totalSpent, '', '', '', '', '']);
    rows.push(['Доходы', totalIncome, '', '', '', '', '']);
    rows.push(['Лимит бюджета', budgetLimit, '', '', '', '', '']);
    rows.push(['Потрачено по бюджету', budgetSpent, '', '', '', '', '']);
    rows.push(['Использование бюджета, %', budgetUsage, '', '', '', '', '']);
    rows.push(['Кэш', cache, '', '', '', '', '']);
    rows.push(['Сформирован', formatDateTime_(data.generated_at), '', '', '', '', '']);
    rows.push(['', '', '', '', '', '', '']);

    // --- Таблица категорий --------------------------------------------------
    var tableHeaderRow = 11;
    rows.push(['Категория', 'Расход', 'Лимит', 'Остаток', 'Использовано, %', 'Превышен', 'Кол-во']);

    var exceededRows = [];
    for (var i = 0; i < categories.length; i++) {
      var item = categories[i];
      var exceeded = item.exceeded === true;
      rows.push([
        item.category || '',
        toNumber_(item.spent),
        toNumber_(item.limit),
        toNumber_(item.remaining),
        toNumber_(item.usage_percent),
        exceeded ? 'да' : '',
        toNumber_(item.transactions_count)
      ]);
      if (exceeded) {
        exceededRows.push(tableHeaderRow + 1 + i);
      }
    }

    if (categories.length === 0) {
      rows.push(['Нет данных за период', '', '', '', '', '', '']);
    }

    // --- Строка ИТОГО -------------------------------------------------------
    var totalRow = tableHeaderRow + 1 + (categories.length > 0 ? categories.length : 1);
    var totalExceeded = budgetLimit > 0 && totalSpent > budgetLimit;
    rows.push([
      'ИТОГО',
      totalSpent,
      budgetLimit,
      budgetLimit - totalSpent,
      budgetUsage,
      totalExceeded ? 'да' : '',
      toNumber_(data.transactions_count)
    ]);

    sheet.getRange(1, 1, rows.length, 7).setValues(rows);

    // --- Оформление ---------------------------------------------------------
    sheet.getRange(1, 1).setFontSize(14).setFontWeight('bold');
    sheet.getRange(2, 1, 8, 1).setFontWeight('bold');   // подписи шапки
    sheet.getRange(3, 2, 4, 1).setNumberFormat(moneyFormat); // расходы, доходы, лимит, потрачено
    sheet.getRange(7, 2).setNumberFormat('0.0"%"'); // Использование бюджета, %

    sheet.getRange(tableHeaderRow, 1, 1, 7)
      .setFontWeight('bold')
      .setBackground(COLOR_HEADER_BG)
      .setFontColor(COLOR_HEADER_FG);

    if (categories.length > 0) {
      sheet.getRange(tableHeaderRow + 1, 2, categories.length, 3).setNumberFormat(moneyFormat);
      sheet.getRange(tableHeaderRow + 1, 5, categories.length, 1).setNumberFormat('0.0"%"');
    }

    // Превышенные категории подсвечиваем.
    for (var r = 0; r < exceededRows.length; r++) {
      sheet.getRange(exceededRows[r], 1, 1, 7)
        .setBackground(COLOR_EXCEEDED_BG)
        .setFontColor(COLOR_ERROR);
    }

    // ИТОГО — жирным и с подложкой.
    sheet.getRange(totalRow, 1, 1, 7).setFontWeight('bold').setBackground(COLOR_TOTAL_BG);
    sheet.getRange(totalRow, 2, 1, 3).setNumberFormat(moneyFormat);
    sheet.getRange(totalRow, 5).setNumberFormat('0.0"%"');

    var widths = [220, 130, 130, 130, 150, 110, 90];
    for (var w = 0; w < widths.length; w++) {
      sheet.setColumnWidth(w + 1, widths[w]);
    }
    sheet.getRange(1, 1, rows.length, 7).setVerticalAlignment('top');

    var summary = 'Отчёт обновлён за ' + dateOnly_(data.from) + ' — ' + dateOnly_(data.to) + '.\n'
      + 'Всего расходов: ' + formatMoney_(totalSpent) + '\n'
      + 'Категорий: ' + categories.length + '\n'
      + 'Кэш: ' + cache;

    console.log('refreshReport: ' + summary);
    alert_('Spendwise: отчёт', summary);
    return data;
  } catch (e) {
    fail_('Обновление отчёта', e);
    return null;
  }
}

/**
 * Выгружает CSV транзакций за период и раскладывает его на листе «CSV Export».
 * CSV приходит с сервера строкой (Content-Type text/csv), поэтому JSON здесь не нужен.
 */
function exportCsvToSheet() {
  try {
    var bounds = monthBounds_();
    var range = askRange_('Spendwise: экспорт CSV', bounds.from, bounds.to);
    if (!range) {
      return null;
    }

    var path = '/api/transactions/export.csv?from=' + encodeURIComponent(range.from)
      + '&to=' + encodeURIComponent(range.to);
    var res = apiRequest('GET', path);

    if (!res.ok) {
      alert_('Spendwise: экспорт', 'Не удалось выгрузить CSV (HTTP ' + res.code + ').\n' + res.message);
      return null;
    }

    var csv = String(res.text || '').replace(/^\uFEFF/, ''); // убираем BOM
    if (!csv.replace(/\s/g, '')) {
      alert_('Spendwise: экспорт', 'За период ' + range.from + ' — ' + range.to + ' транзакций нет.');
      return null;
    }

    var matrix = Utilities.parseCsv(csv, ',');
    if (!matrix || matrix.length === 0) {
      alert_('Spendwise: экспорт', 'CSV пуст.');
      return null;
    }

    // Колонка amount (D, индекс 3) приходит строкой — превращаем в число,
    // чтобы в таблице работали суммы и числовой формат.
    for (var i = 1; i < matrix.length; i++) {
      if (matrix[i] && matrix[i].length > 3) {
        matrix[i][3] = toNumberOrText_(matrix[i][3]);
      }
    }

    var ss = SpreadsheetApp.getActiveSpreadsheet();
    var sheet = getOrCreateSheet_(ss, SHEET_CSV_EXPORT);
    sheet.clear();

    var columns = matrix[0].length;
    sheet.getRange(1, 1, matrix.length, columns).setValues(matrix);
    styleHeader_(sheet, columns);
    sheet.setFrozenRows(1);
    sheet.getRange('D2:D').setNumberFormat('#,##0.00');
    sheet.getRange('E2:E').setWrap(true);

    var widths = [110, 180, 100, 120, 420];
    for (var w = 0; w < widths.length && w < columns; w++) {
      sheet.setColumnWidth(w + 1, widths[w]);
    }

    var dataRows = matrix.length - 1;
    var summary = 'Экспортировано строк: ' + dataRows + ' за ' + range.from + ' — ' + range.to + '.';
    console.log('exportCsvToSheet: ' + summary);
    alert_('Spendwise: экспорт', summary);
    return dataRows;
  } catch (e) {
    fail_('Экспорт CSV', e);
    return null;
  }
}

/**
 * Единая точка обращения к API Spendwise.
 *
 * Добавляет Authorization: Bearer <JWT>, при 401 один раз перелогинивается и
 * повторяет запрос. Ошибки разбираются из конверта {"error":{code,message,details}}.
 *
 * @param {string} method      HTTP-метод ('GET', 'POST', ...).
 * @param {string} path        Путь относительно API_URL, например '/api/transactions'.
 * @param {Object|string|null} payload Тело: объект (станет JSON) или готовая строка.
 * @param {string} [contentType] Content-Type, по умолчанию application/json.
 * @return {Object} { ok, code, data, text, headers, error, message }
 */
function apiRequest(method, path, payload, contentType) {
  var cfg = getConfig_();
  var verb = String(method || 'get').toUpperCase();
  var url = cfg.apiUrl + (path.charAt(0) === '/' ? path : '/' + path);
  var type = contentType || 'application/json';

  var token = getToken_(false);
  var response = fetch_(url, verb, payload, type, token);

  // 401 — токен истёк или отозван: сбрасываем кэш, логинимся и пробуем ещё раз.
  if (response.getResponseCode() === 401) {
    console.log('apiRequest: 401 на ' + verb + ' ' + path + ' — обновляем токен и повторяем');
    clearToken_();
    token = login_();
    response = fetch_(url, verb, payload, type, token);
  }

  return buildResult_(response);
}

// ---------------------------------------------------------------------------
// Настройки и авторизация.
// ---------------------------------------------------------------------------

/**
 * Читает и проверяет конфигурацию из свойств скрипта.
 * Без API_URL работать невозможно, поэтому здесь сразу понятная ошибка.
 */
function getConfig_() {
  var props = PropertiesService.getScriptProperties();
  var apiUrl = normalizeUrl_(props.getProperty(PROP_API_URL) || '');
  if (!apiUrl) {
    throw new Error('Не задан API_URL. Выполните setConfig() или задайте свойства скрипта API_URL/EMAIL/PASSWORD.');
  }
  if (!/^https?:\/\//i.test(apiUrl)) {
    throw new Error('API_URL должен начинаться с http:// или https:// (сейчас: ' + apiUrl + ').');
  }
  return {
    apiUrl: apiUrl,
    email: String(props.getProperty(PROP_EMAIL) || '').trim(),
    password: String(props.getProperty(PROP_PASSWORD) || '')
  };
}

/** Убирает пробелы по краям и завершающие слэши: 'https://x/' → 'https://x'. */
function normalizeUrl_(url) {
  var value = String(url || '').trim();
  while (value.length > 0 && value.charAt(value.length - 1) === '/') {
    value = value.slice(0, value.length - 1);
  }
  return value;
}

/** Диалоги ввода API_URL/EMAIL/PASSWORD. Возвращает объект изменений или null при отмене. */
function askConfigValues_(props) {
  var ui = SpreadsheetApp.getUi();
  var out = {};

  var api = ui.prompt(
    'Spendwise: API_URL',
    'Публичный адрес шлюза, например https://abcd-1234.ngrok-free.app\n'
      + 'Сейчас: ' + (props.getProperty(PROP_API_URL) || 'не задан') + '\n'
      + 'Оставьте поле пустым, чтобы не менять.',
    ui.ButtonSet.OK_CANCEL
  );
  if (api.getSelectedButton() !== ui.Button.OK) {
    return null;
  }
  var apiValue = String(api.getResponseText() || '').trim();
  if (apiValue) {
    out[PROP_API_URL] = apiValue;
  }

  var mail = ui.prompt(
    'Spendwise: EMAIL',
    'E-mail пользователя Spendwise.\nСейчас: ' + (props.getProperty(PROP_EMAIL) || 'не задан') + '\n'
      + 'Оставьте поле пустым, чтобы не менять.',
    ui.ButtonSet.OK_CANCEL
  );
  if (mail.getSelectedButton() !== ui.Button.OK) {
    return null;
  }
  var mailValue = String(mail.getResponseText() || '').trim();
  if (mailValue) {
    out[PROP_EMAIL] = mailValue;
  }

  var pass = ui.prompt(
    'Spendwise: PASSWORD',
    'Пароль пользователя Spendwise (не короче 8 символов).\n'
      + 'Значение хранится в свойствах скрипта и не попадает в таблицу.\n'
      + 'Оставьте поле пустым, чтобы не менять.',
    ui.ButtonSet.OK_CANCEL
  );
  if (pass.getSelectedButton() !== ui.Button.OK) {
    return null;
  }
  var passValue = String(pass.getResponseText() || '');
  if (passValue) {
    out[PROP_PASSWORD] = passValue;
  }

  return out;
}

/**
 * Логин: POST /api/auth/login и сохранение JWT в свойствах пользователя.
 * Возвращает access_token.
 */
function login_() {
  var cfg = getConfig_();
  if (!cfg.email || !cfg.password) {
    throw new Error('Не заданы EMAIL и PASSWORD. Выполните setConfig() или заполните свойства скрипта.');
  }

  var response = UrlFetchApp.fetch(cfg.apiUrl + '/api/auth/login', {
    method: 'post',
    contentType: 'application/json',
    payload: JSON.stringify({ email: cfg.email, password: cfg.password }),
    muteHttpExceptions: true
  });

  var code = response.getResponseCode();
  var text = response.getContentText() || '';
  var data = null;
  try {
    data = JSON.parse(text);
  } catch (parseError) {
    data = null;
  }

  if (code !== 200 || !data || !data.access_token) {
    var failure = errorFrom_(data, code, text);
    throw new Error('Не удалось войти (HTTP ' + code + ', ' + failure.code + '): ' + failure.message);
  }

  var expiresIn = Number(data.expires_in) || 0;
  var expiresAt = expiresIn > 0 ? Date.now() + expiresIn * 1000 : Date.now() + 5 * 60 * 1000;

  var cache = PropertiesService.getUserProperties();
  cache.setProperty(TOKEN_KEY, String(data.access_token));
  cache.setProperty(TOKEN_EXPIRES_KEY, String(expiresAt));

  console.log('login_: вход выполнен, токен действует до ' + new Date(expiresAt).toISOString());
  return String(data.access_token);
}

/**
 * Возвращает валидный токен: из кэша, если он ещё жив, иначе логинится заново.
 * force=true принудительно выполняет новый вход.
 */
function getToken_(force) {
  if (!force) {
    var cache = PropertiesService.getUserProperties();
    var token = cache.getProperty(TOKEN_KEY);
    var expiresAt = Number(cache.getProperty(TOKEN_EXPIRES_KEY) || 0);
    if (token && expiresAt > Date.now() + TOKEN_SAFETY_MS) {
      return token;
    }
  }
  return login_();
}

/** Сбрасывает кэш токена (перед повторным входом или после смены настроек). */
function clearToken_() {
  var cache = PropertiesService.getUserProperties();
  cache.deleteProperty(TOKEN_KEY);
  cache.deleteProperty(TOKEN_EXPIRES_KEY);
}

/** Низкоуровневый запрос через UrlFetchApp: Bearer-токен + muteHttpExceptions. */
function fetch_(url, method, payload, contentType, token) {
  var params = {
    method: method,
    headers: {
      Authorization: 'Bearer ' + token,
      // Явный Accept спасает от HTML-заглушек туннелей вроде ngrok.
      Accept: 'application/json, text/csv, */*'
    },
    muteHttpExceptions: true,
    followRedirects: true
  };

  if (payload !== null && payload !== undefined && payload !== '') {
    params.contentType = contentType;
    params.payload = (typeof payload === 'string') ? payload : JSON.stringify(payload);
  }

  return UrlFetchApp.fetch(url, params);
}

// ---------------------------------------------------------------------------
// Разбор ответов и ошибок.
// ---------------------------------------------------------------------------

/**
 * Приводит HTTP-ответ к удобному виду:
 * { ok, code, data (JSON или null), text, headers, error, message }.
 */
function buildResult_(response) {
  var code = response.getResponseCode();
  var text = response.getContentText() || '';
  var data = null;

  if (text) {
    try {
      data = JSON.parse(text);
    } catch (parseError) {
      data = null; // CSV и прочий не-JSON остаётся в text
    }
  }

  var result = {
    ok: code >= 200 && code < 300,
    code: code,
    data: data,
    text: text,
    headers: response.getAllHeaders() || {},
    error: null,
    message: ''
  };

  if (!result.ok) {
    result.error = errorFrom_(data, code, text);
    result.message = result.error.message;
  }

  return result;
}

/**
 * Разбирает конверт ошибки {"error":{code,message,details}} в читабельный текст.
 * details — карта полей, поэтому склеиваем её как "field: message; ...".
 */
function errorFrom_(data, code, text) {
  var codeName = 'http_' + code;
  var message = '';
  var details = '';
  var detailsDuplicate = false;

  if (data && data.error) {
    if (data.error.code) {
      codeName = String(data.error.code);
    }
    if (data.error.message) {
      message = String(data.error.message);
    }
    if (data.error.details) {
      var parts = [];
      for (var field in data.error.details) {
        if (Object.prototype.hasOwnProperty.call(data.error.details, field)) {
          var value = String(data.error.details[field]);
          parts.push(field + ': ' + value);
          // У validation_error и budget_exceeded текст message уже содержит
          // значения полей — второй раз их не печатаем.
          if (value.length >= 3 && message.indexOf(value) >= 0) {
            detailsDuplicate = true;
          }
        }
      }
      details = parts.join('; ');
    }
  }

  if (!message) {
    var raw = String(text || '').replace(/\s+/g, ' ').trim();
    if (raw && raw.charAt(0) !== '{' && raw.charAt(0) !== '[') {
      message = raw.slice(0, 300); // текстовая ошибка прокси/туннеля
    } else {
      message = 'HTTP ' + code;
    }
  }

  // details дописываем только если они несут новую информацию (например, 404).
  if (details && !detailsDuplicate) {
    message += ' (' + details + ')';
  }

  return { code: codeName, message: message, details: details, status: code };
}

/** Ищет заголовок ответа без учёта регистра (X-Cache → X-Cache), умеет массивы. */
function headerValue_(headers, name) {
  if (!headers) {
    return '';
  }
  var wanted = String(name).toLowerCase();
  for (var key in headers) {
    if (Object.prototype.hasOwnProperty.call(headers, key) && String(key).toLowerCase() === wanted) {
      var value = headers[key];
      if (value instanceof Array) {
        return String(value[0]);
      }
      return String(value);
    }
  }
  return '';
}

// ---------------------------------------------------------------------------
// Листы: создание и оформление.
// ---------------------------------------------------------------------------

/** Возвращает лист по имени или создаёт его. */
function getOrCreateSheet_(ss, name) {
  var sheet = ss.getSheetByName(name);
  if (!sheet) {
    sheet = ss.insertSheet(name);
  }
  return sheet;
}

/** Жирная шапка с тёмным фоном для строки 1. */
function styleHeader_(sheet, columns) {
  sheet.getRange(1, 1, 1, columns)
    .setFontWeight('bold')
    .setBackground(COLOR_HEADER_BG)
    .setFontColor(COLOR_HEADER_FG)
    .setVerticalAlignment('middle')
    .setHorizontalAlignment('left');
}

/** Transactions: date | category | amount | description | kind | source | status | message */
function setupTransactionsSheet_(sheet) {
  var headers = ['date', 'category', 'amount', 'description', 'kind', 'source', 'status', 'message'];
  sheet.getRange(1, 1, 1, headers.length).setValues([headers]);
  styleHeader_(sheet, headers.length);
  sheet.setFrozenRows(1);

  var widths = [110, 150, 110, 280, 90, 90, 160, 420];
  for (var i = 0; i < widths.length; i++) {
    sheet.setColumnWidth(i + 1, widths[i]);
  }

  sheet.getRange('A2:A').setNumberFormat('yyyy-mm-dd');
  sheet.getRange('C2:C').setNumberFormat('#,##0.00');

  // Подсказка для kind: список expense/income, но ввести другое значение можно —
  // тогда строка получит статус invalid и понятное сообщение.
  var kindRule = SpreadsheetApp.newDataValidation()
    .requireValueInList(['expense', 'income'], true)
    .setAllowInvalid(true)
    .build();
  sheet.getRange('E2:E').setDataValidation(kindRule);

  sheet.getRange('D2:D').setWrap(true);
  sheet.getRange('H2:H').setWrap(true);
  sheet.getRange('G2:H').setVerticalAlignment('top');
}

/** Budgets: period | category | amount | status | message */
function setupBudgetsSheet_(sheet) {
  var headers = ['period', 'category', 'amount', 'status', 'message'];
  sheet.getRange(1, 1, 1, headers.length).setValues([headers]);
  styleHeader_(sheet, headers.length);
  sheet.setFrozenRows(1);

  var widths = [110, 180, 120, 140, 440];
  for (var i = 0; i < widths.length; i++) {
    sheet.setColumnWidth(i + 1, widths[i]);
  }

  sheet.getRange('A2:A').setNumberFormat('yyyy-mm');
  sheet.getRange('C2:C').setNumberFormat('#,##0.00');
  sheet.getRange('E2:E').setWrap(true);
  sheet.getRange('D2:E').setVerticalAlignment('top');
}

/** Report: только области вывода; содержимое существующего отчёта не трогаем. */
function setupReportSheet_(sheet) {
  var widths = [220, 130, 130, 130, 150, 110, 90];
  for (var i = 0; i < widths.length; i++) {
    sheet.setColumnWidth(i + 1, widths[i]);
  }
  if (sheet.getLastRow() === 0) {
    sheet.getRange('A1').setValue('Spendwise — отчёт').setFontSize(14).setFontWeight('bold');
    sheet.getRange('A2').setValue('Отчёт ещё не сформирован. Меню Spendwise → «Обновить отчёт».');
  }
}

/** Settings: текущие настройки (пароль маскируется) + краткая инструкция. */
function setupSettingsSheet_(sheet, ss) {
  var props = PropertiesService.getScriptProperties();
  var apiUrl = props.getProperty(PROP_API_URL) || '';
  var email = props.getProperty(PROP_EMAIL) || '';
  var hasPassword = String(props.getProperty(PROP_PASSWORD) || '') !== '';

  var rows = [
    ['Spendwise — настройки', ''],
    ['', ''],
    ['Параметр', 'Значение'],
    ['API_URL', apiUrl || 'не задан'],
    ['EMAIL', email || 'не задан'],
    ['PASSWORD', hasPassword ? '•••••• (сохранён)' : 'не задан'],
    ['', ''],
    ['Быстрый старт', ''],
    ['1. Свойства скрипта', 'Файл → Настройки проекта → Свойства скрипта: API_URL, EMAIL, PASSWORD'],
    ['2. Или setConfig()', 'setConfig("https://xxxx.ngrok-free.app", "user@example.com", "пароль")'],
    ['3. Листы', 'Меню Spendwise → «Настроить листы (setup)»'],
    ['4. Вход', 'Меню Spendwise → «Вход (проверить API)»'],
    ['', ''],
    ['Пункты меню', ''],
    ['Вход (проверить API)', 'POST /api/auth/login, JWT кэшируется в свойствах пользователя'],
    ['Отправить транзакции', 'POST /api/transactions для новых строк листа Transactions'],
    ['Отправить бюджеты', 'POST /api/budgets (upsert: created/updated)'],
    ['Обновить отчёт', 'GET /api/reports/summary → лист Report'],
    ['Экспорт CSV в лист', 'GET /api/transactions/export.csv → лист CSV Export'],
    ['Настроить листы (setup)', 'Создать и оформить листы и заголовки'],
    ['', ''],
    ['Важно', ''],
    ['Доступность API', 'Google не видит localhost — нужен ngrok/cloudflared или публичный адрес'],
    ['Безопасность', 'Не коммитьте реальные EMAIL/PASSWORD и не публикуйте таблицу'],
    ['Даты', 'Дата — ячейка-дата или YYYY-MM-DD; период бюджета — YYYY-MM'],
    ['Суммы', 'Число в рублях: 4000 или 1 250,50'],
    ['Токен', 'SPENDWISE_TOKEN в свойствах пользователя; при 401 вход выполняется сам']
  ];

  // API_URL и e-mail — «обычный текст»: формат ставим до записи значений,
  // чтобы Sheets не превратил их в ссылку или дату.
  sheet.getRange('B4:B6').setNumberFormat('@');
  sheet.getRange(1, 1, rows.length, 2).setValues(rows);

  sheet.getRange('A1').setFontSize(14).setFontWeight('bold');
  sheet.getRange('A3:B3').setFontWeight('bold');
  sheet.getRange('A8:B8').setFontWeight('bold');
  sheet.getRange('A14:B14').setFontWeight('bold');
  sheet.getRange('A22:B22').setFontWeight('bold');

  sheet.setColumnWidth(1, 230);
  sheet.setColumnWidth(2, 640);
  sheet.getRange('B1:B' + rows.length).setWrap(true);
  sheet.setFrozenRows(3);

  console.log('setupSettingsSheet_: таблица настроек обновлена (' + (ss ? ss.getName() : 'таблица') + ')');
}

// ---------------------------------------------------------------------------
// Утилиты: даты, суммы, форматирование, диалоги.
// ---------------------------------------------------------------------------

/** true для '', null, undefined и строки из одних пробелов. */
function isEmpty_(value) {
  if (value === null || value === undefined || value === '') {
    return true;
  }
  if (typeof value === 'string') {
    return value.replace(/\s/g, '') === '';
  }
  return false;
}

/** Текст ячейки для сообщений об ошибке. */
function cellText_(value) {
  if (value === null || value === undefined) {
    return '';
  }
  return String(value).trim();
}

/**
 * Приводит значение ячейки к 'YYYY-MM-DD'.
 * Date → Utilities.formatDate(..., 'yyyy-MM-dd'); строки понимают '2026-12-01',
 * '01.12.2026' и всё, что умеет Date.parse. Непонятное значение → ''.
 */
function toIsoDate_(value) {
  if (isEmpty_(value)) {
    return '';
  }
  var tz = Session.getScriptTimeZone();

  if (Object.prototype.toString.call(value) === '[object Date]') {
    if (isNaN(value.getTime())) {
      return '';
    }
    return Utilities.formatDate(value, tz, 'yyyy-MM-dd');
  }

  var text = String(value).trim();
  if (/^\d{4}-\d{2}-\d{2}$/.test(text)) {
    return text;
  }
  var dotted = /^(\d{2})[.\/](\d{2})[.\/](\d{4})$/.exec(text);
  if (dotted) {
    return dotted[3] + '-' + dotted[2] + '-' + dotted[1];
  }
  var parsed = new Date(text);
  if (!isNaN(parsed.getTime())) {
    return Utilities.formatDate(parsed, tz, 'yyyy-MM-dd');
  }
  return '';
}

/**
 * Приводит значение ячейки к 'YYYY-MM' (месяц бюджета).
 * Date → формат 'yyyy-MM'; '2026-12' и '12.2026' тоже понимаются.
 */
function toPeriod_(value) {
  if (isEmpty_(value)) {
    return '';
  }
  var tz = Session.getScriptTimeZone();

  if (Object.prototype.toString.call(value) === '[object Date]') {
    if (isNaN(value.getTime())) {
      return '';
    }
    return Utilities.formatDate(value, tz, 'yyyy-MM');
  }

  var text = String(value).trim();
  var yearMonth = /^(\d{4})-(\d{1,2})$/.exec(text);
  if (yearMonth) {
    return yearMonth[1] + '-' + pad2_(yearMonth[2]);
  }
  var monthYear = /^(\d{1,2})[.\/](\d{4})$/.exec(text);
  if (monthYear) {
    return monthYear[2] + '-' + pad2_(monthYear[1]);
  }
  var iso = toIsoDate_(value);
  if (iso) {
    return iso.slice(0, 7);
  }
  return '';
}

/** Двузначное число: 7 → '07'. */
function pad2_(value) {
  var number = Number(value);
  if (!isFinite(number) || number < 0) {
    return '00';
  }
  return number < 10 ? '0' + number : String(number);
}

/**
 * Разбирает сумму из ячейки: числа как есть, строки — с пробелами/₽/запятой.
 * Возвращает число или null, если это не сумма.
 */
function parseAmount_(value) {
  if (isEmpty_(value)) {
    return null;
  }
  if (typeof value === 'number') {
    return isFinite(value) ? value : null;
  }
  var text = String(value)
    .replace(/[\s\u00a0]/g, '')
    .replace(/₽/g, '')
    .replace(/RUB/gi, '')
    .replace(',', '.');
  if (!text) {
    return null;
  }
  var number = Number(text);
  return isFinite(number) ? number : null;
}

/** Сумма в виде «1 250,00 ₽» для сообщений в таблице. */
function formatMoney_(value) {
  var number = Number(value);
  if (!isFinite(number)) {
    return '—';
  }
  var parts = number.toFixed(2).split('.');
  parts[0] = parts[0].replace(/\B(?=(\d{3})+(?!\d))/g, ' ');
  return parts.join(',') + ' ₽';
}

/** Процент в виде «66,7%». */
function formatPercent_(value) {
  var number = Number(value);
  if (!isFinite(number)) {
    return '—';
  }
  return number.toFixed(1).replace('.', ',') + '%';
}

/** Числовой формат суммы для листа (учёт валюты отчёта). */
function moneyFormat_(currency) {
  if (!currency || currency === 'RUB') {
    return '#,##0.00 "₽"';
  }
  return '#,##0.00 "' + currency + '"';
}

/** Безопасное приведение к числу: нечисло → 0. */
function toNumber_(value) {
  var number = Number(value);
  return isFinite(number) ? number : 0;
}

/** Для CSV: число, если строка похожа на число, иначе исходный текст. */
function toNumberOrText_(value) {
  var text = String(value === null || value === undefined ? '' : value).trim();
  if (text === '') {
    return '';
  }
  var normalized = text.replace(/[\s\u00a0]/g, '').replace(',', '.');
  var number = Number(normalized);
  return isFinite(number) ? number : text;
}

/** 'YYYY-MM-DD' из ISO-даты или RFC3339-строки. */
function dateOnly_(value) {
  if (value === null || value === undefined) {
    return '';
  }
  var text = String(value).trim();
  if (/^\d{4}-\d{2}-\d{2}/.test(text)) {
    return text.slice(0, 10);
  }
  return text;
}

/** RFC3339 → '01.12.2026 10:30 UTC' (для строки «Сформирован»). */
function formatDateTime_(value) {
  if (value === null || value === undefined) {
    return '';
  }
  var text = String(value);
  var match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(text);
  if (match) {
    return match[3] + '.' + match[2] + '.' + match[1] + ' ' + match[4] + ':' + match[5] + ' UTC';
  }
  return text;
}

/** Первое и последнее число текущего месяца в 'YYYY-MM-DD'. */
function monthBounds_() {
  var tz = Session.getScriptTimeZone();
  var now = new Date();
  var first = new Date(now.getFullYear(), now.getMonth(), 1);
  var last = new Date(now.getFullYear(), now.getMonth() + 1, 0);
  return {
    from: Utilities.formatDate(first, tz, 'yyyy-MM-dd'),
    to: Utilities.formatDate(last, tz, 'yyyy-MM-dd')
  };
}

/**
 * Спрашивает период двумя диалогами. Пустой ответ — значение по умолчанию.
 * Возвращает {from, to} или null при отмене/неверной дате.
 */
function askRange_(title, defaultFrom, defaultTo) {
  var ui = SpreadsheetApp.getUi();

  var fromResponse = ui.prompt(
    title,
    'Начало периода (YYYY-MM-DD). Пусто — ' + defaultFrom,
    ui.ButtonSet.OK_CANCEL
  );
  if (fromResponse.getSelectedButton() !== ui.Button.OK) {
    return null;
  }
  var from = String(fromResponse.getResponseText() || '').trim() || defaultFrom;

  var toResponse = ui.prompt(
    title,
    'Конец периода (YYYY-MM-DD). Пусто — ' + defaultTo,
    ui.ButtonSet.OK_CANCEL
  );
  if (toResponse.getSelectedButton() !== ui.Button.OK) {
    return null;
  }
  var to = String(toResponse.getResponseText() || '').trim() || defaultTo;

  if (!/^\d{4}-\d{2}-\d{2}$/.test(from) || !/^\d{4}-\d{2}-\d{2}$/.test(to)) {
    alert_(title, 'Даты должны быть в формате YYYY-MM-DD.\nПолучено: «' + from + '» — «' + to + '».');
    return null;
  }
  if (from > to) {
    alert_(title, 'Начало периода (' + from + ') позже конца (' + to + ').');
    return null;
  }
  return { from: from, to: to };
}

/** Ищет значение в массиве без учёта регистра. */
function indexOfUpper_(list, value) {
  var wanted = String(value || '').toUpperCase();
  for (var i = 0; i < list.length; i++) {
    if (list[i] === wanted) {
      return i;
    }
  }
  return -1;
}

/** Текст исключения без стектрейса. */
function errorText_(error) {
  if (!error) {
    return 'неизвестная ошибка';
  }
  if (error.message) {
    return String(error.message);
  }
  return String(error);
}

/** Диалог с сообщением; вне UI (например, из редактора) — просто лог. */
function alert_(title, message) {
  try {
    var ui = SpreadsheetApp.getUi();
    ui.alert(String(title), String(message), ui.ButtonSet.OK);
  } catch (e) {
    console.log('[alert] ' + title + ': ' + message);
  }
}

/** Единый обработчик исключений меню: лог + диалог, без повторного throw. */
function fail_(action, error) {
  var details = error && error.stack ? error.stack : errorText_(error);
  console.log(action + ': ошибка — ' + details);
  alert_(action, 'Ошибка: ' + errorText_(error));
}
