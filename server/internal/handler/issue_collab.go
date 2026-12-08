package handler

import (
	"context"
	"net/http"
	"time"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// issueTicket admits a member to the live session of an issue description.
// Run tokens and solo deployments get a disabled answer and keep editing
// through the API.
func (h *Handler) issueTicket(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	id, head, err := h.issues.CollabHead(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueError(w, "read issue for ticket", err)
		return
	}
	user, ok := middleware.UserFrom(r.Context())
	// Guests edit through the API, where the server checks what they write.
	if _, run := service.RunPrincipalFrom(r.Context()); run || !ok || requestIsGuest(r) || !h.deps.Config.CollabEnabled() || head.ContentBytes > 2<<20 {
		writeJSON(w, 200, map[string]bool{"enabled": false})
		return
	}
	epoch := head.Epoch
	if epoch == uuid.Nil {
		s, err := h.issues.CollabSnapshot(r.Context(), ws.ID, id)
		if err != nil {
			h.writeIssueError(w, "read collaboration epoch", err)
			return
		}
		epoch = s.Epoch
	}
	claims := map[string]any{
		"kind": collabKindIssue, "doc": id, "workspace": ws.ID, "type": "member",
		"id": user.ID, "name": user.Name, "avatar": user.Avatar, "epoch": epoch,
		"exp": h.deps.Now().Add(5 * time.Minute).Unix(),
	}
	if sid, ok := middleware.SessionIDFrom(r.Context()); ok && sid != uuid.Nil {
		claims["sid"] = sid
	}
	h.writeCollabTicket(w, claims)
}

// collabIssue serves the sidecar's calls for issue description sessions.
func (h *Handler) collabIssue(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrIssueNotFound)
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
		if !ok || !found || t.kind() != collabKindIssue || t.Workspace != ws || t.Doc != id || t.ID != user || t.Exp <= h.deps.Now().Unix() || !h.collabSessionActive(ctx, t) {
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
			h.writeIssueError(w, "authorize collaboration", service.ErrIssueNotFound)
			return
		}
	}
	switch action {
	case "load", "recover":
		s, err := h.issues.CollabSnapshot(ctx, ws, id)
		if err != nil {
			h.writeIssueError(w, "load live issue", err)
			return
		}
		writeJSON(w, 200, s)
	case "check", "head":
		_, head, err := h.issues.CollabHead(ctx, ws, id.String())
		if err != nil {
			h.writeIssueError(w, "check live issue", err)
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
			if !ok || t.kind() != collabKindIssue || t.Workspace != ws || t.Doc != id || t.Epoch != in.Epoch || proof.AcceptedAt <= 0 || proof.AcceptedAt/1000 >= t.Exp || !h.collabSessionActive(ctx, t) {
				http.Error(w, "invalid ticket", 403)
				return
			}
			verified[t.ID] = true
		}
		for _, writer := range in.Contributors {
			if writer.Type != service.ActorMember || !verified[writer.ID] {
				http.Error(w, "missing ticket", 403)
				return
			}
		}
		issue, err := h.issues.SaveLiveDescription(ctx, ws, id, service.Actor{Type: service.ActorMember, ID: user}, in)
		if err != nil {
			h.writeIssueError(w, "save live issue", err)
			return
		}
		writeJSON(w, 200, map[string]any{"revision": issue.DescriptionRevision, "content": service.NeutralDocMentions(issue.Description)})
	default:
		http.NotFound(w, r)
	}
}

// liveIssueWrite routes an API description write through the live session
// when one exists, so editors see it merged instead of overwritten.
func (h *Handler) liveIssueWrite(ctx context.Context, ws uuid.UUID, ref string, write func() (service.Issue, error)) (service.Issue, error) {
	if !h.deps.Config.CollabEnabled() {
		return write()
	}
	actor, err := service.ActorFromContext(ctx)
	if err != nil {
		return write()
	}
	id, head, err := h.issues.CollabHead(ctx, ws, ref)
	if err != nil || head.Epoch == uuid.Nil {
		// The write reports the lookup error itself; no session was ever opened.
		return write()
	}
	return dispatchLive(h, ctx, collabKindIssue, ws, id, head.Epoch, actor, write)
}

// flushLiveIssue saves typing still pending in the live session, so readers
// such as agents see what the editors see.
func (h *Handler) flushLiveIssue(ctx context.Context, ws uuid.UUID, ref string) error {
	if !h.deps.Config.CollabEnabled() {
		return nil
	}
	id, head, err := h.issues.CollabHead(ctx, ws, ref)
	if err != nil || head.Epoch == uuid.Nil {
		return nil
	}
	actor, _ := service.ActorFromContext(ctx)
	return h.collabKindControl(ctx, collabKindIssue, "flush", ws, id, head.Epoch, actor)
}
