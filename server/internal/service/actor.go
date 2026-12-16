package service

import (
	"context"
	"errors"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

type Actor struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

type Viewer struct {
	UserID uuid.UUID
	Role   string
}

type RunPrincipal struct {
	WorkflowStep                                                    string
	RunID, AgentID, IssueID, ChatID, WorkspaceID, SquadID, WakeupID uuid.UUID
	DocID, DocThreadID                                              uuid.UUID
	Scope                                                           string
	IsGuest                                                         bool
	IsChiefOfStaff                                                  bool
	IsDocDiscussion                                                 bool
	IsPrivateChat                                                   bool
	ChatOwnerUserID                                                 uuid.UUID
	IsSquadLeader                                                   bool
	IssueCreation                                                   bool
	IssueCreationProjectID                                          uuid.UUID
	BoundProjectID                                                  uuid.UUID
	TriggerUserID                                                   uuid.UUID
	TriggerUserRole                                                 string
	OriginUserID                                                    uuid.UUID
	OriginUserRole                                                  string
	OriginDeparted                                                  bool
}

func (p RunPrincipal) ChainOriginUserID() uuid.UUID {
	if p.OriginUserID != uuid.Nil {
		return p.OriginUserID
	}
	if !p.OriginDeparted && p.TriggerUserID != uuid.Nil {
		return p.TriggerUserID
	}
	return uuid.Nil
}

func (p RunPrincipal) OriginViewer() (bool, uuid.UUID, string) {
	if p.OriginDeparted {
		return true, uuid.Nil, ""
	}
	if p.OriginUserID != uuid.Nil || p.OriginUserRole != "" {
		return true, p.OriginUserID, p.OriginUserRole
	}
	if p.TriggerUserID != uuid.Nil || p.TriggerUserRole != "" {
		return true, p.TriggerUserID, p.TriggerUserRole
	}
	return false, uuid.Nil, ""
}

func (p RunPrincipal) ActiveOriginUserID() uuid.UUID {
	_, id, _ := p.OriginViewer()
	return id
}

func (p RunPrincipal) ActiveOriginUserRole() string {
	_, _, role := p.OriginViewer()
	return role
}

func (p RunPrincipal) CanAccessPrivateDoc(docID uuid.UUID, createdByType string, createdByID uuid.UUID) bool {
	if createdByType != ActorMember || createdByID == uuid.Nil {
		return false
	}
	if p.IsDocDiscussion && p.DocID == docID {
		return p.TriggerUserID != uuid.Nil && p.TriggerUserRole != RoleGuest && p.TriggerUserID == createdByID
	}
	if p.IsChiefOfStaff {
		origin := p.ActiveOriginUserID()
		return origin != uuid.Nil && p.ActiveOriginUserRole() != RoleGuest && origin == createdByID
	}
	return false
}

func (p RunPrincipal) CanListPrivateDocs() bool {
	origin := p.ActiveOriginUserID()
	return p.IsChiefOfStaff && origin != uuid.Nil && p.ActiveOriginUserRole() != RoleGuest
}

type actorContextKey struct{}
type viewerContextKey struct{}
type runPrincipalContextKey struct{}

func WithViewer(ctx context.Context, userID uuid.UUID, role string) context.Context {
	return context.WithValue(ctx, viewerContextKey{}, Viewer{UserID: userID, Role: role})
}

func ViewerFromContext(ctx context.Context) (Viewer, bool) {
	viewer, ok := ctx.Value(viewerContextKey{}).(Viewer)
	return viewer, ok && viewer.UserID != uuid.Nil
}

type runAuthentication struct {
	principal RunPrincipal
	tokenHash string
}

func WithRunPrincipal(ctx context.Context, principal RunPrincipal, rawToken string) context.Context {
	return context.WithValue(ctx, runPrincipalContextKey{}, runAuthentication{principal, runTokenHash(rawToken)})
}

func RunPrincipalFrom(ctx context.Context) (RunPrincipal, bool) {
	authenticated, ok := ctx.Value(runPrincipalContextKey{}).(runAuthentication)
	return authenticated.principal, ok
}

func WithMemberActor(ctx context.Context, userID uuid.UUID) context.Context {
	return context.WithValue(ctx, actorContextKey{}, userID)
}

var errMissingActor = errors.New("missing authenticated actor")

func ActorFromContext(ctx context.Context) (Actor, error) {
	if run, ok := RunPrincipalFrom(ctx); ok {
		return Actor{Type: ActorAgent, ID: run.AgentID}, nil
	}
	id, _ := ctx.Value(actorContextKey{}).(uuid.UUID)
	if id == uuid.Nil {
		return Actor{}, errMissingActor
	}
	return Actor{Type: ActorMember, ID: id}, nil
}

// runManagesChild reports whether a run may manage issue as a direct sub-issue of its own issue.
// A run that splits its work must be able to comment on, cancel or reassign the parts it created;
// otherwise one stuck sub-issue stops the parent until a person steps in.
func runManagesChild(principal RunPrincipal, issue db.Issue) bool {
	return principal.IsSquadLeader && !principal.IsGuest && principal.Scope == "issue" && principal.IssueID != uuid.Nil &&
		issue.ParentID.Valid && issue.ParentID.Bytes == principal.IssueID
}
