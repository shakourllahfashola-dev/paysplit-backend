package kyc

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

// InternationalAdapter handles non-Nigeria document verification and liveness checks.
type InternationalAdapter struct{}

func NewInternationalAdapter() *InternationalAdapter {
	return &InternationalAdapter{}
}

func (a *InternationalAdapter) VerifyIdentity(_ context.Context, req domain.IdentityCheckRequest) (domain.IdentityCheckResult, error) {
	upper := strings.ToUpper(strings.TrimSpace(req.IDValue))
	if len(upper) < 5 || strings.HasPrefix(upper, "FAIL") {
		return domain.IdentityCheckResult{
			ProviderName:      "INTERNATIONAL",
			ProviderReference: "INTL-REJ-" + uuid.NewString()[:8],
			Status:            domain.KYCRejected,
			FailureReason:     "Document identifier failed international verification.",
		}, nil
	}
	if strings.HasPrefix(upper, "REVIEW") {
		return domain.IdentityCheckResult{
			ProviderName:      "INTERNATIONAL",
			ProviderReference: "INTL-REV-" + uuid.NewString()[:8],
			Status:            domain.KYCPendingReview,
		}, nil
	}

	return domain.IdentityCheckResult{
		ProviderName:      "INTERNATIONAL",
		ProviderReference: "INTL-" + uuid.NewString()[:12],
		Status:            domain.KYCInProgress,
	}, nil
}

func (a *InternationalAdapter) VerifyLiveness(_ context.Context, req domain.LivenessCheckRequest) (domain.LivenessCheckResult, error) {
	if strings.Contains(strings.ToUpper(req.SelfieBase64), "FAIL_LIVENESS") {
		return domain.LivenessCheckResult{
			ProviderName:      "INTERNATIONAL",
			LivenessReference: "INTL-LIVE-FAIL-" + uuid.NewString()[:8],
			Passed:            false,
			Status:            domain.KYCRejected,
			FailureReason:     "Liveness verification failed.",
		}, nil
	}

	return domain.LivenessCheckResult{
		ProviderName:      "INTERNATIONAL",
		LivenessReference: "INTL-LIVE-" + uuid.NewString()[:12],
		Passed:            true,
		Status:            domain.KYCApproved,
	}, nil
}
