package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"podlab/internal/middleware"
	"podlab/internal/service"
)

type aiCompletionRequest struct {
	ModelCode string `json:"model_code"`
	Prompt    string `json:"prompt"`
	MaxTokens int    `json:"max_tokens"`
}

type AIHandler struct {
	svc service.AIService
}

func NewAIHandler(svc service.AIService) *AIHandler {
	return &AIHandler{svc: svc}
}

func (h *AIHandler) ListModels(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"models": h.svc.ListModels()})
}

func (h *AIHandler) Complete(c *gin.Context) {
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

	var req aiCompletionRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	usage, err := h.svc.Complete(c.Request.Context(), service.AICompletionInput{
		UserID: userID, ModelCode: req.ModelCode, Prompt: req.Prompt,
		MaxTokens: req.MaxTokens, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrAIInvalidInput), errors.Is(err, service.ErrAIInvalidIdempotencyKey):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid AI request"})
		case errors.Is(err, service.ErrAIModelNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "AI model not found"})
		case errors.Is(err, service.ErrAIIdempotencyConflict):
			c.JSON(http.StatusConflict, gin.H{"error": "idempotency key was already used with a different request"})
		case errors.Is(err, service.ErrAIReservationRetryExhausted):
			c.JSON(http.StatusConflict, gin.H{"error": "AI request is being settled; retry with the same idempotency key"})
		case errors.Is(err, service.ErrAIInsufficientFunds):
			c.JSON(http.StatusPaymentRequired, gin.H{"error": "insufficient wallet balance"})
		case errors.Is(err, service.ErrAIProviderFailed):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mock AI provider unavailable"})
		case errors.Is(err, service.ErrAIReservationCleanupFailed):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI request failed; retry with the same idempotency key to finish wallet settlement"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"usage": usage})
}

func (h *AIHandler) ListUsage(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	usages, err := h.svc.ListUsage(c.Request.Context(), userID, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"usages": usages})
}
