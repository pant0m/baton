package handler

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"baton/server/internal/httpresponse"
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

func readJSON(w http.ResponseWriter, r *http.Request, dst any, onInvalid func()) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "content type must be application/json")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if decoder.Decode(dst) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		onInvalid()
		return false
	}
	return true
}

func (h *Handler) internalError(w http.ResponseWriter, action string, err error) {
	h.deps.Logger.Error(action, "error", err)
	writeError(w, http.StatusInternalServerError, "internal", "internal error")
}
