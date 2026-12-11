package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"podlab/internal/middleware"
	"podlab/internal/service"
)

const maxAPIRequestBytes = 16 * 1024

type createContainerRequest struct {
	TemplateCode string `json:"template_code"`
}

type ContainerHandler struct {
	svc service.ContainerService
}

func NewContainerHandler(svc service.ContainerService) *ContainerHandler {
	return &ContainerHandler{svc: svc}
}

func (h *ContainerHandler) ListTemplates(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"templates": h.svc.ListTemplates()})
}

func (h *ContainerHandler) Create(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key == "" || len(key) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key header is required and must be at most 128 characters"})
		return
	}
	var req createContainerRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	result, err := h.svc.CreateContainer(c.Request.Context(), userID, req.TemplateCode, key)
	if err != nil {
		writeContainerError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, result)
}

func (h *ContainerHandler) List(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	items, err := h.svc.ListContainers(c.Request.Context(), userID)
	if err != nil {
		writeContainerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"containers": items})
}

func (h *ContainerHandler) Get(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	item, err := h.svc.GetContainer(c.Request.Context(), c.Param("id"), userID)
	if err != nil {
		writeContainerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"container": item})
}

func (h *ContainerHandler) Start(c *gin.Context) {
	h.lifecycle(c, h.svc.StartContainer)
}

func (h *ContainerHandler) Stop(c *gin.Context) {
	h.lifecycle(c, h.svc.StopContainer)
}

func (h *ContainerHandler) Remove(c *gin.Context) {
	h.lifecycle(c, h.svc.RemoveContainer)
}

func (h *ContainerHandler) lifecycle(c *gin.Context, action func(context.Context, string, string, string) (*service.ContainerResultDTO, error)) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key == "" || len(key) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key header is required and must be at most 128 characters"})
		return
	}
	result, err := action(c.Request.Context(), c.Param("id"), userID, key)
	if err != nil {
		writeContainerError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, result)
}

func (h *ContainerHandler) Jobs(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	items, err := h.svc.ListContainerJobs(c.Request.Context(), c.Param("id"), userID)
	if err != nil {
		writeContainerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"jobs": items})
}

func decodeStrictJSON(c *gin.Context, destination any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAPIRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func writeContainerError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrContainerInvalidID):
		c.JSON(http.StatusBadRequest, gin.H{"error": "container ID must be a valid UUID"})
	case errors.Is(err, service.ErrContainerInvalidTemplate):
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown container template"})
	case errors.Is(err, service.ErrContainerInvalidIdempotencyKey):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency-Key header is required and must be at most 128 characters"})
	case errors.Is(err, service.ErrContainerIdempotencyConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "idempotency key was already used with a different request"})
	case errors.Is(err, service.ErrContainerInvalidState), errors.Is(err, service.ErrContainerOperationPending):
		c.JSON(http.StatusConflict, gin.H{"error": "container is not in a state that allows this action"})
	case errors.Is(err, service.ErrContainerNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "container not found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}
