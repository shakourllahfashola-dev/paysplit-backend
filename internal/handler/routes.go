package handler

import (
	"github.com/go-chi/chi/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type Handlers struct {
	Auth          *AuthHandler
	Onboarding    *OnboardingHandler
	Destinations  *DestinationsHandler
	Splits        *SplitsHandler
	DashboardTx   *DashboardTxHandler
	Notifications *NotificationsHandler
	Webhooks      *WebhooksHandler
	Admin         *AdminHandler
}

type RouteDeps struct {
	JWTManager *security.JWTManager
	UserRepo   *postgres.UserRepository
	SalaryRepo *postgres.SalaryAccountRepository
	Handlers   Handlers
}

// MountV1 registers all /api/v1 endpoints with strict RBAC and KYC/salary-account guards.
func MountV1(r chi.Router, deps RouteDeps) {
	h := deps.Handlers
	authAny := RequireAuth(deps.JWTManager, deps.UserRepo, domain.RoleCustomer, domain.RoleAdmin)
	authCustomer := RequireAuth(deps.JWTManager, deps.UserRepo, domain.RoleCustomer)
	authAdmin := RequireAuth(deps.JWTManager, deps.UserRepo, domain.RoleAdmin)
	kycApproved := RequireKYCApproved(deps.UserRepo)
	activeSalary := RequireActiveSalaryAccount(deps.SalaryRepo)

	// Public Customer Auth
	r.Route("/auth", func(r chi.Router) {
		r.Post("/register", h.Auth.Register)
		r.Post("/verify-email", h.Auth.VerifyEmail)
		r.Post("/resend-verification", h.Auth.ResendVerification)
		r.Post("/login", h.Auth.Login(domain.RoleCustomer))
		r.Post("/refresh", h.Auth.Refresh(domain.RoleCustomer))
		r.Post("/logout", h.Auth.Logout)
		r.Post("/forgot-password", h.Auth.ForgotPassword(domain.RoleCustomer))
		r.Post("/reset-password", h.Auth.ResetPassword(domain.RoleCustomer))

		r.With(authCustomer).Get("/me", h.Auth.Me(domain.RoleCustomer))
	})

	// Public Webhooks
	r.Route("/webhooks", func(r chi.Router) {
		r.Post("/paystack", h.Webhooks.Paystack)
		r.Post("/dojah", h.Webhooks.Dojah)
	})

	// Isolated Admin Auth & Operations
	r.Route("/admin", func(r chi.Router) {
		r.Route("/auth", func(r chi.Router) {
			r.Post("/login", h.Auth.Login(domain.RoleAdmin))
			r.Post("/refresh", h.Auth.Refresh(domain.RoleAdmin))
			r.Post("/logout", h.Auth.Logout)
			r.Post("/forgot-password", h.Auth.ForgotPassword(domain.RoleAdmin))
			r.Post("/reset-password", h.Auth.ResetPassword(domain.RoleAdmin))
		})

		r.Group(func(r chi.Router) {
			r.Use(authAdmin)
			r.Get("/me", h.Auth.Me(domain.RoleAdmin))
			r.Get("/overview", h.Admin.GetOverview)
			r.Get("/users", h.Admin.ListUsers)
			r.Get("/users/{userId}", h.Admin.GetUserDetail)
			r.Patch("/users/{userId}/status", h.Admin.UpdateUserStatus)
			r.Post("/users/{userId}/kyc-review", h.Admin.ReviewKYC)
			r.Get("/pay-ins", h.Admin.ListPayIns)
			r.Post("/pay-ins", h.Admin.SimulatePayIn)
			r.Get("/transactions", h.Admin.ListTransactions)
			r.Get("/audit-logs", h.Admin.ListAuditLogs)
			r.Get("/system-status", h.Admin.GetSystemStatus)
			r.Patch("/settings/profile", h.Admin.UpdateProfile)
			r.Post("/settings/change-password", h.Admin.ChangePassword)
		})
	})

	// Authenticated Customer Endpoints (pre-KYC permitted for profile, onboarding, viewing, and draft configuration)
	r.Group(func(r chi.Router) {
		r.Use(authAny)

		r.Route("/profile", func(r chi.Router) {
			r.Get("/", h.Auth.GetProfile)
			r.Patch("/", h.Auth.UpdateProfile)
			r.Post("/change-password", h.Auth.ChangePassword)
			r.Get("/export", h.Auth.ExportUserData)
		})

		r.Get("/onboarding/status", h.Onboarding.GetOnboardingStatus)
		r.Put("/onboarding/profile", h.Onboarding.UpdateOnboardingProfile)

		r.Get("/kyc/status", h.Onboarding.GetKYCStatus)
		r.Post("/kyc/verify-identity", h.Onboarding.VerifyIdentity)
		r.Post("/kyc/liveness", h.Onboarding.VerifyLiveness)

		r.Get("/salary-account", h.Onboarding.GetSalaryAccount)
		r.With(kycApproved).Post("/salary-account/provision", h.Onboarding.ProvisionSalaryAccount)
		r.With(kycApproved, activeSalary).Put("/salary-account/schedule", h.Onboarding.UpdateSalarySchedule)

		r.Get("/banks", h.Destinations.ListBanks)
		r.Post("/banks/resolve", h.Destinations.ResolveBankAccount)

		r.Route("/wallets", func(r chi.Router) {
			r.Get("/", h.Destinations.ListWallets)
			r.Post("/", h.Destinations.CreateWallet)
			r.Get("/activity", h.Destinations.ListAllWalletActivity)
			r.Get("/{walletId}", h.Destinations.GetWalletDetail)
			r.Patch("/{walletId}", h.Destinations.UpdateWallet)
			r.Delete("/{walletId}", h.Destinations.DeleteWallet)
			r.Get("/{walletId}/activity", h.Destinations.ListSingleWalletActivity)
			r.With(kycApproved, activeSalary).Post("/{walletId}/move-to-salary", h.Destinations.MoveWalletToSalary)
		})

		r.Route("/beneficiaries", func(r chi.Router) {
			r.Get("/", h.Destinations.ListBeneficiaries)
			r.Post("/", h.Destinations.CreateBeneficiary)
			r.Get("/{beneficiaryId}", h.Destinations.GetBeneficiaryDetail)
			r.Patch("/{beneficiaryId}", h.Destinations.UpdateBeneficiary)
			r.Delete("/{beneficiaryId}", h.Destinations.DeleteBeneficiary)
			r.Get("/{beneficiaryId}/transfers", h.Destinations.ListBeneficiaryTransfers)
		})

		r.Route("/split-rules", func(r chi.Router) {
			r.Get("/", h.Splits.GetOverview)
			r.Post("/", h.Splits.CreateRule)
			r.Patch("/{ruleId}", h.Splits.UpdateRule)
			r.Patch("/{ruleId}/status", h.Splits.UpdateRuleStatus)
			r.Delete("/{ruleId}", h.Splits.DeleteRule)
		})

		r.Route("/splits", func(r chi.Router) {
			r.Use(kycApproved, activeSalary)
			r.Get("/run-now/preview", h.Splits.RunNowPreview)
			r.Post("/run-now", h.Splits.RunNowExecute)
			r.Get("/history", h.Splits.ListHistory)
			r.Get("/history/{executionId}", h.Splits.GetHistoryDetail)
		})

		r.Get("/dashboard/summary", h.DashboardTx.GetSummary)

		r.Route("/transactions", func(r chi.Router) {
			r.Get("/", h.DashboardTx.ListTransactions)
			r.Get("/statement.csv", h.DashboardTx.DownloadStatementCSV)
			r.Get("/statement.pdf", h.DashboardTx.DownloadStatementPDF)
			r.Get("/{transactionId}", h.DashboardTx.GetTransactionReceipt)
			r.Get("/{transactionId}/receipt.pdf", h.DashboardTx.DownloadReceiptPDF)
		})

		r.Route("/notifications", func(r chi.Router) {
			r.Get("/", h.Notifications.List)
			r.Post("/read-all", h.Notifications.MarkAllRead)
			r.Post("/{notificationId}/read", h.Notifications.MarkRead)
			r.Get("/preferences", h.Notifications.GetPreferences)
			r.Patch("/preferences", h.Notifications.UpdatePreferences)
		})
	})
}
