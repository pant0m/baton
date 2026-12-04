package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func TestCommentPinCommand(t *testing.T) {
	commentID := uuid.NewString()
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/issues/BAT-1/comments/"+commentID+"/pin" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"unexpected route"}}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"` + commentID + `","body":"Decision"}`))
	}))
	defer srv.Close()
	t.Setenv("BATON_HOME", t.TempDir())
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_0123456789abcdef0123456789abcdef01234567")
	t.Setenv("BATON_WORKSPACE_ID", uuid.NewString())

	for _, args := range [][]string{
		{"comment", "pin", "BAT-1", commentID, "--output", "json"},
		{"comment", "pin", "BAT-1", commentID, "--unpin", "--output", "json"},
	} {
		var out, stderr bytes.Buffer
		cmd := NewRootCmd(Deps{Out: &out, Err: &stderr})
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("baton %v: %v (%s)", args, err, stderr.String())
		}
	}
	if len(bodies) != 2 || bodies[0] != `{"pinned":true}` || bodies[1] != `{"pinned":false}` {
		t.Fatalf("pin requests = %q", bodies)
	}

	cmd := NewRootCmd(Deps{Out: io.Discard, Err: io.Discard})
	cmd.SetArgs([]string{"comment", "pin", "BAT-1", "not-a-uuid"})
	if err := cmd.Execute(); err == nil || len(bodies) != 2 {
		t.Fatalf("invalid comment id: err = %v, requests = %d", err, len(bodies))
	}
}
