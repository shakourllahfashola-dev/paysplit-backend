package money

import (
	"math"
	"testing"
)

func TestAllocatePercentageDeterministicFloor(t *testing.T) {
	got, err := AllocatePercentage(60_000_000, 1000) // ₦600,000 * 10%
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 6_000_000 {
		t.Fatalf("expected 6000000, got %d", got)
	}

	// Odd kobo rounding must floor so total allocations never exceed deposit.
	gotOdd, err := AllocatePercentage(101, 5000) // 101 * 50% = 50.5 -> 50
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotOdd != 50 {
		t.Fatalf("expected floor 50, got %d", gotOdd)
	}

	// Large int64 values must not overflow intermediate multiplication.
	large := MinorUnits(math.MaxInt64 / 2)
	gotLarge, err := AllocatePercentage(large, 5000)
	if err != nil {
		t.Fatalf("unexpected overflow on large amount: %v", err)
	}
	if gotLarge <= 0 {
		t.Fatalf("expected positive result for large amount, got %d", gotLarge)
	}
}

func TestAllocatePercentageValidation(t *testing.T) {
	if _, err := AllocatePercentage(-1, 1000); err == nil {
		t.Fatal("expected error for negative base")
	}
	if _, err := AllocatePercentage(1000, 0); err == nil {
		t.Fatal("expected error for 0 bps")
	}
	if _, err := AllocatePercentage(1000, 10_001); err == nil {
		t.Fatal("expected error for >10000 bps")
	}
}

func TestParseMajorToMinor(t *testing.T) {
	tests := []struct {
		in      string
		want    MinorUnits
		wantErr bool
	}{
		{in: "50000", want: 5_000_000},
		{in: "₦50,000.5", want: 5_000_050},
		{in: "₦1,234.56", want: 123_456},
		{in: "100.123", wantErr: true},
		{in: "-50", wantErr: true},
		{in: "abc", wantErr: true},
	}

	for _, tc := range tests {
		got, err := ParseMajorToMinor(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseMajorToMinor(%q): expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseMajorToMinor(%q): unexpected error %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseMajorToMinor(%q): got %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestFormatNGN(t *testing.T) {
	if got := FormatNGN(5_000_050); got != "₦50,000.50" {
		t.Fatalf("expected ₦50,000.50, got %s", got)
	}
	if got := FormatNGN(-105); got != "-₦1.05" {
		t.Fatalf("expected -₦1.05, got %s", got)
	}
}
