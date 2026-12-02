package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrPullRequestNotFound    = errors.New("pull request not found")
	ErrWorkspaceNotFound      = errors.New("workspace not found")
	ErrVCSWebhookUnauthorized = errors.New("invalid VCS webhook signature")
)

type PullRequestView struct {
	ID           uuid.UUID  `json:"id"`
	WorkspaceID  uuid.UUID  `json:"workspace_id"`
	IssueID      uuid.UUID  `json:"issue_id"`
	Provider     string     `json:"provider"`
	RepoFullName string     `json:"repo_full_name"`
	Number       int32      `json:"number"`
	Title        string     `json:"title"`
	URL          string     `json:"url"`
	HeadBranch   string     `json:"head_branch"`
	State        string     `json:"state"`
	CIStatus     string     `json:"ci_status"`
	Additions    int32      `json:"additions"`
	Deletions    int32      `json:"deletions"`
	ChangedFiles int32      `json:"changed_files"`
	LinkSource   string     `json:"link_source"`
	MergedAt     *time.Time `json:"merged_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type LinkPullRequestInput struct {
	URL          string `json:"url"`
	Provider     string `json:"provider"`
	RepoFullName string `json:"repo_full_name"`
	Number       int32  `json:"number"`
	Title        string `json:"title"`
	HeadBranch   string `json:"head_branch"`
	State        string `json:"state"`
	CIStatus     string `json:"ci_status"`
	Additions    int32  `json:"additions"`
	Deletions    int32  `json:"deletions"`
	ChangedFiles int32  `json:"changed_files"`
}

type VCSWebhookResult struct {
	OK           bool     `json:"ok"`
	Ignored      bool     `json:"ignored,omitempty"`
	Provider     string   `json:"provider,omitempty"`
	LinkedIssues []string `json:"linked_issues"`
	Transitioned []string `json:"transitioned,omitempty"`
}

type VCSPRService struct {
	eventSource
	pool      *pgxpool.Pool
	q         *db.Queries
	issues    *IssueService
	inbox     *InboxService
	jwtSecret []byte
	now       func() time.Time
}

func NewVCSPRService(pool *pgxpool.Pool, q *db.Queries, issues *IssueService, inbox *InboxService, jwtSecret []byte, now func() time.Time) *VCSPRService {
	if now == nil {
		now = time.Now
	}
	return &VCSPRService{
		pool:      pool,
		q:         q,
		issues:    issues,
		inbox:     inbox,
		jwtSecret: append([]byte(nil), jwtSecret...),
		now:       now,
	}
}

func toPullRequestView(row db.IssuePullRequest) PullRequestView {
	return PullRequestView{
		ID:           row.ID,
		WorkspaceID:  row.WorkspaceID,
		IssueID:      row.IssueID,
		Provider:     row.Provider,
		RepoFullName: row.RepoFullName,
		Number:       row.Number,
		Title:        row.Title,
		URL:          row.Url,
		HeadBranch:   row.HeadBranch,
		State:        row.State,
		CIStatus:     row.CiStatus,
		Additions:    row.Additions,
		Deletions:    row.Deletions,
		ChangedFiles: row.ChangedFiles,
		LinkSource:   row.LinkSource,
		MergedAt:     pgconv.PtrTimestamptz(row.MergedAt),
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
	}
}

type parsedPRURL struct {
	URL          string
	Provider     string
	RepoFullName string
	Number       int32
}

// ParsePullRequestURL parses GitHub, GitLab, and Gitea pull/merge request URLs.
func ParsePullRequestURL(rawURL string) (parsedPRURL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || len(rawURL) > 2048 || strings.ContainsFunc(rawURL, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return parsedPRURL{}, ErrValidation{Field: "url", Message: "url must be a valid HTTP or HTTPS URL"}
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return parsedPRURL{}, ErrValidation{Field: "url", Message: "url must be an HTTP or HTTPS URL without credentials"}
	}
	host := strings.ToLower(u.Hostname())
	cleanPath := strings.Trim(u.Path, "/")
	parts := strings.Split(cleanPath, "/")
	out := parsedPRURL{URL: rawURL}

	// GitLab: /<group/.../repo>/-/merge_requests/<num> or /<owner>/<repo>/merge_requests/<num>
	for i := 0; i < len(parts); i++ {
		if parts[i] == "merge_requests" && i+1 < len(parts) {
			if n, err := strconv.Atoi(parts[i+1]); err == nil && n > 0 {
				repoParts := parts[:i]
				if len(repoParts) > 0 && repoParts[len(repoParts)-1] == "-" {
					repoParts = repoParts[:len(repoParts)-1]
				}
				out.Provider = "gitlab"
				out.RepoFullName = strings.Join(repoParts, "/")
				out.Number = int32(n)
				return out, nil
			}
		}
	}
	// GitHub: /<owner>/<repo>/pull/<num>
	for i := 0; i < len(parts); i++ {
		if parts[i] == "pull" && i+1 < len(parts) && i >= 2 {
			if n, err := strconv.Atoi(parts[i+1]); err == nil && n > 0 {
				out.Provider = "github"
				out.RepoFullName = strings.Join(parts[:i], "/")
				out.Number = int32(n)
				return out, nil
			}
		}
	}
	// Gitea: /<owner>/<repo>/pulls/<num>
	for i := 0; i < len(parts); i++ {
		if parts[i] == "pulls" && i+1 < len(parts) && i >= 2 {
			if n, err := strconv.Atoi(parts[i+1]); err == nil && n > 0 {
				out.Provider = "gitea"
				out.RepoFullName = strings.Join(parts[:i], "/")
				out.Number = int32(n)
				return out, nil
			}
		}
	}
	switch {
	case strings.Contains(host, "github"):
		out.Provider = "github"
	case strings.Contains(host, "gitlab"):
		out.Provider = "gitlab"
	case strings.Contains(host, "gitea") || strings.Contains(host, "codeberg"):
		out.Provider = "gitea"
	}
	return out, nil
}

func normalizePRState(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "open", nil
	}
	switch s {
	case "open", "draft", "merged", "closed":
		return s, nil
	default:
		return "", ErrValidation{Field: "state", Message: "state must be open, draft, merged or closed"}
	}
}

func normalizePRCIStatus(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "unknown", nil
	}
	switch s {
	case "unknown", "pending", "passed", "failed":
		return s, nil
	default:
		return "", ErrValidation{Field: "ci_status", Message: "ci_status must be unknown, pending, passed or failed"}
	}
}

func (s *VCSPRService) ListByIssue(ctx context.Context, wsID uuid.UUID, issueRef string) ([]PullRequestView, error) {
	ws, err := issueWorkspace(ctx, s.q, wsID)
	if err != nil {
		return nil, err
	}
	issue, err := LoadIssue(ctx, s.q, ws, issueRef)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListIssuePullRequests(ctx, db.ListIssuePullRequestsParams{WorkspaceID: wsID, IssueID: issue.ID})
	if err != nil {
		return nil, fmt.Errorf("list issue pull requests: %w", err)
	}
	out := make([]PullRequestView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toPullRequestView(r))
	}
	return out, nil
}

func (s *VCSPRService) LinkManual(ctx context.Context, wsID uuid.UUID, issueRef string, actor Actor, in LinkPullRequestInput) (PullRequestView, error) {
	parsed, err := ParsePullRequestURL(in.URL)
	if err != nil {
		return PullRequestView{}, err
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider == "" {
		provider = parsed.Provider
	}
	switch provider {
	case "github", "gitlab", "gitea":
	default:
		return PullRequestView{}, ErrValidation{Field: "provider", Message: "provider must be github, gitlab or gitea"}
	}
	state, err := normalizePRState(in.State)
	if err != nil {
		return PullRequestView{}, err
	}
	ciStatus, err := normalizePRCIStatus(in.CIStatus)
	if err != nil {
		return PullRequestView{}, err
	}
	repoFullName := strings.TrimSpace(in.RepoFullName)
	if repoFullName == "" {
		repoFullName = parsed.RepoFullName
	}
	number := in.Number
	if number <= 0 {
		number = parsed.Number
	}
	title := strings.TrimSpace(strings.ReplaceAll(in.Title, "\x00", ""))
	if title == "" && number > 0 {
		title = fmt.Sprintf("PR #%d", number)
	}
	headBranch := strings.TrimSpace(strings.ReplaceAll(in.HeadBranch, "\x00", ""))

	ws, err := issueWorkspace(ctx, s.q, wsID)
	if err != nil {
		return PullRequestView{}, err
	}
	issue, err := LoadIssue(ctx, s.q, ws, issueRef)
	if err != nil {
		return PullRequestView{}, err
	}
	var existed bool
	var prevState string
	if prior, err := s.q.GetIssuePullRequestByURL(ctx, db.GetIssuePullRequestByURLParams{WorkspaceID: wsID, IssueID: issue.ID, Url: parsed.URL}); err == nil {
		existed = true
		prevState = prior.State
	}
	now := s.now()
	var mergedAt pgtype.Timestamptz
	if state == "merged" {
		mergedAt = pgconv.Timestamptz(now)
	}
	saved, err := s.q.UpsertIssuePullRequest(ctx, db.UpsertIssuePullRequestParams{
		WorkspaceID:  wsID,
		IssueID:      issue.ID,
		Provider:     provider,
		RepoFullName: repoFullName,
		Number:       number,
		Title:        title,
		Url:          parsed.URL,
		HeadBranch:   headBranch,
		State:        state,
		CiStatus:     ciStatus,
		Additions:    max(int32(0), in.Additions),
		Deletions:    max(int32(0), in.Deletions),
		ChangedFiles: max(int32(0), in.ChangedFiles),
		LinkSource:   "manual",
		MergedAt:     mergedAt,
		CreatedAt:    now,
	})
	if err != nil {
		return PullRequestView{}, fmt.Errorf("upsert issue pull request: %w", err)
	}
	s.publish(wsID, actor, EventIssuePRChanged, issue.ID)
	if state == "merged" && prevState != "merged" {
		s.notifyPRInbox(ctx, ws, issue, saved, "pr_merged", actor)
	} else if !existed {
		s.notifyPRInbox(ctx, ws, issue, saved, "pr_linked", actor)
	}
	return toPullRequestView(saved), nil
}

// UpsertFromShipRun records a PR URL reported when an agent run ships code.
func (s *VCSPRService) UpsertFromShipRun(ctx context.Context, wsID, issueID uuid.UUID, prURL, branchName string) {
	if s == nil || prURL == "" {
		return
	}
	parsed, err := ParsePullRequestURL(prURL)
	if err != nil {
		return
	}
	provider := parsed.Provider
	if provider == "" {
		provider = "github"
	}
	title := ""
	if parsed.Number > 0 {
		title = fmt.Sprintf("PR #%d", parsed.Number)
	}
	now := s.now()
	if prior, err := s.q.GetIssuePullRequestByURL(ctx, db.GetIssuePullRequestByURLParams{WorkspaceID: wsID, IssueID: issueID, Url: parsed.URL}); err == nil && prior.ID != uuid.Nil {
		return
	}
	saved, err := s.q.UpsertIssuePullRequest(ctx, db.UpsertIssuePullRequestParams{
		WorkspaceID:  wsID,
		IssueID:      issueID,
		Provider:     provider,
		RepoFullName: parsed.RepoFullName,
		Number:       parsed.Number,
		Title:        title,
		Url:          parsed.URL,
		HeadBranch:   strings.TrimSpace(branchName),
		State:        "draft",
		CiStatus:     "unknown",
		LinkSource:   "ship",
		CreatedAt:    now,
	})
	if err != nil {
		return
	}
	s.publish(wsID, Actor{}, EventIssuePRChanged, issueID)
	if ws, err := s.q.GetWorkspaceByID(ctx, wsID); err == nil {
		if issue, err := s.q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID}); err == nil {
			s.notifyPRInbox(ctx, ws, issue, saved, "pr_linked", Actor{Type: "system"})
		}
	}
}

func (s *VCSPRService) Delete(ctx context.Context, wsID uuid.UUID, issueRef string, prID uuid.UUID, actor Actor) error {
	ws, err := issueWorkspace(ctx, s.q, wsID)
	if err != nil {
		return err
	}
	issue, err := LoadIssue(ctx, s.q, ws, issueRef)
	if err != nil {
		return err
	}
	affected, err := s.q.DeleteIssuePullRequest(ctx, db.DeleteIssuePullRequestParams{
		WorkspaceID: wsID,
		IssueID:     issue.ID,
		ID:          prID,
	})
	if err != nil {
		return fmt.Errorf("delete issue pull request: %w", err)
	}
	if affected == 0 {
		return ErrPullRequestNotFound
	}
	s.publish(wsID, actor, EventIssuePRChanged, issue.ID)
	return nil
}

type normalizedWebhookPR struct {
	Provider     string
	RepoFullName string
	Number       int32
	Title        string
	Body         string
	URL          string
	HeadBranch   string
	State        string
	Additions    int32
	Deletions    int32
	ChangedFiles int32
	MergedAt     *time.Time
}

func verifyHMACSHA256(secret string, body []byte, signatureHeader string) bool {
	sig := strings.TrimSpace(signatureHeader)
	sig = strings.TrimPrefix(sig, "sha256=")
	provided, err := hex.DecodeString(sig)
	if err != nil || len(provided) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	return hmac.Equal(provided, expected)
}

func parseVCSWebhook(headers http.Header, body []byte, secret string) (normalizedWebhookPR, bool, error) {
	switch {
	case headers.Get("X-GitHub-Event") != "":
		if secret != "" && !verifyHMACSHA256(secret, body, headers.Get("X-Hub-Signature-256")) {
			return normalizedWebhookPR{}, false, ErrVCSWebhookUnauthorized
		}
		if headers.Get("X-GitHub-Event") != "pull_request" {
			return normalizedWebhookPR{Provider: "github"}, true, nil
		}
		var payload struct {
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
			PullRequest struct {
				Number       int32   `json:"number"`
				Title        string  `json:"title"`
				Body         string  `json:"body"`
				HTMLURL      string  `json:"html_url"`
				State        string  `json:"state"`
				Draft        bool    `json:"draft"`
				Merged       bool    `json:"merged"`
				MergedAt     *string `json:"merged_at"`
				Additions    int32   `json:"additions"`
				Deletions    int32   `json:"deletions"`
				ChangedFiles int32   `json:"changed_files"`
				Head         struct {
					Ref string `json:"ref"`
				} `json:"head"`
			} `json:"pull_request"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || payload.PullRequest.HTMLURL == "" {
			return normalizedWebhookPR{}, false, ErrValidation{Field: "body", Message: "invalid GitHub pull_request webhook payload"}
		}
		pr := payload.PullRequest
		state := "open"
		switch {
		case pr.Merged || (pr.MergedAt != nil && *pr.MergedAt != ""):
			state = "merged"
		case strings.EqualFold(pr.State, "closed"):
			state = "closed"
		case pr.Draft:
			state = "draft"
		}
		var mergedAt *time.Time
		if pr.MergedAt != nil && *pr.MergedAt != "" {
			if t, err := time.Parse(time.RFC3339, *pr.MergedAt); err == nil {
				mergedAt = &t
			}
		}
		return normalizedWebhookPR{
			Provider:     "github",
			RepoFullName: payload.Repository.FullName,
			Number:       pr.Number,
			Title:        pr.Title,
			Body:         pr.Body,
			URL:          pr.HTMLURL,
			HeadBranch:   pr.Head.Ref,
			State:        state,
			Additions:    pr.Additions,
			Deletions:    pr.Deletions,
			ChangedFiles: pr.ChangedFiles,
			MergedAt:     mergedAt,
		}, false, nil

	case headers.Get("X-Gitlab-Event") != "":
		if secret != "" {
			token := headers.Get("X-Gitlab-Token")
			if subtle.ConstantTimeCompare([]byte(token), []byte(secret)) != 1 {
				return normalizedWebhookPR{}, false, ErrVCSWebhookUnauthorized
			}
		}
		if headers.Get("X-Gitlab-Event") != "Merge Request Hook" {
			return normalizedWebhookPR{Provider: "gitlab"}, true, nil
		}
		var payload struct {
			Project struct {
				PathWithNamespace string `json:"path_with_namespace"`
			} `json:"project"`
			ObjectAttributes struct {
				IID            int32   `json:"iid"`
				Title          string  `json:"title"`
				Description    string  `json:"description"`
				URL            string  `json:"url"`
				SourceBranch   string  `json:"source_branch"`
				State          string  `json:"state"`
				WorkInProgress bool    `json:"work_in_progress"`
				Draft          bool    `json:"draft"`
				MergedAt       *string `json:"merged_at"`
			} `json:"object_attributes"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || payload.ObjectAttributes.URL == "" {
			return normalizedWebhookPR{}, false, ErrValidation{Field: "body", Message: "invalid GitLab Merge Request Hook payload"}
		}
		mr := payload.ObjectAttributes
		state := "open"
		switch strings.ToLower(mr.State) {
		case "merged":
			state = "merged"
		case "closed":
			state = "closed"
		default:
			if mr.Draft || mr.WorkInProgress {
				state = "draft"
			}
		}
		var mergedAt *time.Time
		if mr.MergedAt != nil && *mr.MergedAt != "" {
			if t, err := time.Parse(time.RFC3339, *mr.MergedAt); err == nil {
				mergedAt = &t
			}
		}
		return normalizedWebhookPR{
			Provider:     "gitlab",
			RepoFullName: payload.Project.PathWithNamespace,
			Number:       mr.IID,
			Title:        mr.Title,
			Body:         mr.Description,
			URL:          mr.URL,
			HeadBranch:   mr.SourceBranch,
			State:        state,
			MergedAt:     mergedAt,
		}, false, nil

	case headers.Get("X-Gitea-Event") != "":
		if secret != "" && !verifyHMACSHA256(secret, body, headers.Get("X-Gitea-Signature")) {
			return normalizedWebhookPR{}, false, ErrVCSWebhookUnauthorized
		}
		if headers.Get("X-Gitea-Event") != "pull_request" {
			return normalizedWebhookPR{Provider: "gitea"}, true, nil
		}
		var payload struct {
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
			PullRequest struct {
				Number       int32   `json:"number"`
				Title        string  `json:"title"`
				Body         string  `json:"body"`
				HTMLURL      string  `json:"html_url"`
				State        string  `json:"state"`
				Draft        bool    `json:"draft"`
				Merged       bool    `json:"merged"`
				MergedAt     *string `json:"merged_at"`
				Additions    int32   `json:"additions"`
				Deletions    int32   `json:"deletions"`
				ChangedFiles int32   `json:"changed_files"`
				Head         struct {
					Ref string `json:"ref"`
				} `json:"head"`
			} `json:"pull_request"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || payload.PullRequest.HTMLURL == "" {
			return normalizedWebhookPR{}, false, ErrValidation{Field: "body", Message: "invalid Gitea pull_request webhook payload"}
		}
		pr := payload.PullRequest
		state := "open"
		switch {
		case pr.Merged || (pr.MergedAt != nil && *pr.MergedAt != ""):
			state = "merged"
		case strings.EqualFold(pr.State, "closed"):
			state = "closed"
		case pr.Draft:
			state = "draft"
		}
		var mergedAt *time.Time
		if pr.MergedAt != nil && *pr.MergedAt != "" {
			if t, err := time.Parse(time.RFC3339, *pr.MergedAt); err == nil {
				mergedAt = &t
			}
		}
		return normalizedWebhookPR{
			Provider:     "gitea",
			RepoFullName: payload.Repository.FullName,
			Number:       pr.Number,
			Title:        pr.Title,
			Body:         pr.Body,
			URL:          pr.HTMLURL,
			HeadBranch:   pr.Head.Ref,
			State:        state,
			Additions:    pr.Additions,
			Deletions:    pr.Deletions,
			ChangedFiles: pr.ChangedFiles,
			MergedAt:     mergedAt,
		}, false, nil

	default:
		return normalizedWebhookPR{}, false, ErrValidation{Field: "headers", Message: "unsupported or missing VCS webhook event header"}
	}
}

func extractIssueNumbers(prefix, headBranch, title, body string) []int32 {
	if prefix == "" {
		return nil
	}
	quoted := regexp.QuoteMeta(prefix)
	directRe := regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])` + quoted + `-([1-9][0-9]*)(?:[^0-9]|$)`)
	closingRe := regexp.MustCompile(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?)\s*:?\s*#?` + quoted + `-([1-9][0-9]*)\b`)

	seen := make(map[int32]bool)
	var out []int32
	collect := func(re *regexp.Regexp, text string) {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if len(m) < 2 {
				continue
			}
			n, err := strconv.ParseInt(m[1], 10, 32)
			if err != nil || n < 1 {
				continue
			}
			num := int32(n)
			if !seen[num] {
				seen[num] = true
				out = append(out, num)
			}
		}
	}
	collect(directRe, headBranch)
	collect(directRe, title)
	collect(closingRe, body)
	return out
}

func (s *VCSPRService) HandleWebhook(ctx context.Context, slug string, headers http.Header, body []byte) (VCSWebhookResult, error) {
	ws, err := s.q.GetWorkspaceBySlug(ctx, strings.TrimSpace(slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return VCSWebhookResult{}, ErrWorkspaceNotFound
	}
	if err != nil {
		return VCSWebhookResult{}, fmt.Errorf("load workspace by slug: %w", err)
	}
	stored := decodeStoredCodeSettings(ws.CodeSettings)
	var secret string
	if stored.VCSWebhookSecretEnc != "" {
		secret, err = DecryptVCSWebhookSecret(s.jwtSecret, stored.VCSWebhookSecretEnc)
		if err != nil {
			return VCSWebhookResult{}, fmt.Errorf("decrypt workspace vcs webhook secret: %w", err)
		}
	}
	pr, ignored, err := parseVCSWebhook(headers, body, secret)
	if err != nil {
		return VCSWebhookResult{}, err
	}
	if ignored {
		return VCSWebhookResult{OK: true, Ignored: true, Provider: pr.Provider, LinkedIssues: []string{}}, nil
	}
	numbers, err := s.q.ListIssuesLinkedToPullRequest(ctx, db.ListIssuesLinkedToPullRequestParams{WorkspaceID: ws.ID, Url: pr.URL})
	if err != nil {
		return VCSWebhookResult{}, err
	}
	if stored.AutoLinkPR {
		for _, num := range extractIssueNumbers(ws.IssuePrefix, pr.HeadBranch, pr.Title, pr.Body) {
			if !slices.Contains(numbers, num) {
				numbers = append(numbers, num)
			}
		}
	}
	res := VCSWebhookResult{
		OK:           true,
		Provider:     pr.Provider,
		LinkedIssues: make([]string, 0, len(numbers)),
	}
	if len(numbers) == 0 {
		return res, nil
	}
	now := s.now()
	var mergedAt pgtype.Timestamptz
	if pr.State == "merged" {
		if pr.MergedAt != nil {
			mergedAt = pgconv.Timestamptz(*pr.MergedAt)
		} else {
			mergedAt = pgconv.Timestamptz(now)
		}
	}
	systemActor := Actor{Type: "system"}
	var transitionActorID uuid.UUID
	for _, num := range numbers {
		issue, err := s.q.GetIssueByNumber(ctx, db.GetIssueByNumberParams{WorkspaceID: ws.ID, Number: num})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return VCSWebhookResult{}, fmt.Errorf("lookup issue for vcs webhook: %w", err)
		}
		var existed bool
		var prevState string
		if prior, err := s.q.GetIssuePullRequestByURL(ctx, db.GetIssuePullRequestByURLParams{WorkspaceID: ws.ID, IssueID: issue.ID, Url: pr.URL}); err == nil {
			existed = true
			prevState = prior.State
		}
		saved, err := s.q.UpsertIssuePullRequest(ctx, db.UpsertIssuePullRequestParams{
			WorkspaceID:  ws.ID,
			IssueID:      issue.ID,
			Provider:     pr.Provider,
			RepoFullName: pr.RepoFullName,
			Number:       pr.Number,
			Title:        pr.Title,
			Url:          pr.URL,
			HeadBranch:   pr.HeadBranch,
			State:        pr.State,
			CiStatus:     "unknown",
			Additions:    max(int32(0), pr.Additions),
			Deletions:    max(int32(0), pr.Deletions),
			ChangedFiles: max(int32(0), pr.ChangedFiles),
			LinkSource:   "auto",
			MergedAt:     mergedAt,
			CreatedAt:    now,
		})
		if err != nil {
			return VCSWebhookResult{}, fmt.Errorf("upsert webhook pull request: %w", err)
		}
		identifier := FormatIssueIdentifier(ws.IssuePrefix, issue.Number)
		res.LinkedIssues = append(res.LinkedIssues, identifier)
		s.publish(ws.ID, systemActor, EventIssuePRChanged, issue.ID)

		transitioned := false
		if pr.State == "merged" {
			if prevState != "merged" {
				s.notifyPRInbox(ctx, ws, issue, saved, "pr_merged", systemActor)
			}
			target := stored.OnPRMergedStatusKey
			var roundID uuid.UUID
			if s.issues != nil && issue.StatusKey == "in_review" {
				rounds, err := s.q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: ws.ID, IssueID: issue.ID})
				if err != nil {
					return res, err
				}
				if len(rounds) > 0 && rounds[0].Automatic && rounds[0].StatusKey == issue.StatusKey {
					target = ""
					if secret != "" && (rounds[0].State == "pending" || rounds[0].WaitingForMerge) {
						merged, err := allPRsMerged(ctx, s.q, issue)
						if err != nil {
							return res, err
						}
						if merged {
							target = "done"
							roundID = rounds[0].ID
							transitionActorID = rounds[0].ReviewerID
						}
					}
				}
			}
			if target != "" && issue.StatusKey != target && s.issues != nil && (prevState != "merged" || roundID != uuid.Nil) {
				if roundID == uuid.Nil {
					transitionActorID = s.findWorkspaceTransitionActor(ctx, ws.ID, issue)
				}
				if transitionActorID != uuid.Nil {
					if _, err := s.issues.Move(WithMemberActor(ctx, transitionActorID), ws.ID, issue.ID.String(), IssueMoveInput{StatusKey: target, mergedReviewID: roundID}); err == nil {
						transitioned = true
						res.Transitioned = append(res.Transitioned, identifier)
					} else if roundID != uuid.Nil && !errors.Is(err, ErrReviewConflict) {
						return res, err
					}
				}
			}
		} else if !existed {
			s.notifyPRInbox(ctx, ws, issue, saved, "pr_linked", systemActor)
		}
		if !transitioned && s.issues != nil {
			if detail, getErr := s.issues.Get(ctx, ws.ID, issue.ID.String()); getErr == nil {
				s.publish(ws.ID, systemActor, EventIssueUpdated, detail)
			}
		}
	}
	return res, nil
}

func (s *VCSPRService) findWorkspaceTransitionActor(ctx context.Context, wsID uuid.UUID, issue db.Issue) uuid.UUID {
	members, err := s.q.ListWorkspaceMembers(ctx, db.ListWorkspaceMembersParams{WorkspaceID: wsID, LimitRows: 50})
	if err == nil {
		for _, m := range members {
			if m.Role == RoleOwner {
				return m.UserID
			}
		}
		if len(members) > 0 {
			return members[0].UserID
		}
	}
	if issue.CreatorType == ActorMember {
		return issue.CreatorID
	}
	return uuid.Nil
}

func (s *VCSPRService) notifyPRInbox(ctx context.Context, ws db.Workspace, issue db.Issue, pr db.IssuePullRequest, kind string, actor Actor) {
	if s.inbox == nil {
		return
	}
	recipients := make(map[uuid.UUID]bool)
	if issue.AssigneeType.String == ActorMember && issue.AssigneeID.Valid {
		recipients[issue.AssigneeID.Bytes] = true
	}
	if issue.CreatorType == ActorMember && issue.CreatorID != uuid.Nil {
		recipients[issue.CreatorID] = true
	}
	if actor.Type == ActorMember {
		delete(recipients, actor.ID)
	}
	if len(recipients) == 0 {
		return
	}
	identifier := FormatIssueIdentifier(ws.IssuePrefix, issue.Number)
	verb := "PR linked"
	if kind == "pr_merged" {
		verb = "PR merged"
	}
	title := fmt.Sprintf("%s on %s: %s", verb, identifier, pr.Title)
	if pr.Title == "" {
		title = fmt.Sprintf("%s on %s", verb, identifier)
	}
	iid := issue.ID
	var aid *uuid.UUID
	if actor.ID != uuid.Nil {
		id := actor.ID
		aid = &id
	}
	for userID := range recipients {
		s.inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
			WorkspaceID: ws.ID,
			UserID:      userID,
			IssueID:     &iid,
			Kind:        kind,
			Title:       title,
			Body:        pr.Url,
			ActorType:   actor.Type,
			ActorID:     aid,
			Details: map[string]any{
				"pr_id":    pr.ID,
				"provider": pr.Provider,
				"number":   pr.Number,
				"state":    pr.State,
				"url":      pr.Url,
			},
		})
	}
}
