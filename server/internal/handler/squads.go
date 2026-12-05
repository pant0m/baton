package handler

import (
	"net/http"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type squadEnvelope struct {
	Squad service.SquadResponse `json:"squad"`
}

func (h *Handler) listSquads(w http.ResponseWriter, r *http.Request) {
	values, ok := readCollaborationQuery(w, r, "include_archived")
	if !ok {
		return
	}
	includeArchived, ok := readIncludeArchived(w, values)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.squads.List(r.Context(), ws.ID, includeArchived)
	if err != nil {
		h.collaborationError(w, "list squads", err)
		return
	}
	if rows == nil {
		rows = []service.SquadResponse{}
	}
	if requestIsGuest(r) {
		for i := range rows {
			rows[i] = guestSquad(rows[i])
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Squads []service.SquadResponse `json:"squads"`
	}{rows})
}

func (h *Handler) getSquad(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.squads.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.collaborationError(w, "get squad", err)
		return
	}
	if requestIsGuest(r) {
		row = guestSquad(row)
	}
	writeJSON(w, http.StatusOK, squadEnvelope{row})
}

func (h *Handler) getSquadBriefPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	members, err := h.squads.BriefPreview(r.Context(), ws.ID, id)
	if err != nil {
		h.collaborationError(w, "get squad brief preview", err)
		return
	}
	if members == nil {
		members = []service.SquadMemberBriefPreview{}
	}
	writeJSON(w, http.StatusOK, struct {
		Members []service.SquadMemberBriefPreview `json:"members"`
	}{Members: members})
}

func (h *Handler) getSquadActiveGraph(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	graph, err := h.squads.ActiveGraph(r.Context(), ws.ID, id)
	if err != nil {
		h.collaborationError(w, "get squad active graph", err)
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

func (h *Handler) createSquad(w http.ResponseWriter, r *http.Request) {
	var in service.SquadInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	actorUserID, _ := actorUserAndRole(r.Context(), member)
	row, err := h.squads.Create(r.Context(), ws.ID, actorUserID, in)
	if err != nil {
		h.collaborationError(w, "create squad", err)
		return
	}
	writeJSON(w, http.StatusCreated, squadEnvelope{row})
}

func (h *Handler) updateSquad(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var in *service.SquadInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	if in == nil {
		writeValidationError(w, "", "expected a JSON object")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.squads.Update(r.Context(), ws.ID, id, *in)
	if err != nil {
		h.collaborationError(w, "update squad", err)
		return
	}
	writeJSON(w, http.StatusOK, squadEnvelope{row})
}

func (h *Handler) archiveSquad(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.squads.Archive(r.Context(), ws.ID, id)
	if err != nil {
		h.collaborationError(w, "archive squad", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
