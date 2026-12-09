package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/eagle23/unifi-tunnel-4to6/internal/config"
	"github.com/eagle23/unifi-tunnel-4to6/internal/logging"
	"github.com/eagle23/unifi-tunnel-4to6/internal/tunnel"
)

const (
	defaultLogTailLines = 200
	maxLogTailLines     = 2000
	// maxConfigBodyBytes is far above any real config and keeps a client from filling the router's memory.
	maxConfigBodyBytes = 1 << 20
)

// Controller abstracts daemon control-plane operations for HTTP handlers.
type Controller interface {
	Status() (*tunnel.Status, error)
	Health() (*tunnel.Status, error)
	Up() error
	Down() error
	Restart() error
	GetConfigDocument() *config.Document
	UpdateConfigDocument(document *config.Document) error
}

// Handler holds the HTTP handler dependencies.
type Handler struct {
	controller Controller
}

// NewHandler creates a Handler with the given controller.
func NewHandler(controller Controller) *Handler {
	return &Handler{controller: controller}
}

func (h *Handler) HandleGetStatus(w http.ResponseWriter, r *http.Request) {
	status, err := h.controller.Status()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (h *Handler) HandleGetHealth(w http.ResponseWriter, r *http.Request) {
	status, err := h.controller.Health()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (h *Handler) handleTunnelCommand(w http.ResponseWriter, fn func() error) {
	if err := fn(); err != nil {
		writeControlError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) HandleTunnelUp(w http.ResponseWriter, r *http.Request) {
	h.handleTunnelCommand(w, h.controller.Up)
}

func (h *Handler) HandleTunnelDown(w http.ResponseWriter, r *http.Request) {
	h.handleTunnelCommand(w, h.controller.Down)
}

func (h *Handler) HandleTunnelRestart(w http.ResponseWriter, r *http.Request) {
	h.handleTunnelCommand(w, h.controller.Restart)
}

func (h *Handler) HandleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.controller.GetConfigDocument())
}

func (h *Handler) HandleGetLogs(w http.ResponseWriter, r *http.Request) {
	limit := defaultLogTailLines
	if raw := r.URL.Query().Get("tail"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			http.Error(w, "invalid tail parameter", http.StatusBadRequest)
			return
		}
		if parsed > maxLogTailLines {
			parsed = maxLogTailLines
		}
		limit = parsed
	}
	lines, err := logging.Tail(limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":  logging.Path(),
		"lines": lines,
	})
}

func (h *Handler) HandleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConfigBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "config body too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "read request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	document, err := config.ParseUpdateDocument(body, h.controller.GetConfigDocument())
	var validationErr *config.ValidationError
	if errors.As(err, &validationErr) {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := h.controller.UpdateConfigDocument(document); err != nil {
		writeControlError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func writeControlError(w http.ResponseWriter, err error) {
	var validationErr *config.ValidationError
	if errors.As(err, &validationErr) {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
