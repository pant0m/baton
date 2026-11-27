package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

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
