package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func (h *Handler) docTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrDocNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	d, err := h.docs.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "read document for ticket", err)
		return
	}
	user, ok := middleware.UserFrom(r.Context())
	if !ok || !h.deps.Config.CollabEnabled() || len(d.Content) > 2<<20 {
		writeJSON(w, 200, map[string]bool{"enabled": false})
		return
	}
	s, err := h.docs.CollabSnapshot(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "read collaboration epoch", err)
		return
	}
	exp := h.deps.Now().Add(5 * time.Minute).Unix()
	payload, err := json.Marshal(map[string]any{"doc": id, "workspace": ws.ID, "type": "member", "id": user.ID, "name": user.Name, "avatar": user.Avatar, "epoch": s.Epoch, "exp": exp})
	if err != nil {
		h.internalError(w, "encode ticket", err)
		return
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(h.deps.Config.CollabSecret))
	mac.Write([]byte(encoded))
	writeJSON(w, 200, map[string]any{"enabled": true, "ticket": encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), "expires_at": exp, "epoch": s.Epoch})
}

func (h *Handler) collabSocket(w http.ResponseWriter, r *http.Request) {
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "WebSocket required", 400)
		return
	}
	upstream, err := url.Parse(h.deps.Config.CollabURL)
	if err != nil {
		http.Error(w, "collaboration unavailable", 503)
		return
	}
	proxy := httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(upstream)
		p.Out.URL.Path = "/api/collab"
		p.Out.URL.RawPath = ""
		p.Out.URL.RawQuery = ""
		for key := range p.Out.Header {
			if !(strings.HasPrefix(strings.ToLower(key), "sec-websocket-") || strings.EqualFold(key, "Connection") || strings.EqualFold(key, "Upgrade")) {
				p.Out.Header.Del(key)
			}
		}
	}}
	proxy.ServeHTTP(w, r)
}

func (h *Handler) CollabInternal() http.Handler {
	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if secret := h.deps.Config.CollabSecret; secret == "" || !hmac.Equal([]byte(r.Header.Get("X-Collab-Secret")), []byte(secret)) {
				http.Error(w, "rejected", 403)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	router.Post("/internal/docs/{id}/{action}", h.collabDocument)
	return router
}

func (h *Handler) collabDocument(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrDocNotFound)
	if !ok {
		return
	}
	ws, err := uuid.Parse(r.Header.Get("X-Workspace-ID"))
	if err != nil {
		http.Error(w, "workspace required", 400)
		return
	}
	user, err := uuid.Parse(r.Header.Get("X-Member-ID"))
	if err != nil {
		http.Error(w, "member required", 400)
		return
	}
	ctx, err := h.docs.CollabViewer(r.Context(), ws, user)
	if err != nil {
		h.writeDocError(w, "authorize collaboration", err)
		return
	}
	switch chi.URLParam(r, "action") {
	case "load":
		s, err := h.docs.CollabSnapshot(ctx, ws, id)
		if err != nil {
			h.writeDocError(w, "load collaborative document", err)
			return
		}
		writeJSON(w, 200, s)
	case "check":
		if _, err := h.docs.Get(ctx, ws, id); err != nil {
			h.writeDocError(w, "check collaborative document", err)
			return
		}
		w.WriteHeader(204)
	case "save":
		var in service.LiveSave
		if !h.readCollaborationJSON(w, r, &in, 64<<20) {
			return
		}
		d, err := h.docs.SaveLive(ctx, ws, id, service.Actor{Type: service.ActorMember, ID: user}, in)
		if err != nil {
			h.writeDocError(w, "save collaborative document", err)
			return
		}
		writeJSON(w, 200, map[string]any{"revision": d.Revision})
	default:
		http.NotFound(w, r)
	}
}
