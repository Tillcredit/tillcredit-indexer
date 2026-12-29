<p align="center"><img src=".github/assets/banner.svg" alt="TillCredit" width="100%"></p>

<p align="center">
  <a href="https://github.com/Tillcredit/tillcredit-indexer/actions/workflows/ci.yml"><img src="https://github.com/Tillcredit/tillcredit-indexer/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <img src="https://img.shields.io/badge/go-1.26-00ADD8?logo=go" alt="Go 1.26">
  <img src="https://img.shields.io/badge/stellar-testnet-7D00FF?logo=stellar" alt="Stellar testnet">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License"></a>
</p>

# tillcredit-indexer

The read side of **TillCredit**. This Go service follows the three TillCredit Soroban contracts
on Stellar, stores every event in Postgres, and serves the JSON API that the web app uses for
history, stats and lot pages. On testnet it can also onboard a reviewer's wallet: it sends demo
TUSDC and opens a credit line.

**Live API (testnet):** [https://tillcredit-indexer.onrender.com/v1/health](https://tillcredit-indexer.onrender.com/v1/health), hosted on Render's free plan. After
15 minutes without traffic it goes to sleep, so the first request can take about a minute.

| Repo | Role |
| --- | --- |
| [tillcredit-contracts](https://github.com/Tillcredit/tillcredit-contracts) | Soroban contracts: `credit-pool`, `input-voucher`, `harvest-settlement` |
| [tillcredit-app](https://github.com/Tillcredit/tillcredit-app) | Next.js web app and TypeScript SDK |
| **tillcredit-indexer** | Event ingester, Postgres projections and REST API (this repo) |

**Documentation:** [https://tillcredit.github.io/tillcredit-contracts/](https://tillcredit.github.io/tillcredit-contracts/)

## How it works

```
Soroban RPC getEvents ──► decode (XDR → typed event) ──► Postgres
   (3 contract ids)          internal/events              events + projections
                                                               │
                         chi REST API  ◄───────────────────────┘
                         /v1/...  ──► tillcredit-app
```

- **Ingest** (`internal/ingest`) polls `getEvents` for the three contract ids and pages with
  the RPC cursor. Each page and the cursor after it are written in one transaction, so a crash
  can't skip or double-count events.
- **Decode** (`internal/events`) checks every event against the shapes of the 30 contract
  `#[contractevent]` structs. Amounts are kept as exact decimal strings (`i128`, 7 decimals).
- **Project** (`internal/store`) inserts the raw event once (`ON CONFLICT DO NOTHING`) and only
  then updates the funders, dealers, credit_lines, redemptions, lots, deliveries and payouts tables.
- **Reconcile** (`internal/reconcile`) compares total shares, lent principal and farmers' debts
  with the contracts every 10 minutes. A difference that lasts is counted in `/v1/health`.
- **Serve** (`internal/api`) is read-only JSON with CORS limited to the configured origins.

## API

| Method | Path | Returns |
| --- | --- | --- |
| GET | `/v1/health` | last ingested ledger, seconds since last poll, ledgers missed, last check against the contracts |
| GET | `/v1/stats` | farmers, dealers, funders, redeemed, repaid, paid to farmers, levy |
| GET | `/v1/stats/daily?from=&to=` | money moved per UTC day, up to 366 days (default: the last 30) |
| GET | `/v1/activity?limit=20` | latest decoded events (1–200) |
| GET | `/v1/farmers/{G…}` | credit line, redemptions, harvest payouts, direct repayments, money held to claim |
| GET | `/v1/dealers` | dealers with redemption totals |
| GET | `/v1/dealers/{G…}/redemptions` | one dealer's redemptions |
| GET | `/v1/funders/{G…}` | shares, queued shares, deposited and withdrawn |
| GET | `/v1/withdrawals?funder=&status=` | withdrawal queue (`waiting`, `paid`, `returned`) |
| GET | `/v1/lots?buyer=&status=` | lots (`open`, `paid`, `settled`, `cancelled`) |
| GET | `/v1/lots/{id}` | lot, deliveries and payouts |
| GET | `/v2/activity?limit=&cursor=` | every event, newest first, in pages: `{items, next_cursor}` |
| GET | `/v2/lots?buyer=&status=&limit=&cursor=` | every lot, newest first, in pages |
| GET | `/metrics` | Prometheus metrics |
| GET | `/v1/export` | every event as JSON Lines, to restore a database |
| GET | `/v1/openapi.json` | OpenAPI 3.1 description of this API ([source](internal/api/openapi.json)) |
| POST | `/v1/demo/onboard` | **testnet only**: `{"address":"G…"}` gets 500 TUSDC and a 300 TUSDC credit line (8%, 120 days), once per address, 3 per hour per IP |

Errors use the envelope `{"error":{"code":"…","message":"…"}}`.

## Quick start

Requirements: Go 1.26, and Postgres 15 or later.

```bash
git clone https://github.com/Tillcredit/tillcredit-indexer
cd tillcredit-indexer
cp .env.example .env              # testnet contract ids are already filled in
createdb tillcredit
set -a; source .env; set +a
go run ./cmd/indexer              # migrates, starts ingesting, serves :8080
curl localhost:8080/v1/stats
```

Tests drop and recreate their own `tc_test_*` schemas, so use a database you can spare:

```bash
TEST_DATABASE_URL=postgres://localhost/tillcredit_test go test ./...
```

The event decoder tests run against real `getEvents` output from the testnet deployment
(`internal/events/testdata/testnet_events.json`).

### Monitoring

`/metrics` is in the Prometheus text format. Useful alerts:

| Alert when | Meaning |
| --- | --- |
| `tillcredit_ingest_lag_seconds > 300` | ingestion has stopped |
| `delta(tillcredit_skipped_ledgers[1h]) > 0` | history was lost and needs a snapshot restore |
| `tillcredit_reconciliation_mismatches > 0` | the index disagrees with the contracts |
| `tillcredit_database_up == 0` | the database can't be read |

### Reading the whole history

`/v1` lists return the newest rows only. `/v2` lists return `{"items": [...], "next_cursor": "..."}`:
pass `next_cursor` back as `?cursor=` until it is `null`. New events never shift a page.

### Docker / Render

```bash
docker build -t tillcredit-indexer .
docker run --env-file .env -p 8080:8080 tillcredit-indexer
```

`render.yaml` is a Render Blueprint for the service plus managed Postgres. Enter
`DEMO_ISSUER_SECRET` and `DEMO_ADMIN_SECRET` in the dashboard. They are never committed.

## Configuration

See [`.env.example`](.env.example). Startup fails on any invalid value. `DEMO_ENABLED=true` is
refused when `NETWORK_PASSPHRASE` is the public network.

## Deployments and recovery

- **Each set of contracts gets its own Postgres schema** (`tc_…`, derived from the three contract
  ids). Lot ids restart at 1 on a new deployment, so sharing tables would mix two histories.
  Changing the contract ids starts clean and keeps the old data.
- **A new database restores its own history.** A daily workflow publishes `/v1/export` as a release
  asset. An empty database loads it from `SNAPSHOT_URL` and then continues from RPC. A snapshot of
  other contracts, or one that is cut short, is refused.
- **A week offline does not stop ingestion.** Public RPC keeps about 7
  days of events. If the saved position is older than that, the indexer resumes from the oldest
  ledger still available and reports the gap as `skipped_ledgers` in `/v1/health`. Above zero
  means history and totals may be incomplete. Balances and debts shown in the app come from the
  contracts and are not affected.

## Testnet deployment (v0.3.0)

| | Contract |
| --- | --- |
| credit-pool | [`CCG2N6DM…V6XE2`](https://stellar.expert/explorer/testnet/contract/CCG2N6DMY2VBSOHWXS3NBU7LGRVSR4GDZWD4O3DWMET3NYJYA4KV6XE2) |
| input-voucher | [`CDBV2FAZ…DCBCX`](https://stellar.expert/explorer/testnet/contract/CDBV2FAZEBXJ3OCKW2VAO42NP3CBTYWIUI4P4OIHE2VUJCCX63IDCBCX) |
| harvest-settlement | [`CBQXI6FE…BNIOU`](https://stellar.expert/explorer/testnet/contract/CBQXI6FE3WRO4IRSWWRPPNGCT3QOFQGBDX7G4QPA44FYTHCMCYOBNIOU) |

## Contributing

Issues labelled `good first issue` and `help wanted` are scoped for new contributors. Read
[CONTRIBUTING.md](CONTRIBUTING.md) before opening a PR. To report vulnerabilities, see
[SECURITY.md](SECURITY.md).

## Maintainers

| Name | GitHub | Contact |
| --- | --- | --- |
| oluwa1to9-web | [@oluwa1to9-web](https://github.com/oluwa1to9-web) | [Open an issue](https://github.com/Tillcredit/tillcredit-indexer/issues) |

## Contributors

<a href="https://github.com/Tillcredit/tillcredit-indexer/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=Tillcredit/tillcredit-indexer" alt="Contributors">
</a>

## License

[Apache-2.0](LICENSE)
