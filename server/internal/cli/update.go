package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"baton/server/internal/buildinfo"
	"baton/server/internal/daemon"
	"baton/server/pkg/agent"
)

const (
	defaultGitHubAPIBase  = "https://api.github.com"
	maxUpdateBinaryBytes  = 256 << 20
	maxUpdateMetadataByte = 2 << 20
)

type updateCandidate struct {
	Version     string
	Source      string
	DownloadURL string
	SHA256      string
}

func (d Deps) httpClient() *http.Client {
	if d.HTTPClient != nil {
		return d.HTTPClient
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

func (d Deps) githubAPIBase() string {
	if base := strings.TrimSpace(d.GitHubAPIBase); base != "" {
		return strings.TrimSuffix(base, "/")
	}
	if env := strings.TrimSpace(os.Getenv("BATON_GITHUB_API_URL")); env != "" {
		return strings.TrimSuffix(env, "/")
	}
	return defaultGitHubAPIBase
}

func resolveAutoUpdateInterval() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("BATON_AUTO_UPDATE_INTERVAL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return 30 * time.Minute
}

func binaryAssetName(targetOS, targetArch string) string {
	ext := ""
	if targetOS == "windows" {
		ext = ".exe"
	}
	return fmt.Sprintf("baton-%s-%s%s", targetOS, targetArch, ext)
}

func checkServerUpdate(ctx context.Context, client *http.Client, serverURL, targetOS, targetArch string) (updateCandidate, error) {
	baseURL, err := parseBaseURL(serverURL)
	if err != nil {
		return updateCandidate{}, UsageError{err}
	}
	base := strings.TrimSuffix(baseURL.String(), "/")
	metaURL := fmt.Sprintf("%s/api/cli/version?os=%s&arch=%s", base, url.QueryEscape(targetOS), url.QueryEscape(targetArch))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metaURL, nil)
	if err != nil {
		return updateCandidate{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return updateCandidate{}, fmt.Errorf("check server CLI version: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdateMetadataByte))
	if err != nil {
		return updateCandidate{}, fmt.Errorf("read server CLI version: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return updateCandidate{}, notFoundErrorf("server %s does not expose /api/cli/version", base)
	}
	if resp.StatusCode != http.StatusOK {
		return updateCandidate{}, fmt.Errorf("server CLI version check failed (HTTP %d)", resp.StatusCode)
	}
	var meta struct {
		Version   string `json:"version"`
		Available *bool  `json:"available"`
		SHA256    string `json:"sha256"`
	}
	if err := json.Unmarshal(body, &meta); err != nil {
		return updateCandidate{}, fmt.Errorf("decode server CLI version: %w", err)
	}
	if meta.Available != nil && !*meta.Available {
		return updateCandidate{}, notFoundErrorf("CLI binary for %s/%s is not built on server %s", targetOS, targetArch, base)
	}
	if strings.TrimSpace(meta.Version) == "" || len(strings.TrimSpace(meta.SHA256)) != 64 {
		return updateCandidate{}, errors.New("server CLI version metadata is incomplete")
	}
	return updateCandidate{
		Version:     buildinfo.CleanVersion(meta.Version),
		Source:      "server (" + base + ")",
		DownloadURL: fmt.Sprintf("%s/api/cli/binary?os=%s&arch=%s", base, url.QueryEscape(targetOS), url.QueryEscape(targetArch)),
		SHA256:      strings.ToLower(strings.TrimSpace(meta.SHA256)),
	}, nil
}

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type githubRelease struct {
	TagName string               `json:"tag_name"`
	Assets  []githubReleaseAsset `json:"assets"`
}

func validateGitHubRepo(repo string) (string, error) {
	trimmed := strings.TrimSpace(repo)
	owner, name, ok := strings.Cut(trimmed, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") || strings.ContainsAny(trimmed, " \t\r\n?#") {
		return "", usageError("--repo must be in owner/name format")
	}
	return trimmed, nil
}

func checkGitHubUpdate(ctx context.Context, client *http.Client, apiBase, repo, targetOS, targetArch string) (updateCandidate, error) {
	validRepo, err := validateGitHubRepo(repo)
	if err != nil {
		return updateCandidate{}, err
	}
	releaseURL := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimSuffix(apiBase, "/"), validRepo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
	if err != nil {
		return updateCandidate{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "baton-cli")
	resp, err := client.Do(req)
	if err != nil {
		return updateCandidate{}, fmt.Errorf("check GitHub releases: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdateMetadataByte))
	if err != nil {
		return updateCandidate{}, fmt.Errorf("read GitHub release metadata: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return updateCandidate{}, notFoundErrorf("no published release found in GitHub repository %s", validRepo)
	}
	if resp.StatusCode != http.StatusOK {
		return updateCandidate{}, fmt.Errorf("GitHub release check failed (HTTP %d)", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return updateCandidate{}, fmt.Errorf("decode GitHub release: %w", err)
	}
	assetName := binaryAssetName(targetOS, targetArch)
	var binaryURL, checksumURL string
	for _, asset := range rel.Assets {
		switch asset.Name {
		case assetName:
			binaryURL = asset.BrowserDownloadURL
		case "SHA256SUMS", "checksums.txt":
			if checksumURL == "" {
				checksumURL = asset.BrowserDownloadURL
			}
		}
	}
	if binaryURL == "" {
		return updateCandidate{}, notFoundErrorf("release %s does not include binary %s", rel.TagName, assetName)
	}
	if checksumURL == "" {
		return updateCandidate{}, fmt.Errorf("release %s is missing SHA256SUMS manifest", rel.TagName)
	}
	sumReq, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumURL, nil)
	if err != nil {
		return updateCandidate{}, err
	}
	sumReq.Header.Set("User-Agent", "baton-cli")
	sumResp, err := client.Do(sumReq)
	if err != nil {
		return updateCandidate{}, fmt.Errorf("download SHA256SUMS: %w", err)
	}
	defer sumResp.Body.Close()
	if sumResp.StatusCode != http.StatusOK {
		return updateCandidate{}, fmt.Errorf("download SHA256SUMS failed (HTTP %d)", sumResp.StatusCode)
	}
	sumBody, err := io.ReadAll(io.LimitReader(sumResp.Body, maxUpdateMetadataByte))
	if err != nil {
		return updateCandidate{}, fmt.Errorf("read SHA256SUMS: %w", err)
	}
	expectedHash, ok := findAssetSHA256(string(sumBody), assetName)
	if !ok {
		return updateCandidate{}, fmt.Errorf("SHA256SUMS does not list %s", assetName)
	}
	return updateCandidate{
		Version:     buildinfo.CleanVersion(rel.TagName),
		Source:      "github (" + validRepo + ")",
		DownloadURL: binaryURL,
		SHA256:      expectedHash,
	}, nil
}

func findAssetSHA256(manifest, assetName string) (string, bool) {
	for line := range strings.SplitSeq(manifest, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		name = filepath.Base(name)
		if name == assetName && len(hash) == 64 {
			if _, err := hex.DecodeString(hash); err == nil {
				return hash, true
			}
		}
	}
	return "", false
}

func resolveUpdateCandidate(ctx context.Context, deps Deps, source, serverURL, repo string) (updateCandidate, error) {
	targetOS, targetArch := deps.targetOS(), deps.targetArch()
	client := deps.httpClient()
	switch source {
	case "server":
		return checkServerUpdate(ctx, client, serverURL, targetOS, targetArch)
	case "github":
		return checkGitHubUpdate(ctx, client, deps.githubAPIBase(), repo, targetOS, targetArch)
	case "auto":
		var serverErr error
		if strings.TrimSpace(serverURL) != "" {
			cand, err := checkServerUpdate(ctx, client, serverURL, targetOS, targetArch)
			if err == nil {
				if buildinfo.IsNewer(cand.Version, deps.version()) {
					return cand, nil
				}
				if ghCand, ghErr := checkGitHubUpdate(ctx, client, deps.githubAPIBase(), repo, targetOS, targetArch); ghErr == nil &&
					buildinfo.IsNewer(ghCand.Version, cand.Version) {
					return ghCand, nil
				}
				return cand, nil
			}
			serverErr = err
		}
		ghCand, ghErr := checkGitHubUpdate(ctx, client, deps.githubAPIBase(), repo, targetOS, targetArch)
		if ghErr == nil {
			return ghCand, nil
		}
		if serverErr != nil {
			return updateCandidate{}, fmt.Errorf("%w (GitHub fallback: %v)", serverErr, ghErr)
		}
		return updateCandidate{}, ghErr
	default:
		return updateCandidate{}, usageError("--source must be auto, server, or github")
	}
}

func downloadAndInstallCandidate(ctx context.Context, client *http.Client, exePath string, cand updateCandidate) error {
	if len(cand.SHA256) != 64 {
		return errors.New("missing expected SHA-256 digest for update")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cand.DownloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "baton-cli")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download update binary: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return notFoundErrorf("update binary not found at %s", cand.DownloadURL)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download update binary failed (HTTP %d)", resp.StatusCode)
	}
	if headerHash := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Baton-SHA256"))); headerHash != "" && headerHash != cand.SHA256 {
		return fmt.Errorf("server header SHA-256 (%s) disagreed with version manifest (%s)", headerHash, cand.SHA256)
	}
	return replaceExecutableAtomically(exePath, io.LimitReader(resp.Body, maxUpdateBinaryBytes+1), cand.SHA256)
}

func replaceExecutableAtomically(exePath string, src io.Reader, expectedSHA256 string) error {
	targetPath := exePath
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
		targetPath = resolved
	}
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, ".baton-update-*")
	if err != nil {
		return fmt.Errorf("stage update in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanupTmp := true
	defer func() {
		_ = tmp.Close()
		if cleanupTmp {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), src)
	if err != nil {
		return fmt.Errorf("write staged update: %w", err)
	}
	if written == 0 {
		return errors.New("downloaded update binary is empty")
	}
	if written > maxUpdateBinaryBytes {
		return fmt.Errorf("downloaded update binary exceeds %d MiB limit", maxUpdateBinaryBytes>>20)
	}
	gotHash := hex.EncodeToString(hasher.Sum(nil))
	if gotHash != strings.ToLower(expectedSHA256) {
		return fmt.Errorf("update SHA-256 mismatch: expected %s, got %s", expectedSHA256, gotHash)
	}
	if err := tmp.Chmod(0755); err != nil {
		return fmt.Errorf("chmod staged update: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync staged update: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close staged update: %w", err)
	}

	if err := os.Rename(tmpName, targetPath); err == nil {
		cleanupTmp = false
		return nil
	}

	// On Windows a running .exe cannot be overwritten directly, so move the
	// live executable to <exe>.old before moving the verified binary into place.
	backupPath := targetPath + ".old"
	_ = os.Remove(backupPath)
	if renameOldErr := os.Rename(targetPath, backupPath); renameOldErr != nil {
		return fmt.Errorf("replace executable %s: %w", targetPath, renameOldErr)
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		_ = os.Rename(backupPath, targetPath)
		return fmt.Errorf("activate staged executable %s: %w", targetPath, err)
	}
	cleanupTmp = false
	_ = os.Remove(backupPath)
	return nil
}

func restartRunningBackgroundDaemon(cmd *cobra.Command, deps Deps) error {
	dataDir, err := resolveDaemonDataDir("")
	if err != nil {
		return nil
	}
	state, err := readDaemonState(daemonStatePath(dataDir))
	if err != nil || state.PID <= 0 || !daemonProcessAlive(state.PID) {
		return nil
	}
	if err := stopDaemonByDataDir(cmd.Context(), cmd.OutOrStdout(), dataDir, true); err != nil {
		return fmt.Errorf("stop daemon for restart: %w", err)
	}
	maxConc := state.MaxConcurrency
	if maxConc < 1 || maxConc > 16 {
		maxConc = defaultDaemonMaxConcurrency
	}
	browseRoot := state.BrowseRoot
	if browseRoot == "" {
		browseRoot, _ = os.UserHomeDir()
	}
	machineName := state.MachineName
	if machineName == "" {
		machineName, _ = os.Hostname()
	}
	cfg := daemon.Config{
		APIURL:         state.ServerURL,
		WorkspaceID:    state.WorkspaceID,
		AllWorkspaces:  state.AllWorkspaces,
		DataDir:        dataDir,
		MachineName:    machineName,
		BrowseRoot:     browseRoot,
		MaxConcurrency: maxConc,
		CLIs:           state.CLIs,
	}
	return startDaemonBackground(cmd, deps, cfg, agent.Engines(), state.AutoUpdate)
}

func newDaemonUpdateChecker(deps Deps, serverURL, exePath string) func(context.Context) (string, error) {
	source := strings.ToLower(strings.TrimSpace(os.Getenv("BATON_AUTO_UPDATE_SOURCE")))
	if source == "" {
		source = "server"
	}
	repo := strings.TrimSpace(os.Getenv("BATON_UPDATE_REPO"))
	if repo == "" {
		repo = buildinfo.DefaultGitHubRepo
	}
	return func(ctx context.Context) (string, error) {
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cand, err := resolveUpdateCandidate(checkCtx, deps, source, serverURL, repo)
		if err != nil {
			var nf NotFoundError
			if errors.As(err, &nf) {
				return "", nil
			}
			return "", err
		}
		if !buildinfo.IsNewer(cand.Version, deps.version()) {
			return "", nil
		}
		if err := downloadAndInstallCandidate(checkCtx, deps.httpClient(), exePath, cand); err != nil {
			return "", err
		}
		return cand.Version, nil
	}
}

func updateCommand(deps Deps) *cobra.Command {
	var (
		checkOnly     bool
		force         bool
		restartDaemon bool
		source        string
		serverURLFlag string
		repo          string
	)
	defaultRepo := strings.TrimSpace(os.Getenv("BATON_UPDATE_REPO"))
	if defaultRepo == "" {
		defaultRepo = buildinfo.DefaultGitHubRepo
	}
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Check for and install Baton CLI updates",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if hasRunTokenContext() {
				return authError("baton update requires a personal session and cannot run with BATON_RUN_TOKEN")
			}
			serverURL := strings.TrimSpace(serverURLFlag)
			if serverURL == "" {
				if cfg, err := loadConfig(); err == nil {
					serverURL = cfg.ServerURL
				}
			}
			cand, err := resolveUpdateCandidate(cmd.Context(), deps, strings.ToLower(strings.TrimSpace(source)), serverURL, repo)
			if err != nil {
				return err
			}
			current := deps.version()
			newer := buildinfo.IsNewer(cand.Version, current)
			if checkOnly {
				if newer {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "Update available: %s -> %s via %s\n",
						tableText(current), tableText(cand.Version), tableText(cand.Source))
					return err
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "baton %s is up to date (latest %s via %s)\n",
					tableText(current), tableText(cand.Version), tableText(cand.Source))
				return err
			}
			if !newer && !force {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "baton %s is already up to date\n", tableText(current))
				return err
			}

			exePath, err := deps.Executable()
			if err != nil || exePath == "" {
				return fmt.Errorf("locate current executable: %w", err)
			}
			if err := downloadAndInstallCandidate(cmd.Context(), deps.httpClient(), exePath, cand); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Updated baton %s -> %s from %s\n",
				tableText(current), tableText(cand.Version), tableText(cand.Source)); err != nil {
				return err
			}
			if restartDaemon {
				if err := restartRunningBackgroundDaemon(cmd, deps); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&checkOnly, "check", false, "Check whether a newer version is available without installing")
	cmd.Flags().BoolVar(&force, "force", false, "Reinstall even when the current version is already up to date")
	cmd.Flags().BoolVar(&restartDaemon, "restart-daemon", true, "Restart the local background daemon if it is running")
	cmd.Flags().StringVar(&source, "source", "auto", "Update channel: auto, server, or github")
	cmd.Flags().StringVar(&serverURLFlag, "server-url", "", "Override Baton server URL for --source server/auto")
	cmd.Flags().StringVar(&repo, "repo", defaultRepo, "GitHub owner/name repository for --source github/auto")
	return cmd
}
