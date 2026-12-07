#!/usr/bin/env bash
# Creates every planned tillcredit-indexer issue, with labels, in one run.
# Usage: scripts/create-issues.sh  |  DRY_RUN=1 scripts/create-issues.sh  |  REPO=you/fork …
# Safe to re-run: labels are upserted and issues with an existing title are skipped.
DEFAULT_REPO="Tillcredit/tillcredit-indexer"
# --- shared helpers (same in all three TillCredit repos) ---------------------------
set -euo pipefail
REPO="${REPO:-$DEFAULT_REPO}"
DRY_RUN="${DRY_RUN:-0}"
command -v gh >/dev/null || { echo "gh CLI is required" >&2; exit 1; }

label() { # name color description
  if [ "$DRY_RUN" = 1 ]; then echo "label: $1"; return; fi
  gh label create "$1" --repo "$REPO" --color "$2" --description "$3" --force >/dev/null
}

common_labels() {
  label "type: feature"       "1d76db" "New functionality"
  label "type: bug"           "d73a4a" "Something is wrong"
  label "type: test"          "0e8a16" "Tests and verification"
  label "type: docs"          "0075ca" "Documentation"
  label "type: chore"         "cfd3d7" "Tooling, CI, maintenance"
  label "complexity: low"     "c2e0c6" "A few hours; good for newcomers"
  label "complexity: medium"  "fbca04" "One to three days"
  label "complexity: high"    "b60205" "Multi-day; needs design discussion first"
  label "good first issue"    "7057ff" "Good for newcomers"
  label "help wanted"         "008672" "Extra attention is needed"
}

EXISTING=""
load_existing() {
  [ "$DRY_RUN" = 1 ] && return
  EXISTING="$(gh issue list --repo "$REPO" --state all --limit 500 --json title --jq '.[].title')"
}

# issue "title" "label,label" "summary" "criterion|criterion|…" "tech stack"
issue() {
  local title="$1" labels="$2" summary="$3" criteria="$4" stack="$5" body
  if grep -Fxq -- "$title" <<<"$EXISTING"; then echo "skip (exists): $title"; return; fi
  body="## Summary
$summary

## Acceptance Criteria
$(tr '|' '\n' <<<"$criteria" | sed 's/^/- [ ] /')

## Tech Stack
$stack"
  if [ "$DRY_RUN" = 1 ]; then printf '\n=== %s [%s]\n%s\n' "$title" "$labels" "$body"; return; fi
  gh issue create --repo "$REPO" --title "$title" --label "$labels" --body "$body" >/dev/null
  echo "created: $title"
}
# ----------------------------------------------------------------------------------

common_labels
label "api"    "5319e7" "internal/api"
label "ingest" "5319e7" "internal/ingest and internal/events"
label "store"  "5319e7" "internal/store and migrations"
load_existing

GO="Go 1.26, pgx v5, chi v5, go-stellar-sdk, PostgreSQL"

issue "feat(api): cursor pagination for activity and lots" \
  "type: feature,complexity: medium,api" \
  "/v1/activity and /v1/lots return at most 200 rows with no way to page. Add opaque cursor pagination (\`?cursor=&limit=\`) with \`next_cursor\` in the response." \
  "stable ordering by (ledger, id) and lot id|cursor is opaque and validated|response wraps rows in {items, next_cursor} under /v2 or with a documented migration path|integration tests for page boundaries" \
  "$GO"

issue "feat(api): daily time series for the stats page" \
  "type: feature,complexity: medium,api,store" \
  "Add /v1/stats/daily with per-day redeemed, repaid, paid-to-farmers and levy totals, so the app can chart growth." \
  "materialised by SQL over events or projections, with no N+1 queries|from and to query params with validation|amounts as decimal strings|tests on fixture data" \
  "$GO"

issue "feat(ingest): backfill beyond the RPC retention window" \
  "type: feature,complexity: high,ingest,help wanted" \
  "Soroban RPC keeps about 7 days of events. If the indexer starts later than that, history is lost. Add a backfill path from history archives or a Galexie data lake, then switch to RPC." \
  "design note on the source (archives, Galexie or a Hubble export)|backfill command that writes through the same ApplyPage path|idempotent, so it can overlap RPC ingestion safely|documented runtime for a 30-day backfill" \
  "$GO, go-stellar-sdk ingest"

issue "feat(api): per-IP rate limit on demo onboarding" \
  "type: feature,complexity: low,api,good first issue" \
  "POST /v1/demo/onboard is limited to one call per address, but a script can create unlimited addresses. Add an in-memory per-IP limit, for example 3 per hour." \
  "limiter keyed on the RealIP middleware result|429 with the standard error envelope and a Retry-After header|limit configurable by env|unit test" \
  "$GO"

issue "feat: Prometheus metrics endpoint" \
  "type: feature,complexity: medium,ingest,api" \
  "Expose /metrics with ingest lag, events applied by name, RPC errors, and HTTP latency by route." \
  "prometheus client_golang|metrics registered once, labels bounded (route pattern, not raw path)|documented in README|scrape works on Render" \
  "$GO, Prometheus"

issue "test(ingest): fake RPC server for cursor resume and retries" \
  "type: test,complexity: medium,ingest" \
  "The ingest loop has no tests. Use an httptest JSON-RPC server that serves pages of fixture events to prove resume from a saved cursor, back-off on errors, and immediate refetch on full pages." \
  "fake server implements getEvents with cursors|test kills and restarts Step mid-stream with no duplicates or gaps|test for transient 503 then success|runs in CI with the Postgres service" \
  "$GO"

issue "feat(api): server-sent events stream of new contract events" \
  "type: feature,complexity: high,api,help wanted" \
  "Let the app update live without polling: GET /v1/stream sends each newly applied event as SSE." \
  "fan-out from ApplyPage without blocking ingestion|heartbeat comments and client reconnect with Last-Event-ID|CORS applies|load test with 200 clients" \
  "$GO"

issue "feat(store): reconcile projections against on-chain state" \
  "type: feature,complexity: high,store,help wanted" \
  "Projections are derived from events only. Add a periodic job that simulates \`debt_of\` and \`credit_line\` for active farmers and logs (or exposes) any mismatch." \
  "job runs on an interval with bounded RPC calls|mismatches logged with the farmer and both values|metric or /v1/health field for the mismatch count|tests with a stubbed simulator" \
  "$GO"

issue "docs(api): publish an OpenAPI spec" \
  "type: docs,complexity: low,api,good first issue" \
  "Write openapi.yaml for every /v1 route, with schemas matching the JSON in internal/store/queries.go." \
  "OpenAPI 3.1 file at the repo root|validated in CI with a linter|linked from the README" \
  "OpenAPI 3.1"

issue "feat(demo): process onboarding requests in a queue" \
  "type: feature,complexity: medium,api" \
  "Onboarding holds a mutex for the whole payment and open_credit round trip (around 10 s), so concurrent reviewers wait in line on open HTTP requests. Return 202 with a job id and process jobs in the background." \
  "jobs table with pending, done and failed states|POST returns 202 and the job id; GET /v1/demo/onboard/{id} returns status and tx hashes|worker survives restarts|app /demo page updated in a linked PR" \
  "$GO"

issue "chore(ci): add golangci-lint" \
  "type: chore,complexity: low,good first issue" \
  "Add a golangci-lint config (errcheck, staticcheck, gosec, revive) and a CI job, and fix any findings." \
  ".golangci.yml committed|CI job named lint|zero findings on main" \
  "$GO, golangci-lint"

echo "done: $REPO"
