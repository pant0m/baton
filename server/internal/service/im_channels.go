package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/config"
	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	imDefaultRunPollEvery = 100 * time.Millisecond
	imDefaultReplyTimeout = 180 * time.Second
	imSendTimeout         = 15 * time.Second
	maxIMReplyWorkers     = 16
	imTimestampSkewWindow = 5 * time.Minute
)

var (
	ErrIMSignatureInvalid = errors.New("invalid IM webhook token or signature")
	ErrIMPayloadInvalid   = errors.New("invalid IM webhook payload")
	feishuMentionKey      = regexp.MustCompile(`@_user_[0-9]+`)
)

func IsIMBotProvider(provider string) bool {
	switch provider {
	case "feishu", "wecom", "dingtalk", "telegram", "slack":
		return true
	default:
		return false
	}
}

// imProviderDisplayName matches the provider names of the web interface catalogs.
func imProviderDisplayName(provider, language string) string {
	switch provider {
	case "feishu":
		return locale.Text(language, "飞书 / Lark", "Feishu / Lark")
	case "wecom":
		return locale.Text(language, "企业微信 (WeCom)", "WeCom")
	case "dingtalk":
		return locale.Text(language, "钉钉 (DingTalk)", "DingTalk")
	case "telegram":
		return "Telegram"
	case "slack":
		return "Slack"
	default:
		return provider
	}
}

type UpsertIMChannelInput struct {
	ExternalBotID      *string
	AppID              *string
	BotToken           *string
	SigningSecret      *string
	BaseURL            *string
	RotateWebhookToken *bool
}

type IMInboundRequest struct {
	Method   string
	Provider string
	Token    string
	Headers  http.Header
	Query    url.Values
	RawBody  []byte
}

type IMInboundResponse struct {
	PlainText *string
	Challenge *string
	Duplicate bool
	Ignored   bool
	ChatID    *uuid.UUID
	RunID     *uuid.UUID
}

type IMChannelService struct {
	eventSource
	pool       *pgxpool.Pool
	queries    *db.Queries
	chats      *ChatService
	config     config.Config
	appOrigin  string
	jwtSecret  []byte
	now        func() time.Time
	logger     *slog.Logger
	Issues     *IssueService
	Weixin     *WeixinService
	HTTPClient *http.Client
	safeClient *http.Client

	RunPollInterval time.Duration
	ReplyTimeout    time.Duration

	slackBots sync.Map

	rootCtx    context.Context
	rootCancel context.CancelFunc
	sem        chan struct{}
	mu         sync.Mutex
	closed     bool
	wg         sync.WaitGroup
}

func NewIMChannelService(
	pool *pgxpool.Pool,
	queries *db.Queries,
	chats *ChatService,
	cfg config.Config,
	now func() time.Time,
	logger *slog.Logger,
) *IMChannelService {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	return &IMChannelService{
		pool:            pool,
		queries:         queries,
		chats:           chats,
		config:          cfg,
		appOrigin:       strings.TrimRight(config.Origin(cfg.AppURL), "/"),
		jwtSecret:       append([]byte(nil), cfg.JWTSecret...),
		now:             now,
		logger:          logger,
		safeClient:      newWebhookHTTPClient(cfg.AllowPrivateWebhookURLs || cfg.Env == "development"),
		RunPollInterval: imDefaultRunPollEvery,
		ReplyTimeout:    imDefaultReplyTimeout,
		rootCtx:         rootCtx,
		rootCancel:      rootCancel,
		sem:             make(chan struct{}, maxIMReplyWorkers),
	}
}

func (s *IMChannelService) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.wg.Wait()
		return
	}
	s.closed = true
	s.rootCancel()
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *IMChannelService) allowPrivateURLs() bool {
	return s.config.AllowPrivateWebhookURLs || s.HTTPClient != nil || s.config.Env == "development"
}

func (s *IMChannelService) outboundClient() *http.Client {
	if s.HTTPClient != nil {
		client := *s.HTTPClient
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return &client
	}
	return s.safeClient
}

func newIMWebhookToken() (string, error) {
	var buf [20]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate IM webhook token: %w", err)
	}
	return "bat_im_" + hex.EncodeToString(buf[:]), nil
}

func (s *IMChannelService) ListAgentChannels(
	ctx context.Context,
	wsID, agentID, viewerUserID uuid.UUID,
	viewerRole string,
) ([]MessagingChannelView, error) {
	if _, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err != nil {
		return nil, agentWriteError("get agent for messaging channels", err)
	}
	rows, err := s.queries.ListAgentMessagingChannels(ctx, db.ListAgentMessagingChannelsParams{
		WorkspaceID: wsID,
		AgentID:     pgconv.UUID(agentID),
	})
	if err != nil {
		return nil, fmt.Errorf("list agent messaging channels: %w", err)
	}
	out := make([]MessagingChannelView, 0, len(rows))
	for _, row := range rows {
		out = append(out, toMessagingChannelViewForViewer(row, s.appOrigin, viewerUserID, viewerRole))
	}
	return out, nil
}

func (s *IMChannelService) UpsertChannel(
	ctx context.Context,
	wsID, agentID, callerUserID uuid.UUID,
	callerRole, provider string,
	in UpsertIMChannelInput,
) (MessagingChannelView, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if !IsIMBotProvider(provider) {
		return MessagingChannelView{}, ErrValidation{Field: "provider", Message: "provider must be feishu, wecom, dingtalk, telegram or slack"}
	}
	agent, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID})
	if err != nil {
		return MessagingChannelView{}, agentWriteError("get agent for IM channel", err)
	}
	if agent.ArchivedAt.Valid {
		return MessagingChannelView{}, ErrAgentAlreadyArchived
	}

	var saved db.AgentMessagingChannel
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		existingList, err := q.ListAgentProviderMessagingChannels(ctx, db.ListAgentProviderMessagingChannelsParams{
			WorkspaceID: wsID,
			AgentID:     agentID,
			Provider:    provider,
		})
		if err != nil {
			return fmt.Errorf("load existing IM channels: %w", err)
		}

		var target *db.AgentMessagingChannel
		for i := range existingList {
			if existingList[i].OwnerUserID == callerUserID {
				target = &existingList[i]
				break
			}
		}
		if target == nil && len(existingList) > 0 {
			if !CanAdministerWorkspace(callerRole) {
				return ErrMessagingChannelForbidden
			}
			target = &existingList[0]
		}

		externalBotID := ""
		appID := ""
		baseURL := ""
		botTokenEnc := ""
		signingSecretEnc := ""
		webhookToken := ""
		if target != nil {
			externalBotID = target.ExternalBotID
			appID = target.AppID
			baseURL = target.BaseUrl
			botTokenEnc = target.BotTokenEnc
			signingSecretEnc = target.SigningSecretEnc
			webhookToken = target.WebhookToken
		}

		if in.ExternalBotID != nil {
			externalBotID = strings.TrimSpace(*in.ExternalBotID)
			if len(externalBotID) > 256 || strings.ContainsFunc(externalBotID, unicode.IsControl) {
				return ErrValidation{Field: "external_bot_id", Message: "bot mention identifier must be at most 256 bytes without control characters"}
			}
		}
		if in.AppID != nil {
			cleanAppID := strings.TrimSpace(*in.AppID)
			if len(cleanAppID) > 256 || strings.ContainsRune(cleanAppID, 0) {
				return ErrValidation{Field: "app_id", Message: "app_id must be at most 256 bytes without NUL"}
			}
			appID = cleanAppID
		}
		if in.BaseURL != nil {
			cleanBase, bErr := validateWebhookTargetURL(*in.BaseURL, s.allowPrivateURLs())
			if bErr != nil {
				var vErr ErrValidation
				if errors.As(bErr, &vErr) {
					return ErrValidation{Field: "base_url", Message: strings.ReplaceAll(vErr.Message, "target_url", "base_url")}
				}
				return bErr
			}
			baseURL = strings.TrimRight(cleanBase, "/")
		}
		if in.BotToken != nil {
			trimmed := strings.TrimSpace(*in.BotToken)
			if len(trimmed) > 4096 || strings.ContainsRune(trimmed, 0) {
				return ErrValidation{Field: "bot_token", Message: "bot_token must be at most 4096 bytes without NUL"}
			}
			if trimmed == "" {
				botTokenEnc = ""
			} else {
				enc, encErr := encryptWorkspaceSecretString(ctx, q, wsID, s.jwtSecret, s.now(), trimmed)
				if encErr != nil {
					return fmt.Errorf("encrypt IM bot token: %w", encErr)
				}
				botTokenEnc = enc
			}
		}
		if in.SigningSecret != nil {
			trimmed := strings.TrimSpace(*in.SigningSecret)
			if len(trimmed) > 4096 || strings.ContainsRune(trimmed, 0) {
				return ErrValidation{Field: "signing_secret", Message: "signing_secret must be at most 4096 bytes without NUL"}
			}
			if trimmed == "" {
				signingSecretEnc = ""
			} else {
				enc, encErr := encryptWorkspaceSecretString(ctx, q, wsID, s.jwtSecret, s.now(), trimmed)
				if encErr != nil {
					return fmt.Errorf("encrypt IM signing secret: %w", encErr)
				}
				signingSecretEnc = enc
			}
		}
		rotate := in.RotateWebhookToken != nil && *in.RotateWebhookToken
		if webhookToken == "" || rotate {
			tok, tokErr := newIMWebhookToken()
			if tokErr != nil {
				return tokErr
			}
			webhookToken = tok
		}

		now := s.now()
		if target != nil && target.OwnerUserID != callerUserID {
			saved, err = q.UpdateIMBotMessagingChannelByID(ctx, db.UpdateIMBotMessagingChannelByIDParams{
				WorkspaceID:      wsID,
				ID:               target.ID,
				AppID:            appID,
				ExternalBotID:    externalBotID,
				BaseUrl:          baseURL,
				BotTokenEnc:      botTokenEnc,
				SigningSecretEnc: signingSecretEnc,
				WebhookToken:     webhookToken,
				UpdatedAt:        now,
			})
		} else {
			saved, err = q.UpsertIMBotMessagingChannel(ctx, db.UpsertIMBotMessagingChannelParams{
				WorkspaceID:      wsID,
				AgentID:          agentID,
				OwnerUserID:      callerUserID,
				Provider:         provider,
				AppID:            appID,
				ExternalBotID:    externalBotID,
				BaseUrl:          baseURL,
				BotTokenEnc:      botTokenEnc,
				SigningSecretEnc: signingSecretEnc,
				WebhookToken:     webhookToken,
				CreatedAt:        now,
			})
		}
		return err
	})
	if err != nil {
		return MessagingChannelView{}, err
	}

	s.publish(wsID, Actor{Type: ActorMember, ID: callerUserID}, EventMessagingChannelChanged, MessagingChannelChanged{
		ID:      saved.ID,
		AgentID: saved.AgentID,
	})
	return toMessagingChannelViewForViewer(saved, s.appOrigin, callerUserID, callerRole), nil
}

type parsedIMInboundEvent struct {
	SenderID          string
	Group             bool
	PlainText         *string
	Challenge         *string
	Ignored           bool
	EventKey          string
	ExternalThreadKey string
	Text              string
	SessionWebhook    string
	// mentionNames maps Feishu mention keys such as @_user_2 to display names.
	mentionNames map[string]string
	// The event addresses a Slack bot whose user ID neither the event nor the channel names.
	unresolvedSlackBot bool
}

func (s *IMChannelService) HandleInbound(ctx context.Context, req IMInboundRequest) (IMInboundResponse, error) {
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if !IsIMBotProvider(provider) {
		return IMInboundResponse{}, ErrMessagingChannelNotFound
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		return IMInboundResponse{}, ErrIMSignatureInvalid
	}
	row, err := s.queries.GetMessagingChannelByWebhookToken(ctx, token)
	if errors.Is(err, pgx.ErrNoRows) {
		return IMInboundResponse{}, ErrIMSignatureInvalid
	}
	if err != nil {
		return IMInboundResponse{}, fmt.Errorf("lookup IM channel by webhook token: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(row.WebhookToken), []byte(token)) != 1 ||
		row.Provider != provider || row.Status == "disconnected" {
		return IMInboundResponse{}, ErrIMSignatureInvalid
	}

	signingSecret := ""
	if row.SigningSecretEnc != "" {
		decrypted, decErr := decryptWorkspaceSecretString(ctx, s.queries, row.WorkspaceID, s.jwtSecret, row.SigningSecretEnc)
		if decErr != nil {
			return IMInboundResponse{}, ErrIMSignatureInvalid
		}
		signingSecret = decrypted
	}

	ev, err := s.parseChannelInbound(ctx, row, signingSecret, req)
	if err != nil {
		return IMInboundResponse{}, err
	}
	if ev.PlainText != nil {
		return IMInboundResponse{PlainText: ev.PlainText}, nil
	}
	if ev.Challenge != nil {
		return IMInboundResponse{Challenge: ev.Challenge}, nil
	}
	if ev.Ignored || ev.SenderID == "" || strings.ContainsRune(ev.SenderID, 0) || ev.EventKey == "" || ev.ExternalThreadKey == "" || strings.TrimSpace(ev.Text) == "" {
		return IMInboundResponse{Ignored: true}, nil
	}

	return s.processIMMessage(ctx, row, ev)
}

func (s *IMChannelService) parseChannelInbound(ctx context.Context, row db.AgentMessagingChannel, signingSecret string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	ev, err := s.verifyAndParseInbound(row.Provider, signingSecret, row.ExternalBotID, req)
	if err != nil || !ev.unresolvedSlackBot {
		return ev, err
	}
	if bot := s.slackBotUserID(ctx, row); bot != "" {
		ev.Text = strings.TrimSpace(stripSlackMention(ev.Text, bot))
		return ev, nil
	}
	// App mentions conventionally start with the addressed bot.
	if rest, ok := strings.CutPrefix(ev.Text, "<@"); ok {
		if _, after, ok := strings.Cut(rest, ">"); ok {
			ev.Text = strings.TrimSpace(after)
		}
	}
	return ev, nil
}

func stripSlackMention(text, bot string) string {
	for _, open := range []string{"<@" + bot + ">", "<@" + bot + "|"} {
		for {
			start := strings.Index(text, open)
			if start < 0 {
				break
			}
			end := strings.IndexByte(text[start:], '>')
			if end < 0 {
				break
			}
			before, after := text[:start], text[start+end+1:]
			// The spaces on both sides of the mention would otherwise remain as a double space.
			if strings.HasSuffix(before, " ") && strings.HasPrefix(after, " ") {
				after = after[1:]
			}
			text = before + after
		}
	}
	return text
}

// slackBotUserID asks Slack which user the bot token belongs to; the answer is
// cached per channel credential because it only changes with the token.
func (s *IMChannelService) slackBotUserID(ctx context.Context, row db.AgentMessagingChannel) string {
	if row.BotTokenEnc == "" {
		return ""
	}
	key := row.ID.String() + ":" + row.BotTokenEnc
	if cached, ok := s.slackBots.Load(key); ok {
		return cached.(string)
	}
	token, err := decryptWorkspaceSecretString(ctx, s.queries, row.WorkspaceID, s.jwtSecret, row.BotTokenEnc)
	if err != nil {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(row.BaseUrl), "/")
	switch {
	case base == "":
		base = "https://slack.com/api"
	case strings.HasSuffix(base, "/chat.postMessage"):
		base = strings.TrimSuffix(base, "/chat.postMessage")
	case hasNonRootPath(base):
		return ""
	}
	reqCtx, cancel := context.WithTimeout(ctx, imSendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+"/auth.test", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.outboundClient().Do(req)
	if err != nil {
		s.logger.Warn("resolve Slack bot identity failed", "channel_id", row.ID)
		return ""
	}
	defer resp.Body.Close()
	var body struct {
		OK     bool   `json:"ok"`
		UserID string `json:"user_id"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body) != nil || !body.OK || body.UserID == "" {
		return ""
	}
	s.slackBots.Store(key, body.UserID)
	return body.UserID
}

func (s *IMChannelService) verifyAndParseInbound(provider, signingSecret, bot string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	switch provider {
	case "feishu":
		return s.parseFeishuInbound(signingSecret, bot, req)
	case "slack":
		return s.parseSlackInbound(signingSecret, bot, req)
	case "telegram":
		return s.parseTelegramInbound(signingSecret, bot, req)
	case "dingtalk":
		return s.parseDingTalkInbound(signingSecret, req)
	case "wecom":
		return s.parseWeComInbound(signingSecret, bot, req)
	default:
		return parsedIMInboundEvent{}, ErrMessagingChannelNotFound
	}
}

func (s *IMChannelService) parseFeishuInbound(signingSecret, bot string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	if req.Method != http.MethodPost {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	ts := strings.TrimSpace(req.Headers.Get("X-Lark-Request-Timestamp"))
	nonce := strings.TrimSpace(req.Headers.Get("X-Lark-Request-Nonce"))
	sig := strings.TrimSpace(req.Headers.Get("X-Lark-Signature"))
	hasSigHeaders := ts != "" || nonce != "" || sig != ""

	if signingSecret != "" && hasSigHeaders {
		if ts == "" || nonce == "" || sig == "" {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		sum := sha256.Sum256([]byte(ts + nonce + signingSecret + string(req.RawBody)))
		expected := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(strings.ToLower(sig)), []byte(expected)) != 1 {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
	}

	var body struct {
		Type      string `json:"type"`
		Challenge string `json:"challenge"`
		Token     string `json:"token"`
		Header    struct {
			EventID   string `json:"event_id"`
			EventType string `json:"event_type"`
			Token     string `json:"token"`
		} `json:"header"`
		Event struct {
			Sender struct {
				SenderType string `json:"sender_type"`
				SenderID   struct {
					OpenID string `json:"open_id"`
				} `json:"sender_id"`
			} `json:"sender"`
			Message struct {
				ChatType string `json:"chat_type"`
				Mentions []struct {
					Key  string `json:"key"`
					Name string `json:"name"`
					ID   struct {
						OpenID string `json:"open_id"`
					} `json:"id"`
				} `json:"mentions"`
				MessageID   string `json:"message_id"`
				ChatID      string `json:"chat_id"`
				ThreadID    string `json:"thread_id"`
				RootID      string `json:"root_id"`
				MessageType string `json:"message_type"`
				Content     string `json:"content"`
			} `json:"message"`
		} `json:"event"`
	}
	if err := json.Unmarshal(req.RawBody, &body); err != nil {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}

	if body.Type == "url_verification" {
		if signingSecret != "" && !hasSigHeaders {
			if subtle.ConstantTimeCompare([]byte(body.Token), []byte(signingSecret)) != 1 {
				return parsedIMInboundEvent{}, ErrIMSignatureInvalid
			}
		}
		ch := body.Challenge
		return parsedIMInboundEvent{Challenge: &ch}, nil
	}

	if signingSecret != "" && !hasSigHeaders {
		return parsedIMInboundEvent{}, ErrIMSignatureInvalid
	}

	if body.Event.Sender.SenderType != "user" || body.Event.Sender.SenderID.OpenID == "" || body.Event.Message.MessageType != "text" {
		return parsedIMInboundEvent{Ignored: true}, nil
	}

	text := strings.TrimSpace(body.Event.Message.Content)
	var contentJSON struct {
		Text string `json:"text"`
	}
	if strings.HasPrefix(text, "{") && json.Unmarshal([]byte(text), &contentJSON) == nil {
		text = contentJSON.Text
	}
	group := body.Event.Message.ChatType != "p2p"
	botKeys := make(map[string]bool)
	names := make(map[string]string)
	for _, mention := range body.Event.Message.Mentions {
		if bot != "" && mention.ID.OpenID == bot && mention.Key != "" {
			botKeys[mention.Key] = true
		}
		if mention.Key != "" && mention.Name != "" {
			names[mention.Key] = mention.Name
		}
	}
	if group && len(botKeys) == 0 {
		return parsedIMInboundEvent{Ignored: true}, nil
	}
	if len(botKeys) > 0 {
		text = feishuMentionKey.ReplaceAllStringFunc(text, func(key string) string {
			if botKeys[key] {
				return ""
			}
			return key
		})
	}
	text = strings.TrimSpace(text)

	eventKey := strings.TrimSpace(body.Event.Message.MessageID)
	if eventKey == "" {
		eventKey = strings.TrimSpace(body.Header.EventID)
	}
	threadKey := strings.TrimSpace(body.Event.Message.ChatID)
	if body.Event.Message.ThreadID != "" && threadKey != "" {
		root := body.Event.Message.RootID
		if root == "" {
			root = body.Event.Message.MessageID
		}
		if root != "" {
			threadKey += ":" + root
		}
	}
	return parsedIMInboundEvent{
		SenderID: body.Event.Sender.SenderID.OpenID, Group: group,
		EventKey:          eventKey,
		ExternalThreadKey: threadKey,
		Text:              text,
		mentionNames:      names,
	}, nil
}

func (s *IMChannelService) parseSlackInbound(signingSecret, bot string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	if req.Method != http.MethodPost {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	if signingSecret != "" {
		tsStr := strings.TrimSpace(req.Headers.Get("X-Slack-Request-Timestamp"))
		sig := strings.TrimSpace(req.Headers.Get("X-Slack-Signature"))
		if tsStr == "" || sig == "" {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		tsSec, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		diff := s.now().Sub(time.Unix(tsSec, 0))
		if diff < -imTimestampSkewWindow || diff > imTimestampSkewWindow {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		mac := hmac.New(sha256.New, []byte(signingSecret))
		mac.Write([]byte("v0:" + tsStr + ":"))
		mac.Write(req.RawBody)
		expected := "v0=" + hex.EncodeToString(mac.Sum(nil))
		if subtle.ConstantTimeCompare([]byte(sig), []byte(expected)) != 1 {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
	}

	var body struct {
		Type           string `json:"type"`
		Challenge      string `json:"challenge"`
		Authorizations []struct {
			IsBot  bool   `json:"is_bot"`
			UserID string `json:"user_id"`
		} `json:"authorizations"`
		EventID string `json:"event_id"`
		Event   struct {
			Type        string `json:"type"`
			Subtype     string `json:"subtype"`
			BotID       string `json:"bot_id"`
			User        string `json:"user"`
			Text        string `json:"text"`
			ChannelType string `json:"channel_type"`
			Channel     string `json:"channel"`
			TS          string `json:"ts"`
			ThreadTS    string `json:"thread_ts"`
			ClientMsgID string `json:"client_msg_id"`
		} `json:"event"`
	}
	if err := json.Unmarshal(req.RawBody, &body); err != nil {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	if body.Type == "url_verification" {
		ch := body.Challenge
		return parsedIMInboundEvent{Challenge: &ch}, nil
	}
	dm := body.Event.Type == "message" && (body.Event.ChannelType == "im" || strings.HasPrefix(body.Event.Channel, "D"))
	if body.Event.BotID != "" || body.Event.Subtype != "" || body.Event.User == "" || (!dm && body.Event.Type != "app_mention") {
		return parsedIMInboundEvent{Ignored: true}, nil
	}
	eventKey := strings.TrimSpace(body.EventID)
	if eventKey == "" {
		eventKey = strings.TrimSpace(body.Event.ClientMsgID)
	}
	if eventKey == "" && body.Event.Channel != "" && body.Event.TS != "" {
		eventKey = body.Event.Channel + ":" + body.Event.TS
	}
	rootTS := strings.TrimSpace(body.Event.ThreadTS)
	if rootTS == "" && !dm {
		rootTS = strings.TrimSpace(body.Event.TS)
	}
	threadKey := ""
	if body.Event.Channel != "" && rootTS != "" {
		threadKey = body.Event.Channel + ":" + rootTS
	} else {
		threadKey = strings.TrimSpace(body.Event.Channel)
	}
	text := body.Event.Text
	for _, auth := range body.Authorizations {
		if auth.IsBot && auth.UserID != "" {
			bot = auth.UserID
			break
		}
	}
	unresolved := false
	if bot != "" {
		text = stripSlackMention(text, bot)
	} else if !dm && strings.Count(text, "<@") == 1 {
		// An app_mention with a single user mention unambiguously addresses this bot.
		before, target, _ := strings.Cut(text, "<@")
		if _, after, ok := strings.Cut(target, ">"); ok {
			text = before + after
		}
	} else if !dm {
		unresolved = strings.Contains(text, "<@")
	}
	text = strings.TrimSpace(text)
	return parsedIMInboundEvent{
		SenderID: body.Event.User, Group: !dm,
		EventKey:           eventKey,
		ExternalThreadKey:  threadKey,
		Text:               text,
		unresolvedSlackBot: unresolved,
	}, nil
}

func (s *IMChannelService) parseTelegramInbound(signingSecret, bot string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	if req.Method != http.MethodPost {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	if signingSecret != "" {
		got := req.Headers.Get("X-Telegram-Bot-Api-Secret-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(signingSecret)) != 1 {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
	}
	var body struct {
		UpdateID int64 `json:"update_id"`
		Message  *struct {
			ThreadID int64 `json:"message_thread_id"`
			From     *struct {
				ID    int64 `json:"id"`
				IsBot bool  `json:"is_bot"`
			} `json:"from"`
			Chat struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			} `json:"chat"`
			Text     string `json:"text"`
			Entities []struct {
				Type   string `json:"type"`
				Offset int    `json:"offset"`
				Length int    `json:"length"`
			} `json:"entities"`
			SenderChat json.RawMessage `json:"sender_chat"`
		} `json:"message"`
	}
	if err := json.Unmarshal(req.RawBody, &body); err != nil {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	if body.Message == nil || body.Message.From == nil || body.Message.From.ID <= 0 || body.Message.From.IsBot || len(body.Message.SenderChat) > 0 || body.Message.Text == "" {
		return parsedIMInboundEvent{Ignored: true}, nil
	}
	text := body.Message.Text
	group := body.Message.Chat.Type != "private"
	if group {
		if body.Message.Chat.Type != "group" && body.Message.Chat.Type != "supergroup" {
			return parsedIMInboundEvent{Ignored: true}, nil
		}
		units := utf16.Encode([]rune(text))
		mention := "@" + strings.TrimPrefix(bot, "@")
		addressed := false
		for _, entity := range body.Message.Entities {
			if bot == "" || entity.Offset < 0 || entity.Length <= 0 || entity.Offset > len(units)-entity.Length {
				continue
			}
			end := entity.Offset + entity.Length
			value := string(utf16.Decode(units[entity.Offset:end]))
			replacement := ""
			switch entity.Type {
			case "mention":
				if !strings.EqualFold(value, mention) {
					continue
				}
			case "bot_command":
				command, target, ok := strings.Cut(value, "@")
				if !ok || !strings.EqualFold("@"+target, mention) {
					continue
				}
				replacement = command
			default:
				continue
			}
			text = string(utf16.Decode(units[:entity.Offset])) + replacement + string(utf16.Decode(units[end:]))
			addressed = true
			break
		}
		if !addressed {
			return parsedIMInboundEvent{Ignored: true}, nil
		}
	}
	text = strings.TrimSpace(text)
	thread := strconv.FormatInt(body.Message.Chat.ID, 10)
	if body.Message.ThreadID > 0 {
		thread += ":" + strconv.FormatInt(body.Message.ThreadID, 10)
	}
	return parsedIMInboundEvent{
		SenderID: strconv.FormatInt(body.Message.From.ID, 10), Group: group,
		EventKey:          strconv.FormatInt(body.UpdateID, 10),
		ExternalThreadKey: thread,
		Text:              text,
	}, nil
}

func (s *IMChannelService) parseDingTalkInbound(signingSecret string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	if req.Method != http.MethodPost {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	if signingSecret != "" {
		tsStr := strings.TrimSpace(req.Headers.Get("timestamp"))
		if tsStr == "" {
			tsStr = strings.TrimSpace(req.Query.Get("timestamp"))
		}
		sign := strings.TrimSpace(req.Headers.Get("sign"))
		if sign == "" {
			sign = strings.TrimSpace(req.Query.Get("sign"))
		}
		if tsStr == "" || sign == "" {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		tsNum, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		var tsTime time.Time
		if tsNum > 1e11 {
			tsTime = time.UnixMilli(tsNum)
		} else {
			tsTime = time.Unix(tsNum, 0)
		}
		diff := s.now().Sub(tsTime)
		if diff < -imTimestampSkewWindow || diff > imTimestampSkewWindow {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		mac := hmac.New(sha256.New, []byte(signingSecret))
		mac.Write([]byte(tsStr + "\n" + signingSecret))
		expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if subtle.ConstantTimeCompare([]byte(sign), []byte(expected)) != 1 {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
	}

	var body struct {
		MsgID            string `json:"msgId"`
		ConversationID   string `json:"conversationId"`
		SenderID         string `json:"senderId"`
		ConversationType string `json:"conversationType"`
		IsInAtList       bool   `json:"isInAtList"`
		MsgType          string `json:"msgtype"`
		SenderType       string `json:"senderType"`
		SessionWebhook   string `json:"sessionWebhook"`
		Content          string `json:"content"`
		Text             struct {
			Content string `json:"content"`
		} `json:"text"`
	}
	if err := json.Unmarshal(req.RawBody, &body); err != nil {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	group := body.ConversationType != "1"
	if body.SenderID == "" || strings.EqualFold(body.SenderType, "bot") || (body.MsgType != "" && body.MsgType != "text") || (group && !body.IsInAtList) {
		return parsedIMInboundEvent{Ignored: true}, nil
	}
	text := strings.TrimSpace(body.Text.Content)
	if text == "" {
		text = strings.TrimSpace(body.Content)
	}
	return parsedIMInboundEvent{
		SenderID: body.SenderID, Group: group,
		EventKey:          strings.TrimSpace(body.MsgID),
		ExternalThreadKey: strings.TrimSpace(body.ConversationID),
		Text:              text,
		SessionWebhook:    strings.TrimSpace(body.SessionWebhook),
	}, nil
}

func wecomSHA1(parts ...string) string {
	cloned := slices.Clone(parts)
	slices.Sort(cloned)
	sum := sha1.Sum([]byte(strings.Join(cloned, "")))
	return hex.EncodeToString(sum[:])
}

func (s *IMChannelService) parseWeComInbound(signingSecret, bot string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	sig := strings.TrimSpace(req.Query.Get("msg_signature"))
	if sig == "" {
		sig = strings.TrimSpace(req.Query.Get("signature"))
	}
	if sig == "" {
		sig = strings.TrimSpace(req.Headers.Get("X-WeCom-Signature"))
	}
	ts := strings.TrimSpace(req.Query.Get("timestamp"))
	if ts == "" {
		ts = strings.TrimSpace(req.Headers.Get("X-WeCom-Timestamp"))
	}
	nonce := strings.TrimSpace(req.Query.Get("nonce"))
	if nonce == "" {
		nonce = strings.TrimSpace(req.Headers.Get("X-WeCom-Nonce"))
	}
	echostr := req.Query.Get("echostr")

	if signingSecret != "" {
		if sig == "" || ts == "" || nonce == "" {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
		sigLower := strings.ToLower(sig)
		exp3 := wecomSHA1(signingSecret, ts, nonce)
		valid := subtle.ConstantTimeCompare([]byte(sigLower), []byte(exp3)) == 1
		if !valid && req.Method == http.MethodGet && echostr != "" {
			exp4 := wecomSHA1(signingSecret, ts, nonce, echostr)
			valid = subtle.ConstantTimeCompare([]byte(sigLower), []byte(exp4)) == 1
		}
		if !valid {
			return parsedIMInboundEvent{}, ErrIMSignatureInvalid
		}
	}

	if req.Method == http.MethodGet {
		echo := echostr
		return parsedIMInboundEvent{PlainText: &echo}, nil
	}
	if req.Method != http.MethodPost {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}

	var sender, thread, msgID, text, kind, chatType, responseURL string
	trimmed := bytes.TrimSpace(req.RawBody)
	if len(trimmed) > 0 && trimmed[0] == '<' {
		var m struct {
			XMLName      xml.Name `xml:"xml"`
			MsgID        string   `xml:"MsgId"`
			ChatID       string   `xml:"ChatId"`
			FromUserName string   `xml:"FromUserName"`
			MsgType      string   `xml:"MsgType"`
			Content      string   `xml:"Content"`
			ChatType     string   `xml:"ChatType"`
		}
		if err := xml.Unmarshal(trimmed, &m); err != nil {
			return parsedIMInboundEvent{}, ErrIMPayloadInvalid
		}
		sender, thread, msgID, text, kind, chatType = m.FromUserName, m.ChatID, m.MsgID, m.Content, m.MsgType, m.ChatType
	} else {
		var m struct {
			MsgID    json.RawMessage `json:"msgid"`
			ChatID   string          `json:"chatid"`
			ChatType string          `json:"chattype"`
			MsgType  string          `json:"msgtype"`
			Content  string          `json:"content"`
			From     struct {
				UserID string `json:"userid"`
			} `json:"from"`
			Text struct {
				Content string `json:"content"`
			} `json:"text"`
			ResponseURL string `json:"response_url"`
		}
		if err := json.Unmarshal(trimmed, &m); err != nil {
			return parsedIMInboundEvent{}, ErrIMPayloadInvalid
		}
		sender, thread, msgID, text, kind, chatType = m.From.UserID, m.ChatID, strings.Trim(string(m.MsgID), `"`), m.Text.Content, m.MsgType, m.ChatType
		if text == "" {
			text = m.Content
		}
		responseURL = m.ResponseURL
	}
	group := chatType == "group" || (chatType != "single" && thread != "" && thread != sender)
	if sender == "" || (kind != "" && kind != "text") {
		return parsedIMInboundEvent{Ignored: true}, nil
	}
	if group {
		// WeCom includes the addressed bot's display name at the start of group text.
		rest, ok := strings.CutPrefix(strings.TrimSpace(text), "@"+strings.TrimPrefix(bot, "@"))
		first, _ := utf8.DecodeRuneInString(rest)
		// A command may follow the name directly, as in @bot/任务.
		if bot == "" || !ok || (rest != "" && !unicode.IsSpace(first) && first != '/' && first != '／') {
			return parsedIMInboundEvent{Ignored: true}, nil
		}
		text = rest
	}
	if thread == "" {
		thread = sender
	}
	return parsedIMInboundEvent{SenderID: sender, Group: group, EventKey: msgID, ExternalThreadKey: thread, Text: strings.TrimSpace(text), SessionWebhook: responseURL}, nil
}

func (s *IMChannelService) spawnReplyDelivery(
	row db.AgentMessagingChannel,
	userID, chatID uuid.UUID,
	userMsg db.ChatMessage,
	runID uuid.UUID,
	externalThreadKey, sessionWebhook string,
) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		case <-s.rootCtx.Done():
			return
		}
		reply := s.waitForRunReply(s.rootCtx, row.WorkspaceID, userID, chatID, userMsg, runID)
		if reply == "" || s.rootCtx.Err() != nil {
			return
		}
		s.recordReplyDelivery(s.rootCtx, row, s.deliverOutboundReply(s.rootCtx, row, externalThreadKey, sessionWebhook, reply))
	}()
}

// The inbound event is already committed, so a failed reply is surfaced on the channel instead of to the platform.
func (s *IMChannelService) recordReplyDelivery(ctx context.Context, row db.AgentMessagingChannel, err error) {
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.logger.Warn("IM outbound reply failed", "provider", row.Provider, "channel_id", row.ID, "error", err)
		_ = s.queries.UpdateMessagingChannelStatus(ctx, db.UpdateMessagingChannelStatusParams{
			ID:        row.ID,
			Status:    "error",
			LastError: truncateInboxText(err.Error(), 300),
			UpdatedAt: s.now(),
		})
		return
	}
	_ = s.queries.UpdateMessagingChannelLastMessage(ctx, db.UpdateMessagingChannelLastMessageParams{
		ID:            row.ID,
		WorkspaceID:   row.WorkspaceID,
		LastMessageAt: pgconv.Timestamptz(s.now()),
	})
}

func (s *IMChannelService) waitForRunReply(
	ctx context.Context,
	wsID, ownerUserID, chatID uuid.UUID,
	userMsg db.ChatMessage,
	runID uuid.UUID,
) string {
	pollEvery := s.RunPollInterval
	if pollEvery <= 0 {
		pollEvery = imDefaultRunPollEvery
	}
	timeout := s.ReplyTimeout
	if timeout <= 0 {
		timeout = imDefaultReplyTimeout
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()

	check := func() (db.Run, bool) {
		run, err := s.queries.GetRunInternal(ctx, db.GetRunInternalParams{
			WorkspaceID: wsID,
			ID:          runID,
		})
		if err != nil {
			return db.Run{}, false
		}
		switch run.Status {
		case "completed", "failed", "cancelled":
			return run, true
		default:
			return run, false
		}
	}

	terminalRun, done := check()
	for !done {
		select {
		case <-ctx.Done():
			return ""
		case <-deadline.C:
			// A run nobody claimed stays queued; tell the sender once instead of staying silent.
			if terminalRun.Status != "queued" {
				return ""
			}
			preference, err := imReplyLanguage(ctx, s.queries, wsID, ownerUserID)
			if err != nil {
				s.logger.Warn("read messaging notification language", "workspace_id", wsID, "error", err)
			}
			return locale.Text(preference, "智能体现在不可用，你的消息已保存在 Baton，它恢复后会在 Baton 中处理。", "The agent is not available right now. Your message was saved in Baton and will be handled there when the agent is back.")
		case <-ticker.C:
			terminalRun, done = check()
		}
	}

	detail, err := s.chats.Get(ctx, wsID, ownerUserID, chatID, ChatGetInput{Limit: 20})
	if err == nil {
		for i := len(detail.Messages) - 1; i >= 0; i-- {
			m := detail.Messages[i]
			if m.Role == "assistant" && m.RunID.Valid && m.RunID.Bytes == runID {
				if body := strings.TrimSpace(m.Body); body != "" {
					return body
				}
			}
		}
		for i := len(detail.Messages) - 1; i >= 0; i-- {
			m := detail.Messages[i]
			if m.Role == "assistant" && m.TurnSeq >= userMsg.TurnSeq {
				if body := strings.TrimSpace(m.Body); body != "" {
					return body
				}
			}
		}
	}

	if terminalRun.Status == "completed" {
		return ""
	}
	preference, err := imReplyLanguage(ctx, s.queries, wsID, ownerUserID)
	if err != nil {
		s.logger.Warn("read messaging notification language", "workspace_id", wsID, "error", err)
	}
	if terminalRun.Status == "cancelled" {
		return locale.Text(preference, "运行已取消。", "Run canceled.")
	}
	return localizedRunFailure(preference, PublicRunFailureMessage(terminalRun.Status, terminalRun.FailureKind, terminalRun.FailureMessage))
}

func (s *IMChannelService) deliverOutboundReply(
	ctx context.Context,
	row db.AgentMessagingChannel,
	externalThreadKey, sessionWebhook, reply string,
) error {
	if sessionWebhook == "" && isFixedGroupWebhook(row.Provider, row.BaseUrl) {
		return errors.New("messaging channel requires a conversation-aware reply endpoint")
	}
	return s.postIMReply(ctx, row, externalThreadKey, sessionWebhook, reply)
}

func (s *IMChannelService) postIMReply(ctx context.Context, row db.AgentMessagingChannel, externalThreadKey, sessionWebhook, reply string) error {
	botToken := ""
	if row.BotTokenEnc != "" {
		dec, err := decryptWorkspaceSecretString(ctx, s.queries, row.WorkspaceID, s.jwtSecret, row.BotTokenEnc)
		if err != nil {
			return fmt.Errorf("decrypt bot token: %w", err)
		}
		botToken = dec
	}
	baseURL := strings.TrimRight(strings.TrimSpace(row.BaseUrl), "/")
	targetURL, headers, body, err := s.buildOutboundRequest(row.Provider, baseURL, botToken, externalThreadKey, sessionWebhook, reply)
	if err != nil {
		return err
	}
	if targetURL == "" {
		return errors.New("messaging channel has no reply destination")
	}

	reqCtx, cancel := context.WithTimeout(ctx, imSendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.outboundClient().Do(req)
	if err != nil {
		// Telegram and session callback URLs can contain credentials.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return fmt.Errorf("deliver IM reply: %w", urlErr.Err)
		}
		return fmt.Errorf("deliver IM reply: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("IM outbound status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read IM reply acknowledgment: %w", err)
	}
	var ack struct {
		OK        *bool `json:"ok"`
		Code      int   `json:"code"`
		ErrorCode int   `json:"errcode"`
	}
	if json.Unmarshal(data, &ack) == nil && ((ack.OK != nil && !*ack.OK) || ack.Code != 0 || ack.ErrorCode != 0) {
		return errors.New("messaging platform rejected the reply")
	}
	return nil
}

func hasNonRootPath(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && u.Path != "" && u.Path != "/"
}

func (s *IMChannelService) sessionReplyURL(raw, configured, providerHost string) (string, error) {
	value, err := validateWebhookTargetURL(raw, s.allowPrivateURLs())
	if err != nil {
		return "", err
	}
	u, err := url.Parse(value)
	if err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, providerHost) {
		return value, nil
	}
	base, baseErr := url.Parse(configured)
	if err == nil && baseErr == nil && base.Host != "" && base.Scheme == u.Scheme && strings.EqualFold(base.Host, u.Host) {
		return value, nil
	}
	return "", errors.New("messaging session URL does not belong to the configured provider")
}

func (s *IMChannelService) buildOutboundRequest(
	provider, baseURL, botToken, externalThreadKey, sessionWebhook, reply string,
) (targetURL string, headers map[string]string, payload []byte, err error) {
	headers = make(map[string]string)
	if sessionWebhook != "" && isFixedGroupWebhook(provider, sessionWebhook) {
		return "", nil, nil, errors.New("invalid messaging session reply destination")
	}
	switch provider {
	case "feishu":
		if baseURL == "" && botToken == "" {
			return "", nil, nil, nil
		}
		if baseURL == "" {
			baseURL = "https://open.feishu.cn"
		}
		if botToken != "" {
			headers["Authorization"] = "Bearer " + botToken
		}
		chatID, root, topic := strings.Cut(externalThreadKey, ":")
		if hasNonRootPath(baseURL) {
			targetURL = baseURL
			msg := map[string]any{
				"msg_type": "text",
				"content":  map[string]string{"text": reply},
				"chat_id":  chatID,
			}
			if topic {
				msg["root_id"] = root
			}
			payload, err = json.Marshal(msg)
			return
		}
		contentBytes, _ := json.Marshal(map[string]string{"text": reply})
		msg := map[string]any{
			"msg_type": "text",
			"content":  string(contentBytes),
		}
		if topic {
			targetURL = baseURL + "/open-apis/im/v1/messages/" + url.PathEscape(root) + "/reply"
			msg["reply_in_thread"] = true
		} else {
			targetURL = baseURL + "/open-apis/im/v1/messages?receive_id_type=chat_id"
			msg["receive_id"] = chatID
		}
		payload, err = json.Marshal(msg)
		return

	case "slack":
		if baseURL == "" && botToken == "" {
			return "", nil, nil, nil
		}
		channelID, threadTS, _ := strings.Cut(externalThreadKey, ":")
		if botToken != "" {
			headers["Authorization"] = "Bearer " + botToken
		}
		if baseURL != "" && hasNonRootPath(baseURL) {
			targetURL = baseURL
		} else {
			if baseURL == "" {
				baseURL = "https://slack.com/api"
			}
			targetURL = baseURL + "/chat.postMessage"
		}
		msg := map[string]any{
			"channel": channelID,
			"text":    reply,
		}
		if threadTS != "" {
			msg["thread_ts"] = threadTS
		}
		payload, err = json.Marshal(msg)
		return

	case "telegram":
		if baseURL == "" && botToken == "" {
			return "", nil, nil, nil
		}
		if baseURL == "" {
			baseURL = "https://api.telegram.org"
		}
		if hasNonRootPath(baseURL) {
			targetURL = baseURL
		} else {
			targetURL = baseURL + "/bot" + botToken + "/sendMessage"
		}
		chatID, topicID, topic := strings.Cut(externalThreadKey, ":")
		msg := map[string]any{"chat_id": chatID, "text": reply}
		if topic {
			id, parseErr := strconv.ParseInt(topicID, 10, 64)
			if parseErr != nil {
				return "", nil, nil, errors.New("invalid Telegram topic")
			}
			msg["message_thread_id"] = id
		}
		payload, err = json.Marshal(msg)
		return

	case "dingtalk":
		target := baseURL
		if sessionWebhook != "" {
			validated, vErr := s.sessionReplyURL(sessionWebhook, baseURL, "oapi.dingtalk.com")
			if vErr != nil {
				return "", nil, nil, vErr
			}
			target = validated
		}
		if target == "" {
			return "", nil, nil, nil
		}
		if botToken != "" && sessionWebhook == "" {
			headers["Authorization"] = "Bearer " + botToken
		}
		if hasNonRootPath(target) {
			targetURL = target
		} else {
			targetURL = target + "/robot/send"
		}
		payload, err = json.Marshal(map[string]any{
			"msgtype":        "text",
			"text":           map[string]string{"content": reply},
			"conversationId": externalThreadKey,
		})
		return

	case "wecom":
		if sessionWebhook != "" {
			targetURL, err = s.sessionReplyURL(sessionWebhook, baseURL, "qyapi.weixin.qq.com")
			if err != nil {
				return
			}
			payload, err = json.Marshal(map[string]any{"msgtype": "text", "text": map[string]string{"content": reply}})
			return
		}
		if baseURL == "" && botToken == "" {
			return "", nil, nil, nil
		}
		if baseURL == "" {
			baseURL = "https://qyapi.weixin.qq.com"
		}
		if hasNonRootPath(baseURL) {
			targetURL = baseURL
		} else {
			targetURL = baseURL + "/cgi-bin/webhook/send"
			if botToken != "" {
				targetURL += "?key=" + url.QueryEscape(botToken)
			}
		}
		payload, err = json.Marshal(map[string]any{
			"msgtype": "text",
			"chatid":  externalThreadKey,
			"text":    map[string]string{"content": reply},
		})
		return
	}
	return "", nil, nil, nil
}
