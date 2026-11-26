package testutil

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
)

func AddWorkspaceMember(t *testing.T, pool *pgxpool.Pool, workspaceID, userID uuid.UUID, role string) {
	t.Helper()
	_, err := db.New(pool).CreateMember(t.Context(), db.CreateMemberParams{
		WorkspaceID: workspaceID, UserID: userID, Role: role,
	})
	if err != nil {
		t.Fatalf("add workspace member: %v", err)
	}
}
