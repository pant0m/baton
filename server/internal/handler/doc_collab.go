package handler

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
)

func (h *Handler) docTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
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
	scope := head.Scope
	if epoch == uuid.Nil {
		s, err := h.docs.CollabSnapshot(r.Context(), ws.ID, id)
		if err != nil {
			h.writeDocError(w, "read collaboration epoch", err)
			return
		}
		epoch = s.Epoch
		sScope := s.Scope
		scope = &sScope
	}
	claims := map[string]any{"doc": id, "workspace": ws.ID, "type": "member", "id": user.ID, "name": user.Name, "avatar": user.Avatar, "epoch": epoch, "exp": exp}
	if scope != nil {
		claims["scope"] = scope
	}
	if sid, ok := middleware.SessionIDFrom(r.Context()); ok && sid != uuid.Nil {
		claims["sid"] = sid
	}
	h.writeCollabTicket(w, claims)
}

func (h *Handler) writeCollabTicket(w http.ResponseWriter, claims map[string]any) {
	payload, err := json.Marshal(claims)
	if err != nil {
		h.internalError(w, "encode ticket", err)
		return
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(h.deps.Config.CollabSecret))
	mac.Write([]byte(encoded))
	out := map[string]any{
		"enabled":    true,
		"ticket":     encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
		"expires_at": claims["exp"],
		"epoch":      claims["epoch"],
	}
	if scope, ok := claims["scope"]; ok && scope != nil {
		out["scope"] = scope
	}
	writeJSON(w, 200, out)
}

func (h *Handler) recoveredDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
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
	// Both the document's current readable scope and each recovery archive's
	// formation scope must authorize the viewer.
	viewer, err := h.docs.CollabViewer(r.Context(), ws.ID, user.ID)
	if err != nil {
		h.writeDocError(w, "authorize recovery", err)
		return
	}
	parseDraftContributors := func(raw []string) []uuid.UUID {
		if len(raw) == 0 {
			return nil
		}
		ids := make([]uuid.UUID, 0, len(raw))
		for _, item := range raw {
			if parsedID, parseErr := uuid.Parse(strings.TrimSpace(item)); parseErr == nil && parsedID != uuid.Nil {
				ids = append(ids, parsedID)
			}
		}
		return ids
	}
	if epoch == "" {
		type sidecarRecoveredDraftItem struct {
			ID           string                    `json:"id"`
			Epoch        string                    `json:"epoch"`
			UpdatedAt    string                    `json:"updated_at,omitempty"`
			Scope        *service.CollabDraftScope `json:"scope,omitempty"`
			Contributors []string                  `json:"contributors,omitempty"`
		}
		var items []sidecarRecoveredDraftItem
		if jsonErr := json.Unmarshal(body, &items); jsonErr != nil {
			http.Error(w, "recovery unavailable", 503)
			return
		}
		entries := make([]service.RecoveredDraftAuthEntry, len(items))
		for i := range items {
			entries[i] = service.RecoveredDraftAuthEntry{
				Scope:        items[i].Scope,
				Contributors: parseDraftContributors(items[i].Contributors),
			}
		}
		allowed, authErr := h.docs.AuthorizeRecoveredDraftEntries(viewer, ws.ID, id, entries)
		if authErr != nil {
			h.writeDocError(w, "authorize recovery", authErr)
			return
		}
		filtered := make([]sidecarRecoveredDraftItem, 0, len(items))
		for i, item := range items {
			if i < len(allowed) && allowed[i] {
				item.Scope = nil
				item.Contributors = nil
				filtered = append(filtered, item)
			}
		}
		encoded, marshalErr := json.Marshal(filtered)
		if marshalErr != nil {
			h.internalError(w, "encode recovered drafts", marshalErr)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(encoded)
		return
	}
	var draftScope *service.CollabDraftScope
	if rawScope := strings.TrimSpace(resp.Header.Get("X-Baton-Draft-Scope")); rawScope != "" {
		var parsed service.CollabDraftScope
		if jsonErr := json.Unmarshal([]byte(rawScope), &parsed); jsonErr != nil {
			writeError(w, http.StatusNotFound, "not_found", "not found")
			return
		}
		draftScope = &parsed
	}
	var draftContributors []uuid.UUID
	if rawContributors := strings.TrimSpace(resp.Header.Get("X-Baton-Draft-Contributors")); rawContributors != "" {
		var parsed []string
		if jsonErr := json.Unmarshal([]byte(rawContributors), &parsed); jsonErr != nil {
			writeError(w, http.StatusNotFound, "not_found", "not found")
			return
		}
		draftContributors = parseDraftContributors(parsed)
	}
	allowed, authErr := h.docs.AuthorizeRecoveredDraftEntries(viewer, ws.ID, id, []service.RecoveredDraftAuthEntry{{
		Scope:        draftScope,
		Contributors: draftContributors,
	}})
	if authErr != nil {
		h.writeDocError(w, "authorize recovery", authErr)
		return
	}
	if len(allowed) == 0 || !allowed[0] {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, service.NeutralDocMentions(string(body)))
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
	socket := newLiveSocket(client, target)
	h.liveSockets.Store(id, socket)
	defer h.liveSockets.Delete(id)

	done := make(chan struct{})
	go func() { defer close(done); h.relayFrames(socket, client, target); target.Close() }()
	h.relayFrames(socket, target, client)
	client.Close()
	<-done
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
		if !h.route(socket, dst, kind, data, timeout) {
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
	router.Post("/internal/issues/{id}/{action}", h.collabIssue)
	router.Post("/internal/commits/{id}", h.commitLiveWrite)
	router.Post("/internal/commits/{id}/settle", h.settleLiveWrite)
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
		if !ok || !found || t.kind() != collabKindDoc || t.Workspace != ws || t.Doc != id || t.ID != user || t.Exp <= h.deps.Now().Unix() || !h.collabSessionActive(ctx, t) {
			http.Error(w, "rejected", 403)
			return
		}
		if !entry.(*liveSocket).bind(t, action == "load") {
			http.Error(w, "rejected", 403)
			return
		}
	}
	if action == "load" || action == "check" {
		ctx, err = h.docs.CollabViewer(ctx, ws, user)
		if err != nil {
			h.writeDocError(w, "authorize collaboration", err)
			return
		}
	} else {
		ctx = service.WithCollabInternalUser(ctx, user)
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
			if !ok || t.kind() != collabKindDoc || t.Workspace != ws || t.Doc != id || t.Epoch != in.Epoch || proof.AcceptedAt <= 0 || proof.AcceptedAt/1000 >= t.Exp || !h.collabSessionActive(ctx, t) {
				http.Error(w, "invalid ticket", 403)
				return
			}
			if t.Scope != nil {
				in.ProofScopes = append(in.ProofScopes, *t.Scope)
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
	return h.collabKindControl(ctx, collabKindDoc, action, ws, id, epoch, actor)
}

func (h *Handler) collabKindControl(ctx context.Context, kind, action string, ws, id, epoch uuid.UUID, actor service.Actor) error {
	if !h.deps.Config.CollabEnabled() {
		return nil
	}
	query := url.Values{"workspace": {ws.String()}, "id": {id.String()}}
	if kind != collabKindDoc {
		query.Set("kind", kind)
	}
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

func (h *Handler) liveProjectWrite(ctx context.Context, ws, id uuid.UUID, actor service.Actor, requestedProject *uuid.UUID, write docWrite) (service.DocDetail, error) {
	if !h.deps.Config.CollabEnabled() {
		return write()
	}
	head, err := h.docs.CollabHead(ctx, ws, id)
	if err != nil {
		return service.DocDetail{}, err
	}
	sameProject := head.Scope != nil && ((head.Scope.ProjectID == nil && requestedProject == nil) ||
		(head.Scope.ProjectID != nil && requestedProject != nil && *head.Scope.ProjectID == *requestedProject))
	if sameProject {
		return h.dispatchLiveWrite(ctx, ws, id, head.Epoch, actor, write)
	}
	if head.Epoch != uuid.Nil {
		_ = h.collabControl(ctx, "flush", ws, id, head.Epoch, actor)
	}
	updated, err := write()
	if err != nil {
		return service.DocDetail{}, err
	}
	if head.Epoch != uuid.Nil {
		h.notifyCollabScope(ctx, ws, updated, head.Epoch)
	}
	return updated, nil
}

func (h *Handler) notifyCollabScope(ctx context.Context, ws uuid.UUID, doc service.DocDetail, epoch uuid.UUID) {
	if !h.deps.Config.CollabEnabled() || epoch == uuid.Nil {
		return
	}
	scope := service.CollabDraftScope{Visibility: doc.Visibility}
	if doc.CreatedByType == service.ActorMember && doc.CreatedByID != uuid.Nil {
		owner := doc.CreatedByID
		scope.OwnerUserID = &owner
	}
	if doc.ProjectID != nil && *doc.ProjectID != uuid.Nil {
		pid := *doc.ProjectID
		scope.ProjectID = &pid
	}
	h.notifyCollabScopeRaw(ctx, ws, doc.ID, epoch, doc.Revision, service.NeutralDocMentions(doc.Content), scope)
}

func (h *Handler) notifyCollabScopeRaw(ctx context.Context, ws, docID, epoch uuid.UUID, revision int32, content string, scope service.CollabDraftScope) {
	if !h.deps.Config.CollabEnabled() || epoch == uuid.Nil {
		return
	}
	payload, err := json.Marshal(struct {
		Revision int32                    `json:"revision"`
		Content  string                   `json:"content"`
		Scope    service.CollabDraftScope `json:"scope"`
	}{
		Revision: revision,
		Content:  content,
		Scope:    scope,
	})
	if err != nil {
		return
	}
	query := url.Values{
		"workspace": {ws.String()},
		"id":        {docID.String()},
		"epoch":     {epoch.String()},
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := h.collabRequest(reqCtx, "scope", query)
	if err != nil {
		return
	}
	req.Body = io.NopCloser(bytes.NewReader(payload))
	req.ContentLength = int64(len(payload))
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: refuseCollabRedirect}
	resp, _ := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
}

type docVisibilityWrite func(ctx context.Context, checkEpoch bool, expectedEpoch uuid.UUID) (service.DocDetail, bool, error)

// liveVisibilityWrite coordinates a visibility transition (and epoch rotation)
// atomically with the collaboration sidecar (`sealAndApply`) and verifies the
// collaborative epoch inside the PostgreSQL transaction so concurrent room
// initialization, loading, or callback timeouts cannot leak or drop edits.
func (h *Handler) liveVisibilityWrite(w http.ResponseWriter, r *http.Request, ws, id uuid.UUID, write docVisibilityWrite) (service.DocDetail, bool) {
	if !h.deps.Config.CollabEnabled() {
		updated, _, err := write(r.Context(), false, uuid.Nil)
		if err != nil {
			h.writeDocError(w, "set doc visibility", err)
			return service.DocDetail{}, false
		}
		return updated, true
	}
	head, err := h.docs.CollabHead(r.Context(), ws, id)
	if err != nil {
		h.writeDocError(w, "read collaborative document", err)
		return service.DocDetail{}, false
	}
	activeEpoch := head.Epoch
	if activeEpoch == uuid.Nil {
		updated, _, writeErr := write(r.Context(), true, uuid.Nil)
		if writeErr == nil {
			return updated, true
		}
		var mismatch *service.CollabEpochMismatchError
		if !errors.As(writeErr, &mismatch) || mismatch.CurrentEpoch == uuid.Nil {
			h.writeDocError(w, "set doc visibility", writeErr)
			return service.DocDetail{}, false
		}
		activeEpoch = mismatch.CurrentEpoch
	}

	key := uuid.New()
	var (
		resMu    sync.Mutex
		didRun   bool
		updated  service.DocDetail
		writeErr error
	)
	entry := &liveWriteEntry{
		run: func(commitCtx context.Context) (bool, error) {
			writeCtx, cancelWrite := context.WithCancel(r.Context())
			stopCancel := context.AfterFunc(commitCtx, cancelWrite)
			defer func() {
				stopCancel()
				cancelWrite()
			}()
			u, rotated, cErr := write(writeCtx, true, activeEpoch)
			resMu.Lock()
			didRun = true
			updated = u
			writeErr = cErr
			resMu.Unlock()
			return rotated, cErr
		},
	}
	h.liveWrites.Store(key, entry)
	defer h.liveWrites.Delete(key)
	defer entry.cancelOrWait()

	query := url.Values{
		"workspace": {ws.String()},
		"id":        {id.String()},
		"epoch":     {activeEpoch.String()},
		"strict":    {"1"},
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	req, err := h.collabRequest(ctx, "apply/"+key.String(), query)
	if err != nil {
		h.internalError(w, "build collaborative apply request", err)
		return service.DocDetail{}, false
	}
	client := http.Client{CheckRedirect: refuseCollabRedirect}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	entry.cancelOrWait()

	resMu.Lock()
	ran, finalDoc, finalErr := didRun, updated, writeErr
	resMu.Unlock()

	if !ran {
		writeError(w, http.StatusServiceUnavailable, "collab_flush_failed", "live document edits could not be saved before changing visibility; retry in a moment")
		return service.DocDetail{}, false
	}
	if finalErr != nil {
		var mismatch *service.CollabEpochMismatchError
		if errors.As(finalErr, &mismatch) || (err != nil && errors.Is(finalErr, context.Canceled)) {
			writeError(w, http.StatusServiceUnavailable, "collab_flush_failed", "live document edits could not be saved before changing visibility; retry in a moment")
			return service.DocDetail{}, false
		}
		h.writeDocError(w, "set doc visibility", finalErr)
		return service.DocDetail{}, false
	}
	return finalDoc, true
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
	case service.EventIssueDeleted, service.EventIssueUpdated:
		// A moved issue can leave a viewer's projects.
		issue, _ := event.Value.(uuid.UUID)
		if updated, ok := event.Value.(service.Issue); ok {
			issue = updated.ID
		}
		p.handler.checkLiveRooms(event.WorkspaceID, collabKindIssue, issue)
		p.Publisher.Publish(event)
		return
	case service.EventDocAccessChanged, service.EventProjectUpdated, service.EventProjectDeleted, service.EventMemberChanged:
	default:
		p.Publisher.Publish(event)
		return
	}
	kind := ""
	if doc != uuid.Nil {
		kind = collabKindDoc
	}
	p.handler.checkLiveRooms(event.WorkspaceID, kind, doc)
	p.Publisher.Publish(event)
}

// checkLiveRooms re-validates the open rooms of a workspace, or of one doc or
// issue when an id is given.
func (h *Handler) checkLiveRooms(ws uuid.UUID, kind string, id uuid.UUID) {
	h.liveSockets.Range(func(_, value any) bool {
		socket := value.(*liveSocket)
		for name, t := range socket.openRooms() {
			if t.Workspace != ws || id != uuid.Nil && (id != t.Doc || t.kind() != kind) {
				continue
			}
			h.checkLiveRoom(socket, name, t)
		}
		return true
	})
}

// collabSessionActive checks that a ticket minted for a browser session still
// maps to an active (non-revoked, unexpired) user_sessions row.
func (h *Handler) collabSessionActive(ctx context.Context, t liveTicket) bool {
	if t.SessionID == uuid.Nil || h.account == nil {
		return true
	}
	return h.account.IsSessionActive(ctx, t.ID, t.SessionID, h.deps.Now())
}

// closeLiveSocketsForUser closes open collab sockets belonging to userID.
// When sessionID is non-nil, only rooms bound to that session are closed;
// when keepSessionID is non-nil (for "revoke other sessions"), rooms bound
// to keepSessionID are spared.
func (h *Handler) closeLiveSocketsForUser(userID, sessionID uuid.UUID) {
	if userID == uuid.Nil {
		return
	}
	h.liveSockets.Range(func(_, value any) bool {
		socket := value.(*liveSocket)
		if sessionID == uuid.Nil {
			if socket.memberID() == userID {
				socket.close("session_revoked")
			}
			return true
		}
		for name, t := range socket.openRooms() {
			if t.ID == userID && t.SessionID == sessionID {
				socket.closeRoom(name, "session_revoked")
			}
		}
		return true
	})
}

func (h *Handler) closeOtherLiveSocketsForUser(userID, keepSessionID uuid.UUID) {
	if userID == uuid.Nil {
		return
	}
	h.liveSockets.Range(func(_, value any) bool {
		socket := value.(*liveSocket)
		for name, t := range socket.openRooms() {
			if t.ID == userID && (keepSessionID == uuid.Nil || t.SessionID != keepSessionID) {
				socket.closeRoom(name, "session_revoked")
			}
		}
		return true
	})
}

func (h *Handler) closeLiveSocketsForWorkspace(wsID, userID uuid.UUID) {
	h.liveSockets.Range(func(_, value any) bool {
		socket := value.(*liveSocket)
		for name, t := range socket.openRooms() {
			if t.Workspace == wsID && (userID == uuid.Nil || t.ID == userID) {
				socket.closeRoom(name, "rejected")
			}
		}
		return true
	})
}

// Check the same grant on each outbound frame and on post-commit ACL events.
func (h *Handler) checkLiveRoom(socket *liveSocket, name string, t *liveTicket) bool {
	if t == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4500*time.Millisecond)
	defer cancel()
	reason := "rejected"
	if !h.collabSessionActive(ctx, *t) {
		socket.closeRoom(name, "session_revoked")
		return false
	}
	viewer, err := h.docs.CollabViewer(ctx, t.Workspace, t.ID)
	if err == nil {
		head, e := h.collabHead(viewer, t.kind(), t.Workspace, t.Doc)
		if e == nil {
			switch {
			case head.Archived:
				reason = "archived"
			case head.Epoch != t.Epoch:
				reason = "stale_epoch"
			case t.Exp <= h.deps.Now().Unix():
				reason = "ticket_expired"
			default:
				if t.kind() == collabKindDoc && t.Scope != nil && head.Scope != nil && !service.SameCollabDraftScope(*t.Scope, *head.Scope) {
					targetScope := *head.Scope
					if socket.shouldNotifyScope(name, targetScope) {
						if snap, sErr := h.docs.CollabSnapshot(viewer, t.Workspace, t.Doc); sErr == nil && snap.Epoch == head.Epoch {
							go func(ws, docID, epoch uuid.UUID, rev int32, content string, scope service.CollabDraftScope) {
								bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
								defer cancel()
								h.notifyCollabScopeRaw(bgCtx, ws, docID, epoch, rev, content, scope)
							}(t.Workspace, t.Doc, head.Epoch, snap.Revision, snap.Content, snap.Scope)
						} else {
							socket.clearNotifiedScope(name, targetScope)
						}
					}
				}
				return true
			}
		}
	}
	socket.closeRoom(name, reason)
	return false
}

const (
	collabKindDoc   = "doc"
	collabKindIssue = "issue"
)

// Doc tickets carry no kind, as before issue descriptions joined.
type liveTicket struct {
	Workspace, Doc, Epoch, ID uuid.UUID
	SessionID                 uuid.UUID                 `json:"sid,omitempty"`
	Scope                     *service.CollabDraftScope `json:"scope,omitempty"`
	Type                      string
	Kind                      string
	Exp                       int64
}

func (t liveTicket) kind() string {
	if t.Kind == "" {
		return collabKindDoc
	}
	return t.Kind
}

// room is the Hocuspocus document name the ticket admits.
func (t liveTicket) room() string {
	if t.kind() == collabKindDoc {
		return t.Doc.String() + "/" + t.Epoch.String()
	}
	return t.kind() + "/" + t.Doc.String() + "/" + t.Epoch.String()
}

func (h *Handler) collabHead(ctx context.Context, kind string, ws, id uuid.UUID) (service.CollabHead, error) {
	if kind == collabKindIssue {
		_, head, err := h.issues.CollabHead(ctx, ws, id.String())
		return head, err
	}
	return h.docs.CollabHead(ctx, ws, id)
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
	return t, t.Type == "member" && (t.Kind == "" || t.Kind == collabKindIssue) && t.ID != uuid.Nil && t.Doc != uuid.Nil && t.Workspace != uuid.Nil && t.Epoch != uuid.Nil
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
	return dispatchLive(h, ctx, collabKindDoc, ws, id, epoch, actor, write)
}

type liveWriteEntry struct {
	run       func(context.Context) (rotated bool, err error)
	mu        sync.Mutex
	started   bool
	cancelled bool
	done      chan struct{}
}

func (e *liveWriteEntry) execute(ctx context.Context) (rotated bool, err error, claimed bool) {
	e.mu.Lock()
	if e.started || e.cancelled {
		e.mu.Unlock()
		return false, nil, false
	}
	e.started = true
	done := make(chan struct{})
	e.done = done
	e.mu.Unlock()
	defer close(done)
	rotated, err = e.run(ctx)
	return rotated, err, true
}

func (e *liveWriteEntry) cancelOrWait() {
	e.mu.Lock()
	if !e.started {
		e.cancelled = true
		e.mu.Unlock()
		return
	}
	done := e.done
	e.mu.Unlock()
	<-done
}

func dispatchLive[T any](h *Handler, ctx context.Context, kind string, ws, id, epoch uuid.UUID, actor service.Actor, write func() (T, error)) (T, error) {
	key := uuid.New()
	once := sync.OnceValues(write)
	entry := &liveWriteEntry{
		run: func(context.Context) (bool, error) {
			_, err := once()
			return false, err
		},
	}
	h.liveWrites.Store(key, entry)
	defer h.liveWrites.Delete(key)
	defer entry.cancelOrWait()
	if err := h.collabKindControl(ctx, kind, "apply/"+key.String(), ws, id, epoch, actor); err != nil {
		var zero T
		return zero, err
	}
	entry.cancelOrWait()
	// If the service committed and its response was lost, this returns the
	// original result. If it never called back, this performs the solo write.
	return once()
}

func (h *Handler) commitLiveWrite(w http.ResponseWriter, r *http.Request) {
	key, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	raw, ok := h.liveWrites.Load(key)
	if !ok {
		http.NotFound(w, r)
		return
	}
	rotated, err, claimed := raw.(*liveWriteEntry).execute(r.Context())
	if !claimed {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if rotated {
		w.Header().Set("X-Baton-Epoch-Rotated", "1")
	} else {
		w.Header().Set("X-Baton-Epoch-Rotated", "0")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) settleLiveWrite(w http.ResponseWriter, r *http.Request) {
	key, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	if raw, found := h.liveWrites.Load(key); found {
		raw.(*liveWriteEntry).cancelOrWait()
	}
	ws, err := uuid.Parse(r.URL.Query().Get("workspace"))
	if err != nil || ws == uuid.Nil {
		http.Error(w, "workspace required", http.StatusBadRequest)
		return
	}
	resourceID, err := uuid.Parse(r.URL.Query().Get("id"))
	if err != nil || resourceID == uuid.Nil {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}
	var currentEpoch uuid.UUID
	if r.URL.Query().Get("kind") == collabKindIssue {
		_, head, hErr := h.issues.CollabHead(r.Context(), ws, resourceID.String())
		if hErr != nil && !errors.Is(hErr, service.ErrIssueNotFound) {
			h.internalError(w, "settle issue collab epoch", hErr)
			return
		}
		currentEpoch = head.Epoch
	} else {
		currentEpoch, err = h.docs.CurrentCollabEpoch(r.Context(), ws, resourceID)
		if err != nil {
			h.internalError(w, "settle doc collab epoch", err)
			return
		}
	}
	epochStr := ""
	if currentEpoch != uuid.Nil {
		epochStr = currentEpoch.String()
	}
	writeJSON(w, http.StatusOK, map[string]string{"epoch": epochStr})
}
