package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func requireRemoteLoginSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sid, ok := middleware.SessionIDFrom(r.Context()); !ok || sid == uuid.Nil {
			writeError(w, http.StatusForbidden, "forbidden", "authorizing a CLI login requires a signed-in session")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func readStrictJSONObject[T any](h *Handler, w http.ResponseWriter, r *http.Request, limit int64) (*T, bool) {
	var ptr *T
	if !h.readCollaborationJSON(w, r, &ptr, limit) {
		return nil, false
	}
	if ptr == nil {
		writeValidationError(w, "", "request body must be an object, got null")
		return nil, false
	}
	return ptr, true
}

func (h *Handler) readEmptyJSONObject(w http.ResponseWriter, r *http.Request) bool {
	var fields map[string]json.RawMessage
	if !h.readCollaborationJSON(w, r, &fields, 8<<10) {
		return false
	}
	if fields == nil {
		writeValidationError(w, "", "request body must be an object, got null")
		return false
	}
	if len(fields) > 0 {
		keys := slices.Sorted(maps.Keys(fields))
		name := sanitizeJSONFieldName(keys[0])
		writeValidationError(w, name, fmt.Sprintf("unknown JSON field %q", name))
		return false
	}
	return true
}

type createCLIRemoteLoginRequest struct {
	DeviceName string `json:"device_name"`
}

type exchangeCLIRemoteLoginRequest struct {
	Code       string `json:"code"`
	PollSecret string `json:"poll_secret"`
}

func (h *Handler) writeCLIRemoteLoginError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	var limited service.ErrRateLimited
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.As(err, &limited):
		seconds := max(int64(limited.RetryAfter/time.Second), 1)
		w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
		writeError(w, http.StatusTooManyRequests, "rate_limited", limited.Error())
	case errors.Is(err, service.ErrSessionNotFound):
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
	case errors.Is(err, service.ErrCLIRemoteLoginNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrCLIRemoteLoginCancelled):
		writeError(w, http.StatusGone, "remote_login_cancelled", err.Error())
	case errors.Is(err, service.ErrCLIRemoteLoginInactive):
		writeError(w, http.StatusGone, "remote_login_inactive", err.Error())
	default:
		h.internalError(w, action, err)
	}
}

func (h *Handler) createCLIRemoteLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	in, ok := readStrictJSONObject[createCLIRemoteLoginRequest](h, w, r, 8<<10)
	if !ok {
		return
	}
	created, err := h.account.CreateCLIRemoteLogin(r.Context(), in.DeviceName, clientIPFromRequest(r))
	if err != nil {
		h.writeCLIRemoteLoginError(w, "create CLI remote login", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) getCLIRemoteLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	user, _ := middleware.UserFrom(r.Context())
	sid, _ := middleware.SessionIDFrom(r.Context())
	view, err := h.account.GetCLIRemoteLogin(r.Context(), user.ID, sid, chi.URLParam(r, "code"))
	if err != nil {
		h.writeCLIRemoteLoginError(w, "get CLI remote login", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *Handler) approveCLIRemoteLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !h.readEmptyJSONObject(w, r) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	sid, _ := middleware.SessionIDFrom(r.Context())
	view, err := h.account.ApproveCLIRemoteLogin(r.Context(), user.ID, sid, chi.URLParam(r, "code"))
	if err != nil {
		h.writeCLIRemoteLoginError(w, "approve CLI remote login", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *Handler) cancelCLIRemoteLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !h.readEmptyJSONObject(w, r) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	sid, _ := middleware.SessionIDFrom(r.Context())
	view, err := h.account.CancelCLIRemoteLogin(r.Context(), user.ID, sid, chi.URLParam(r, "code"))
	if err != nil {
		h.writeCLIRemoteLoginError(w, "cancel CLI remote login", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *Handler) exchangeCLIRemoteLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	in, ok := readStrictJSONObject[exchangeCLIRemoteLoginRequest](h, w, r, 8<<10)
	if !ok {
		return
	}
	res, err := h.account.ExchangeCLIRemoteLogin(r.Context(), in.Code, in.PollSecret, clientIPFromRequest(r))
	if err != nil {
		h.writeCLIRemoteLoginError(w, "exchange CLI remote login", err)
		return
	}
	if res.Status == "pending" {
		writeJSON(w, http.StatusAccepted, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
