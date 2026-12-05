package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

// guestRoutes lists the workspace routes a guest may call, as "METHOD
// pattern". A guest gets 403 from every other workspace route, so a new route
// stays closed to guests until it is listed here. The services still limit
// each allowed route to the guest's projects.
var guestRoutes = map[string]bool{
	// Lookups the board, issue and doc pages render with.
	"GET /api/workspace":      true,
	"GET /api/members":        true,
	"GET /api/agents":         true,
	"GET /api/agents/{id}":    true,
	"GET /api/squads":         true,
	"GET /api/squads/{id}":    true,
	"GET /api/statuses":       true,
	"GET /api/labels":         true,
	"GET /api/workflows":      true,
	"GET /api/workflows/{id}": true,
	"GET /api/issue-types":      true,
	"GET /api/issue-properties": true,
	"GET /api/search":           true,
	// Leaving the workspace.
	"DELETE /api/members/{user_id}": true,

	"GET /api/inbox":                         true,
	"GET /api/inbox/count":                   true,
	"POST /api/inbox/read-all":               true,
	"POST /api/inbox/{id}/read":              true,
	"POST /api/inbox/{id}/unread":            true,
	"POST /api/inbox/{id}/archive":           true,
	"POST /api/inbox/{id}/unarchive":         true,
	"POST /api/inbox/{id}/snooze":            true,
	"POST /api/inbox/{id}/unsnooze":          true,
	"GET /api/pins":                          true,
	"POST /api/pins":                         true,
	"DELETE /api/pins/{item_type}/{item_id}": true,
	"PUT /api/pins/order":                    true,

	"GET /api/project-folders":               true,
	"GET /api/projects":                      true,
	"GET /api/projects/{id}":                 true,
	"GET /api/projects/{id}/progress":        true,
	"GET /api/projects/{id}/activities":      true,
	"GET /api/projects/{id}/members":         true,
	"GET /api/projects/{id}/subscription":    true,
	"PUT /api/projects/{id}/subscription":    true,
	"DELETE /api/projects/{id}/subscription": true,

	"GET /api/issues":                                            true,
	"POST /api/issues":                                           true,
	"GET /api/issues/{issue}":                                    true,
	"PATCH /api/issues/{issue}":                                  true,
	"PATCH /api/issues/{issue}/description":                      true,
	"PUT /api/issues/{issue}/properties/{property_id}":           true,
	"POST /api/issues/{issue}/move":                              true,
	"POST /api/issues/{issue}/collab-ticket":                     true,
	"POST /api/issues/{issue}/reactions":                         true,
	"DELETE /api/issues/{issue}/reactions/{emoji}":               true,
	"DELETE /api/issues/{issue}/reactions":                       true,
	"POST /api/issues/{issue}/subscribe":                         true,
	"PUT /api/issues/{issue}/subscribers/{user_id}":              true,
	"DELETE /api/issues/{issue}/subscribers/{user_id}":           true,
	"POST /api/issues/{issue}/read":                              true,
	"GET /api/issues/{issue}/children":                           true,
	"GET /api/issues/{issue}/dependencies":                       true,
	"GET /api/issues/{issue}/activities":                         true,
	"GET /api/issues/{issue}/attachments":                        true,
	"GET /api/issues/{issue}/pull-requests":                      true,
	"GET /api/issues/{issue}/deliverables":                       true,
	"GET /api/issues/{issue}/runs":                               true,
	"GET /api/issues/{issue}/comments":                           true,
	"POST /api/issues/{issue}/comments":                          true,
	"PATCH /api/issues/{issue}/comments/{id}/resolve":            true,
	"POST /api/issues/{issue}/comments/{id}/reactions":           true,
	"DELETE /api/issues/{issue}/comments/{id}/reactions/{emoji}": true,
	"DELETE /api/issues/{issue}/comments/{id}/reactions":         true,
	"PATCH /api/comments/{id}":                                   true,
	"DELETE /api/comments/{id}":                                  true,
	"POST /api/attachments":                                      true,
	"DELETE /api/attachments/{id}":                               true,

	"GET /api/doc-folders":                        true,
	"GET /api/docs":                               true,
	"POST /api/docs":                              true,
	"GET /api/docs/{id}":                          true,
	"PATCH /api/docs/{id}":                        true,
	"POST /api/docs/{id}/edit":                    true,
	"GET /api/docs/{id}/reference":                true,
	"POST /api/docs/{id}/collab-ticket":           true,
	"GET /api/docs/{id}/recovered-drafts":         true,
	"GET /api/docs/{id}/recovered-drafts/{epoch}": true,
	"GET /api/docs/{id}/revisions":                true,
	"GET /api/docs/{id}/revisions/{revision}":     true,
	"POST /api/docs/{id}/rollback":                true,
	"GET /api/docs/{id}/comments":                 true,
	"POST /api/docs/{id}/comments":                true,
	"PATCH /api/docs/{id}/comments/{commentId}":   true,
	"DELETE /api/docs/{id}/comments/{commentId}":  true,
	"GET /api/docs/{id}/discussion-runs":          true,
}

// guestGate answers 403 when a guest calls a workspace route outside
// guestRoutes. Routing has finished when it runs, so the matched pattern is
// known.
func guestGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, member, _ := middleware.WorkspaceFrom(r.Context()); member.Role == service.RoleGuest {
			pattern := ""
			if rctx := chi.RouteContext(r.Context()); rctx != nil {
				pattern = rctx.RoutePattern()
			}
			if r.Method == http.MethodPost && (pattern == "/api/chats" || pattern == "/api/chats/{id}/messages") {
				writeError(w, http.StatusForbidden, "guest_agent_forbidden", service.ErrGuestAgentForbidden.Error())
				return
			}
			if !guestRoutes[r.Method+" "+pattern] {
				writeError(w, http.StatusForbidden, "forbidden", "guests cannot use this part of the workspace")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// requestIsGuest reports whether the signed-in member making the request is a guest.
func requestIsGuest(r *http.Request) bool {
	_, member, _ := middleware.WorkspaceFrom(r.Context())
	return member.Role == service.RoleGuest
}

// guestAgent keeps what a guest needs to show an agent as an assignee or
// author, and drops its configuration.
func guestAgent(agent service.AgentResponse) service.AgentResponse {
	return service.AgentResponse{
		ID: agent.ID, WorkspaceID: agent.WorkspaceID, Name: agent.Name, Description: agent.Description, Avatar: agent.Avatar,
		EnvVarKeys: []string{}, CustomArgs: []string{}, FallbackRoutes: []service.FallbackRoute{},
		ConversationStarters: []service.ConversationStarter{}, IsChiefOfStaff: agent.IsChiefOfStaff, Visibility: agent.Visibility,
		ToolDetailsVisibility: service.ToolDetailsEveryone,
		ArchivedAt:            agent.ArchivedAt, CreatedBy: agent.CreatedBy, CreatedAt: agent.CreatedAt, UpdatedAt: agent.UpdatedAt,
	}
}

// guestSquad keeps a squad's name and roster and drops its instructions.
func guestSquad(squad service.SquadResponse) service.SquadResponse {
	squad.Instructions = ""
	members := make([]service.SquadMemberResponse, len(squad.Members))
	for i, member := range squad.Members {
		member.Role = ""
		members[i] = member
	}
	squad.Members = members
	return squad
}

// guestRun keeps a run's status and timing for a guest and drops the details
// that describe the machine running it: runtime, branches, refs, model,
// routing, cost and failure text.
func guestRun(run runResponse) runResponse {
	return runResponse{
		runSummaryResponse: runSummaryResponse{
			RunWait: service.RunWait{Reason: run.RunWait.Reason},
			ID:      run.ID, WorkspaceID: run.WorkspaceID, Scope: run.Scope, IssueID: run.IssueID, ChatID: run.ChatID,
			SquadID: run.SquadID, AgentID: run.AgentID, TriggerKind: run.TriggerKind, Status: run.Status,
			Attempt: run.Attempt, RunMode: run.RunMode, CreatedAt: run.CreatedAt, UpdatedAt: run.UpdatedAt,
		},
		TriggeredByType: run.TriggeredByType, TriggeredByID: run.TriggeredByID, RetryOfRunID: run.RetryOfRunID,
		FailureKind: run.FailureKind, PRURL: run.PRURL,
		ClaimedAt: run.ClaimedAt, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, LastHeartbeatAt: run.LastHeartbeatAt,
		TriggerCommentID: run.TriggerCommentID, TriggerCommentExcerpt: run.TriggerCommentExcerpt,
		IssueIdentifier: run.IssueIdentifier, IssueTitle: run.IssueTitle,
	}
}
