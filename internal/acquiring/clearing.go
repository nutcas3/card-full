package acquiring

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ClearingEntry is one presentment line parsed from a scheme/processor
// clearing file, independent of file format.
type ClearingEntry struct {
	STAN         string          `json:"stan"`
	RRN          string          `json:"rrn"`
	ApprovalCode string          `json:"approval_code"`
	MerchantCode string          `json:"merchant_code"`
	Amount       decimal.Decimal `json:"amount"`
	Currency     string          `json:"currency"`
	OccurredAt   time.Time       `json:"occurred_at"`
}

// FileParser adapts a clearing file format into normalized entries. Initial
// adapters cover the CSV/JSON fixture formats; IPM/Base II-like formats plug
// in behind the same interface.
type FileParser interface {
	Format() string
	Parse(data []byte) ([]ClearingEntry, error)
}

type jsonClearingParser struct{}

func (jsonClearingParser) Format() string { return "json" }

func (jsonClearingParser) Parse(data []byte) ([]ClearingEntry, error) {
	var entries []ClearingEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse json clearing file: %w", err)
	}
	return entries, validateEntries(entries)
}

// csvClearingParser expects a header row with columns:
// stan,rrn,approval_code,merchant_code,amount,currency,occurred_at
type csvClearingParser struct{}

func (csvClearingParser) Format() string { return "csv" }

func (csvClearingParser) Parse(data []byte) ([]ClearingEntry, error) {
	reader := csv.NewReader(strings.NewReader(string(data)))
	reader.TrimLeadingSpace = true
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read csv clearing header: %w", err)
	}
	columns := map[string]int{}
	for index, name := range header {
		columns[strings.ToLower(strings.TrimSpace(name))] = index
	}
	for _, required := range []string{"merchant_code", "amount", "currency", "occurred_at"} {
		if _, ok := columns[required]; !ok {
			return nil, fmt.Errorf("csv clearing file is missing required column %q", required)
		}
	}
	var entries []ClearingEntry
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read csv clearing row: %w", err)
		}
		field := func(name string) string {
			index, ok := columns[name]
			if !ok || index >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[index])
		}
		amount, err := decimal.NewFromString(field("amount"))
		if err != nil {
			return nil, fmt.Errorf("csv clearing amount %q: %w", field("amount"), err)
		}
		occurredAt, err := time.Parse(time.RFC3339, field("occurred_at"))
		if err != nil {
			return nil, fmt.Errorf("csv clearing occurred_at %q: %w", field("occurred_at"), err)
		}
		entries = append(entries, ClearingEntry{
			STAN:         field("stan"),
			RRN:          field("rrn"),
			ApprovalCode: field("approval_code"),
			MerchantCode: field("merchant_code"),
			Amount:       amount,
			Currency:     field("currency"),
			OccurredAt:   occurredAt,
		})
	}
	return entries, validateEntries(entries)
}

func validateEntries(entries []ClearingEntry) error {
	for index, entry := range entries {
		if entry.MerchantCode == "" || !entry.Amount.IsPositive() || entry.Currency == "" {
			return fmt.Errorf("clearing entry %d: merchant code, positive amount and currency are required", index+1)
		}
		if len(entry.Currency) != 3 {
			return fmt.Errorf("clearing entry %d: currency must be a 3-letter code", index+1)
		}
	}
	return nil
}

func ParserFor(format string) (FileParser, error) {
	switch strings.ToLower(format) {
	case "csv":
		return csvClearingParser{}, nil
	case "json":
		return jsonClearingParser{}, nil
	case "ipm":
		return ipmParser{}, nil
	case "base2":
		return base2Parser{}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported clearing format %q", ErrInvalidRequest, format)
	}
}
