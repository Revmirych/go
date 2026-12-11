# Spendwise — система аналитики личных трат

Микросервисное приложение для учёта личных финансов: транзакции и бюджеты,
отчёты по категориям, импорт/экспорт CSV и Google Таблицы в роли интерфейса.
Gateway отдаёт публичный HTTP API, бизнес-логика живёт в отдельном gRPC-сервисе
Ledger, аутентификация — в отдельном gRPC-сервисе Auth.

```
┌────────────────────┐   HTTPS/JSON   ┌───────────────────────┐   gRPC    ┌────────────────┐
│ Google Таблицы     │ ─────────────► │  Gateway (HTTP :8080) │ ────────► │ Ledger :50051  │
│ (Apps Script UI)   │ ◄───────────── │  JWT, валидация,      │ ◄──────── │ транзакции,    │
└────────────────────┘                │  маппинг ошибок       │           │ бюджеты, отчёты│
┌────────────────────┐                │                       │           │ CSV, bulk      │
│ curl / Postman     │ ─────────────► │                       │           └───────┬────────┘
└────────────────────┘                └──────────┬────────────┘                   │
                                                 │ gRPC                           │ SQL / Redis
                                                 ▼                                ▼
                                      ┌────────────────────┐          ┌───────────────────────┐
                                      │  Auth :50052       │          │ PostgreSQL 16 │ Redis │
                                      │  регистрация, JWT  │          │ данные        │ кеш    │
                                      └────────────────────┘          └───────────────────────┘
```

## Содержание

- [Быстрый старт](#быстрый-старт)
- [Документация API](#документация-api)
- [Переменные окружения](#переменные-окружения)
- [Эндпоинты](#эндпоинты)
- [Примеры curl](#примеры-curl)
- [JWT-авторизация](#jwt-авторизация)
- [Бизнес-правило бюджета](#бизнес-правило-бюджета)
- [Отчёты и кеш Redis](#отчёты-и-кеш-redis)
- [PostgreSQL и миграции](#postgresql-и-миграции)
- [CSV: импорт и экспорт](#csv-импорт-и-экспорт)
- [Bulk-импорт (worker pool)](#bulk-импорт-worker-pool)
- [gRPC и маппинг ошибок](#grpc-и-маппинг-ошибок)
- [Google Таблицы как UI](#google-таблицы-как-ui)
- [Тесты и покрытие](#тесты-и-покрытие)
- [Структура проекта](#структура-проекта)
- [Архитектурные решения](#архитектурные-решения)
- [Ограничения](#ограничения)

## Быстрый старт

Требования: Docker 24+ с Docker Compose v2. Go нужен только для локальной
разработки (модуль объявлен как `go 1.26`).

```bash
git clone <URL-репозитория> spendwise
cd spendwise

cp .env.example .env          # необязательно: значения по умолчанию рабочие
docker compose up -d --build  # db + redis + migrate + auth + ledger + gateway
curl http://localhost:8080/ping
```

Ожидаемый ответ:

```json
{"service":"gateway","status":"ok","time":"2026-12-11T20:15:04.512Z","version":"local"}
```

Сервисы и порты:

| Сервис    | Назначение                                   | Порт хоста |
|-----------|----------------------------------------------|------------|
| `gateway` | публичный HTTP API, JWT, валидация            | 8080       |
| `ledger`  | gRPC: транзакции, бюджеты, отчёты, CSV, bulk  | 50051      |
| `auth`    | gRPC: регистрация, логин, выпуск JWT          | 50052      |
| `db`      | PostgreSQL 16                                 | 5432       |
| `redis`   | кеш отчётов                                   | 6379       |
| `migrate` | одноразовый прогон Goose-миграций             | —          |

Полный сквозной сценарий (регистрация → бюджеты → превышение лимита → кеш →
CSV → bulk) выполняется одной командой:

```bash
bash scripts/demo.sh          # Linux/macOS/Git Bash
.\scripts\demo.ps1            # Windows PowerShell
```

Локальная разработка без Docker:

```bash
docker compose up -d db redis   # только инфраструктура
export DATABASE_URL="postgres://spendwise:spendwise@localhost:5432/spendwise?sslmode=disable"
export REDIS_ADDR=localhost:6379 JWT_SECRET=dev-only-secret-change-me-please
go run ./cmd/migrate            # применить миграции
go run ./cmd/auth & go run ./cmd/ledger & go run ./cmd/gateway
```

## Документация API

- `api/openapi.yaml` — спецификация OpenAPI 3.0.3 (все эндпоинты, схемы, ошибки).
- `http://localhost:8080/docs` — Swagger UI, читает спецификацию на лету.
- `http://localhost:8080/openapi.yaml` — та же спецификация по HTTP.
- Ниже в README — cURL-примеры каждого эндпоинта.

## Переменные окружения

Все настройки и секреты читаются из окружения (`internal/platform/config`),
значения по умолчанию пригодны только для локального запуска. Полный список —
в [`.env.example`](.env.example); ключевые параметры:

| Переменная                                   | По умолчанию                                        | Где используется |
|----------------------------------------------|-----------------------------------------------------|------------------|
| `JWT_SECRET`                                 | `dev-only-secret-change-me-please`                  | auth (подпись), gateway и ledger (проверка) |
| `JWT_ISSUER`, `JWT_TTL`                      | `spendwise`, `1h`                                   | auth, gateway, ledger |
| `DATABASE_URL`                               | `postgres://spendwise:spendwise@db:5432/spendwise?sslmode=disable` | ledger, auth, migrate |
| `REDIS_ADDR`, `REDIS_PASSWORD`, `REDIS_DB`   | `redis:6379`, пусто, `0`                            | ledger |
| `REPORT_CACHE_TTL`                           | `5m`                                                | ledger (TTL отчёта) |
| `GRPC_LEDGER_ADDR`, `GRPC_AUTH_ADDR`         | `ledger:50051`, `auth:50052`                        | gateway |
| `GRPC_CALL_TIMEOUT`                          | `60s`                                                | gateway (таймаут вызова gRPC) |
| `HTTP_ADDR`                                  | `:8080`                                             | gateway |
| `BULK_WORKERS`, `BULK_MAX_ITEMS`             | `4`, `500`                                          | ledger (worker pool) |
| `CSV_MAX_BYTES`                              | `5242880` (5 МиБ)                                   | ledger (импорт CSV) |
| `CORS_ALLOWED_ORIGINS`                       | `*`                                                 | gateway |
| `OPENAPI_SPEC_PATH`                          | `/app/api/openapi.yaml`                             | gateway (`/docs`) |

Валидация конфигурации выполняется на старте: если `JWT_SECRET` короче 16
символов или не задан `DATABASE_URL`, процесс завершается с понятной ошибкой.

## Эндпоинты

Публичные (без токена):

| Метод | Путь                 | Описание                          |
|-------|----------------------|-----------------------------------|
| GET   | `/ping`              | liveness, всегда 200              |
| GET   | `/health`            | проверка ledger и auth (200/503)  |
| POST  | `/api/auth/register` | регистрация                       |
| POST  | `/api/auth/login`    | логин, выдача JWT                 |
| GET   | `/docs`, `/openapi.yaml` | Swagger UI и спецификация     |

Защищённые (`Authorization: Bearer <JWT>`):

| Метод  | Путь                             | Описание |
|--------|----------------------------------|----------|
| GET    | `/api/auth/me`                   | профиль текущего пользователя |
| POST   | `/api/budgets`                   | создать/обновить бюджет (upsert) |
| GET    | `/api/budgets?period=YYYY-MM`    | бюджеты месяца |
| GET    | `/api/budgets/{category}`        | один бюджет |
| DELETE | `/api/budgets/{category}`        | удалить бюджет |
| POST   | `/api/transactions`              | добавить транзакцию (проверка бюджета) |
| GET    | `/api/transactions`              | список с фильтрами и пагинацией |
| POST   | `/api/transactions/bulk`         | конкурентная пакетная запись |
| POST   | `/api/transactions/import`       | импорт CSV |
| GET    | `/api/transactions/export.csv`   | экспорт CSV |
| GET    | `/api/reports/summary`           | сводный отчёт за период |
| GET    | `/api/reports/summary.csv`       | отчёт в CSV |

Коды ответов: `200`, `201` (создано), `204` (удалено), `400` (валидация),
`401` (нет/плохой токен), `404`, `409` (превышение бюджета, дубликат),
`429`, `500`, `503` (сервис недоступен).

Единый формат ошибки:

```json
{
  "error": {
    "code": "validation_error",
    "message": "amount: must be greater than 0",
    "details": { "amount": "must be greater than 0" }
  }
}
```

Деньги передаются дважды: `amount`/`limit`/`spent` — точное десятичное число
(2 знака) и `*_minor` — целое число копеек. Внутри всё хранится и считается в
копейках (`int64`), поэтому округлений в отчётах нет. Даты — `YYYY-MM-DD`,
периоды бюджетов — `YYYY-MM`.

## Примеры curl

```bash
BASE=http://localhost:8080

# 1. Регистрация
curl -s -X POST $BASE/api/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"demo@spendwise.local","password":"demo-password-123","name":"Demo"}'
# 201 {"user":{"id":"...","email":"demo@spendwise.local","name":"Demo","created_at":"..."}}

# 2. Логин и сохранение токена
TOKEN=$(curl -s -X POST $BASE/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"demo@spendwise.local","password":"demo-password-123"}' \
  | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')

# 3. Бюджет на месяц (upsert: 201 при создании, 200 при обновлении)
curl -s -X POST $BASE/api/budgets \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"category":"Продукты","period":"2026-12","amount":15000.00}'
# 201 {"budget":{"id":"...","category":"Продукты","period":"2026-12","limit":15000.00,
#      "limit_minor":1500000,"spent":0.00,"spent_minor":0,"usage_percent":0,...},
#      "created":true}

# 4. Транзакция в пределах лимита
curl -s -X POST $BASE/api/transactions \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"amount":4000.00,"category":"Продукты","description":"Пятёрочка","date":"2026-12-01"}'
# 201 {"transaction":{...},"budget_status":{"has_budget":true,"limit":15000.00,
#      "spent":4000.00,"usage_percent":26.67,"exceeded":false}}

# 5. Превышение лимита: 409 и запись НЕ создаётся
curl -s -X POST $BASE/api/transactions \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"amount":12000.00,"category":"Продукты","date":"2026-12-02"}'
# 409 {"error":{"code":"budget_exceeded",
#      "message":"budget exceeded for category \"Продукты\": limit 15000.00,
#                 already spent 4000.00, requested 12000.00",
#      "details":{"category":"Продукты","limit":"15000.00","spent":"4000.00",
#                 "requested":"12000.00","limit_minor":"1500000",...}}}

# 6. Отчёт за период (первый вызов — MISS, второй — HIT)
curl -s -D - "$BASE/api/reports/summary?from=2026-12-01&to=2026-12-31" \
  -H "Authorization: Bearer $TOKEN" | grep -Ei 'X-Cache|^\{"from"'

# 7. Список транзакций с фильтрами
curl -s "$BASE/api/transactions?from=2026-12-01&to=2026-12-31&category=Продукты&limit=10" \
  -H "Authorization: Bearer $TOKEN"

# 8. Экспорт CSV
curl -s "$BASE/api/transactions/export.csv?from=2026-12-01&to=2026-12-31" \
  -H "Authorization: Bearer $TOKEN" -o transactions.csv

# 9. Импорт CSV
curl -s -X POST "$BASE/api/transactions/import" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: text/csv' \
  --data-binary @examples/sample-transactions.csv
# 200 {"total":6,"imported":6,"failed":0,"dry_run":false,"errors":[]}

# 10. Проверка без токена
curl -s -i $BASE/api/transactions | head -n 1
# HTTP/1.1 401 Unauthorized
```

## JWT-авторизация

1. `POST /api/auth/register` создаёт пользователя (bcrypt-хеш пароля, минимум 8
   символов).
2. `POST /api/auth/login` проверяет пароль и выпускает HS256 JWT:
   `sub` = id пользователя, `iss` = `JWT_ISSUER`, `exp` = `JWT_TTL`.
3. Gateway-middleware (`withAuth`) проверяет подпись, `iss`, `exp` и кладёт
   `user_id` в контекст запроса. Без валидного токена — `401`.
4. Тот же токен gateway передаёт в gRPC-metadata (`authorization: Bearer ...`),
   а ledger и auth **проверяют его заново** своим интерсептором. Поэтому
   `user_id` никогда не приходит из тела запроса — подменить его нельзя.

Пример защищённого вызова и ответа без токена:

```bash
curl -s -i http://localhost:8080/api/budgets
# HTTP/1.1 401 Unauthorized
# WWW-Authenticate: Bearer realm="spendwise"
# {"error":{"code":"unauthorized","message":"authorization header is missing",...}}

curl -s http://localhost:8080/api/budgets -H "Authorization: Bearer $TOKEN"
# 200 {"period":"2026-12","items":[...]}
```

## Бизнес-правило бюджета

Бюджет задаётся на категорию и календарный месяц. При добавлении **расхода**:

1. В одной транзакции БД блокируется строка бюджета нужной категории и месяца
   (`SELECT ... FOR UPDATE`), чтобы два параллельных запроса не прошли лимит
   оба;
2. считается сумма расходов этой категории за месяц;
3. если `потрачено + сумма > лимит` — возвращается `409 budget_exceeded`,
   **запись в БД не создаётся**;
4. если лимита нет — транзакция проходит без проверки; доходы (`kind=income`)
   лимитом не ограничиваются.

Правило реализовано доменной функцией `domain.EnsureWithinBudget` (чистая
функция, покрыта table-driven тестами), а атомарность обеспечивает
`TransactionRepository.CreateWithBudgetCheck`.

## Отчёты и кеш Redis

`GET /api/reports/summary?from=&to=` возвращает: итоги расходов и доходов,
сальдо, выполнение бюджета и разбивку по категориям (траты, лимит, остаток,
процент, флаг превышения, число транзакций).

Кеширование:

- ключ `spendwise:report:v1:<user_id>:<from>:<to>`;
- TTL = `REPORT_CACHE_TTL` (по умолчанию 5 минут);
- любая запись (транзакция, бюджет, импорт, bulk) инвалидирует все отчёты
  пользователя (`SCAN` + `DEL`), поэтому после изменения данных отчёт всегда
  свежий;
- `refresh=true` принудительно пересчитывает отчёт;
- признак попадания виден в заголовке `X-Cache: HIT|MISS` и в логах ledger:

```bash
curl -s -D - -o /dev/null "http://localhost:8080/api/reports/summary?from=2026-12-01&to=2026-12-31" \
  -H "Authorization: Bearer $TOKEN" | grep -i x-cache
# X-Cache: MISS   (первый вызов)

curl -s -D - -o /dev/null "http://localhost:8080/api/reports/summary?from=2026-12-01&to=2026-12-31" \
  -H "Authorization: Bearer $TOKEN" | grep -i x-cache
# X-Cache: HIT    (второй вызов, данные из Redis)

docker compose logs ledger | grep -E 'report cache (hit|miss)'
# {"level":"INFO","msg":"report cache miss","service":"ledger",...}
# {"level":"INFO","msg":"report cache hit","service":"ledger",...}
```

Ошибка Redis не ломает отчёт: кеш деградирует мягко (запрос считается
промахом, в лог пишется предупреждение).

Если недоступен сам ledger, gateway отвечает `503` с тем же конвертом ошибки, а
`/ping` продолжает отвечать `200` (liveness не зависит от зависимостей);
состояние зависимостей видно в `/health`:

```bash
docker compose stop ledger
curl -s http://localhost:8080/ping                       # 200
curl -s http://localhost:8080/api/budgets -H "Authorization: Bearer $TOKEN"
# 503 {"error":{"code":"unavailable","message":"service is temporarily unavailable, please retry"}}
curl -s http://localhost:8080/health                     # 503, ledger: down
docker compose start ledger
```

## PostgreSQL и миграции

Схема создаётся миграциями [Goose](https://github.com/pressly/goose), встроенными
в бинарь через `go:embed` (`migrations/`):

- `00001_init.sql` — таблицы `users`, `budgets`, `transactions`, индексы,
  ограничения (`UNIQUE (user_id, category, period_month)`, `CHECK` на суммы и
  типы);
- `00002_expense_indexes.sql` — индексы под отчёты и проверку бюджета.

Применение:

```bash
docker compose up -d db          # миграции выполняет сервис migrate
docker compose logs migrate
# {"msg":"OK   00001_init.sql (12.5ms)"} ...
# {"msg":"migrations finished","command":"up"}

docker compose run --rm migrate /app/migrate -cmd status   # статус
docker compose run --rm migrate /app/migrate -cmd down     # откат одной
```

Upsert бюджета — `INSERT ... ON CONFLICT (user_id, category, period_month) DO
UPDATE`, признак «создано/обновлено» возвращается через `xmax = 0` и определяет
код ответа (201/200). Данные лежат в томе `pgdata` и переживают
`docker compose restart`; `docker compose down -v` удаляет том.

## CSV: импорт и экспорт

Экспорт `GET /api/transactions/export.csv?from=&to=&category=&kind=`:

```csv
date,category,kind,amount,description
2026-12-01,Продукты,expense,4000.00,Пятёрочка
2026-12-01,Зарплата,income,120000.00,Аванс
```

Импорт `POST /api/transactions/import` принимает:

- тело запроса `Content-Type: text/csv` (как есть), либо
- `multipart/form-data` с полем `file`.

Формат строки: `date,category,amount,description,kind`. Поддерживается:

- заголовок (необязательный, порядок колонок определяется по именам:
  `date|occurred_at|дата`, `category|категория`, `amount|sum|сумма`,
  `description|comment|описание`, `kind|type|тип`);
- без заголовка — фиксированный порядок колонок;
- разделители `,`, `;`, табуляция;
- даты `2026-12-01`, `01.12.2026`, `01/12/2026`, RFC3339;
- суммы `1250.75`, `1 250,75`, `-1500` (отрицательная сумма = расход),
  `100 ₽`;
- `kind` по умолчанию `expense`.

Ответ содержит отчёт по каждой строке, импорт не прерывается на ошибке:

```json
{
  "total": 3, "imported": 2, "failed": 1, "dry_run": false,
  "errors": [
    {"line": 4, "message": "amount: \"abc\" is not a valid amount",
     "raw": "2026-12-01,Кафе,abc,Битая строка,"}
  ]
}
```

Ограничения: 5 МиБ, 5000 строк, до 50 ошибок в ответе. Валидация без записи —
`?dry_run=true`. Каждая строка проходит то же правило бюджета, что и одиночная
транзакция; превышение лимита попадает в `errors`.

## Bulk-импорт (worker pool)

`POST /api/transactions/bulk` — до 500 транзакций за запрос, конкурентная
обработка пулом горутин (`BULK_WORKERS`, по умолчанию 4):

- результаты сохраняют порядок запроса (`index`);
- каждый элемент проходит проверку бюджета независимо;
- при отмене контекста клиентом оставшиеся элементы помечаются
  `code: "canceled"`, ничего лишнего не пишется;
- кеш отчётов инвалидируется один раз на весь батч;
- гонок нет: у каждого результата свой индекс в заранее выделенном срезе,
  проверено `go test -race` (см. [Тесты](#тесты-и-покрытие)).

```json
{
  "total": 3, "accepted": 2, "rejected": 1,
  "items": [
    {"index": 0, "status": "created", "transaction": {...}, "budget_status": {...}},
    {"index": 1, "status": "created", "transaction": {...}, "budget_status": {...}},
    {"index": 2, "status": "rejected", "code": "budget_exceeded",
     "message": "budget exceeded for category \"Транспорт\": ..."}
  ]
}
```

## gRPC и маппинг ошибок

Контракты: [`proto/ledger/v1/ledger.proto`](proto/ledger/v1/ledger.proto),
[`proto/auth/v1/auth.proto`](proto/auth/v1/auth.proto); сгенерированный код — в
`gen/go/...` (регенерация: `make proto`).

Gateway — gRPC-клиент: все HTTP-эндпоинты проксируются в Ledger/Auth, своей БД у
gateway нет. Ошибки передаются как gRPC-статусы с деталями `google.rpc.ErrorInfo`
(`reason` + `metadata`), которые gateway разворачивает в единый JSON-конверт:

| gRPC code           | HTTP | `error.code`                      |
|---------------------|------|-----------------------------------|
| `InvalidArgument`   | 400  | `validation_error`                |
| `Unauthenticated`   | 401  | `unauthorized`, `invalid_credentials` |
| `PermissionDenied`  | 403  | `forbidden`                       |
| `NotFound`          | 404  | `not_found`                       |
| `AlreadyExists`     | 409  | `already_exists`                  |
| `FailedPrecondition`| 409  | `budget_exceeded` (деньги, лимит, потрачено) |
| `ResourceExhausted` | 429  | `rate_limited`                    |
| `Canceled`          | 499  | `canceled`                        |
| `DeadlineExceeded`  | 504  | `timeout`                         |
| `Unavailable`       | 503  | `unavailable`                     |
| `Internal`          | 500  | `internal_error`                  |

Проверить gRPC напрямую (health-сервис включён):

```bash
docker compose exec ledger /app/ledger -healthcheck && echo "ledger is SERVING"
```

## Google Таблицы как UI

Полная инструкция — [`gsheet/README.md`](gsheet/README.md), скрипт —
[`gsheet/Code.gs`](gsheet/Code.gs), демонстрация —
[`docs/google-sheets-demo.md`](docs/google-sheets-demo.md).

Кратко:

1. Создайте Google Таблицу → **Расширения → Apps Script**.
2. Вставьте `gsheet/Code.gs` и `gsheet/appsscript.json`.
3. **Настройки проекта → Свойства скрипта**: `API_URL` (публичный адрес
   gateway), `EMAIL`, `PASSWORD`.
4. Запустите `setupSheets()` — появятся листы `Transactions`, `Budgets`,
   `Report`, `Settings`.
5. Меню **Spendwise**: «Отправить транзакции», «Отправить бюджеты»,
   «Обновить отчёт», «Экспорт CSV в лист».

Скрипт логинится сам, кеширует JWT в свойствах пользователя, повторно логинится
при `401`, пишет статус каждой строки обратно в таблицу (`OK` /
`budget_exceeded` / текст ошибки) и заливает отчёт на лист `Report`.

> Google не может обратиться к `localhost`. Для живой демонстрации опубликуйте
> gateway через `cloudflared tunnel --url http://localhost:8080` или `ngrok
> http://8080` и укажите полученный URL в `API_URL`.

## Тесты и покрытие

```bash
go test ./...                          # unit + HTTP тесты
go test ./... -coverprofile cover.out   # coverage-профиль (cover.out в репозитории)
go tool cover -func cover.out | tail -1
go test -race ./...                    # требует cgo (gcc); в Docker:
docker run --rm -v "$PWD":/src -w /src -e CGO_ENABLED=1 golang:1.27-alpine \
  sh -c "apk add --no-cache gcc musl-dev && go test -race ./..."
```

> В PowerShell пишите флаги через пробел (`-coverprofile cover.out`): версия 5.1
> некорректно передаёт аргумент вида `-flag=value` нативным программам.

Текущее состояние: `go test ./...` — зелёный, `go test -race ./...` — зелёный
(гонок нет), суммарное покрытие по профилю — **38.0%**, при этом бизнес-логика
покрыта гораздо плотнее: домен 77–80%, сервисы 82–87%, JWT 86.5%, деньги 91.5%,
интерсепторы 94.4%, grpcerr 90.4%, HTTP-хендлеры 67.7%. Непокрытыми остаются
адаптеры PostgreSQL и `main`-функции: они проверяются сквозным сценарием
(`scripts/demo.sh`) на реальном compose-стеке.

Что покрыто:

- **домен** (`internal/ledger/domain`): table-driven тесты разбора денег,
  валидации транзакций и бюджетов, правила `EnsureWithinBudget`, сборки отчёта,
  дат и периодов;
- **сервисы**: `internal/ledger/service` — кеш (hit/miss/инвалидация),
  CSV (заголовки, разделители, ошибки строк, dry-run, лимиты), bulk (порядок,
  отмена контекста, race);
- **HTTP-слой**: `internal/gateway/httpapi` — тесты хендлеров на `httptest` с
  фейковыми gRPC-клиентами: 201/400/401/404/405/409, формат ошибок, `X-Cache`,
  CSV-ответы, CORS, JWT;
- **auth**: регистрация, дубликаты, логин, bcrypt, JWT (подпись, чужой секрет,
  чужой issuer, истёкший токен, `alg=none`);
- **gRPC-слой**: маппинг доменных ошибок в `codes`/`ErrorInfo`, конвертеры
  proto, интерсепторы (auth/recovery/logging), health-check.

## Структура проекта

```
spendwise/
├── api/openapi.yaml              # OpenAPI 3.0.3 (Swagger UI на /docs)
├── cmd/
│   ├── gateway/main.go           # HTTP-процесс
│   ├── ledger/main.go            # gRPC-процесс бизнес-логики
│   ├── auth/main.go              # gRPC-процесс аутентификации
│   └── migrate/main.go           # одноразовые миграции Goose
├── gen/go/{ledger,auth}/v1/      # сгенерированный gRPC-код
├── internal/
│   ├── gateway/
│   │   ├── client/               # gRPC-клиенты + проброс JWT
│   │   └── httpapi/              # роутер, middleware, хендлеры, DTO
│   ├── ledger/
│   │   ├── domain/               # сущности, деньги, правила, порты, отчёты
│   │   ├── service/              # use cases: бюджеты, CSV, bulk, отчёты
│   │   ├── repository/postgres/  # адаптеры PostgreSQL
│   │   ├── repository/rediscache/# адаптер Redis (кеш отчётов)
│   │   └── transport/grpc/       # gRPC-сервер Ledger
│   ├── auth/
│   │   ├── domain/               # пользователь, валидация, ошибки
│   │   ├── password/             # bcrypt-адаптер
│   │   ├── repository/postgres/  # адаптер PostgreSQL
│   │   ├── service/              # регистрация/логин/JWT
│   │   └── transport/grpc/       # gRPC-сервер Auth
│   └── platform/                 # config, logger, jwt, money, postgres, redis,
│                                 # grpcx (интерсепторы), grpcerr, grpcserver
├── migrations/                   # SQL-миграции + go:embed
├── gsheet/                       # Code.gs, appsscript.json, README
├── docs/google-sheets-demo.md    # сценарий демонстрации
├── examples/sample-transactions.csv
├── scripts/demo.sh, demo.ps1     # сквозная демонстрация
├── Dockerfile, docker-compose.yml, Makefile, .env.example
└── README.md
```

## Архитектурные решения

**Clean architecture.** Зависимости направлены внутрь: `transport → service →
domain`. Домен не импортирует ни gRPC, ни SQL, ни Redis — только стандартную
библиотеку и `internal/platform/money`. Порты объявлены в домене
(`TransactionRepository`, `BudgetRepository`, `ReportCache`, `Clock`),
адаптеры (PostgreSQL, Redis) их реализуют. Благодаря этому сервисные тесты
работают на in-memory фейках без контейнеров.

**Два процесса вместо монолита.** Gateway не содержит бизнес-логики и не ходит в
БД: он валидирует вход, проверяет JWT и вызывает gRPC. Ledger и Auth — отдельные
процессы со своими соединениями к PostgreSQL; Ledger дополнительно держит Redis.
Миграции вынесены в отдельный одноразовый процесс, чтобы схема обновлялась
детерминированно до старта сервисов.

**Деньги в копейках.** Никаких `float64` в бизнес-логике: суммы парсятся из
десятичной строки, хранятся как `bigint` (копейки), в JSON отдаются и числом с
двумя знаками, и в минорных единицах.

**Ошибки как контракт.** Домен возвращает типизированные ошибки
(`ValidationError`, `BudgetExceededError`, sentinel-ошибки), транспорт
отображает их в gRPC-статусы с `ErrorInfo`, а gateway — в HTTP-коды и единый
JSON. Клиенту не нужно разбирать текст сообщения: есть `error.code` и
`details`.

**Идемпотентность бюджета.** Бюджет — это upsert по
`(user_id, category, period_month)`, поэтому повторная отправка строки из
таблицы не создаёт дубликатов.

**Наблюдаемость.** Структурные JSON-логи (slog) с `request_id`, длительностью,
кодом ответа и `user_id`; отдельные логи кеша (`hit`/`miss`), gRPC-вызовов и
создания транзакций. `GET /health` проверяет зависимости, `/ping` — liveness.

## Соответствие критериям задания

| Критерий (макс. балл) | Где реализовано |
|---|---|
| Репозиторий и запуск (5): README, `.env.example`, compose, `GET /ping` | `README.md`, `.env.example`, `docker-compose.yml`, `GET /ping` |
| Базовое API (5): CRUD бюджетов/транзакций, валидация, единый формат ошибок, 201/400/500 | `internal/gateway/httpapi` (`router.go`, `respond.go`, `errors.go`) |
| PostgreSQL + миграции (5): Goose-схема, upsert бюджета, сохранность данных | `migrations/`, `cmd/migrate`, `repository/postgres` |
| Бизнес-правило + отчёт + CSV (5): 409 без записи, summary, экспорт | `domain/budget.go`, `repository/postgres/transaction_repository.go`, `handlers_reports.go`, `service/csv.go` |
| Тестирование (5): table-driven домен, HTTP-тесты, зелёные, `cover.out` | `internal/**/*_test.go`, `cover.out` |
| Redis-кеш отчёта (5): TTL, hit/miss | `repository/rediscache`, `service.Summary`, заголовок `X-Cache`, логи |
| gRPC-разделение (5): ledger отдельным процессом, gateway-клиент, маппинг ошибок, compose | `cmd/ledger`, `cmd/gateway`, `internal/gateway/client`, `grpcerr`, `docker-compose.yml` |
| JWT (5): выпуск токена, middleware, защита эндпоинтов, секреты из env | `cmd/auth`, `internal/platform/jwt`, `httpapi/middleware.go`, `platform/config` |
| Google Таблицы (5): рабочая таблица, ≥2 операции, инструкция | `gsheet/Code.gs`, `gsheet/README.md`, `docs/google-sheets-demo.md` |
| CSV-импорт / bulk (5): оба варианта | `service/csv.go` (+ отчёт об ошибках), `service/bulk.go` (worker pool, `-race`) |

## Ограничения

- Одна валюта на пользователя (по умолчанию RUB); поле `currency` валидируется,
  но конвертации нет.
- Бюджеты только месячные; правила «переноса остатка» нет.
- Нет refresh-токенов и отзыва JWT: токен живёт `JWT_TTL` (по умолчанию час).
- Нет rate limiting и аудита изменений.
- CSV-импорт синхронный: 5000 строк за запрос, для больших выгрузок нужен
  асинхронный воркер.
