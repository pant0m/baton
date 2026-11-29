package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"baton/server/internal/buildinfo"
	"baton/server/internal/config"
)

var safeHostPortPattern = regexp.MustCompile(`^[a-zA-Z0-9.:\-\[\]]+$`)

func openRegularBinaryFile(path string) (*os.File, os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, os.ErrNotExist
	}
	return file, info, nil
}

func validateTargetOSArch(values url.Values) (string, string, string, string) {
	osVals := values["os"]
	if len(osVals) != 1 {
		return "", "", "os", "os must be darwin, linux, or windows"
	}
	targetOS := osVals[0]
	switch targetOS {
	case "darwin", "linux", "windows":
	default:
		return "", "", "os", "os must be darwin, linux, or windows"
	}

	archVals := values["arch"]
	if len(archVals) != 1 {
		return "", "", "arch", "arch must be amd64 or arm64"
	}
	targetArch := archVals[0]
	switch targetArch {
	case "amd64", "arm64":
	default:
		return "", "", "arch", "arch must be amd64 or arm64"
	}
	return targetOS, targetArch, "", ""
}

func (h *Handler) openCLIDistBinary(targetOS, targetArch string) (*os.File, os.FileInfo, string, error) {
	distDir := h.deps.Config.CLIDistDir
	if distDir == "" {
		var err error
		distDir, err = filepath.Abs("./bin/dist")
		if err != nil {
			return nil, nil, "", err
		}
	}
	ext := ""
	if targetOS == "windows" {
		ext = ".exe"
	}
	distBinaryPath := filepath.Join(distDir, fmt.Sprintf("baton-%s-%s%s", targetOS, targetArch, ext))
	file, info, err := openRegularBinaryFile(distBinaryPath)
	if errors.Is(err, os.ErrNotExist) && targetOS == runtime.GOOS && targetArch == runtime.GOARCH {
		fallbackPath := filepath.Join(filepath.Dir(distDir), "baton"+ext)
		file, info, err = openRegularBinaryFile(fallbackPath)
	}
	return file, info, ext, err
}

type cliVersionResponse struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	OS        string `json:"os,omitempty"`
	Arch      string `json:"arch,omitempty"`
	Available *bool  `json:"available,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

func (h *Handler) cliVersion(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "os", "invalid query string")
		return
	}
	resp := cliVersionResponse{
		Version: buildinfo.Version,
		Commit:  buildinfo.Commit,
	}
	_, hasOS := values["os"]
	_, hasArch := values["arch"]
	if !hasOS && !hasArch {
		writeJSON(w, http.StatusOK, resp)
		return
	}

	targetOS, targetArch, badField, badMsg := validateTargetOSArch(values)
	if badField != "" {
		writeValidationError(w, badField, badMsg)
		return
	}
	resp.OS = targetOS
	resp.Arch = targetArch

	file, info, _, openErr := h.openCLIDistBinary(targetOS, targetArch)
	if errors.Is(openErr, os.ErrNotExist) {
		available := false
		resp.Available = &available
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if openErr != nil {
		h.internalError(w, "open CLI binary for version metadata", openErr)
		return
	}
	defer file.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		h.internalError(w, "hash CLI binary", err)
		return
	}
	available := true
	resp.Available = &available
	resp.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	resp.SizeBytes = info.Size()
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) cliBinary(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "os", "invalid query string")
		return
	}
	targetOS, targetArch, badField, badMsg := validateTargetOSArch(values)
	if badField != "" {
		writeValidationError(w, badField, badMsg)
		return
	}

	file, info, ext, err := h.openCLIDistBinary(targetOS, targetArch)
	if errors.Is(err, os.ErrNotExist) {
		writeError(
			w,
			http.StatusNotFound,
			"not_found",
			fmt.Sprintf("CLI binary for %s/%s is not built on this server; run make cli-dist", targetOS, targetArch),
		)
		return
	}
	if err != nil {
		h.internalError(w, "open CLI binary", err)
		return
	}
	defer file.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		h.internalError(w, "hash CLI binary", err)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		h.internalError(w, "seek CLI binary", err)
		return
	}

	downloadName := "baton" + ext
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, downloadName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Baton-Version", buildinfo.Version)
	w.Header().Set("X-Baton-SHA256", hex.EncodeToString(hasher.Sum(nil)))
	http.ServeContent(w, r, downloadName, info.ModTime(), file)
}

func parseInstallBaseURL(raw string) (string, error) {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n'\"`$\\;&|<>(){}*?!#%") {
		return "", errors.New("invalid base_url")
	}
	for _, r := range raw {
		if r < 0x21 || r > 0x7e {
			return "", errors.New("invalid base_url")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || !safeHostPortPattern.MatchString(u.Host) || strings.HasSuffix(u.Host, ":") ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid base_url")
	}
	if strings.ContainsAny(u.Host, "[]") {
		addr, addrErr := netip.ParseAddr(u.Hostname())
		if addrErr != nil || !addr.Is6() {
			return "", errors.New("invalid IPv6 host in base_url")
		}
	}
	if port := u.Port(); port != "" {
		n, portErr := strconv.Atoi(port)
		if portErr != nil || n < 1 || n > 65535 {
			return "", errors.New("invalid port in base_url")
		}
	}
	return u.Scheme + "://" + u.Host, nil
}

func firstForwardedProto(header string) string {
	first, _, _ := strings.Cut(header, ",")
	return strings.TrimSpace(first)
}

func (h *Handler) deriveInstallBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(firstForwardedProto(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	if r.Host != "" && safeHostPortPattern.MatchString(r.Host) && !strings.HasSuffix(r.Host, ":") {
		if candidate, err := parseInstallBaseURL(scheme + "://" + r.Host); err == nil {
			return candidate
		}
	}
	if h.deps.Config.AppURL.Scheme != "" && h.deps.Config.AppURL.Host != "" {
		return config.Origin(h.deps.Config.AppURL)
	}
	return "http://127.0.0.1:8080"
}

func (h *Handler) resolveScriptBaseURL(r *http.Request) (string, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return "", false
	}
	if baseVals, hasBase := values["base_url"]; hasBase {
		if len(baseVals) != 1 {
			return "", false
		}
		baseURL, err := parseInstallBaseURL(baseVals[0])
		if err != nil {
			return "", false
		}
		return baseURL, true
	}
	return h.deriveInstallBaseURL(r), true
}

func (h *Handler) cliInstallScript(w http.ResponseWriter, r *http.Request) {
	baseURL, ok := h.resolveScriptBaseURL(r)
	if !ok {
		writeValidationError(w, "base_url", "base_url must be an http or https origin")
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, renderCLIInstallScript(baseURL))
}

func (h *Handler) cliInstallPowerShell(w http.ResponseWriter, r *http.Request) {
	baseURL, ok := h.resolveScriptBaseURL(r)
	if !ok {
		writeValidationError(w, "base_url", "base_url must be an http or https origin")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, renderCLIInstallPowerShell(baseURL))
}

func renderCLIInstallScript(baseURL string) string {
	return fmt.Sprintf(`#!/bin/sh
set -eu

BASE_URL='%s'
BATON_INSTALL_DIR="${BATON_INSTALL_DIR:-$HOME/.local/bin}"

UNAME_S="$(uname -s)"
case "$UNAME_S" in
  Darwin|darwin*)
    OS="darwin"
    ;;
  Linux|linux*)
    OS="linux"
    ;;
  *)
    printf 'Unsupported operating system: %%s\n' "$UNAME_S" >&2
    exit 1
    ;;
esac

UNAME_M="$(uname -m)"
case "$UNAME_M" in
  x86_64|amd64)
    ARCH="amd64"
    ;;
  arm64|aarch64)
    ARCH="arm64"
    ;;
  *)
    printf 'Unsupported CPU architecture: %%s\n' "$UNAME_M" >&2
    exit 1
    ;;
esac

mkdir -p "$BATON_INSTALL_DIR"
TMP_BIN="$(mktemp "$BATON_INSTALL_DIR/.baton.XXXXXX")"
cleanup() {
  rm -f "$TMP_BIN"
}
trap cleanup EXIT INT TERM

DOWNLOAD_URL="${BASE_URL}/api/cli/binary?os=${OS}&arch=${ARCH}"
if command -v curl >/dev/null 2>&1; then
  curl -fsSL "$DOWNLOAD_URL" -o "$TMP_BIN"
elif command -v wget >/dev/null 2>&1; then
  wget -qO "$TMP_BIN" "$DOWNLOAD_URL"
else
  printf 'Error: curl or wget is required to download baton.\n' >&2
  exit 1
fi

chmod 0755 "$TMP_BIN"
mv -f "$TMP_BIN" "$BATON_INSTALL_DIR/baton"
trap - EXIT INT TERM

"$BATON_INSTALL_DIR/baton" version

case ":${PATH:-}:" in
  *":$BATON_INSTALL_DIR:"*)
    ;;
  *)
    printf 'Warning: %%s is not in PATH. Add export PATH="%%s:$PATH" to your shell profile.\n' "$BATON_INSTALL_DIR" "$BATON_INSTALL_DIR" >&2
    ;;
esac

printf 'Next: run "baton setup --server-url %%s" (see "baton setup --help" for options).\n' "$BASE_URL"
`, baseURL)
}

func renderCLIInstallPowerShell(baseURL string) string {
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$BaseUrl = '%s'
$InstallDir = if ($env:BATON_INSTALL_DIR) { $env:BATON_INSTALL_DIR } else { Join-Path $HOME '.baton\bin' }

$ArchRaw = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
switch ($ArchRaw) {
  'x64'   { $Arch = 'amd64' }
  'arm64' { $Arch = 'arm64' }
  default { throw "Unsupported CPU architecture: $ArchRaw" }
}

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
$TmpBin = Join-Path $InstallDir ("baton.tmp." + [Guid]::NewGuid().ToString('N') + ".exe")
$TargetBin = Join-Path $InstallDir 'baton.exe'

try {
  $Meta = Invoke-RestMethod -Uri "$BaseUrl/api/cli/version?os=windows&arch=$Arch" -Method Get
  Invoke-WebRequest -Uri "$BaseUrl/api/cli/binary?os=windows&arch=$Arch" -OutFile $TmpBin -UseBasicParsing
  if ($Meta.sha256) {
    $Actual = (Get-FileHash -Path $TmpBin -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($Actual -ne $Meta.sha256.ToLowerInvariant()) {
      throw "SHA-256 mismatch: expected $($Meta.sha256), got $Actual"
    }
  }
  Move-Item -Force -Path $TmpBin -Destination $TargetBin
} finally {
  if (Test-Path $TmpBin) { Remove-Item -Force $TmpBin -ErrorAction SilentlyContinue }
}

& $TargetBin version

$UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (-not (($UserPath -split ';') -contains $InstallDir)) {
  [Environment]::SetEnvironmentVariable('Path', "$InstallDir;$UserPath", 'User')
  $env:Path = "$InstallDir;$env:Path"
}
Write-Host "Next: run 'baton setup --server-url $BaseUrl' (see 'baton setup --help' for options)."
`, baseURL)
}
