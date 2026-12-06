package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestAppCLIUsesScopedGrant(t *testing.T) {
	config := testHome(t)
	agent, app := uuid.NewString(), uuid.NewString()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/apps" && r.Method == http.MethodGet:
			fmt.Fprintf(w, `{"apps":[{"id":%q,"name":"Calendar","allowed_accounts":"both"}]}`, app)
		case r.URL.Path == "/api/agents/"+agent+"/mcp-servers/"+app && r.Method == http.MethodPut:
			var in struct {
				Scope   string `json:"account_scope"`
				Enabled bool   `json:"enabled"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Scope != "personal" || !in.Enabled {
				t.Errorf("invalid grant %v: %v", in, err)
			}
			fmt.Fprint(w, `{"enabled":true,"account_scope":"personal"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	writeTestConfig(t, config, Config{ServerURL: server.URL, Token: testToken, WorkspaceID: workspaceID})
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"app", "list"}, "Calendar"},
		{[]string{"app", "grant", app, agent, "--scope", "personal"}, "personal"},
	} {
		out, err := runCLI(t.Context(), Deps{}, "", tt.args...)
		if err != nil || !strings.Contains(out, tt.want) {
			t.Fatalf("%s: %q %v", tt.args[1], out, err)
		}
	}
}
