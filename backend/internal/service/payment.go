package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"podlab/internal/config"
	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
)

const (
	PaymentStatusCreating        = "creating"
	PaymentStatusPending         = "pending"
	PaymentStatusCompleted       = "completed"
	PaymentStatusFailed          = "failed"
	PaymentStatusExpired         = "expired"
	PaymentStatusCreationUnknown = "creation_unknown"
)

const (
	EventTypeCompleted = "payment.completed"
	EventTypeFailed    = "payment.failed"
	EventTypeExpired   = "payment.expired"
)

const (
	EventResultProcessed = "processed"
	EventResultDuplicate = "duplicate"
	EventResultIgnored   = "ignored"
)

var (
	ErrPaymentInvalidAmount                  = errors.New("amount must be a positive integer")
	ErrPaymentInvalidID                      = errors.New("payment ID must be a valid UUID")
	ErrPaymentInvalidCurrency                = errors.New("unsupported currency")
	ErrPaymentInvalidPaymentMethod           = errors.New("unsupported payment method")
	ErrPaymentInvalidIdempotencyKey          = errors.New("idempotency key is required and must be at most 128 characters")
	ErrPaymentIdempotencyConflict            = errors.New("idempotency key was already used with a different request")
	ErrPaymentNotFound                       = errors.New("payment not found")
	ErrPaymentOwnershipMismatch              = errors.New("payment does not belong to this user")
	ErrPaymentNotPending                     = errors.New("payment is not in pending state")
	ErrPaymentAlreadyTerminal                = errors.New("payment is already in a terminal state")
	ErrPaymentEventAmountMismatch            = errors.New("event amount does not match payment")
	ErrPaymentEventCurrencyMismatch          = errors.New("event currency does not match payment")
	ErrPaymentEventOrderIDMismatch           = errors.New("event order ID does not match payment")
	ErrPaymentEventProviderMismatch          = errors.New("event provider does not match payment")
	ErrPaymentEventProviderPaymentIDMismatch = errors.New("event provider payment ID does not match payment")
	ErrPaymentInvalidEvent                   = errors.New("event provider, key, order ID, provider payment ID and positive amount are required")
	ErrPaymentInvalidEventType               = errors.New("invalid event type")
	ErrPaymentMockCompletionDisabled         = errors.New("mock payment completion is disabled")
	ErrPaymentProviderNotMock                = errors.New("provider is not mock")
)

const paymentDefaultCurrency = "IDR"
const paymentDefaultPaymentMethod = "QRIS"
const paymentMaxIdempotencyKeyLength = 128

type CreatePaymentInput struct {
	UserID         string
	AmountMinor    int64
	Currency       string
	PaymentMethod  string
	IdempotencyKey string
}

type PaymentDTO struct {
	ID                string     `json:"id"`
	UserID            string     `json:"user_id"`
	WalletID          string     `json:"wallet_id"`
	Provider          string     `json:"provider"`
	OrderID           string     `json:"order_id"`
	ProviderPaymentID string     `json:"provider_payment_id,omitempty"`
	IdempotencyKey    string     `json:"-"`
	AmountMinor       int64      `json:"amount_minor"`
	Currency          string     `json:"currency"`
	PaymentMethod     string     `json:"payment_method"`
	Status            string     `json:"status"`
	CheckoutURL       string     `json:"checkout_url,omitempty"`
	PaymentCode       string     `json:"payment_code,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
}

type PaymentEventInput struct {
	Provider          string
	EventKey          string
	EventType         string
	OrderID           string
	ProviderPaymentID string
	AmountMinor       int64
	Currency          string
}

type PaymentService interface {
	CreatePayment(ctx context.Context, in CreatePaymentInput) (*PaymentDTO, error)
	GetPayment(ctx context.Context, paymentID, userID string) (*PaymentDTO, error)
	ProcessCompletionEvent(ctx context.Context, in PaymentEventInput) error
	CompleteMockPayment(ctx context.Context, paymentID, userID string) error
}

type paymentService struct {
	payments      *repository.PaymentRepository
	wallets       *repository.WalletRepository
	walletService *WalletServiceImpl
	db            *postgres.Pool
	provider      PaymentProvider
	cfg           *config.PaymentConfig
}

func NewPaymentService(db *postgres.Pool, provider PaymentProvider, cfg *config.PaymentConfig, walletService *WalletServiceImpl) PaymentService {
	return &paymentService{
		payments:      repository.NewPaymentRepository(db),
		wallets:       repository.NewWalletRepository(db),
		walletService: walletService,
		db:            db,
		provider:      provider,
		cfg:           cfg,
	}
}

func (s *paymentService) CreatePayment(ctx context.Context, in CreatePaymentInput) (*PaymentDTO, error) {
	if s.cfg.Provider != "mock" {
		return nil, ErrPaymentProviderNotMock
	}

	in.UserID = strings.TrimSpace(in.UserID)
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	in.PaymentMethod = strings.ToUpper(strings.TrimSpace(in.PaymentMethod))

	if in.UserID == "" {
		return nil, ErrPaymentNotFound
	}
	if err := validatePaymentAmount(in.AmountMinor); err != nil {
		return nil, err
	}
	currency, err := normalizePaymentCurrency(in.Currency)
	if err != nil {
		return nil, err
	}
	in.Currency = currency
	if in.PaymentMethod == "" {
		in.PaymentMethod = paymentDefaultPaymentMethod
	}
	if err := validatePaymentMethod(in.PaymentMethod); err != nil {
		return nil, err
	}
	if err := validatePaymentIdempotencyKey(in.IdempotencyKey); err != nil {
		return nil, err
	}

	wallet, err := s.wallets.GetByUserID(ctx, s.db, in.UserID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrPaymentNotFound
		}
		return nil, err
	}

	requestHash := paymentRequestHash(in.UserID, wallet.ID, in.AmountMinor, in.Currency, in.PaymentMethod)

	existing, err := s.payments.GetByUserAndIdempotencyKey(ctx, s.db, in.UserID, in.IdempotencyKey)
	if err == nil {
		if existing.RequestHash != requestHash {
			return nil, ErrPaymentIdempotencyConflict
		}
		return toPaymentDTO(existing), nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	var orderBytes [16]byte
	if _, err := rand.Read(orderBytes[:]); err != nil {
		return nil, err
	}
	orderID := "ord-" + hex.EncodeToString(orderBytes[:])

	payment := &repository.Payment{
		UserID:            in.UserID,
		WalletID:          wallet.ID,
		Provider:          s.cfg.Provider,
		OrderID:           orderID,
		ProviderPaymentID: nil,
		IdempotencyKey:    in.IdempotencyKey,
		RequestHash:       requestHash,
		AmountMinor:       in.AmountMinor,
		Currency:          in.Currency,
		PaymentMethod:     in.PaymentMethod,
		Status:            PaymentStatusCreating,
		CheckoutURL:       nil,
		PaymentCode:       nil,
	}

	providerOut, err := s.provider.CreatePayment(ctx, ProviderCreateInput{
		UserID:         in.UserID,
		WalletID:       wallet.ID,
		OrderID:        orderID,
		AmountMinor:    in.AmountMinor,
		Currency:       in.Currency,
		PaymentMethod:  in.PaymentMethod,
		IdempotencyKey: in.IdempotencyKey,
		RequestHash:    requestHash,
	})
	if err != nil {
		return nil, err
	}
	if providerOut == nil ||
		!strings.HasPrefix(providerOut.ProviderPaymentID, "MOCK-") ||
		!strings.HasPrefix(providerOut.CheckoutURL, "mock://") ||
		!strings.HasPrefix(providerOut.PaymentCode, "MOCK-CODE-") ||
		providerOut.Status != PaymentStatusPending {
		return nil, errors.New("mock provider returned an invalid response")
	}

	payment.Status = PaymentStatusPending
	payment.ProviderPaymentID = &providerOut.ProviderPaymentID
	payment.CheckoutURL = &providerOut.CheckoutURL
	payment.PaymentCode = &providerOut.PaymentCode

	created, err := s.payments.Create(ctx, s.db, payment)
	if err != nil {
		// Another request may have created this idempotency key first.
		existing, lookupErr := s.payments.GetByUserAndIdempotencyKey(ctx, s.db, in.UserID, in.IdempotencyKey)
		if lookupErr == nil {
			if existing.RequestHash != requestHash {
				return nil, ErrPaymentIdempotencyConflict
			}
			return toPaymentDTO(existing), nil
		}
		return nil, err
	}

	return toPaymentDTO(created), nil
}

func (s *paymentService) GetPayment(ctx context.Context, paymentID, userID string) (*PaymentDTO, error) {
	if err := validatePaymentID(paymentID); err != nil {
		return nil, err
	}

	payment, err := s.payments.GetByID(ctx, s.db, paymentID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrPaymentNotFound
		}
		return nil, err
	}
	if payment.UserID != userID {
		return nil, ErrPaymentOwnershipMismatch
	}
	return toPaymentDTO(payment), nil
}

func (s *paymentService) ProcessCompletionEvent(ctx context.Context, in PaymentEventInput) error {
	in.Provider = strings.TrimSpace(in.Provider)
	in.EventKey = strings.TrimSpace(in.EventKey)
	in.EventType = strings.TrimSpace(in.EventType)
	in.OrderID = strings.TrimSpace(in.OrderID)
	in.ProviderPaymentID = strings.TrimSpace(in.ProviderPaymentID)

	if err := validatePaymentEventInput(in); err != nil {
		return err
	}

	currency, err := normalizePaymentCurrency(in.Currency)
	if err != nil {
		return err
	}
	in.Currency = currency

	payment, err := s.payments.GetByOrderID(ctx, s.db, in.OrderID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return ErrPaymentNotFound
		}
		return err
	}

	payloadHash := eventPayloadHash(in.Provider, in.EventKey, in.EventType, in.OrderID, in.ProviderPaymentID, in.AmountMinor, in.Currency)

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Lock payment first, then the wallet inside creditInTransaction.
	payment, err = s.payments.GetByIDForUpdate(ctx, tx, payment.ID)
	if err != nil {
		return err
	}
	if payment.OrderID != in.OrderID {
		return ErrPaymentEventOrderIDMismatch
	}

	// Recheck idempotency after acquiring the payment lock. Compare the full
	// payload hash before field-specific mismatch errors so reused event keys
	// with changed payloads always return a conflict.
	existingEvent, err := s.payments.GetPaymentEvent(ctx, tx, in.Provider, in.EventKey)
	if err == nil {
		if existingEvent.PayloadHash != payloadHash {
			return ErrPaymentIdempotencyConflict
		}
		return nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return err
	}

	if payment.Provider != in.Provider {
		return ErrPaymentEventProviderMismatch
	}
	if payment.ProviderPaymentID == nil || *payment.ProviderPaymentID != in.ProviderPaymentID {
		return ErrPaymentEventProviderPaymentIDMismatch
	}
	if payment.AmountMinor != in.AmountMinor {
		return ErrPaymentEventAmountMismatch
	}
	if payment.Currency != in.Currency {
		return ErrPaymentEventCurrencyMismatch
	}

	isTerminal := payment.Status == PaymentStatusCompleted ||
		payment.Status == PaymentStatusFailed || payment.Status == PaymentStatusExpired

	event := &repository.PaymentEvent{
		Provider:    in.Provider,
		EventKey:    in.EventKey,
		EventType:   in.EventType,
		OrderID:     in.OrderID,
		PayloadHash: payloadHash,
		Result:      EventResultProcessed,
	}

	switch in.EventType {
	case EventTypeCompleted:
		if isTerminal {
			if payment.Status == PaymentStatusCompleted {
				event.Result = EventResultDuplicate
			} else {
				event.Result = EventResultIgnored
			}
		} else if payment.Status != PaymentStatusPending {
			event.Result = EventResultIgnored
		} else {
			completedAt := time.Now().UTC()
			payment, err = s.payments.UpdateStatusAndProviderID(ctx, tx, payment.ID, PaymentStatusCompleted, in.ProviderPaymentID, &completedAt)
			if err != nil {
				return err
			}

			idempotencyKey := "payment:" + payment.ID + ":completed"
			_, err = s.walletService.creditInTransaction(ctx, tx, payment.UserID, payment.WalletID, payment.AmountMinor, idempotencyKey, "payment", payment.ID)
			if err != nil {
				return err
			}
		}

	case EventTypeFailed, EventTypeExpired:
		targetStatus := PaymentStatusFailed
		if in.EventType == EventTypeExpired {
			targetStatus = PaymentStatusExpired
		}

		if isTerminal {
			if payment.Status == targetStatus {
				event.Result = EventResultDuplicate
			} else {
				event.Result = EventResultIgnored
			}
		} else if payment.Status != PaymentStatusPending {
			event.Result = EventResultIgnored
		} else {
			payment, err = s.payments.UpdateStatusAndProviderID(ctx, tx, payment.ID, targetStatus, in.ProviderPaymentID, nil)
			if err != nil {
				return err
			}
		}
	}

	if _, err := s.payments.InsertPaymentEvent(ctx, tx, event); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// A different payment transaction may have claimed this unique event key.
			existingEvent, lookupErr := s.payments.GetPaymentEvent(ctx, tx, in.Provider, in.EventKey)
			if lookupErr == nil && existingEvent.PayloadHash != payloadHash {
				return ErrPaymentIdempotencyConflict
			}
			if lookupErr == nil {
				// Do not commit this transaction: its payment/wallet changes are
				// rolled back because the event receipt was already handled.
				return nil
			}
			if !errors.Is(lookupErr, repository.ErrNotFound) {
				return lookupErr
			}
		}
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return nil
}

func (s *paymentService) CompleteMockPayment(ctx context.Context, paymentID, userID string) error {
	if err := validatePaymentID(paymentID); err != nil {
		return err
	}
	if s.cfg.Provider != "mock" {
		return ErrPaymentProviderNotMock
	}
	if !s.cfg.EnableMockPaymentCompletion {
		return ErrPaymentMockCompletionDisabled
	}

	payment, err := s.payments.GetByID(ctx, s.db, paymentID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return ErrPaymentNotFound
		}
		return err
	}
	if payment.UserID != userID {
		return ErrPaymentOwnershipMismatch
	}
	if payment.Provider != "mock" {
		return ErrPaymentProviderNotMock
	}
	if payment.Status != PaymentStatusPending && payment.Status != PaymentStatusCompleted {
		return ErrPaymentNotPending
	}
	if payment.ProviderPaymentID == nil || strings.TrimSpace(*payment.ProviderPaymentID) == "" {
		return ErrPaymentEventProviderPaymentIDMismatch
	}

	eventKey := "mock-complete-" + paymentID
	if err := s.ProcessCompletionEvent(ctx, PaymentEventInput{
		Provider:          "mock",
		EventKey:          eventKey,
		EventType:         EventTypeCompleted,
		OrderID:           payment.OrderID,
		ProviderPaymentID: *payment.ProviderPaymentID,
		AmountMinor:       payment.AmountMinor,
		Currency:          payment.Currency,
	}); err != nil {
		return err
	}

	// A concurrent failed/expired event may win the payment row lock first.
	// Do not report success when the completion event was recorded as ignored.
	updated, err := s.payments.GetByID(ctx, s.db, paymentID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return ErrPaymentNotFound
		}
		return err
	}
	if updated.Status != PaymentStatusCompleted {
		return ErrPaymentNotPending
	}
	return nil
}

func validatePaymentID(paymentID string) error {
	if len(paymentID) != 36 ||
		paymentID[8] != '-' || paymentID[13] != '-' ||
		paymentID[18] != '-' || paymentID[23] != '-' {
		return ErrPaymentInvalidID
	}

	compact := strings.ReplaceAll(paymentID, "-", "")
	if _, err := hex.DecodeString(compact); err != nil {
		return ErrPaymentInvalidID
	}
	return nil
}

func validatePaymentAmount(amount int64) error {
	if amount <= 0 {
		return ErrPaymentInvalidAmount
	}
	return nil
}

func normalizePaymentCurrency(currency string) (string, error) {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		return paymentDefaultCurrency, nil
	}
	if currency != paymentDefaultCurrency {
		return "", ErrPaymentInvalidCurrency
	}
	return currency, nil
}

func validatePaymentMethod(method string) error {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		return ErrPaymentInvalidPaymentMethod
	}
	if method != paymentDefaultPaymentMethod {
		return ErrPaymentInvalidPaymentMethod
	}
	return nil
}

func validatePaymentIdempotencyKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > paymentMaxIdempotencyKeyLength {
		return ErrPaymentInvalidIdempotencyKey
	}
	return nil
}

func validatePaymentEventInput(in PaymentEventInput) error {
	if in.Provider != "mock" || strings.TrimSpace(in.EventKey) == "" ||
		len(strings.TrimSpace(in.EventKey)) > paymentMaxIdempotencyKeyLength ||
		strings.TrimSpace(in.OrderID) == "" || strings.TrimSpace(in.ProviderPaymentID) == "" ||
		in.AmountMinor <= 0 {
		return ErrPaymentInvalidEvent
	}
	if in.EventType != EventTypeCompleted && in.EventType != EventTypeFailed && in.EventType != EventTypeExpired {
		return ErrPaymentInvalidEventType
	}
	if _, err := normalizePaymentCurrency(in.Currency); err != nil {
		return err
	}
	return nil
}

func paymentRequestHash(userID, walletID string, amountMinor int64, currency, paymentMethod string) string {
	canonical := strings.Join([]string{
		userID,
		walletID,
		strconv.FormatInt(amountMinor, 10),
		currency,
		paymentMethod,
	}, "\x1f")
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

func eventPayloadHash(provider, eventKey, eventType, orderID, providerPaymentID string, amountMinor int64, currency string) string {
	canonical := strings.Join([]string{
		provider,
		eventKey,
		eventType,
		orderID,
		providerPaymentID,
		strconv.FormatInt(amountMinor, 10),
		currency,
	}, "\x1f")
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

func toPaymentDTO(p *repository.Payment) *PaymentDTO {
	dto := &PaymentDTO{
		ID:            p.ID,
		UserID:        p.UserID,
		WalletID:      p.WalletID,
		Provider:      p.Provider,
		OrderID:       p.OrderID,
		AmountMinor:   p.AmountMinor,
		Currency:      p.Currency,
		PaymentMethod: p.PaymentMethod,
		Status:        p.Status,
		CreatedAt:     p.CreatedAt,
		UpdatedAt:     p.UpdatedAt,
	}
	if p.ProviderPaymentID != nil {
		dto.ProviderPaymentID = *p.ProviderPaymentID
	}
	if p.CheckoutURL != nil {
		dto.CheckoutURL = *p.CheckoutURL
	}
	if p.PaymentCode != nil {
		dto.PaymentCode = *p.PaymentCode
	}
	if p.CompletedAt != nil {
		dto.CompletedAt = p.CompletedAt
	}
	return dto
}
