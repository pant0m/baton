package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) peerAskAndCheckpointRoutes(actor, scoped chi.Router) {
	actor.Get("/api/issues/{issue}/peer-asks", h.listIssuePeerAsks)
	actor.With(allowUnknownJSONFields).Post("/api/issues/{issue}/peer-asks", h.createIssuePeerAsk)
	actor.With(allowUnknownJSONFields).Post("/api/issues/{issue}/peer-asks/{ask_id}/reply", h.replyIssuePeerAsk)
	actor.With(allowUnknownJSONFields).Post("/api/issues/{issue}/checkpoints", h.createIssueCheckpoint)

	scoped.With(allowUnknownJSONFields).Post("/api/issues/{issue}/peer-asks/{ask_id}/cancel", h.cancelIssuePeerAsk)
}

func (h *Handler) writePeerAskError(w http.ResponseWriter, action string, err error) {
	if writeCollaborationError(w, err) {
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrPeerAskNotFound),
		notFoundError(service.ErrIssueNotFound),
		forbiddenError(service.ErrRunForbidden),
		conflictError(service.ErrPeerAskCycle, "conflict"),
		conflictError(service.ErrPeerAskDuplicatePending, "conflict"),
		conflictError(service.ErrPeerAskNotPending, "conflict"),
		conflictError(service.ErrAgentAlreadyArchived, "agent_already_archived"),
	)
}

func (h *Handler) listIssuePeerAsks(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.peerAsks.List(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writePeerAskError(w, "list issue peer asks", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		PeerAsks []service.PeerAsk `json:"peer_asks"`
	}{PeerAsks: rows})
}

func (h *Handler) createIssuePeerAsk(w http.ResponseWriter, r *http.Request) {
	var data struct {
		TargetAgentID uuid.UUID `json:"target_agent_id"`
		Body          string    `json:"body"`
		ClientOpID    *string   `json:"client_op_id"`
		TTLSeconds    *int      `json:"ttl_seconds"`
	}
	if !h.readCollaborationJSON(w, r, &data, 256<<10) {
		return
	}
	in := service.CreatePeerAskInput{
		TargetAgentID: data.TargetAgentID,
		Body:          data.Body,
		TTLSeconds:    data.TTLSeconds,
	}
	if data.ClientOpID != nil {
		if *data.ClientOpID == "" {
			writeValidationError(w, "client_op_id", "expected a nonempty string")
			return
		}
		in.ClientOpID = *data.ClientOpID
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.peerAsks.Ask(r.Context(), ws.ID, chi.URLParam(r, "issue"), in)
	if err != nil {
		h.writePeerAskError(w, "create issue peer ask", err)
		return
	}
	status := http.StatusCreated
	if out.Replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, struct {
		PeerAsk service.PeerAsk `json:"peer_ask"`
	}{PeerAsk: out.PeerAsk})
}

func (h *Handler) replyIssuePeerAsk(w http.ResponseWriter, r *http.Request) {
	askID, ok := readResourceIDWith(w, r, "ask_id", service.ErrPeerAskNotFound)
	if !ok {
		return
	}
	var in service.ReplyPeerAskInput
	if !h.readCollaborationJSON(w, r, &in, 256<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "reply issue peer ask", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.peerAsks.Reply(r.Context(), ws.ID, chi.URLParam(r, "issue"), askID, actor, in)
	if err != nil {
		h.writePeerAskError(w, "reply issue peer ask", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		PeerAsk service.PeerAsk `json:"peer_ask"`
	}{PeerAsk: row})
}

func (h *Handler) cancelIssuePeerAsk(w http.ResponseWriter, r *http.Request) {
	askID, ok := readResourceIDWith(w, r, "ask_id", service.ErrPeerAskNotFound)
	if !ok {
		return
	}
	if r.ContentLength != 0 && r.Body != nil && r.Body != http.NoBody {
		var body struct{}
		if !h.readCollaborationJSON(w, r, &body, 64<<10) {
			return
		}
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "cancel issue peer ask", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.peerAsks.Cancel(r.Context(), ws.ID, chi.URLParam(r, "issue"), askID, actor)
	if err != nil {
		h.writePeerAskError(w, "cancel issue peer ask", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		PeerAsk service.PeerAsk `json:"peer_ask"`
	}{PeerAsk: row})
}

func (h *Handler) createIssueCheckpoint(w http.ResponseWriter, r *http.Request) {
	var in service.CreateIssueCheckpointInput
	if !h.readCollaborationJSON(w, r, &in, 256<<10) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.issues.CreateCheckpoint(r.Context(), ws.ID, chi.URLParam(r, "issue"), in)
	if err != nil {
		h.writePeerAskError(w, "create issue checkpoint", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}
