package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/httpresponse"
	"baton/server/internal/service"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	httpresponse.JSON(w, status, v)
}

// truncatedHeader tells clients a capped list response omitted rows.
const truncatedHeader = "X-Baton-Truncated"

// writeTruncatedJSON writes a capped list response, flagging it with
// X-Baton-Truncated: true when the service dropped rows past its limit.
func writeTruncatedJSON(w http.ResponseWriter, status int, truncated bool, v any) {
	if truncated {
		w.Header().Set(truncatedHeader, "true")
	}
	writeJSON(w, status, v)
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
	if !unknownJSONFieldsAllowed(r) {
		decoder.DisallowUnknownFields()
	}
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

type allowUnknownJSONFieldsKey struct{}

// allowUnknownJSONFields marks the routes whose unknown JSON fields are
// ignored rather than rejected: the daemon protocol routes (/api/daemon/*)
// and the write routes the baton CLI calls (issue create, update and move,
// comment create, token renewal). The daemon and the CLI upgrade independently
// of the server, so a newer client may send fields this server does not know
// yet; an older server must keep serving it. Every other route decodes
// strictly, so a misspelled or stale browser field fails loudly instead of
// being dropped.
//
// Handlers that decode into map[string]json.RawMessage never see
// DisallowUnknownFields, so they must also call dropUnknownJSONFields with the
// fields they read.
func allowUnknownJSONFields(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), allowUnknownJSONFieldsKey{}, true)))
	})
}

func unknownJSONFieldsAllowed(r *http.Request) bool {
	allowed, _ := r.Context().Value(allowUnknownJSONFieldsKey{}).(bool)
	return allowed
}

// dropUnknownJSONFields deletes every field outside known when the route
// tolerates unknown fields, so a field-by-field decoder (and the run-token
// field allowlist) only sees the fields this server understands. On strict
// routes it leaves fields untouched so the decoder still rejects them.
func dropUnknownJSONFields(r *http.Request, fields map[string]json.RawMessage, known ...string) {
	if !unknownJSONFieldsAllowed(r) {
		return
	}
	for field := range fields {
		if !slices.Contains(known, field) {
			delete(fields, field)
		}
	}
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

// writeCollaborationError writes the response for the collaboration (chat,
// squad, comment routing, run input) service errors, falling back to the
// mappings every domain shares (writeCommonServiceError), and reports whether
// err was one of them.
func writeCollaborationError(w http.ResponseWriter, err error) bool {
	status := http.StatusConflict
	var code string
	switch {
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
		return writeCommonServiceError(w, err)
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

// readCollaborationJSON is readJSONLimit answering a malformed body with one
// fixed 400 "validation" message and, for a mistyped field, the field the
// decoder rejected, which readJSONLimit's callback cannot see.
func (h *Handler) readCollaborationJSON(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	return h.decodeJSONLimit(w, r, dst, limit, func(err error) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeValidationError(w, "", "request body exceeds "+strconv.FormatInt(tooLarge.Limit>>10, 10)+" KiB")
			return
		}
		var invalid service.ErrValidation
		if errors.As(err, &invalid) {
			writeValidationError(w, invalid.Field, invalid.Message)
			return
		}
		var malformed *json.UnmarshalTypeError
		field := ""
		if errors.As(err, &malformed) {
			field = malformed.Field
		}
		writeValidationError(w, field, "invalid JSON request")
	})
}

// Path IDs. Every UUID path parameter is read by one of these helpers. A
// uuid.Nil never names a row, so both reject it like a malformed ID.

// errResourceNotFound is the generic not-found message of readResourceID.
var errResourceNotFound = errors.New("not found")

// readResourceID reads the UUID path parameter key. An ID that is not a UUID
// names no resource, so it answers 404 not_found, the response an unknown ID
// gets.
func readResourceID(w http.ResponseWriter, r *http.Request, key string) (uuid.UUID, bool) {
	return readResourceIDWith(w, r, key, errResourceNotFound)
}

// readResourceIDWith is readResourceID answering with the message of the
// resource's not-found sentinel, so a malformed ID and an unknown ID get
// byte-identical responses.
func readResourceIDWith(w http.ResponseWriter, r *http.Request, key string, notFound error) (uuid.UUID, bool) {
	id, ok := parsePathID(r, key)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", notFound.Error())
	}
	return id, ok
}

// readValidatedID reads the UUID path parameter key of a route whose contract
// rejects a malformed ID as a 400 validation error on field key instead of a
// 404 (comments, access tokens, issue dependencies, runtime RPC).
func readValidatedID(w http.ResponseWriter, r *http.Request, key, message string) (uuid.UUID, bool) {
	id, ok := parsePathID(r, key)
	if !ok {
		writeValidationError(w, key, message)
	}
	return id, ok
}

// readRevisionNumber reads the {revision} path parameter of a history route,
// a positive revision number.
func readRevisionNumber(w http.ResponseWriter, r *http.Request) (int32, bool) {
	n, err := strconv.ParseInt(chi.URLParam(r, "revision"), 10, 32)
	if err != nil || n < 1 {
		writeValidationError(w, "revision", "expected a positive revision")
		return 0, false
	}
	return int32(n), true
}

func parsePathID(r *http.Request, key string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, key))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

func readCollaborationQuery(w http.ResponseWriter, r *http.Request, allowed ...string) (url.Values, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "", "invalid query string")
		return nil, false
	}
	for key, entries := range values {
		if !slices.Contains(allowed, key) {
			writeValidationError(w, key, "unknown query parameter")
			return nil, false
		}
		if len(entries) != 1 || entries[0] == "" {
			writeValidationError(w, key, "expected one nonempty value")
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
		writeValidationError(w, "include_archived", "expected true or false")
		return false, false
	}
}
