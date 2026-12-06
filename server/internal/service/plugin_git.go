package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

var (
	gitPluginCommitSHA = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
	gitPluginRefChars  = regexp.MustCompile(`^[A-Za-z0-9._/@-]+$`)
)

type GitPluginMCPServerPreview struct {
	Name         string `json:"name"`
	Transport    string `json:"transport"`
	CommandOrURL string `json:"command_or_url"`
}

type GitPluginFilePreview struct {
	RelPath   string `json:"rel_path"`
	SizeBytes int    `json:"size_bytes"`
}

type PreviewGitPluginInput struct {
	PluginID *uuid.UUID `json:"plugin_id,omitempty"`
	URL      string     `json:"url"`
	Ref      string     `json:"ref"`
}

type PreviewGitPluginResult struct {
	PagesChanged     bool                        `json:"pages_changed"`
	UI               json.RawMessage             `json:"ui"`
	PageWarnings     []PluginPageWarning         `json:"page_warnings"`
	Name             string                      `json:"name"`
	Version          string                      `json:"version"`
	Description      string                      `json:"description"`
	SourceURL        string                      `json:"source_url"`
	SourceRef        string                      `json:"source_ref"`
	SourceSubpath    string                      `json:"source_subpath"`
	SourceCommitSHA  string                      `json:"source_commit_sha"`
	SkillCount       int                         `json:"skill_count"`
	HookCount        int                         `json:"hook_count"`
	HooksJSON        json.RawMessage             `json:"hooks_json"`
	MCPCount         int                         `json:"mcp_count"`
	MCPServers       []GitPluginMCPServerPreview `json:"mcp_servers"`
	RequiresMCPTrust bool                        `json:"requires_mcp_trust"`
	Files            []GitPluginFilePreview      `json:"files"`
}

type InstallGitPluginInput struct {
	ConfirmPages      bool   `json:"confirm_pages"`
	URL               string `json:"url"`
	Ref               string `json:"ref"`
	ExpectedCommitSHA string `json:"expected_commit_sha"`
	TrustMCP          bool   `json:"trust_mcp"`
	AutoBind          bool   `json:"auto_bind"`
	Enabled           *bool  `json:"enabled"`
}

type SyncGitPluginInput struct {
	ConfirmPages      bool   `json:"confirm_pages"`
	ExpectedCommitSHA string `json:"expected_commit_sha"`
	TrustMCP          bool   `json:"trust_mcp"`
}

type parsedGitPluginBundle struct {
	Preview      PreviewGitPluginResult
	ManifestJSON []byte
	HooksJSON    []byte
	MCPJSON      []byte
	Files        []PluginFileInput
	Pages        pluginUIManifest
}

type gitPluginLocation struct {
	provider    string // "github", "gitlab", "gitea"
	host        string
	owner       string
	repo        string
	projectPath string // gitlab full path (group/subgroup/repo)
	ref         string
	subpath     string
	canonical   string
}

func validateGitPluginRef(ref string) error {
	if ref == "" {
		return nil
	}
	if len(ref) > 128 || !gitPluginRefChars.MatchString(ref) ||
		strings.Contains(ref, "..") || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") ||
		strings.Contains(ref, "//") {
		return ErrValidation{Field: "ref", Message: "invalid git ref"}
	}
	return nil
}

func parseGitPluginURL(raw string, allowPrivateHost bool) (gitPluginLocation, error) {
	invalid := ErrValidation{Field: "url", Message: "expected an HTTPS GitHub, GitLab, or Gitea repository URL"}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.ContainsFunc(raw, unicode.IsControl) {
		return gitPluginLocation{}, invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return gitPluginLocation{}, invalid
	}
	host := strings.ToLower(u.Hostname())
	if !allowPrivateHost && isBlockedWebhookHostname(host) {
		return gitPluginLocation{}, ErrValidation{Field: "url", Message: "repository host cannot point to a private or loopback address"}
	}

	rawPath := strings.TrimSuffix(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if rawPath == "" {
		return gitPluginLocation{}, invalid
	}
	rawParts := strings.Split(rawPath, "/")
	parts := make([]string, len(rawParts))
	for i, part := range rawParts {
		decoded, err := url.PathUnescape(part)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." ||
			strings.ContainsAny(decoded, "\\\x00") || strings.ContainsFunc(decoded, unicode.IsControl) {
			return gitPluginLocation{}, invalid
		}
		parts[i] = decoded
	}

	switch {
	case host == "github.com":
		if len(parts) < 2 || len(parts) == 3 {
			return gitPluginLocation{}, invalid
		}
		owner := parts[0]
		repo := strings.TrimSuffix(parts[1], ".git")
		if !githubRepoPart.MatchString(owner) || !githubRepoPart.MatchString(repo) {
			return gitPluginLocation{}, invalid
		}
		loc := gitPluginLocation{
			provider: "github",
			host:     host,
			owner:    owner,
			repo:     repo,
		}
		if len(parts) > 2 {
			if parts[2] != "tree" {
				return gitPluginLocation{}, invalid
			}
			loc.ref = parts[3]
			if err := validateGitPluginRef(loc.ref); err != nil {
				return gitPluginLocation{}, invalid
			}
			if len(parts) > 4 {
				loc.subpath = strings.Join(parts[4:], "/")
				if err := validateSkillPath(loc.subpath); err != nil {
					return gitPluginLocation{}, ErrValidation{Field: "url", Message: "invalid repository subpath"}
				}
			}
		}
		loc.canonical = raw
		return loc, nil

	case host == "gitlab.com":
		sepIdx := slices.Index(parts, "-")
		var projectParts []string
		var ref, subpath string
		if sepIdx >= 0 {
			projectParts = parts[:sepIdx]
			if len(parts) < sepIdx+3 || parts[sepIdx+1] != "tree" {
				return gitPluginLocation{}, invalid
			}
			ref = parts[sepIdx+2]
			if err := validateGitPluginRef(ref); err != nil {
				return gitPluginLocation{}, invalid
			}
			if len(parts) > sepIdx+3 {
				subpath = strings.Join(parts[sepIdx+3:], "/")
				if err := validateSkillPath(subpath); err != nil {
					return gitPluginLocation{}, ErrValidation{Field: "url", Message: "invalid repository subpath"}
				}
			}
		} else {
			projectParts = parts
		}
		if len(projectParts) < 2 {
			return gitPluginLocation{}, invalid
		}
		projectParts[len(projectParts)-1] = strings.TrimSuffix(projectParts[len(projectParts)-1], ".git")
		for _, seg := range projectParts {
			if !githubRepoPart.MatchString(seg) {
				return gitPluginLocation{}, invalid
			}
		}
		return gitPluginLocation{
			provider:    "gitlab",
			host:        host,
			owner:       projectParts[0],
			repo:        projectParts[len(projectParts)-1],
			projectPath: strings.Join(projectParts, "/"),
			ref:         ref,
			subpath:     subpath,
			canonical:   raw,
		}, nil

	default:
		// Gitea-compatible URL: https://<host>/<owner>/<repo>[/src/branch/<ref>[/<subpath>]]
		if len(parts) < 2 {
			return gitPluginLocation{}, invalid
		}
		owner := parts[0]
		repo := strings.TrimSuffix(parts[1], ".git")
		if !githubRepoPart.MatchString(owner) || !githubRepoPart.MatchString(repo) {
			return gitPluginLocation{}, invalid
		}
		loc := gitPluginLocation{
			provider:  "gitea",
			host:      u.Host,
			owner:     owner,
			repo:      repo,
			canonical: raw,
		}
		if len(parts) > 2 {
			if len(parts) < 5 || parts[2] != "src" || (parts[3] != "branch" && parts[3] != "tag" && parts[3] != "commit") {
				return gitPluginLocation{}, invalid
			}
			loc.ref = parts[4]
			if err := validateGitPluginRef(loc.ref); err != nil {
				return gitPluginLocation{}, invalid
			}
			if len(parts) > 5 {
				loc.subpath = strings.Join(parts[5:], "/")
				if err := validateSkillPath(loc.subpath); err != nil {
					return gitPluginLocation{}, ErrValidation{Field: "url", Message: "invalid repository subpath"}
				}
			}
		}
		return loc, nil
	}
}

func (s *PluginService) gitHTTPClient() *http.Client {
	if s.HTTPClient != nil {
		client := *s.HTTPClient
		if client.Timeout <= 0 {
			client.Timeout = 15 * time.Second
		}
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		return &client
	}
	client := newWebhookHTTPClient(false)
	client.Timeout = 15 * time.Second
	return client
}

func gitAPIJSONGetWithHeaders(ctx context.Context, client *http.Client, endpoint string, accept string, limit int64, dst any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("construct git API request: %w", err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "Baton-Plugin-Importer")
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrValidation{Field: "url", Message: "could not reach the Git API"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrValidation{Field: "url", Message: fmt.Sprintf("Git API returned HTTP %d", resp.StatusCode)}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, ErrValidation{Field: "url", Message: "could not read Git API response"}
	}
	if int64(len(raw)) > limit {
		return nil, ErrValidation{Field: "url", Message: "Git API response exceeded size limit"}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return nil, ErrValidation{Field: "url", Message: "invalid Git API JSON response"}
	}
	return resp.Header, nil
}

func gitAPIJSONGet(ctx context.Context, client *http.Client, endpoint string, accept string, limit int64, dst any) error {
	_, err := gitAPIJSONGetWithHeaders(ctx, client, endpoint, accept, limit, dst)
	return err
}

func (s *PluginService) fetchGitPlugin(ctx context.Context, rawURL, refOverride, expectedCommitSHA string) (parsedGitPluginBundle, error) {
	refOverride = strings.TrimSpace(refOverride)
	if err := validateGitPluginRef(refOverride); err != nil {
		return parsedGitPluginBundle{}, err
	}
	expectedCommitSHA = strings.TrimSpace(expectedCommitSHA)
	if expectedCommitSHA != "" && !gitPluginCommitSHA.MatchString(expectedCommitSHA) {
		return parsedGitPluginBundle{}, ErrValidation{Field: "expected_commit_sha", Message: "expected_commit_sha must be a valid hex commit SHA"}
	}
	loc, err := parseGitPluginURL(rawURL, s.HTTPClient != nil)
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	ref := refOverride
	if ref == "" {
		ref = loc.ref
	}
	client := s.gitHTTPClient()

	var commitSHA string
	var files []PluginFileInput

	switch loc.provider {
	case "github":
		base := strings.TrimRight(s.GitHubAPIBase, "/")
		if base == "" {
			base = "https://api.github.com"
		}
		repoPath := "/repos/" + url.PathEscape(loc.owner) + "/" + url.PathEscape(loc.repo)
		ref, commitSHA, files, err = fetchGitHubOrGiteaPlugin(ctx, client, base+repoPath, ref, loc.subpath, expectedCommitSHA, "application/vnd.github+json")
	case "gitea":
		base := "https://" + loc.host + "/api/v1"
		repoPath := "/repos/" + url.PathEscape(loc.owner) + "/" + url.PathEscape(loc.repo)
		ref, commitSHA, files, err = fetchGitHubOrGiteaPlugin(ctx, client, base+repoPath, ref, loc.subpath, expectedCommitSHA, "application/json")
	case "gitlab":
		base := strings.TrimRight(s.GitLabAPIBase, "/")
		if base == "" {
			base = "https://gitlab.com/api/v4"
		}
		ref, commitSHA, files, err = fetchGitLabPlugin(ctx, client, base, loc.projectPath, ref, loc.subpath, expectedCommitSHA)
	default:
		return parsedGitPluginBundle{}, ErrValidation{Field: "url", Message: "unsupported git provider"}
	}
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	return parseFetchedGitPlugin(loc, ref, commitSHA, files)
}

func fetchGitHubOrGiteaPlugin(ctx context.Context, client *http.Client, repoBase, ref, subpath, expectedCommitSHA, accept string) (string, string, []PluginFileInput, error) {
	if ref == "" {
		var repo struct {
			DefaultBranch string `json:"default_branch"`
		}
		if err := gitAPIJSONGet(ctx, client, repoBase, accept, 1<<20, &repo); err != nil {
			return "", "", nil, err
		}
		if repo.DefaultBranch == "" || validateGitPluginRef(repo.DefaultBranch) != nil {
			return "", "", nil, ErrValidation{Field: "url", Message: "repository has no valid default branch"}
		}
		ref = repo.DefaultBranch
	}
	var commit struct {
		SHA string `json:"sha"`
	}
	if err := gitAPIJSONGet(ctx, client, repoBase+"/commits/"+url.PathEscape(ref), accept, 1<<20, &commit); err != nil {
		return "", "", nil, err
	}
	if !gitPluginCommitSHA.MatchString(commit.SHA) {
		return "", "", nil, ErrValidation{Field: "url", Message: "git host returned an invalid commit SHA"}
	}
	if expectedCommitSHA != "" && !strings.EqualFold(commit.SHA, expectedCommitSHA) {
		return "", "", nil, ErrValidation{
			Field:   "expected_commit_sha",
			Message: fmt.Sprintf("upstream ref %q resolved to commit %s, expected %s; preview again before applying", ref, commit.SHA, expectedCommitSHA),
		}
	}
	var tree struct {
		Truncated bool `json:"truncated"`
		Tree      []struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
			Size *int64 `json:"size"`
		} `json:"tree"`
	}
	if err := gitAPIJSONGet(ctx, client, repoBase+"/git/trees/"+commit.SHA+"?recursive=1", accept, 16<<20, &tree); err != nil {
		return "", "", nil, err
	}
	if tree.Truncated {
		return "", "", nil, ErrValidation{Field: "url", Message: "repository tree is too large and was truncated"}
	}

	paths := make(map[string]skillPathEntry)
	type blobEntry struct {
		relPath string
		sha     string
		size    int64
	}
	var blobs []blobEntry
	var totalDeclared int64
	for _, entry := range tree.Tree {
		rel := entry.Path
		if subpath != "" {
			if rel == subpath || strings.HasPrefix(subpath, rel+"/") {
				if entry.Type != "tree" {
					return "", "", nil, ErrValidation{Field: "url", Message: "subpath does not refer to a directory"}
				}
				continue
			}
			if !strings.HasPrefix(rel, subpath+"/") {
				continue
			}
			rel = strings.TrimPrefix(rel, subpath+"/")
		}
		if err := validateSkillPath(rel); err != nil {
			return "", "", nil, err
		}
		isDir := entry.Type == "tree" || entry.Mode == "040000"
		if err := addSkillPath(paths, rel, isDir); err != nil {
			return "", "", nil, err
		}
		if isDir {
			continue
		}
		if entry.Type != "blob" || (entry.Mode != "" && entry.Mode != "100644" && entry.Mode != "100755") {
			return "", "", nil, ErrValidation{Field: "files", Message: "plugin repository may only contain regular files"}
		}
		if !gitPluginCommitSHA.MatchString(entry.SHA) {
			return "", "", nil, ErrValidation{Field: "files", Message: "invalid blob SHA in repository tree"}
		}
		size := int64(MaxPluginFileBytes)
		if entry.Size != nil {
			if *entry.Size < 0 || *entry.Size > MaxPluginFileBytes {
				return "", "", nil, ErrValidation{Field: "files", Message: "plugin file exceeds 512 KiB limit"}
			}
			size = *entry.Size
			totalDeclared += size
			if totalDeclared > MaxPluginTotalBytes {
				return "", "", nil, ErrValidation{Field: "files", Message: "plugin files exceed 4 MiB total"}
			}
		}
		if len(blobs) >= MaxPluginFiles {
			return "", "", nil, ErrValidation{Field: "files", Message: "at most 64 plugin files are allowed"}
		}
		blobs = append(blobs, blobEntry{relPath: rel, sha: entry.SHA, size: size})
	}
	if len(blobs) == 0 {
		return "", "", nil, ErrValidation{Field: "url", Message: "no plugin files found at repository path"}
	}

	files := make([]PluginFileInput, 0, len(blobs))
	totalActual := 0
	for _, b := range blobs {
		var blob struct {
			Encoding string `json:"encoding"`
			Content  string `json:"content"`
		}
		limit := 2*b.size + (32 << 10)
		if err := gitAPIJSONGet(ctx, client, repoBase+"/git/blobs/"+b.sha, accept, limit, &blob); err != nil {
			return "", "", nil, err
		}
		var content []byte
		switch blob.Encoding {
		case "base64":
			cleaned := strings.ReplaceAll(strings.ReplaceAll(blob.Content, "\n", ""), "\r", "")
			var err error
			content, err = base64.StdEncoding.DecodeString(cleaned)
			if err != nil {
				return "", "", nil, ErrValidation{Field: "files", Message: "invalid base64 blob content"}
			}
		case "", "utf-8":
			content = []byte(blob.Content)
		default:
			return "", "", nil, ErrValidation{Field: "files", Message: "unsupported git blob encoding"}
		}
		if len(content) > MaxPluginFileBytes || !utf8.Valid(content) || strings.ContainsRune(string(content), 0) {
			return "", "", nil, ErrValidation{Field: "files", Message: "plugin file must be UTF-8 text without NUL bytes and at most 512 KiB"}
		}
		totalActual += len(content)
		if totalActual > MaxPluginTotalBytes {
			return "", "", nil, ErrValidation{Field: "files", Message: "plugin files exceed 4 MiB total"}
		}
		files = append(files, PluginFileInput{RelPath: b.relPath, Content: string(content)})
	}
	return ref, commit.SHA, files, nil
}

func fetchGitLabPlugin(ctx context.Context, client *http.Client, apiBase, projectPath, ref, subpath, expectedCommitSHA string) (string, string, []PluginFileInput, error) {
	projBase := apiBase + "/projects/" + url.PathEscape(projectPath)
	if ref == "" {
		var proj struct {
			DefaultBranch string `json:"default_branch"`
		}
		if err := gitAPIJSONGet(ctx, client, projBase, "application/json", 1<<20, &proj); err != nil {
			return "", "", nil, err
		}
		if proj.DefaultBranch == "" || validateGitPluginRef(proj.DefaultBranch) != nil {
			return "", "", nil, ErrValidation{Field: "url", Message: "GitLab project has no valid default branch"}
		}
		ref = proj.DefaultBranch
	}
	var commit struct {
		ID string `json:"id"`
	}
	if err := gitAPIJSONGet(ctx, client, projBase+"/repository/commits/"+url.PathEscape(ref), "application/json", 1<<20, &commit); err != nil {
		return "", "", nil, err
	}
	if !gitPluginCommitSHA.MatchString(commit.ID) {
		return "", "", nil, ErrValidation{Field: "url", Message: "GitLab returned an invalid commit SHA"}
	}
	if expectedCommitSHA != "" && !strings.EqualFold(commit.ID, expectedCommitSHA) {
		return "", "", nil, ErrValidation{
			Field:   "expected_commit_sha",
			Message: fmt.Sprintf("upstream ref %q resolved to commit %s, expected %s; preview again before applying", ref, commit.ID, expectedCommitSHA),
		}
	}

	const maxGitLabTreePages = 10
	baseTreeEndpoint := projBase + "/repository/tree?recursive=true&per_page=100&ref=" + url.QueryEscape(commit.ID)
	if subpath != "" {
		baseTreeEndpoint += "&path=" + url.QueryEscape(subpath)
	}

	paths := make(map[string]skillPathEntry)
	type fileRef struct {
		fullPath string
		relPath  string
	}
	var fileRefs []fileRef
	visitedPages := make(map[string]struct{}, maxGitLabTreePages)
	nextPage := "1"
	for pageCount := 0; nextPage != ""; pageCount++ {
		if pageCount >= maxGitLabTreePages {
			return "", "", nil, ErrValidation{Field: "url", Message: "repository tree is too large and exceeds pagination limit"}
		}
		if _, dup := visitedPages[nextPage]; dup {
			return "", "", nil, ErrValidation{Field: "url", Message: "GitLab API returned a repeating pagination cursor"}
		}
		visitedPages[nextPage] = struct{}{}
		treeEndpoint := baseTreeEndpoint
		if nextPage != "1" {
			treeEndpoint += "&page=" + url.QueryEscape(nextPage)
		}
		var entries []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			Mode string `json:"mode"`
		}
		headers, err := gitAPIJSONGetWithHeaders(ctx, client, treeEndpoint, "application/json", 8<<20, &entries)
		if err != nil {
			return "", "", nil, err
		}
		for _, entry := range entries {
			rel := entry.Path
			if subpath != "" {
				if !strings.HasPrefix(rel, subpath+"/") {
					continue
				}
				rel = strings.TrimPrefix(rel, subpath+"/")
			}
			if err := validateSkillPath(rel); err != nil {
				return "", "", nil, err
			}
			isDir := entry.Type == "tree" || entry.Mode == "040000"
			if err := addSkillPath(paths, rel, isDir); err != nil {
				return "", "", nil, err
			}
			if isDir {
				continue
			}
			if entry.Type != "blob" || (entry.Mode != "" && entry.Mode != "100644" && entry.Mode != "100755") {
				return "", "", nil, ErrValidation{Field: "files", Message: "plugin repository may only contain regular files"}
			}
			if len(fileRefs) >= MaxPluginFiles {
				return "", "", nil, ErrValidation{Field: "files", Message: "at most 64 plugin files are allowed"}
			}
			fileRefs = append(fileRefs, fileRef{fullPath: entry.Path, relPath: rel})
		}
		nextPage = strings.TrimSpace(headers.Get("X-Next-Page"))
	}
	if len(fileRefs) == 0 {
		return "", "", nil, ErrValidation{Field: "url", Message: "no plugin files found at repository path"}
	}

	files := make([]PluginFileInput, 0, len(fileRefs))
	totalActual := 0
	for _, fr := range fileRefs {
		var fileResp struct {
			Encoding string `json:"encoding"`
			Content  string `json:"content"`
		}
		endpoint := projBase + "/repository/files/" + url.PathEscape(fr.fullPath) + "?ref=" + url.QueryEscape(commit.ID)
		if err := gitAPIJSONGet(ctx, client, endpoint, "application/json", 2*MaxPluginFileBytes+(32<<10), &fileResp); err != nil {
			return "", "", nil, err
		}
		var content []byte
		switch fileResp.Encoding {
		case "base64":
			cleaned := strings.ReplaceAll(strings.ReplaceAll(fileResp.Content, "\n", ""), "\r", "")
			var err error
			content, err = base64.StdEncoding.DecodeString(cleaned)
			if err != nil {
				return "", "", nil, ErrValidation{Field: "files", Message: "invalid base64 file content"}
			}
		case "", "text":
			content = []byte(fileResp.Content)
		default:
			return "", "", nil, ErrValidation{Field: "files", Message: "unsupported GitLab file encoding"}
		}
		if len(content) > MaxPluginFileBytes || !utf8.Valid(content) || strings.ContainsRune(string(content), 0) {
			return "", "", nil, ErrValidation{Field: "files", Message: "plugin file must be UTF-8 text without NUL bytes and at most 512 KiB"}
		}
		totalActual += len(content)
		if totalActual > MaxPluginTotalBytes {
			return "", "", nil, ErrValidation{Field: "files", Message: "plugin files exceed 4 MiB total"}
		}
		files = append(files, PluginFileInput{RelPath: fr.relPath, Content: string(content)})
	}
	return ref, commit.ID, files, nil
}

func sanitizeDerivedPluginName(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
		if b.Len() >= 64 {
			break
		}
	}
	out := strings.TrimLeft(b.String(), "._-")
	if out == "" {
		return "git-plugin"
	}
	return out
}

func countHooksFromJSON(raw []byte) int {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || len(root) == 0 {
		return 0
	}
	hooksMap := root
	if nested, ok := root["hooks"].(map[string]any); ok {
		hooksMap = nested
	}
	count := 0
	for _, v := range hooksMap {
		arr, ok := v.([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			if obj, ok := item.(map[string]any); ok {
				if inner, ok := obj["hooks"].([]any); ok {
					count += len(inner)
					continue
				}
			}
			count++
		}
	}
	return count
}

func normalizeManifestMCPPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "://") ||
		strings.ContainsAny(p, "\\\x00") || strings.ContainsFunc(p, unicode.IsControl) {
		return "", ErrValidation{Field: "manifest_json", Message: "manifest mcpServers path must be a relative file path inside the plugin"}
	}
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	if p == "" || p == "." || p == ".." {
		return "", ErrValidation{Field: "manifest_json", Message: "manifest mcpServers path must be a relative file path inside the plugin"}
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrValidation{Field: "manifest_json", Message: "manifest mcpServers path must not contain path traversal segments"}
		}
	}
	if err := validateSkillPath(p); err != nil {
		return "", ErrValidation{Field: "manifest_json", Message: "manifest mcpServers path must be a valid relative plugin file path"}
	}
	return p, nil
}

func extractMCPServerMap(raw []byte, field string, allowEnvelope bool) (map[string]map[string]any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" {
		return map[string]map[string]any{}, nil
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil || root == nil {
		return nil, ErrValidation{Field: field, Message: field + " must be a JSON object"}
	}
	serversObj := root
	if allowEnvelope {
		if nestedRaw, exists := root["mcpServers"]; exists {
			nested, ok := nestedRaw.(map[string]any)
			if !ok || nested == nil {
				return nil, ErrValidation{Field: field, Message: "mcpServers must be a JSON object"}
			}
			serversObj = nested
		}
	}
	out := make(map[string]map[string]any, len(serversObj))
	for name, val := range serversObj {
		if strings.TrimSpace(name) == "" {
			return nil, ErrValidation{Field: field, Message: "MCP server name must not be empty"}
		}
		cfg, ok := val.(map[string]any)
		if !ok || cfg == nil {
			return nil, ErrValidation{Field: field, Message: fmt.Sprintf("MCP server %q must be a JSON object", name)}
		}
		out[name] = cfg
	}
	return out, nil
}

func loadManifestMCPFile(rawPath string, filesByPath map[string]string, dst map[string]map[string]any) error {
	cleanPath, err := normalizeManifestMCPPath(rawPath)
	if err != nil {
		return err
	}
	content, ok := filesByPath[cleanPath]
	if !ok {
		return ErrValidation{Field: "manifest_json", Message: fmt.Sprintf("manifest mcpServers references missing file %q", cleanPath)}
	}
	normBytes, err := normalizeJSONObject(json.RawMessage(content), "mcp_json")
	if err != nil {
		return err
	}
	servers, err := extractMCPServerMap(normBytes, "mcp_json", true)
	if err != nil {
		return err
	}
	maps.Copy(dst, servers)
	return nil
}

func mergeManifestMCPServers(manifestBytes []byte, filesByPath map[string]string, dst map[string]map[string]any) error {
	if len(manifestBytes) == 0 {
		return nil
	}
	var manifestObj map[string]json.RawMessage
	if err := json.Unmarshal(manifestBytes, &manifestObj); err != nil || manifestObj == nil {
		return nil
	}
	rawVal, hasMCP := manifestObj["mcpServers"]
	if !hasMCP {
		return nil
	}
	trimmed := bytes.TrimSpace(rawVal)
	if len(trimmed) == 0 {
		return ErrValidation{Field: "manifest_json", Message: "manifest mcpServers must be a JSON object, relative file path, or array of relative file paths"}
	}
	switch trimmed[0] {
	case '{':
		servers, err := extractMCPServerMap(trimmed, "manifest_json", false)
		if err != nil {
			return err
		}
		maps.Copy(dst, servers)
		return nil
	case '"':
		var relPath string
		if err := json.Unmarshal(trimmed, &relPath); err != nil {
			return ErrValidation{Field: "manifest_json", Message: "invalid manifest mcpServers file path"}
		}
		return loadManifestMCPFile(relPath, filesByPath, dst)
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return ErrValidation{Field: "manifest_json", Message: "invalid manifest mcpServers path array"}
		}
		for _, item := range items {
			ti := bytes.TrimSpace(item)
			if len(ti) == 0 || ti[0] != '"' {
				return ErrValidation{Field: "manifest_json", Message: "manifest mcpServers array must contain only relative file path strings"}
			}
			var relPath string
			if err := json.Unmarshal(ti, &relPath); err != nil {
				return ErrValidation{Field: "manifest_json", Message: "invalid path in manifest mcpServers array"}
			}
			if err := loadManifestMCPFile(relPath, filesByPath, dst); err != nil {
				return err
			}
		}
		return nil
	default:
		return ErrValidation{Field: "manifest_json", Message: "manifest mcpServers must be a JSON object, relative file path, or array of relative file paths"}
	}
}

func buildMCPServerPreviews(serversObj map[string]map[string]any) []GitPluginMCPServerPreview {
	if len(serversObj) == 0 {
		return []GitPluginMCPServerPreview{}
	}
	names := make([]string, 0, len(serversObj))
	for name := range serversObj {
		names = append(names, name)
	}
	slices.Sort(names)

	servers := make([]GitPluginMCPServerPreview, 0, len(names))
	for _, name := range names {
		cfg := serversObj[name]
		transport, _ := cfg["transport"].(string)
		if transport == "" {
			transport, _ = cfg["type"].(string)
		}
		cmd, _ := cfg["command"].(string)
		endpoint, _ := cfg["url"].(string)
		if transport == "" {
			if endpoint != "" {
				transport = "http"
			} else {
				transport = "stdio"
			}
		}
		target := cmd
		if target == "" {
			target = endpoint
		}
		servers = append(servers, GitPluginMCPServerPreview{
			Name:         name,
			Transport:    transport,
			CommandOrURL: target,
		})
	}
	return servers
}

func parseFetchedGitPlugin(loc gitPluginLocation, ref, commitSHA string, files []PluginFileInput) (parsedGitPluginBundle, error) {
	slices.SortFunc(files, func(a, b PluginFileInput) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	if err := validatePluginFiles(files); err != nil {
		return parsedGitPluginBundle{}, err
	}

	var manifestRaw, hooksRaw, mcpRaw json.RawMessage
	skillCount := 0
	filePreviews := make([]GitPluginFilePreview, 0, len(files))
	filesByPath := make(map[string]string, len(files))
	for _, f := range files {
		filesByPath[f.RelPath] = f.Content
		filePreviews = append(filePreviews, GitPluginFilePreview{
			RelPath:   f.RelPath,
			SizeBytes: len(f.Content),
		})
		switch f.RelPath {
		case ".claude-plugin/plugin.json":
			manifestRaw = json.RawMessage(f.Content)
		case "hooks/hooks.json":
			hooksRaw = json.RawMessage(f.Content)
		case ".mcp.json":
			mcpRaw = json.RawMessage(f.Content)
		}
		if path.Base(f.RelPath) == "SKILL.md" {
			skillCount++
		}
	}

	fallbackName := loc.repo
	if loc.subpath != "" {
		fallbackName = path.Base(loc.subpath)
	}
	name := sanitizeDerivedPluginName(fallbackName)
	version := "1.0.0"
	description := ""

	var manifestBytes []byte
	var err error
	if len(manifestRaw) > 0 {
		manifestBytes, err = normalizeJSONObject(manifestRaw, "manifest_json")
		if err != nil {
			return parsedGitPluginBundle{}, err
		}
		var meta struct {
			Name        string `json:"name"`
			Version     string `json:"version"`
			Description string `json:"description"`
		}
		if err := json.Unmarshal(manifestBytes, &meta); err != nil {
			return parsedGitPluginBundle{}, ErrValidation{Field: "manifest_json", Message: "invalid .claude-plugin/plugin.json"}
		}
		if strings.TrimSpace(meta.Name) != "" {
			name = meta.Name
		}
		if strings.TrimSpace(meta.Version) != "" {
			version = meta.Version
		}
		description = meta.Description
	}

	name, err = validatePluginName(name)
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	version, err = validatePluginVersion(version)
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	description, err = validatePluginDescription(description)
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	if len(manifestBytes) == 0 {
		manifestBytes, _ = json.Marshal(map[string]string{
			"name":        name,
			"version":     version,
			"description": description,
		})
	}

	hooksBytes, err := normalizeJSONObject(hooksRaw, "hooks_json")
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	rootMCPBytes, err := normalizeJSONObject(mcpRaw, "mcp_json")
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	mergedMCP, err := extractMCPServerMap(rootMCPBytes, "mcp_json", true)
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	if err := mergeManifestMCPServers(manifestBytes, filesByPath, mergedMCP); err != nil {
		return parsedGitPluginBundle{}, err
	}
	mcpServers := buildMCPServerPreviews(mergedMCP)
	mcpBytes := []byte("{}")
	if len(mergedMCP) > 0 {
		mcpBytes, err = json.Marshal(map[string]any{"mcpServers": mergedMCP})
		if err != nil {
			return parsedGitPluginBundle{}, fmt.Errorf("encode merged mcp servers: %w", err)
		}
		if len(mcpBytes) > 256<<10 {
			return parsedGitPluginBundle{}, ErrValidation{Field: "mcp_json", Message: "mcp_json exceeds 256 KiB limit"}
		}
	}
	hookCount := countHooksFromJSON(hooksBytes)

	ui, err := pluginUIFromFiles(files)
	if err != nil {
		return parsedGitPluginBundle{}, err
	}
	preview := PreviewGitPluginResult{
		UI:               ui.UI,
		PagesChanged:     ui.Pages != 0,
		Name:             name,
		Version:          version,
		Description:      description,
		SourceURL:        loc.canonical,
		SourceRef:        ref,
		SourceSubpath:    loc.subpath,
		SourceCommitSHA:  commitSHA,
		SkillCount:       skillCount,
		HookCount:        hookCount,
		HooksJSON:        json.RawMessage(cmp.Or(string(hooksBytes), "{}")),
		MCPCount:         len(mcpServers),
		MCPServers:       mcpServers,
		RequiresMCPTrust: len(mcpServers) > 0,
		Files:            filePreviews,
	}
	return parsedGitPluginBundle{
		Preview:      preview,
		ManifestJSON: manifestBytes,
		HooksJSON:    hooksBytes,
		MCPJSON:      mcpBytes,
		Files:        files,
		Pages:        ui,
	}, nil
}

func (s *PluginService) PreviewFromGit(ctx context.Context, wsID uuid.UUID, in PreviewGitPluginInput) (PreviewGitPluginResult, error) {
	bundle, err := s.fetchGitPlugin(ctx, in.URL, in.Ref, "")
	if err != nil {
		return PreviewGitPluginResult{}, err
	}
	if in.PluginID != nil {
		changed, err := s.q.PluginPagesChanged(ctx, db.PluginPagesChangedParams{WorkspaceID: wsID, ID: *in.PluginID, IncomingUi: bundle.Preview.UI})
		if err != nil {
			return PreviewGitPluginResult{}, pluginWriteError("compare pages for sync preview", err)
		}
		bundle.Preview.PagesChanged = changed
	}
	bundle.Preview.PageWarnings, err = s.pageWarnings(ctx, s.q, wsID, bundle.Pages)
	if err != nil {
		return PreviewGitPluginResult{}, err
	}
	return bundle.Preview, nil
}

func (s *PluginService) InstallFromGit(ctx context.Context, wsID, actorID uuid.UUID, in InstallGitPluginInput) (PluginDetail, error) {
	if strings.TrimSpace(in.ExpectedCommitSHA) == "" {
		return PluginDetail{}, ErrValidation{Field: "expected_commit_sha", Message: "expected_commit_sha from preview is required"}
	}
	bundle, err := s.fetchGitPlugin(ctx, in.URL, in.Ref, in.ExpectedCommitSHA)
	if err != nil {
		return PluginDetail{}, err
	}
	if bundle.Preview.RequiresMCPTrust && !in.TrustMCP {
		return PluginDetail{}, ErrValidation{Field: "trust_mcp", Message: "explicit MCP trust confirmation is required"}
	}
	if bundle.Preview.PagesChanged && !in.ConfirmPages {
		return PluginDetail{}, ErrValidation{Field: "confirm_pages", Message: "confirm the pages shown in the installation preview"}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := s.now()
	var detail PluginDetail
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.CreatePlugin(ctx, db.CreatePluginParams{
			WorkspaceID:  wsID,
			Name:         bundle.Preview.Name,
			Version:      bundle.Preview.Version,
			Description:  bundle.Preview.Description,
			SourceKind:   "git",
			TemplateKey:  "",
			Enabled:      enabled,
			AutoBind:     in.AutoBind,
			ManifestJson: bundle.ManifestJSON,
			HooksJson:    bundle.HooksJSON,
			McpJson:      bundle.MCPJSON,
			UiJson:       bundle.Preview.UI,
			CreatedBy:    actorID,
			CreatedAt:    now,
		})
		if err != nil {
			return pluginWriteError("create git plugin", err)
		}
		row, err = q.UpdatePluginGitSource(ctx, db.UpdatePluginGitSourceParams{
			SourceUrl:       bundle.Preview.SourceURL,
			SourceRef:       bundle.Preview.SourceRef,
			SourceSubpath:   bundle.Preview.SourceSubpath,
			SourceCommitSha: bundle.Preview.SourceCommitSHA,
			UpdatedAt:       now,
			WorkspaceID:     wsID,
			ID:              row.ID,
		})
		if err != nil {
			return pluginWriteError("save git plugin source", err)
		}
		savedFiles := make([]db.PluginFile, 0, len(bundle.Files))
		for _, f := range bundle.Files {
			pf, err := q.UpsertPluginFile(ctx, db.UpsertPluginFileParams{
				WorkspaceID: wsID,
				PluginID:    row.ID,
				RelPath:     f.RelPath,
				Content:     f.Content,
				SizeBytes:   int32(len(f.Content)),
				CreatedAt:   now,
			})
			if err != nil {
				return fmt.Errorf("insert git plugin file: %w", err)
			}
			savedFiles = append(savedFiles, pf)
		}
		detail = pluginDetailFromRows(row, savedFiles)
		return nil
	})
	return detail, err
}

func (s *PluginService) SyncFromGit(ctx context.Context, wsID, id uuid.UUID, in SyncGitPluginInput) (PluginDetail, error) {
	if strings.TrimSpace(in.ExpectedCommitSHA) == "" {
		return PluginDetail{}, ErrValidation{Field: "expected_commit_sha", Message: "expected_commit_sha from preview is required"}
	}
	existing, err := s.q.GetPlugin(ctx, db.GetPluginParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return PluginDetail{}, pluginWriteError("read plugin for git sync", err)
	}
	if existing.SourceKind != "git" || existing.SourceUrl == "" {
		return PluginDetail{}, ErrValidation{Field: "source_kind", Message: "only git plugins can be synced"}
	}
	bundle, err := s.fetchGitPlugin(ctx, existing.SourceUrl, existing.SourceRef, in.ExpectedCommitSHA)
	if err != nil {
		return PluginDetail{}, err
	}
	if bundle.Preview.RequiresMCPTrust && !in.TrustMCP {
		return PluginDetail{}, ErrValidation{Field: "trust_mcp", Message: "explicit MCP trust confirmation is required"}
	}

	var detail PluginDetail
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := q.LockPluginForWrite(ctx, db.LockPluginForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return pluginWriteError("lock plugin for git sync", err)
		}
		if locked.SourceKind != "git" || locked.SourceUrl == "" {
			return ErrValidation{Field: "source_kind", Message: "only git plugins can be synced"}
		}
		if !in.ConfirmPages {
			changed, err := q.PluginPagesChanged(ctx, db.PluginPagesChangedParams{WorkspaceID: wsID, ID: id, IncomingUi: bundle.Preview.UI})
			if err != nil {
				return pluginWriteError("compare pages for git sync", err)
			}
			if changed {
				return ErrValidation{Field: "confirm_pages", Message: "confirm the page changes shown in the sync preview"}
			}
		}
		now := s.now()
		updated, err := q.UpdatePlugin(ctx, db.UpdatePluginParams{
			Name:         locked.Name,
			Version:      bundle.Preview.Version,
			Description:  bundle.Preview.Description,
			Enabled:      locked.Enabled,
			AutoBind:     locked.AutoBind,
			ManifestJson: bundle.ManifestJSON,
			HooksJson:    bundle.HooksJSON,
			McpJson:      bundle.MCPJSON,
			UiJson:       bundle.Preview.UI,
			UpdatedAt:    now,
			WorkspaceID:  wsID,
			ID:           id,
		})
		if err != nil {
			return pluginWriteError("update git plugin", err)
		}
		updated, err = q.UpdatePluginGitSource(ctx, db.UpdatePluginGitSourceParams{
			SourceUrl:       bundle.Preview.SourceURL,
			SourceRef:       bundle.Preview.SourceRef,
			SourceSubpath:   bundle.Preview.SourceSubpath,
			SourceCommitSha: bundle.Preview.SourceCommitSHA,
			UpdatedAt:       now,
			WorkspaceID:     wsID,
			ID:              id,
		})
		if err != nil {
			return pluginWriteError("update git plugin source", err)
		}
		if err := q.DeletePluginFiles(ctx, db.DeletePluginFilesParams{WorkspaceID: wsID, PluginID: id}); err != nil {
			return fmt.Errorf("clear plugin files for git sync: %w", err)
		}
		savedFiles := make([]db.PluginFile, 0, len(bundle.Files))
		for _, f := range bundle.Files {
			pf, err := q.UpsertPluginFile(ctx, db.UpsertPluginFileParams{
				WorkspaceID: wsID,
				PluginID:    id,
				RelPath:     f.RelPath,
				Content:     f.Content,
				SizeBytes:   int32(len(f.Content)),
				CreatedAt:   now,
			})
			if err != nil {
				return fmt.Errorf("upsert plugin file for git sync: %w", err)
			}
			savedFiles = append(savedFiles, pf)
		}
		detail = pluginDetailFromRows(updated, savedFiles)
		return nil
	})
	return detail, err
}
