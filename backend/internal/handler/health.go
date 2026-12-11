package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"podlab/internal/service"
)

type Health struct {
	svc *service.Health
}

func NewHealthHandler(svc *service.Health) *Health {
	return &Health{svc: svc}
}

func (h *Health) Healthz(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *Health) Readyz(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	if err := h.svc.IsReady(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status": "not ready",
			"error":  "database unavailable",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ready"})
}
