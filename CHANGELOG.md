# Changelog

## Unreleased

### Added

- Contracts v0.4.0, all 13 new events. Lots show the weight each farmer signed for (`signed_kg`) and follow
  corrections. Credit lines have `due_at` and `late_repayments`. Dealers have `pending` while they wait for
  the guardian. Deploy this version before the contracts are upgraded: older versions skip these events.
- `/v1/stats/daily?from=&to=`: money spent at dealers, repaid, paid to farmers and taken as levy, per
  UTC day. The days add up to the totals in `/v1/stats`.

### Fixed

- The quick start failed: `source .env` broke on the unquoted network passphrase. It is now quoted, and
  quoted values also work with `docker run --env-file`. A quoted public passphrase can no longer get past
  the check that refuses the demo endpoint on mainnet.

## v0.3.0 (2026-12-29)

### Added

- The index is **checked against the contracts** every 10 minutes: total shares, lent principal and
  farmers' debts. `/v1/health` reports the result.
- **History survives a lost database.** `/v1/export` serves every event, a daily workflow publishes
  it, and an empty database restores from it at startup.
- Contracts v0.3.0: withdrawal queue (`/v1/withdrawals`, and `queued` on funders) and operator events.
- **Paging** through the whole history: `/v2/activity` and `/v2/lots` return `{items, next_cursor}`.
  `/v1` is unchanged.
- **Prometheus metrics** at `/metrics`: ingest lag, events by name, RPC errors, latency by route,
  skipped ledgers and mismatches with the contracts.
- OpenAPI 3.1 spec at `/v1/openapi.json`. Tests fail if it and the code disagree.
- Rate limit on testnet onboarding: 3 per hour per IP and 60 in total, both configurable.

### Fixed

- CI failed on `main` after the linter was added.

## v0.2.0 (2026-12-24)

### Fixed

- **Ingestion could stop for good.** If the indexer was offline longer than the RPC retention
  window (about 7 days), or its database was replaced, every request failed. It now resumes from
  the oldest ledger available and reports the gap as `skipped_ledgers` in `/v1/health`.
- **A second deployment would have mixed two histories**, because lot ids restart at 1. Each set of
  contracts now has its own Postgres schema.

### Added

- All events of contracts v0.2.0 (26 event types, up from 17).
- `/v1/farmers/{address}` returns direct repayments and money held for the farmer to claim.
- Ingest tests against a fake RPC server: restart, redelivered page, RPC failure, expired start
  ledger, long outage.

## v0.1.0 (2026-12-07)

First release: event ingestion, REST API and testnet onboarding.
