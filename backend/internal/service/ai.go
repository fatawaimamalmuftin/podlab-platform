package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
)

const (
	aiInputPricePerTokenMinor  int64 = 1
	aiOutputPricePerTokenMinor int64 = 2
	aiMaxInputCharacters             = 4000
	aiMaxOutputTokens                = 128
	aiDefaultOutputTokens            = 64
	aiDefaultUsagePageSize           = 50
	aiMaxUsagePageSize               = 100
)

var (
	ErrAIInvalidInput              = errors.New("invalid AI request")
	ErrAIModelNotFound             = errors.New("AI model not found")
	ErrAIInvalidIdempotencyKey     = errors.New("idempotency key is required and must be at most 128 characters")
	ErrAIIdempotencyConflict       = errors.New("idempotency key was already used with a different request")
	ErrAIInsufficientFunds         = errors.New("insufficient wallet balance for this AI request")
	ErrAIUsageNotFound             = errors.New("AI usage record not found")
	ErrAIReservationRetryExhausted = errors.New("AI wallet reservation changed while retrying")
	ErrAIReservationCleanupFailed  = errors.New("AI provider failed and wallet reservation cleanup failed")
)

type AICompletionInput struct {
	UserID         string
	ModelCode      string
	Prompt         string
	MaxTokens      int
	IdempotencyKey string
}

type AIUsageDTO struct {
	ID           string    `json:"id"`
	ModelCode    string    `json:"model_code"`
	Provider     string    `json:"provider"`
	InputTokens  int       `json:"input_tokens"`
	OutputTokens int       `json:"output_tokens"`
	TotalTokens  int       `json:"total_tokens"`
	AmountMinor  int64     `json:"amount_minor"`
	Currency     string    `json:"currency"`
	Response     string    `json:"response"`
	CreatedAt    time.Time `json:"created_at"`
}

type AIService interface {
	ListModels() []AIModelDTO
	Complete(ctx context.Context, in AICompletionInput) (*AIUsageDTO, error)
	ListUsage(ctx context.Context, userID string, limit, offset int) ([]*AIUsageDTO, error)
}

type aiService struct {
	usages   *repository.AIRepository
	db       *postgres.Pool
	provider AIProvider
	wallets  WalletService
}

func NewAIService(db *postgres.Pool, provider AIProvider, wallets WalletService) AIService {
	return &aiService{
		usages:   repository.NewAIRepository(db),
		db:       db,
		provider: provider,
		wallets:  wallets,
	}
}

func (s *aiService) ListModels() []AIModelDTO {
	return aiModelCatalog()
}

func aiModelCatalog() []AIModelDTO {
	return []AIModelDTO{{
		Code:                     AIModelPodLabTextBasic,
		Name:                     "PodLab Text Basic",
		Provider:                 AIProviderMock,
		Description:              "Deterministic local mock model. It does not call an external AI provider.",
		InputPricePerTokenMinor:  aiInputPricePerTokenMinor,
		OutputPricePerTokenMinor: aiOutputPricePerTokenMinor,
		MaxInputCharacters:       aiMaxInputCharacters,
		MaxOutputTokens:          aiMaxOutputTokens,
		Currency:                 DefaultCurrency,
	}}
}

func (s *aiService) Complete(ctx context.Context, in AICompletionInput) (*AIUsageDTO, error) {
	in.UserID = strings.TrimSpace(in.UserID)
	in.ModelCode = strings.TrimSpace(in.ModelCode)
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)

	if in.UserID == "" {
		return nil, ErrAIUsageNotFound
	}
	model, ok := findAIModel(in.ModelCode)
	if !ok {
		return nil, ErrAIModelNotFound
	}
	if strings.TrimSpace(in.Prompt) == "" || len([]rune(in.Prompt)) > model.MaxInputCharacters {
		return nil, ErrAIInvalidInput
	}
	if in.MaxTokens == 0 {
		in.MaxTokens = aiDefaultOutputTokens
	}
	if in.MaxTokens < 1 || in.MaxTokens > model.MaxOutputTokens {
		return nil, ErrAIInvalidInput
	}
	if err := validateAIIdempotencyKey(in.IdempotencyKey); err != nil {
		return nil, err
	}

	requestHash := aiRequestHash(in)
	existing, err := s.usages.GetByUserAndIdempotencyKey(ctx, s.db, in.UserID, in.IdempotencyKey)
	if err == nil {
		if existing.RequestHash != requestHash {
			return nil, ErrAIIdempotencyConflict
		}
		return toAIUsageDTO(existing), nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	inputTokens := estimateAITokens(in.Prompt)
	reserveAmount := int64(inputTokens)*model.InputPricePerTokenMinor + int64(in.MaxTokens)*model.OutputPricePerTokenMinor
	if reserveAmount <= 0 {
		return nil, ErrAIInvalidInput
	}

	referenceID := aiWalletReferenceID(in.UserID, in.IdempotencyKey)
	referenceType := "ai_usage:" + requestHash
	reserved, walletKey, err := s.reserveAIWallet(ctx, in.UserID, in.IdempotencyKey, referenceID, referenceType, reserveAmount)
	if err != nil {
		return nil, err
	}

	providerOut, err := s.provider.Generate(ctx, AIProviderInput{
		ModelCode: in.ModelCode, Prompt: in.Prompt, MaxTokens: in.MaxTokens,
	})
	if err != nil || providerOut == nil || providerOut.OutputTokens < 0 || providerOut.OutputTokens > in.MaxTokens || strings.TrimSpace(providerOut.Text) == "" {
		if cleanupErr := cleanupAIReservation(reserved.Reservation.ID, walletKey, referenceType, referenceID, in.UserID, reserveAmount, s.wallets); cleanupErr != nil {
			return nil, ErrAIReservationCleanupFailed
		}
		return nil, ErrAIProviderFailed
	}

	outputTokens := estimateAITokens(providerOut.Text)
	if outputTokens != providerOut.OutputTokens || outputTokens > in.MaxTokens {
		if cleanupErr := cleanupAIReservation(reserved.Reservation.ID, walletKey, referenceType, referenceID, in.UserID, reserveAmount, s.wallets); cleanupErr != nil {
			return nil, ErrAIReservationCleanupFailed
		}
		return nil, ErrAIProviderFailed
	}
	actualAmount := int64(inputTokens)*model.InputPricePerTokenMinor + int64(outputTokens)*model.OutputPricePerTokenMinor

	_, err = s.wallets.CaptureReservation(ctx, ReservationMutationInput{
		UserID: in.UserID, ReservationID: reserved.Reservation.ID, AmountMinor: actualAmount, Currency: DefaultCurrency,
		IdempotencyKey: walletKey + ":capture", ReferenceType: referenceType, ReferenceID: referenceID,
	})
	if err != nil {
		return nil, err
	}

	remaining := reserveAmount - actualAmount
	if remaining > 0 {
		_, err = s.wallets.ReleaseReservation(ctx, ReservationMutationInput{
			UserID: in.UserID, ReservationID: reserved.Reservation.ID, AmountMinor: remaining, Currency: DefaultCurrency,
			IdempotencyKey: walletKey + ":release", ReferenceType: referenceType, ReferenceID: referenceID,
		})
		if err != nil {
			return nil, err
		}
	}

	usage := &repository.AIUsage{
		UserID: in.UserID, ModelCode: model.Code, Provider: AIProviderMock,
		IdempotencyKey: in.IdempotencyKey, RequestHash: requestHash,
		InputTokens: inputTokens, OutputTokens: outputTokens, TotalTokens: inputTokens + outputTokens,
		AmountMinor: actualAmount, Currency: DefaultCurrency, ResponseText: providerOut.Text,
	}
	created, err := s.usages.CreateUsage(ctx, s.db, usage)
	if err != nil {
		existing, lookupErr := s.usages.GetByUserAndIdempotencyKey(ctx, s.db, in.UserID, in.IdempotencyKey)
		if lookupErr == nil {
			if existing.RequestHash != requestHash {
				return nil, ErrAIIdempotencyConflict
			}
			return toAIUsageDTO(existing), nil
		}
		return nil, err
	}
	return toAIUsageDTO(created), nil
}

func (s *aiService) ListUsage(ctx context.Context, userID string, limit, offset int) ([]*AIUsageDTO, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, ErrAIUsageNotFound
	}
	if limit <= 0 {
		limit = aiDefaultUsagePageSize
	}
	if limit > aiMaxUsagePageSize {
		limit = aiMaxUsagePageSize
	}
	if offset < 0 {
		offset = 0
	}
	usages, err := s.usages.ListByUser(ctx, s.db, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*AIUsageDTO, 0, len(usages))
	for _, usage := range usages {
		out = append(out, toAIUsageDTO(usage))
	}
	return out, nil
}

func findAIModel(code string) (AIModelDTO, bool) {
	for _, model := range aiModelCatalog() {
		if model.Code == code {
			return model, true
		}
	}
	return AIModelDTO{}, false
}

func estimateAITokens(value string) int {
	return len(strings.Fields(value))
}

func validateAIIdempotencyKey(key string) error {
	if strings.TrimSpace(key) == "" || len(key) > 128 {
		return ErrAIInvalidIdempotencyKey
	}
	return nil
}

func aiRequestHash(in AICompletionInput) string {
	payload, _ := json.Marshal(struct {
		UserID    string `json:"user_id"`
		ModelCode string `json:"model_code"`
		Prompt    string `json:"prompt"`
		MaxTokens int    `json:"max_tokens"`
	}{in.UserID, in.ModelCode, in.Prompt, in.MaxTokens})
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:])
}

func aiWalletReferenceID(userID, key string) string {
	hash := sha256.Sum256([]byte("ai-reference\x00" + userID + "\x00" + key))
	return hex.EncodeToString(hash[:])
}

func aiWalletIdempotencyKey(userID, key string) string {
	hash := sha256.Sum256([]byte(userID + "\x00" + key))
	return "ai:" + hex.EncodeToString(hash[:])
}

func (s *aiService) reserveAIWallet(ctx context.Context, userID, idempotencyKey, referenceID, referenceType string, amount int64) (*MutationResult, string, error) {
	baseKey := aiWalletIdempotencyKey(userID, idempotencyKey)
	for retry := 0; retry < 3; retry++ {
		attempt, err := s.usages.NextWalletAttempt(ctx, s.db, userID, referenceID, referenceType)
		if errors.Is(err, repository.ErrNotFound) {
			return nil, "", ErrAIIdempotencyConflict
		}
		if err != nil {
			return nil, "", err
		}
		walletKey := baseKey + ":attempt:" + strconv.Itoa(attempt)
		reserved, err := s.wallets.Reserve(ctx, MutationInput{
			UserID: userID, AmountMinor: amount, Currency: DefaultCurrency,
			IdempotencyKey: walletKey + ":reserve", ReferenceType: referenceType, ReferenceID: referenceID,
		})
		if err != nil {
			if errors.Is(err, ErrInsufficientFunds) {
				return nil, "", ErrAIInsufficientFunds
			}
			if errors.Is(err, ErrIdempotencyConflict) {
				return nil, "", ErrAIIdempotencyConflict
			}
			return nil, "", err
		}
		if reserved.Reservation == nil {
			return nil, "", errors.New("AI wallet reservation was not created")
		}
		// A concurrent request may have released the reservation after this
		// attempt number was read. Re-read the ledger and reserve a fresh attempt.
		if reserved.Reservation.State == "settled" &&
			reserved.Reservation.CapturedMinor == 0 &&
			reserved.Reservation.ReleasedMinor == reserved.Reservation.InitialMinor {
			continue
		}
		return reserved, walletKey, nil
	}
	return nil, "", ErrAIReservationRetryExhausted
}

func cleanupAIReservation(reservationID, walletKey, referenceType, referenceID, userID string, amount int64, wallets WalletService) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := wallets.ReleaseReservation(ctx, ReservationMutationInput{
		UserID: userID, ReservationID: reservationID, AmountMinor: amount, Currency: DefaultCurrency,
		IdempotencyKey: walletKey + ":release-failure", ReferenceType: referenceType, ReferenceID: referenceID,
	})
	return err
}

func toAIUsageDTO(usage *repository.AIUsage) *AIUsageDTO {
	return &AIUsageDTO{
		ID: usage.ID, ModelCode: usage.ModelCode, Provider: usage.Provider,
		InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, TotalTokens: usage.TotalTokens,
		AmountMinor: usage.AmountMinor, Currency: usage.Currency, Response: usage.ResponseText, CreatedAt: usage.CreatedAt,
	}
}
