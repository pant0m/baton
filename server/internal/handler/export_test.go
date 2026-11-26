package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func (h *Handler) RoutesWithPanicForTest() http.Handler {
	router := h.Routes().(chi.Router)
	router.Get("/panic", func(http.ResponseWriter, *http.Request) {
		panic("test panic")
	})
	return router
}
