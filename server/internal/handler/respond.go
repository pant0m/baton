package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/httpresponse"
	"baton/server/internal/service"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	httpresponse.JSON(w, status, v)
}

func writeError(w http.ResponseWriter, status int, code string, message string) {
	httpresponse.Error(w, status, code, message, "")
}

func writeValidationError(w http.ResponseWriter, field, message string) {
	httpresponse.Error(w, http.StatusBadRequest, "validation", message, field)
}

func (h *Handler) readJSON(w http.ResponseWriter, r *http.Request, dst any, onInvalid func()) bool {
	return h.readJSONLimit(w, r, dst, 64<<10, onInvalid)
}

func (h *Handler) readJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64, onInvalid func()) bool {
	return h.decodeJSONLimit(w, r, dst, limit, func(error) { onInvalid() })
}

func (h *Handler) decodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64, onInvalid func(error)) bool {
	controller := http.NewResponseController(w)
	defer controller.SetReadDeadline(time.Time{})
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		rejectJSONBody(w, r, controller)
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "content type must be application/json")
		return false
	}
	_ = controller.SetReadDeadline(time.Now().Add(h.deps.JSONReadTimeout))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	err = decoder.Decode(dst)
	if err == nil {
		err = decoder.Decode(new(json.RawMessage))
		if err == io.EOF {
			return true
		}
	}
	rejectJSONBody(w, r, controller)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		writeValidationError(w, "", "request body read timed out")
	} else {
		onInvalid(err)
	}
	return false
}

func rejectJSONBody(w http.ResponseWriter, r *http.Request, controller *http.ResponseController) {
	w.Header().Set("Connection", "close")
	// Close under an expired deadline so net/http cannot drain unread bytes later.
	if controller.SetReadDeadline(time.Unix(1, 0)) == nil {
		_ = r.Body.Close()
	}
}

func (h *Handler) internalError(w http.ResponseWriter, action string, err error) {
	h.deps.Logger.Error(action, "error", err)
	writeError(w, http.StatusInternalServerError, "internal", "internal error")
}

func writeErrorWithDetails(w http.ResponseWriter, status int, code, message string, details any) {
	type detail struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details any    `json:"details,omitempty"`
	}
	writeJSON(w, status, struct {
		Error detail `json:"error"`
	}{detail{code, message, details}})
}

func writeCollaborationValidation(w http.ResponseWriter, field, message string) {
	httpresponse.Error(w, http.StatusBadRequest, "validation_error", message, field)
}

func writeCollaborationError(w http.ResponseWriter, err error) bool {
	var validation service.ErrValidation
	status := http.StatusConflict
	var code string
	switch {
	case errors.As(err, &validation):
		writeCollaborationValidation(w, validation.Field, validation.Message)
		return true
	case errors.Is(err, service.ErrBusyRunsRequireAction):
		code = "busy_runs_require_action"
	case errors.Is(err, service.ErrBusyRunStateChanged):
		code = "busy_run_state_changed"
	case errors.Is(err, service.ErrRunNotSteerable):
		code = "run_not_steerable"
	case errors.Is(err, service.ErrClientOpConflict):
		code = "client_op_conflict"
	case errors.Is(err, service.ErrSquadNameConflict):
		code = "squad_name_conflict"
	case errors.Is(err, service.ErrSquadAlreadyArchived):
		code = "squad_already_archived"
	case errors.Is(err, service.ErrAgentAlreadyArchived):
		code = "agent_already_archived"
	case errors.Is(err, service.ErrRunAlreadyFinished):
		code = "run_already_finished"
	case errors.Is(err, service.ErrChatArchived):
		code = "chat_archived"
	case errors.Is(err, service.ErrRunInputNotRecoverable):
		code = "run_input_not_recoverable"
	case errors.Is(err, service.ErrSquadNotFound), errors.Is(err, service.ErrChatNotFound), errors.Is(err, service.ErrRunInputNotFound), errors.Is(err, service.ErrRunNotFound), errors.Is(err, service.ErrIssueNotFound), errors.Is(err, service.ErrAgentNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, service.ErrRunForbidden):
		status, code = http.StatusForbidden, "forbidden"
	default:
		return false
	}
	switch code {
	case "busy_runs_require_action", "busy_run_state_changed", "run_not_steerable":
		recipients := []service.BusyRecipient{}
		var busy *service.BusyRunError
		if errors.As(err, &busy) && busy.BusyRecipients != nil {
			recipients = busy.BusyRecipients
		}
		writeErrorWithDetails(w, status, code, err.Error(), struct {
			BusyRecipients []service.BusyRecipient `json:"busy_recipients"`
		}{recipients})
	default:
		writeError(w, status, code, err.Error())
	}
	return true
}

func (h *Handler) collaborationError(w http.ResponseWriter, action string, err error) {
	if !writeCollaborationError(w, err) {
		h.internalError(w, action, err)
	}
}

func (h *Handler) readCollaborationJSON(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	return h.decodeJSONLimit(w, r, dst, limit, func(err error) {
		var malformed *json.UnmarshalTypeError
		field := ""
		if errors.As(err, &malformed) {
			field = malformed.Field
		}
		writeCollaborationValidation(w, field, "invalid JSON request")
	})
}

func readResourceID(w http.ResponseWriter, r *http.Request, key string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, key))
	if err != nil || id == uuid.Nil {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return uuid.Nil, false
	}
	return id, true
}

func readCollaborationQuery(w http.ResponseWriter, r *http.Request, allowed ...string) (url.Values, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeCollaborationValidation(w, "", "invalid query string")
		return nil, false
	}
	for key, entries := range values {
		if !slices.Contains(allowed, key) {
			writeCollaborationValidation(w, key, "unknown query parameter")
			return nil, false
		}
		if len(entries) != 1 || entries[0] == "" {
			writeCollaborationValidation(w, key, "expected one nonempty value")
			return nil, false
		}
	}
	return values, true
}

func readIncludeArchived(w http.ResponseWriter, values url.Values) (bool, bool) {
	switch values.Get("include_archived") {
	case "", "false":
		return false, true
	case "true":
		return true, true
	default:
		writeCollaborationValidation(w, "include_archived", "expected true or false")
		return false, false
	}
}
