package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateFromServerAndChecksumGuard(t *testing.T) {
	cfgPath := testHome(t)
	newPayload := []byte("#!/bin/sh\necho baton 0.2.0\n")
	sum := sha256.Sum256(newPayload)
	validHash := hex.EncodeToString(sum[:])
	serveCorrupt := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/cli/version":
			avail := true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version":   "0.2.0",
				"os":        "linux",
				"arch":      "amd64",
				"available": avail,
				"sha256":    validHash,
			})
		case "/api/cli/binary":
			w.Header().Set("Content-Type", "application/octet-stream")
			if serveCorrupt {
				_, _ = w.Write([]byte("corrupted-bytes"))
				return
			}
			w.Header().Set("X-Baton-SHA256", validHash)
			_, _ = w.Write(newPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	writeTestConfig(t, cfgPath, Config{ServerURL: server.URL})

	binDir := t.TempDir()
	exePath := filepath.Join(binDir, "baton")
	original := []byte("old-binary-0.1.0")
	if err := os.WriteFile(exePath, original, 0755); err != nil {
		t.Fatal(err)
	}

	deps := Deps{
		Version:    "0.1.0",
		goos:       "linux",
		goarch:     "amd64",
		Executable: func() (string, error) { return exePath, nil },
	}

	// 1. --check reports update without modifying executable.
	out, err := runCLI(t.Context(), deps, "", "update", "--check", "--source", "server")
	if err != nil || !strings.Contains(out, "0.1.0 -> 0.2.0") {
		t.Fatalf("update --check = %q, %v", out, err)
	}
	gotBytes, _ := os.ReadFile(exePath)
	if string(gotBytes) != string(original) {
		t.Fatal("update --check modified executable on disk")
	}

	// 2. Corrupt payload fails SHA-256 verification and preserves original executable.
	serveCorrupt = true
	_, err = runCLI(t.Context(), deps, "", "update", "--source", "server", "--restart-daemon=false")
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	gotBytes, _ = os.ReadFile(exePath)
	if string(gotBytes) != string(original) {
		t.Fatal("corrupt update overwrote executable")
	}

	// 3. Valid payload replaces executable atomically.
	serveCorrupt = false
	out, err = runCLI(t.Context(), deps, "", "update", "--source", "server", "--restart-daemon=false")
	if err != nil || !strings.Contains(out, "Updated baton 0.1.0 -> 0.2.0") {
		t.Fatalf("update install = %q, %v", out, err)
	}
	gotBytes, _ = os.ReadFile(exePath)
	if string(gotBytes) != string(newPayload) {
		t.Fatalf("updated binary = %q, want %q", gotBytes, newPayload)
	}

	// 4. Already on 0.2.0 -> no-op unless --force.
	deps.Version = "0.2.0"
	out, err = runCLI(t.Context(), deps, "", "update", "--source", "server", "--restart-daemon=false")
	if err != nil || !strings.Contains(out, "already up to date") {
		t.Fatalf("up-to-date check = %q, %v", out, err)
	}
}

func TestUpdateFromGitHubReleases(t *testing.T) {
	testHome(t)
	winBinary := []byte("MZ-windows-arm64-release-v0.3.0")
	sum := sha256.Sum256(winBinary)
	sumHex := hex.EncodeToString(sum[:])

	var apiServer *httptest.Server
	apiServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/pant0m/baton/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.3.0",
				Assets: []githubReleaseAsset{
					{Name: "baton-windows-arm64.exe", BrowserDownloadURL: apiServer.URL + "/download/baton-windows-arm64.exe"},
					{Name: "SHA256SUMS", BrowserDownloadURL: apiServer.URL + "/download/SHA256SUMS"},
				},
			})
		case "/download/SHA256SUMS":
			fmt.Fprintf(w, "%s  baton-windows-arm64.exe\n", sumHex)
		case "/download/baton-windows-arm64.exe":
			_, _ = w.Write(winBinary)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(apiServer.Close)

	exePath := filepath.Join(t.TempDir(), "baton.exe")
	if err := os.WriteFile(exePath, []byte("old-exe"), 0755); err != nil {
		t.Fatal(err)
	}

	deps := Deps{
		Version:       "0.1.0",
		GitHubAPIBase: apiServer.URL,
		goos:          "windows",
		goarch:        "arm64",
		Executable:    func() (string, error) { return exePath, nil },
	}
	out, err := runCLI(t.Context(), deps, "", "update", "--source", "github", "--repo", "pant0m/baton", "--restart-daemon=false")
	if err != nil || !strings.Contains(out, "Updated baton 0.1.0 -> 0.3.0 from github (pant0m/baton)") {
		t.Fatalf("github update = %q, %v", out, err)
	}
	got, _ := os.ReadFile(exePath)
	if string(got) != string(winBinary) {
		t.Fatalf("exe content = %q, want %q", got, winBinary)
	}
}

func TestConfigAutoUpdateToggle(t *testing.T) {
	testHome(t)
	out, err := runCLI(t.Context(), Deps{}, "", "config", "get", "auto_update")
	if err != nil || strings.TrimSpace(out) != "true" {
		t.Fatalf("default auto_update = %q, %v; want true", out, err)
	}
	if _, err := runCLI(t.Context(), Deps{}, "", "config", "set", "auto_update", "false"); err != nil {
		t.Fatalf("set auto_update false: %v", err)
	}
	out, err = runCLI(t.Context(), Deps{}, "", "config", "get", "auto_update")
	if err != nil || strings.TrimSpace(out) != "false" {
		t.Fatalf("updated auto_update = %q, %v; want false", out, err)
	}
	if _, err := runCLI(t.Context(), Deps{}, "", "config", "set", "auto_update", "not-a-bool"); ExitCode(err) != ExitUsage {
		t.Fatalf("invalid auto_update exit = %d (%v), want %d", ExitCode(err), err, ExitUsage)
	}
}
