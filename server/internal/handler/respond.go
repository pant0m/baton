package handler

import (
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
