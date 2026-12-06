package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	db "baton/server/pkg/db/generated"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const emptyPluginUI = `{"version":1,"pages":[]}`

//go:embed templates/issue-insights/baton-ui.json
var issueInsightsUI string

var (
	pluginPageID    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	pluginBlockType = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	pluginLocales   = []string{"zh-CN", "en"}
	knownBlockTypes = []string{"number", "table", "bar", "trend", "text", "link"}
)

// PluginPageWarning is something an administrator should see before confirming
// pages; it never blocks installation.
type PluginPageWarning struct {
	Field string `json:"field"`
	// Code is unsupported_block, unknown_property or unknown_status.
	Code  string `json:"code"`
	Value string `json:"value"`
}

// PluginManifestError is an invalid page description with a reason code clients show in the UI language.
type PluginManifestError struct {
	ErrValidation
	// Reason is invalid_json, too_large, expected_object, unexpected_field, invalid_text, invalid_link,
	// unsafe_url, too_deep, invalid_count or invalid_value.
	Reason string
	Params map[string]int
}

func (e PluginManifestError) Unwrap() error { return e.ErrValidation }

func manifestError(field, reason, message string, params map[string]int) error {
	return PluginManifestError{ErrValidation: ErrValidation{Field: field, Message: message}, Reason: reason, Params: params}
}

type pluginPageRef struct {
	field, code, value string
}

type pluginUIManifest struct {
	UI       json.RawMessage
	Pages    int
	Warnings []PluginPageWarning
	refs     []pluginPageRef
}

type pluginPageSource struct {
	Kind    string          `json:"kind"`
	Filters json.RawMessage `json:"filters,omitempty"`
	GroupBy string          `json:"group_by,omitempty"`
	Key     string          `json:"key,omitempty"`
	Range   string          `json:"range,omitempty"`
	Metric  string          `json:"metric,omitempty"`
}

type pluginPageBlock struct {
	Type     string            `json:"type"`
	Title    json.RawMessage   `json:"title,omitempty"`
	Markdown json.RawMessage   `json:"markdown,omitempty"`
	Href     string            `json:"href,omitempty"`
	Source   json.RawMessage   `json:"source,omitempty"`
	Columns  []json.RawMessage `json:"columns,omitempty"`
}

func isJSONObject(raw []byte) bool {
	return json.Valid(raw) && bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{"))
}

func decodePageObject(raw []byte, field string, target any, fields ...string) error {
	if !isJSONObject(raw) {
		return manifestError(field, "expected_object", "expected a JSON object", nil)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		if e, ok := err.(*json.UnmarshalTypeError); ok && e.Field != "" {
			field += "." + e.Field
		}
		return manifestError(field, "invalid_value", err.Error(), nil)
	}
	// Go matches struct fields case-insensitively; the published JSON contract is case-sensitive.
	switch v := target.(type) {
	case *pluginPageBlock:
		switch v.Type {
		case "number", "bar", "trend":
			fields = []string{"type", "title", "source"}
		case "table":
			fields = []string{"type", "title", "source", "columns"}
		case "text":
			fields = []string{"type", "title", "markdown"}
		case "link":
			fields = []string{"type", "title", "href"}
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
			return manifestError(field+".kind", "invalid_value", "unknown data source", nil)
		}
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return manifestError(field, "expected_object", "expected an object", nil)
	}
	for key, value := range object {
		if !slices.Contains(fields, key) {
			return manifestError(field+"."+key, "unexpected_field", "unexpected field", nil)
		}
		if bytes.Equal(value, []byte("null")) {
			return manifestError(field+"."+key, "invalid_value", "unexpected null", nil)
		}
	}
	return nil
}

func validPageText(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && utf8.RuneCountInString(text) <= limit && !strings.ContainsRune(text, 0)
}

// validLocalizedText accepts a string or an object keyed by UI locale.
func validLocalizedText(raw json.RawMessage, limit int) bool {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return validPageText(text, limit)
	}
	var byLocale map[string]json.RawMessage
	if json.Unmarshal(raw, &byLocale) != nil || len(byLocale) == 0 {
		return false
	}
	for locale, value := range byLocale {
		text = ""
		if !slices.Contains(pluginLocales, locale) || json.Unmarshal(value, &text) != nil || !validPageText(text, limit) {
			return false
		}
	}
	return true
}

func localizedTextError(field string, limit int) error {
	return manifestError(field, "invalid_text", fmt.Sprintf("expected text of 1 to %d characters, or an object with zh-CN and/or en text", limit), map[string]int{"limit": limit})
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

// blockType reads only the type so a block from a newer Baton can carry fields this version does not know.
func blockType(raw json.RawMessage, path string) (string, error) {
	var object map[string]json.RawMessage
	if !isJSONObject(raw) || json.Unmarshal(raw, &object) != nil {
		return "", manifestError(path, "expected_object", "expected a JSON object", nil)
	}
	var kind string
	if json.Unmarshal(object["type"], &kind) != nil || !pluginBlockType.MatchString(kind) {
		return "", manifestError(path+".type", "invalid_value", "expected a block type of lowercase letters, digits or underscores", nil)
	}
	return kind, nil
}

func validateTableColumns(columns []json.RawMessage, path string) error {
	if len(columns) < 1 || len(columns) > 12 {
		return manifestError(path, "invalid_count", "expected 1 to 12 columns", map[string]int{"min": 1, "max": 12})
	}
	keys := map[string]bool{}
	for i, raw := range columns {
		field := fmt.Sprintf("%s[%d]", path, i)
		var column struct {
			Key   string          `json:"key"`
			Label json.RawMessage `json:"label"`
		}
		if err := decodePageObject(raw, field, &column, "key", "label"); err != nil {
			return err
		}
		if !validPageText(column.Key, 64) || keys[column.Key] {
			return manifestError(field+".key", "invalid_value", "expected a unique key of 1 to 64 characters", nil)
		}
		keys[column.Key] = true
		if column.Label != nil && !validLocalizedText(column.Label, 80) {
			return localizedTextError(field+".label", 80)
		}
	}
	return nil
}

func (m *pluginUIManifest) validateBlock(raw json.RawMessage, path string, project bool) error {
	kind, err := blockType(raw, path)
	if err != nil {
		return err
	}
	if !slices.Contains(knownBlockTypes, kind) {
		var content any
		if err := json.Unmarshal(raw, &content); err != nil {
			return manifestError(path, "expected_object", "expected a JSON object", nil)
		}
		if err := checkFutureBlock(content, path, 1); err != nil {
			return err
		}
		m.Warnings = append(m.Warnings, PluginPageWarning{Field: path, Code: "unsupported_block", Value: kind})
		return nil
	}
	var b pluginPageBlock
	if err := decodePageObject(raw, path, &b); err != nil {
		return err
	}
	switch b.Type {
	case "number", "table", "bar", "trend", "link":
		if !validLocalizedText(b.Title, 80) {
			return localizedTextError(path+".title", 80)
		}
	case "text":
		if !validLocalizedText(b.Markdown, 4000) {
			return localizedTextError(path+".markdown", 4000)
		}
		if b.Title != nil && !validLocalizedText(b.Title, 80) {
			return localizedTextError(path+".title", 80)
		}
	}
	if b.Type == "link" && !validPageLink(b.Href) {
		return manifestError(path+".href", "invalid_link", "expected a workspace path or an HTTP(S) link", nil)
	}
	if b.Type == "text" || b.Type == "link" {
		return nil
	}
	sourcePath := path + ".source"
	var s pluginPageSource
	if err := decodePageObject(b.Source, sourcePath, &s); err != nil {
		return err
	}
	if b.Columns != nil {
		if s.Kind != "plugin_data" {
			return manifestError(path+".columns", "unexpected_field", "columns apply to plugin data tables", nil)
		}
		if err := validateTableColumns(b.Columns, path+".columns"); err != nil {
			return err
		}
	}
	switch s.Kind {
	case "issue_stats", "issues":
		if s.Filters != nil {
			filters, err := ParseIssueViewFilters(s.Filters, project)
			if err != nil {
				if e, ok := err.(ErrValidation); ok {
					return manifestError(sourcePath+"."+e.Field, "invalid_value", e.Message, nil)
				}
				return err
			}
			for _, key := range filters.StatusKeys {
				m.refs = append(m.refs, pluginPageRef{sourcePath + ".filters.status_keys", "unknown_status", key})
			}
			var properties map[string]json.RawMessage
			if json.Unmarshal(filters.PropertyValues, &properties) == nil {
				for _, id := range slices.Sorted(maps.Keys(properties)) {
					m.refs = append(m.refs, pluginPageRef{sourcePath + ".filters.property_values", "unknown_property", id})
				}
			}
		}
		if s.Kind == "issues" && b.Type != "table" || s.Kind == "issue_stats" && b.Type != "number" && b.Type != "bar" {
			return manifestError(sourcePath+".kind", "invalid_value", "incompatible issue source for this block", nil)
		}
		if !validIssueGroup(s.GroupBy) || b.Type == "bar" && s.GroupBy == "" || b.Type != "bar" && s.GroupBy != "" {
			return manifestError(sourcePath+".group_by", "invalid_value", "bar charts require one issue grouping dimension", nil)
		}
		if id, ok := strings.CutPrefix(s.GroupBy, "property:"); ok {
			canonical, _ := parseIssueViewID(id)
			m.refs = append(m.refs, pluginPageRef{sourcePath + ".group_by", "unknown_property", canonical.String()})
		}
	case "usage":
		if b.Type != "number" && b.Type != "trend" {
			return manifestError(sourcePath+".kind", "invalid_value", "usage requires a number or trend block", nil)
		}
		if s.Range != "" {
			if _, err := dashboardRangeDays(s.Range); err != nil {
				return manifestError(sourcePath+".range", "invalid_value", "expected 7d, 30d or 90d", nil)
			}
		}
		if !slices.Contains([]string{"", "run_count", "total_tokens", "cost_usd", "duration_ms"}, s.Metric) {
			return manifestError(sourcePath+".metric", "invalid_value", "unknown usage metric", nil)
		}
	case "plugin_data":
		if !pluginNamePattern.MatchString(s.Key) {
			return manifestError(sourcePath+".key", "invalid_value", "expected a plugin data key", nil)
		}
	}
	return nil
}

// maxFutureBlockDepth bounds how deeply a block type this version does not know may nest objects and arrays.
const maxFutureBlockDepth = 8

// checkFutureBlock applies the checks that do not depend on a block's type; the Baton version that
// knows the type validates the rest when the plugin is next installed or its pages next change.
func checkFutureBlock(value any, path string, depth int) error {
	if depth > maxFutureBlockDepth {
		return manifestError(path, "too_deep", fmt.Sprintf("blocks nest at most %d levels", maxFutureBlockDepth), map[string]int{"max": maxFutureBlockDepth})
	}
	switch v := value.(type) {
	case string:
		if unsafeURLScheme(v) {
			return manifestError(path, "unsafe_url", "javascript: and data: links are not allowed", nil)
		}
	case []any:
		for i, child := range v {
			if err := checkFutureBlock(child, fmt.Sprintf("%s[%d]", path, i), depth+1); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if err := checkFutureBlock(v[key], path+"."+key, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// unsafeURLScheme reads a scheme the way browsers do: leading spaces and controls are skipped,
// tabs and line breaks inside it are ignored, and letters match in any case.
func unsafeURLScheme(text string) bool {
	text = strings.TrimLeftFunc(text, func(r rune) bool { return r <= ' ' })
	var scheme strings.Builder
	for _, r := range text {
		if r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if r == ':' {
			name := strings.ToLower(scheme.String())
			return name == "javascript" || name == "data"
		}
		if scheme.Len() >= len("javascript") {
			return false
		}
		scheme.WriteRune(r)
	}
	return false
}

// jsonSyntaxError points at the line and column where the JSON stops parsing.
func jsonSyntaxError(raw []byte, field string) error {
	var v any
	err := json.Unmarshal(raw, &v)
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		return manifestError(field, "expected_object", "expected a JSON object", nil)
	}
	// Offset counts the offending byte.
	before := raw[:min(max(int(syntax.Offset)-1, 0), len(raw))]
	line := bytes.Count(before, []byte("\n")) + 1
	column := utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:]) + 1
	return manifestError(field, "invalid_json", fmt.Sprintf("invalid JSON at line %d, column %d: %s", line, column, syntax.Error()),
		map[string]int{"line": line, "column": column})
}

func pluginUIFromFiles(files []PluginFileInput) (pluginUIManifest, error) {
	for _, file := range files {
		if file.RelPath == "baton-ui.json" {
			return parsePluginUI(file.Content)
		}
	}
	return pluginUIManifest{UI: json.RawMessage(emptyPluginUI)}, nil
}

func parsePluginUI(content string) (pluginUIManifest, error) {
	const field = "baton-ui.json"
	if len(content) > 64<<10 {
		return pluginUIManifest{}, manifestError(field, "too_large", "page manifest exceeds 64 KiB", nil)
	}
	if !json.Valid([]byte(content)) {
		return pluginUIManifest{}, jsonSyntaxError([]byte(content), field)
	}
	var manifest struct {
		Version int               `json:"version"`
		Pages   []json.RawMessage `json:"pages"`
	}
	if err := decodePageObject([]byte(content), field, &manifest, "version", "pages"); err != nil {
		return pluginUIManifest{}, err
	}
	if manifest.Version != 1 {
		return pluginUIManifest{}, manifestError(field+".version", "invalid_value", "expected schema version 1", nil)
	}
	if manifest.Pages == nil || len(manifest.Pages) > 8 {
		return pluginUIManifest{}, manifestError(field+".pages", "invalid_count", "expected an array of at most 8 pages", map[string]int{"min": 0, "max": 8})
	}
	out := pluginUIManifest{UI: json.RawMessage(content), Pages: len(manifest.Pages), Warnings: []PluginPageWarning{}}
	ids := map[string]bool{}
	for i, raw := range manifest.Pages {
		path := fmt.Sprintf("%s.pages[%d]", field, i)
		var page struct {
			ID    string              `json:"id"`
			Title json.RawMessage     `json:"title"`
			Icon  string              `json:"icon"`
			Mount string              `json:"mount"`
			Rows  [][]json.RawMessage `json:"rows"`
		}
		if err := decodePageObject(raw, path, &page, "id", "title", "icon", "mount", "rows"); err != nil {
			return pluginUIManifest{}, err
		}
		if !pluginPageID.MatchString(page.ID) || ids[page.ID] {
			return pluginUIManifest{}, manifestError(path+".id", "invalid_value", "expected a unique lowercase page identifier", nil)
		}
		ids[page.ID] = true
		if !validLocalizedText(page.Title, 80) {
			return pluginUIManifest{}, localizedTextError(path+".title", 80)
		}
		if page.Mount != "workspace" && page.Mount != "project" {
			return pluginUIManifest{}, manifestError(path+".mount", "invalid_value", "expected workspace or project", nil)
		}
		if !slices.Contains([]string{"", "chart", "table", "file"}, page.Icon) {
			return pluginUIManifest{}, manifestError(path+".icon", "invalid_value", "unknown page icon", nil)
		}
		if len(page.Rows) < 1 || len(page.Rows) > 12 {
			return pluginUIManifest{}, manifestError(path+".rows", "invalid_count", "expected 1 to 12 rows", map[string]int{"min": 1, "max": 12})
		}
		for j, row := range page.Rows {
			rowPath := fmt.Sprintf("%s.rows[%d]", path, j)
			if len(row) < 1 || len(row) > 3 {
				return pluginUIManifest{}, manifestError(rowPath, "invalid_count", "expected 1 to 3 blocks", map[string]int{"min": 1, "max": 3})
			}
			for k, block := range row {
				if err := out.validateBlock(block, fmt.Sprintf("%s[%d]", rowPath, k), page.Mount == "project"); err != nil {
					return pluginUIManifest{}, err
				}
			}
		}
	}
	return out, nil
}

// warnings adds references to statuses and custom properties the workspace does not have.
func (s *PluginService) pageWarnings(ctx context.Context, q *db.Queries, ws uuid.UUID, m pluginUIManifest) ([]PluginPageWarning, error) {
	warnings := slices.Clone(m.Warnings)
	if warnings == nil {
		warnings = []PluginPageWarning{}
	}
	if len(m.refs) == 0 {
		return warnings, nil
	}
	statuses, err := q.ListIssueStatuses(ctx, ws)
	if err != nil {
		return nil, fmt.Errorf("list statuses for page preview: %w", err)
	}
	properties, err := q.ListIssueProperties(ctx, db.ListIssuePropertiesParams{WorkspaceID: ws, PageSize: IssuePropertyListLimit})
	if err != nil {
		return nil, fmt.Errorf("list properties for page preview: %w", err)
	}
	known := map[string]bool{}
	for _, status := range statuses {
		known["unknown_status:"+status.Key] = true
	}
	for _, property := range properties {
		known["unknown_property:"+property.ID.String()] = true
	}
	for _, ref := range m.refs {
		if !known[ref.code+":"+ref.value] {
			warnings = append(warnings, PluginPageWarning{Field: ref.field, Code: ref.code, Value: ref.value})
		}
	}
	return warnings, nil
}

type PluginUIPreviewInput struct {
	PluginID *uuid.UUID `json:"plugin_id,omitempty"`
	Content  string     `json:"content"`
}

type PluginUIPreview struct {
	UI           json.RawMessage     `json:"ui"`
	PagesChanged bool                `json:"pages_changed"`
	Warnings     []PluginPageWarning `json:"warnings"`
}

// PreviewUI validates a baton-ui.json before an import or a page replacement.
func (s *PluginService) PreviewUI(ctx context.Context, ws uuid.UUID, in PluginUIPreviewInput) (PluginUIPreview, error) {
	m, err := parsePluginUI(in.Content)
	if err != nil {
		return PluginUIPreview{}, err
	}
	changed := m.Pages > 0
	if in.PluginID != nil {
		changed, err = s.q.PluginPagesChanged(ctx, db.PluginPagesChangedParams{WorkspaceID: ws, ID: *in.PluginID, IncomingUi: m.UI})
		if err != nil {
			return PluginUIPreview{}, pluginWriteError("compare pages for preview", err)
		}
	}
	warnings, err := s.pageWarnings(ctx, s.q, ws, m)
	if err != nil {
		return PluginUIPreview{}, err
	}
	return PluginUIPreview{UI: m.UI, PagesChanged: changed, Warnings: warnings}, nil
}

func confirmPagesError() error {
	return ErrValidation{Field: "confirm_pages", Message: "confirm the page changes shown in the preview"}
}

type ReplacePluginUIInput struct {
	Content      string `json:"content"`
	ConfirmPages bool   `json:"confirm_pages"`
}

// ReplaceUI swaps baton-ui.json of an installed plugin and keeps its other files, bindings and data.
func (s *PluginService) ReplaceUI(ctx context.Context, ws, id uuid.UUID, in ReplacePluginUIInput) (PluginDetail, error) {
	m, err := parsePluginUI(in.Content)
	if err != nil {
		return PluginDetail{}, err
	}
	var detail PluginDetail
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.LockPluginForWrite(ctx, db.LockPluginForWriteParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return pluginWriteError("lock plugin for page replacement", err)
		}
		if row.SourceKind == "git" {
			return ErrValidation{Field: "source_kind", Message: "Git plugins change their pages by syncing"}
		}
		changed, err := q.PluginPagesChanged(ctx, db.PluginPagesChangedParams{WorkspaceID: ws, ID: id, IncomingUi: m.UI})
		if err != nil {
			return pluginWriteError("compare pages for replacement", err)
		}
		if changed && !in.ConfirmPages {
			return confirmPagesError()
		}
		existing, err := q.ListPluginFiles(ctx, db.ListPluginFilesParams{WorkspaceID: ws, PluginID: id})
		if err != nil {
			return fmt.Errorf("list plugin files for page replacement: %w", err)
		}
		files := []PluginFileInput{{RelPath: "baton-ui.json", Content: in.Content}}
		for _, file := range existing {
			if file.RelPath != "baton-ui.json" {
				files = append(files, PluginFileInput{RelPath: file.RelPath, Content: file.Content})
			}
		}
		if err := validatePluginFiles(files); err != nil {
			return err
		}
		now := s.now()
		if _, err := q.UpsertPluginFile(ctx, db.UpsertPluginFileParams{
			WorkspaceID: ws, PluginID: id, RelPath: "baton-ui.json", Content: in.Content,
			SizeBytes: int32(len(in.Content)), CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("store page manifest: %w", err)
		}
		updated, err := q.UpdatePlugin(ctx, db.UpdatePluginParams{
			Name: row.Name, Version: row.Version, Description: row.Description, Enabled: row.Enabled, AutoBind: row.AutoBind,
			ManifestJson: row.ManifestJson, HooksJson: row.HooksJson, McpJson: row.McpJson, UiJson: m.UI,
			UpdatedAt: now, WorkspaceID: ws, ID: id,
		})
		if err != nil {
			return pluginWriteError("replace plugin pages", err)
		}
		saved, err := q.ListPluginFiles(ctx, db.ListPluginFilesParams{WorkspaceID: ws, PluginID: id})
		if err != nil {
			return fmt.Errorf("list plugin files after page replacement: %w", err)
		}
		detail = pluginDetailFromRows(updated, saved)
		return nil
	})
	return detail, err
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
