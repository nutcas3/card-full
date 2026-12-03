# full_card

A Go modular monolith for card issuing and acquiring, built around an immutable
multi-currency double-entry ledger, a declarative YAML/JSON tax engine, and
testcontainer-verified PostgreSQL integration. The platform is being built out in
phases toward ISO 8583 switching, clearing and settlement, FX, stablecoin treasury,
PesaLink payouts, e-invoicing, and three-way reconciliation.

## Design principles

- **Immutable double-entry ledger** — every money movement is a balanced journal of
  debit/credit postings per asset. Posted history is never updated or deleted
  (enforced by database triggers); corrections are reversal journals.
- **Decimal money only** — `shopspring/decimal` in Go, `NUMERIC(38,18)` in
  PostgreSQL, asset-specific scale enforcement. No floats anywhere.
- **Idempotent financial mutations** — every financial write requires an idempotency
  key. Replays return the original result; key reuse with a different payload is
  rejected with a conflict. HTTP mutation endpoints reject requests missing an
  `Idempotency-Key` header.
- **Serializable ledger transactions** — journal posting, holds, and reversals run in
  PostgreSQL serializable transactions with retry on serialization failures, row
  locks in deterministic order, and invariant tests covering concurrent postings.
- **Versioned, immutable tax rules** — tax law changes are new package versions with
  effective-date windows, never edits. Every calculation stores the input/output
  checksums, the exact rule-package payload checksum, and a machine-readable
  evaluation trace for audit reproduction.
- **Honest API surface** — unfinished operations return structured
  `501 Not Implemented` rather than pretending to work.

## Module status

| Module | Status |
| --- | --- |
| Ledger (assets, accounts, journals, balances, holds, reversals) | Implemented |
| Idempotency records, transactional outbox (`SKIP LOCKED` claiming) | Implemented |
| Tax engine (rule packages, evaluator, immutable audit, liability reporting) | Implemented |
| Parties / cardholder onboarding with KYC state machine | Implemented |
| Card programs, cards, controls, velocity limits | Implemented |
| Issuing authorization decisioning, reversal, expiry release | Implemented |
| Ledger hold capture (partial, multi-capture, remainder release) | Implemented |
| Clearing match, force-post, multi-clearing | Implemented |
| Issuer fee recognition with statutory tax split | Implemented |
| Acquiring, merchants, MDR waterfall, capture/refund state machine | Implemented |
| Acquiring clearing batch ingestion and matching | Implemented |
| Merchant settlement batches and treasury positions | Implemented |
| Payout orchestration, PesaLink adapter + simulator | Implemented |
| Invoicing with eTIMS-style authority simulator | Implemented |
| Three-way reconciliation with break classification | Implemented |
| ISO 8583 switching and simulator | Implemented — configurable profiles, bitmap codec, persistent client/server, reversal service, deterministic simulator |
| FX conversion and variance | Implemented — quotes with TTL, auth-estimate vs clearing-actual separation, realized variance journals |
| Stablecoin treasury | Implemented — provider port, KYT screening, finality/confirmation tracking, simulator |

## Issuing authorization decisioning

Inbound authorization requests are evaluated in a strict order:

1. Card status (`54` expired, `05` inactive)
2. Channel controls (ATM / contactless / e-commerce toggles)
3. MCC block and allow lists
4. Country allow list
5. Velocity windows (count `65`, amount `61`)
6. Available balance — an atomic ledger hold is placed (`51` insufficient funds)

Approvals place a ledger hold against the card's funding account; declines are
persisted without touching the ledger. Retransmitted STAN/RRN pairs return the
original decision without a second hold. Reversals and the expiry sweep release
holds idempotently — both are safe to retry after a crash.

## Tax engine

Rules are declarative YAML packages in `configs/tax_rules` selected by transaction
timestamp, with priority-ordered stacking across packages, residency/nexus
conditions, inclusive/exclusive bases, and explicit rounding modes. The seeded
`ke-example-public-rules` package models example Kenya-oriented VAT, resident and
non-resident WHT, and royalty classifications using public example data — it is a
test fixture, not legal advice.

## API surface

Implemented:

- `POST /api/v1/tax/calculations/preview` — dry-run tax evaluation for a context
- `GET /api/v1/tax/packages` — active rule package inspection (`?at=` timestamp)
- `POST /api/v1/tax/packages/reload` — reload rule packages from disk
- `GET /api/v1/tax/liabilities` — aggregated statutory liabilities
  (`merchant_id`, `currency`, `from`, `to` filters)
- `POST /api/v1/parties` — party onboarding
- `POST /api/v1/cards` — card issuance (tokenized, no PAN storage)
- `PATCH /api/v1/cards/{id}/controls` — spend controls and velocity limits
- `POST /api/v1/issuing/cards/{id}/freeze` / `unfreeze` — card lifecycle
- `GET /api/v1/issuing/authorizations/{id}` — authorization decision lookup
- `GET /health`, `GET /ready` — liveness and readiness (database-backed)

All other routes are registered placeholders returning structured `501` responses;
financial mutation placeholders already enforce the `Idempotency-Key` header.

## Configuration

Environment variables (see `internal/config`):

| Variable | Default | Purpose |
| --- | --- | --- |
| `PORT` | `8080` | HTTP listen port |
| `APP_ENV` | `development` | Environment name |
| `DB_HOST` / `DB_PORT` | `localhost` / `5432` | PostgreSQL host/port |
| `DB_DATABASE` / `DB_USERNAME` / `DB_PASSWORD` | `full_card` | Database credentials |
| `DB_SCHEMA` | `public` | Schema/search path |
| `TAX_RULES_PATH` | `configs/tax_rules` | Tax rule package directory |
| `ISO8583_PROFILE_PATH` | `configs/iso8583` | ISO 8583 profile directory |
| `OIDC_ISSUER` | _(empty)_ | OIDC issuer for JWT operator authentication |
| `OIDC_AUDIENCE` | _(empty)_ | OIDC audience enforced on bearer tokens |
| `OIDC_JWKS_URL` | _(empty)_ | JWKS endpoint for token signature validation |
| `AUTH_DISABLED` | `false` | Development-only escape hatch disabling authentication |
| `MIGRATIONS_PATH` | `migrations` | SQL migration directory |
| `SHUTDOWN_TIMEOUT` | `5s` | Graceful shutdown budget |

## Development

Requires Go and Docker (integration tests use testcontainers with
`postgres:19.0-alpine3.23`).

```bash
make all          # fmt-check, vet, race-enabled tests, build
make build        # build bin/full_card
make migrate      # apply database migrations
make run          # run the API
make test         # full test suite (integration tests spin Postgres containers)
make coverage     # coverage report
make docker-run   # app + database via docker compose
make docker-down  # stop compose services
make watch        # live reload (make install-air first)
```

Note the full suite takes several minutes: each integration test starts its own
PostgreSQL container, applies every migration, and exercises real transactional
behavior including concurrency and rollback invariants.

## Project layout

```text
cmd/api/             application entrypoint, dependency wiring, graceful shutdown
internal/
  ledger/            assets, accounts, journals, postings, balances, holds, reversals
  tax/               rule packages, declarative evaluator, calculation audit, liabilities
  issuing/           cards, controls, authorization decisioning, reversal/expiry
  cardholder/        party onboarding, KYC state machine
  idempotency/       persistent idempotency records
  events/            transactional outbox primitives
  platformhttp/      JSON errors, decoding, middleware, pagination
  server/            HTTP routes and handlers
  ...                acquiring, clearing, settlement, payouts, switching, ... (starters)
migrations/          sequential SQL migrations
configs/tax_rules/   versioned YAML tax rule packages
configs/iso8583/     configurable ISO 8583 field profiles
test/fixtures/       ISO vectors and integration fixtures
```
