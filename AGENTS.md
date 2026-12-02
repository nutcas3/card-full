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
- Phase 4 acquiring: merchants/fee schedules/reserves stores with immutable schedule versioning; MDR waterfall decomposition (mdr = rate*gross + fixed; markup = mdr − interchange − scheme; reserve on net-of-fees); authorization/capture/reversal/refund state machine on `acquiring_transactions` + `acquiring_events` (unique idempotency keys; journals posted first with derived keys so crash-retries converge); capture journals use the net settlement model — scheme receivable debit is gross less interchange/scheme, pass-through costs are analytical metadata, not expense postings; fee tax recognition evaluates GATEWAY_FEE rules on markup+gateway, persists the immutable calculation, and reclassifies collected tax from revenue to liability (withheld lines audit-only, not journal-mapped). Endpoints: merchants onboard/activate/suspend/fee-schedules, acquiring authorize/capture/reverse/refund/lookup. cmd/api wires acquiring only when `ACQUIRER_*_ACCOUNT_ID` env vars plus `ACQUIRING_STATIC_APPROVALS=true` are set (sandbox static approver; ISO 8583 switch adapter is a later phase). Remaining: clearing batch ingestion, settlement cycles.
- Phase 3 issuing: parties/cardholder KYC store, card programs/cards/controls stores, authorization decision service (controls, velocity, insufficient funds, duplicate STAN/RRN retransmission), reversal and expiry release, clearing capture with partial/multi-clearing and force-post fallback, fee recognition with statutory tax split, HTTP endpoints (parties, cards, controls, freeze/unfreeze, authorization lookup).
- Accounting model: cardholder funding accounts are credit-normal LIABILITY accounts (money owed to cardholders). Capture journals DEBIT the hold account and CREDIT the settlement counterparty. Fixtures fund accounts with DEBIT bank-asset / CREDIT cardholder-liability.
- Clearing boundary: capture amounts are capped at the remaining hold and the excess is recorded as mismatch_amount on the clearing record; excess direct-debit handling is not yet implemented. Late clearing after reversal/expiry force-posts (direct debit) linked to the authorization.
