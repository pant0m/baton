package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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
	terms := buildSearchTerms(q)

	var items []SearchResultItem
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		qtx := s.queries.WithTx(tx)
		// The text index can still match a title embedded by an older client.
		// Recheck just those candidates against the reference the reader receives.
		visibleMatch := func(body *string, other string) (bool, error) {
			clean := NeutralDocMentions(*body)
			if clean == *body {
				return true, nil
			}
			*body = clean
			return qtx.SearchMatchesVisibleText(ctx, db.SearchMatchesVisibleTextParams{Body: other + " " + clean, Query: q, EscapedQuery: escaped})
		}
		ws, err := issueWorkspace(ctx, qtx, wsID)
		if err != nil {
			return err
		}

		filterViewer, effectiveViewerID := viewerProjectFilter(ctx)
		if _, hasViewer := ViewerFromContext(ctx); !hasViewer && viewerUserID != uuid.Nil {
			member, mErr := qtx.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: viewerUserID})
			if mErr == nil && member.Role == RoleOwner {
				filterViewer = false
			} else {
				filterViewer = true
				effectiveViewerID = viewerUserID
			}
		}

		if category == "" || category == "issue" {
			rows, err := qtx.SearchWorkspaceIssues(ctx, db.SearchWorkspaceIssuesParams{
				WorkspaceID:  wsID,
				FilterViewer: filterViewer,
				ViewerUserID: effectiveViewerID,
				Q:            q,
				EscapedQ:     escaped,
				IssuePrefix:  ws.IssuePrefix,
				PageSize:     limit,
			})
			if err != nil {
				return fmt.Errorf("search issues: %w", err)
			}
			for _, r := range rows {
				ident := FormatIssueIdentifier(ws.IssuePrefix, r.Number)
				ok, err := visibleMatch(&r.Description, ident+" "+r.Title)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				snippet, ranges := selectBestSnippet(terms, r.Description, r.Title, ident+" "+r.Title)
				rank := 2
				if strings.EqualFold(ident, q) {
					rank = 0
				} else if hasRuneMatch(r.Title, terms) {
					rank = 1
				}
				items = append(items, SearchResultItem{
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
		}

		if category == "" || category == "comment" {
			rows, err := qtx.SearchWorkspaceComments(ctx, db.SearchWorkspaceCommentsParams{
				WorkspaceID:  wsID,
				FilterViewer: filterViewer,
				ViewerUserID: effectiveViewerID,
				Q:            q,
				EscapedQ:     escaped,
				PageSize:     limit,
			})
			if err != nil {
				return fmt.Errorf("search comments: %w", err)
			}
			for _, r := range rows {
				ident := FormatIssueIdentifier(ws.IssuePrefix, r.IssueNumber)
				ok, err := visibleMatch(&r.Body, "")
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				snippet, ranges := buildSearchSnippet(r.Body, terms)
				items = append(items, SearchResultItem{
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
		}

		if category == "" || category == "doc" {
			filterViewer, effectiveViewerID := docViewer(ctx)
			if !filterViewer && viewerUserID != uuid.Nil {
				filterViewer, effectiveViewerID = true, viewerUserID
			}
			rows, err := qtx.SearchWorkspaceDocs(ctx, db.SearchWorkspaceDocsParams{
				WorkspaceID:  wsID,
				FilterViewer: filterViewer,
				ViewerUserID: effectiveViewerID,
				Q:            q,
				EscapedQ:     escaped,
				PageSize:     limit,
			})
			if err != nil {
				return fmt.Errorf("search docs: %w", err)
			}
			for _, r := range rows {
				docID := r.ID
				ok, err := visibleMatch(&r.Content, r.Title)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				snippet, ranges := selectBestSnippet(terms, r.Content, r.Title)
				rank := 2
				if hasRuneMatch(r.Title, terms) {
					rank = 1
				}
				items = append(items, SearchResultItem{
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
		}

		if (category == "" || category == "chat") && !viewerIsGuest(ctx) {
			seenChatMessages := make(map[uuid.UUID]bool)
			msgRows, err := qtx.SearchWorkspaceChatMessages(ctx, db.SearchWorkspaceChatMessagesParams{
				WorkspaceID:  wsID,
				ViewerUserID: viewerUserID,
				Q:            q,
				EscapedQ:     escaped,
				PageSize:     limit,
			})
			if err != nil {
				return fmt.Errorf("search chat messages: %w", err)
			}
			for _, r := range msgRows {
				chatID := r.ChatID
				ok, err := visibleMatch(&r.Body, "")
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				snippet, ranges := buildSearchSnippet(r.Body, terms)
				seenChatMessages[chatID] = true
				subtitle := "Private chat"
				if r.Visibility == ChatVisibilityWorkspace || r.Visibility == "shared" {
					subtitle = "Shared chat"
				}
				items = append(items, SearchResultItem{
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
			titleRows, err := qtx.SearchWorkspaceChatsByTitle(ctx, db.SearchWorkspaceChatsByTitleParams{
				WorkspaceID:  wsID,
				ViewerUserID: viewerUserID,
				Q:            q,
				EscapedQ:     escaped,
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
				items = append(items, SearchResultItem{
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
		}

		if category == "" || category == "project" {
			rows, err := qtx.SearchWorkspaceProjects(ctx, db.SearchWorkspaceProjectsParams{
				WorkspaceID:  wsID,
				FilterViewer: filterViewer,
				ViewerUserID: effectiveViewerID,
				Q:            q,
				EscapedQ:     escaped,
				PageSize:     limit,
			})
			if err != nil {
				return fmt.Errorf("search projects: %w", err)
			}
			for _, r := range rows {
				projID := r.ID
				snippet, ranges := selectBestSnippet(terms, r.Description, r.Name)
				rank := 2
				if hasRuneMatch(r.Name, terms) {
					rank = 1
				}
				items = append(items, SearchResultItem{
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
		}
		return nil
	})
	if err != nil {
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
