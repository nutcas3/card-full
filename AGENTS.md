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
- Phase 3 issuing: parties/cardholder KYC store, card programs/cards/controls stores, authorization decision service (controls, velocity, insufficient funds, duplicate STAN/RRN retransmission), reversal and expiry release, clearing capture with partial/multi-clearing and force-post fallback, fee recognition with statutory tax split, HTTP endpoints (parties, cards, controls, freeze/unfreeze, authorization lookup).
- Accounting model: cardholder funding accounts are credit-normal LIABILITY accounts (money owed to cardholders). Capture journals DEBIT the hold account and CREDIT the settlement counterparty. Fixtures fund accounts with DEBIT bank-asset / CREDIT cardholder-liability.
- Clearing boundary: capture amounts are capped at the remaining hold and the excess is recorded as mismatch_amount on the clearing record; excess direct-debit handling is not yet implemented. Late clearing after reversal/expiry force-posts (direct debit) linked to the authorization.
