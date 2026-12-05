package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

var (
	githubRepoPart = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
	githubSHA      = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

type githubSkillLocation struct {
	repo, ref, dir string
}

func parseGitHubSkillURL(raw string) (githubSkillLocation, error) {
	invalid := ErrValidation{Field: "url", Message: "expected an HTTPS github.com repository or tree URL"}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return githubSkillLocation{}, invalid
	}
	parts := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if len(parts) < 2 || len(parts) == 3 {
		return githubSkillLocation{}, invalid
	}
	for i, part := range parts {
		decoded, err := url.PathUnescape(part)
		if err != nil || validateSkillPath(decoded) != nil || (i != 3 && strings.Contains(decoded, "/")) {
			return githubSkillLocation{}, invalid
		}
		parts[i] = decoded
	}
	if !githubRepoPart.MatchString(parts[0]) || !githubRepoPart.MatchString(parts[1]) {
		return githubSkillLocation{}, invalid
	}
	result := githubSkillLocation{repo: "/repos/" + parts[0] + "/" + parts[1]}
	if len(parts) > 2 {
		if parts[2] != "tree" {
			return githubSkillLocation{}, invalid
		}
		result.ref = parts[3]
		result.dir = strings.Join(parts[4:], "/")
	}
	return result, nil
}

type githubSkillFetcher struct {
	base   string
	client *http.Client
}

func (s *SkillService) githubFetcher() githubSkillFetcher {
	base := strings.TrimRight(s.GitHubAPIBase, "/")
	if base == "" {
		base = "https://api.github.com"
	}
	client := http.Client{Timeout: 15 * time.Second}
	if s.GitHubHTTPClient != nil {
		client = *s.GitHubHTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return githubSkillFetcher{base: base, client: &client}
}

func (f githubSkillFetcher) get(ctx context.Context, endpoint string, limit int64, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.base+endpoint, nil)
	if err != nil {
		return fmt.Errorf("construct GitHub API request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := f.client.Do(req)
	if err != nil {
		return ErrValidation{Field: "url", Message: "could not reach the GitHub API"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrValidation{Field: "url", Message: fmt.Sprintf("GitHub API returned HTTP %d", resp.StatusCode)}
	}
	raw, err := readSkillBytes(resp.Body, limit, "url")
	if err != nil {
		return ErrValidation{Field: "url", Message: "could not read a bounded GitHub API response"}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return ErrValidation{Field: "url", Message: "invalid GitHub API response"}
	}
	return nil
}

type githubSkillEntry struct {
	Path string
	Mode string
	Type string
	SHA  string
	Size *int64
}

func (s *SkillService) fetchGitHubSkill(ctx context.Context, sourceURL, sourceRef string) (SkillImportBundle, error) {
	location, err := parseGitHubSkillURL(sourceURL)
	if err != nil {
		return SkillImportBundle{}, err
	}
	fetcher := s.githubFetcher()
	ref := sourceRef
	if ref == "" {
		ref = location.ref
	}
	if ref == "" {
		var repo struct {
			DefaultBranch string `json:"default_branch"`
		}
		if err := fetcher.get(ctx, location.repo, 1<<20, &repo); err != nil {
			return SkillImportBundle{}, err
		}
		if validateSkillPath(repo.DefaultBranch) != nil {
			return SkillImportBundle{}, ErrValidation{Field: "url", Message: "GitHub repository has no valid default branch"}
		}
		ref = repo.DefaultBranch
	}

	var commit struct{ SHA string }
	if err := fetcher.get(ctx, location.repo+"/commits/"+url.PathEscape(ref), 1<<20, &commit); err != nil {
		return SkillImportBundle{}, err
	}
	if !githubSHA.MatchString(commit.SHA) {
		return SkillImportBundle{}, ErrValidation{Field: "url", Message: "GitHub returned an invalid commit SHA"}
	}
	var tree struct {
		Truncated bool
		Tree      []githubSkillEntry
	}
	if err := fetcher.get(ctx, location.repo+"/git/trees/"+commit.SHA+"?recursive=1", 16<<20, &tree); err != nil {
		return SkillImportBundle{}, err
	}
	if tree.Truncated {
		return SkillImportBundle{}, ErrValidation{Field: "url", Message: "GitHub repository tree is truncated"}
	}
	entries, err := githubSkillFiles(tree.Tree, location.dir)
	if err != nil {
		return SkillImportBundle{}, err
	}

	bundle := SkillImportBundle{SourceKind: "github", SourceURL: sourceURL, SourceRef: ref}
	for _, entry := range entries {
		var blob struct {
			Encoding string
			Content  string
		}
		// The base64 payload is bounded before JSON decoding, then the decoded
		// stream is capped using the size checked in the pinned commit tree.
		limit := 2*(*entry.Size) + (16 << 10)
		if err := fetcher.get(ctx, location.repo+"/git/blobs/"+entry.SHA, limit, &blob); err != nil {
			return SkillImportBundle{}, err
		}
		if blob.Encoding != "base64" {
			return SkillImportBundle{}, ErrValidation{Field: "url", Message: "GitHub blob is not base64 encoded"}
		}
		r := base64.NewDecoder(base64.StdEncoding, strings.NewReader(blob.Content))
		content, err := readSkillBytes(r, *entry.Size, "files")
		if err != nil || int64(len(content)) != *entry.Size {
			return SkillImportBundle{}, ErrValidation{Field: "files", Message: "GitHub blob does not match its declared size or encoding"}
		}
		if err := skillText("files", string(content)); err != nil {
			return SkillImportBundle{}, err
		}
		if entry.Path == "SKILL.md" {
			bundle.Content = string(content)
		} else {
			bundle.Files = append(bundle.Files, SkillFileInput{RelPath: entry.Path, Content: string(content)})
		}
	}
	if err := completeImportedSkill(&bundle); err != nil {
		return SkillImportBundle{}, err
	}
	return bundle, nil
}

func githubSkillFiles(tree []githubSkillEntry, dir string) ([]githubSkillEntry, error) {
	invalid := ErrValidation{Field: "url", Message: "GitHub skill must contain SKILL.md and only regular files within the bundle limits"}
	paths := make(map[string]skillPathEntry)
	var files []githubSkillEntry
	var supportingSize int64
	hasSkill := false
	for _, entry := range tree {
		if dir != "" {
			if entry.Path == dir || strings.HasPrefix(dir, entry.Path+"/") {
				if entry.Type != "tree" || entry.Mode != "040000" {
					return nil, invalid
				}
				continue
			}
			if !strings.HasPrefix(entry.Path, dir+"/") {
				continue
			}
			entry.Path = strings.TrimPrefix(entry.Path, dir+"/")
		}
		if err := validateSkillPath(entry.Path); err != nil {
			return nil, err
		}
		isDir := entry.Type == "tree" && entry.Mode == "040000"
		if err := addSkillPath(paths, entry.Path, isDir); err != nil {
			return nil, err
		}
		if isDir {
			continue
		}
		if entry.Type != "blob" || (entry.Mode != "100644" && entry.Mode != "100755") ||
			!githubSHA.MatchString(entry.SHA) || entry.Size == nil || *entry.Size < 0 || *entry.Size > MaxSkillFileBytes ||
			len(files) == MaxSkillFiles+1 {
			return nil, invalid
		}
		if entry.Path == "SKILL.md" {
			hasSkill = true
		} else {
			supportingSize += *entry.Size
			if supportingSize > MaxSkillSupportingBytes {
				return nil, invalid
			}
		}
		files = append(files, entry)
	}
	if !hasSkill {
		return nil, invalid
	}
	return files, nil
}

func (s *SkillService) ImportFromGitHub(ctx context.Context, wsID, actorID uuid.UUID, sourceURL, onConflict string) (ImportSkillResult, error) {
	if err := checkSkillConflictPolicy(onConflict); err != nil {
		return ImportSkillResult{}, err
	}
	bundle, err := s.fetchGitHubSkill(ctx, sourceURL, "")
	if err != nil {
		return ImportSkillResult{}, err
	}
	return s.ImportBundle(ctx, wsID, actorID, bundle, onConflict)
}

func (s *SkillService) RefreshFromGitHub(ctx context.Context, wsID, id uuid.UUID) (SkillDetail, error) {
	original, err := s.q.GetSkill(ctx, db.GetSkillParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return SkillDetail{}, skillNotFound(err)
	}
	if original.SourceKind != "github" {
		return SkillDetail{}, ErrValidation{Field: "source_kind", Message: "only GitHub skills can be refreshed"}
	}
	bundle, err := s.fetchGitHubSkill(ctx, original.SourceUrl, original.SourceRef)
	if err != nil {
		return SkillDetail{}, err
	}
	var detail SkillDetail
	err = s.writeNamedSkill(ctx, wsID, id, func(q *db.Queries, row db.Skill) (string, error) {
		if !original.UpdatedAt.Truncate(time.Microsecond).Equal(row.UpdatedAt) ||
			row.SourceKind != original.SourceKind || row.SourceUrl != original.SourceUrl || row.SourceRef != original.SourceRef {
			return bundle.Name, ErrSkillStaleRevision
		}
		before, err := readSkillSnapshot(ctx, q, row)
		if err != nil {
			return bundle.Name, err
		}
		now := s.now()
		row, err = replaceSkill(ctx, q, row, bundle, now)
		if err != nil {
			return bundle.Name, err
		}
		detail, err = writeSkillFiles(ctx, q, row, bundle.Files, now, &before,
			revisionWrite{source: RevisionSourceRefresh, author: revisionAuthor(ctx, row.CreatedBy), at: now})
		return bundle.Name, err
	})
	return detail, err
}
