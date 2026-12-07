# Contributing to tillcredit-indexer

Thanks for helping. This repo is part of TillCredit, which has three repos:
[contracts](https://github.com/Tillcredit/tillcredit-contracts),
[app](https://github.com/Tillcredit/tillcredit-app) and this indexer.

## Finding work

- Look for open issues labelled `good first issue`, `help wanted`, or one of the complexity
  labels (`complexity: low`, `complexity: medium` or `complexity: high`).
- Comment on the issue before you start, so that two people don't take the same task.
- If you want to propose a larger change, open an issue first to discuss it.

## Setup

```bash
cp .env.example .env
createdb tillcredit && createdb tillcredit_test
set -a; source .env; set +a
go run ./cmd/indexer
TEST_DATABASE_URL=postgres://localhost/tillcredit_test go test ./...
```

## Rules

- **Branches:** `feat/<short-name>`, `fix/<short-name>` or `docs/<short-name>` off `main`. `main` is
  protected, so all changes go through a PR with a passing CI.
- **Commits:** use [Conventional Commits](https://www.conventionalcommits.org/), for example
  `feat(api): add /v1/lots pagination` or `fix(ingest): retry on 503`. Make one logical change per
  commit, and never commit secrets or `.env`.
- **Before pushing:** run `gofmt -l .` (it must print nothing), `go vet ./...`, and
  `go test ./...` with `TEST_DATABASE_URL` set.
- **Database changes:** add a new numbered file under `internal/db/migrations/`. Never edit a
  migration that has already been released.
- **New events:** if a contract adds an event, update `events.Shapes`, the projection in
  `internal/store/store.go`, and the tests in the same PR.
- **Amounts:** use `numeric(39,0)` in SQL and decimal strings in JSON. Never use floats.

## Pull requests

Fill in what changed, why, and how you tested it. Link the issue (`Closes #12`). Keep PRs
small and focused. A reviewer may ask for tests.
