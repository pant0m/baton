package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrSlugTaken = errors.New("workspace slug is already taken")
var ErrNotMember = errors.New("user is not a member of the workspace")

const (
	AgentIssueCompletionAllowed  = "allowed"
	AgentIssueCompletionChecked  = "checked"
	AgentIssueCompletionReviewed = "reviewed"
)

func NormalizeAgentIssueCompletion(raw string) string {
	switch raw {
	case AgentIssueCompletionChecked, AgentIssueCompletionReviewed:
		return raw
	default:
		return AgentIssueCompletionAllowed
	}
}

func validateAgentIssueCompletion(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case AgentIssueCompletionAllowed:
		return AgentIssueCompletionAllowed, nil
	case AgentIssueCompletionChecked:
		return AgentIssueCompletionChecked, nil
	case AgentIssueCompletionReviewed:
		return AgentIssueCompletionReviewed, nil
	default:
		return "", ErrValidation{Field: "agent_issue_completion", Message: "agent_issue_completion must be allowed, checked, or reviewed"}
	}
}

type CreateWorkspaceInput struct {
	Name        string
	Slug        string
	IssuePrefix string
}

type UpdateWorkspaceInput struct {
	Name                 *string
	AgentIssueCompletion *string
}

type WorkspaceCodeSettings struct {
	PRSidebarEnabled           bool   `json:"pr_sidebar_enabled"`
	AutoLinkPR                 bool   `json:"auto_link_pr"`
	AddCoAuthoredBy            bool   `json:"add_co_authored_by"`
	OnPRMergedStatusKey        string `json:"on_pr_merged_status_key"`
	GitHubOAuthConfigured      bool   `json:"github_oauth_configured"`
	VCSWebhookSecretConfigured bool   `json:"vcs_webhook_secret_configured"`
}

type storedWorkspaceCodeSettings struct {
	PRSidebarEnabled    bool   `json:"pr_sidebar_enabled"`
	AutoLinkPR          bool   `json:"auto_link_pr"`
	AddCoAuthoredBy     bool   `json:"add_co_authored_by"`
	OnPRMergedStatusKey string `json:"on_pr_merged_status_key"`
	VCSWebhookSecretEnc string `json:"vcs_webhook_secret_enc,omitempty"`
}

type UpdateWorkspaceCodeSettingsInput struct {
	PRSidebarEnabled    *bool   `json:"pr_sidebar_enabled"`
	AutoLinkPR          *bool   `json:"auto_link_pr"`
	AddCoAuthoredBy     *bool   `json:"add_co_authored_by"`
	OnPRMergedStatusKey *string `json:"on_pr_merged_status_key"`
	VCSWebhookSecret    *string `json:"vcs_webhook_secret"`
}

type WorkspaceService struct {
	eventSource
	pool                  *pgxpool.Pool
	queries               *db.Queries
	now                   func() time.Time
	statuses              *StatusService
	githubOAuthConfigured bool
	jwtSecret             []byte
	Runs                  *RunService
	OnMemberRemoved       func(workspaceID, userID uuid.UUID)
	// OnMemberAccessChanged runs after a guest becomes a regular member.
	OnMemberAccessChanged func(workspaceID, userID uuid.UUID)
	// OnAccountSignedOut runs after every session and token of an account was revoked.
	OnAccountSignedOut     func(userID uuid.UUID)
	OnWorkspaceDeleted     func(workspaceID uuid.UUID)
	OnWorkspaceFilesQueued func()

	writesMu sync.Mutex
	writes   map[uuid.UUID]int
}

func NewWorkspaceService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *WorkspaceService {
	return &WorkspaceService{pool: pool, queries: queries, now: now, writes: make(map[uuid.UUID]int), statuses: NewStatusService(pool, queries, now, StatusUsage{})}
}

func (s *WorkspaceService) SetGitHubOAuthConfigured(configured bool) {
	s.githubOAuthConfigured = configured
}

func (s *WorkspaceService) SetJWTSecret(secret []byte) {
	s.jwtSecret = append([]byte(nil), secret...)
}

func deriveVCSWebhookSecretKey(jwtSecret []byte) []byte {
	h := sha256.New()
	h.Write([]byte("baton-vcs-webhook-secret-v1:"))
	h.Write(jwtSecret)
	return h.Sum(nil)
}

func EncryptVCSWebhookSecret(jwtSecret []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(deriveVCSWebhookSecretKey(jwtSecret))
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func DecryptVCSWebhookSecret(jwtSecret []byte, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode base64 vcs secret: %w", err)
	}
	block, err := aes.NewCipher(deriveVCSWebhookSecretKey(jwtSecret))
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("encrypted vcs secret too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt vcs secret: %w", err)
	}
	return string(plain), nil
}

func defaultStoredCodeSettings() storedWorkspaceCodeSettings {
	return storedWorkspaceCodeSettings{
		PRSidebarEnabled:    true,
		AutoLinkPR:          true,
		AddCoAuthoredBy:     false,
		OnPRMergedStatusKey: "done",
	}
}

func decodeStoredCodeSettings(raw []byte) storedWorkspaceCodeSettings {
	stored := defaultStoredCodeSettings()
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &stored)
	}
	return stored
}

func decodeWorkspaceCodeSettings(raw []byte, githubOAuthConfigured bool) WorkspaceCodeSettings {
	stored := decodeStoredCodeSettings(raw)
	return WorkspaceCodeSettings{
		PRSidebarEnabled:           stored.PRSidebarEnabled,
		AutoLinkPR:                 stored.AutoLinkPR,
		AddCoAuthoredBy:            stored.AddCoAuthoredBy,
		OnPRMergedStatusKey:        stored.OnPRMergedStatusKey,
		GitHubOAuthConfigured:      githubOAuthConfigured,
		VCSWebhookSecretConfigured: stored.VCSWebhookSecretEnc != "",
	}
}

func validateOnPRMergedStatusKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", nil
	}
	if !utf8.ValidString(key) || len(key) > 64 || strings.ContainsFunc(key, unicode.IsControl) {
		return "", ErrValidation{Field: "on_pr_merged_status_key", Message: "on_pr_merged_status_key must be empty or at most 64 characters without control characters"}
	}
	return key, nil
}

func (s *WorkspaceService) Create(ctx context.Context, userID uuid.UUID, in CreateWorkspaceInput) (db.Workspace, error) {
	name, err := validateDisplayName(in.Name)
	if err != nil {
		return db.Workspace{}, err
	}
	if !ValidSlug(in.Slug) {
		return db.Workspace{}, ErrValidation{Field: "slug", Message: "invalid workspace slug"}
	}
	prefix := in.IssuePrefix
	if prefix == "" {
		prefix = DeriveIssuePrefix(in.Slug)
	} else if !ValidIssuePrefix(prefix) {
		return db.Workspace{}, ErrValidation{Field: "issue_prefix", Message: "invalid issue prefix"}
	}

	var workspace db.Workspace
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		created, err := q.CreateWorkspace(ctx, db.CreateWorkspaceParams{
			Name: name, Slug: in.Slug, IssuePrefix: prefix,
		})
		var pgErr *pgconn.PgError
		switch {
		case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "workspaces_slug_key":
			return ErrSlugTaken
		case err != nil:
			return fmt.Errorf("insert workspace: %w", err)
		}
		if err := q.InitWorkspaceIssueCounter(ctx, created.ID); err != nil {
			return fmt.Errorf("init workspace issue counter: %w", err)
		}
		if _, err := q.CreateMember(ctx, db.CreateMemberParams{
			WorkspaceID: created.ID, UserID: userID, Role: RoleOwner,
		}); err != nil {
			return fmt.Errorf("insert owner membership: %w", err)
		}
		if err := s.statuses.SeedBuiltins(ctx, tx, created.ID); err != nil {
			return err
		}
		if err := seedDefaultWorkflow(ctx, q, created.ID, userID, s.statuses.now()); err != nil {
			return err
		}
		chief, err := q.CreateChiefOfStaffAgent(ctx, db.CreateChiefOfStaffAgentParams{
			WorkspaceID:  created.ID,
			Name:         ChiefOfStaffDefaultName,
			Description:  ChiefOfStaffDefaultDescription,
			Instructions: "",
			CreatedBy:    userID,
			CreatedAt:    s.statuses.now(),
		})
		if err != nil {
			return fmt.Errorf("seed chief of staff agent: %w", err)
		}
		if err := recordAgentPromptRevision(ctx, q, chief, nil, agentPromptOf(chief),
			revisionWrite{source: RevisionSourceCreate, author: revisionAuthor(ctx, userID), at: chief.CreatedAt}); err != nil {
			return err
		}
		workspace = created
		return nil
	})
	if errors.Is(err, ErrSlugTaken) {
		return db.Workspace{}, ErrSlugTaken
	}
	if err != nil {
		return db.Workspace{}, fmt.Errorf("create workspace: %w", err)
	}
	return workspace, nil
}

func (s *WorkspaceService) GetForMember(ctx context.Context, workspaceID, userID uuid.UUID) (db.Workspace, db.Member, error) {
	member, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: workspaceID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workspace{}, db.Member{}, ErrNotMember
	}
	if err != nil {
		return db.Workspace{}, db.Member{}, fmt.Errorf("load workspace membership: %w", err)
	}
	workspace, err := s.queries.GetWorkspaceByID(ctx, workspaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workspace{}, db.Member{}, ErrNotMember
	}
	if err != nil {
		return db.Workspace{}, db.Member{}, fmt.Errorf("load workspace: %w", err)
	}
	return workspace, member, nil
}

func (s *WorkspaceService) GetForRun(ctx context.Context, principal RunPrincipal) (db.Workspace, error) {
	workspace, err := s.queries.GetWorkspaceByID(ctx, principal.WorkspaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workspace{}, ErrNotMember
	}
	return workspace, err
}

// UpdateName renames the workspace. The single-row update takes the workspace lock (1) itself.
func (s *WorkspaceService) UpdateName(ctx context.Context, wsID uuid.UUID, actor Actor, name string) (db.Workspace, error) {
	return s.Update(ctx, wsID, actor, UpdateWorkspaceInput{Name: &name})
}

func (s *WorkspaceService) Update(ctx context.Context, wsID uuid.UUID, actor Actor, in UpdateWorkspaceInput) (db.Workspace, error) {
	if in.Name == nil && in.AgentIssueCompletion == nil {
		return db.Workspace{}, ErrValidation{Field: "name", Message: "name or agent_issue_completion is required"}
	}
	var params db.UpdateWorkspaceParams
	params.ID = wsID
	if in.Name != nil {
		name, err := validateDisplayName(*in.Name)
		if err != nil {
			return db.Workspace{}, err
		}
		params.Name = pgconv.Text(name)
	}
	if in.AgentIssueCompletion != nil {
		level, err := validateAgentIssueCompletion(*in.AgentIssueCompletion)
		if err != nil {
			return db.Workspace{}, err
		}
		params.AgentIssueCompletion = pgconv.Text(level)
	}
	workspace, err := s.queries.UpdateWorkspace(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workspace{}, ErrNotMember
	}
	if err != nil {
		return db.Workspace{}, fmt.Errorf("update workspace: %w", err)
	}
	s.publish(wsID, actor, EventWorkspaceChanged, wsID)
	return workspace, nil
}

// workspaceMembersLimit caps ListMembers; the query reads one extra row to
// tell the caller the list was truncated.
const workspaceMembersLimit = 1000

func (s *WorkspaceService) ListMembers(ctx context.Context, workspaceID uuid.UUID, search, group string) ([]db.ListWorkspaceMembersRow, bool, error) {
	if group != "" && group != "members" && group != "guests" {
		return nil, false, ErrValidation{Field: "group", Message: "group must be members or guests"}
	}
	viewer, _ := ViewerFromContext(ctx)
	_, run := RunPrincipalFrom(ctx)
	rows, err := s.queries.ListWorkspaceMembers(ctx, db.ListWorkspaceMembersParams{
		WorkspaceID: workspaceID, GuestID: pgconv.UUIDIf(viewer.UserID, viewer.Role == RoleGuest), LimitRows: workspaceMembersLimit + 1,
		Search: strings.TrimSpace(search), SearchEmail: !run, MemberGroup: group,
	})
	if err != nil {
		return nil, false, fmt.Errorf("list workspace members: %w", err)
	}
	if len(rows) > workspaceMembersLimit {
		return rows[:workspaceMembersLimit], true, nil
	}
	return rows, false, nil
}

func (s *WorkspaceService) GetCodeSettings(ctx context.Context, wsID uuid.UUID) (WorkspaceCodeSettings, error) {
	ws, err := s.queries.GetWorkspaceByID(ctx, wsID)
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkspaceCodeSettings{}, ErrNotMember
	}
	if err != nil {
		return WorkspaceCodeSettings{}, fmt.Errorf("load workspace code settings: %w", err)
	}
	return decodeWorkspaceCodeSettings(ws.CodeSettings, s.githubOAuthConfigured), nil
}

func (s *WorkspaceService) UpdateCodeSettings(ctx context.Context, wsID uuid.UUID, actor Actor, in UpdateWorkspaceCodeSettingsInput) (WorkspaceCodeSettings, error) {
	var cleanKey *string
	if in.OnPRMergedStatusKey != nil {
		key, err := validateOnPRMergedStatusKey(*in.OnPRMergedStatusKey)
		if err != nil {
			return WorkspaceCodeSettings{}, err
		}
		cleanKey = &key
	}
	var encryptedSecret *string
	if in.VCSWebhookSecret != nil {
		plain := strings.TrimSpace(*in.VCSWebhookSecret)
		if plain == "" {
			empty := ""
			encryptedSecret = &empty
		} else {
			if len(plain) > 256 || !utf8.ValidString(plain) || strings.ContainsFunc(plain, unicode.IsControl) {
				return WorkspaceCodeSettings{}, ErrValidation{Field: "vcs_webhook_secret", Message: "vcs_webhook_secret must be at most 256 characters without control characters"}
			}
			enc, err := EncryptVCSWebhookSecret(s.jwtSecret, plain)
			if err != nil {
				return WorkspaceCodeSettings{}, fmt.Errorf("encrypt vcs webhook secret: %w", err)
			}
			encryptedSecret = &enc
		}
	}
	var result WorkspaceCodeSettings
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotMember
			}
			return fmt.Errorf("lock workspace for code settings: %w", err)
		}
		if cleanKey != nil && *cleanKey != "" {
			if _, err := q.LockActiveIssueStatusForUse(ctx, db.LockActiveIssueStatusForUseParams{
				WorkspaceID: wsID,
				Key:         *cleanKey,
			}); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrValidation{Field: "on_pr_merged_status_key", Message: "on_pr_merged_status_key must be an active status in this workspace"}
				}
				return fmt.Errorf("validate on_pr_merged_status_key: %w", err)
			}
		}
		ws, err := q.GetWorkspaceByID(ctx, wsID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotMember
			}
			return fmt.Errorf("load workspace for code settings: %w", err)
		}
		stored := decodeStoredCodeSettings(ws.CodeSettings)
		if in.PRSidebarEnabled != nil {
			stored.PRSidebarEnabled = *in.PRSidebarEnabled
		}
		if in.AutoLinkPR != nil {
			stored.AutoLinkPR = *in.AutoLinkPR
		}
		if in.AddCoAuthoredBy != nil {
			stored.AddCoAuthoredBy = *in.AddCoAuthoredBy
		}
		if cleanKey != nil {
			stored.OnPRMergedStatusKey = *cleanKey
		}
		if encryptedSecret != nil {
			stored.VCSWebhookSecretEnc = *encryptedSecret
		}
		encoded, err := json.Marshal(stored)
		if err != nil {
			return fmt.Errorf("encode workspace code settings: %w", err)
		}
		updated, err := q.UpdateWorkspaceCodeSettings(ctx, db.UpdateWorkspaceCodeSettingsParams{
			ID:           wsID,
			CodeSettings: encoded,
		})
		if err != nil {
			return fmt.Errorf("update workspace code settings: %w", err)
		}
		result = decodeWorkspaceCodeSettings(updated.CodeSettings, s.githubOAuthConfigured)
		return nil
	})
	if err != nil {
		return WorkspaceCodeSettings{}, err
	}
	s.publish(wsID, actor, EventWorkspaceChanged, wsID)
	return result, nil
}
