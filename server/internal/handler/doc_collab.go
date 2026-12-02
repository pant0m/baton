package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/sync/semaphore"
)

func (h *Handler) docTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrDocNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	head, err := h.docs.CollabHead(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "read document for ticket", err)
		return
	}
	user, ok := middleware.UserFrom(r.Context())
	if head.Archived || !ok || !h.deps.Config.CollabEnabled() || head.ContentBytes > 2<<20 {
		writeJSON(w, 200, map[string]bool{"enabled": false})
		return
	}
	epoch := head.Epoch
	if epoch == uuid.Nil {
		s, err := h.docs.CollabSnapshot(r.Context(), ws.ID, id)
		if err != nil {
			h.writeDocError(w, "read collaboration epoch", err)
			return
		}
		epoch = s.Epoch
	}
	exp := h.deps.Now().Add(5 * time.Minute).Unix()
	payload, err := json.Marshal(map[string]any{"doc": id, "workspace": ws.ID, "type": "member", "id": user.ID, "name": user.Name, "avatar": user.Avatar, "epoch": epoch, "exp": exp})
	if err != nil {
		h.internalError(w, "encode ticket", err)
		return
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(h.deps.Config.CollabSecret))
	mac.Write([]byte(encoded))
	writeJSON(w, 200, map[string]any{"enabled": true, "ticket": encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), "expires_at": exp, "epoch": epoch})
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
			if secret := h.deps.Config.CollabSecret; len(secret) < config.MinCollabSecretBytes || !hmac.Equal([]byte(r.Header.Get("X-Collab-Secret")), []byte(secret)) {
				http.Error(w, "rejected", 403)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	router.Post("/internal/docs/{id}/{action}", h.collabDocument)
	router.Post("/internal/commits/{id}", h.commitLiveWrite)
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
	if err != nil || user == uuid.Nil {
		http.Error(w, "member required", 400)
		return
	}
	ctx, err := h.docs.CollabViewer(r.Context(), ws, user)
	if err != nil {
		h.writeDocError(w, "authorize collaboration", err)
		return
	}
	switch chi.URLParam(r, "action") {
	case "hold":
		// Node holds one shared lease per dirty batch until its checkpoint is saved.
		lock := h.admissionLock(ws)
		if err := lock.Acquire(r.Context(), 1); err != nil {
			return
		}
		defer lock.Release(1)
		w.WriteHeader(http.StatusOK)
		if http.NewResponseController(w).Flush() == nil {
			<-r.Context().Done()
		}
	case "load":
		s, err := h.docs.CollabSnapshot(ctx, ws, id)
		if err != nil {
			h.writeDocError(w, "load collaborative document", err)
			return
		}
		writeJSON(w, 200, s)
	case "check":
		head, err := h.docs.CollabHead(ctx, ws, id)
		if err != nil {
			h.writeDocError(w, "check collaborative document", err)
			return
		}
		if head.Archived {
			h.writeDocError(w, "check live archive", service.ErrDocNotFound)
			return
		}
		writeJSON(w, 200, head)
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

func (h *Handler) collabRequest(ctx context.Context, action string, query url.Values) (*http.Request, error) {
	u, err := url.Parse(h.deps.Config.CollabURL)
	if err != nil {
		return nil, err
	}
	u.Path = "/internal/" + action
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), nil)
	if err == nil {
		req.Header.Set("X-Collab-Secret", h.deps.Config.CollabSecret)
	}
	return req, err
}
func refuseCollabRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Only the control calls may be repeated. The document mutation executes once
// in Go even when the sidecar times out after processing a request.
func (h *Handler) collabControl(ctx context.Context, action string, ws, id, epoch uuid.UUID, actor service.Actor) error {
	if !h.deps.Config.CollabEnabled() {
		return nil
	}
	query := url.Values{"workspace": {ws.String()}, "id": {id.String()}}
	if action == "recheck" && id != uuid.Nil {
		query.Set("doc", id.String())
	}
	if epoch != uuid.Nil {
		query.Set("epoch", epoch.String())
	}
	if viewer, ok := service.ViewerFromContext(ctx); ok && viewer.UserID != uuid.Nil {
		query.Set("viewer", viewer.UserID.String())
	} else if run, ok := service.RunPrincipalFrom(ctx); ok && run.TriggerUserID != uuid.Nil {
		query.Set("viewer", run.TriggerUserID.String())
	} else if member, e := service.ActorFromContext(ctx); e == nil && member.Type == service.ActorMember && member.ID != uuid.Nil {
		query.Set("viewer", member.ID.String())
	}
	if actor.Type == service.ActorAgent {
		if agent, e := h.agents.Get(ctx, ws, actor.ID); e == nil {
			query.Set("agent", actor.ID.String())
			query.Set("name", agent.Name)
			query.Set("avatar", agent.Avatar)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := h.collabRequest(ctx, action, query)
	if err != nil {
		return err
	}
	client := http.Client{CheckRedirect: refuseCollabRedirect}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == 204 {
		return nil
	}
	// A configuration mismatch must leave solo editing available.
	if resp.StatusCode == 403 || resp.Header.Get("X-Baton-Collab") != "1" {
		return nil
	}
	return fmt.Errorf("collaboration control %s refused (%d)", action, resp.StatusCode)
}

func (h *Handler) flushVisible(w http.ResponseWriter, r *http.Request, ws, id uuid.UUID, actor service.Actor) bool {
	if !h.deps.Config.CollabEnabled() {
		return true
	}
	head, err := h.docs.CollabHead(r.Context(), ws, id)
	if err != nil {
		h.writeDocError(w, "read collaborative document", err)
		return false
	}
	if err := h.collabControl(r.Context(), "flush", ws, id, head.Epoch, actor); err != nil {
		h.writeDocError(w, "flush collaborative document", err)
		return false
	}
	return true
}

type collabAccessPublisher struct {
	service.Publisher
	handler *Handler
}

func (p collabAccessPublisher) Publish(event service.Event) {
	var doc uuid.UUID
	switch event.Type {
	case service.EventDocChanged, service.EventDocDeleted:
		doc, _ = event.Value.(uuid.UUID)
	case service.EventDocAccessChanged, service.EventProjectUpdated, service.EventProjectDeleted, service.EventMemberChanged:
	default:
		p.Publisher.Publish(event)
		return
	}
	if err := p.handler.collabControl(context.Background(), "recheck", event.WorkspaceID, doc, uuid.Nil, service.Actor{}); err != nil {
		p.handler.deps.Logger.Warn("recheck document access", "error", err)
	}
	p.Publisher.Publish(event)
}

const allAdmissions = 1 << 60

func (h *Handler) admissionLock(ws uuid.UUID) *semaphore.Weighted {
	lock, _ := h.liveAdmissions.LoadOrStore(ws, semaphore.NewWeighted(allAdmissions))
	return lock.(*semaphore.Weighted)
}

// Keep the sidecar barrier until the access-changing transaction and its
// post-commit notification finish. A disconnected sidecar checks Go itself
// before admitting or delivering data.
func (h *Handler) drainLive(w http.ResponseWriter, r *http.Request, ws uuid.UUID) func() {
	ctx := r.Context()
	noop := func() {}
	if !h.deps.Config.CollabEnabled() {
		return noop
	}
	ctx, cancel := context.WithCancel(ctx)
	req, err := h.collabRequest(ctx, "drain", url.Values{"workspace": {ws.String()}})
	if err != nil {
		cancel()
		return noop
	}
	timer := time.AfterFunc(5*time.Second, cancel)
	client := http.Client{CheckRedirect: refuseCollabRedirect}
	resp, err := client.Do(req)
	timer.Stop()
	if err == nil && resp.StatusCode == 200 && resp.Header.Get("X-Baton-Collab") == "1" {
		return func() { cancel(); resp.Body.Close() }
	}
	cancel()
	if resp != nil {
		resp.Body.Close()
	}
	// The reverse link is still available to dirty editors. Wait for their
	// ordinary debounced saves and exclude new batches through the ACL change.
	lock := h.admissionLock(ws)
	wait, stop := context.WithTimeout(r.Context(), 35*time.Second)
	defer stop()
	if err := lock.Acquire(wait, allAdmissions); err != nil {
		http.Error(w, "pending live edits could not be saved", http.StatusServiceUnavailable)
		return nil
	}
	return func() { lock.Release(allAdmissions) }
}

type docWrite func() (service.DocDetail, error)

func (h *Handler) liveWrite(ctx context.Context, ws, id uuid.UUID, actor service.Actor, write docWrite) (service.DocDetail, error) {
	if !h.deps.Config.CollabEnabled() {
		return write()
	}
	head, err := h.docs.CollabHead(ctx, ws, id)
	if err != nil {
		return service.DocDetail{}, err
	}
	return h.dispatchLiveWrite(ctx, ws, id, head.Epoch, actor, write)
}

func (h *Handler) dispatchLiveWrite(ctx context.Context, ws, id, epoch uuid.UUID, actor service.Actor, write docWrite) (service.DocDetail, error) {
	key := uuid.New()
	once := docWrite(sync.OnceValues(write))
	h.liveWrites.Store(key, once)
	defer h.liveWrites.Delete(key)
	if err := h.collabControl(ctx, "apply/"+key.String(), ws, id, epoch, actor); err != nil {
		return service.DocDetail{}, err
	}
	// If the service committed and its response was lost, this returns the
	// original result. If it never called back, this performs the solo write.
	return once()
}

func (h *Handler) commitLiveWrite(w http.ResponseWriter, r *http.Request) {
	key, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	entry, ok := h.liveWrites.LoadAndDelete(key)
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, err := entry.(docWrite)()
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
