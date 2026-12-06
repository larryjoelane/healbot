#!/usr/bin/env bash
# Enable one sample bug at a time and call its endpoint so Application Insights
# can fill AppExceptions, AppRequests, AppDependencies, and AppTraces.
# Does not loop. F1 shares 60 CPU minutes per day across both apps.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  scripts/trigger-bugs.sh --api-url URL --admin-token TOKEN (--bug NAME | --all)

Bugs:
  null-ref          GET /api/widgets/99999
  off-by-one        GET /api/widgets
  sql-bad-column    GET /api/reports/prices
  n-plus-one        GET /api/widgets/with-notes
  sql-injection     GET /api/widgets/search  (a quote, then a tautology)
  secret-in-logs    GET /api/diag/connection
  slow-leak         GET /api/reports/latency  (about 20 seconds, one 16 MB buffer)
  swallowed         POST /api/widgets/1/price
  bad-container     POST /api/notes
  retry-storm       GET /api/dependencies/check

--all runs each bug once, including slow-leak. The script resets every switch
before and after. Wait a few minutes, then run the KQL in the sample README.
Workspace ingestion is not instant.
EOF
}

API=""
TOKEN=""
BUG=""
ALL=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --api-url)
      API="${2:-}"
      shift 2
      ;;
    --admin-token)
      TOKEN="${2:-}"
      shift 2
      ;;
    --bug)
      BUG="${2:-}"
      shift 2
      ;;
    --all)
      ALL=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      printf 'Unknown argument: %s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ -z "$API" || -z "$TOKEN" ]]; then
  usage >&2
  exit 2
fi
if [[ "$ALL" -eq 1 && -n "$BUG" ]]; then
  printf 'Pass --all or --bug, not both.\n' >&2
  exit 2
fi
if [[ "$ALL" -eq 0 && -z "$BUG" ]]; then
  usage >&2
  exit 2
fi
if ! command -v curl >/dev/null 2>&1; then
  printf 'Missing required command: curl\n' >&2
  exit 1
fi

API="${API%/}"
failed=0
LAST_CODE=""

call() {
  local method="$1"
  local path="$2"
  local max_time="$3"
  local body="${4:-}"
  local tmp code
  tmp="$(mktemp)"
  if [[ -n "$body" ]]; then
    code="$(curl -sS --max-time "$max_time" -o "$tmp" -w '%{http_code}' -X "$method" \
      -H "Content-Type: application/json" \
      -H "X-Admin-Token: ${TOKEN}" \
      --data "$body" \
      "${API}${path}" || true)"
  else
    code="$(curl -sS --max-time "$max_time" -o "$tmp" -w '%{http_code}' -X "$method" \
      -H "X-Admin-Token: ${TOKEN}" \
      "${API}${path}" || true)"
  fi
  if [[ -z "$code" ]]; then
    code="000"
  fi
  LAST_CODE="$code"
  printf '%s %s -> %s\n' "$method" "$path" "$code"
  if [[ -s "$tmp" ]]; then
    head -c 300 "$tmp"
    printf '\n'
  fi
  rm -f "$tmp"
}

call_query() {
  local query="$1"
  local tmp code
  tmp="$(mktemp)"
  code="$(curl -sS -G --max-time 60 -o "$tmp" -w '%{http_code}' \
    --data-urlencode "q=${query}" \
    -H "X-Admin-Token: ${TOKEN}" \
    "${API}/api/widgets/search" || true)"
  if [[ -z "$code" ]]; then
    code="000"
  fi
  LAST_CODE="$code"
  printf 'GET /api/widgets/search?q=... -> %s\n' "$code"
  if [[ -s "$tmp" ]]; then
    head -c 300 "$tmp"
    printf '\n'
  fi
  rm -f "$tmp"
}

expect() {
  local want="$1"
  if [[ "$LAST_CODE" != "$want" ]]; then
    printf 'Expected HTTP %s, got %s.\n' "$want" "$LAST_CODE" >&2
    failed=1
  fi
}

reset_bugs() {
  call POST /api/admin/bugs/reset 30
  if [[ "$LAST_CODE" != "200" ]]; then
    printf 'Could not reset bugs (HTTP %s). Check the admin token.\n' "$LAST_CODE" >&2
    exit 1
  fi
}

enable_only() {
  local json="$1"
  reset_bugs
  call POST /api/admin/bugs 30 "$json"
  if [[ "$LAST_CODE" != "200" ]]; then
    printf 'Could not enable %s (HTTP %s).\n' "$json" "$LAST_CODE" >&2
    exit 1
  fi
}

warmup() {
  local label="$1"
  local path="$2"
  local ok code
  ok=0
  printf 'Warming %s%s\n' "$API" "$path"
  for _ in 1 2 3 4 5 6 7 8 9 10 11 12; do
    code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' "${API}${path}" || true)"
    if [[ "$code" == "200" ]]; then
      ok=1
      break
    fi
    sleep 5
  done
  if [[ "$ok" -ne 1 ]]; then
    printf '%s did not return 200. A free SQL database may still be resuming, or the app is cold because F1 has no Always On.\n' "$label" >&2
    exit 1
  fi
}

run_bug() {
  local name="$1"
  printf '\n== %s ==\n' "$name"
  case "$name" in
    null-ref)
      enable_only '{"nullRef":true}'
      call GET /api/widgets/99999 60
      expect 500
      ;;
    off-by-one)
      enable_only '{"offByOne":true}'
      call GET /api/widgets 60
      expect 500
      ;;
    sql-bad-column)
      enable_only '{"sqlBadColumn":true}'
      call GET /api/reports/prices 60
      expect 500
      ;;
    n-plus-one)
      enable_only '{"nPlusOne":true}'
      call GET /api/widgets/with-notes 60
      expect 200
      ;;
    sql-injection)
      enable_only '{"sqlInjection":true}'
      call_query "'"
      expect 500
      call_query "' OR '1'='1' -- "
      expect 200
      ;;
    secret-in-logs)
      enable_only '{"secretInLogs":true}'
      call GET /api/diag/connection 60
      expect 200
      printf 'The SQL connection string was written to the app log. It shows up in AppTraces, not in this output.\n'
      ;;
    slow-leak)
      printf 'One call. It waits about 20 seconds and keeps a 16 MB buffer. Do not repeat it on F1.\n'
      enable_only '{"slowLeak":true}'
      call GET /api/reports/latency 90
      expect 500
      ;;
    swallowed)
      enable_only '{"swallowed":true}'
      call POST /api/widgets/1/price 60
      expect 200
      ;;
    bad-container)
      enable_only '{"badContainer":true}'
      call POST /api/notes 60 '{"name":"trigger.txt","body":"hello"}'
      expect 500
      ;;
    retry-storm)
      enable_only '{"retryStorm":true}'
      call GET /api/dependencies/check 60
      expect 500
      ;;
    *)
      printf 'Unknown bug: %s\n' "$name" >&2
      usage >&2
      exit 2
      ;;
  esac
}

warmup health /health
warmup widgets /api/widgets

if [[ "$ALL" -eq 1 ]]; then
  for name in null-ref off-by-one sql-bad-column n-plus-one sql-injection secret-in-logs slow-leak swallowed bad-container retry-storm; do
    run_bug "$name"
  done
else
  run_bug "$BUG"
fi

reset_bugs
printf '\nSwitches are off. Wait a few minutes, then run the KQL in samples/buggy-api/README.md.\n'
exit "$failed"
