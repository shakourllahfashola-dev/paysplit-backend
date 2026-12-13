package export

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestCSVFormulaInjectionNeutralization(t *testing.T) {
	if got := SanitizeCSVCell("=CMD|' /C calc'!A0"); got != "'=CMD|' /C calc'!A0" {
		t.Fatalf("expected formula prefix neutralization, got %q", got)
	}
	if got := SanitizeCSVCell("-1250.50"); got != "-1250.50" {
		t.Fatalf("negative numeric value should remain unprefixed, got %q", got)
	}
	if got := SanitizeCSVCell("-SUM(A1:A2)"); got != "'-SUM(A1:A2)" {
		t.Fatalf("negative formula should be neutralized, got %q", got)
	}

	csvBytes, err := GenerateStatementCSV(StatementInput{
		TotalInflowMinor:  60_000_000,
		TotalOutflowMinor: 10_000_000,
		NetMinor:          50_000_000,
		Rows: []StatementRow{
			{
				Date:          time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC),
				ReferenceCode: "TX-ABC1234567",
				Type:          "SALARY_DEPOSIT",
				Description:   "=HYPERLINK(\"http://evil\")",
				Status:        "COMPLETED",
				SignedMinor:   60_000_000,
				CurrencyCode:  "NGN",
			},
		},
	})
	if err != nil {
		t.Fatalf("csv generation error: %v", err)
	}
	text := string(csvBytes)
	if !strings.Contains(text, "\r\n") {
		t.Fatal("expected CRLF RFC-4180 line endings")
	}
	if !strings.Contains(text, "'=HYPERLINK") {
		t.Fatalf("expected neutralized formula cell in CSV: %s", text)
	}
}

func TestPDFGenerationProducesValidHeaders(t *testing.T) {
	recPDF, err := GenerateTransactionReceiptPDF(ReceiptInput{
		ReferenceCode:   "TX-1234567890",
		TransactionType: "SALARY_DEPOSIT",
		Status:          "COMPLETED",
		Description:     "Monthly salary credit",
		AmountMinor:     60_000_000,
		CurrencyCode:    "NGN",
		CreatedAt:       time.Now().UTC(),
		CustomerName:    "Ada Okafor",
		CustomerEmail:   "ada@example.com",
		LedgerLines: []ReceiptLedgerLine{
			{AccountType: "PROVIDER_SETTLEMENT", Direction: "DEBIT", AmountMinor: 60_000_000, CurrencyCode: "NGN"},
			{AccountType: "USER_SALARY", Direction: "CREDIT", AmountMinor: 60_000_000, CurrencyCode: "NGN"},
		},
	})
	if err != nil || !bytes.HasPrefix(recPDF, []byte("%PDF-")) {
		t.Fatalf("expected valid receipt PDF, err=%v", err)
	}

	stmtPDF, err := GenerateStatementPDF(StatementInput{
		CustomerName:      "Ada Okafor",
		CustomerEmail:     "ada@example.com",
		MaskedAccount:     "****1234",
		PeriodLabel:       "2026-12-01 to 2026-12-13",
		TotalInflowMinor:  60_000_000,
		TotalOutflowMinor: 10_000_000,
		NetMinor:          50_000_000,
		Rows: []StatementRow{
			{
				Date:          time.Now().UTC(),
				ReferenceCode: "TX-1234567890",
				Type:          "SALARY_DEPOSIT",
				Description:   "Salary",
				Status:        "COMPLETED",
				SignedMinor:   60_000_000,
				CurrencyCode:  "NGN",
			},
		},
	})
	if err != nil || !bytes.HasPrefix(stmtPDF, []byte("%PDF-")) {
		t.Fatalf("expected valid statement PDF, err=%v", err)
	}
}
