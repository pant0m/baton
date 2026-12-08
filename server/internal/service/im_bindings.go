package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrIMBindingNotFound       = errors.New("binding link or binding not found")
	ErrIMBindingAgentForbidden = errors.New("you cannot use this channel's agent, so this chat account cannot be linked to you")
	errIMDuplicate             = errors.New("IM event already processed")
)

func (s *IMChannelService) BindSender(ctx context.Context, ws, user uuid.UUID, code string) error {
	if len(code) != 43 {
		return ErrIMBindingNotFound
	}
	hash := sha256.Sum256([]byte(code))
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockActiveMember(ctx, q, ws, user); err != nil {
			return err
		}
		if err := lockIssueWorkspaceShare(ctx, q, ws); err != nil {
			return err
		}
		now := s.now()
		c, err := q.ConsumeIMBindingCode(ctx, db.ConsumeIMBindingCodeParams{WorkspaceID: ws, TokenHash: hash[:], UsedAt: pgconv.Timestamptz(now)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIMBindingNotFound
		}
		if err != nil {
			return fmt.Errorf("consume IM binding code: %w", err)
		}
		row, err := q.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{WorkspaceID: ws, ID: c.ChannelID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIMBindingNotFound
		}
		if err != nil {
			return err
		}
		_, err = imMemberAgent(ctx, q, row, user)
		if errors.Is(err, ErrMessagingChannelForbidden) {
			return ErrIMBindingAgentForbidden
		}
		if err != nil {
			return err
		}
		count, err := q.CreateIMSenderBinding(ctx, db.CreateIMSenderBindingParams{WorkspaceID: ws, ChannelID: c.ChannelID, SenderID: c.SenderID, UserID: user, CreatedAt: now})
		if err != nil {
			return fmt.Errorf("store IM binding: %w", err)
		}
		if count == 0 {
			return ErrIMBindingNotFound
		}
		return nil
	})
}

// IMBindingPreview describes what a binding link binds without consuming it.
type IMBindingPreview struct {
	Provider  string     `json:"provider"`
	SenderID  string     `json:"sender_id"`
	AgentID   *uuid.UUID `json:"agent_id,omitempty"`
	AgentName string     `json:"agent_name,omitempty"`
	// State is ready, bound (already bound to the visitor) or forbidden.
	State string `json:"state"`
}

func (s *IMChannelService) PreviewBinding(ctx context.Context, ws, user uuid.UUID, code string) (IMBindingPreview, error) {
	if len(code) != 43 {
		return IMBindingPreview{}, ErrIMBindingNotFound
	}
	hash := sha256.Sum256([]byte(code))
	c, err := s.queries.GetIMBindingCode(ctx, db.GetIMBindingCodeParams{WorkspaceID: ws, TokenHash: hash[:], Now: s.now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return IMBindingPreview{}, ErrIMBindingNotFound
	}
	if err != nil {
		return IMBindingPreview{}, fmt.Errorf("read IM binding code: %w", err)
	}
	row, err := s.queries.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{WorkspaceID: ws, ID: c.ChannelID})
	if errors.Is(err, pgx.ErrNoRows) {
		return IMBindingPreview{}, ErrIMBindingNotFound
	}
	if err != nil {
		return IMBindingPreview{}, err
	}
	out := IMBindingPreview{Provider: row.Provider, SenderID: c.SenderID, State: "ready"}
	bound, err := s.queries.GetIMSenderBinding(ctx, db.GetIMSenderBindingParams{WorkspaceID: ws, ChannelID: row.ID, SenderID: c.SenderID})
	switch {
	case err == nil && bound == user:
		out.State = "bound"
	case err == nil || c.UsedAt.Valid:
		return IMBindingPreview{}, ErrIMBindingNotFound
	case !errors.Is(err, pgx.ErrNoRows):
		return IMBindingPreview{}, err
	}
	agent, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: row.AgentID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return IMBindingPreview{}, err
	}
	member, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: user})
	if err != nil {
		return IMBindingPreview{}, err
	}
	usable := agent.ID != uuid.Nil && !agent.ArchivedAt.Valid && member.Role != RoleGuest
	if usable {
		if usable, err = canAccessAgent(ctx, s.queries, agent, user); err != nil {
			return IMBindingPreview{}, err
		}
	}
	if !usable {
		if out.State == "ready" {
			out.State = "forbidden"
		}
		return out, nil
	}
	out.AgentID, out.AgentName = &agent.ID, agent.Name
	return out, nil
}

func (s *IMChannelService) ListBindings(ctx context.Context, ws, user uuid.UUID) ([]db.ListIMSenderBindingsRow, error) {
	return s.queries.ListIMSenderBindings(ctx, db.ListIMSenderBindingsParams{WorkspaceID: ws, UserID: user})
}

func (s *IMChannelService) RemoveBinding(ctx context.Context, ws, user, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, ws); err != nil {
			return err
		}
		n, err := q.DeleteOwnIMSenderBinding(ctx, db.DeleteOwnIMSenderBindingParams{WorkspaceID: ws, UserID: user, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrIMBindingNotFound
		}
		return nil
	})
}

func imMemberAgent(ctx context.Context, q *db.Queries, row db.AgentMessagingChannel, user uuid.UUID) (db.Agent, error) {
	member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: row.WorkspaceID, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && member.Role == RoleGuest {
		return db.Agent{}, ErrMessagingChannelForbidden
	}
	if err != nil {
		return db.Agent{}, err
	}
	a, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: row.WorkspaceID, ID: row.AgentID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && a.ArchivedAt.Valid {
		return db.Agent{}, ErrMessagingChannelForbidden
	}
	if err != nil {
		return db.Agent{}, err
	}
	return a, requireAgentAccess(ctx, q, a, user, ErrMessagingChannelForbidden)
}

// imReplyLanguage is the member's interface language, then the workspace owner's; empty means Chinese.
func imReplyLanguage(ctx context.Context, q *db.Queries, ws, user uuid.UUID) (string, error) {
	if user != uuid.Nil {
		preference, err := memberInterfaceLanguage(ctx, q, ws, user)
		if err != nil || preference != "" {
			return preference, err
		}
	}
	return workspaceInterfaceLanguage(ctx, q, ws)
}

func (s *IMChannelService) bindingReply(ctx context.Context, q *db.Queries, row db.AgentMessagingChannel, ev parsedIMInboundEvent, slug, language string) (string, error) {
	path := s.appOrigin + "/" + url.PathEscape(slug) + "/messaging/bind"
	if ev.Group {
		return locale.Text(language, "请先私聊机器人，按回复中的链接绑定你的 Baton 账号。", "Send the bot a direct message first and follow the link in its reply to link your Baton account."), nil
	}
	if ev.SessionWebhook == "" && isFixedGroupWebhook(row.Provider, row.BaseUrl) {
		return locale.Text(language, "这个机器人还不能私聊回复，请让管理员为它配置支持私聊的回复地址。", "This bot cannot reply privately yet. Ask an admin to configure a conversation-aware reply endpoint for it."), nil
	}
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(token[:])
	hash := sha256.Sum256([]byte(code))
	now := s.now()
	if err := q.ClearExpiredIMBindingCodes(ctx, db.ClearExpiredIMBindingCodesParams{WorkspaceID: row.WorkspaceID, UsedAt: now}); err != nil {
		return "", err
	}
	err := q.PutIMBindingCode(ctx, db.PutIMBindingCodeParams{WorkspaceID: row.WorkspaceID, ChannelID: row.ID, SenderID: ev.SenderID, TokenHash: hash[:], ExpiresAt: now.Add(15 * time.Minute)})
	return locale.Text(language, "请在 15 分钟内打开链接，登录 Baton 后绑定这个聊天账号：", "Open this link within 15 minutes and sign in to Baton to link this chat account:") + " " + path + "?code=" + code, err
}

// Incoming webhooks tied to a fixed group cannot deliver a personal binding credential.
func isFixedGroupWebhook(provider, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return true
	}
	switch provider {
	case "wecom":
		return !hasNonRootPath(raw) || strings.HasSuffix(u.Path, "/webhook/send")
	case "feishu":
		return strings.Contains(u.Path, "/open-apis/bot/v2/hook/")
	case "slack":
		return strings.EqualFold(u.Hostname(), "hooks.slack.com") || strings.EqualFold(u.Hostname(), "hooks.slack-gov.com")
	case "dingtalk":
		return strings.EqualFold(u.Hostname(), "oapi.dingtalk.com") && (u.Path == "/robot/send" || !hasNonRootPath(raw))
	default:
		return false
	}
}

type imChatSource struct {
	agentID  uuid.UUID
	binding  db.GetIMSenderBindingParams
	eventKey string
}

// Check identity again inside the message transaction before creating a turn.
func (src imChatSource) claim(ctx context.Context, q *db.Queries, user uuid.UUID, now time.Time) error {
	ws := src.binding.WorkspaceID
	if err := lockActiveMember(ctx, q, ws, user); err != nil {
		return err
	}
	if _, err := q.LockActiveWorkspaceForShare(ctx, ws); err != nil {
		return err
	}
	bound, err := q.GetIMSenderBinding(ctx, src.binding)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && bound != user {
		return ErrMessagingChannelForbidden
	}
	if err != nil {
		return err
	}
	return markIMEvent(ctx, q, ws, src.binding.ChannelID, src.eventKey, now)
}

func markIMEvent(ctx context.Context, q *db.Queries, ws, channel uuid.UUID, event string, now time.Time) error {
	n, err := q.InsertIMInboundDedup(ctx, db.InsertIMInboundDedupParams{WorkspaceID: ws, ChannelID: channel, EventKey: event, CreatedAt: now})
	if err != nil {
		return fmt.Errorf("claim IM event: %w", err)
	}
	if n == 0 {
		return errIMDuplicate
	}
	return nil
}

func (s *IMChannelService) processIMMessage(ctx context.Context, row db.AgentMessagingChannel, ev parsedIMInboundEvent) (IMInboundResponse, error) {
	ws := row.WorkspaceID
	src := imChatSource{agentID: row.AgentID, binding: db.GetIMSenderBindingParams{WorkspaceID: ws, ChannelID: row.ID, SenderID: ev.SenderID}, eventKey: ev.EventKey}
	user, err := s.queries.GetIMSenderBinding(ctx, src.binding)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return IMInboundResponse{}, err
	}
	var chat db.Chat
	var createdChat, createdDraft, unbound bool
	var reply, language string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if user != uuid.Nil {
			if err := lockActiveMember(ctx, q, ws, user); err != nil && !errors.Is(err, ErrNotMember) {
				return err
			}
		}
		if err := lockIssueWorkspaceShare(ctx, q, ws); err != nil {
			return err
		}
		current, err := q.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{WorkspaceID: ws, ID: row.ID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && current.WebhookToken != row.WebhookToken {
			return ErrIMSignatureInvalid
		}
		if err != nil {
			return err
		}
		row = current
		seen, err := q.SeenIMInboundEvent(ctx, db.SeenIMInboundEventParams{WorkspaceID: ws, ChannelID: row.ID, EventKey: ev.EventKey})
		if err != nil {
			return err
		}
		if seen {
			return errIMDuplicate
		}
		bound, err := q.GetIMSenderBinding(ctx, src.binding)
		if errors.Is(err, pgx.ErrNoRows) {
			unbound = true
			workspace, err := q.GetWorkspaceByID(ctx, ws)
			if err != nil {
				return err
			}
			language, err := imReplyLanguage(ctx, q, ws, uuid.Nil)
			if err != nil {
				return err
			}
			reply, err = s.bindingReply(ctx, q, row, ev, workspace.Slug, language)
			if err != nil {
				return err
			}
			return markIMEvent(ctx, q, ws, row.ID, ev.EventKey, s.now())
		}
		if err != nil {
			return err
		}
		if bound != user {
			return errors.New("IM binding changed during message processing")
		}
		language, err = imReplyLanguage(ctx, q, ws, user)
		if err != nil {
			return err
		}
		agent, err := imMemberAgent(ctx, q, row, user)
		if errors.Is(err, ErrMessagingChannelForbidden) {
			reply = imAccessReply(language)
			return markIMEvent(ctx, q, ws, row.ID, ev.EventKey, s.now())
		}
		if err != nil {
			return err
		}
		if title, desc, command := parseMessageIssueCommand(ev.Text); command {
			if err := markIMEvent(ctx, q, ws, row.ID, ev.EventKey, s.now()); err != nil {
				return err
			}
			title = strings.TrimSpace(ev.readableMentions(row.Provider, title))
			desc = strings.TrimSpace(ev.readableMentions(row.Provider, desc))
			reply, createdDraft, err = saveMessageDraft(ctx, q, row, user, ev, title, desc, language, s.appOrigin, s.jwtSecret, s.now())
			return err
		}
		chat, err = q.GetIMThreadSession(ctx, db.GetIMThreadSessionParams{WorkspaceID: ws, ChannelID: row.ID, ExternalThreadKey: ev.ExternalThreadKey, UserID: user, AgentID: row.AgentID})
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		title := imProviderDisplayName(row.Provider, language) + " · " + agent.Name
		if utf8.RuneCountInString(title) > 200 {
			title = string([]rune(title)[:200])
		}
		chat, _, err = s.chats.createChat(ctx, q, ws, user, CreateChatInput{AgentID: row.AgentID, Title: title, Visibility: ChatVisibilityPrivate})
		if err != nil {
			return err
		}
		createdChat = true
		return q.UpsertIMThreadSession(ctx, db.UpsertIMThreadSessionParams{WorkspaceID: ws, ChannelID: row.ID, ExternalThreadKey: ev.ExternalThreadKey, UserID: user, ChatID: chat.ID, UpdatedAt: s.now()})
	})
	if errors.Is(err, errIMDuplicate) {
		return IMInboundResponse{Duplicate: true}, nil
	}
	if err != nil {
		return IMInboundResponse{}, err
	}
	actor := Actor{Type: ActorMember, ID: user}
	if createdDraft {
		s.publishScoped(ws, actor, &user, EventInboxChanged, nil)
	}
	if reply != "" {
		if unbound && ev.SessionWebhook == "" && isFixedGroupWebhook(row.Provider, row.BaseUrl) {
			// This instruction contains neither a binding code nor member content.
			s.recordReplyDelivery(ctx, row, s.postIMReply(ctx, row, ev.ExternalThreadKey, "", reply))
		} else {
			s.recordReplyDelivery(ctx, row, s.deliverOutboundReply(ctx, row, ev.ExternalThreadKey, ev.SessionWebhook, reply))
		}
		return IMInboundResponse{}, nil
	}
	if createdChat {
		s.chats.publishChat(chat, user)
	}
	result, err := s.chats.SendMessage(ctx, ws, user, chat.ID, SendChatMessageInput{Body: ev.Text, BusyAction: "queue", imSource: &src})
	if errors.Is(err, errIMDuplicate) {
		return IMInboundResponse{Duplicate: true}, nil
	}
	if errors.Is(err, ErrNotMember) || errors.Is(err, ErrMessagingChannelForbidden) || errors.Is(err, ErrChatForbidden) || errors.Is(err, ErrAgentAlreadyArchived) {
		s.recordReplyDelivery(ctx, row, s.deliverOutboundReply(ctx, row, ev.ExternalThreadKey, ev.SessionWebhook, imAccessReply(language)))
		return IMInboundResponse{}, nil
	}
	if err != nil {
		return IMInboundResponse{}, err
	}
	if err := s.queries.UpdateMessagingChannelLastMessage(ctx, db.UpdateMessagingChannelLastMessageParams{WorkspaceID: ws, ID: row.ID, LastMessageAt: pgconv.Timestamptz(s.now())}); err != nil {
		s.logger.Warn("update messaging channel activity failed", "channel_id", row.ID, "error", err)
	}
	s.publish(ws, actor, EventMessagingChannelChanged, MessagingChannelChanged{ID: row.ID, AgentID: row.AgentID})
	out := IMInboundResponse{ChatID: &chat.ID}
	if result.Run != nil {
		out.RunID = &result.Run.ID
		s.spawnReplyDelivery(row, user, chat.ID, result.Message, result.Run.ID, ev.ExternalThreadKey, ev.SessionWebhook)
	}
	return out, nil
}

func imAccessReply(language string) string {
	return locale.Text(language, "你的工作区身份或智能体访问权限已更改，无法处理这条消息。", "Your workspace membership or agent access has changed. This message could not be processed.")
}
