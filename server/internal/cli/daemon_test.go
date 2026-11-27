package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestDaemonStartCLI(t *testing.T) {
	config := testHome(t)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_"+strings.Repeat("a", 40))
	expectCLIError(t, "requires a personal access token", "daemon", "start")
	t.Setenv("BATON_RUN_TOKEN", "")
	expectCLIError(t, "between 1 and 16", "daemon", "start", "--max-concurrency=17")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "fake-pi")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1\" = --version ] && printf '1.6.1\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BATON_PI_BINARY", binary)
	var registered atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("X-Workspace-ID") != workspaceID {
			t.Error("daemon did not use the configured PAT and workspace")
		}
		switch r.URL.Path {
		case "/api/daemon/register":
			var in protocol.RegisterRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil ||
				in.MachineName != "test-machine" || len(in.Runtimes) != 1 ||
				in.Runtimes[0].CLIVersion != "1.6.1" || in.Runtimes[0].MaxConcurrency != 2 {
				t.Errorf("invalid CLI registration: %v", err)
			}
			registered.Store(true)
			json.NewEncoder(w).Encode(protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: uuid.New(), Generation: 1}}})
		case "/api/daemon/runs/claim":
			w.WriteHeader(http.StatusNoContent)
			cancel()
		case "/api/daemon/ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	writeTestConfig(t, config, Config{ServerURL: server.URL, Token: testToken, WorkspaceID: workspaceID})
	_, err := runCLI(ctx, Deps{}, "", "daemon", "start", "--machine-name=test-machine", "--browse-root="+t.TempDir())
	if err != nil || !registered.Load() || ctx.Err() != context.Canceled {
		t.Fatalf("daemon command failed: %v, context %v", err, ctx.Err())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(config), "daemon", "identity.json")); err != nil {
		t.Fatal("daemon did not use BATON_HOME for its default storage:", err)
	}
}

func TestSkillImportCLI(t *testing.T) {
	config := testHome(t)
	root := t.TempDir()
	doc := "---\nname: demo\ndescription: A demo skill\n---\nInstructions."
	document := filepath.Join(root, "SKILL.md")
	if err := os.WriteFile(document, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "extra.txt"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	file, err := zipWriter.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, doc); err != nil {
		t.Fatal(err)
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "skill.zip")
	if err := os.WriteFile(zipPath, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/skills/import/upload" ||
			r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("X-Workspace-ID") != workspaceID {
			t.Error("invalid upload route or authorization")
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if r.FormValue("on_conflict") != "rename" || r.FormValue("name") != "Renamed" ||
			r.FormValue("description") != "Override" {
			t.Error("missing skill import options")
		}
		switch calls.Add(1) {
		case 1, 3:
			files, paths := r.MultipartForm.File["files"], r.MultipartForm.Value["paths"]
			want := 2
			if calls.Load() == 3 {
				want = 1
			}
			if len(files) != want || len(paths) != want || paths[0] != "SKILL.md" {
				t.Errorf("incorrect upload file paths: %v", paths)
			}
		case 2:
			part, _, err := r.FormFile("archive")
			if err != nil {
				t.Error(err)
			} else {
				defer part.Close()
				data, err := io.ReadAll(part)
				if err != nil || !bytes.Equal(data, archive.Bytes()) {
					t.Error("ZIP content changed")
				}
			}
		case 4:
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":{"code":"skill_name_conflict","message":"name exists"}}`)
			return
		}
		w.WriteHeader(201)
		fmt.Fprint(w, `{"action":"created","skill":{"id":"skill-id","name":"Renamed","description":"Override"}}`)
	}))
	defer server.Close()
	writeTestConfig(t, config, Config{ServerURL: server.URL, Token: testToken, WorkspaceID: workspaceID})
	args := []string{"skill", "import", "--name", "Renamed", "--description", "Override", "--on-conflict", "rename"}
	for i, path := range []string{root, zipPath, document} {
		format := "table"
		if i == 1 {
			format = "json"
		}
		out, err := runCLI(t.Context(), Deps{}, "", append(args, "--output", format, path)...)
		if err != nil || !strings.Contains(out, "Renamed") {
			t.Fatalf("import %s: %q %v", path, out, err)
		}
	}
	expectCLIError(t, "Use --on-conflict=overwrite, rename, or skip", append(args, root)...)
}

func TestSkillDirectoryUploadUsesOpenedRoot(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "selected")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "SKILL.md"), []byte("original document"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "SKILL.md"), []byte("outside document"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(directory, "escape")); err != nil {
		t.Fatal(err)
	}
	var payload bytes.Buffer
	if err := addSkillUpload(multipart.NewWriter(&payload), &payload, directory); err == nil ||
		strings.Contains(payload.String(), "outside document") {
		t.Fatal("directory upload accepted a symlink escape")
	}
	if err := os.Remove(filepath.Join(directory, "escape")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.Rename(directory, directory+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, directory); err != nil {
		t.Fatal(err)
	}
	payload.Reset()
	if err := addSkillDirectoryUpload(multipart.NewWriter(&payload), &payload, root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload.String(), "original document") || strings.Contains(payload.String(), "outside document") {
		t.Fatal("directory upload reopened the selected pathname")
	}
}
