package stablecoin

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"

	"full_card/internal/events"
	"full_card/internal/ledger"
)

type Service struct {
	db                    *bun.DB
	ledger                ledger.Service
	provider              StablecoinProvider
	accounts              map[string]string
	requiredConfirmations int
	events                *events.Emitter
}

// WithEvents wires domain-event emission for transfer state transitions.
func (s *Service) WithEvents(emitter *events.Emitter) {
	s.events = emitter
}

// NewService wires the treasury transfer orchestrator. accounts maps asset
// codes to the chain-settlement ledger accounts capture posts against;
// requiredConfirmations is the finality threshold before value is credited.
func NewService(db *bun.DB, ledgerService ledger.Service, provider StablecoinProvider, accounts map[string]string, requiredConfirmations int) *Service {
	if requiredConfirmations < 1 {
		requiredConfirmations = 1
	}
	return &Service{db: db, ledger: ledgerService, provider: provider, accounts: accounts, requiredConfirmations: requiredConfirmations}
}

type InitiateRequest struct {
	IdempotencyKey     string          `json:"idempotency_key"`
	Direction          Direction       `json:"direction"`
	AssetCode          string          `json:"asset_code"`
	Chain              string          `json:"chain"`
	Network            string          `json:"network"`
	Amount             decimal.Decimal `json:"amount"`
	SourceAddress      string          `json:"source_address"`
	DestinationAddress string          `json:"destination_address"`
	LedgerAccountID    string          `json:"ledger_account_id"`
}

func hashTransferRequest(request InitiateRequest) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"treasury-transfer", request.IdempotencyKey, string(request.Direction), request.AssetCode, request.Chain, request.Network,
		request.Amount.String(), request.SourceAddress, request.DestinationAddress, request.LedgerAccountID,
	}, "|")))
	return hex.EncodeToString(sum[:])
}

// Initiate screens the external address, reserves outbound funds with a
// ledger hold, and submits the transfer to the provider. Atomicity is ledger
// first: the hold guarantees funds exist before the provider ever sees the
// instruction, and finality is reconciled asynchronously through Refresh.
func (s *Service) Initiate(ctx context.Context, request InitiateRequest) (Transfer, error) {
	if request.IdempotencyKey == "" || request.AssetCode == "" || request.Chain == "" || request.Network == "" || !request.Amount.IsPositive() || request.LedgerAccountID == "" {
		return Transfer{}, fmt.Errorf("%w: key, asset, chain, network, positive amount and ledger account are required", ErrInvalidTransfer)
	}
	if request.Direction != DirectionInbound && request.Direction != DirectionOutbound {
		return Transfer{}, fmt.Errorf("%w: direction must be INBOUND or OUTBOUND", ErrInvalidTransfer)
	}
	if request.SourceAddress == "" || request.DestinationAddress == "" {
		return Transfer{}, fmt.Errorf("%w: source and destination addresses are required", ErrInvalidTransfer)
	}
	if _, ok := s.accounts[request.AssetCode]; !ok {
		return Transfer{}, fmt.Errorf("%w: no chain settlement account configured for %s", ErrInvalidTransfer, request.AssetCode)
	}
	requestHash := hashTransferRequest(request)
	if existing, err := s.transferByKey(ctx, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return Transfer{}, fmt.Errorf("%w: transfer key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	// KYT screening before accepting or disbursing: outbound screens the
	// destination, inbound screens the source.
	screeningAddress := request.DestinationAddress
	if request.Direction == DirectionInbound {
		screeningAddress = request.SourceAddress
	}
	screening, err := s.provider.Screen(ctx, WalletAddress{Address: screeningAddress, Chain: request.Chain, Network: request.Network})
	if err != nil {
		return Transfer{}, fmt.Errorf("screen address: %w", err)
	}
	if !screening.Passed {
		return Transfer{}, fmt.Errorf("%w: %s", ErrScreeningFailed, screening.Detail)
	}
	transfer, err := s.insert(ctx, request, requestHash, screening)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := s.transferByKey(ctx, request.IdempotencyKey); lookupErr == nil && existing.RequestHash == requestHash {
				return existing, nil
			}
			return Transfer{}, fmt.Errorf("%w: transfer key %s reused", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return Transfer{}, err
	}
	if request.Direction == DirectionOutbound {
		hold, err := s.ledger.PlaceHold(ctx, ledger.Hold{
			AccountID:      request.LedgerAccountID,
			AssetCode:      request.AssetCode,
			Amount:         request.Amount,
			ReferenceType:  "treasury_transfer",
			ReferenceID:    transfer.ID,
			IdempotencyKey: "treasury-hold:" + request.IdempotencyKey,
		})
		if err != nil {
			s.failTransfer(ctx, transfer.ID, fmt.Sprintf("reserve funds: %v", err))
			return Transfer{}, fmt.Errorf("reserve transfer funds: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE treasury_transfers SET hold_id = ?::uuid WHERE id = ?::uuid`, hold.ID, transfer.ID); err != nil {
			return Transfer{}, err
		}
	}
	submission, err := s.provider.Transfer(ctx, TreasuryTransferRequest{
		IdempotencyKey:     request.IdempotencyKey,
		Asset:              request.AssetCode,
		Chain:              request.Chain,
		Network:            request.Network,
		Amount:             request.Amount,
		SourceAddress:      request.SourceAddress,
		DestinationAddress: request.DestinationAddress,
	})
	if err != nil {
		s.failTransfer(ctx, transfer.ID, fmt.Sprintf("provider submission: %v", err))
		return Transfer{}, fmt.Errorf("submit transfer to provider: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE treasury_transfers SET provider_reference = ?, updated_at = NOW() WHERE id = ?::uuid`, submission.ProviderReference, transfer.ID); err != nil {
		return Transfer{}, err
	}
	if !submission.Accepted {
		s.failTransfer(ctx, transfer.ID, nullableReason(submission.FailureReason))
		return s.Get(ctx, transfer.ID)
	}
	if _, err := s.transition(ctx, transfer.ID, StatusPendingProvider); err != nil {
		return Transfer{}, err
	}
	return s.transition(ctx, transfer.ID, StatusSubmitted)
}

// Refresh reconciles provider finality: tracks confirmations, transitions to
// CONFIRMING once a chain transaction exists, and at the finality threshold
// captures the outbound hold into the chain settlement account or credits
// inbound value. Failure releases the hold so funds are never stranded.
func (s *Service) Refresh(ctx context.Context, transferID string) (Transfer, error) {
	transfer, err := s.Get(ctx, transferID)
	if err != nil {
		return Transfer{}, err
	}
	switch transfer.Status {
	case StatusSubmitted, StatusConfirming:
	default:
		return transfer, nil
	}
	status, err := s.provider.Status(ctx, transfer.ProviderReference)
	if err != nil {
		return Transfer{}, fmt.Errorf("poll provider status: %w", err)
	}
	if status.ChainTransactionHash != "" || status.Confirmations > 0 {
		if _, err := s.db.ExecContext(ctx, `
			UPDATE treasury_transfers SET chain_transaction_hash = COALESCE(NULLIF(?, ''), chain_transaction_hash), confirmations = GREATEST(confirmations, ?), updated_at = NOW()
			WHERE id = ?::uuid`, status.ChainTransactionHash, status.Confirmations, transfer.ID); err != nil {
			return Transfer{}, err
		}
		if transfer.Status == StatusSubmitted && status.ChainTransactionHash != "" {
			if _, err := s.transition(ctx, transfer.ID, StatusConfirming); err != nil {
				return Transfer{}, err
			}
			transfer.Status = StatusConfirming
		}
	}
	if status.Failed || status.Returned {
		s.failTransfer(ctx, transfer.ID, nullableReason(status.FailureReason))
		if status.Returned {
			_ = s.markReturned(ctx, transfer.ID)
		}
		return s.Get(ctx, transfer.ID)
	}
	if status.Confirmations >= transfer.RequiredConfirmations {
		return s.confirm(ctx, transfer)
	}
	return s.Get(ctx, transfer.ID)
}

func (s *Service) confirm(ctx context.Context, transfer Transfer) (Transfer, error) {
	settlementAccount := s.accounts[transfer.AssetCode]
	if transfer.Direction == DirectionOutbound {
		// Outbound treasury accounts are debit-normal assets, so the
		// confirmation journal credits the treasury down — the opposite
		// direction of CaptureHold, which is built for liability holds.
		// Posting first and releasing second converges on crash-retry:
		// both operations are idempotent, and the journal is never lost.
		postings := []ledger.Posting{
			{AccountID: settlementAccount, AssetCode: transfer.AssetCode, Direction: ledger.PostingDirectionDebit, Amount: transfer.Amount, Sequence: 1},
			{AccountID: transfer.LedgerAccountID, AssetCode: transfer.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: transfer.Amount, Sequence: 2},
		}
		if _, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
			IdempotencyKey: "treasury-confirm:" + transfer.IdempotencyKey,
			Type:           "TREASURY_TRANSFER_CONFIRMATION",
			ReferenceType:  "treasury_transfer",
			ReferenceID:    transfer.ID,
			Status:         ledger.JournalStatusPosted,
			OccurredAt:     time.Now().UTC(),
			Metadata:       map[string]any{"chain_transaction_hash": transfer.ChainTransactionHash},
		}, postings); err != nil {
			return Transfer{}, fmt.Errorf("post transfer confirmation: %w", err)
		}
		if transfer.HoldID != "" {
			if _, err := s.ledger.ReleaseHold(ctx, transfer.HoldID); err != nil {
				return Transfer{}, fmt.Errorf("release transfer hold: %w", err)
			}
		}
	} else {
		postings := []ledger.Posting{
			{AccountID: settlementAccount, AssetCode: transfer.AssetCode, Direction: ledger.PostingDirectionDebit, Amount: transfer.Amount, Sequence: 1},
			{AccountID: transfer.LedgerAccountID, AssetCode: transfer.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: transfer.Amount, Sequence: 2},
		}
		if _, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
			IdempotencyKey: "treasury-inbound:" + transfer.IdempotencyKey,
			Type:           "TREASURY_INBOUND_CREDIT",
			ReferenceType:  "treasury_transfer",
			ReferenceID:    transfer.ID,
			Status:         ledger.JournalStatusPosted,
			OccurredAt:     time.Now().UTC(),
		}, postings); err != nil {
			return Transfer{}, fmt.Errorf("credit inbound transfer: %w", err)
		}
	}
	return s.transition(ctx, transfer.ID, StatusConfirmed)
}

func (s *Service) failTransfer(ctx context.Context, transferID, reason string) {
	var holdID sql.NullString
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(hold_id::text, '') FROM treasury_transfers WHERE id = ?::uuid`, transferID).Scan(&holdID)
	if holdID.Valid && holdID.String != "" {
		_, _ = s.ledger.ReleaseHold(ctx, holdID.String)
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE treasury_transfers SET status = 'FAILED', failure_reason = ?, updated_at = NOW() WHERE id = ?::uuid AND status NOT IN ('CONFIRMED')`, reason, transferID)
}

func (s *Service) markReturned(ctx context.Context, transferID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE treasury_transfers SET status = 'RETURNED', updated_at = NOW() WHERE id = ?::uuid AND status = 'FAILED'`, transferID)
	return err
}

func nullableReason(reason string) string {
	if reason == "" {
		return "provider rejected the transfer"
	}
	return reason
}

func (s *Service) transition(ctx context.Context, transferID string, to Status) (Transfer, error) {
	transfer, err := s.Get(ctx, transferID)
	if err != nil {
		return Transfer{}, err
	}
	if transfer.Status == to {
		return transfer, nil
	}
	if err := ValidateTransition(transfer.Status, to); err != nil {
		return Transfer{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE treasury_transfers SET status = ?, updated_at = NOW() WHERE id = ?::uuid`, string(to), transferID); err != nil {
		return Transfer{}, fmt.Errorf("transition transfer %s to %s: %w", transferID, to, err)
	}
	transfer.Status = to
	s.events.Emit(ctx, "treasury.transfer."+strings.ToLower(string(to)), "treasury_transfer", transferID, map[string]any{
		"direction": string(transfer.Direction), "asset_code": transfer.AssetCode, "amount": transfer.Amount.String(),
		"chain": transfer.Chain, "status": string(to),
	})
	return transfer, nil
}

// ByProviderReference loads the transfer a provider callback refers to.
func (s *Service) ByProviderReference(ctx context.Context, reference string) (Transfer, error) {
	transfer, err := scanTransfer(s.db.QueryRowContext(ctx, "SELECT "+transferColumns+" FROM treasury_transfers WHERE provider_reference = ?", reference))
	if err == sql.ErrNoRows {
		return Transfer{}, fmt.Errorf("%w: provider reference %s", ErrNotFound, reference)
	}
	return transfer, err
}

func (s *Service) Get(ctx context.Context, transferID string) (Transfer, error) {
	transfer, err := scanTransfer(s.db.QueryRowContext(ctx, `SELECT `+transferColumns+` FROM treasury_transfers WHERE id = ?::uuid`, transferID))
	if err == sql.ErrNoRows {
		return Transfer{}, fmt.Errorf("%w: %s", ErrNotFound, transferID)
	}
	return transfer, err
}

func (s *Service) transferByKey(ctx context.Context, key string) (Transfer, error) {
	transfer, err := scanTransfer(s.db.QueryRowContext(ctx, `SELECT `+transferColumns+` FROM treasury_transfers WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Transfer{}, fmt.Errorf("%w: key %s", ErrNotFound, key)
	}
	return transfer, err
}

func (s *Service) insert(ctx context.Context, request InitiateRequest, requestHash string, screening ScreeningResult) (Transfer, error) {
	screeningJSON := fmt.Sprintf(`{"passed":%t,"risk_level":%q,"screened_at":%q}`, screening.Passed, screening.RiskLevel, screening.ScreenedAt.UTC().Format(time.RFC3339Nano))
	return scanTransfer(s.db.QueryRowContext(ctx, `
		INSERT INTO treasury_transfers (idempotency_key, direction, asset_code, chain, network, amount, source_address, destination_address, status, ledger_account_id, required_confirmations, screening_result, request_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'QUOTED', ?, ?, ?::jsonb, ?)
		RETURNING `+transferColumns,
		request.IdempotencyKey, string(request.Direction), request.AssetCode, request.Chain, request.Network,
		request.Amount, request.SourceAddress, request.DestinationAddress, request.LedgerAccountID,
		s.requiredConfirmations, screeningJSON, requestHash))
}

const transferColumns = `id::text, idempotency_key, direction, asset_code, chain, network, amount, source_address, destination_address, status, COALESCE(hold_id::text, ''), COALESCE(ledger_account_id::text, ''), COALESCE(provider_reference, ''), COALESCE(chain_transaction_hash, ''), confirmations, required_confirmations, COALESCE(failure_reason, ''), request_hash, created_at, updated_at`

func scanTransfer(row interface{ Scan(...any) error }) (Transfer, error) {
	var transfer Transfer
	var status, direction string
	if err := row.Scan(
		&transfer.ID, &transfer.IdempotencyKey, &direction, &transfer.AssetCode, &transfer.Chain, &transfer.Network,
		&transfer.Amount, &transfer.SourceAddress, &transfer.DestinationAddress, &status,
		&transfer.HoldID, &transfer.LedgerAccountID, &transfer.ProviderReference, &transfer.ChainTransactionHash,
		&transfer.Confirmations, &transfer.RequiredConfirmations, &transfer.FailureReason, &transfer.RequestHash,
		&transfer.CreatedAt, &transfer.UpdatedAt,
	); err != nil {
		return Transfer{}, err
	}
	transfer.Status = Status(status)
	transfer.Direction = Direction(direction)
	return transfer, nil
}

// VerifyCallback authenticates provider callbacks with HMAC-SHA256 over the
// raw payload, the standard shared-secret webhook pattern. The simulator
// signs with the same scheme so callback handling is exercised end-to-end.
func VerifyCallback(secret, payload, signatureHex string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signatureHex))
}

func SignCallback(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}
