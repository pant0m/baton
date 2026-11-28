package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func (h *Handler) ingestRunEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRunNotFound)
	if !ok {
		return
	}
	var in protocol.EventsBatchRequest
	if !h.decodeJSONLimit(w, r, &in, 1<<20, func(err error) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "event batch exceeds 1 MiB")
			return
		}
		writeValidationError(w, "", "invalid event batch")
	}) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.runs.IngestEvents(r.Context(), ws.ID, member.UserID, id, in)
	if err != nil {
		h.writeRunError(w, "ingest run events", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func daemonRunReport[Request any](h *Handler, action string,
	write func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, Request) error,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := readResourceIDWith(w, r, "id", service.ErrRunNotFound)
		if !ok {
			return
		}
		var in Request
		if !h.readRunJSON(w, r, &in) {
			return
		}
		ws, member, _ := middleware.WorkspaceFrom(r.Context())
		if err := write(r.Context(), ws.ID, member.UserID, id, in); err != nil {
			h.writeRunError(w, action, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) listRunEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRunNotFound)
	if !ok {
		return
	}
	after, limit, ok := readRunEventQuery(w, r, writeValidationError)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	page, err := h.runs.ListEvents(r.Context(), ws.ID, id, after, limit)
	if err != nil {
		h.writeRunError(w, "list run events", err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func readRunEventQuery(w http.ResponseWriter, r *http.Request, invalid func(http.ResponseWriter, string, string)) (int64, int32, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		invalid(w, "", "invalid query string")
		return 0, 0, false
	}
	var after int64
	limit := int32(200)
	for key, entries := range values {
		if len(entries) != 1 {
			invalid(w, key, "expected one value for "+key)
			return 0, 0, false
		}
		switch key {
		case "after_seq":
			after, err = strconv.ParseInt(entries[0], 10, 64)
		case "limit":
			var parsed int64
			parsed, err = strconv.ParseInt(entries[0], 10, 32)
			limit = int32(parsed)
		default:
			invalid(w, key, "unknown run event query parameter")
			return 0, 0, false
		}
		if err != nil {
			invalid(w, key, "expected an integer")
			return 0, 0, false
		}
	}
	return after, limit, true
}

func (h *Handler) listRunUsage(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrRunNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	usage, err := h.runs.ListUsage(r.Context(), ws.ID, id)
	if err != nil {
		h.writeRunError(w, "list run usage", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Usage []protocol.UsageSnapshot `json:"usage"`
	}{Usage: usage})
}
