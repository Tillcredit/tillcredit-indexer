# Changelog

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
