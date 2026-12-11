package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"podlab/internal/middleware"
	"podlab/internal/service"
)

type walletTransferPrepareRequest struct {
	RecipientEmail string `json:"recipient_email" binding:"required"`
	AmountMinor    int64  `json:"amount_minor" binding:"required"`
	Currency       string `json:"currency"`
	Note           string `json:"note"`
}

type walletTransferConfirmRequest struct {
	ConfirmPassword string `json:"confirm_password" binding:"required"`
}

type WalletTransferHandler struct {
	svc service.WalletTransferService
}

func NewWalletTransferHandler(svc service.WalletTransferService) *WalletTransferHandler {
	return &WalletTransferHandler{svc: svc}
}

func (h *WalletTransferHandler) Prepare(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if idempotencyKey == "" || len(idempotencyKey) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a valid Idempotency-Key header is required"})
		return
	}

	var req walletTransferPrepareRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	intent, err := h.svc.Prepare(c.Request.Context(), service.WalletTransferPrepareInput{
		SenderUserID:   userID,
		RecipientEmail: req.RecipientEmail,
		AmountMinor:    req.AmountMinor,
		Currency:       req.Currency,
		Note:           req.Note,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeWalletTransferError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"intent": intent})
}

func (h *WalletTransferHandler) Confirm(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	var req walletTransferConfirmRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	transfer, err := h.svc.Confirm(c.Request.Context(), service.WalletTransferConfirmInput{
		SenderUserID:    userID,
		IntentID:        c.Param("id"),
		ConfirmPassword: req.ConfirmPassword,
	})
	if err != nil {
		writeWalletTransferError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"transfer": transfer})
}

func writeWalletTransferError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidAmount):
		c.JSON(http.StatusBadRequest, gin.H{"error": "amount must be a positive integer"})
	case errors.Is(err, service.ErrInvalidCurrency):
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported currency"})
	case errors.Is(err, service.ErrInvalidIdempotencyKey):
		c.JSON(http.StatusBadRequest, gin.H{"error": "a valid Idempotency-Key header is required"})
	case errors.Is(err, service.ErrTransferInvalidInput):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid transfer details"})
	case errors.Is(err, service.ErrTransferConfirmationFailed):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password confirmation failed"})
	case errors.Is(err, service.ErrTransferAmountLimitExceeded):
		c.JSON(http.StatusBadRequest, gin.H{"error": "maximum transfer amount is Rp5.000.000 per transaction"})
	case errors.Is(err, service.ErrTransferDailyLimitExceeded):
		c.JSON(http.StatusConflict, gin.H{"error": "daily transfer limit of Rp20.000.000 reached"})
	case errors.Is(err, service.ErrTransferRecipientNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "recipient account not found"})
	case errors.Is(err, service.ErrTransferToSelf):
		c.JSON(http.StatusBadRequest, gin.H{"error": "you cannot transfer to your own account"})
	case errors.Is(err, service.ErrTransferInsufficientFunds):
		c.JSON(http.StatusConflict, gin.H{"error": "insufficient available balance"})
	case errors.Is(err, service.ErrTransferBalanceOverflow):
		c.JSON(http.StatusConflict, gin.H{"error": "recipient balance limit reached"})
	case errors.Is(err, service.ErrTransferIdempotencyConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "Idempotency-Key was already used with different transfer details"})
	case errors.Is(err, service.ErrTransferIntentNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "transfer preview not found"})
	case errors.Is(err, service.ErrTransferIntentExpired):
		c.JSON(http.StatusGone, gin.H{"error": "transfer preview expired; prepare a new transfer"})
	case errors.Is(err, service.ErrWalletNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "wallet not found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}
