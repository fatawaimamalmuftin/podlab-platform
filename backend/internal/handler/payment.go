package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"podlab/internal/middleware"
	"podlab/internal/service"
)

type createPaymentRequest struct {
	AmountMinor   int64  `json:"amount_minor" binding:"required"`
	Currency      string `json:"currency"`
	PaymentMethod string `json:"payment_method"`
}

type PaymentHandler struct {
	svc service.PaymentService
}

func NewPaymentHandler(svc service.PaymentService) *PaymentHandler {
	return &PaymentHandler{svc: svc}
}

func (h *PaymentHandler) Create(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if idempotencyKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key header is required"})
		return
	}
	if len(idempotencyKey) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key must be at most 128 characters"})
		return
	}

	var req createPaymentRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	payment, err := h.svc.CreatePayment(c.Request.Context(), service.CreatePaymentInput{
		UserID:         userID,
		AmountMinor:    req.AmountMinor,
		Currency:       req.Currency,
		PaymentMethod:  req.PaymentMethod,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrPaymentInvalidAmount):
			c.JSON(http.StatusBadRequest, gin.H{"error": "amount must be a positive integer"})
		case errors.Is(err, service.ErrPaymentInvalidCurrency):
			c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported currency"})
		case errors.Is(err, service.ErrPaymentInvalidPaymentMethod):
			c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported payment method"})
		case errors.Is(err, service.ErrPaymentInvalidIdempotencyKey):
			c.JSON(http.StatusBadRequest, gin.H{"error": "idempotency key is required and must be at most 128 characters"})
		case errors.Is(err, service.ErrPaymentIdempotencyConflict):
			c.JSON(http.StatusConflict, gin.H{"error": "idempotency key was already used with a different request"})
		case errors.Is(err, service.ErrPaymentNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "wallet not found"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{"payment": payment})
}

func (h *PaymentHandler) Get(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	paymentID := c.Param("id")
	if paymentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "payment ID is required"})
		return
	}

	payment, err := h.svc.GetPayment(c.Request.Context(), paymentID, userID)
	if err != nil {
		if errors.Is(err, service.ErrPaymentInvalidID) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "payment ID must be a valid UUID"})
			return
		}
		if errors.Is(err, service.ErrPaymentNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "payment not found"})
			return
		}
		if errors.Is(err, service.ErrPaymentOwnershipMismatch) {
			c.JSON(http.StatusNotFound, gin.H{"error": "payment not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"payment": payment})
}

func (h *PaymentHandler) CompleteMock(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	paymentID := c.Param("id")
	if paymentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "payment ID is required"})
		return
	}

	err := h.svc.CompleteMockPayment(c.Request.Context(), paymentID, userID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrPaymentInvalidID):
			c.JSON(http.StatusBadRequest, gin.H{"error": "payment ID must be a valid UUID"})
		case errors.Is(err, service.ErrPaymentProviderNotMock):
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		case errors.Is(err, service.ErrPaymentMockCompletionDisabled):
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		case errors.Is(err, service.ErrPaymentNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "payment not found"})
		case errors.Is(err, service.ErrPaymentOwnershipMismatch):
			c.JSON(http.StatusNotFound, gin.H{"error": "payment not found"})
		case errors.Is(err, service.ErrPaymentNotPending):
			c.JSON(http.StatusBadRequest, gin.H{"error": "payment is not in pending state"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "completed"})
}
