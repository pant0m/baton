package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const emptyPluginUI = `{"version":1,"pages":[]}`

//go:embed templates/issue-insights/baton-ui.json
var issueInsightsUI string

var pluginPageID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

type pluginPageSource struct {
	Kind    string          `json:"kind"`
	Filters json.RawMessage `json:"filters,omitempty"`
	GroupBy string          `json:"group_by,omitempty"`
	Key     string          `json:"key,omitempty"`
	Range   string          `json:"range,omitempty"`
	Metric  string          `json:"metric,omitempty"`
}

type pluginPageBlock struct {
	Type     string          `json:"type"`
	Title    string          `json:"title,omitempty"`
	Markdown string          `json:"markdown,omitempty"`
	Href     string          `json:"href,omitempty"`
	Source   json.RawMessage `json:"source,omitempty"`
}

func decodePageObject(raw []byte, field string, target any, fields ...string) error {
	if !json.Valid(raw) || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return ErrValidation{Field: field, Message: "expected a JSON object"}
	}
	if err := json.Unmarshal(raw, target); err != nil {
		if e, ok := err.(*json.UnmarshalTypeError); ok && e.Field != "" {
			field += "." + e.Field
		}
		return ErrValidation{Field: field, Message: err.Error()}
	}
	// Go matches struct fields case-insensitively; the published JSON contract is case-sensitive.
	switch v := target.(type) {
	case *pluginPageBlock:
		switch v.Type {
		case "number", "table", "bar", "trend":
			fields = []string{"type", "title", "source"}
		case "text":
			fields = []string{"type", "title", "markdown"}
		case "link":
			fields = []string{"type", "title", "href"}
		default:
			return ErrValidation{Field: field + ".type", Message: "unknown block type"}
		}
	case *pluginPageSource:
		switch v.Kind {
		case "issue_stats":
			fields = []string{"kind", "filters", "group_by"}
		case "issues":
			fields = []string{"kind", "filters"}
		case "usage":
			fields = []string{"kind", "range", "metric"}
		case "plugin_data":
			fields = []string{"kind", "key"}
		default:
			return ErrValidation{Field: field + ".kind", Message: "unknown data source"}
		}
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return ErrValidation{Field: field, Message: "expected an object"}
	}
	for key, value := range object {
		if !slices.Contains(fields, key) {
			return ErrValidation{Field: field + "." + key, Message: "unexpected field"}
		}
		if bytes.Equal(value, []byte("null")) {
			return ErrValidation{Field: field + "." + key, Message: "unexpected null"}
		}
	}
	return nil
}

func validPageText(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && utf8.RuneCountInString(text) <= limit && !strings.ContainsRune(text, 0)
}

func validPageLink(href string) bool {
	if !validPageText(href, 2048) || strings.ContainsFunc(href, unicode.IsSpace) || strings.ContainsFunc(href, unicode.IsControl) || strings.Contains(href, "\\") {
		return false
	}
	u, err := url.Parse(href)
	if err != nil {
		return false
	}
	if u.Scheme != "" {
		return (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
	}
	return strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") && !slices.Contains(strings.Split(u.Path, "/"), "..") && !strings.Contains(u.Path, "\\")
}

func validIssueGroup(group string) bool {
	if slices.Contains([]string{"", "status", "type", "label", "assignee"}, group) {
		return true
	}
	id, ok := strings.CutPrefix(group, "property:")
	_, valid := parseIssueViewID(id)
	return ok && valid
}

func validatePluginBlock(raw json.RawMessage, path string, project bool) error {
	var b pluginPageBlock
	if err := decodePageObject(raw, path, &b); err != nil {
		return err
	}
	switch b.Type {
	case "number", "table", "bar", "trend", "link":
		if !validPageText(b.Title, 80) {
			return ErrValidation{Field: path + ".title", Message: "expected a title of 1 to 80 characters"}
		}
	case "text":
		if !validPageText(b.Markdown, 4000) {
			return ErrValidation{Field: path + ".markdown", Message: "expected Markdown of 1 to 4000 characters"}
		}
	}
	if b.Title != "" && !validPageText(b.Title, 80) {
		return ErrValidation{Field: path + ".title", Message: "invalid title"}
	}
	if b.Type == "link" && !validPageLink(b.Href) {
		return ErrValidation{Field: path + ".href", Message: "expected a workspace path or an HTTP(S) link"}
	}
	if b.Type == "text" || b.Type == "link" {
		return nil
	}
	path += ".source"
	var s pluginPageSource
	if err := decodePageObject(b.Source, path, &s); err != nil {
		return err
	}
	switch s.Kind {
	case "issue_stats", "issues":
		if s.Filters != nil {
			if _, err := ParseIssueViewFilters(s.Filters, project); err != nil {
				if e, ok := err.(ErrValidation); ok {
					e.Field = path + "." + e.Field
					return e
				}
				return err
			}
		}
		if s.Kind == "issues" && b.Type != "table" || s.Kind == "issue_stats" && b.Type != "number" && b.Type != "bar" {
			return ErrValidation{Field: path + ".kind", Message: "incompatible issue source for this block"}
		}
		if !validIssueGroup(s.GroupBy) || b.Type == "bar" && s.GroupBy == "" || b.Type != "bar" && s.GroupBy != "" {
			return ErrValidation{Field: path + ".group_by", Message: "bar charts require one issue grouping dimension"}
		}
	case "usage":
		if b.Type != "number" && b.Type != "trend" {
			return ErrValidation{Field: path + ".kind", Message: "usage requires a number or trend block"}
		}
		if s.Range != "" {
			if _, err := dashboardRangeDays(s.Range); err != nil {
				return ErrValidation{Field: path + ".range", Message: "expected 7d, 30d or 90d"}
			}
		}
		if !slices.Contains([]string{"", "run_count", "total_tokens", "cost_usd", "duration_ms"}, s.Metric) {
			return ErrValidation{Field: path + ".metric", Message: "unknown usage metric"}
		}
	case "plugin_data":
		if !pluginNamePattern.MatchString(s.Key) {
			return ErrValidation{Field: path + ".key", Message: "expected a plugin data key"}
		}
	}
	return nil
}

func pluginUIFromFiles(files []PluginFileInput) (json.RawMessage, error) {
	for _, file := range files {
		if file.RelPath != "baton-ui.json" {
			continue
		}
		field := file.RelPath
		if len(file.Content) > 64<<10 {
			return nil, ErrValidation{Field: field, Message: "page manifest exceeds 64 KiB"}
		}
		var manifest struct {
			Version int               `json:"version"`
			Pages   []json.RawMessage `json:"pages"`
		}
		if err := decodePageObject([]byte(file.Content), field, &manifest, "version", "pages"); err != nil {
			return nil, err
		}
		if manifest.Version != 1 {
			return nil, ErrValidation{Field: field + ".version", Message: "expected schema version 1"}
		}
		if manifest.Pages == nil || len(manifest.Pages) > 8 {
			return nil, ErrValidation{Field: field + ".pages", Message: "expected an array of at most 8 pages"}
		}
		ids := map[string]bool{}
		for i, raw := range manifest.Pages {
			path := fmt.Sprintf("%s.pages[%d]", field, i)
			var page struct {
				ID    string              `json:"id"`
				Title string              `json:"title"`
				Icon  string              `json:"icon"`
				Mount string              `json:"mount"`
				Rows  [][]json.RawMessage `json:"rows"`
			}
			if err := decodePageObject(raw, path, &page, "id", "title", "icon", "mount", "rows"); err != nil {
				return nil, err
			}
			if !pluginPageID.MatchString(page.ID) || ids[page.ID] {
				return nil, ErrValidation{Field: path + ".id", Message: "expected a unique lowercase page identifier"}
			}
			ids[page.ID] = true
			if !validPageText(page.Title, 80) {
				return nil, ErrValidation{Field: path + ".title", Message: "expected a title of 1 to 80 characters"}
			}
			if page.Mount != "workspace" && page.Mount != "project" {
				return nil, ErrValidation{Field: path + ".mount", Message: "expected workspace or project"}
			}
			if !slices.Contains([]string{"", "chart", "table", "file"}, page.Icon) {
				return nil, ErrValidation{Field: path + ".icon", Message: "unknown page icon"}
			}
			if len(page.Rows) < 1 || len(page.Rows) > 12 {
				return nil, ErrValidation{Field: path + ".rows", Message: "expected 1 to 12 rows"}
			}
			for j, row := range page.Rows {
				rowPath := fmt.Sprintf("%s.rows[%d]", path, j)
				if len(row) < 1 || len(row) > 3 {
					return nil, ErrValidation{Field: rowPath, Message: "expected 1 to 3 blocks"}
				}
				for k, block := range row {
					if err := validatePluginBlock(block, fmt.Sprintf("%s[%d]", rowPath, k), page.Mount == "project"); err != nil {
						return nil, err
					}
				}
			}
		}
		return json.RawMessage(file.Content), nil
	}
	return json.RawMessage(emptyPluginUI), nil
}

func pluginPagesChanged(old, next json.RawMessage) bool {
	var a, b any
	return json.Unmarshal(old, &a) != nil || json.Unmarshal(next, &b) != nil || !reflect.DeepEqual(a, b)
}

type PublishedPluginPages struct {
	ID   uuid.UUID       `json:"id"`
	Name string          `json:"name"`
	UI   json.RawMessage `json:"ui"`
}

func (s *PluginService) PublishedPages(ctx context.Context, wsID uuid.UUID) ([]PublishedPluginPages, error) {
	if viewerIsGuest(ctx) {
		return nil, ErrRunForbidden
	}
	rows, err := s.q.ListPluginPages(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list plugin pages: %w", err)
	}
	out := make([]PublishedPluginPages, 0, len(rows))
	for _, row := range rows {
		out = append(out, PublishedPluginPages{ID: row.ID, Name: row.Name, UI: row.UiJson})
	}
	return out, nil
}
