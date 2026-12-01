package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"
)

type journalHashPayload struct {
	Type                   string               `json:"type"`
	ReferenceType          string               `json:"reference_type,omitempty"`
	ReferenceID            string               `json:"reference_id,omitempty"`
	OccurredAt             string               `json:"occurred_at"`
	ReversesJournalEntryID string               `json:"reverses_journal_entry_id,omitempty"`
	ReversalReason         string               `json:"reversal_reason,omitempty"`
	Metadata               map[string]any       `json:"metadata,omitempty"`
	Postings               []postingHashPayload `json:"postings"`
}

type postingHashPayload struct {
	AccountID string `json:"account_id"`
	AssetCode string `json:"asset_code"`
	Amount    string `json:"amount"`
	Direction string `json:"direction"`
	Sequence  int32  `json:"sequence"`
}

func journalRequestHash(entry JournalEntry, postings []Posting) string {
	ordered := append([]Posting(nil), postings...)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].Sequence < ordered[j].Sequence
	})

	payload := journalHashPayload{
		Type:                   entry.Type,
		ReferenceType:          entry.ReferenceType,
		ReferenceID:            entry.ReferenceID,
		OccurredAt:             entry.OccurredAt.UTC().Format(time.RFC3339Nano),
		ReversesJournalEntryID: entry.ReversesJournalEntryID,
		ReversalReason:         entry.ReversalReason,
		Metadata:               entry.Metadata,
		Postings:               make([]postingHashPayload, 0, len(ordered)),
	}
	for _, posting := range ordered {
		payload.Postings = append(payload.Postings, postingHashPayload{
			AccountID: posting.AccountID,
			AssetCode: posting.AssetCode,
			Amount:    posting.Amount.String(),
			Direction: string(posting.Direction),
			Sequence:  posting.Sequence,
		})
	}

	encoded, _ := json.Marshal(payload)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

type holdHashPayload struct {
	AccountID     string         `json:"account_id"`
	AssetCode     string         `json:"asset_code"`
	Amount        string         `json:"amount"`
	ReferenceType string         `json:"reference_type,omitempty"`
	ReferenceID   string         `json:"reference_id,omitempty"`
	ExpiresAt     string         `json:"expires_at,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

func holdRequestHash(hold Hold) string {
	payload := holdHashPayload{
		AccountID:     hold.AccountID,
		AssetCode:     hold.AssetCode,
		Amount:        hold.Amount.String(),
		ReferenceType: hold.ReferenceType,
		ReferenceID:   hold.ReferenceID,
		Metadata:      hold.Metadata,
	}
	if hold.ExpiresAt != nil {
		payload.ExpiresAt = hold.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	encoded, _ := json.Marshal(payload)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
