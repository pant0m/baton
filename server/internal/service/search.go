package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	defaultSearchLimit  = 20
	maxSearchLimit      = 100
	searchSnippetWindow = 140
)

type SearchInput struct {
	Query    string
	Category string
	Limit    int32
}

type SearchResultItem struct {
	Kind            string     `json:"kind"`
	ID              uuid.UUID  `json:"id"`
	Title           string     `json:"title"`
	Subtitle        string     `json:"subtitle"`
	Snippet         string     `json:"snippet"`
	MatchRanges     [][2]int   `json:"match_ranges"`
	IssueIdentifier *string    `json:"issue_identifier"`
	DocID           *uuid.UUID `json:"doc_id"`
	ChatID          *uuid.UUID `json:"chat_id"`
	ProjectID       *uuid.UUID `json:"project_id"`
	UpdatedAt       time.Time  `json:"updated_at"`

	rank int
}

type SearchResult struct {
	Query   string             `json:"query"`
	Results []SearchResultItem `json:"results"`
}

type SearchService struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

func NewSearchService(pool *pgxpool.Pool, queries *db.Queries) *SearchService {
	return &SearchService{pool: pool, queries: queries}
}

var ilikeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func EscapeILIKE(s string) string {
	return ilikeEscaper.Replace(s)
}

func normalizeSearchCategory(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "", nil
	case "issue", "issues":
		return "issue", nil
	case "comment", "comments":
		return "comment", nil
	case "doc", "docs":
		return "doc", nil
	case "chat", "chats":
		return "chat", nil
	case "project", "projects":
		return "project", nil
	default:
		return "", ErrValidation{Field: "category", Message: "category must be all, issue, comment, doc, chat or project"}
	}
}

func (s *SearchService) Search(ctx context.Context, wsID, viewerUserID uuid.UUID, in SearchInput) (SearchResult, error) {
	category, err := normalizeSearchCategory(in.Category)
	if err != nil {
		return SearchResult{}, err
	}
	limit := in.Limit
	if limit == 0 {
		limit = defaultSearchLimit
	} else if limit < 1 || limit > maxSearchLimit {
		return SearchResult{}, ErrValidation{Field: "limit", Message: "limit must be between 1 and 100"}
	}
	q := strings.TrimSpace(in.Query)
	if !utf8.ValidString(q) || utf8.RuneCountInString(q) > 200 || strings.ContainsRune(q, 0) {
		return SearchResult{}, ErrValidation{Field: "q", Message: "q must be valid UTF-8 of at most 200 characters"}
	}
	if q == "" {
		return SearchResult{Query: "", Results: []SearchResultItem{}}, nil
	}

	escaped := EscapeILIKE(q)
	pattern := "%" + escaped + "%"
	terms := buildSearchTerms(q)

	ws, err := issueWorkspace(ctx, s.queries, wsID)
	if err != nil {
		return SearchResult{}, err
	}

	filterViewer, effectiveViewerID := viewerProjectFilter(ctx)
	isGuest := viewerIsGuest(ctx)
	if _, hasViewer := ViewerFromContext(ctx); !hasViewer && viewerUserID != uuid.Nil {
		member, mErr := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: viewerUserID})
		if mErr == nil {
			isGuest = member.Role == RoleGuest
			if member.Role == RoleOwner {
				filterViewer = false
			} else {
				filterViewer = true
				effectiveViewerID = viewerUserID
			}
		} else {
			filterViewer = true
			effectiveViewerID = viewerUserID
		}
	}

	// The text index can still match a title embedded by an older client.
	// Recheck just those candidates against the neutral reference the reader receives.
	visibleMatch := func(body *string, other string) bool {
		clean := NeutralDocMentions(*body)
		if clean == *body {
			return true
		}
		*body = clean
		return matchesVisibleSearchText(other+" "+clean, q)
	}

	var (
		mu    sync.Mutex
		items []SearchResultItem
	)
	appendItems := func(batch []SearchResultItem) {
		if len(batch) == 0 {
			return
		}
		mu.Lock()
		items = append(items, batch...)
		mu.Unlock()
	}

	g, gctx := errgroup.WithContext(ctx)

	if category == "" || category == "issue" {
		g.Go(func() error {
			rows, err := s.queries.SearchWorkspaceIssues(gctx, db.SearchWorkspaceIssuesParams{
				WorkspaceID:   wsID,
				FilterViewer:  filterViewer,
				ViewerIsGuest: isGuest,
				ViewerUserID:  effectiveViewerID,
				Q:             q,
				Pattern:       pattern,
				PageSize:      limit,
			})
			if err != nil {
				return fmt.Errorf("search issues: %w", err)
			}
			seen := make(map[uuid.UUID]bool, len(rows)+1)
			for _, r := range rows {
				seen[r.ID] = true
			}
			if num, ok := parseIssueSearchNumber(q, ws.IssuePrefix); ok {
				exact, err := s.queries.GetSearchIssueByNumber(gctx, db.GetSearchIssueByNumberParams{
					WorkspaceID:   wsID,
					Number:        num,
					FilterViewer:  filterViewer,
					ViewerIsGuest: isGuest,
					ViewerUserID:  effectiveViewerID,
				})
				if err == nil {
					if !seen[exact.ID] {
						seen[exact.ID] = true
						rows = append([]db.SearchWorkspaceIssuesRow{db.SearchWorkspaceIssuesRow(exact)}, rows...)
					}
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("search issue by number: %w", err)
				}
			}
			if len(rows) < int(limit) && matchesIssuePrefixQuery(q, ws.IssuePrefix) {
				recent, err := s.queries.ListRecentSearchIssues(gctx, db.ListRecentSearchIssuesParams{
					WorkspaceID:   wsID,
					FilterViewer:  filterViewer,
					ViewerIsGuest: isGuest,
					ViewerUserID:  effectiveViewerID,
					PageSize:      limit,
				})
				if err != nil {
					return fmt.Errorf("search issues by prefix: %w", err)
				}
				for _, r := range recent {
					if seen[r.ID] {
						continue
					}
					seen[r.ID] = true
					rows = append(rows, db.SearchWorkspaceIssuesRow(r))
					if len(rows) >= int(limit) {
						break
					}
				}
			}
			batch := make([]SearchResultItem, 0, len(rows))
			for _, r := range rows {
				ident := FormatIssueIdentifier(ws.IssuePrefix, r.Number)
				if !visibleMatch(&r.Description, ident+" "+r.Title) {
					continue
				}
				snippet, ranges := selectBestSnippet(terms, r.Description, r.Title, ident+" "+r.Title)
				rank := 2
				if strings.EqualFold(ident, q) {
					rank = 0
				} else if hasRuneMatch(r.Title, terms) {
					rank = 1
				}
				batch = append(batch, SearchResultItem{
					Kind:            "issue",
					ID:              r.ID,
					Title:           r.Title,
					Subtitle:        ident + " · " + r.StatusKey,
					Snippet:         snippet,
					MatchRanges:     ranges,
					IssueIdentifier: &ident,
					ProjectID:       pgconv.PtrUUID(r.ProjectID),
					UpdatedAt:       r.UpdatedAt,
					rank:            rank,
				})
			}
			appendItems(batch)
			return nil
		})
	}

	if category == "" || category == "comment" {
		g.Go(func() error {
			rows, err := s.queries.SearchWorkspaceComments(gctx, db.SearchWorkspaceCommentsParams{
				WorkspaceID:   wsID,
				FilterViewer:  filterViewer,
				ViewerIsGuest: isGuest,
				ViewerUserID:  effectiveViewerID,
				Q:             q,
				Pattern:       pattern,
				PageSize:      limit,
			})
			if err != nil {
				return fmt.Errorf("search comments: %w", err)
			}
			batch := make([]SearchResultItem, 0, len(rows))
			for _, r := range rows {
				ident := FormatIssueIdentifier(ws.IssuePrefix, r.IssueNumber)
				if !visibleMatch(&r.Body, "") {
					continue
				}
				snippet, ranges := buildSearchSnippet(r.Body, terms)
				batch = append(batch, SearchResultItem{
					Kind:            "comment",
					ID:              r.ID,
					Title:           r.IssueTitle,
					Subtitle:        ident,
					Snippet:         snippet,
					MatchRanges:     ranges,
					IssueIdentifier: &ident,
					ProjectID:       pgconv.PtrUUID(r.ProjectID),
					UpdatedAt:       r.UpdatedAt,
					rank:            2,
				})
			}
			appendItems(batch)
			return nil
		})
	}

	if category == "" || category == "doc" {
		g.Go(func() error {
			docFilterViewer, docEffectiveViewerID := docViewer(ctx)
			if !docFilterViewer && viewerUserID != uuid.Nil {
				docFilterViewer, docEffectiveViewerID = true, viewerUserID
			}
			docIsGuest := isGuest
			if docFilterViewer && docEffectiveViewerID != uuid.Nil && docEffectiveViewerID != viewerUserID {
				if role, rErr := memberRole(gctx, s.queries, wsID, docEffectiveViewerID); rErr == nil {
					docIsGuest = role == RoleGuest
				}
			}
			_, hasRun := RunPrincipalFrom(ctx)
			allowPrivate := docAllowPrivate(ctx) && !docIsGuest
			if !hasRun && !allowPrivate && viewerUserID != uuid.Nil && !docIsGuest {
				allowPrivate = true
			}
			rows, err := s.queries.SearchWorkspaceDocs(gctx, db.SearchWorkspaceDocsParams{
				WorkspaceID:   wsID,
				AllowPrivate:  allowPrivate,
				FilterViewer:  docFilterViewer,
				ViewerIsGuest: docIsGuest,
				ViewerUserID:  docEffectiveViewerID,
				Q:             q,
				Pattern:       pattern,
				PageSize:      limit,
			})
			if err != nil {
				return fmt.Errorf("search docs: %w", err)
			}
			batch := make([]SearchResultItem, 0, len(rows))
			for _, r := range rows {
				docID := r.ID
				if !visibleMatch(&r.Content, r.Title) {
					continue
				}
				snippet, ranges := selectBestSnippet(terms, r.Content, r.Title)
				rank := 2
				if hasRuneMatch(r.Title, terms) {
					rank = 1
				}
				batch = append(batch, SearchResultItem{
					Kind:        "doc",
					ID:          r.ID,
					Title:       r.Title,
					Subtitle:    "Document",
					Snippet:     snippet,
					MatchRanges: ranges,
					DocID:       &docID,
					ProjectID:   pgconv.PtrUUID(r.ProjectID),
					UpdatedAt:   r.UpdatedAt,
					rank:        rank,
				})
			}
			appendItems(batch)
			return nil
		})
	}

	if (category == "" || category == "chat") && !isGuest {
		g.Go(func() error {
			seenChatMessages := make(map[uuid.UUID]bool)
			msgRows, err := s.queries.SearchWorkspaceChatMessages(gctx, db.SearchWorkspaceChatMessagesParams{
				WorkspaceID:  wsID,
				ViewerUserID: viewerUserID,
				Q:            q,
				Pattern:      pattern,
				PageSize:     limit,
			})
			if err != nil {
				return fmt.Errorf("search chat messages: %w", err)
			}
			batch := make([]SearchResultItem, 0, len(msgRows))
			for _, r := range msgRows {
				chatID := r.ChatID
				if !visibleMatch(&r.Body, "") {
					continue
				}
				snippet, ranges := buildSearchSnippet(r.Body, terms)
				seenChatMessages[chatID] = true
				subtitle := "Private chat"
				if r.Visibility == ChatVisibilityWorkspace || r.Visibility == "shared" {
					subtitle = "Shared chat"
				}
				batch = append(batch, SearchResultItem{
					Kind:        "chat",
					ID:          r.MessageID,
					Title:       r.ChatTitle,
					Subtitle:    subtitle,
					Snippet:     snippet,
					MatchRanges: ranges,
					ChatID:      &chatID,
					UpdatedAt:   r.UpdatedAt,
					rank:        2,
				})
			}
			titleRows, err := s.queries.SearchWorkspaceChatsByTitle(gctx, db.SearchWorkspaceChatsByTitleParams{
				WorkspaceID:  wsID,
				ViewerUserID: viewerUserID,
				Q:            q,
				Pattern:      pattern,
				PageSize:     limit,
			})
			if err != nil {
				return fmt.Errorf("search chats by title: %w", err)
			}
			for _, r := range titleRows {
				if seenChatMessages[r.ChatID] {
					continue
				}
				chatID := r.ChatID
				snippet, ranges := buildSearchSnippet(r.ChatTitle, terms)
				subtitle := "Private chat"
				if r.Visibility == ChatVisibilityWorkspace || r.Visibility == "shared" {
					subtitle = "Shared chat"
				}
				batch = append(batch, SearchResultItem{
					Kind:        "chat",
					ID:          r.ChatID,
					Title:       r.ChatTitle,
					Subtitle:    subtitle,
					Snippet:     snippet,
					MatchRanges: ranges,
					ChatID:      &chatID,
					UpdatedAt:   r.UpdatedAt,
					rank:        1,
				})
			}
			appendItems(batch)
			return nil
		})
	}

	if category == "" || category == "project" {
		g.Go(func() error {
			rows, err := s.queries.SearchWorkspaceProjects(gctx, db.SearchWorkspaceProjectsParams{
				WorkspaceID:   wsID,
				FilterViewer:  filterViewer,
				ViewerIsGuest: isGuest,
				ViewerUserID:  effectiveViewerID,
				Q:             q,
				Pattern:       pattern,
				PageSize:      limit,
			})
			if err != nil {
				return fmt.Errorf("search projects: %w", err)
			}
			batch := make([]SearchResultItem, 0, len(rows))
			for _, r := range rows {
				projID := r.ID
				snippet, ranges := selectBestSnippet(terms, r.Description, r.Name)
				rank := 2
				if hasRuneMatch(r.Name, terms) {
					rank = 1
				}
				batch = append(batch, SearchResultItem{
					Kind:        "project",
					ID:          r.ID,
					Title:       r.Name,
					Subtitle:    r.Status,
					Snippet:     snippet,
					MatchRanges: ranges,
					ProjectID:   &projID,
					UpdatedAt:   r.UpdatedAt,
					rank:        rank,
				})
			}
			appendItems(batch)
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return SearchResult{}, err
	}

	slices.SortFunc(items, func(a, b SearchResultItem) int {
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return slices.Compare(a.ID[:], b.ID[:])
	})
	if len(items) > int(limit) {
		items = items[:limit]
	}
	if items == nil {
		items = []SearchResultItem{}
	}
	return SearchResult{Query: q, Results: items}, nil
}

func parseIssueSearchNumber(q, issuePrefix string) (int32, bool) {
	trimmed := strings.TrimSpace(q)
	if trimmed == "" {
		return 0, false
	}
	candidate := trimmed
	prefixWithDash := issuePrefix + "-"
	if len(trimmed) > len(prefixWithDash) && strings.EqualFold(trimmed[:len(prefixWithDash)], prefixWithDash) {
		candidate = trimmed[len(prefixWithDash):]
	}
	if candidate == "" {
		return 0, false
	}
	for _, r := range candidate {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(candidate, 10, 32)
	if err != nil || n <= 0 {
		return 0, false
	}
	return int32(n), true
}

func matchesIssuePrefixQuery(q, issuePrefix string) bool {
	trimmed := strings.TrimSpace(q)
	if trimmed == "" || issuePrefix == "" {
		return false
	}
	return strings.EqualFold(trimmed, issuePrefix) || strings.EqualFold(trimmed, issuePrefix+"-")
}

// matchesVisibleSearchText mirrors SearchMatchesVisibleText in Go so mention
// neutralization never needs a per-row SQL round-trip.
func matchesVisibleSearchText(body, query string) bool {
	lowerBody := strings.ToLower(body)
	lowerQuery := strings.ToLower(strings.TrimSpace(query))
	if lowerQuery == "" {
		return false
	}
	if strings.Contains(lowerBody, lowerQuery) {
		return true
	}
	qTokens := simpleSearchTokens(lowerQuery)
	if len(qTokens) == 0 {
		return false
	}
	bodyTokens := simpleSearchTokenSet(lowerBody)
	for _, tok := range qTokens {
		if !bodyTokens[tok] {
			return false
		}
	}
	return true
}

func simpleSearchTokens(s string) []string {
	var out []string
	start := -1
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, s[start:i])
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

func simpleSearchTokenSet(s string) map[string]bool {
	tokens := simpleSearchTokens(s)
	set := make(map[string]bool, len(tokens))
	for _, tok := range tokens {
		set[tok] = true
	}
	return set
}

func buildSearchTerms(q string) [][]rune {
	var out [][]rune
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		r := toLowerRunes(s)
		for _, existing := range out {
			if slices.Equal(existing, r) {
				return
			}
		}
		out = append(out, r)
	}
	add(q)
	for field := range strings.FieldsSeq(q) {
		cleaned := strings.Trim(field, " \t\r\n.,;:!?()[]{}\"'`")
		add(cleaned)
	}
	return out
}

func toLowerRunes(s string) []rune {
	in := []rune(s)
	out := make([]rune, len(in))
	for i, r := range in {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func collapsePlainText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

func hasRuneMatch(text string, terms [][]rune) bool {
	norm := collapsePlainText(text)
	if norm == "" {
		return false
	}
	return len(findRuneMatches(toLowerRunes(norm), terms)) > 0
}

func selectBestSnippet(terms [][]rune, candidates ...string) (string, [][2]int) {
	for _, c := range candidates {
		norm := collapsePlainText(c)
		if norm == "" {
			continue
		}
		snippet, ranges := buildSearchSnippet(norm, terms)
		if len(ranges) > 0 {
			return snippet, ranges
		}
	}
	for _, c := range candidates {
		norm := collapsePlainText(c)
		if norm != "" {
			return buildSearchSnippet(norm, terms)
		}
	}
	return "", [][2]int{}
}

func buildSearchSnippet(raw string, terms [][]rune) (string, [][2]int) {
	raw = NeutralDocMentions(raw)
	norm := collapsePlainText(raw)
	if norm == "" {
		return "", [][2]int{}
	}
	textRunes := []rune(norm)
	lowerRunes := make([]rune, len(textRunes))
	for i, r := range textRunes {
		lowerRunes[i] = unicode.ToLower(r)
	}
	matches := findRuneMatches(lowerRunes, terms)

	winStart := 0
	winEnd := min(len(textRunes), searchSnippetWindow)
	if len(textRunes) > searchSnippetWindow && len(matches) > 0 {
		first := matches[0][0]
		winStart = max(0, first-40)
		if winStart+searchSnippetWindow > len(textRunes) {
			winStart = max(0, len(textRunes)-searchSnippetWindow)
		}
		winEnd = min(len(textRunes), winStart+searchSnippetWindow)
	}

	prefixOffset := 0
	var sb strings.Builder
	if winStart > 0 {
		sb.WriteRune('…')
		prefixOffset = 1
	}
	sb.WriteString(string(textRunes[winStart:winEnd]))
	if winEnd < len(textRunes) {
		sb.WriteRune('…')
	}

	outRanges := make([][2]int, 0, len(matches))
	for _, m := range matches {
		s := max(m[0], winStart)
		e := min(m[1], winEnd)
		if s >= e {
			continue
		}
		outRanges = append(outRanges, [2]int{s - winStart + prefixOffset, e - winStart + prefixOffset})
	}
	return sb.String(), outRanges
}

func findRuneMatches(lowerText []rune, terms [][]rune) [][2]int {
	var raw [][2]int
	for _, term := range terms {
		tLen := len(term)
		if tLen == 0 || tLen > len(lowerText) {
			continue
		}
		for i := 0; i <= len(lowerText)-tLen; i++ {
			if slices.Equal(lowerText[i:i+tLen], term) {
				raw = append(raw, [2]int{i, i + tLen})
			}
		}
	}
	if len(raw) == 0 {
		return nil
	}
	slices.SortFunc(raw, func(a, b [2]int) int {
		if c := cmp.Compare(a[0], b[0]); c != 0 {
			return c
		}
		return cmp.Compare(b[1], a[1])
	})
	merged := make([][2]int, 0, len(raw))
	for _, r := range raw {
		if len(merged) == 0 {
			merged = append(merged, r)
			continue
		}
		last := &merged[len(merged)-1]
		if r[0] <= last[1] {
			if r[1] > last[1] {
				last[1] = r[1]
			}
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}
