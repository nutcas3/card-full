# full_card working notes

## Verification
- `go vet ./... && go build ./... && go test ./...` — full suite; integration tests use testcontainers (`postgres:19.0-alpine3.23`) so expect several minutes.
- Package-focused runs: `go test ./internal/<pkg>` (each test spins its own Postgres container via `internal/testutil.StartPostgres`).

## Conventions
- Money: `github.com/shopspring/decimal` in Go, `NUMERIC(38,18)` in Postgres; never floats.
- Migrations: sequential `migrations/YYYYMMDDHHMMSS_name.up.sql/.down.sql`, run with `database.RunMigrations(ctx, db, "migrations")` (path relative to the test package, e.g. `../../migrations`).
- Financial mutations require idempotency keys; stores compare request hashes and return `ErrIdempotencyConflict` on key reuse with a different payload.
- Ledger writes run in serializable transactions with retry on SQLSTATE 40001/40P01; journal/posting/tax history tables are immutable via DB triggers; corrections use reversal journals.
- Tests live in external test packages (`package x_test`) sharing helpers within the same package directory.

## Git constraints (user requirements)
- Multiple small commits per logical change; never commit `best-practice.md` (must stay untracked).
- No `Co-Authored-By` or generator attribution trailers in commit messages.

## Domain status
- Phase 1 ledger: complete (assets, accounts, journals, balances, holds, reversals, idempotency records, outbox).
- Phase 2 tax: complete (rule packages, declarative evaluator, immutable calculation audit, preview/reload/packages/liabilities endpoints, Kenya example fixture in `configs/tax_rules`).
- Phase 3 issuing: parties/cardholder KYC store, card programs/cards/controls stores, authorization decision service (controls, velocity, insufficient funds, duplicate STAN/RRN retransmission), reversal and expiry release. Remaining: clearing capture (needs ledger CaptureHold primitive supporting partial capture), force-post handling, issuer fee/tax recognition hooks, HTTP wiring of issuing endpoints.
