package acquiring_test

import (
	"testing"

	"full_card/internal/acquiring"
)

// fixed-width fixture line builder: positions mirror the documented layouts.
func fixedLine(recordType, stan, rrn, approval, merchant, amountMinor, currency, date string) string {
	line := recordType
	line += padRight(stan, 6)
	line += padRight(rrn, 12)
	line += padRight(approval, 6)
	line += padRight(merchant, 15)
	line += padLeft(amountMinor, 12)
	line += padRight(currency, 3)
	line += padRight(date, 8)
	return line
}

func padRight(value string, width int) string {
	for len(value) < width {
		value += " "
	}
	if len(value) > width {
		return value[:width]
	}
	return value
}

func padLeft(value string, width int) string {
	for len(value) < width {
		value = "0" + value
	}
	return value
}

func TestIPMParserExtractsPresentments(t *testing.T) {
	parser, err := acquiring.ParserFor("ipm")
	if err != nil {
		t.Fatalf("parser: %v", err)
	}
	data := "HD20260702BATCH001\n" +
		fixedLine("DE", "000123", "RRN123456789", "ABC123", "MERCHANT001", "10000", "404", "20260702") + "\n" +
		fixedLine("DE", "000124", "RRN123456790", "ABC124", "MERCHANT002", "25050", "840", "20260702") + "\n" +
		"TR00000002"
	entries, err := parser.Parse([]byte(data))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	first := entries[0]
	if first.STAN != "000123" || first.RRN != "RRN123456789" || first.MerchantCode != "MERCHANT001" {
		t.Fatalf("entry = %+v", first)
	}
	if first.Amount.String() != "100" {
		t.Fatalf("amount = %s, want 100 (10000 minor units)", first.Amount)
	}
	if first.Currency != "404" {
		t.Fatalf("currency = %s", first.Currency)
	}
	second := entries[1]
	if second.Amount.String() != "250.5" {
		t.Fatalf("second amount = %s, want 250.5", second.Amount)
	}
}

func TestBase2ParserExtractsPresentments(t *testing.T) {
	parser, err := acquiring.ParserFor("base2")
	if err != nil {
		t.Fatalf("parser: %v", err)
	}
	data := "BH20260702\n" +
		fixedLine("TX", "000200", "RRN999000111", "XYZ999", "MERCHANT009", "5000", "404", "20260702") + "\n" +
		"BT00000001"
	entries, err := parser.Parse([]byte(data))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(entries) != 1 || entries[0].Amount.String() != "50" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestIPMParserRejectsMissingHeaderAndTrailer(t *testing.T) {
	parser, _ := acquiring.ParserFor("ipm")
	if _, err := parser.Parse([]byte("DE000123\nTR00000001")); err == nil {
		t.Fatal("missing header accepted")
	}
	if _, err := parser.Parse([]byte("HD20260702\nDE000123")); err == nil {
		t.Fatal("missing trailer accepted")
	}
}

func TestIPMParserRejectsUnknownRecordType(t *testing.T) {
	parser, _ := acquiring.ParserFor("ipm")
	data := "HD20260702\n" + fixedLine("XX", "000123", "RRN123456789", "ABC123", "MERCHANT001", "10000", "404", "20260702") + "\nTR00000001"
	if _, err := parser.Parse([]byte(data)); err == nil {
		t.Fatal("unknown record type accepted")
	}
}

func TestIPMParserRejectsNonNumericAmount(t *testing.T) {
	parser, _ := acquiring.ParserFor("ipm")
	line := fixedLine("DE", "000123", "RRN123456789", "ABC123", "MERCHANT001", "", "404", "20260702")
	line = line[:41] + "          XX" + line[53:]
	data := "HD20260702\n" + line + "\nTR00000001"
	if _, err := parser.Parse([]byte(data)); err == nil {
		t.Fatal("non-numeric amount accepted")
	}
}
