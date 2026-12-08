package handler_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
)

func TestCLIInstallScriptEndpoint(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)

	// Default origin from request Host.
	resp, err := http.Get(server.URL + "/api/cli/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	script := string(bodyBytes)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/cli/install.sh = %d %s", resp.StatusCode, script)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/x-shellscript; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/x-shellscript; charset=utf-8", ct)
	}
	for _, want := range []string{
		"#!/bin/sh",
		"set -eu",
		fmt.Sprintf("BASE_URL='%s'", server.URL),
		`BATON_INSTALL_DIR="${BATON_INSTALL_DIR:-$HOME/.local/bin}"`,
		`/api/cli/binary?os=${OS}&arch=${ARCH}`,
		`"$BATON_INSTALL_DIR/baton" version`,
		`baton setup --help`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("install.sh missing %q:\n%s", want, script)
		}
	}

	// Validate POSIX shell syntax with sh -n if available.
	if shPath, lookErr := exec.LookPath("sh"); lookErr == nil {
		cmd := exec.Command(shPath, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, shErr := cmd.CombinedOutput(); shErr != nil {
			t.Fatalf("install.sh failed sh -n syntax check: %v\n%s", shErr, out)
		}
	}

	// X-Forwarded-Proto: https derives https scheme on a production reverse-proxied server.
	prodServer := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.Env = "production"
		cfg.DevVerificationCode = ""
	}))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, prodServer.URL+"/api/cli/install.sh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "baton.internal:8443"
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	forwardedBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(forwardedBody), "BASE_URL='https://baton.internal:8443'") {
		t.Fatalf("forwarded proto install.sh = %d %s", resp.StatusCode, forwardedBody)
	}

	// Explicit valid base_url.
	resp, err = http.Get(server.URL + "/api/cli/install.sh?base_url=https://cli.baton.example:9443")
	if err != nil {
		t.Fatal(err)
	}
	customBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(customBody), "BASE_URL='https://cli.baton.example:9443'") {
		t.Fatalf("valid base_url install.sh = %d %s", resp.StatusCode, customBody)
	}

	// Invalid base_url values -> 400 validation on field "base_url".
	for _, rawBase := range []string{
		"",
		"baton.example.com",
		"ftp://baton.example.com",
		"https://baton.example.com/subpath",
		"https://baton.example.com?x=1",
		"https://baton.example.com#frag",
		"https://user@baton.example.com",
		"https://baton.example.com';id;'",
		"https://baton.example.com$(whoami)",
		"https://baton.example.com:99999",
		" https://baton.example.com",
	} {
		target := server.URL + "/api/cli/install.sh?base_url=" + url.QueryEscape(rawBase)
		resp, err := http.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		assertCLIValidationField(t, resp.StatusCode, errBody, "base_url")
	}
}

func TestCLIBinaryEndpointAndNativeFallback(t *testing.T) {
	t.Parallel()
	binRoot := t.TempDir()
	distDir := filepath.Join(binRoot, "dist")
	if err := os.MkdirAll(distDir, 0755); err != nil {
		t.Fatal(err)
	}

	linuxPayload := []byte("fake-elf-binary-linux-amd64")
	winPayload := []byte("MZ-fake-pe-binary-windows-amd64")
	nativePayload := []byte("fake-native-dev-binary")

	if err := os.WriteFile(filepath.Join(distDir, "baton-linux-amd64"), linuxPayload, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "baton-windows-amd64.exe"), winPayload, 0755); err != nil {
		t.Fatal(err)
	}
	nativeExt := ""
	if runtime.GOOS == "windows" {
		nativeExt = ".exe"
	}
	if err := os.WriteFile(filepath.Join(binRoot, "baton"+nativeExt), nativePayload, 0755); err != nil {
		t.Fatal(err)
	}

	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.CLIDistDir = distDir
	}))

	// Dist binary served with SHA-256 and attachment headers.
	for _, tc := range []struct {
		osName   string
		archName string
		want     []byte
		wantName string
	}{
		{"linux", "amd64", linuxPayload, `attachment; filename="baton"`},
		{"windows", "amd64", winPayload, `attachment; filename="baton.exe"`},
	} {
		resp, err := http.Get(fmt.Sprintf("%s/api/cli/binary?os=%s&arch=%s", server.URL, tc.osName, tc.archName))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || !bytes.Equal(got, tc.want) {
			t.Fatalf("binary %s/%s = %d (%d bytes), want 200 (%d bytes)", tc.osName, tc.archName, resp.StatusCode, len(got), len(tc.want))
		}
		sum := sha256.Sum256(tc.want)
		if gotHash := resp.Header.Get("X-Baton-SHA256"); gotHash != hex.EncodeToString(sum[:]) {
			t.Errorf("X-Baton-SHA256 = %q, want %x", gotHash, sum)
		}
		if cd := resp.Header.Get("Content-Disposition"); cd != tc.wantName {
			t.Errorf("Content-Disposition = %q, want %q", cd, tc.wantName)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/octet-stream" {
			t.Errorf("Content-Type = %q, want application/octet-stream", ct)
		}
	}

	// Native fallback when baton-<GOOS>-<GOARCH> is not in distDir (e.g. darwin/arm64 on Apple Silicon dev host).
	if (runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "windows") &&
		(runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") {
		_ = os.Remove(filepath.Join(distDir, fmt.Sprintf("baton-%s-%s%s", runtime.GOOS, runtime.GOARCH, nativeExt)))
		resp, err := http.Get(fmt.Sprintf("%s/api/cli/binary?os=%s&arch=%s", server.URL, runtime.GOOS, runtime.GOARCH))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		sum := sha256.Sum256(nativePayload)
		if resp.StatusCode != http.StatusOK || !bytes.Equal(got, nativePayload) || resp.Header.Get("X-Baton-SHA256") != hex.EncodeToString(sum[:]) {
			t.Fatalf("native fallback %s/%s failed: status=%d len=%d sha=%q", runtime.GOOS, runtime.GOARCH, resp.StatusCode, len(got), resp.Header.Get("X-Baton-SHA256"))
		}
	}

	// Missing non-native binary -> 404 not_found with make cli-dist hint.
	missingOS := "darwin"
	if runtime.GOOS == "darwin" {
		missingOS = "linux"
	}
	resp, err := http.Get(fmt.Sprintf("%s/api/cli/binary?os=%s&arch=arm64", server.URL, missingOS))
	if err != nil {
		t.Fatal(err)
	}
	missingBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(missingBody), `"not_found"`) ||
		!strings.Contains(string(missingBody), fmt.Sprintf("CLI binary for %s/arm64 is not built on this server; run make cli-dist", missingOS)) {
		t.Fatalf("missing binary = %d %s", resp.StatusCode, missingBody)
	}

	// Invalid os and arch -> 400 validation.
	for _, tc := range []struct {
		query string
		field string
	}{
		{"", "os"},
		{"arch=amd64", "os"},
		{"os=freebsd&arch=amd64", "os"},
		{"os=linux", "arch"},
		{"os=linux&arch=386", "arch"},
	} {
		resp, err := http.Get(server.URL + "/api/cli/binary?" + tc.query)
		if err != nil {
			t.Fatal(err)
		}
		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		assertCLIValidationField(t, resp.StatusCode, errBody, tc.field)
	}
}

func TestCLIDistEndpointsRejectRunToken(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	for _, path := range []string{
		"/api/cli/version",
		"/api/cli/install.sh",
		"/api/cli/install.ps1",
		"/api/cli/binary?os=linux&arch=amd64",
	} {
		resp, body := f.runRequest(t, http.MethodGet, path, "")
		assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
}

func TestCLIVersionAndPowerShellEndpoints(t *testing.T) {
	t.Parallel()
	binRoot := t.TempDir()
	distDir := filepath.Join(binRoot, "dist")
	if err := os.MkdirAll(distDir, 0755); err != nil {
		t.Fatal(err)
	}
	winARM64 := []byte("MZ-fake-pe-windows-arm64")
	if err := os.WriteFile(filepath.Join(distDir, "baton-windows-arm64.exe"), winARM64, 0755); err != nil {
		t.Fatal(err)
	}
	wantSum := sha256.Sum256(winARM64)

	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.CLIDistDir = distDir
	}))

	// Plain /api/cli/version returns server build version.
	resp, err := http.Get(server.URL + "/api/cli/version")
	if err != nil {
		t.Fatal(err)
	}
	var plain struct {
		Version   string `json:"version"`
		Available *bool  `json:"available"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&plain); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || plain.Version == "" || plain.Available != nil {
		t.Fatalf("GET /api/cli/version = %d %+v", resp.StatusCode, plain)
	}

	// Scoped /api/cli/version?os=windows&arch=arm64 returns availability and SHA-256.
	resp, err = http.Get(server.URL + "/api/cli/version?os=windows&arch=arm64")
	if err != nil {
		t.Fatal(err)
	}
	var scoped struct {
		Version   string `json:"version"`
		OS        string `json:"os"`
		Arch      string `json:"arch"`
		Available *bool  `json:"available"`
		SHA256    string `json:"sha256"`
		SizeBytes int64  `json:"size_bytes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&scoped); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || scoped.Available == nil || !*scoped.Available ||
		scoped.SHA256 != hex.EncodeToString(wantSum[:]) || scoped.SizeBytes != int64(len(winARM64)) {
		t.Fatalf("GET /api/cli/version?os=windows&arch=arm64 = %d %+v", resp.StatusCode, scoped)
	}

	// Unbuilt target reports available=false with HTTP 200.
	resp, err = http.Get(server.URL + "/api/cli/version?os=windows&arch=amd64")
	if err != nil {
		t.Fatal(err)
	}
	var missing struct {
		Available *bool `json:"available"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&missing); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || missing.Available == nil || *missing.Available {
		t.Fatalf("unbuilt /api/cli/version = %d %+v", resp.StatusCode, missing)
	}

	// Validation on partial query parameters.
	resp, err = http.Get(server.URL + "/api/cli/version?os=linux")
	if err != nil {
		t.Fatal(err)
	}
	errBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	assertCLIValidationField(t, resp.StatusCode, errBody, "arch")

	// PowerShell install script endpoint.
	resp, err = http.Get(server.URL + "/api/cli/install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	psBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(psBody), "$BaseUrl = '"+server.URL+"'") ||
		!strings.Contains(string(psBody), "/api/cli/binary?os=windows&arch=$Arch") {
		t.Fatalf("GET /api/cli/install.ps1 = %d %s", resp.StatusCode, psBody)
	}
}

func assertCLIValidationField(t *testing.T, status int, body []byte, wantField string) {
	t.Helper()
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d (%s), want 400", status, body)
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Field   string `json:"field"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode error JSON %s: %v", body, err)
	}
	if env.Error.Code != "validation" || env.Error.Field != wantField {
		t.Fatalf("error = %+v, want code=validation field=%s", env.Error, wantField)
	}
}
