package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type NotificationService struct {
	notifRepo  *postgres.NotificationRepository
	userRepo   *postgres.UserRepository
	salaryRepo *postgres.SalaryAccountRepository
	splitRepo  *postgres.SplitRepository
	email      domain.EmailSender
	logger     *slog.Logger
}

func NewNotificationService(
	notifRepo *postgres.NotificationRepository,
	userRepo *postgres.UserRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	splitRepo *postgres.SplitRepository,
	email domain.EmailSender,
	logger *slog.Logger,
) *NotificationService {
	if logger == nil {
		logger = slog.Default()
	}
	return &NotificationService{
		notifRepo:  notifRepo,
		userRepo:   userRepo,
		salaryRepo: salaryRepo,
		splitRepo:  splitRepo,
		email:      email,
		logger:     logger,
	}
}

type NotificationsListResponse struct {
	UnreadCount int64                 `json:"unreadCount"`
	Items       []domain.Notification `json:"items"`
}

func (s *NotificationService) ListRecent(ctx context.Context, userID uuid.UUID, limit int) (NotificationsListResponse, error) {
	if limit < 1 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	items, unread, err := s.notifRepo.ListRecentByUser(ctx, userID, limit)
	if err != nil {
		return NotificationsListResponse{}, problem.Internal(err)
	}
	return NotificationsListResponse{UnreadCount: unread, Items: items}, nil
}

func (s *NotificationService) MarkRead(ctx context.Context, userID, notificationID uuid.UUID) (domain.Notification, error) {
	n, err := s.notifRepo.MarkRead(ctx, userID, notificationID)
	if err != nil {
		if err == postgres.ErrNotFound {
			return domain.Notification{}, problem.NotFound("NOTIFICATION_NOT_FOUND", "Notification not found.")
		}
		return domain.Notification{}, problem.Internal(err)
	}
	return n, nil
}

func (s *NotificationService) MarkAllRead(ctx context.Context, userID uuid.UUID) (int64, error) {
	count, err := s.notifRepo.MarkAllRead(ctx, userID)
	if err != nil {
		return 0, problem.Internal(err)
	}
	return count, nil
}

func (s *NotificationService) GetPreferences(ctx context.Context, userID uuid.UUID) (domain.NotificationPreference, error) {
	p, err := s.notifRepo.GetPreferences(ctx, userID)
	if err != nil {
		return domain.NotificationPreference{}, problem.Internal(err)
	}
	return p, nil
}

func (s *NotificationService) UpdatePreferences(ctx context.Context, pref domain.NotificationPreference) (domain.NotificationPreference, error) {
	updated, err := s.notifRepo.UpsertPreferences(ctx, pref)
	if err != nil {
		return domain.NotificationPreference{}, problem.Internal(err)
	}
	return updated, nil
}

func (s *NotificationService) NotifyInApp(ctx context.Context, userID uuid.UUID, nType, title, message string, actionURL *string, meta map[string]any) {
	pref, err := s.notifRepo.GetPreferences(ctx, userID)
	if err == nil && !pref.InAppEnabled {
		return
	}
	_, err = s.notifRepo.Create(ctx, nil, domain.Notification{
		UserID:    userID,
		Type:      nType,
		Title:     title,
		Message:   message,
		ActionURL: actionURL,
		Metadata:  meta,
	})
	if err != nil {
		s.logger.Warn("in_app_notification_create_failed", slog.String("type", nType), slog.Any("error", err))
	}
}

func (s *NotificationService) SendVerificationCode(ctx context.Context, email, firstName, code string) {
	_ = s.email.Send(ctx, domain.EmailMessage{
		To:       email,
		Subject:  "Verify your PaySplit email",
		HTMLBody: fmt.Sprintf("<p>Hi %s,</p><p>Your PaySplit verification code is <strong>%s</strong>. It expires in 15 minutes.</p>", firstName, code),
		TextBody: fmt.Sprintf("Hi %s, your PaySplit verification code is %s (valid for 15 minutes).", firstName, code),
		Category: "VERIFY",
	})
}

func (s *NotificationService) SendPasswordResetCode(ctx context.Context, email, firstName, code string) {
	_ = s.email.Send(ctx, domain.EmailMessage{
		To:       email,
		Subject:  "Reset your PaySplit password",
		HTMLBody: fmt.Sprintf("<p>Hi %s,</p><p>Your PaySplit password reset code is <strong>%s</strong>. It expires in 15 minutes.</p>", firstName, code),
		TextBody: fmt.Sprintf("Hi %s, your PaySplit password reset code is %s (valid for 15 minutes).", firstName, code),
		Category: "RESET",
	})
}

func (s *NotificationService) NotifySalaryReceived(ctx context.Context, userID uuid.UUID, amount money.MinorUnits, senderName string) {
	url := "/dashboard"
	s.NotifyInApp(ctx, userID, "SALARY_RECEIVED", "Salary deposit confirmed",
		fmt.Sprintf("Confirmed %s from %s in your salary account.", money.FormatNGN(amount), senderName),
		&url, map[string]any{"amountMinor": int64(amount), "senderName": senderName})

	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return
	}
	pref, err := s.notifRepo.GetPreferences(ctx, userID)
	if err == nil && !pref.EmailSalaryReceived {
		return
	}
	_ = s.email.Send(ctx, domain.EmailMessage{
		To:       user.Email,
		Subject:  "Salary deposit confirmed on PaySplit",
		HTMLBody: fmt.Sprintf("<p>Hi %s,</p><p>We received <strong>%s</strong> from %s into your PaySplit salary account.</p>", user.FirstName, money.FormatNGN(amount), senderName),
		TextBody: fmt.Sprintf("Hi %s, we received %s from %s into your PaySplit salary account.", user.FirstName, money.FormatNGN(amount), senderName),
		Category: "SALARY_RECEIVED",
	})
}

func (s *NotificationService) NotifySplitSummary(ctx context.Context, exec domain.SplitExecution) {
	url := "/split-history?execution=" + exec.ID.String()
	title := "Salary split completed"
	if exec.Status == domain.ExecPartiallyCompleted {
		title = "Salary split partially completed"
	} else if exec.Status == domain.ExecFailed {
		title = "Salary split failed"
	}
	s.NotifyInApp(ctx, exec.UserID, "SPLIT_EXECUTION", title,
		fmt.Sprintf("Allocated %s with %s remaining in salary account.", money.FormatNGN(exec.TotalAllocatedMinor), money.FormatNGN(exec.RemainderMinor)),
		&url, map[string]any{"executionId": exec.ID.String(), "status": string(exec.Status)})

	user, err := s.userRepo.GetByID(ctx, nil, exec.UserID)
	if err != nil {
		return
	}
	pref, err := s.notifRepo.GetPreferences(ctx, exec.UserID)
	if err == nil && !pref.EmailSplitCompleted {
		return
	}
	_ = s.email.Send(ctx, domain.EmailMessage{
		To:       user.Email,
		Subject:  title,
		HTMLBody: fmt.Sprintf("<p>Hi %s,</p><p>%s. Allocated: <strong>%s</strong>. Remaining: <strong>%s</strong>.</p>", user.FirstName, title, money.FormatNGN(exec.TotalAllocatedMinor), money.FormatNGN(exec.RemainderMinor)),
		TextBody: fmt.Sprintf("Hi %s, %s. Allocated: %s. Remaining: %s.", user.FirstName, title, money.FormatNGN(exec.TotalAllocatedMinor), money.FormatNGN(exec.RemainderMinor)),
		Category: "SPLIT_SUMMARY",
	})
}

func (s *NotificationService) NotifyTransferFailed(ctx context.Context, tx domain.ExternalTransfer, reason string) {
	url := "/split-history?execution=" + tx.ExecutionID.String()
	s.NotifyInApp(ctx, tx.UserID, "TRANSFER_FAILED", "Beneficiary payout reversed",
		fmt.Sprintf("Transfer of %s to %s failed (%s). Funds were returned to your salary balance.", money.FormatNGN(tx.AmountMinor), tx.AccountNameSnapshot, reason),
		&url, map[string]any{"transferId": tx.ID.String(), "executionId": tx.ExecutionID.String()})

	user, err := s.userRepo.GetByID(ctx, nil, tx.UserID)
	if err != nil {
		return
	}
	pref, err := s.notifRepo.GetPreferences(ctx, tx.UserID)
	if err == nil && !pref.EmailTransferFailed {
		return
	}
	_ = s.email.Send(ctx, domain.EmailMessage{
		To:       user.Email,
		Subject:  "PaySplit transfer failed & reversed",
		HTMLBody: fmt.Sprintf("<p>Hi %s,</p><p>Your transfer of <strong>%s</strong> to %s failed (%s) and has been reversed to your salary balance.</p>", user.FirstName, money.FormatNGN(tx.AmountMinor), tx.AccountNameSnapshot, reason),
		TextBody: fmt.Sprintf("Hi %s, your transfer of %s to %s failed (%s) and has been reversed.", user.FirstName, money.FormatNGN(tx.AmountMinor), tx.AccountNameSnapshot, reason),
		Category: "TRANSFER_FAILED",
	})
}

func (s *NotificationService) SendUpcomingSalaryReminders(ctx context.Context) error {
	targets, err := s.salaryRepo.ListActiveReminderTargets(ctx)
	if err != nil {
		return err
	}
	nowUTC := time.Now().UTC()
	for _, t := range targets {
		loc, err := time.LoadLocation(t.Timezone)
		if err != nil {
			loc = time.UTC
		}
		localNow := nowUTC.In(loc)
		today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		expectedDate := ComputeNextExpectedPayday(today, int(t.ExpectedSalaryDay))
		if expectedDate.Sub(today) == 48*time.Hour {
			_ = s.email.Send(ctx, domain.EmailMessage{
				To:       t.Email,
				Subject:  "Upcoming expected salary reminder",
				HTMLBody: fmt.Sprintf("<p>Hi %s,</p><p>Your expected payday (%s) is in 2 days. Automatic splits run once your deposit is confirmed in %s (%s).</p>", t.FirstName, expectedDate.Format("Jan 2, 2006"), t.BankName, t.AccountNumber),
				TextBody: fmt.Sprintf("Hi %s, your expected payday (%s) is in 2 days.", t.FirstName, expectedDate.Format("Jan 2, 2006")),
				Category: "PAYDAY_REMINDER",
			})
		}
	}
	return nil
}

func (s *NotificationService) SendMonthlySplitSummaries(ctx context.Context) error {
	now := time.Now().UTC()
	if now.Day() != 1 {
		return nil
	}
	end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, -1, 0)
	targets, err := s.splitRepo.ListMonthlySummaryTargets(ctx, start, end)
	if err != nil {
		return err
	}
	for _, t := range targets {
		_ = s.email.Send(ctx, domain.EmailMessage{
			To:       t.Email,
			Subject:  "Your monthly PaySplit summary",
			HTMLBody: fmt.Sprintf("<p>Hi %s,</p><p>Last month you ran %d salary split(s) allocating a total of <strong>%s</strong>.</p>", t.FirstName, t.ExecutionCount, money.FormatNGN(t.TotalAllocated)),
			TextBody: fmt.Sprintf("Hi %s, last month you ran %d salary split(s) allocating %s.", t.FirstName, t.ExecutionCount, money.FormatNGN(t.TotalAllocated)),
			Category: "MONTHLY_SUMMARY",
		})
	}
	return nil
}
