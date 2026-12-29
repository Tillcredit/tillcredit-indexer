# Notes for coding agents

Read [CONTRIBUTING.md](CONTRIBUTING.md) first; its rules apply to everyone. The contracts' behaviour is defined
in `docs/SPEC.md` of tillcredit-contracts.

- Flow: `internal/ingest` → `internal/events` (decode) → `internal/store` (projections) → `internal/api`.
- Replaying the event log must always rebuild the same tables. Projections use only event data, never the clock
  or the network.
- Migrations are append-only. `internal/api/openapi.json` must match the routes and the JSON; tests check both.
- Unknown events are skipped, so a new contract event must be supported and deployed here before the contracts emit it.
- Database tests need a throwaway Postgres in `TEST_DATABASE_URL`; without it they are skipped, not passed.
- The person who opens the pull request must understand and have tested every line in it.
