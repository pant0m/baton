package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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
			id, err := uuid.Parse(r.Header.Get("X-Workspace-ID"))
			if err != nil {
				httpresponse.Error(w, http.StatusBadRequest, "workspace_required", "a valid X-Workspace-ID header is required", "")
				return
			}
			user, _ := UserFrom(r.Context())
			workspace, member, err := deps.Workspaces.GetForMember(r.Context(), id, user.ID)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				httpresponse.Error(w, http.StatusForbidden, "forbidden", "forbidden", "")
			case err != nil:
				deps.Logger.Error("load workspace scope", "error", err)
				httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
			default:
				ctx := context.WithValue(r.Context(), workspaceContextKey{}, workspaceScope{workspace: workspace, member: member})
				next.ServeHTTP(w, r.WithContext(ctx))
			}
		})
	}
}
