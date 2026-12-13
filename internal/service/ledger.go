package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type LedgerPosting struct {
	AccountID uuid.UUID
	Direction domain.LedgerDirection
	Amount    money.MinorUnits
}

type PostTransactionRequest struct {
	IdempotencyKey  string
	TransactionType domain.LedgerTransactionType
	Description     string
	CurrencyCode    string
	Metadata        map[string]any
	Postings        []LedgerPosting
}

type LedgerService struct {
	repo *postgres.LedgerRepository
}

func NewLedgerService(repo *postgres.LedgerRepository) *LedgerService {
	return &LedgerService{repo: repo}
}

// PostBalancedInTx validates double-entry balance, acquires sorted FOR UPDATE account locks, checks non-negativity, and writes entries idempotently.
func (s *LedgerService) PostBalancedInTx(ctx context.Context, tx pgx.Tx, req PostTransactionRequest) (domain.LedgerTransaction, error) {
	if existing, err := s.repo.GetTransactionByIdempotencyKey(ctx, tx, req.IdempotencyKey); err == nil {
		return existing, nil
	} else if !errors.Is(err, postgres.ErrNotFound) {
		return domain.LedgerTransaction{}, problem.Internal(err)
	}

	if len(req.Postings) < 2 {
		return domain.LedgerTransaction{}, problem.BadRequest("INVALID_LEDGER_POSTING", "A ledger transaction requires at least two entries.")
	}

	currency := req.CurrencyCode
	if currency == "" {
		currency = money.DefaultCurrency
	}

	var debitSum, creditSum money.MinorUnits
	accountIDs := make([]uuid.UUID, 0, len(req.Postings))
	debitDeltas := make(map[uuid.UUID]money.MinorUnits)

	for _, p := range req.Postings {
		if p.Amount <= 0 {
			return domain.LedgerTransaction{}, problem.BadRequest("INVALID_LEDGER_AMOUNT", "Ledger entry amounts must be positive.")
		}
		accountIDs = append(accountIDs, p.AccountID)
		switch p.Direction {
		case domain.DirectionDebit:
			debitSum += p.Amount
			debitDeltas[p.AccountID] += p.Amount
		case domain.DirectionCredit:
			creditSum += p.Amount
			debitDeltas[p.AccountID] -= p.Amount
		default:
			return domain.LedgerTransaction{}, problem.BadRequest("INVALID_LEDGER_DIRECTION", "Invalid ledger entry direction.")
		}
	}

	if debitSum != creditSum {
		return domain.LedgerTransaction{}, problem.Internal(errors.New("unbalanced ledger transaction rejected"))
	}

	sortedIDs := db.SortUUIDs(accountIDs)
	lockedAccounts, err := s.repo.LockAccountsForUpdate(ctx, tx, sortedIDs)
	if err != nil {
		return domain.LedgerTransaction{}, problem.Internal(err)
	}

	for _, accID := range sortedIDs {
		acc := lockedAccounts[accID]
		if acc.CurrencyCode != currency {
			return domain.LedgerTransaction{}, problem.BadRequest("CURRENCY_MISMATCH", "All ledger accounts in a transaction must share the same currency.")
		}
		if !acc.AllowNegative && debitDeltas[accID] > 0 {
			bal, err := s.repo.GetAccountBalance(ctx, tx, accID)
			if err != nil {
				return domain.LedgerTransaction{}, problem.Internal(err)
			}
			if bal < debitDeltas[accID] {
				return domain.LedgerTransaction{}, problem.Unprocessable("INSUFFICIENT_BALANCE", "Insufficient balance for this operation.")
			}
		}
	}

	entries := make([]domain.LedgerEntry, 0, len(req.Postings))
	for _, p := range req.Postings {
		entries = append(entries, domain.LedgerEntry{
			AccountID:    p.AccountID,
			Direction:    p.Direction,
			AmountMinor:  p.Amount,
			CurrencyCode: currency,
		})
	}

	lt, err := s.repo.InsertTransaction(ctx, tx, domain.LedgerTransaction{
		IdempotencyKey:  req.IdempotencyKey,
		TransactionType: req.TransactionType,
		Description:     req.Description,
		ReferenceCode:   generateReferenceCode(),
		Metadata:        req.Metadata,
	}, entries)
	if err != nil {
		return domain.LedgerTransaction{}, problem.Internal(err)
	}
	return lt, nil
}

func generateReferenceCode() string {
	buf := make([]byte, 5)
	_, _ = rand.Read(buf)
	return "TX-" + strings.ToUpper(hex.EncodeToString(buf))
}
