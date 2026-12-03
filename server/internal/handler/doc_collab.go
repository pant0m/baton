package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"baton/server/internal/config"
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
	exp := h.deps.Now().Add(5 * time.Minute).Unix()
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

func (h *Handler) recoveredDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrDocNotFound)
	if !ok {
		return
	}
	epoch := chi.URLParam(r, "epoch")
	if epoch != "" {
		key, ok := readResourceID(w, r, "epoch")
		if !ok {
			return
		}
		epoch = key.String()
	}
	user, ok := middleware.UserFrom(r.Context())
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if _, err := h.docs.CollabHead(r.Context(), ws.ID, id); err != nil {
		h.writeDocError(w, "read draft", err)
		return
	}
	if !h.deps.Config.CollabEnabled() {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	req, err := h.collabRequest(r.Context(), "draft", url.Values{"workspace": {ws.ID.String()}, "id": {id.String()}, "epoch": {epoch}})
	if err != nil {
		h.internalError(w, "request draft", err)
		return
	}
	client := http.Client{CheckRedirect: refuseCollabRedirect, Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "recovery unavailable", 503)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	if resp.StatusCode != 200 {
		http.Error(w, "draft unavailable", resp.StatusCode)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || len(body) > 2<<20 {
		http.Error(w, "recovery unavailable", 503)
		return
	}
	// The private request may overlap a membership or visibility change.
	viewer, err := h.docs.CollabViewer(r.Context(), ws.ID, user.ID)
	if err == nil {
		_, err = h.docs.CollabHead(viewer, ws.ID, id)
	}
	if err != nil {
		h.writeDocError(w, "authorize recovery", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if epoch == "" {
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, service.NeutralDocMentions(string(body)))
	}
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
	upstream.Scheme = map[string]string{"http": "ws", "https": "wss"}[upstream.Scheme]
	upstream.Path, upstream.RawPath, upstream.RawQuery = "/api/collab", "", ""
	id := uuid.NewString()
	target, _, err := websocket.DefaultDialer.DialContext(r.Context(), upstream.String(), http.Header{"X-Baton-Socket": {id}})
	if err != nil {
		http.Error(w, "collaboration unavailable", 503)
		return
	}
	defer target.Close()
	// The handshake carries no credentials. Authentication is the signed ticket in the first provider frame.
	upgrade := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	client, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	socket := &liveSocket{client: client, target: target}
	h.liveSockets.Store(id, socket)
	defer h.liveSockets.Delete(id)

	done := make(chan struct{})
	go func() { defer close(done); h.relayFrames(socket, client, target); target.Close() }()
	h.relayFrames(socket, target, client)
	client.Close()
	<-done
}

type liveSocket struct {
	client, target *websocket.Conn
	ticket         atomic.Pointer[liveTicket]
	closeOnce      sync.Once
}

func (s *liveSocket) close(reason string) {
	s.closeOnce.Do(func() {
		if reason != "" {
			s.client.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, reason), time.Now().Add(100*time.Millisecond))
		}
		s.client.Close()
		s.target.Close()
	})
}

func (h *Handler) writeTimeout() time.Duration {
	if h.collabWriteTimeout > 0 {
		return h.collabWriteTimeout
	}
	return 10 * time.Second
}

func (h *Handler) relayFrames(socket *liveSocket, src, dst *websocket.Conn) {
	limit := int64(8 << 20)
	if src == socket.target {
		limit = 16 << 20
	}
	timeout := h.writeTimeout()
	for {
		kind, reader, err := src.NextReader()
		var data []byte
		if err == nil {
			data, err = io.ReadAll(io.LimitReader(reader, limit+1))
			if int64(len(data)) > limit {
				src.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1009, "frame too large"), time.Now().Add(min(time.Second, timeout)))
				src.SetReadDeadline(time.Now().Add(min(time.Second, timeout)))
				src.NextReader()
				return
			}
		}
		if err != nil {
			if close, ok := err.(*websocket.CloseError); ok && close.Code != websocket.CloseAbnormalClosure {
				dst.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(close.Code, close.Text), time.Now().Add(min(time.Second, timeout)))
			}
			return
		}
		if dst == socket.client {
			if t := socket.ticket.Load(); t != nil && !h.checkLiveSocket(socket, t) {
				return
			}
		} else if t := socket.ticket.Load(); t != nil && t.Exp <= h.deps.Now().Unix() {
			socket.close("ticket_expired")
			return
		}
		if dst.SetWriteDeadline(time.Now().Add(timeout)) != nil || dst.WriteMessage(kind, data) != nil {
			socket.close("")
			return
		}
	}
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
	action := chi.URLParam(r, "action")
	ctx := r.Context()
	if socketID := r.Header.Get("X-Baton-Socket"); action == "load" || socketID != "" {
		t, ok := h.collabClaims(r.Header.Get("X-Baton-Ticket"))
		entry, found := h.liveSockets.Load(socketID)
		if !ok || !found || t.Workspace != ws || t.Doc != id || t.ID != user || t.Exp <= h.deps.Now().Unix() {
			http.Error(w, "rejected", 403)
			return
		}
		socket := entry.(*liveSocket)
		if prior := socket.ticket.Load(); prior != nil && (prior.Workspace != t.Workspace || prior.Doc != t.Doc || prior.ID != t.ID || prior.Epoch != t.Epoch) {
			http.Error(w, "rejected", 403)
			return
		}
		socket.ticket.Store(&t)
	}
	if action == "load" || action == "check" {
		ctx, err = h.docs.CollabViewer(ctx, ws, user)
		if err != nil {
			h.writeDocError(w, "authorize collaboration", err)
			return
		}
	}
	switch action {
	case "load", "recover":
		load := h.docs.CollabSnapshot
		if action == "recover" {
			load = h.docs.CollabRecoverSnapshot
		}
		s, err := load(ctx, ws, id)
		if err != nil {
			h.writeDocError(w, "load collaborative document", err)
			return
		}
		writeJSON(w, 200, s)
	case "check", "head":
		head, err := h.docs.CollabHead(ctx, ws, id)
		if err != nil {
			h.writeDocError(w, "check collaborative document", err)
			return
		}
		if action == "check" && head.Archived {
			h.writeDocError(w, "check live archive", service.ErrDocArchived)
			return
		}
		writeJSON(w, 200, head)
	case "save":
		var in service.LiveSave
		if !h.readCollaborationJSON(w, r, &in, 64<<20) {
			return
		}
		verified := map[uuid.UUID]bool{}
		for _, proof := range in.Proofs {
			t, ok := h.collabClaims(proof.Token)
			if !ok || t.Workspace != ws || t.Doc != id || t.Epoch != in.Epoch || proof.AcceptedAt <= 0 || proof.AcceptedAt/1000 >= t.Exp {
				http.Error(w, "invalid ticket", 403)
				return
			}
			verified[t.ID] = true
		}
		for _, writer := range in.Contributors {
			if writer.Type != "member" || !verified[writer.ID] {
				http.Error(w, "missing ticket", 403)
				return
			}
		}
		d, err := h.docs.SaveLive(ctx, ws, id, service.Actor{Type: service.ActorMember, ID: user}, in)
		if err != nil {
			h.writeDocError(w, "save collaborative document", err)
			return
		}
		writeJSON(w, 200, map[string]any{"revision": d.Revision, "content": d.Content})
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
	if epoch != uuid.Nil {
		query.Set("epoch", epoch.String())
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
	p.handler.liveSockets.Range(func(_, value any) bool {
		socket := value.(*liveSocket)
		t := socket.ticket.Load()
		if t == nil || t.Workspace != event.WorkspaceID || doc != uuid.Nil && doc != t.Doc {
			return true
		}
		p.handler.checkLiveSocket(socket, t)
		return true
	})
	p.Publisher.Publish(event)
}

// Check the same grant on each outbound frame and on post-commit ACL events.
func (h *Handler) checkLiveSocket(socket *liveSocket, t *liveTicket) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 4500*time.Millisecond)
	defer cancel()
	reason := "rejected"
	viewer, err := h.docs.CollabViewer(ctx, t.Workspace, t.ID)
	if err == nil {
		head, e := h.docs.CollabHead(viewer, t.Workspace, t.Doc)
		if e == nil {
			switch {
			case head.Archived:
				reason = "archived"
			case head.Epoch != t.Epoch:
				reason = "stale_epoch"
			case t.Exp <= h.deps.Now().Unix():
				reason = "ticket_expired"
			default:
				return true
			}
		}
	}
	socket.close(reason)
	return false
}

type liveTicket struct {
	Workspace, Doc, Epoch, ID uuid.UUID
	Type                      string
	Exp                       int64
}

func (h *Handler) collabClaims(token string) (t liveTicket, ok bool) {
	payload, sig, ok := strings.Cut(token, ".")
	if !ok {
		return t, false
	}
	mac := hmac.New(sha256.New, []byte(h.deps.Config.CollabSecret))
	mac.Write([]byte(payload))
	signature, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(mac.Sum(nil), signature) {
		return t, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || json.Unmarshal(raw, &t) != nil {
		return t, false
	}
	return t, t.Type == "member" && t.ID != uuid.Nil && t.Doc != uuid.Nil && t.Workspace != uuid.Nil && t.Epoch != uuid.Nil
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
