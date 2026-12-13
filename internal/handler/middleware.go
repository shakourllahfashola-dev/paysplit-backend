package handler

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/ratelimit"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type authUserKeyType struct{}

var authUserContextKey = authUserKeyType{}

type AuthPrincipal struct {
	UserID uuid.UUID
	Email  string
	Role   domain.UserRole
}

func PrincipalFromContext(ctx context.Context) (AuthPrincipal, bool) {
	p, ok := ctx.Value(authUserContextKey).(AuthPrincipal)
	return p, ok
}

// RequireAuth validates the Bearer JWT, checks active status in DB, and enforces allowed roles.
func RequireAuth(jwtMgr *security.JWTManager, userRepo *postgres.UserRepository, allowedRoles ...domain.UserRole) func(http.Handler) http.Handler {
	roleSet := make(map[domain.UserRole]struct{}, len(allowedRoles))
	for _, r := range allowedRoles {
		roleSet[r] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
			if !strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
				problem.Write(w, r, problem.Unauthorized("UNAUTHORIZED", "Authentication required."))
				return
			}
			tokenStr := strings.TrimSpace(authHeader[7:])
			claims, err := jwtMgr.ParseAccessToken(tokenStr)
			if err != nil {
				problem.Write(w, r, problem.Unauthorized("INVALID_TOKEN", "Access token is invalid or expired."))
				return
			}

			uid, err := uuid.Parse(claims.Subject)
			if err != nil {
				problem.Write(w, r, problem.Unauthorized("INVALID_TOKEN", "Invalid subject claim."))
				return
			}

			user, err := userRepo.GetByID(r.Context(), nil, uid)
			if err != nil || !user.Active {
				problem.Write(w, r, problem.Unauthorized("UNAUTHORIZED", "Account is inactive or unavailable."))
				return
			}
			if len(roleSet) > 0 {
				if _, ok := roleSet[user.Role]; !ok {
					problem.Write(w, r, problem.Forbidden("FORBIDDEN", "You do not have permission to access this resource."))
					return
				}
			}

			ctx := context.WithValue(r.Context(), authUserContextKey, AuthPrincipal{
				UserID: user.ID,
				Email:  user.Email,
				Role:   user.Role,
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireKYCApproved enforces live DB KYC approval before restricted actions.
func RequireKYCApproved(userRepo *postgres.UserRepository) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				problem.Write(w, r, problem.Unauthorized("UNAUTHORIZED", "Authentication required."))
				return
			}
			user, err := userRepo.GetByID(r.Context(), nil, p.UserID)
			if err != nil {
				problem.Write(w, r, problem.Unauthorized("UNAUTHORIZED", "User not found."))
				return
			}
			if user.KYCStatus != domain.KYCApproved {
				problem.Write(w, r, problem.Forbidden("KYC_NOT_APPROVED", "Complete identity verification and biometrics before using this feature."))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireActiveSalaryAccount enforces live active dedicated salary account status.
func RequireActiveSalaryAccount(salaryRepo *postgres.SalaryAccountRepository) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				problem.Write(w, r, problem.Unauthorized("UNAUTHORIZED", "Authentication required."))
				return
			}
			sal, err := salaryRepo.GetByUserID(r.Context(), nil, p.UserID)
			if err != nil || sal.Status != domain.SalaryAccountActive {
				problem.Write(w, r, problem.Forbidden("SALARY_ACCOUNT_NOT_ACTIVE", "An active salary collection account is required."))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func clientIP(r *http.Request) *string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		ip := strings.TrimSpace(parts[0])
		if ip != "" {
			return &ip
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return &host
	}
	if r.RemoteAddr != "" {
		addr := r.RemoteAddr
		return &addr
	}
	return nil
}

func clientUserAgent(r *http.Request) *string {
	ua := strings.TrimSpace(r.UserAgent())
	if ua == "" {
		return nil
	}
	if len(ua) > 512 {
		ua = ua[:512]
	}
	return &ua
}

func parseIntQuery(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}

func checkRateLimit(w http.ResponseWriter, r *http.Request, limiter *ratelimit.KeyedLimiter, key string) bool {
	if limiter == nil || limiter.Allow(key) {
		return true
	}
	problem.Write(w, r, problem.RateLimited("Too many requests. Please wait a moment before trying again."))
	return false
}
