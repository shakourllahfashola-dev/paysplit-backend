package kyc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

func TestRegionRouterNigeriaAndInternational(t *testing.T) {
	router := NewRegionRouter(NewDojahAdapter(config.DojahConfig{}, nil), NewInternationalAdapter())
	ctx := context.Background()

	// Nigeria sandbox rejection & approval
	rej, err := router.VerifyIdentity(ctx, domain.IdentityCheckRequest{
		UserID: uuid.New(), RegionCode: "NG", IDType: domain.IDTypeBVN, IDValue: "00000000000",
	})
	if err != nil || rej.Status != domain.KYCRejected {
		t.Fatalf("expected Nigeria rejection, got %+v err=%v", rej, err)
	}

	okNG, err := router.VerifyIdentity(ctx, domain.IdentityCheckRequest{
		UserID: uuid.New(), RegionCode: "NG", IDType: domain.IDTypeBVN, IDValue: "22222222222",
	})
	if err != nil || okNG.Status != domain.KYCInProgress || okNG.ProviderName != "DOJAH" {
		t.Fatalf("expected DOJAH IN_PROGRESS, got %+v err=%v", okNG, err)
	}

	// International review & liveness
	revIntl, err := router.VerifyIdentity(ctx, domain.IdentityCheckRequest{
		UserID: uuid.New(), RegionCode: "GB", IDType: domain.IDTypePassport, IDValue: "REVIEW12345",
	})
	if err != nil || revIntl.Status != domain.KYCPendingReview {
		t.Fatalf("expected PENDING_REVIEW, got %+v err=%v", revIntl, err)
	}

	liveFail, err := router.VerifyLiveness(ctx, domain.LivenessCheckRequest{
		UserID: uuid.New(), RegionCode: "NG", SelfieBase64: "FAIL_LIVENESS",
	})
	if err != nil || liveFail.Passed || liveFail.Status != domain.KYCRejected {
		t.Fatalf("expected liveness rejection, got %+v err=%v", liveFail, err)
	}
}
