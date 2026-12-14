package export

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
)

var negativeNumericPattern = regexp.MustCompile(`^-\d+(?:\.\d+)?$`)

// ReceiptInput supplies all fields needed to render a transaction receipt PDF.
type ReceiptInput struct {
	ReferenceCode   string
	TransactionType string
	Status          string
	Description     string
	AmountMinor     money.MinorUnits
	CurrencyCode    string
	CreatedAt       time.Time
	CustomerName    string
	CustomerEmail   string
	LedgerLines     []ReceiptLedgerLine
}

// ReceiptLedgerLine represents one balanced double-entry line on a receipt.
type ReceiptLedgerLine struct {
	AccountType  string           `json:"accountType"`
	Direction    string           `json:"direction"`
	AmountMinor  money.MinorUnits `json:"amountMinor"`
	CurrencyCode string           `json:"currencyCode"`
}

// StatementRow represents a single transaction entry in CSV or PDF statements.
type StatementRow struct {
	Date          time.Time
	ReferenceCode string
	Type          string
	Description   string
	Status        string
	SignedMinor   money.MinorUnits
	CurrencyCode  string
}

// StatementInput aggregates statement header info, totals, and rows.
type StatementInput struct {
	CustomerName      string
	CustomerEmail     string
	MaskedAccount     string
	PeriodLabel       string
	TotalInflowMinor  money.MinorUnits
	TotalOutflowMinor money.MinorUnits
	NetMinor          money.MinorUnits
	Rows              []StatementRow
}

// SanitizeCSVCell prevents spreadsheet formula injection (CSV injection) while preserving negative numbers.
func SanitizeCSVCell(val string) string {
	if val == "" {
		return ""
	}
	if negativeNumericPattern.MatchString(val) {
		return val
	}
	switch val[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + val
	default:
		return val
	}
}

// GenerateStatementCSV emits RFC-4180 CRLF CSV with UTF-8 encoding, formula neutralization, and summary rows.
func GenerateStatementCSV(in StatementInput) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.UseCRLF = true

	header := []string{"Date (UTC)", "Reference", "Type", "Description", "Status", "Amount (NGN)", "Currency"}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	for _, row := range in.Rows {
		record := []string{
			SanitizeCSVCell(row.Date.UTC().Format("2006-01-02 15:04:05")),
			SanitizeCSVCell(row.ReferenceCode),
			SanitizeCSVCell(row.Type),
			SanitizeCSVCell(row.Description),
			SanitizeCSVCell(row.Status),
			SanitizeCSVCell(formatDecimalMajor(row.SignedMinor)),
			SanitizeCSVCell(row.CurrencyCode),
		}
		if err := w.Write(record); err != nil {
			return nil, err
		}
	}

	summaryRows := [][]string{
		{"", "", "SUMMARY", "Total Inflow", "", formatDecimalMajor(in.TotalInflowMinor), "NGN"},
		{"", "", "SUMMARY", "Total Outflow", "", formatDecimalMajor(-in.TotalOutflowMinor), "NGN"},
		{"", "", "SUMMARY", "Net Movement", "", formatDecimalMajor(in.NetMinor), "NGN"},
	}
	for _, s := range summaryRows {
		if err := w.Write(s); err != nil {
			return nil, err
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// GenerateTransactionReceiptPDF builds a pure-Go PDF transaction receipt including double-entry lines.
func GenerateTransactionReceiptPDF(in ReceiptInput) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(16, 16, 16)
	pdf.AddPage()

	pdf.SetFillColor(15, 50, 74)
	pdf.Rect(16, 16, 178, 22, "F")
	pdf.SetTextColor(255, 255, 255)
	pdf.SetFont("Helvetica", "B", 16)
	pdf.SetXY(22, 21)
	pdf.Cell(100, 7, "PaySplit Transaction Receipt")
	pdf.SetFont("Helvetica", "", 10)
	pdf.SetXY(22, 29)
	pdf.Cell(100, 5, "Reference: "+asciiSafe(in.ReferenceCode))

	pdf.SetTextColor(32, 32, 32)
	pdf.SetY(46)
	pdf.SetFont("Helvetica", "B", 18)
	pdf.Cell(0, 9, asciiSafe(formatPDFMoney(in.AmountMinor, in.CurrencyCode)))
	pdf.Ln(10)

	meta := [][2]string{
		{"Status", in.Status},
		{"Transaction Type", in.TransactionType},
		{"Description", in.Description},
		{"Customer", fmt.Sprintf("%s (%s)", in.CustomerName, in.CustomerEmail)},
		{"Date (UTC)", in.CreatedAt.UTC().Format("2006-01-02 15:04:05 UTC")},
	}
	for _, m := range meta {
		pdf.SetFont("Helvetica", "B", 10)
		pdf.CellFormat(44, 7, asciiSafe(m[0]), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 10)
		pdf.MultiCell(134, 7, asciiSafe(m[1]), "", "L", false)
	}

	pdf.Ln(6)
	pdf.SetFont("Helvetica", "B", 11)
	pdf.Cell(0, 8, "Double-Entry Ledger Postings")
	pdf.Ln(9)

	pdf.SetFillColor(245, 245, 245)
	pdf.SetFont("Helvetica", "B", 9)
	pdf.CellFormat(68, 7, "Account Type", "1", 0, "L", true, 0, "")
	pdf.CellFormat(32, 7, "Direction", "1", 0, "L", true, 0, "")
	pdf.CellFormat(48, 7, "Amount", "1", 0, "R", true, 0, "")
	pdf.CellFormat(30, 7, "Currency", "1", 1, "C", true, 0, "")

	pdf.SetFont("Helvetica", "", 9)
	for _, line := range in.LedgerLines {
		pdf.CellFormat(68, 7, asciiSafe(line.AccountType), "1", 0, "L", false, 0, "")
		pdf.CellFormat(32, 7, asciiSafe(line.Direction), "1", 0, "L", false, 0, "")
		pdf.CellFormat(48, 7, asciiSafe(formatPDFMoney(line.AmountMinor, line.CurrencyCode)), "1", 0, "R", false, 0, "")
		pdf.CellFormat(30, 7, asciiSafe(line.CurrencyCode), "1", 1, "C", false, 0, "")
	}

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// GenerateStatementPDF builds a pure-Go PDF account statement with summary metrics and movement rows.
func GenerateStatementPDF(in StatementInput) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(14, 14, 14)
	pdf.AddPage()

	pdf.SetFillColor(15, 50, 74)
	pdf.Rect(14, 14, 182, 24, "F")
	pdf.SetTextColor(255, 255, 255)
	pdf.SetFont("Helvetica", "B", 15)
	pdf.SetXY(20, 19)
	pdf.Cell(120, 7, "PaySplit Account Statement")
	pdf.SetFont("Helvetica", "", 9)
	pdf.SetXY(20, 27)
	pdf.Cell(160, 5, asciiSafe(fmt.Sprintf("%s (%s)  |  Account: %s  |  Period: %s",
		in.CustomerName, in.CustomerEmail, in.MaskedAccount, in.PeriodLabel)))

	pdf.SetTextColor(32, 32, 32)
	pdf.SetY(44)
	pdf.SetFont("Helvetica", "B", 10)
	pdf.CellFormat(60, 7, "Total Inflow: "+asciiSafe(formatPDFMoney(in.TotalInflowMinor, "NGN")), "1", 0, "L", false, 0, "")
	pdf.CellFormat(60, 7, "Total Outflow: "+asciiSafe(formatPDFMoney(in.TotalOutflowMinor, "NGN")), "1", 0, "L", false, 0, "")
	pdf.CellFormat(62, 7, "Net Movement: "+asciiSafe(formatPDFMoney(in.NetMinor, "NGN")), "1", 1, "L", false, 0, "")
	pdf.Ln(5)

	pdf.SetFillColor(245, 245, 245)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.CellFormat(28, 7, "Date (UTC)", "1", 0, "L", true, 0, "")
	pdf.CellFormat(28, 7, "Reference", "1", 0, "L", true, 0, "")
	pdf.CellFormat(32, 7, "Type", "1", 0, "L", true, 0, "")
	pdf.CellFormat(48, 7, "Description", "1", 0, "L", true, 0, "")
	pdf.CellFormat(20, 7, "Status", "1", 0, "L", true, 0, "")
	pdf.CellFormat(26, 7, "Amount", "1", 1, "R", true, 0, "")

	pdf.SetFont("Helvetica", "", 8)
	for _, row := range in.Rows {
		desc := row.Description
		if len(desc) > 28 {
			desc = desc[:25] + "..."
		}
		pdf.CellFormat(28, 6.5, row.Date.UTC().Format("2006-01-02 15:04"), "1", 0, "L", false, 0, "")
		pdf.CellFormat(28, 6.5, asciiSafe(row.ReferenceCode), "1", 0, "L", false, 0, "")
		pdf.CellFormat(32, 6.5, asciiSafe(row.Type), "1", 0, "L", false, 0, "")
		pdf.CellFormat(48, 6.5, asciiSafe(desc), "1", 0, "L", false, 0, "")
		pdf.CellFormat(20, 6.5, asciiSafe(row.Status), "1", 0, "L", false, 0, "")
		pdf.CellFormat(26, 6.5, asciiSafe(formatPDFMoney(row.SignedMinor, row.CurrencyCode)), "1", 1, "R", false, 0, "")
	}

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func formatDecimalMajor(minor money.MinorUnits) string {
	sign := ""
	val := int64(minor)
	if val < 0 {
		sign = "-"
		val = -val
	}
	return fmt.Sprintf("%s%d.%02d", sign, val/100, val%100)
}

func formatPDFMoney(minor money.MinorUnits, currency string) string {
	if currency == "" || currency == "NGN" {
		currency = "NGN"
	}
	return currency + " " + formatDecimalMajor(minor)
}

func asciiSafe(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 32 && r <= 126 {
			b.WriteRune(r)
		} else if r == '₦' {
			b.WriteString("NGN ")
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}
