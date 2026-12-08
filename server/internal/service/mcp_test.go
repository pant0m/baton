package service_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestMCPPatchAndEnabledSnapshotLayers(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	mcp := service.NewMCPService(f.pool, q, statusClock)
	agent, err := service.NewAgentService(f.pool, q, statusClock).Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}

	shared, err := mcp.Create(ctx, f.ws, f.owner, service.MCPInput{
		Name: new("Review-Tools"), Transport: new("stdio"), Command: new("/opt/tool"),
		Args: []string{"x"}, Cwd: new("/work"),
		Env: map[string]*string{"KEEP": new("keep"), "REMOVE": new("remove"), "UPDATE": new("old")},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = mcp.Assign(ctx, f.ws, agent.ID, shared.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := mcp.Create(ctx, f.ws, f.owner, service.MCPInput{Name: new("disabled"), Transport: new("http"), URL: new("https://example.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mcp.Assign(ctx, f.ws, agent.ID, disabled.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err = mcp.Create(ctx, f.ws, f.owner, service.MCPInput{Name: new("REVIEW_TOOLS"), Transport: new("stdio"), Command: new("/opt/tool")}); !errors.Is(err, service.ErrMCPNameConflict) {
		t.Fatalf("normalized workspace name conflict = %v", err)
	}

	privateIn := service.PrivateMCPInput{MCPInput: service.MCPInput{
		Name: new("review_tools"), Transport: new("http"), URL: new("https://example.test/private"),
		Headers: map[string]*string{"X-Keep": new("keep"), "X-Remove": new("remove"), "Authorization": new("old")},
	}}
	private, err := mcp.CreatePrivate(ctx, f.ws, agent.ID, privateIn)
	if err != nil || !private.Enabled {
		t.Fatalf("create private MCP = %v, %v", private, err)
	}
	privateIn.Name = new("REVIEW-TOOLS")
	if _, err = mcp.CreatePrivate(ctx, f.ws, agent.ID, privateIn); !errors.Is(err, service.ErrMCPNameConflict) {
		t.Fatalf("normalized private name conflict = %v", err)
	}
	privateIn.Name, privateIn.Enabled = new("disabled"), new(false)
	if _, err = mcp.CreatePrivate(ctx, f.ws, agent.ID, privateIn); err != nil {
		t.Fatal(err)
	}
	updated, err := mcp.Update(ctx, f.ws, shared.ID, service.MCPInput{
		Env: map[string]*string{"REMOVE": nil, "UPDATE": new("new")},
	})
	if err != nil || updated.AssignedAgentCount != 1 || !slices.Equal(updated.EnvKeys, []string{"KEEP", "UPDATE"}) {
		t.Fatalf("updated workspace projection = %+v, %v", updated, err)
	}
	_, err = mcp.UpdatePrivate(ctx, f.ws, agent.ID, private.ID, service.PrivateMCPInput{MCPInput: service.MCPInput{
		Headers: map[string]*string{"x-remove": nil, "authorization": new("new")},
	}})
	if err != nil {
		t.Fatal(err)
	}

	tx, err := f.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	snapshot := q.WithTx(tx)
	workspace, personal, err := service.LoadAgentMCPLayers(ctx, snapshot, f.ws, agent.ID)
	if err != nil || len(workspace) != 1 || len(personal) != 1 {
		t.Fatalf("enabled layer counts = %d, %d, %v", len(workspace), len(personal), err)
	}
	if server := workspace[0]; server.Name != "Review-Tools" || server.Command != "/opt/tool" || server.Cwd != "/work" ||
		!slices.Equal(server.Args, []string{"x"}) || !maps.Equal(server.Env, map[string]string{"KEEP": "keep", "UPDATE": "new"}) {
		t.Fatal("workspace snapshot lost an omitted field or applied an incorrect environment patch")
	}
	if server := personal[0]; server.Name != "review_tools" || server.URL != "https://example.test/private" ||
		!maps.Equal(server.Headers, map[string]string{"X-Keep": "keep", "authorization": "new"}) {
		t.Fatal("private snapshot lost the URL or applied an incorrect header patch")
	}

	_, err = mcp.Update(ctx, f.ws, shared.ID, service.MCPInput{Transport: new("http")})
	requireStatusValidation(t, err, "url")
	_, err = mcp.Update(ctx, f.ws, shared.ID, service.MCPInput{Transport: new("http"), URL: new("https://example.test/shared")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = mcp.UpdatePrivate(ctx, f.ws, agent.ID, private.ID, service.PrivateMCPInput{MCPInput: service.MCPInput{
		Transport: new("stdio"), Command: new("/opt/private"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	workspace, personal, err = service.LoadAgentMCPLayers(ctx, snapshot, f.ws, agent.ID)
	if err != nil || len(workspace) != 1 || len(personal) != 1 || workspace[0].Transport != "stdio" || personal[0].Transport != "http" {
		t.Fatal("existing execution snapshot changed after writes")
	}
	workspace, personal, err = service.LoadAgentMCPLayers(ctx, q, f.ws, agent.ID)
	if err != nil || len(workspace) != 1 || len(personal) != 1 {
		t.Fatalf("updated layer counts = %d, %d, %v", len(workspace), len(personal), err)
	}
	if server := workspace[0]; server.Transport != "http" || server.URL == "" || server.Command != "" || server.Cwd != "" || len(server.Env) != 0 || len(server.Args) != 0 {
		t.Fatal("stdio fields survived a switch to HTTP")
	}
	if server := personal[0]; server.Transport != "stdio" || server.Command == "" || server.URL != "" || len(server.Headers) != 0 {
		t.Fatal("HTTP fields survived a switch to stdio")
	}
	if err := mcp.Delete(ctx, f.ws, shared.ID); err != nil {
		t.Fatal(err)
	}
	if count, err := q.CountMCPAssignments(ctx, db.CountMCPAssignmentsParams{WorkspaceID: f.ws, McpServerID: shared.ID}); err != nil || count != 0 {
		t.Fatalf("bindings after workspace delete = %d, %v", count, err)
	}
	workspace, personal, err = service.LoadAgentMCPLayers(ctx, q, uuid.New(), agent.ID)
	if err != nil || len(workspace) != 0 || len(personal) != 0 {
		t.Fatal("snapshot exposed data from another workspace")
	}
}

func TestMCPTransportValidation(t *testing.T) {
	t.Parallel()
	base := service.MCPInput{Name: new("valid"), Transport: new("stdio"), Command: new("tool")}
	for _, tc := range []struct {
		name, field string
		change      func(*service.MCPInput)
	}{
		{"bad name", "name", func(in *service.MCPInput) { in.Name = new("a/b") }},
		{"SSE", "transport", func(in *service.MCPInput) { in.Transport = new("sse") }},
		{"URL for stdio", "transport", func(in *service.MCPInput) { in.URL = new("https://example.test") }},
		{"command for HTTP", "transport", func(in *service.MCPInput) { in.Transport = new("http") }},
		{"long command", "command", func(in *service.MCPInput) { in.Command = new(strings.Repeat("x", 513)) }},
		{"argument NUL", "args", func(in *service.MCPInput) { in.Args = []string{"\x00"} }},
		{"cwd line break", "cwd", func(in *service.MCPInput) { in.Cwd = new("a\nb") }},
		{"invalid env key", "env", func(in *service.MCPInput) { in.Env = map[string]*string{"BAD-KEY": new("value")} }},
		{"HTTP without host", "url", func(in *service.MCPInput) {
			in.Transport, in.Command, in.URL = new("http"), nil, new("https:///missing")
		}},
		{"HTTP with whitespace", "url", func(in *service.MCPInput) {
			in.Transport, in.Command, in.URL = new("http"), nil, new("https://example.test/a b")
		}},
		{"ambiguous header keys", "headers", func(in *service.MCPInput) { in.Headers = map[string]*string{"X-Key": nil, "x-key": new("value")} }},
		{"invalid header key", "headers", func(in *service.MCPInput) { in.Headers = map[string]*string{"Bad:Key": new("value")} }},
		{"header line break", "headers", func(in *service.MCPInput) { in.Headers = map[string]*string{"X-Header": new("a\r\nb")} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.change(&in)
			mcp := service.NewMCPService(nil, nil, statusClock)
			_, err := mcp.Create(t.Context(), uuid.Nil, uuid.Nil, in)
			requireStatusValidation(t, err, tc.field)
		})
	}
}

func TestMCPSecretsRotateWithoutExposingValues(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	mcp := service.NewMCPService(f.pool, q, statusClock)
	agent, err := service.NewAgentService(f.pool, q, statusClock).Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := mcp.Create(ctx, f.ws, f.owner, service.MCPInput{Name: new("remote"), Transport: new("http"), URL: new("https://example.test/mcp"), Headers: map[string]*string{"X-Key": new("workspace-value")}, OAuthClientSecret: new("client-value")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mcp.Assign(ctx, f.ws, agent.ID, shared.ID, true); err != nil {
		t.Fatal(err)
	}
	priv, err := mcp.CreatePrivate(ctx, f.ws, agent.ID, service.PrivateMCPInput{MCPInput: service.MCPInput{Name: new("local"), Transport: new("stdio"), Command: new("tool"), Env: map[string]*string{"KEY": new("private-value")}}})
	if err != nil {
		t.Fatal(err)
	}
	var header, env, client string
	read := func() {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT headers->>'X-Key', oauth_client_secret_enc FROM mcp_servers WHERE workspace_id=$1 AND id=$2`, f.ws, shared.ID).Scan(&header, &client); err != nil {
			t.Fatal(err)
		}
		if err := f.pool.QueryRow(ctx, `SELECT env->>'KEY' FROM agent_private_mcp_servers WHERE workspace_id=$1 AND id=$2`, f.ws, priv.ID).Scan(&env); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if header == "workspace-value" || env == "private-value" || client == "client-value" {
		t.Fatal("MCP credentials stored in plaintext")
	}
	beforeHeader, beforeEnv, beforeClient := header, env, client
	security := service.NewSecurityService(f.pool, q, statusClock)
	result, err := security.RotateDEK(ctx, f.ws, service.RoleOwner)
	if err != nil || result.ReencryptedCount != 3 {
		t.Fatalf("rotated %d credentials: %v", result.ReencryptedCount, err)
	}
	read()
	if header == beforeHeader || env == beforeEnv || client == beforeClient {
		t.Fatal("MCP credentials kept previous ciphertext")
	}
	ws, private, err := mcp.LoadAgentMCPLayersForRun(ctx, f.ws, agent.ID)
	if err != nil || len(ws) != 1 || ws[0].Headers["X-Key"] != "workspace-value" || len(private) != 1 || private[0].Env["KEY"] != "private-value" {
		t.Fatalf("rotated credentials unavailable: %v", err)
	}
}
