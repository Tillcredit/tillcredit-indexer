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
- **Decode** (`internal/events`) checks every event against the shapes of the 17 contract
  `#[contractevent]` structs. Amounts are kept as exact decimal strings (`i128`, 7 decimals).
- **Project** (`internal/store`) inserts the raw event once (`ON CONFLICT DO NOTHING`) and only
  then updates the funders, dealers, credit_lines, redemptions, lots, deliveries and payouts tables.
- **Serve** (`internal/api`) is read-only JSON with CORS limited to the configured origins.

## API

| Method | Path | Returns |
| --- | --- | --- |
| GET | `/v1/health` | last ingested ledger, seconds since last poll |
| GET | `/v1/stats` | farmers, dealers, funders, redeemed, repaid, paid to farmers, levy |
| GET | `/v1/activity?limit=20` | latest decoded events (1–200) |
| GET | `/v1/farmers/{G…}` | credit line, redemptions and harvest payouts |
| GET | `/v1/dealers` | dealers with redemption totals |
| GET | `/v1/dealers/{G…}/redemptions` | one dealer's redemptions |
| GET | `/v1/funders/{G…}` | shares, deposited and withdrawn |
| GET | `/v1/lots?buyer=&status=` | lots (`open`, `paid`, `settled`, `cancelled`) |
| GET | `/v1/lots/{id}` | lot, deliveries and payouts |
| POST | `/v1/demo/onboard` | **testnet only**: `{"address":"G…"}` gets 500 TUSDC and a 300 TUSDC credit line (8%, 120 days), once per address |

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

Tests need a disposable database, because the schema is dropped on every run:

```bash
TEST_DATABASE_URL=postgres://localhost/tillcredit_test go test ./...
```

The event decoder tests run against real `getEvents` output from the testnet deployment
(`internal/events/testdata/testnet_events.json`).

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

## Testnet deployment (v0.1.0)

| | Contract |
| --- | --- |
| credit-pool | [`CDVDQHT6…GXOLC`](https://stellar.expert/explorer/testnet/contract/CDVDQHT64F23WSYKJI5S5OAB23OF2N4DPMY4XR6ILZXZDNRLPETGXOLC) |
| input-voucher | [`CBQLEXWS…36SMR`](https://stellar.expert/explorer/testnet/contract/CBQLEXWSR7TIDWC223266VFYLCJZ5F2CN4DLYGZ6BPZ3N2XTHVZ36SMR) |
| harvest-settlement | [`CB4RRVJM…6JTFD`](https://stellar.expert/explorer/testnet/contract/CB4RRVJM5WMP5C2LYIZYPBDW6HV7UILMU4I2GGWMFBZJ6CJNXN26JTFD) |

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
