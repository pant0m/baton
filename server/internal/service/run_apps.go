package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type appNotice struct {
	app          uuid.UUID
	name, reason string
	// episode identifies one failed team authorization so admins are asked once
	// per failure rather than once per run.
	episode string
}

func appAccountUser(ctx context.Context, q *db.Queries, run db.Run) (uuid.UUID, error) {
	if !run.AppUserID.Valid {
		return uuid.Nil, nil
	}
	user := uuid.UUID(run.AppUserID.Bytes)
	member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: run.WorkspaceID, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && member.Role == RoleGuest {
		return uuid.Nil, nil
	}
	return user, err
}

// A personal grant reads only the triggering member's connection. A missing grant
// must omit the whole server because its static headers might authorize a team account.
func runAppAccount(ctx context.Context, q *db.Queries, grant db.ListEnabledWorkspaceMCPServersRow, user, owner uuid.UUID, now time.Time) (db.McpServer, string, error) {
	server := grant.McpServer
	if grant.AccountScope == "team" {
		if server.OauthEnabled && server.OauthAccessTokenEnc != "" && server.OauthExpiresAt.Valid && !now.Before(server.OauthExpiresAt.Time) {
			return server, appOmittedTeamExpired, nil
		}
		return server, "", nil
	}
	conn, err := q.GetPersonalAppConnection(ctx, db.GetPersonalAppConnectionParams{WorkspaceID: server.WorkspaceID, McpServerID: server.ID, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return server, "missing", nil
	}
	if err != nil {
		return server, "", err
	}
	if !conn.AllowSharedMachines && user != owner {
		return server, "machine", nil
	}
	server.OauthAccessTokenEnc = conn.AccessTokenEnc
	server.OauthRefreshTokenEnc = conn.RefreshTokenEnc
	server.OauthExpiresAt = conn.ExpiresAt
	if conn.ExpiresAt.Valid && !now.Before(conn.ExpiresAt.Time) {
		return server, "expired", nil
	}
	return server, "", nil
}

func (s *RunService) appRuntimeOpts() mcpOAuthRuntimeOpts {
	if s.MCP != nil {
		return s.MCP.oauthOpts()
	}
	opts := defaultMCPOAuthRuntimeOpts()
	opts.jwtSecret = s.masterKey
	return opts
}

func (s *MCPService) refreshRunApps(ctx context.Context, claim db.Run, owner uuid.UUID) error {
	user, err := appAccountUser(ctx, s.q, claim)
	if err != nil {
		return err
	}
	grants, err := s.q.ListEnabledWorkspaceMCPServers(ctx, db.ListEnabledWorkspaceMCPServersParams{WorkspaceID: claim.WorkspaceID, AgentID: claim.AgentID})
	if err != nil {
		return err
	}
	for _, g := range grants {
		if !allowsAppScope(g.McpServer.AllowedAccounts, g.AccountScope) || g.AccountScope == "personal" && user == uuid.Nil {
			continue
		}
		row, reason, err := runAppAccount(ctx, s.q, g, user, owner, s.clock())
		if err != nil {
			return err
		}
		if reason == "machine" || reason == "missing" || !row.OauthExpiresAt.Valid || row.OauthRefreshTokenEnc == "" || s.clock().Add(mcpOAuthRefreshGrace).Before(row.OauthExpiresAt.Time) {
			continue
		}
		_, err = refreshAppToken(ctx, s.pool, s.q, claim.WorkspaceID, row.ID, g.AccountScope, user, owner, s.oauthOpts())
		if err != nil && !errors.Is(err, ErrMCPOAuthExchangeFailed) && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return nil
}
func loadRunApps(ctx context.Context, q *db.Queries, row db.Run, owner uuid.UUID, opts mcpOAuthRuntimeOpts, out *protocol.RunExecutionBundle) ([]appNotice, error) {
	user, err := appAccountUser(ctx, q, row)
	if err != nil {
		return nil, err
	}
	grants, err := q.ListEnabledWorkspaceMCPServers(ctx, db.ListEnabledWorkspaceMCPServersParams{WorkspaceID: row.WorkspaceID, AgentID: row.AgentID})
	if err != nil {
		return nil, fmt.Errorf("list run app grants: %w", err)
	}
	var notices []appNotice
	out.WorkspaceMCPServers = []protocol.MCPServerConfig{}
	for _, g := range grants {
		if !allowsAppScope(g.McpServer.AllowedAccounts, g.AccountScope) {
			notices = append(notices, appNotice{app: g.McpServer.ID, name: g.McpServer.Name, reason: appOmittedScope})
			continue
		}
		if g.AccountScope == "personal" && user == uuid.Nil {
			notices = append(notices, appNotice{app: g.McpServer.ID, name: g.McpServer.Name, reason: appOmittedNoMember})
			continue
		}
		app, reason, err := runAppAccount(ctx, q, g, user, owner, opts.now())
		if err != nil {
			return nil, err
		}
		if reason == appOmittedTeamExpired {
			sum := sha256.Sum256([]byte(app.OauthAccessTokenEnc))
			notices = append(notices, appNotice{app.ID, app.Name, reason, hex.EncodeToString(sum[:8])})
			continue
		}
		if reason != "" {
			notices = append(notices, appNotice{app: app.ID, name: app.Name, reason: reason})
			continue
		}
		cfg, err := workspaceMCPConfigForRun(ctx, nil, q, app, opts)
		if err != nil {
			return nil, err
		}
		out.WorkspaceMCPServers = append(out.WorkspaceMCPServers, cfg)
	}
	rows, err := q.ListEnabledPrivateMCPServers(ctx, db.ListEnabledPrivateMCPServersParams{WorkspaceID: row.WorkspaceID, AgentID: row.AgentID})
	if err != nil {
		return nil, err
	}
	out.AgentPrivateMCPServers = []protocol.MCPServerConfig{}
	for _, priv := range rows {
		cfg, err := privateMCPConfigForRun(ctx, q, priv, opts.jwtSecret)
		if err != nil {
			return nil, err
		}
		out.AgentPrivateMCPServers = append(out.AgentPrivateMCPServers, cfg)
	}
	return notices, nil
}

const (
	appOmittedNoMember = "no_member"
	appOmittedScope    = "scope_not_allowed"
	// The team token expired and refreshing it failed or was impossible.
	appOmittedTeamExpired = "team_expired"
)

// appRunContext tells the agent why a granted app is absent so it does not
// retry tools that were never configured.
var appRunContext = map[string]string{
	"missing":             "the member who triggered this run has not connected a personal account",
	"machine":             "the member's personal account is limited to their own machines and this run is on another member's machine",
	"expired":             "the member's personal authorization has expired",
	appOmittedNoMember:    "the app uses personal accounts and no member triggered this run",
	appOmittedScope:       "the app no longer allows the account type this agent was granted; an administrator must choose another account type",
	appOmittedTeamExpired: "the team account's authorization has expired and could not be refreshed; a workspace admin must reconnect it on the Apps page",
}

var teamReconnectText = map[string][2]string{
	"zh-CN": {"重新连接应用 %s 的团队账号", "团队账号的授权已过期且无法刷新，使用团队账号的运行暂时不会使用这个应用。请在应用页重新连接团队账号。"},
	"en":    {"Reconnect the team account for %s", "The team account's authorization expired and could not be refreshed, so runs that use the team account leave this app out. Reconnect the team account on the Apps page."},
}

var appNoticeText = map[string]map[string][2]string{
	"zh-CN": {
		"missing": {"连接应用 %s", "这次运行没有使用这个应用。在应用页连接你的个人账号后，之后的运行就能使用。"},
		"machine": {"应用 %s 未在这次运行中使用", "这次运行在其他成员的机器上执行，而你的个人账号只允许在自己的机器上使用。可以在应用页修改这个选项。"},
		"expired": {"重新连接应用 %s", "你的个人账号授权已过期，这次运行没有使用这个应用。"},
	},
	"en": {
		"missing": {"Connect %s", "This run did not use the app. Connect your personal account on the Apps page so later runs can use it."},
		"machine": {"%s was not used in this run", "This run executed on another member's machine and your personal account is limited to your own machines. You can change this on the Apps page."},
		"expired": {"Reconnect %s", "Your personal authorization has expired, so this run did not use the app."},
	},
}

// appNoticeOrigin names the work that needed the app: [task, chat].
var appNoticeOrigin = map[string][2]string{
	"zh-CN": {"任务 %s「%s」需要这个应用。", "一条对话消息需要这个应用。"},
	"en":    {"Task %s \"%s\" needed this app. ", "A chat message needed this app. "},
}

func (s *RunService) addAppNotices(ctx context.Context, run db.Run, notices []appNotice, out *protocol.RunExecutionBundle) error {
	if len(notices) == 0 {
		return nil
	}
	contextLines := []string{"Unavailable apps:"}
	for _, n := range notices {
		contextLines = append(contextLines, "- "+n.name+": "+appRunContext[n.reason]+".")
	}
	out.Agent.Instructions += "\n\n" + strings.Join(contextLines, "\n")
	if err := s.addTeamReconnectNotices(ctx, run.WorkspaceID, notices); err != nil {
		return err
	}
	if !run.AppUserID.Valid {
		return nil
	}
	user := uuid.UUID(run.AppUserID.Bytes)
	lang, err := memberInterfaceLanguage(ctx, s.queries, run.WorkspaceID, user)
	if err != nil {
		return err
	}
	if lang != "en" {
		lang = "zh-CN"
	}
	texts := appNoticeText[lang]
	origin := ""
	if out.Issue.Identifier != "" {
		origin = fmt.Sprintf(appNoticeOrigin[lang][0], out.Issue.Identifier, out.Issue.Title)
	} else if run.ChatID.Valid {
		origin = appNoticeOrigin[lang][1]
	}
	for _, n := range notices {
		text, ok := texts[n.reason]
		if !ok {
			continue
		}
		details, err := json.Marshal(map[string]string{"app_id": n.app.String(), "run_id": run.ID.String(), "reason": n.reason})
		if err != nil {
			return err
		}
		added, err := s.queries.CreateAppConnectionNotice(ctx, db.CreateAppConnectionNoticeParams{
			WorkspaceID: run.WorkspaceID, UserID: user, Title: truncateInboxText(fmt.Sprintf(text[0], n.name), 200),
			Body: origin + text[1], Details: details, CreatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("create app connection notice: %w", err)
		}
		if added > 0 && s.Inbox != nil {
			s.Inbox.publishInboxChanged(run.WorkspaceID, user, Actor{})
		}
	}
	return nil
}

func (s *RunService) addTeamReconnectNotices(ctx context.Context, ws uuid.UUID, notices []appNotice) error {
	var admins []db.ListWorkspaceAdminLanguagesRow
	for _, n := range notices {
		if n.reason != appOmittedTeamExpired {
			continue
		}
		if admins == nil {
			var err error
			if admins, err = s.queries.ListWorkspaceAdminLanguages(ctx, ws); err != nil {
				return fmt.Errorf("list workspace admins: %w", err)
			}
		}
		details, err := json.Marshal(map[string]string{"app_id": n.app.String(), "reason": n.reason, "episode": n.episode})
		if err != nil {
			return err
		}
		for _, admin := range admins {
			text := teamReconnectText["zh-CN"]
			if admin.InterfaceLanguage == "en" {
				text = teamReconnectText["en"]
			}
			added, err := s.queries.CreateAppConnectionNotice(ctx, db.CreateAppConnectionNoticeParams{
				WorkspaceID: ws, UserID: admin.UserID, Title: truncateInboxText(fmt.Sprintf(text[0], n.name), 200),
				Body: text[1], Details: details, CreatedAt: s.now(),
			})
			if err != nil {
				return fmt.Errorf("create team reconnect notice: %w", err)
			}
			if added > 0 && s.Inbox != nil {
				s.Inbox.publishInboxChanged(ws, admin.UserID, Actor{})
			}
		}
	}
	return nil
}
