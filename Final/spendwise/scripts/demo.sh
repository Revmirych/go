#!/usr/bin/env bash
# Spendwise end-to-end demo.
#
#   bash scripts/demo.sh                 # against http://localhost:8080
#   BASE_URL=http://host:8080 bash scripts/demo.sh
#
# The script is deliberately dependency-free: curl + sed only.
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
# A unique user per run keeps the numbers reproducible: the scenario expects an
# empty month. Reuse a fixed account with EMAIL=demo@spendwise.local.
EMAIL="${EMAIL:-demo+$(date +%s)@spendwise.local}"
PASSWORD="${PASSWORD:-demo-password-123}"
MONTH="${MONTH:-$(date +%Y-%m)}"
FROM="${FROM:-${MONTH}-01}"
TO="${TO:-$(date -d "${MONTH}-01 +1 month -1 day" +%Y-%m-%d 2>/dev/null || date -v+1m -v-1d -j -f "%Y-%m-%d" "${MONTH}-01" +%Y-%m-%d 2>/dev/null || echo "${MONTH}-28")}"

BOLD="\033[1m"; DIM="\033[2m"; GREEN="\033[32m"; RED="\033[31m"; YELLOW="\033[33m"; RESET="\033[0m"

say()  { printf "\n${BOLD}== %s ==${RESET}\n" "$1"; }
info() { printf "${DIM}%s${RESET}\n" "$1"; }
ok()   { printf "${GREEN}%s${RESET}\n" "$1"; }
warn() { printf "${YELLOW}%s${RESET}\n" "$1"; }
fail() { printf "${RED}%s${RESET}\n" "$1"; }

# api METHOD PATH [BODY] -> sets LAST_STATUS, LAST_BODY, LAST_HEADERS
#
# The JSON body is passed through a temporary file (`--data-binary @file`)
# instead of argv: on Windows a Cyrillic command-line argument can be
# transcoded to the ANSI code page, which would corrupt category names.
api() {
  local method="$1" path="$2" body="${3:-}"
  local tmp_headers tmp_body status
  local -a auth_arg=()
  if [ -n "${TOKEN:-}" ]; then
    auth_arg=(-H "Authorization: Bearer $TOKEN")
  fi

  tmp_headers="$(mktemp)"; tmp_body="$(mktemp)"
  if [ -n "$body" ]; then
    local tmp_payload
    tmp_payload="$(mktemp)"
    printf '%s' "$body" > "$tmp_payload"
    status=$(curl -sS -o "$tmp_body" -D "$tmp_headers" -w '%{http_code}' \
      -X "$method" "$BASE_URL$path" \
      -H 'Content-Type: application/json; charset=utf-8' \
      "${auth_arg[@]}" \
      --data-binary "@$tmp_payload")
    rm -f "$tmp_payload"
  else
    status=$(curl -sS -o "$tmp_body" -D "$tmp_headers" -w '%{http_code}' \
      -X "$method" "$BASE_URL$path" \
      "${auth_arg[@]}")
  fi
  LAST_HEADERS="$(cat "$tmp_headers")"
  LAST_BODY="$(cat "$tmp_body")"
  rm -f "$tmp_headers" "$tmp_body"
  LAST_STATUS="$status"
}

# header NAME -> value of the response header (case-insensitive)
header() {
  printf '%s' "$LAST_HEADERS" | tr -d '\r' | awk -v name="$1" '
    tolower($1) == tolower(name)":" { $1 = ""; sub(/^ /, ""); print; exit }'
}

field() { printf '%s' "$1" | sed -n "s/.*\"$2\":\"\([^\"]*\)\".*/\1/p"; }
number() { printf '%s' "$1" | sed -n "s/.*\"$2\":\([0-9][0-9.]*\).*/\1/p"; }

say "1. Waiting for the gateway"
for i in $(seq 1 60); do
  if curl -fsS "$BASE_URL/ping" >/dev/null 2>&1; then break; fi
  [ "$i" -eq 60 ] && { fail "the gateway did not answer at $BASE_URL/ping"; exit 1; }
  sleep 1
done
api GET /ping
ok "GET /ping -> $LAST_STATUS"
printf '%s\n' "$LAST_BODY"

say "2. Register the demo user (409 when it already exists)"
api POST /api/auth/register "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\",\"name\":\"Demo User\"}"
case "$LAST_STATUS" in
  201) ok "registered $EMAIL" ;;
  409) warn "user already exists, logging in" ;;
  *)   fail "unexpected status $LAST_STATUS: $LAST_BODY"; exit 1 ;;
esac

say "3. Log in and obtain a JWT"
api POST /api/auth/login "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}"
TOKEN="$(field "$LAST_BODY" access_token)"
if [ -z "$TOKEN" ]; then fail "no access_token in response: $LAST_BODY"; exit 1; fi
ok "JWT received (${#TOKEN} characters)"
info "GET /api/auth/me"
api GET /api/auth/me
ok "protected call with the token -> $LAST_STATUS"

say "4. Upsert budgets for $MONTH"
for pair in "Продукты:15000.00" "Кафе:5000.00" "Транспорт:3000.00"; do
  category="${pair%%:*}"; amount="${pair##*:}"
  api POST /api/budgets "{\"category\":\"$category\",\"period\":\"$MONTH\",\"amount\":$amount}"
  case "$LAST_STATUS" in
    201) ok "budget $category $amount created" ;;
    200) ok "budget $category $amount updated (upsert)" ;;
    *)   fail "budget $category -> $LAST_STATUS: $LAST_BODY"; exit 1 ;;
  esac
done

say "5. Add transactions; the third one breaks the budget rule"
api POST /api/transactions "{\"amount\":4000.00,\"category\":\"Продукты\",\"description\":\"Пятёрочка\",\"date\":\"$FROM\",\"kind\":\"expense\"}"
ok "4000.00 -> $LAST_STATUS (budget usage $(number "$LAST_BODY" usage_percent)%)"

api POST /api/transactions "{\"amount\":6000.00,\"category\":\"Продукты\",\"description\":\"Перекрёсток\",\"date\":\"$FROM\",\"kind\":\"expense\"}"
ok "6000.00 -> $LAST_STATUS (budget usage $(number "$LAST_BODY" usage_percent)%)"

api POST /api/transactions "{\"amount\":7000.00,\"category\":\"Продукты\",\"description\":\"Азбука вкуса\",\"date\":\"$FROM\",\"kind\":\"expense\"}"
if [ "$LAST_STATUS" = "409" ]; then
  ok "7000.00 -> 409, transaction rejected (nothing was written)"
  printf '%s\n' "$LAST_BODY"
else
  fail "expected 409 budget_exceeded, got $LAST_STATUS: $LAST_BODY"; exit 1
fi

api POST /api/transactions "{\"amount\":2500.00,\"category\":\"Кафе\",\"description\":\"Обед\",\"date\":\"$FROM\"}"
ok "2500.00 cafe -> $LAST_STATUS"
api POST /api/transactions "{\"kind\":\"income\",\"amount\":120000.00,\"category\":\"Зарплата\",\"description\":\"Аванс\",\"date\":\"$FROM\"}"
ok "income 120000.00 -> $LAST_STATUS"

say "6. Report: cache MISS, then cache HIT"
api GET "/api/reports/summary?from=$FROM&to=$TO"
cache1="$(header X-Cache | tr -d '[:space:]')"
ok "first call -> $LAST_STATUS, X-Cache=${cache1:-?}"
printf '%s\n' "$LAST_BODY"

api GET "/api/reports/summary?from=$FROM&to=$TO"
cache2="$(header X-Cache | tr -d '[:space:]')"
ok "second call -> $LAST_STATUS, X-Cache=${cache2:-?} (served from Redis)"
if [ "${cache2:-}" != "HIT" ]; then warn "expected X-Cache: HIT on the second call"; fi

say "7. Bulk import through the worker pool"
api POST /api/transactions/bulk "{\"items\":[
  {\"amount\":900.00,\"category\":\"Транспорт\",\"description\":\"Метро\",\"date\":\"$FROM\"},
  {\"amount\":400.00,\"category\":\"Транспорт\",\"description\":\"Автобус\",\"date\":\"$FROM\"},
  {\"amount\":9000.00,\"category\":\"Транспорт\",\"description\":\"Такси\",\"date\":\"$FROM\"}
]}"
ok "bulk -> $LAST_STATUS: accepted=$(number "$LAST_BODY" accepted) rejected=$(number "$LAST_BODY" rejected)"

say "8. CSV import with a broken row"
CSV=$'date,category,amount,description,kind\n'"$FROM"$',Кафе,320.50,Кофе,\n'"$FROM"$',Кафе,abc,Битая строка,\n'
status=$(printf '%s' "$CSV" | curl -sS -o /tmp/spendwise-import.json -w '%{http_code}' \
  -X POST "$BASE_URL/api/transactions/import?dry_run=false" \
  -H 'Content-Type: text/csv' -H "Authorization: Bearer $TOKEN" --data-binary @-)
ok "CSV import -> $status"
cat /tmp/spendwise-import.json; printf '\n'; rm -f /tmp/spendwise-import.json

say "9. CSV export"
status=$(curl -sS -o demo-export.csv -w '%{http_code}' \
  "$BASE_URL/api/transactions/export.csv?from=$FROM&to=$TO" \
  -H "Authorization: Bearer $TOKEN")
ok "export -> $status, saved to demo-export.csv"
head -n 4 demo-export.csv

say "10. Final report (cache invalidated by the writes above)"
api GET "/api/reports/summary?from=$FROM&to=$TO&refresh=true"
ok "report -> $LAST_STATUS"
printf '%s\n' "$LAST_BODY"

say "Done"
ok "Everything above is also documented in README.md and docs/google-sheets-demo.md."
