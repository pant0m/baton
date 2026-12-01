package handler

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) searchWorkspace(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "", "invalid query string")
		return
	}
	for key, entries := range values {
		switch key {
		case "q", "category", "limit":
			if len(entries) > 1 {
				writeValidationError(w, key, "expected at most one value")
				return
			}
		default:
			writeValidationError(w, key, "unknown query parameter")
			return
		}
	}

	var limit int32
	if rawLimit := values.Get("limit"); rawLimit != "" {
		parsed, parseErr := strconv.ParseInt(rawLimit, 10, 32)
		if parseErr != nil || parsed < 1 || parsed > 100 {
			writeValidationError(w, "limit", "limit must be between 1 and 100")
			return
		}
		limit = int32(parsed)
	}

	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	var viewerUserID uuid.UUID
	if _, isRun := middleware.RunPrincipalFrom(r.Context()); !isRun {
		if user, ok := middleware.UserFrom(r.Context()); ok {
			viewerUserID = user.ID
		}
	}

	res, err := h.search.Search(r.Context(), ws.ID, viewerUserID, service.SearchInput{
		Query:    values.Get("q"),
		Category: values.Get("category"),
		Limit:    limit,
	})
	if err != nil {
		h.writeServiceError(w, "search workspace", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
