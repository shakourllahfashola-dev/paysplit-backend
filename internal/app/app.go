package app

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/handler"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/ratelimit"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/scheduler"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/provider/email"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/provider/kyc"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/provider/paystack"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
	"golang.org/x/time/rate"
)

type Application struct {
	Router          http.Handler
	Scheduler       *scheduler.Runner
	AuthService     *service.AuthService
	PaymentGateway  domain.PaymentGateway
	KYCVerifier     domain.KYCVerifier
	EmailSender     domain.EmailSender
	SplitEngine     *service.SplitEngine
	WebhookService  *service.WebhookService
}

type Option func(*depsOverride)

type depsOverride struct {
	payment domain.PaymentGateway
	kyc     domain.KYCVerifier
	email   domain.EmailSender
}

func WithPaymentGateway(p domain.PaymentGateway) Option {
	return func(d *depsOverride) { d.payment = p }
}

func WithKYCVerifier(k domain.KYCVerifier) Option {
	return func(d *depsOverride) { d.kyc = k }
}

func WithEmailSender(e domain.EmailSender) Option {
	return func(d *depsOverride) { d.email = e }
}

// Build wires repositories, providers, services, scheduler, and HTTP handlers.
func Build(cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger, version string, opts ...Option) (*Application, error) {
	if logger == nil {
		logger = slog.Default()
	}
	jwtMgr, err := security.NewJWTManager(cfg.JWTSecret, cfg.AccessTokenTTL)
	if err != nil {
		return nil, err
	}

	ov := &depsOverride{}
	for _, o := range opts {
		o(ov)
	}
	if ov.payment == nil {
		ov.payment = paystack.NewClient(cfg.Paystack, nil)
	}
	if ov.kyc == nil {
		ov.kyc = kyc.NewRegionRouter(kyc.NewDojahAdapter(cfg.Dojah, nil), kyc.NewInternationalAdapter())
	}
	if ov.email == nil {
		ov.email = email.NewRoutingSender(cfg.Brevo, cfg.Resend, nil, logger)
	}

	txMgr := db.NewTxManager(pool)
	auditRepo := postgres.NewAuditRepository(pool)
	userRepo := postgres.NewUserRepository(pool)
	tokRepo := postgres.NewAuthTokenRepository(pool)
	kycRepo := postgres.NewKYCRepository(pool)
	salaryRepo := postgres.NewSalaryAccountRepository(pool)
	ledgerRepo := postgres.NewLedgerRepository(pool)
	destRepo := postgres.NewDestinationRepository(pool)
	splitRepo := postgres.NewSplitRepository(pool)
	notifRepo := postgres.NewNotificationRepository(pool)
	adminRepo := postgres.NewAdminRepository(pool)

	auditSvc := service.NewAuditService(auditRepo, logger)
	notifSvc := service.NewNotificationService(notifRepo, userRepo, salaryRepo, splitRepo, ov.email, logger)
	ledgerSvc := service.NewLedgerService(ledgerRepo)
	authSvc := service.NewAuthService(cfg, txMgr, userRepo, tokRepo, jwtMgr, auditSvc, notifSvc)
	onboardingSvc := service.NewOnboardingService(txMgr, userRepo, kycRepo, salaryRepo, ledgerRepo, ov.kyc, ov.payment, auditSvc)
	destSvc := service.NewDestinationService(txMgr, destRepo, ledgerRepo, splitRepo, ledgerSvc, ov.payment, auditSvc)
	splitRuleSvc := service.NewSplitRuleService(txMgr, userRepo, salaryRepo, destRepo, splitRepo, ledgerRepo, auditSvc)
	splitEng := service.NewSplitEngine(txMgr, splitRepo, destRepo, ledgerRepo, salaryRepo, ledgerSvc, ov.payment, notifSvc, auditSvc, logger)
	webhookSvc := service.NewWebhookService(cfg, txMgr, splitRepo, salaryRepo, kycRepo, userRepo, splitEng, onboardingSvc, notifSvc)
	dashSvc := service.NewDashboardService(userRepo, salaryRepo, ledgerRepo, destSvc, splitRepo, splitRuleSvc, notifRepo)
	txSvc := service.NewTransactionService(userRepo, salaryRepo, ledgerRepo, destSvc, splitRuleSvc, splitEng, notifRepo)
	adminSvc := service.NewAdminService(
		cfg, txMgr, userRepo, tokRepo, kycRepo, salaryRepo, ledgerRepo, destSvc, splitRepo,
		splitRuleSvc, splitEng, onboardingSvc, adminRepo, auditRepo, notifSvc, auditSvc,
		ov.payment, ov.kyc, ov.email,
	)

	regLim := ratelimit.NewKeyedLimiter(rate.Every(30*time.Second), 10, 15*time.Minute)
	verLim := ratelimit.NewKeyedLimiter(rate.Every(30*time.Second), 10, 15*time.Minute)
	resLim := ratelimit.NewKeyedLimiter(rate.Every(40*time.Second), 3, 15*time.Minute)
	loginLim := ratelimit.NewKeyedLimiter(rate.Every(30*time.Second), 10, 15*time.Minute)
	forgotLim := ratelimit.NewKeyedLimiter(rate.Every(time.Minute), 5, 15*time.Minute)
	resetLim := ratelimit.NewKeyedLimiter(rate.Every(30*time.Second), 10, 15*time.Minute)
	runNowLim := ratelimit.NewKeyedLimiter(rate.Every(6*time.Second), 10, 10*time.Minute)

	handlers := handler.Handlers{
		Auth:          handler.NewAuthHandler(authSvc, onboardingSvc, txSvc, regLim, verLim, resLim, loginLim, forgotLim, resetLim),
		Onboarding:    handler.NewOnboardingHandler(onboardingSvc),
		Destinations:  handler.NewDestinationsHandler(destSvc),
		Splits:        handler.NewSplitsHandler(splitRuleSvc, splitEng, runNowLim),
		DashboardTx:   handler.NewDashboardTxHandler(dashSvc, txSvc),
		Notifications: handler.NewNotificationsHandler(notifSvc),
		Webhooks:      handler.NewWebhooksHandler(webhookSvc),
		Admin:         handler.NewAdminHandler(adminSvc, authSvc),
	}

	router := httpserver.NewRouter(httpserver.RouterOptions{
		Config:   cfg,
		Logger:   logger,
		DBPinger: pool,
		Version:  version,
		MountV1: func(r chi.Router) {
			handler.MountV1(r, handler.RouteDeps{
				JWTManager: jwtMgr,
				UserRepo:   userRepo,
				SalaryRepo: salaryRepo,
				Handlers:   handlers,
			})
		},
	})

	sched := scheduler.NewRunner(
		pool,
		logger,
		scheduler.Job{
			Name:     "reconcile_pending_transfers",
			LockID:   810001,
			Interval: 5 * time.Minute,
			Run:      func(ctx context.Context) error { return splitEng.ReconcilePendingTransfers(ctx) },
		},
		scheduler.Job{
			Name:     "recover_stuck_splits",
			LockID:   810002,
			Interval: 10 * time.Minute,
			Run:      func(ctx context.Context) error { return splitEng.RecoverStuckSplits(ctx) },
		},
		scheduler.Job{
			Name:     "upcoming_salary_reminders",
			LockID:   810003,
			Interval: 24 * time.Hour,
			Run:      func(ctx context.Context) error { return notifSvc.SendUpcomingSalaryReminders(ctx) },
		},
		scheduler.Job{
			Name:     "monthly_split_summaries",
			LockID:   810004,
			Interval: 24 * time.Hour,
			Run:      func(ctx context.Context) error { return notifSvc.SendMonthlySplitSummaries(ctx) },
		},
	)

	return &Application{
		Router:         router,
		Scheduler:      sched,
		AuthService:    authSvc,
		PaymentGateway: ov.payment,
		KYCVerifier:    ov.kyc,
		EmailSender:    ov.email,
		SplitEngine:    splitEng,
		WebhookService: webhookSvc,
	}, nil
}
