package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const (
	MaxPluginFiles      = 64
	MaxPluginFileBytes  = 512 << 10
	MaxPluginTotalBytes = 4 << 20
)

var (
	ErrPluginNotFound         = errors.New("plugin not found")
	ErrPluginNameConflict     = errors.New("a plugin already uses this name")
	ErrPluginTemplateNotFound = errors.New("plugin template not found")
	ErrPluginNotBound         = errors.New("this agent is not bound to the plugin; bind it on the agent before writing plugin data")
	pluginNamePattern         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	pluginVersionPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+-]{0,31}$`)
)

type PluginFileInput struct {
	RelPath string `json:"rel_path"`
	Content string `json:"content"`
}

type PluginFileView struct {
	ID        uuid.UUID `json:"id"`
	RelPath   string    `json:"rel_path"`
	Content   string    `json:"content"`
	SizeBytes int32     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

// PluginTemplateText is a template's display name and description in one UI language.
type PluginTemplateText struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type PluginTemplate struct {
	UI           json.RawMessage   `json:"ui,omitempty"`
	TemplateKey  string            `json:"template_key"`
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Description  string            `json:"description"`
	ManifestJSON json.RawMessage   `json:"manifest_json"`
	HooksJSON    json.RawMessage   `json:"hooks_json"`
	MCPJSON      json.RawMessage   `json:"mcp_json"`
	Files        []PluginFileInput `json:"files"`

	// Localized is keyed by UI locale; Name stays the installed plugin's identifier.
	Localized map[string]PluginTemplateText `json:"localized,omitempty"`
}

type PluginSummary struct {
	UI              json.RawMessage `json:"ui"`
	ID              uuid.UUID       `json:"id"`
	WorkspaceID     uuid.UUID       `json:"workspace_id"`
	Name            string          `json:"name"`
	Version         string          `json:"version"`
	Description     string          `json:"description"`
	SourceKind      string          `json:"source_kind"`
	TemplateKey     string          `json:"template_key"`
	SourceURL       string          `json:"source_url"`
	SourceRef       string          `json:"source_ref"`
	SourceSubpath   string          `json:"source_subpath"`
	SourceCommitSHA string          `json:"source_commit_sha"`
	Enabled         bool            `json:"enabled"`
	AutoBind        bool            `json:"auto_bind"`
	ManifestJSON    json.RawMessage `json:"manifest_json"`
	HooksJSON       json.RawMessage `json:"hooks_json"`
	MCPJSON         json.RawMessage `json:"mcp_json"`
	FileCount       int32           `json:"file_count"`
	SkillCount      int32           `json:"skill_count"`
	CreatedBy       uuid.UUID       `json:"created_by"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type PluginDetail struct {
	PluginSummary
	Files []PluginFileView `json:"files"`
}

type CreatePluginInput struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Description  string            `json:"description"`
	Enabled      *bool             `json:"enabled"`
	AutoBind     *bool             `json:"auto_bind"`
	ManifestJSON json.RawMessage   `json:"manifest_json"`
	HooksJSON    json.RawMessage   `json:"hooks_json"`
	MCPJSON      json.RawMessage   `json:"mcp_json"`
	Files        []PluginFileInput `json:"files"`
	ConfirmPages bool              `json:"confirm_pages"`
}

type UpdatePluginInput struct {
	Name         *string           `json:"name"`
	Version      *string           `json:"version"`
	Description  *string           `json:"description"`
	Enabled      *bool             `json:"enabled"`
	AutoBind     *bool             `json:"auto_bind"`
	ManifestJSON json.RawMessage   `json:"manifest_json"`
	HooksJSON    json.RawMessage   `json:"hooks_json"`
	MCPJSON      json.RawMessage   `json:"mcp_json"`
	Files        []PluginFileInput `json:"files"`
	ReplaceFiles bool              `json:"-"`
	ConfirmPages bool              `json:"-"`
}

type AgentPluginBinding struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	AgentID     uuid.UUID `json:"agent_id"`
	PluginID    uuid.UUID `json:"plugin_id"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type AgentPluginView struct {
	AgentPluginBinding
	Name          string `json:"name"`
	Version       string `json:"version"`
	Description   string `json:"description"`
	SourceKind    string `json:"source_kind"`
	TemplateKey   string `json:"template_key"`
	PluginEnabled bool   `json:"plugin_enabled"`
	AutoBind      bool   `json:"auto_bind"`
}

type PluginService struct {
	pool          *pgxpool.Pool
	q             *db.Queries
	now           func() time.Time
	HTTPClient    *http.Client
	GitHubAPIBase string
	GitLabAPIBase string
}

func NewPluginService(pool *pgxpool.Pool, q *db.Queries, now func() time.Time) *PluginService {
	if now == nil {
		now = time.Now
	}
	return &PluginService{pool: pool, q: q, now: now}
}

func BuiltinPluginTemplates() []PluginTemplate {
	return []PluginTemplate{
		{
			TemplateKey: "code-review-harness",
			Localized: map[string]PluginTemplateText{
				"zh-CN": {Name: "代码审查 Harness", Description: "多视角架构、安全、并发与测试覆盖率代码审查 Harness，内置 Stop 完工核对 Hook。"},
				"en":    {Name: "Code review harness", Description: "Reviews architecture, security, concurrency and test coverage, with a Stop hook that checks the work before completion."},
			},
			Name:         "code-review-harness",
			Version:      "1.0.0",
			Description:  "多视角架构、安全、并发与测试覆盖率代码审查 Harness，内置 Stop 完工核对 Hook。",
			ManifestJSON: json.RawMessage(`{"name":"code-review-harness","version":"1.0.0","description":"多视角架构、安全、并发与测试覆盖率代码审查 Harness"}`),
			HooksJSON:    json.RawMessage(`{"hooks":{"Stop":[{"matcher":"*","hooks":[{"type":"prompt","prompt":"Verify architecture boundaries, security invariants, error handling, and test coverage before completing the review."}]}]}}`),
			MCPJSON:      json.RawMessage(`{}`),
			Files: []PluginFileInput{
				{
					RelPath: ".claude-plugin/plugin.json",
					Content: "{\n  \"name\": \"code-review-harness\",\n  \"version\": \"1.0.0\",\n  \"description\": \"Multi-angle architecture, security, and test coverage review harness\"\n}\n",
				},
				{
					RelPath: "skills/code-review/SKILL.md",
					Content: "---\nname: code-review-harness\ndescription: Multi-angle code review across architecture, security, concurrency, and tests.\n---\n\n# Code Review Harness\n\nInspect every change across four explicit angles before signing off:\n\n1. **Architecture & Boundaries**: Verify layer boundaries, API compatibility, schema migrations, and zero hidden side effects.\n2. **Security & Isolation**: Check authz/authn boundaries, tenant/workspace scoping, input validation, and secret redaction.\n3. **Concurrency & Failure Modes**: Verify lock ordering, idempotency, race safety, and partial-failure cleanup.\n4. **Test Verification**: Confirm edge cases, regression tests, and deterministic execution.\n",
				},
			},
		},
		{
			TemplateKey: "tdd-verification-gate",
			Localized: map[string]PluginTemplateText{
				"zh-CN": {Name: "TDD 验证门禁", Description: "改了代码的运行必须有检查命令（项目的或任务的）通过，否则运行失败。本插件不带命令，请在项目资源的验证设置或任务的完成条件里配置检查命令。另附 TDD 工作方法技能。"},
				"en":    {Name: "TDD verification gate", Description: "Runs that change code fail unless a check command (the project's or the issue's) passes. The plugin has no command of its own: configure a check command in the project resource's verification settings or the issue's done checks. Includes a TDD workflow skill."},
			},
			Name:         "tdd-verification-gate",
			Version:      "1.0.0",
			Description:  "改了代码的运行必须有检查命令（项目的或任务的）通过，否则运行失败。本插件不带命令，请在项目资源的验证设置或任务的完成条件里配置检查命令。另附 TDD 工作方法技能。",
			ManifestJSON: json.RawMessage(`{"name":"tdd-verification-gate","version":"1.0.0","description":"Code changes require a passing check command (the project's or the issue's)"}`),
			HooksJSON:    json.RawMessage(`{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"check","name":"tests","description":"Run unit and regression tests before completing the run","when":"on_code_change"}]}]}}`),
			MCPJSON:      json.RawMessage(`{}`),
			Files: []PluginFileInput{
				{
					RelPath: ".claude-plugin/plugin.json",
					Content: "{\n  \"name\": \"tdd-verification-gate\",\n  \"version\": \"1.0.0\",\n  \"description\": \"Code changes require a passing check command (the project's or the issue's)\"\n}\n",
				},
				{
					RelPath: "skills/tdd-verification/SKILL.md",
					Content: "---\nname: tdd-verification-gate\ndescription: Enforce red-green-refactor TDD discipline and deterministic PreComplete test verification.\n---\n\n# TDD Verification Gate\n\nFollow a strict red-green-refactor loop:\n\n1. Write a failing test capturing the expected behavior or bug reproduction first.\n2. Implement the minimal clean fix until the test suite turns green.\n3. Refactor without changing behavior and re-run all affected unit and race tests.\n4. Do not declare completion until all PreComplete verification checks pass.\n",
				},
			},
		},
		{
			TemplateKey: "security-audit-kit",
			Localized: map[string]PluginTemplateText{
				"zh-CN": {Name: "安全审计包", Description: "OWASP 风险、凭证防泄漏与多租户权限边界安全审计包，附带静态安全核对清单。"},
				"en":    {Name: "Security audit kit", Description: "Audits OWASP risks, credential leaks and workspace permission boundaries, with a static security checklist."},
			},
			Name:         "security-audit-kit",
			Version:      "1.0.0",
			Description:  "OWASP 风险、凭证防泄漏与多租户权限边界安全审计包，附带静态安全核对清单。",
			ManifestJSON: json.RawMessage(`{"name":"security-audit-kit","version":"1.0.0","description":"OWASP 安全风险、凭证防泄漏与权限边界审计包"}`),
			HooksJSON:    json.RawMessage(`{"hooks":{"PreComplete":[{"matcher":"*","hooks":[{"type":"prompt","prompt":"Confirm no hardcoded credentials, missing tenant/workspace filters, or unvalidated inputs were introduced."}]}]}}`),
			MCPJSON:      json.RawMessage(`{}`),
			Files: []PluginFileInput{
				{
					RelPath: ".claude-plugin/plugin.json",
					Content: "{\n  \"name\": \"security-audit-kit\",\n  \"version\": \"1.0.0\",\n  \"description\": \"OWASP, secret leakage, and auth boundary audit kit\"\n}\n",
				},
				{
					RelPath: "skills/security-audit/SKILL.md",
					Content: "---\nname: security-audit-kit\ndescription: Audit code for OWASP top risks, credential leaks, SSRF, and cross-workspace authorization flaws.\n---\n\n# Security Audit Kit\n\nCheck every touched endpoint, query, and integration:\n\n- **Tenant Isolation**: Every DB query and mutation scopes by `workspace_id` and actor permissions.\n- **Secret Hygiene**: Never log, return, or commit tokens, HMAC secrets, or private keys.\n- **Injection & SSRF**: Parameterized SQL only; validate URLs, file paths, and webhook signatures.\n- **Privilege Boundaries**: Enforce admin-only mutations and deny untrusted automation escalation.\n",
				},
				{
					RelPath: "rules/audit-rules.md",
					Content: "# Static Security Audit Rules\n\n- Reject raw SQL string interpolation.\n- Require constant-time HMAC comparison for inbound webhooks.\n- Encrypt stored integration secrets at rest.\n- Reject path traversal (`..`, NUL bytes, absolute path escape).\n",
				},
			},
		},
		{
			TemplateKey: "release-checklist",
			Localized: map[string]PluginTemplateText{
				"zh-CN": {Name: "发布核对清单", Description: "版本对齐、变更日志、数据库可逆迁移与冒烟巡检一体化发布核对插件。"},
				"en":    {Name: "Release checklist", Description: "Checks version alignment, the changelog, reversible database migrations and smoke tests before a release."},
			},
			Name:         "release-checklist",
			Version:      "1.0.0",
			Description:  "版本对齐、变更日志、数据库可逆迁移与冒烟巡检一体化发布核对插件。",
			ManifestJSON: json.RawMessage(`{"name":"release-checklist","version":"1.0.0","description":"版本对齐、数据库迁移与冒烟巡检发布核对插件"}`),
			HooksJSON:    json.RawMessage(`{"hooks":{"Stop":[{"matcher":"*","hooks":[{"type":"prompt","prompt":"Verify version alignment, migration up/down parity, changelog notes, and smoke tests before finalizing the release."}]}]}}`),
			MCPJSON:      json.RawMessage(`{}`),
			Files: []PluginFileInput{
				{
					RelPath: ".claude-plugin/plugin.json",
					Content: "{\n  \"name\": \"release-checklist\",\n  \"version\": \"1.0.0\",\n  \"description\": \"Release readiness, changelog, migration and smoke-check kit\"\n}\n",
				},
				{
					RelPath: "skills/release-checklist/SKILL.md",
					Content: "---\nname: release-checklist\ndescription: Verify version bumps, changelogs, reversible migrations, and end-to-end smoke checks before release.\n---\n\n# Release Checklist\n\n1. **Version & Changelog**: Ensure package manifests and release notes reflect the target semver.\n2. **Migrations**: Verify both `.up.sql` and `.down.sql` apply cleanly and obey zero-FK guardrails.\n3. **Tests & Vet**: Run `go vet`, race-detector unit tests, and typecheck/build across apps.\n4. **Smoke Check**: Confirm health endpoint, realtime sync, and core create/run/complete workflows.\n",
				},
			},
		},
		{
			TemplateKey: "issue-insights", Name: "issue-insights", Version: "1.0.0",
			Localized: map[string]PluginTemplateText{
				"zh-CN": {Name: "任务洞察", Description: "工作区和项目的任务统计与近期任务列表。"},
				"en":    {Name: "Issue insights", Description: "Issue statistics and recent issues for the workspace and each project."},
			},
			Description:  "工作区和项目的任务统计与近期任务列表。",
			ManifestJSON: json.RawMessage(`{"name":"issue-insights","version":"1.0.0"}`),
			HooksJSON:    json.RawMessage("{}"), MCPJSON: json.RawMessage("{}"),
			UI:    json.RawMessage(issueInsightsUI),
			Files: []PluginFileInput{{RelPath: "baton-ui.json", Content: issueInsightsUI}},
		},
	}
}

func (s *PluginService) Catalog() []PluginTemplate {
	return BuiltinPluginTemplates()
}

func findPluginTemplate(key string) (PluginTemplate, bool) {
	key = strings.TrimSpace(key)
	for _, tpl := range BuiltinPluginTemplates() {
		if tpl.TemplateKey == key {
			return tpl, true
		}
	}
	return PluginTemplate{}, false
}

func normalizeJSONObject(raw json.RawMessage, field string) ([]byte, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []byte("{}"), nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return nil, ErrValidation{Field: field, Message: field + " must be a JSON object"}
	}
	if len(trimmed) > 256<<10 {
		return nil, ErrValidation{Field: field, Message: field + " exceeds 256 KiB limit"}
	}
	return json.Marshal(obj)
}

func validatePluginName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if !pluginNamePattern.MatchString(name) {
		return "", ErrValidation{Field: "name", Message: "name must be 1 to 64 ASCII letters, digits, dots, underscores or hyphens"}
	}
	return name, nil
}

func validatePluginVersion(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "1.0.0", nil
	}
	if !pluginVersionPattern.MatchString(v) {
		return "", ErrValidation{Field: "version", Message: "version must be 1 to 32 ASCII letters, digits, dots, plus or hyphens"}
	}
	return v, nil
}

func validatePluginDescription(raw string) (string, error) {
	if utf8.RuneCountInString(raw) > 500 || strings.ContainsRune(raw, 0) {
		return "", ErrValidation{Field: "description", Message: "description must be at most 500 characters without NUL"}
	}
	return strings.TrimSpace(raw), nil
}

func validatePluginFiles(files []PluginFileInput) error {
	if len(files) > MaxPluginFiles {
		return ErrValidation{Field: "files", Message: "at most 64 plugin files are allowed"}
	}
	paths := make(map[string]skillPathEntry, len(files))
	total := 0
	for _, f := range files {
		if err := validateSkillPath(f.RelPath); err != nil {
			return err
		}
		if err := addSkillPath(paths, f.RelPath, false); err != nil {
			return err
		}
		if !utf8.ValidString(f.Content) || strings.ContainsRune(f.Content, 0) || len(f.Content) > MaxPluginFileBytes {
			return ErrValidation{Field: "files", Message: "plugin file must be UTF-8 text without NUL bytes and at most 512 KiB"}
		}
		total += len(f.Content)
		if total > MaxPluginTotalBytes {
			return ErrValidation{Field: "files", Message: "plugin files exceed 4 MiB total"}
		}
	}
	return nil
}

func pluginSummaryFromRow(row db.Plugin, fileCount, skillCount int32) PluginSummary {
	manifest := json.RawMessage(row.ManifestJson)
	if len(manifest) == 0 {
		manifest = json.RawMessage("{}")
	}
	hooks := json.RawMessage(row.HooksJson)
	if len(hooks) == 0 {
		hooks = json.RawMessage("{}")
	}
	mcp := json.RawMessage(row.McpJson)
	if len(mcp) == 0 {
		mcp = json.RawMessage("{}")
	}
	return PluginSummary{
		UI:              row.UiJson,
		ID:              row.ID,
		WorkspaceID:     row.WorkspaceID,
		Name:            row.Name,
		Version:         row.Version,
		Description:     row.Description,
		SourceKind:      row.SourceKind,
		TemplateKey:     row.TemplateKey,
		SourceURL:       row.SourceUrl,
		SourceRef:       row.SourceRef,
		SourceSubpath:   row.SourceSubpath,
		SourceCommitSHA: row.SourceCommitSha,
		Enabled:         row.Enabled,
		AutoBind:        row.AutoBind,
		ManifestJSON:    manifest,
		HooksJSON:       hooks,
		MCPJSON:         mcp,
		FileCount:       fileCount,
		SkillCount:      skillCount,
		CreatedBy:       row.CreatedBy,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

func pluginDetailFromRows(row db.Plugin, files []db.PluginFile) PluginDetail {
	outFiles := make([]PluginFileView, 0, len(files))
	var skills int32
	for _, f := range files {
		if path.Base(f.RelPath) == "SKILL.md" {
			skills++
		}
		outFiles = append(outFiles, PluginFileView{
			ID:        f.ID,
			RelPath:   f.RelPath,
			Content:   f.Content,
			SizeBytes: f.SizeBytes,
			CreatedAt: f.CreatedAt,
		})
	}
	return PluginDetail{
		PluginSummary: pluginSummaryFromRow(row, int32(len(outFiles)), skills),
		Files:         outFiles,
	}
}

func pluginWriteError(action string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPluginNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "plugins_workspace_name_idx" {
		return ErrPluginNameConflict
	}
	return fmt.Errorf("%s: %w", action, err)
}

func (s *PluginService) List(ctx context.Context, wsID uuid.UUID) ([]PluginSummary, error) {
	rows, err := s.q.ListPlugins(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list plugins: %w", err)
	}
	out := make([]PluginSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, pluginSummaryFromRow(db.Plugin{
			ID:              row.ID,
			WorkspaceID:     row.WorkspaceID,
			Name:            row.Name,
			Version:         row.Version,
			Description:     row.Description,
			SourceKind:      row.SourceKind,
			TemplateKey:     row.TemplateKey,
			SourceUrl:       row.SourceUrl,
			SourceRef:       row.SourceRef,
			SourceSubpath:   row.SourceSubpath,
			SourceCommitSha: row.SourceCommitSha,
			Enabled:         row.Enabled,
			AutoBind:        row.AutoBind,
			ManifestJson:    row.ManifestJson,
			HooksJson:       row.HooksJson,
			McpJson:         row.McpJson,
			UiJson:          row.UiJson,
			CreatedBy:       row.CreatedBy,
			CreatedAt:       row.CreatedAt,
			UpdatedAt:       row.UpdatedAt,
		}, row.FileCount, row.SkillCount))
	}
	return out, nil
}

func (s *PluginService) Get(ctx context.Context, wsID, id uuid.UUID) (PluginDetail, error) {
	var detail PluginDetail
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.GetPlugin(ctx, db.GetPluginParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return pluginWriteError("get plugin", err)
		}
		files, err := q.ListPluginFiles(ctx, db.ListPluginFilesParams{WorkspaceID: wsID, PluginID: id})
		if err != nil {
			return fmt.Errorf("list plugin files: %w", err)
		}
		detail = pluginDetailFromRows(row, files)
		return nil
	})
	return detail, err
}

func (s *PluginService) InstallTemplate(ctx context.Context, wsID, actorID uuid.UUID, templateKey string, autoBind *bool, confirmPages bool) (PluginDetail, error) {
	tpl, ok := findPluginTemplate(templateKey)
	if !ok {
		return PluginDetail{}, ErrPluginTemplateNotFound
	}
	ab := false
	if autoBind != nil {
		ab = *autoBind
	}
	return s.createPlugin(ctx, wsID, actorID, db.CreatePluginParams{
		WorkspaceID:  wsID,
		Name:         tpl.Name,
		Version:      tpl.Version,
		Description:  tpl.Description,
		SourceKind:   "template",
		TemplateKey:  tpl.TemplateKey,
		Enabled:      true,
		AutoBind:     ab,
		ManifestJson: tpl.ManifestJSON,
		HooksJson:    tpl.HooksJSON,
		McpJson:      tpl.MCPJSON,
		CreatedBy:    actorID,
		CreatedAt:    s.now(),
	}, tpl.Files, confirmPages)
}

func (s *PluginService) Create(ctx context.Context, wsID, actorID uuid.UUID, in CreatePluginInput) (PluginDetail, error) {
	name, err := validatePluginName(in.Name)
	if err != nil {
		return PluginDetail{}, err
	}
	version, err := validatePluginVersion(in.Version)
	if err != nil {
		return PluginDetail{}, err
	}
	desc, err := validatePluginDescription(in.Description)
	if err != nil {
		return PluginDetail{}, err
	}
	manifest, err := normalizeJSONObject(in.ManifestJSON, "manifest_json")
	if err != nil {
		return PluginDetail{}, err
	}
	hooks, err := normalizeJSONObject(in.HooksJSON, "hooks_json")
	if err != nil {
		return PluginDetail{}, err
	}
	mcp, err := normalizeJSONObject(in.MCPJSON, "mcp_json")
	if err != nil {
		return PluginDetail{}, err
	}
	if err := validatePluginFiles(in.Files); err != nil {
		return PluginDetail{}, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	autoBind := false
	if in.AutoBind != nil {
		autoBind = *in.AutoBind
	}
	return s.createPlugin(ctx, wsID, actorID, db.CreatePluginParams{
		WorkspaceID:  wsID,
		Name:         name,
		Version:      version,
		Description:  desc,
		SourceKind:   "manual",
		TemplateKey:  "",
		Enabled:      enabled,
		AutoBind:     autoBind,
		ManifestJson: manifest,
		HooksJson:    hooks,
		McpJson:      mcp,
		CreatedBy:    actorID,
		CreatedAt:    s.now(),
	}, in.Files, in.ConfirmPages)
}

func (s *PluginService) createPlugin(ctx context.Context, wsID, _ uuid.UUID, params db.CreatePluginParams, files []PluginFileInput, confirmPages bool) (PluginDetail, error) {
	ui, err := pluginUIFromFiles(files)
	if err != nil {
		return PluginDetail{}, err
	}
	if ui.Pages > 0 && !confirmPages {
		return PluginDetail{}, confirmPagesError()
	}
	params.UiJson = ui.UI
	var detail PluginDetail
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.CreatePlugin(ctx, params)
		if err != nil {
			return pluginWriteError("create plugin", err)
		}
		savedFiles := make([]db.PluginFile, 0, len(files))
		for _, f := range files {
			pf, err := q.UpsertPluginFile(ctx, db.UpsertPluginFileParams{
				WorkspaceID: wsID,
				PluginID:    row.ID,
				RelPath:     f.RelPath,
				Content:     f.Content,
				SizeBytes:   int32(len(f.Content)),
				CreatedAt:   params.CreatedAt,
			})
			if err != nil {
				return fmt.Errorf("insert plugin file: %w", err)
			}
			savedFiles = append(savedFiles, pf)
		}
		detail = pluginDetailFromRows(row, savedFiles)
		return nil
	})
	return detail, err
}

func (s *PluginService) Update(ctx context.Context, wsID, id uuid.UUID, in UpdatePluginInput) (PluginDetail, error) {
	if in.ReplaceFiles {
		if err := validatePluginFiles(in.Files); err != nil {
			return PluginDetail{}, err
		}
	}
	var detail PluginDetail
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.LockPluginForWrite(ctx, db.LockPluginForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return pluginWriteError("lock plugin for update", err)
		}
		name, version, desc := row.Name, row.Version, row.Description
		enabled, autoBind := row.Enabled, row.AutoBind
		manifest, hooks, mcp := row.ManifestJson, row.HooksJson, row.McpJson
		if in.Name != nil {
			name, err = validatePluginName(*in.Name)
			if err != nil {
				return err
			}
		}
		if in.Version != nil {
			version, err = validatePluginVersion(*in.Version)
			if err != nil {
				return err
			}
		}
		if in.Description != nil {
			desc, err = validatePluginDescription(*in.Description)
			if err != nil {
				return err
			}
		}
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		if in.AutoBind != nil {
			autoBind = *in.AutoBind
		}
		if len(in.ManifestJSON) > 0 {
			manifest, err = normalizeJSONObject(in.ManifestJSON, "manifest_json")
			if err != nil {
				return err
			}
		}
		if len(in.HooksJSON) > 0 {
			hooks, err = normalizeJSONObject(in.HooksJSON, "hooks_json")
			if err != nil {
				return err
			}
		}
		if len(in.MCPJSON) > 0 {
			mcp, err = normalizeJSONObject(in.MCPJSON, "mcp_json")
			if err != nil {
				return err
			}
		}
		ui := row.UiJson
		if in.ReplaceFiles {
			manifest, err := pluginUIFromFiles(in.Files)
			if err != nil {
				return err
			}
			changed, err := q.PluginPagesChanged(ctx, db.PluginPagesChangedParams{WorkspaceID: wsID, ID: id, IncomingUi: manifest.UI})
			if err != nil {
				return pluginWriteError("compare pages for update", err)
			}
			if changed && !in.ConfirmPages {
				return confirmPagesError()
			}
			ui = manifest.UI
		}
		now := s.now()
		updated, err := q.UpdatePlugin(ctx, db.UpdatePluginParams{
			Name:         name,
			Version:      version,
			Description:  desc,
			Enabled:      enabled,
			AutoBind:     autoBind,
			ManifestJson: manifest,
			HooksJson:    hooks,
			McpJson:      mcp,
			UiJson:       ui,
			UpdatedAt:    now,
			WorkspaceID:  wsID,
			ID:           id,
		})
		if err != nil {
			return pluginWriteError("update plugin", err)
		}
		if in.ReplaceFiles {
			if err := q.DeletePluginFiles(ctx, db.DeletePluginFilesParams{WorkspaceID: wsID, PluginID: id}); err != nil {
				return fmt.Errorf("clear plugin files: %w", err)
			}
			for _, f := range in.Files {
				if _, err := q.UpsertPluginFile(ctx, db.UpsertPluginFileParams{
					WorkspaceID: wsID,
					PluginID:    id,
					RelPath:     f.RelPath,
					Content:     f.Content,
					SizeBytes:   int32(len(f.Content)),
					CreatedAt:   now,
				}); err != nil {
					return fmt.Errorf("upsert plugin file: %w", err)
				}
			}
		}
		files, err := q.ListPluginFiles(ctx, db.ListPluginFilesParams{WorkspaceID: wsID, PluginID: id})
		if err != nil {
			return fmt.Errorf("list plugin files after update: %w", err)
		}
		detail = pluginDetailFromRows(updated, files)
		return nil
	})
	return detail, err
}

func (s *PluginService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockPluginForWrite(ctx, db.LockPluginForWriteParams{WorkspaceID: wsID, ID: id}); err != nil {
			return pluginWriteError("lock plugin for delete", err)
		}
		if err := q.DeletePluginData(ctx, db.DeletePluginDataParams{WorkspaceID: wsID, PluginID: id}); err != nil {
			return fmt.Errorf("delete plugin data: %w", err)
		}
		if err := q.DeletePluginFiles(ctx, db.DeletePluginFilesParams{WorkspaceID: wsID, PluginID: id}); err != nil {
			return fmt.Errorf("delete plugin files: %w", err)
		}
		if err := q.DeletePluginBindings(ctx, db.DeletePluginBindingsParams{WorkspaceID: wsID, PluginID: id}); err != nil {
			return fmt.Errorf("delete plugin bindings: %w", err)
		}
		return q.DeletePlugin(ctx, db.DeletePluginParams{WorkspaceID: wsID, ID: id})
	})
}

func (s *PluginService) ListAgentPlugins(ctx context.Context, wsID, agentID uuid.UUID) ([]AgentPluginView, error) {
	if _, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAgentNotFound
		}
		return nil, err
	}
	rows, err := s.q.ListAgentPluginBindings(ctx, db.ListAgentPluginBindingsParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, fmt.Errorf("list agent plugins: %w", err)
	}
	out := make([]AgentPluginView, 0, len(rows))
	for _, row := range rows {
		out = append(out, AgentPluginView{
			AgentPluginBinding: AgentPluginBinding(row.AgentPlugin),
			Name:               row.Name,
			Version:            row.Version,
			Description:        row.Description,
			SourceKind:         row.SourceKind,
			TemplateKey:        row.TemplateKey,
			PluginEnabled:      row.PluginEnabled,
			AutoBind:           row.AutoBind,
		})
	}
	return out, nil
}

func (s *PluginService) BindPlugin(ctx context.Context, wsID, agentID, pluginID uuid.UUID, enabled bool) (AgentPluginBinding, error) {
	var binding db.AgentPlugin
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Rank 11: agents
		if _, err := q.LockAgentForSkillBinding(ctx, db.LockAgentForSkillBindingParams{WorkspaceID: wsID, ID: agentID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAgentNotFound
			}
			return err
		}
		// Rank 12: plugins
		if _, err := q.LockPluginForBinding(ctx, db.LockPluginForBindingParams{WorkspaceID: wsID, ID: pluginID}); err != nil {
			return pluginWriteError("lock plugin for binding", err)
		}
		var err error
		binding, err = q.UpsertAgentPlugin(ctx, db.UpsertAgentPluginParams{
			WorkspaceID: wsID,
			AgentID:     agentID,
			PluginID:    pluginID,
			Enabled:     enabled,
			CreatedAt:   s.now(),
		})
		return err
	})
	return AgentPluginBinding(binding), err
}

func (s *PluginService) UnbindPlugin(ctx context.Context, wsID, agentID, pluginID uuid.UUID) error {
	if _, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAgentNotFound
		}
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockPluginForBinding(ctx, db.LockPluginForBindingParams{WorkspaceID: wsID, ID: pluginID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("lock plugin for unbinding: %w", err)
		}
		_, err := q.DeleteAgentPlugin(ctx, db.DeleteAgentPluginParams{WorkspaceID: wsID, AgentID: agentID, PluginID: pluginID})
		return err
	})
}

// LoadEnabledAgentPlugins reads through the caller's execution-bundle snapshot.
func LoadEnabledAgentPlugins(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID) ([]protocol.PluginBundle, error) {
	rows, err := q.ListEnabledAgentPlugins(ctx, db.ListEnabledAgentPluginsParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, fmt.Errorf("list enabled agent plugins: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	out := make([]protocol.PluginBundle, 0, len(rows))
	for _, row := range rows {
		files, err := q.ListPluginFiles(ctx, db.ListPluginFilesParams{WorkspaceID: wsID, PluginID: row.ID})
		if err != nil {
			return nil, fmt.Errorf("list enabled plugin files: %w", err)
		}
		bundleFiles := make([]protocol.SkillFile, 0, len(files))
		for _, f := range files {
			bundleFiles = append(bundleFiles, protocol.SkillFile{RelPath: f.RelPath, Content: f.Content})
		}
		out = append(out, protocol.PluginBundle{
			ID:           row.ID,
			Name:         row.Name,
			Version:      row.Version,
			ManifestJSON: json.RawMessage(row.ManifestJson),
			HooksJSON:    json.RawMessage(row.HooksJson),
			MCPJSON:      json.RawMessage(row.McpJson),
			Files:        bundleFiles,
		})
	}
	return out, nil
}
