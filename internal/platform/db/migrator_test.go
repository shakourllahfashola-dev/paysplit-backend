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
	wantVersions := []string{
		"000001_foundation",
		"000002_auth_users",
		"000003_kyc_salary_accounts",
		"000004_ledger_destinations",
		"000005_splits_transfers_webhooks",
		"000006_notifications",
		"000007_admin_payins",
	}
	if len(migs) != len(wantVersions) {
		t.Fatalf("expected %d migrations, got %d", len(wantVersions), len(migs))
	}
	for i, want := range wantVersions {
		if migs[i].Version != want {
			t.Fatalf("migration[%d]: expected %s, got %s", i, want, migs[i].Version)
		}
		if migs[i].SQL == "" {
			t.Fatalf("migration[%d] (%s) SQL is empty", i, want)
		}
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
