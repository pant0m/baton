package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Commands whose server route reads the argument as a UUID refuse any other
// value locally with the usage exit code, before any request is sent.
func TestUUIDOnlyArgumentsAreRefusedBeforeAnyRequest(t *testing.T) {
	const bogus = "not-a-uuid"
	const valid = "00000000-0000-4000-8000-000000000001"
	commands := [][]string{
		{"agent", "get", bogus},
		{"agent", "copy", bogus, "--name", "copy"},
		{"agent", "update", bogus, "--name", "x"},
		{"agent", "archive", bogus},
		{"agent", "restore", bogus},
		{"agent", "skills", "list", bogus},
		{"agent", "skills", "add", bogus, valid},
		{"agent", "skills", "add", valid, bogus},
		{"agent", "skills", "set", bogus},
		{"autopilot", "get", bogus},
		{"autopilot", "update", bogus, "--name", "x"},
		{"autopilot", "trigger", bogus},
		{"autopilot", "runs", bogus},
		{"doc", "get", bogus},
		{"doc", "edit", bogus, "--old", "a", "--new", "b"},
		{"doc", "history", bogus},
		{"doc", "comment", "list", bogus},
		{"doc", "comment", "add", bogus, "--body", "x"},
		{"inbox", "read", bogus},
		{"inbox", "archive", valid, bogus},
		{"inbox", "snooze", bogus, "--until", "1h"},
		{"label", "update", bogus, "--name", "x"},
		{"project", "get", bogus},
		{"project", "update", bogus, "--name", "x"},
		{"project", "archive", bogus},
		{"project", "restore", bogus},
		{"project", "subscribe", bogus},
		{"project", "unsubscribe", bogus},
		{"project", "progress", bogus},
		{"project", "folder", "move", bogus, "--none"},
		{"project", "resource", "list", bogus},
		{"project", "resource", "add", bogus, "--kind", "repository"},
		{"project", "resource", "update", bogus, valid},
		{"project", "resource", "update", valid, bogus},
		{"project", "resource", "remove", bogus, valid},
		{"project", "activities", bogus},
		{"project", "workflow", "preview", bogus},
		{"project", "workflow", "set", bogus},
		{"run", "show", bogus},
		{"skill", "get", bogus},
		{"skill", "update", bogus, "--name", "x"},
		{"squad", "get", bogus},
		{"squad", "update", bogus, "--name", "x"},
		{"squad", "archive", bogus},
		{"squad", "member", "add", bogus, "--id", valid},
		{"squad", "member", "remove", bogus, "--id", valid},
		{"squad", "member", "set-role", bogus, "--id", valid, "--role", "r"},
		{"view", "get", bogus},
		{"view", "issues", bogus},
		{"view", "update", bogus, "--name", "x"},
		{"workflow", "get", bogus},
	}
	for _, args := range commands {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"not found"}}`))
			}))
			defer srv.Close()
			writeTestConfig(t, testHome(t), Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})
			_, err := runCLI(t.Context(), Deps{}, "", args...)
			if got := ExitCode(err); got != ExitUsage {
				t.Fatalf("ExitCode(%v) = %d, want %d", err, got, ExitUsage)
			}
			if err == nil || !strings.Contains(err.Error(), "must be a valid UUID") {
				t.Fatalf("error = %v, want it to say the argument must be a valid UUID", err)
			}
			if n := requests.Load(); n != 0 {
				t.Fatalf("%d requests sent, want 0", n)
			}
		})
	}
}

func TestIdentifierArgumentsAreStillSentToTheServer(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"not found"}}`))
	}))
	defer srv.Close()
	writeTestConfig(t, testHome(t), Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})
	_, err := runCLI(t.Context(), Deps{}, "", "issue", "get", "ENG-12")
	if got := ExitCode(err); got != ExitNotFound {
		t.Fatalf("ExitCode(%v) = %d, want %d", err, got, ExitNotFound)
	}
	if len(paths) == 0 || !strings.HasSuffix(paths[len(paths)-1], "/api/issues/ENG-12") {
		t.Fatalf("paths = %v, want a request for ENG-12", paths)
	}
}
