package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type chatResponse struct {
	db.Chat
	PendingDraftRecovery *service.ChatDraftRecovery `json:"pending_draft_recovery"`
}

func toChatResponse(row db.Chat) chatResponse {
	var draft *service.ChatDraftRecovery
	if len(row.PendingDraftRecovery) > 0 && json.Unmarshal(row.PendingDraftRecovery, &draft) == nil && draft != nil {
		draft.Body = service.NeutralDocMentions(draft.Body)
	}
	return chatResponse{row, draft}
}

type chatWithPendingWakeups struct {
	chatResponse
	PendingWakeups int64 `json:"pending_wakeups"`
}

type chatEnvelope struct {
	Chat chatResponse `json:"chat"`
}

type chatMessageResponse struct {
	db.ChatMessage
	Attachments []attachmentResponse `json:"attachments"`
	// Hide the client's idempotency key from the response.
	ClientOpID struct{} `json:"client_op_id,omitzero"`
}

func (h *Handler) chatRoutes(scoped chi.Router) {
	scoped.Get("/api/chats", h.listChats)
	scoped.Post("/api/chats", h.createChat)
	scoped.Get("/api/chats/summary", h.getChatSummary)
	scoped.Get("/api/chat/pinned-agents", h.listChatPinnedAgents)
	scoped.Post("/api/chat/pinned-agents", h.pinChatAgent)
	scoped.Delete("/api/chat/pinned-agents/{agent_id}", h.unpinChatAgent)
	scoped.Put("/api/chat/pinned-agents/order", h.reorderChatPinnedAgents)
	scoped.Get("/api/chats/{id}", h.getChat)
	scoped.Patch("/api/chats/{id}", h.updateChat)
	scoped.Delete("/api/chats/{id}", h.deleteChat)
	scoped.Post("/api/chats/{id}/messages", h.sendChatMessage)
	scoped.Post("/api/chats/{id}/synthesize-draft", h.synthesizeChatDraft)
	scoped.Post("/api/chats/{id}/publish-issue-bundle", h.publishChatIssueBundle)
	scoped.Post("/api/chats/{id}/messages/{message}/issue", h.createIssueFromMessage)
	scoped.Get("/api/chats/{id}/messages/{message}/issue", h.getChatIssueReceipt)
	scoped.Get("/api/chats/{id}/runs/{run_id}/events", h.listChatRunEvents)
	scoped.Post("/api/chats/{id}/runs/{run_id}/stop", h.stopChatRun)
	scoped.Post("/api/chats/{id}/draft-recovery/ack", h.ackChatDraftRecovery)
	scoped.Post("/api/chats/{id}/archive", h.setChatArchived(h.chats.Archive))
	scoped.Post("/api/chats/{id}/restore", h.setChatArchived(h.chats.Restore))
	scoped.Post("/api/chats/{id}/read", h.markChatRead)
	scoped.Put("/api/chats/{id}/pin", h.setChatPinned)
	scoped.Get("/api/chats/{id}/suggestions", h.getChatSuggestions)
	scoped.Post("/api/chats/{id}/suggestions/refresh", h.refreshChatSuggestions)
}

func (h *Handler) listChatMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrChatNotFound)
	if !ok {
		return
	}
	values, ok := readCollaborationQuery(w, r, "limit", "before_turn_seq")
	if !ok {
		return
	}
	var in service.ChatGetInput
	if raw := values.Get("limit"); raw != "" {
		limit, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			writeValidationError(w, "limit", "expected an integer from 1 to 200")
			return
		}
		in.Limit = int32(limit)
	}
	if raw := values.Get("before_turn_seq"); raw != "" {
		seq, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeValidationError(w, "before_turn_seq", "expected a positive turn sequence")
			return
		}
		in.BeforeTurnSeq = &seq
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	page, err := h.chats.ListMessages(r.Context(), ws.ID, member.UserID, id, in)
	if err != nil {
		if errors.Is(err, service.ErrRunForbidden) {
			writeError(w, http.StatusForbidden, "forbidden", err.Error())
			return
		}
		h.collaborationError(w, "list chat messages", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) getChatSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := readCollaborationQuery(w, r); !ok {
		return
	}
	ws, userID := chatScope(r)
	summary, err := h.chats.Summary(r.Context(), ws, userID)
	if err != nil {
		h.collaborationError(w, "get chat summary", err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (h *Handler) markChatRead(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var data struct {
		MessageID string `json:"message_id"`
	}
	if !h.readCollaborationJSON(w, r, &data, 1024) {
		return
	}
	messageID, err := uuid.Parse(data.MessageID)
	if err != nil || messageID == uuid.Nil {
		writeValidationError(w, "message_id", "expected a reply UUID")
		return
	}
	ws, userID := chatScope(r)
	if err := h.chats.MarkRead(r.Context(), ws, userID, id, messageID); err != nil {
		h.collaborationError(w, "mark chat read", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) setChatPinned(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var data struct {
		Pinned *bool `json:"pinned"`
	}
	if !h.readCollaborationJSON(w, r, &data, 1024) {
		return
	}
	if data.Pinned == nil {
		writeValidationError(w, "pinned", "expected a boolean")
		return
	}
	ws, userID := chatScope(r)
	if err := h.chats.SetPinned(r.Context(), ws, userID, id, *data.Pinned); err != nil {
		h.collaborationError(w, "set chat pin", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getChatSuggestions(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	if _, ok := readCollaborationQuery(w, r); !ok {
		return
	}
	ws, userID := chatScope(r)
	suggestions, err := h.chats.Suggestions(r.Context(), ws, userID, chatID)
	if err != nil {
		h.collaborationError(w, "get chat suggestions", err)
		return
	}
	writeJSON(w, http.StatusOK, suggestions)
}

func (h *Handler) refreshChatSuggestions(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		MessageID string `json:"message_id"`
	}
	if !h.readCollaborationJSON(w, r, &in, 4<<10) {
		return
	}
	messageID, err := uuid.Parse(in.MessageID)
	if err != nil || messageID == uuid.Nil {
		writeValidationError(w, "message_id", "expected an assistant message UUID")
		return
	}
	ws, userID := chatScope(r)
	batch, err := h.chats.RefreshSuggestions(r.Context(), ws, userID, chatID, messageID)
	switch {
	case errors.Is(err, service.ErrChatSuggestionsUnavailable):
		writeError(w, http.StatusConflict, "chat_suggestions_unavailable", err.Error())
	case errors.Is(err, service.ErrChatAssistFailed):
		writeError(w, http.StatusBadGateway, "chat_assist_failed", err.Error())
	case err != nil:
		h.collaborationError(w, "refresh chat suggestions", err)
	default:
		writeJSON(w, http.StatusOK, batch)
	}
}

func (h *Handler) getChatIssueReceipt(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	messageID, ok := readResourceID(w, r, "message")
	if !ok {
		return
	}
	ws, userID := chatScope(r)
	receipt, err := h.chats.IssueReceipt(r.Context(), ws, userID, chatID, messageID)
	if err != nil {
		h.collaborationError(w, "get chat issue receipt", err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

func (h *Handler) createIssueFromMessage(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	messageID, ok := readResourceID(w, r, "message")
	if !ok {
		return
	}
	in, ok := h.readIssueInput(w, r)
	if !ok {
		return
	}
	ws, userID := chatScope(r)
	in.ChatSource = &service.ChatIssueSource{ChatID: chatID, MessageID: messageID}
	if raw := r.URL.Query().Get("replace_deleted_issue_id"); raw != "" {
		previous, err := uuid.Parse(raw)
		if err != nil || previous == uuid.Nil {
			writeValidationError(w, "replace_deleted_issue_id", "expected a deleted issue UUID")
			return
		}
		in.ChatSource.ReplaceDeletedIssueID = &previous
	}
	issue, err := h.issues.Create(r.Context(), ws, service.Actor{Type: service.ActorMember, ID: userID}, in)
	if errors.Is(err, service.ErrChatIssueDeleted) {
		writeError(w, http.StatusGone, "chat_issue_deleted", err.Error())
		return
	}
	if errors.Is(err, service.ErrChatNotFound) {
		h.collaborationError(w, "publish chat issue", err)
		return
	}
	if err != nil {
		h.writeIssueError(w, "publish chat issue", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(issue))
}

func (h *Handler) synthesizeChatDraft(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var in service.SynthesizeChatDraftInput
	if r.ContentLength != 0 {
		if !h.readCollaborationJSON(w, r, &in, 64<<10) {
			return
		}
	}
	ws, userID := chatScope(r)
	draft, err := h.chats.SynthesizeDraft(r.Context(), ws, userID, chatID, in)
	if err != nil {
		h.collaborationError(w, "synthesize chat draft", err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

func (h *Handler) publishChatIssueBundle(w http.ResponseWriter, r *http.Request) {
	chatID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var in service.PublishIssueBundleInput
	if !h.readCollaborationJSON(w, r, &in, 2<<20) {
		return
	}
	ws, userID := chatScope(r)
	result, err := h.issues.PublishIssueBundle(r.Context(), ws, userID, chatID, in)
	if errors.Is(err, service.ErrChatNotFound) {
		h.collaborationError(w, "publish chat issue bundle", err)
		return
	}
	if err != nil {
		h.writeIssueError(w, "publish chat issue bundle", err)
		return
	}
	subtasks := make([]issueDetailResponse, 0, len(result.Subtasks))
	for _, sub := range result.Subtasks {
		subtasks = append(subtasks, toIssueDetailResponse(sub))
	}
	writeJSON(w, http.StatusCreated, struct {
		Parent              issueDetailResponse   `json:"parent"`
		Subtasks            []issueDetailResponse `json:"subtasks"`
		DependenciesCreated int                   `json:"dependencies_created"`
	}{
		Parent:              toIssueDetailResponse(result.Parent),
		Subtasks:            subtasks,
		DependenciesCreated: result.DependenciesCreated,
	})
}

func chatScope(r *http.Request) (workspaceID, userID uuid.UUID) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	user, _ := middleware.UserFrom(r.Context())
	return ws.ID, user.ID
}

func chatPageLimit(w http.ResponseWriter, values url.Values) (int32, bool) {
	if values.Get("limit") == "" {
		return 0, true
	}
	limit, err := strconv.ParseInt(values.Get("limit"), 10, 32)
	if err != nil || limit < 1 || limit > 200 {
		writeValidationError(w, "limit", "expected a limit from 1 to 200")
		return 0, false
	}
	return int32(limit), true
}

func (h *Handler) listChats(w http.ResponseWriter, r *http.Request) {
	values, ok := readCollaborationQuery(w, r, "include_archived", "limit", "cursor", "visibility")
	if !ok {
		return
	}
	includeArchived, ok := readIncludeArchived(w, values)
	if !ok {
		return
	}
	limit, ok := chatPageLimit(w, values)
	if !ok {
		return
	}
	ws, userID := chatScope(r)
	rows, next, err := h.chats.List(r.Context(), ws, userID, service.ChatListInput{
		IncludeArchived: includeArchived, Visibility: values.Get("visibility"), Limit: limit, Cursor: values.Get("cursor"),
	})
	if err != nil {
		h.collaborationError(w, "list chats", err)
		return
	}
	type listItem struct {
		chatWithPendingWakeups
		PinnedAt *time.Time `json:"pinned_at"`
		Running  bool       `json:"running"`
		Unread   bool       `json:"unread"`
	}
	chats := make([]listItem, 0, len(rows))
	for _, row := range rows {
		chats = append(chats, listItem{
			chatWithPendingWakeups: chatWithPendingWakeups{toChatResponse(row.Chat), row.PendingWakeups},
			PinnedAt:               pgconv.PtrTimestamptz(row.PinnedAt), Running: row.Running, Unread: row.Unread,
		})
	}
	writeJSON(w, http.StatusOK, struct {
		Chats      []listItem `json:"chats"`
		NextCursor *string    `json:"next_cursor"`
	}{chats, next})
}

func (h *Handler) createChat(w http.ResponseWriter, r *http.Request) {
	var data service.CreateChatInput
	if !h.readCollaborationJSON(w, r, &data, 64<<10) {
		return
	}
	ws, userID := chatScope(r)
	row, err := h.chats.Create(r.Context(), ws, userID, data)
	if err != nil {
		h.collaborationError(w, "create chat", err)
		return
	}
	writeJSON(w, http.StatusCreated, chatEnvelope{toChatResponse(row)})
}

func (h *Handler) getChat(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	values, ok := readCollaborationQuery(w, r, "limit", "before_turn_seq")
	if !ok {
		return
	}
	limit, ok := chatPageLimit(w, values)
	if !ok {
		return
	}
	in := service.ChatGetInput{Limit: limit}
	if raw := values.Get("before_turn_seq"); raw != "" {
		before, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 1 {
			writeValidationError(w, "before_turn_seq", "expected a positive turn sequence")
			return
		}
		in.BeforeTurnSeq = &before
	}
	ws, userID := chatScope(r)
	out, err := h.chats.Get(r.Context(), ws, userID, id, in)
	if err != nil {
		h.collaborationError(w, "get chat", err)
		return
	}
	activeRun := optionalRunResponse(out.ActiveRun)
	queuedRuns := toRunResponses(out.QueuedRuns)
	runs := out.QueuedRuns
	if out.ActiveRun != nil {
		runs = append(runs, *out.ActiveRun)
	}
	waits, ok := h.readRunWaits(w, r, ws, runs)
	if !ok {
		return
	}
	if activeRun != nil {
		activeRun.RunWait = waits[activeRun.ID]
	}
	for i := range queuedRuns {
		queuedRuns[i].RunWait = waits[queuedRuns[i].ID]
	}
	messages := make([]chatMessageResponse, 0, len(out.Messages))
	for _, row := range out.Messages {
		messages = append(messages, chatMessageResponse{ChatMessage: row, Attachments: toAttachmentResponses(out.MessageAttachments[row.ID])})
	}
	runSummaries := out.RunSummaries
	if runSummaries == nil {
		runSummaries = []service.ChatRunSummary{}
	}
	writeJSON(w, http.StatusOK, struct {
		Chat                 chatWithPendingWakeups     `json:"chat"`
		Messages             []chatMessageResponse      `json:"messages"`
		ActiveRun            *runResponse               `json:"active_run"`
		QueuedRuns           []runResponse              `json:"queued_runs"`
		RunSummaries         []service.ChatRunSummary   `json:"run_summaries"`
		PendingDraftRecovery *service.ChatDraftRecovery `json:"pending_draft_recovery"`
		DraftAttachments     []attachmentResponse       `json:"draft_attachments,omitempty"`
		UnreadMessageID      *uuid.UUID                 `json:"unread_message_id,omitempty"`
	}{chatWithPendingWakeups{toChatResponse(out.Chat), out.PendingWakeups}, messages, activeRun, queuedRuns, runSummaries, out.PendingDraftRecovery, toAttachmentResponses(out.DraftAttachments), out.UnreadMessageID})
}

func (h *Handler) updateChat(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var data service.UpdateChatInput
	if !h.readCollaborationJSON(w, r, &data, 64<<10) {
		return
	}
	ws, userID := chatScope(r)
	row, err := h.chats.Update(r.Context(), ws, userID, id, data)
	if err != nil {
		h.writeChatManagementError(w, "update chat", err)
		return
	}
	writeJSON(w, http.StatusOK, chatEnvelope{toChatResponse(row)})
}

func (h *Handler) deleteChat(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, userID := chatScope(r)
	if err := h.chats.Delete(r.Context(), ws, userID, id); err != nil {
		h.writeChatManagementError(w, "delete chat", err)
		return
	}
	h.attachments.Kick()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) sendChatMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var data struct {
		Body             string          `json:"body"`
		ClientOpID       *string         `json:"client_op_id"`
		BusyAction       *string         `json:"busy_action"`
		TargetRunID      *uuid.UUID      `json:"target_run_id"`
		SkillSlug        *string         `json:"skill_slug"`
		ContextProjectID *uuid.UUID      `json:"context_project_id"`
		AttachmentIDs    json.RawMessage `json:"attachment_ids"`
	}
	if !h.readCollaborationJSON(w, r, &data, 2<<20) {
		return
	}
	in := service.SendChatMessageInput{Body: data.Body, TargetRunID: data.TargetRunID, ContextProjectID: data.ContextProjectID}
	if data.AttachmentIDs != nil {
		in.AttachmentIDs, ok = readAttachmentIDs(w, "attachment_ids", data.AttachmentIDs)
		if !ok {
			return
		}
	}
	if data.SkillSlug != nil {
		in.SkillSlug = *data.SkillSlug
	}
	if data.ClientOpID != nil {
		if *data.ClientOpID == "" {
			writeValidationError(w, "client_op_id", "expected a nonempty string")
			return
		}
		in.ClientOpID = *data.ClientOpID
	}
	if data.BusyAction != nil {
		if *data.BusyAction == "" {
			writeValidationError(w, "busy_action", "expected steer or queue")
			return
		}
		in.BusyAction = *data.BusyAction
	}
	ws, userID := chatScope(r)
	out, err := h.chats.SendMessage(r.Context(), ws, userID, id, in)
	if err != nil {
		h.collaborationError(w, "send chat message", err)
		return
	}
	status := http.StatusCreated
	if out.Replayed {
		status = http.StatusOK
	}
	var input *runInputResponse
	if out.RunInput != nil {
		input = new(toRunInputResponse(*out.RunInput))
	}
	writeJSON(w, status, struct {
		Message  chatMessageResponse `json:"message"`
		Run      *runResponse        `json:"run"`
		RunInput *runInputResponse   `json:"run_input"`
	}{chatMessageResponse{ChatMessage: out.Message, Attachments: toAttachmentResponses(out.Attachments)}, optionalRunResponse(out.Run), input})
}

func (h *Handler) listChatRunEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	runID, ok := readResourceID(w, r, "run_id")
	if !ok {
		return
	}
	after, limit, ok := readRunEventQuery(w, r, writeValidationError)
	if !ok {
		return
	}
	ws, userID := chatScope(r)
	page, err := h.chats.ListRunEvents(r.Context(), ws, userID, id, runID, after, limit)
	if err != nil {
		h.collaborationError(w, "list chat run events", err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) stopChatRun(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	runID, ok := readResourceID(w, r, "run_id")
	if !ok {
		return
	}
	ws, userID := chatScope(r)
	var data struct {
		QueuedAction string `json:"queued_action"`
	}
	if r.ContentLength != 0 && !h.readCollaborationJSON(w, r, &data, 64<<10) {
		return
	}
	out, err := h.chats.StopRun(r.Context(), ws, userID, id, runID, service.StopChatRunOptions{QueuedAction: data.QueuedAction})
	if err != nil {
		h.collaborationError(w, "stop chat run", err)
		return
	}
	if data.QueuedAction == "delete" {
		h.attachments.Kick()
	}
	writeJSON(w, http.StatusOK, struct {
		Run                 runResponse          `json:"run"`
		RestoredDraft       *string              `json:"restored_draft"`
		RestoredAttachments []attachmentResponse `json:"restored_attachments,omitempty"`
	}{toRunResponse(out.Run), out.RestoredDraft, toAttachmentResponses(out.RestoredAttachments)})
}

func (h *Handler) ackChatDraftRecovery(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var data struct {
		RunID uuid.UUID `json:"run_id"`
	}
	if !h.readCollaborationJSON(w, r, &data, 64<<10) {
		return
	}
	if data.RunID == uuid.Nil {
		writeValidationError(w, "run_id", "expected a run ID")
		return
	}
	ws, userID := chatScope(r)
	if err := h.chats.AckDraftRecovery(r.Context(), ws, userID, id, data.RunID); err != nil {
		h.collaborationError(w, "acknowledge chat draft recovery", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) setChatArchived(change func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (db.Chat, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := readResourceID(w, r, "id")
		if !ok {
			return
		}
		ws, userID := chatScope(r)
		row, err := change(r.Context(), ws, userID, id)
		if err != nil {
			h.writeChatManagementError(w, "set chat archive status", err)
			return
		}
		writeJSON(w, http.StatusOK, chatEnvelope{toChatResponse(row)})
	}
}

func (h *Handler) writeChatManagementError(w http.ResponseWriter, action string, err error) {
	if errors.Is(err, service.ErrChatForbidden) {
		forbiddenError(service.ErrChatForbidden).write(w, err)
		return
	}
	if errors.Is(err, service.ErrProjectArchived) {
		conflictError(service.ErrProjectArchived, "project_archived").write(w, err)
		return
	}
	h.collaborationError(w, action, err)
}
