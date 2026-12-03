package acquiring

import (
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// IPM-like and Base II-like clearing parsers.
//
// IMPORTANT: Mastercard IPM and Visa Base II specifications are confidential
// processor documents. These adapters implement structurally similar
// fixed-width layouts derived from publicly documented conventions — record
// type indicators, positional fields, minor-unit amounts, batch trailers.
// They are integration-shaped fixtures: certifying against a real processor
// requires the confidential layout documentation, at which point only the
// layout constants change, not the parsing machinery or matching pipeline.

// fixedWidthLayout describes positional fields in a fixed-width record.
type fixedWidthLayout struct {
	recordTypeWidth int
	stanStart       int
	stanWidth       int
	rrnStart        int
	rrnWidth        int
	approvalStart   int
	approvalWidth   int
	merchantStart   int
	merchantWidth   int
	amountStart     int
	amountWidth     int
	currencyStart   int
	currencyWidth   int
	dateStart       int
	dateWidth       int
}

func field(line string, start, width int) string {
	if len(line) < start+width {
		return ""
	}
	return strings.TrimSpace(line[start : start+width])
}

func parseFixedWidthEntry(line string, layout fixedWidthLayout) (ClearingEntry, error) {
	minorAmount := field(line, layout.amountStart, layout.amountWidth)
	if minorAmount == "" {
		return ClearingEntry{}, fmt.Errorf("record missing amount field")
	}
	minor, err := decimal.NewFromString(minorAmount)
	if err != nil {
		return ClearingEntry{}, fmt.Errorf("amount %q is not numeric: %w", minorAmount, err)
	}
	occurred, err := time.Parse("20060102", field(line, layout.dateStart, layout.dateWidth))
	if err != nil {
		return ClearingEntry{}, fmt.Errorf("date field unparseable: %w", err)
	}
	return ClearingEntry{
		STAN:         field(line, layout.stanStart, layout.stanWidth),
		RRN:          field(line, layout.rrnStart, layout.rrnWidth),
		ApprovalCode: field(line, layout.approvalStart, layout.approvalWidth),
		MerchantCode: field(line, layout.merchantStart, layout.merchantWidth),
		Amount:       minor.Div(decimal.NewFromInt(100)),
		Currency:     field(line, layout.currencyStart, layout.currencyWidth),
		OccurredAt:   occurred.UTC(),
	}, nil
}

// ipmParser parses an IPM-like fixed-width file: HD header, DE detail
// records, TR trailer. Detail layout (0-indexed positions):
//
//	type(2) stan(6) rrn(12) approval(6) merchant(15) amount(12) currency(3) date(8)
type ipmParser struct{}

func (ipmParser) Format() string { return "ipm" }

var ipmLayout = fixedWidthLayout{
	recordTypeWidth: 2,
	stanStart:       2, stanWidth: 6,
	rrnStart: 8, rrnWidth: 12,
	approvalStart: 20, approvalWidth: 6,
	merchantStart: 26, merchantWidth: 15,
	amountStart: 41, amountWidth: 12,
	currencyStart: 53, currencyWidth: 3,
	dateStart: 56, dateWidth: 8,
}

func (ipmParser) Parse(data []byte) ([]ClearingEntry, error) {
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 2 {
		return nil, fmt.Errorf("ipm file too short for header and trailer")
	}
	if !strings.HasPrefix(lines[0], "HD") {
		return nil, fmt.Errorf("ipm file missing HD header record")
	}
	if !strings.HasPrefix(lines[len(lines)-1], "TR") {
		return nil, fmt.Errorf("ipm file missing TR trailer record")
	}
	var entries []ClearingEntry
	for index, line := range lines[1 : len(lines)-1] {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "DE") {
			return nil, fmt.Errorf("ipm line %d: unknown record type %.2q", index+2, line)
		}
		entry, err := parseFixedWidthEntry(line, ipmLayout)
		if err != nil {
			return nil, fmt.Errorf("ipm line %d: %w", index+2, err)
		}
		entries = append(entries, entry)
	}
	return entries, validateEntries(entries)
}

// base2Parser parses a Base II-like fixed-width file: batch header BH,
// transaction records TX, batch trailer BT. Same positional detail layout as
// the IPM-like fixture — real networks differ, which is exactly why the
// layout is configuration-shaped.
type base2Parser struct{}

func (base2Parser) Format() string { return "base2" }

func (base2Parser) Parse(data []byte) ([]ClearingEntry, error) {
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 2 {
		return nil, fmt.Errorf("base2 file too short for header and trailer")
	}
	if !strings.HasPrefix(lines[0], "BH") {
		return nil, fmt.Errorf("base2 file missing BH batch header")
	}
	if !strings.HasPrefix(lines[len(lines)-1], "BT") {
		return nil, fmt.Errorf("base2 file missing BT batch trailer")
	}
	var entries []ClearingEntry
	for index, line := range lines[1 : len(lines)-1] {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "TX") {
			return nil, fmt.Errorf("base2 line %d: unknown record type %.2q", index+2, line)
		}
		entry, err := parseFixedWidthEntry(line, ipmLayout)
		if err != nil {
			return nil, fmt.Errorf("base2 line %d: %w", index+2, err)
		}
		entries = append(entries, entry)
	}
	return entries, validateEntries(entries)
}
