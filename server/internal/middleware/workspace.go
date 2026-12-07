package middleware

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"baton/server/internal/httpresponse"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

type WorkspaceDeps struct {
	Workspaces *service.WorkspaceService
	Logger     *slog.Logger
}

type workspaceContextKey struct{}

type workspaceScope struct {
	workspace db.Workspace
	member    db.Member
}

func WorkspaceFrom(ctx context.Context) (db.Workspace, db.Member, bool) {
	scope, ok := ctx.Value(workspaceContextKey{}).(workspaceScope)
	return scope.workspace, scope.member, ok
}

func RequireWorkspace(deps WorkspaceDeps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			headers := r.Header.Values("X-Workspace-ID")
			if len(headers) > 1 || (len(headers) == 1 && strings.Contains(headers[0], ",")) {
				httpresponse.Error(w, http.StatusBadRequest, "validation", "expected one X-Workspace-ID header", "")
				return
			}
			if run, ok := RunPrincipalFrom(r.Context()); ok {
				if len(headers) == 1 {
					id, err := uuid.Parse(headers[0])
					if err != nil || id != run.WorkspaceID {
						httpresponse.Error(w, http.StatusForbidden, "forbidden", fmt.Sprintf("X-Workspace-ID does not match this run token's workspace (%s); omit X-Workspace-ID or pass %s", run.WorkspaceID, run.WorkspaceID), "")
						return
					}
				}
				if tracksWorkspaceWrite(r.Method) {
					defer deps.Workspaces.TrackWorkspaceWrite(run.WorkspaceID)()
				}
				workspace, err := deps.Workspaces.GetForRun(r.Context(), run)
				if errors.Is(err, service.ErrNotMember) {
					httpresponse.Error(w, http.StatusForbidden, "forbidden", fmt.Sprintf("run token's originating member no longer has access to workspace %s", run.WorkspaceID), "")
					return
				}
				if err != nil {
					if r.Context().Err() == nil {
						deps.Logger.Error("load run workspace scope", "error", err)
					}
					httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
					return
				}
				ctx := context.WithValue(r.Context(), workspaceContextKey{}, workspaceScope{workspace: workspace})
				if originID := run.ActiveOriginUserID(); originID != uuid.Nil {
					ctx = service.WithViewer(ctx, originID, run.ActiveOriginUserRole())
				}
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			id, err := uuid.Parse(r.Header.Get("X-Workspace-ID"))
			if err != nil {
				httpresponse.Error(w, http.StatusBadRequest, "workspace_required", "a valid X-Workspace-ID header is required", "")
				return
			}
			user, _ := UserFrom(r.Context())
			if tracksWorkspaceWrite(r.Method) {
				defer deps.Workspaces.TrackWorkspaceWrite(id)()
			}
			workspace, member, err := deps.Workspaces.GetForMember(r.Context(), id, user.ID)
			switch {
			case errors.Is(err, service.ErrNotMember):
				httpresponse.Error(w, http.StatusForbidden, "forbidden", "forbidden", "")
			case err != nil:
				if r.Context().Err() == nil {
					deps.Logger.Error("load workspace scope", "error", err)
				}
				httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
			default:
				ctx := context.WithValue(r.Context(), workspaceContextKey{}, workspaceScope{workspace: workspace, member: member})
				ctx = service.WithViewer(ctx, member.UserID, member.Role)
				next.ServeHTTP(w, r.WithContext(ctx))
			}
		})
	}
}

func tracksWorkspaceWrite(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}
