package handler

import (
	"errors"
	"net/http"

	"baton/server/internal/service"
)

// serviceError maps one service sentinel, matched with errors.Is, to its HTTP
// response.
type serviceError struct {
	target error
	status int
	code   string
	// message is the response message; empty means err.Error().
	message string
}

func (m serviceError) write(w http.ResponseWriter, err error) {
	message := m.message
	if message == "" {
		message = err.Error()
	}
	writeError(w, m.status, m.code, message)
}

// Shorthands for the common shapes of serviceError.
func notFoundError(target error) serviceError {
	return serviceError{target, http.StatusNotFound, "not_found", ""}
}

func forbiddenError(target error) serviceError {
	return serviceError{target, http.StatusForbidden, "forbidden", ""}
}

func conflictError(target error, code string) serviceError {
	return serviceError{target, http.StatusConflict, code, ""}
}

// writeServiceError answers err with the first matching domain mapping, then
// with the mappings every domain shares (writeCommonServiceError), and logs
// anything else under action as an internal error. Domain error writers list
// only the sentinels unique to them.
func (h *Handler) writeServiceError(w http.ResponseWriter, action string, err error, domain ...serviceError) {
	for _, m := range domain {
		if errors.Is(err, m.target) {
			m.write(w, err)
			return
		}
	}
	if !writeCommonServiceError(w, err) {
		h.internalError(w, action, err)
	}
}

// writeCommonServiceError writes the response for service errors that mean
// the same thing in every domain and reports whether err was one of them:
//
//   - service.ErrValidation: 400 "validation" with the offending field.
//   - service.ErrNotMember: 403 "forbidden".
//   - service.ErrRunTokenRevoked: 401 "unauthorized"; the run token of an
//     agent request was revoked mid-request.
//   - service.ErrGuestAgentForbidden, service.ErrGuestMentionForbidden: 403
//     with their own codes; a guest tried to involve agents.
func writeCommonServiceError(w http.ResponseWriter, err error) bool {
	var validation service.ErrValidation
	switch {
	case errors.Is(err, service.ErrDocHistoryPending):
		writeError(w, http.StatusServiceUnavailable, "doc_history_pending", service.ErrDocHistoryPending.Error())
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrNotMember):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, service.ErrRunTokenRevoked):
		writeError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
	case errors.Is(err, service.ErrGuestAgentForbidden):
		writeError(w, http.StatusForbidden, "guest_agent_forbidden", service.ErrGuestAgentForbidden.Error())
	case errors.Is(err, service.ErrGuestMentionForbidden):
		writeError(w, http.StatusForbidden, "guest_mention_forbidden", service.ErrGuestMentionForbidden.Error())
	default:
		return false
	}
	return true
}
