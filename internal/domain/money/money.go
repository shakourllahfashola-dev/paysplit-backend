package money

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

const (
	DefaultCurrency = "NGN"
	MaxBasisPoints  = BasisPoints(10_000)
)

var majorAmountPattern = regexp.MustCompile(`^(\d+)(?:\.(\d{1,2}))?$`)

var (
	ErrInvalidAmount      = errors.New("invalid monetary amount")
	ErrInvalidBasisPoints = errors.New("basis points must be between 1 and 10000")
	ErrAmountOverflow     = errors.New("monetary amount overflows int64")
)

// MinorUnits represents currency amounts in integer minor units (e.g. kobo for NGN).
type MinorUnits int64

// BasisPoints represents percentage allocations in 1/100th of a percent (10000 = 100.00%).
type BasisPoints int32

// AllocatePercentage computes floor(base * bps / 10000) without floating-point arithmetic or int64 overflow.
func AllocatePercentage(base MinorUnits, bps BasisPoints) (MinorUnits, error) {
	if base < 0 {
		return 0, ErrInvalidAmount
	}
	if bps < 1 || bps > MaxBasisPoints {
		return 0, ErrInvalidBasisPoints
	}

	product := new(big.Int).Mul(big.NewInt(int64(base)), big.NewInt(int64(bps)))
	quotient := new(big.Int).Div(product, big.NewInt(int64(MaxBasisPoints)))
	if !quotient.IsInt64() {
		return 0, ErrAmountOverflow
	}
	return MinorUnits(quotient.Int64()), nil
}

// ParseMajorToMinor converts a Naira string (e.g. "50000.25" or "₦50,000") into integer minor units (kobo).
func ParseMajorToMinor(raw string) (MinorUnits, error) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.ReplaceAll(cleaned, "₦", "")
	cleaned = strings.ReplaceAll(cleaned, ",", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")

	matches := majorAmountPattern.FindStringSubmatch(cleaned)
	if matches == nil {
		return 0, ErrInvalidAmount
	}

	major, err := strconv.ParseInt(matches[1], 10, 64)
	if err != nil {
		return 0, ErrAmountOverflow
	}

	minorPart := matches[2]
	for len(minorPart) < 2 {
		minorPart += "0"
	}
	minor, err := strconv.ParseInt(minorPart, 10, 64)
	if err != nil {
		return 0, ErrInvalidAmount
	}

	if major > (math.MaxInt64-minor)/100 {
		return 0, ErrAmountOverflow
	}
	return MinorUnits(major*100 + minor), nil
}

// FormatNGN formats integer kobo minor units into a standard Nigerian Naira display string.
func FormatNGN(amount MinorUnits) string {
	sign := ""
	abs := uint64(amount)
	if amount < 0 {
		sign = "-"
		abs = uint64(-(amount + 1)) + 1
	}

	major := abs / 100
	minor := abs % 100
	return fmt.Sprintf("%s₦%s.%02d", sign, formatWithCommas(major), minor)
}

func formatWithCommas(n uint64) string {
	s := strconv.FormatUint(n, 10)
	if len(s) <= 3 {
		return s
	}

	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < len(s); i += 3 {
		b.WriteString(s[i : i+3])
		if i+3 < len(s) {
			b.WriteByte(',')
		}
	}
	return b.String()
}
