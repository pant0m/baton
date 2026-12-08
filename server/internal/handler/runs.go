package handler

import (
	"context"
	"encoding/json"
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
	"baton/server/pkg/protocol"
)

type runSummaryResponse struct {
	service.RunWait
	ID          uuid.UUID  `json:"id"`
	WorkspaceID uuid.UUID  `json:"workspace_id"`
	Scope       string     `json:"scope"`
	IssueID     *uuid.UUID `json:"issue_id"`
	ChatID      *uuid.UUID `json:"chat_id"`
	SquadID     *uuid.UUID `json:"squad_id"`
	AgentID     uuid.UUID  `json:"agent_id"`
	RuntimeID   *uuid.UUID `json:"runtime_id"`
	TriggerKind string     `json:"trigger_kind"`
	Status      string     `json:"status"`
	Attempt     int32      `json:"attempt"`
	Steerable   bool       `json:"steerable"`
	RunMode     string     `json:"run_mode"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type runResponse struct {
	runSummaryResponse
	TriggeredByType         string     `json:"triggered_by_type"`
	TriggeredByID           uuid.UUID  `json:"triggered_by_id"`
	RetryOfRunID            *uuid.UUID `json:"retry_of_run_id"`
	FailureKind             string     `json:"failure_kind"`
	FailureMessage          string     `json:"failure_message"`
	BranchName              string     `json:"branch_name"`
	LeftoverRef             string     `json:"leftover_ref"`
	PRURL                   string     `json:"pr_url"`
	ClaimedAt               *time.Time `json:"claimed_at"`
	StartedAt               *time.Time `json:"started_at"`
	FinishedAt              *time.Time `json:"finished_at"`
	LastHeartbeatAt         *time.Time `json:"last_heartbeat_at"`
	FirstDeliveryAt         *time.Time `json:"first_delivery_at"`
	DeliveryTrackingEnabled bool       `json:"delivery_tracking_enabled"`
	RouteIndex              int32      `json:"route_index"`
	RoutedFromRunID         *uuid.UUID `json:"routed_from_run_id"`
	RouteReason             string     `json:"route_reason"`
	EffectiveModel          string     `json:"effective_model"`
	TriggerCommentID        *uuid.UUID `json:"trigger_comment_id,omitempty"`
	TriggerCommentExcerpt   string     `json:"trigger_comment_excerpt,omitempty"`
	CostUSD                 *float64   `json:"cost_usd,omitempty"`
	TotalTokens             *int64     `json:"total_tokens,omitempty"`
	IssueIdentifier         string     `json:"issue_identifier,omitempty"`
	IssueTitle              string     `json:"issue_title,omitempty"`
	SilentCheckinAt         *time.Time `json:"silent_checkin_at,omitempty"`
	SilentCheckinNote       string     `json:"silent_checkin_note,omitempty"`
	TranscriptPurgedAt      *time.Time `json:"transcript_purged_at"`
	TranscriptPurgedBy      *uuid.UUID `json:"transcript_purged_by"`
	Evidence                *string    `json:"evidence"`
	EvidenceChecks          int32      `json:"evidence_checks"`
}

func toRunSummaryResponse(row db.Run) runSummaryResponse {
	scope := "issue"
	if row.ChatID.Valid {
		scope = "chat"
	}
	return runSummaryResponse{
		ID: row.ID, WorkspaceID: row.WorkspaceID, Scope: scope, IssueID: pgconv.PtrUUID(row.IssueID),
		ChatID: pgconv.PtrUUID(row.ChatID), SquadID: pgconv.PtrUUID(row.SquadID), AgentID: row.AgentID,
		RuntimeID: pgconv.PtrUUID(row.RuntimeID), TriggerKind: row.TriggerKind, Status: row.Status,
		Attempt: row.Attempt, Steerable: row.Steerable, RunMode: row.RunMode, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func toRunResponse(row db.Run) runResponse {
	return runResponse{
		runSummaryResponse: toRunSummaryResponse(row),
		TriggeredByType:    row.TriggeredByType, TriggeredByID: row.TriggeredByID, RetryOfRunID: pgconv.PtrUUID(row.RetryOfRunID),
		FailureKind: row.FailureKind, FailureMessage: service.PublicRunFailureMessage(row.Status, row.FailureKind, row.FailureMessage),
		BranchName: row.BranchName, LeftoverRef: row.LeftoverRef, PRURL: row.PrUrl,
		ClaimedAt: pgconv.PtrTimestamptz(row.ClaimedAt), StartedAt: pgconv.PtrTimestamptz(row.StartedAt), FinishedAt: pgconv.PtrTimestamptz(row.FinishedAt),
		LastHeartbeatAt:         pgconv.PtrTimestamptz(row.LastHeartbeatAt),
		FirstDeliveryAt:         pgconv.PtrTimestamptz(row.FirstDeliveryAt),
		DeliveryTrackingEnabled: row.DeliveryTrackingEnabled,
		RouteIndex:              row.RouteIndex,
		RoutedFromRunID:         pgconv.PtrUUID(row.RoutedFromRunID),
		RouteReason:             row.RouteReason,
		EffectiveModel:          row.EffectiveModel,
		SilentCheckinAt:         pgconv.PtrTimestamptz(row.SilentCheckinAt),
		SilentCheckinNote:       row.SilentCheckinNote,
		TranscriptPurgedAt:      pgconv.PtrTimestamptz(row.TranscriptPurgedAt),
		TranscriptPurgedBy:      pgconv.PtrUUID(row.TranscriptPurgedBy),
		Evidence:                runEvidence(row.Evidence),
		EvidenceChecks:          row.EvidenceChecks,
	}
}

func runEvidence(level string) *string {
	if level == "" {
		return nil
	}
	return &level
}

// runVerificationResult is a verification result as the run page receives it.
type runVerificationResult struct {
	protocol.VerificationCheckResult
	// PassedAtBaseline marks an issue done check that already passed before the issue's work started, on this run or an earlier one.
	PassedAtBaseline bool `json:"passed_at_baseline"`
}

// runDetailResponse is the single-run view; list responses omit the receipt to stay small.
type runDetailResponse struct {
	runResponse
	ContextReceipt      *protocol.RunContextReceipt `json:"context_receipt"`
	VerificationResults []runVerificationResult     `json:"verification_results"`
}

// toRunDetailResponse builds the single-run view. baselinePassed names the issue done checks that passed before the work started.
func toRunDetailResponse(row db.Run, baselinePassed map[string]bool) runDetailResponse {
	verResults := decodeRunVerificationResults(row)
	receipt := decodeRunContextReceipt(row)
	if receipt != nil && len(receipt.Verification) == 0 && len(verResults) > 0 {
		receipt.Verification = verResults
	}
	results := make([]runVerificationResult, 0, len(verResults))
	for _, result := range verResults {
		results = append(results, runVerificationResult{
			VerificationCheckResult: result,
			PassedAtBaseline:        result.Source == protocol.VerificationSourceIssue && baselinePassed[result.Name],
		})
	}
	return runDetailResponse{
		runResponse:         toRunResponse(row),
		ContextReceipt:      receipt,
		VerificationResults: results,
	}
}

func decodeRunVerificationResults(row db.Run) []protocol.VerificationCheckResult {
	if len(row.VerificationResults) == 0 {
		return []protocol.VerificationCheckResult{}
	}
	var out []protocol.VerificationCheckResult
	if err := json.Unmarshal(row.VerificationResults, &out); err != nil || out == nil {
		return []protocol.VerificationCheckResult{}
	}
	return out
}

// decodeRunContextReceipt degrades a missing or unreadable receipt to null.
func decodeRunContextReceipt(row db.Run) *protocol.RunContextReceipt {
	if !row.IssueID.Valid || row.ChatID.Valid || len(row.ContextReceipt) == 0 {
		return nil
	}
	var receipt protocol.RunContextReceipt
	if err := json.Unmarshal(row.ContextReceipt, &receipt); err != nil {
		return nil
	}
	return &receipt
}

func toRunResponses(rows []db.Run) []runResponse {
	out := make([]runResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toRunResponse(row))
	}
	return out
}

func optionalRunResponse(row *db.Run) *runResponse {
	if row == nil {
		return nil
	}
	return new(toRunResponse(*row))
}

type runInputResponse struct {
	ID                  uuid.UUID  `json:"id"`
	WorkspaceID         uuid.UUID  `json:"workspace_id"`
	RunID               uuid.UUID  `json:"run_id"`
	Kind                string     `json:"kind"`
	SourceCommentID     *uuid.UUID `json:"source_comment_id"`
	SourceChatMessageID *uuid.UUID `json:"source_chat_message_id"`
	AuthorType          string     `json:"author_type"`
	AuthorID            uuid.UUID  `json:"author_id"`
	Body                string     `json:"body"`
	Status              string     `json:"status"`
	FailureReason       string     `json:"failure_reason"`
	FallbackRunID       *uuid.UUID `json:"fallback_run_id"`
	DeliveredAt         *time.Time `json:"delivered_at"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func toRunInputResponse(row db.RunInput) runInputResponse {
	return runInputResponse{
		ID: row.ID, WorkspaceID: row.WorkspaceID, RunID: row.RunID, Kind: row.Kind,
		SourceCommentID: pgconv.PtrUUID(row.SourceCommentID), SourceChatMessageID: pgconv.PtrUUID(row.SourceChatMessageID),
		AuthorType: row.AuthorType, AuthorID: row.AuthorID, Body: service.NeutralDocMentions(row.Body), Status: row.Status, FailureReason: row.FailureReason,
		FallbackRunID: pgconv.PtrUUID(row.FallbackRunID), DeliveredAt: pgconv.PtrTimestamptz(row.DeliveredAt),
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func toRunInputResponses(rows []db.RunInput) []runInputResponse {
	out := make([]runInputResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toRunInputResponse(row))
	}
	return out
}

func (h *Handler) runRoutes(scoped chi.Router) {
	scoped.Get("/api/runs/compare", h.compareRuns)
	scoped.Get("/api/runs/{id}/events", h.listRunEvents)
	scoped.Get("/api/runs/{id}/usage", h.listRunUsage)
	scoped.Get("/api/runs/{id}/export", h.exportRun)
	scoped.Get("/api/runs/{id}/inputs", h.listRunInputs)
	scoped.Post("/api/runs/{id}/inputs/{input_id}/fallback", h.fallbackRunInput)
	daemon := scoped.With(middleware.RequirePAT, allowUnknownJSONFields)
	daemon.Post("/api/daemon/runs/claim", h.claimRun)
	daemon.Post("/api/daemon/runs/{id}/skills/resolve", h.resolveRunSkills)
	daemon.Post("/api/daemon/runs/{id}/events", h.ingestRunEvents)
	daemon.Post("/api/daemon/runs/{id}/usage", daemonRunReport(h, "report run usage", h.runs.ReportUsage))
	daemon.Put("/api/daemon/runs/{id}/directory-wait", daemonRunReport(h, "report directory wait", h.runs.ReportDirectoryWait))
	daemon.Put("/api/daemon/runs/{id}/session", daemonRunReport(h, "update run session", h.runs.UpdateSession))
	daemon.Put("/api/daemon/runs/{id}/diff", daemonRunAction(h, "upload run diff", 1<<20, h.runs.UploadDiff))
	daemon.Post("/api/daemon/runs/{id}/start", daemonRunAction(h, "start run", 64<<10, h.startDaemonRun))
	daemon.Post("/api/daemon/runs/{id}/heartbeat", daemonRunAction(h, "heartbeat run", 64<<10, h.heartbeatDaemonRun))
	daemon.Post("/api/daemon/runs/{id}/inputs/{input_id}/ack", h.ackRunInput)
	daemon.Post("/api/daemon/runs/{id}/finish", daemonRunAction(h, "finish run", 512<<10, h.runs.FinishRun))
}

func (h *Handler) writeRunError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrRunNotFound),
		notFoundError(service.ErrIssueNotFound),
		notFoundError(service.ErrAgentNotFound),
		conflictError(service.ErrRunNotRetryable, "run_not_retryable"),
		conflictError(service.ErrIssueRunAlreadyActive, "issue_run_already_active"),
		conflictError(service.ErrRunAlreadyRetried, "run_already_retried"),
		conflictError(service.ErrAgentArchived, "agent_already_archived"),
		conflictError(service.ErrAgentUnbound, "agent_unbound"),
		serviceError{service.ErrRuntimeForbidden, http.StatusForbidden, "forbidden", "runtime does not belong to this user or run"},
		serviceError{service.ErrStaleGeneration, http.StatusConflict, "stale_generation", service.ErrStaleGeneration.Error()},
		serviceError{service.ErrRunNotStartable, http.StatusConflict, "run_not_startable", service.ErrRunNotStartable.Error()},
		serviceError{service.ErrRunNotActive, http.StatusConflict, "run_not_active", service.ErrRunNotActive.Error()},
		conflictError(service.ErrEventSequenceConflict, "event_sequence_conflict"),
		serviceError{service.ErrRunAlreadyFinished, http.StatusConflict, "run_already_finished", service.ErrRunAlreadyFinished.Error()},
		serviceError{service.ErrRunStillActive, http.StatusConflict, "run_active", service.ErrRunStillActive.Error()},
		serviceError{service.ErrRunSkillNotFound, http.StatusNotFound, "skill_not_found", service.ErrRunSkillNotFound.Error()},
		serviceError{service.ErrRunSkillHashMismatch, http.StatusConflict, "skill_hash_mismatch", service.ErrRunSkillHashMismatch.Error()},
	)
}

func (h *Handler) readRunJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return h.readJSON(w, r, dst, func() { writeValidationError(w, "", "invalid run request") })
}

func (h *Handler) claimRun(w http.ResponseWriter, r *http.Request) {
	var in protocol.ClaimRequest
	if !h.readRunJSON(w, r, &in) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	rawJSON, err := h.runs.ClaimJSON(r.Context(), ws.ID, member.UserID, in)
	if err != nil {
		h.writeRunError(w, "claim run", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if len(rawJSON) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(rawJSON)
}

func (h *Handler) resolveRunSkills(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var in protocol.ResolveRunSkillsRequest
	if !h.readJSONLimit(w, r, &in, 64<<10, func() { writeValidationError(w, "", "invalid run request") }) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.runs.ResolveRunSkills(r.Context(), ws.ID, member.UserID, id, in)
	if err != nil {
		h.writeRunError(w, "resolve run skills", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func daemonRunAction[Request, Response any](h *Handler, action string, limit int64,
	do func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, Request) (Response, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := readResourceID(w, r, "id")
		if !ok {
			return
		}
		var in Request
		if !h.readJSONLimit(w, r, &in, limit, func() { writeValidationError(w, "", "invalid run request") }) {
			return
		}
		ws, member, _ := middleware.WorkspaceFrom(r.Context())
		out, err := do(r.Context(), ws.ID, member.UserID, id, in)
		if err != nil {
			h.writeRunError(w, action, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (h *Handler) getRun(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	run, err := h.runs.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeRunError(w, "get run", err)
		return
	}
	waits, ok := h.readRunWaits(w, r, ws.ID, []db.Run{run})
	if !ok {
		return
	}
	baselinePassed, err := h.runs.BaselinePassedDoneChecks(r.Context(), run)
	if err != nil {
		h.internalError(w, "read baseline-passed done checks", err)
		return
	}
	out := toRunDetailResponse(run, baselinePassed)
	out.RunWait = waits[run.ID]
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) retryRun(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.writeRunError(w, "retry run", err)
		return
	}
	run, err := h.runs.RetryRun(r.Context(), ws.ID, actor, id)
	if err != nil {
		h.writeRunError(w, "retry run", err)
		return
	}
	waits, ok := h.readRunWaits(w, r, ws.ID, []db.Run{run})
	if !ok {
		return
	}
	out := toRunResponse(run)
	out.RunWait = waits[run.ID]
	writeJSON(w, http.StatusCreated, out)
}

func (h *Handler) exportRun(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	values, ok := readCollaborationQuery(w, r, "format", "language")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	exported, err := h.runs.ExportRun(r.Context(), ws.ID, id, values.Get("format"), values.Get("language"))
	if err != nil {
		h.writeRunError(w, "export run", err)
		return
	}
	w.Header().Set("Content-Type", exported.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if exported.Format == "html" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+exported.Filename+`"`)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(exported.Body)
}

func (h *Handler) purgeRunTranscript(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.runs.PurgeTranscript(r.Context(), ws.ID, member.UserID, id)
	if err != nil {
		h.writeRunError(w, "purge run transcript", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) cancelRun(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	run, err := h.runs.CancelRun(r.Context(), ws.ID, id)
	if err != nil {
		h.writeRunError(w, "cancel run", err)
		return
	}
	baselinePassed, err := h.runs.BaselinePassedDoneChecks(r.Context(), run)
	if err != nil {
		h.internalError(w, "read baseline-passed done checks", err)
		return
	}
	writeJSON(w, http.StatusOK, toRunDetailResponse(run, baselinePassed))
}

func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	in, ok := readRunList(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	runs, next, err := h.runs.List(r.Context(), ws.ID, in)
	if err != nil {
		h.writeRunError(w, "list runs", err)
		return
	}
	waits, ok := h.readRunWaits(w, r, ws.ID, runs)
	if !ok {
		return
	}
	responses := toRunResponses(runs)
	for i := range responses {
		responses[i].RunWait = waits[responses[i].ID]
	}
	if in.IssueRef != "" {
		details, err := h.runs.IssueRunDetailsWithOptions(r.Context(), ws.ID, runs, in.IncludeDescendants)
		if err != nil {
			h.writeRunError(w, "list issue run details", err)
			return
		}
		for i := range responses {
			detail := details[responses[i].ID]
			responses[i].TriggerCommentID = detail.TriggerCommentID
			responses[i].TriggerCommentExcerpt = detail.TriggerCommentExcerpt
			responses[i].CostUSD = detail.CostUSD
			if in.IncludeDescendants {
				responses[i].TotalTokens = detail.TotalTokens
				responses[i].IssueIdentifier = detail.IssueIdentifier
				responses[i].IssueTitle = detail.IssueTitle
			}
		}
	}
	if requestIsGuest(r) {
		for i := range responses {
			responses[i] = guestRun(responses[i])
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Runs       []runResponse `json:"runs"`
		NextCursor *string       `json:"next_cursor"`
	}{responses, next})
}

func readRunList(w http.ResponseWriter, r *http.Request) (service.RunListInput, bool) {
	in := service.RunListInput{IssueRef: chi.URLParam(r, "issue")}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "", "invalid query string")
		return in, false
	}
	for key, entries := range values {
		if len(entries) != 1 || entries[0] == "" {
			writeValidationError(w, key, "expected one value for "+key)
			return in, false
		}
		value := entries[0]
		switch key {
		case "issue_id", "agent_id":
			id, err := uuid.Parse(value)
			if err != nil || id == uuid.Nil {
				writeValidationError(w, key, "expected a UUID")
				return in, false
			}
			filter := pgconv.UUID(id)
			if key == "issue_id" {
				if in.IssueRef != "" {
					writeValidationError(w, key, "issue is specified by the path")
					return in, false
				}
				in.IssueID = filter
			} else {
				in.AgentID = filter
			}
		case "status":
			in.Status = value
		case "cursor":
			in.Cursor = value
		case "limit":
			limit, err := strconv.ParseInt(value, 10, 32)
			if err != nil || limit < 1 || limit > 200 {
				writeValidationError(w, key, "limit must be 1 to 200")
				return in, false
			}
			in.Limit = int32(limit)
		case "include_descendants":
			if in.IssueRef == "" {
				writeValidationError(w, key, "include_descendants requires an issue path")
				return in, false
			}
			switch value {
			case "true":
				in.IncludeDescendants = true
			case "false":
				in.IncludeDescendants = false
			default:
				writeValidationError(w, key, "include_descendants must be true or false")
				return in, false
			}
		default:
			writeValidationError(w, key, "unknown run list parameter")
			return in, false
		}
	}
	return in, true
}

type daemonRunStartResponse struct {
	protocol.StartRunResponse
	Steerable bool `json:"steerable"`
}

func (h *Handler) startDaemonRun(ctx context.Context, ws, owner, id uuid.UUID, in protocol.StartRunRequest) (daemonRunStartResponse, error) {
	out, err := h.runs.StartRun(ctx, ws, owner, id, in)
	return daemonRunStartResponse{out, out.Steerable}, err
}

type daemonRunHeartbeatResponse struct {
	protocol.RunHeartbeatResponse
	PendingInputs []protocol.PendingRunInput `json:"pending_inputs"`
}

func (h *Handler) heartbeatDaemonRun(ctx context.Context, ws, owner, id uuid.UUID, in protocol.RunHeartbeatRequest) (daemonRunHeartbeatResponse, error) {
	out, err := h.runs.HeartbeatRun(ctx, ws, owner, id, in)
	if out.PendingInputs == nil {
		out.PendingInputs = []protocol.PendingRunInput{}
	}
	return daemonRunHeartbeatResponse{out, out.PendingInputs}, err
}

func (h *Handler) listRunInputs(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, err := h.runs.ListInputs(r.Context(), ws.ID, id)
	if err != nil {
		h.collaborationError(w, "list run inputs", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Inputs []runInputResponse `json:"inputs"`
	}{toRunInputResponses(rows)})
}

func (h *Handler) fallbackRunInput(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	inputID, ok := readResourceID(w, r, "input_id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.runs.FallbackFailedInput(r.Context(), ws.ID, id, inputID)
	if err != nil {
		h.collaborationError(w, "fallback run input", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Input runInputResponse   `json:"input"`
		Run   runSummaryResponse `json:"run"`
	}{toRunInputResponse(out.Input), toRunSummaryResponse(out.Run)})
}

func (h *Handler) ackRunInput(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	inputID, ok := readResourceID(w, r, "input_id")
	if !ok {
		return
	}
	var in protocol.AckRunInputRequest
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.runs.AckRunInput(r.Context(), ws.ID, member.UserID, id, inputID, in)
	if err != nil {
		if !writeCollaborationError(w, err) {
			h.writeRunError(w, "acknowledge run input", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) compareRuns(w http.ResponseWriter, r *http.Request) {
	values, ok := readCollaborationQuery(w, r, "left", "right")
	if !ok {
		return
	}
	leftID, err := uuid.Parse(values.Get("left"))
	if err != nil || leftID == uuid.Nil {
		writeValidationError(w, "left", "expected a valid run UUID")
		return
	}
	rightID, err := uuid.Parse(values.Get("right"))
	if err != nil || rightID == uuid.Nil {
		writeValidationError(w, "right", "expected a valid run UUID")
		return
	}
	ws, userID := chatScope(r)
	result, err := h.runs.CompareRuns(r.Context(), ws, userID, leftID, rightID)
	if err != nil {
		h.writeRunError(w, "compare runs", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
