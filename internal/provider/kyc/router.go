package kyc

import (
	"context"
	"strings"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

// RegionRouter implements domain.KYCVerifier by selecting the regional provider adapter.
type RegionRouter struct {
	nigeria       *DojahAdapter
	international *InternationalAdapter
}

func NewRegionRouter(nigeria *DojahAdapter, international *InternationalAdapter) *RegionRouter {
	return &RegionRouter{
		nigeria:       nigeria,
		international: international,
	}
}

func (r *RegionRouter) IsConfigured(regionCode string) bool {
	if strings.EqualFold(strings.TrimSpace(regionCode), "NG") {
		return r.nigeria.IsConfigured()
	}
	return true
}

func (r *RegionRouter) VerifyIdentity(ctx context.Context, req domain.IdentityCheckRequest) (domain.IdentityCheckResult, error) {
	if strings.EqualFold(strings.TrimSpace(req.RegionCode), "NG") {
		return r.nigeria.VerifyIdentity(ctx, req)
	}
	return r.international.VerifyIdentity(ctx, req)
}

func (r *RegionRouter) VerifyLiveness(ctx context.Context, req domain.LivenessCheckRequest) (domain.LivenessCheckResult, error) {
	if strings.EqualFold(strings.TrimSpace(req.RegionCode), "NG") {
		return r.nigeria.VerifyLiveness(ctx, req)
	}
	return r.international.VerifyLiveness(ctx, req)
}
