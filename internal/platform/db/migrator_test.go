package db

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/migrations"
)

func TestParseMigrationFiles(t *testing.T) {
	migs, err := ParseMigrationFiles(migrations.FS)
	if err != nil {
		t.Fatalf("unexpected error parsing migrations: %v", err)
	}
	if len(migs) == 0 {
		t.Fatal("expected at least one migration file")
	}
	if migs[0].Version != "000001_foundation" {
		t.Fatalf("expected 000001_foundation, got %s", migs[0].Version)
	}
	if migs[0].SQL == "" {
		t.Fatal("expected non-empty migration SQL")
	}
}

func TestSortUUIDsDeduplicatesAndOrders(t *testing.T) {
	a := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	b := uuid.MustParse("00000000-0000-0000-0000-000000000002")

	sorted := SortUUIDs([]uuid.UUID{b, a, b})
	if len(sorted) != 2 {
		t.Fatalf("expected 2 unique UUIDs, got %d", len(sorted))
	}
	if sorted[0] != a || sorted[1] != b {
		t.Fatalf("expected ascending UUID order, got %v", sorted)
	}
}
