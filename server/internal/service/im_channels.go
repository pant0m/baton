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

	feishuMentionPattern = regexp.MustCompile(`@_user_\d+|@_all`)
	slackMentionPattern  = regexp.MustCompile(`<@[A-Z0-9]+>`)
)

func IsIMBotProvider(provider string) bool {
	switch provider {
	case "feishu", "wecom", "dingtalk", "telegram", "slack":
		return true
	default:
		return false
	}
}

func imProviderDisplayName(provider string) string {
	switch provider {
	case "feishu":
		return "Feishu"
	case "wecom":
		return "WeCom"
	case "dingtalk":
		return "DingTalk"
	case "telegram":
		return "Telegram"
	case "slack":
		return "Slack"
	default:
		return provider
	}
}

type UpsertIMChannelInput struct {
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
	HTTPClient *http.Client
	safeClient *http.Client

	RunPollInterval time.Duration
	ReplyTimeout    time.Duration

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
		safeClient:      newWebhookHTTPClient(cfg.AllowPrivateWebhookURLs),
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
		return s.HTTPClient
	}
	if s.config.Env == "development" {
		return &http.Client{Timeout: imSendTimeout}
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

		appID := ""
		baseURL := ""
		botTokenEnc := ""
		signingSecretEnc := ""
		webhookToken := ""
		if target != nil {
			appID = target.AppID
			baseURL = target.BaseUrl
			botTokenEnc = target.BotTokenEnc
			signingSecretEnc = target.SigningSecretEnc
			webhookToken = target.WebhookToken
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
				enc, encErr := EncryptWeixinToken(s.jwtSecret, trimmed)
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
				enc, encErr := EncryptWeixinToken(s.jwtSecret, trimmed)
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
	PlainText         *string
	Challenge         *string
	Ignored           bool
	EventKey          string
	ExternalThreadKey string
	Text              string
	SessionWebhook    string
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
		decrypted, decErr := DecryptWeixinToken(s.jwtSecret, row.SigningSecretEnc)
		if decErr != nil {
			return IMInboundResponse{}, ErrIMSignatureInvalid
		}
		signingSecret = decrypted
	}

	ev, err := s.verifyAndParseInbound(provider, signingSecret, req)
	if err != nil {
		return IMInboundResponse{}, err
	}
	if ev.PlainText != nil {
		return IMInboundResponse{PlainText: ev.PlainText}, nil
	}
	if ev.Challenge != nil {
		return IMInboundResponse{Challenge: ev.Challenge}, nil
	}
	if ev.Ignored || ev.EventKey == "" || ev.ExternalThreadKey == "" || strings.TrimSpace(ev.Text) == "" {
		return IMInboundResponse{Ignored: true}, nil
	}

	now := s.now()
	inserted, err := s.queries.InsertIMInboundDedup(ctx, db.InsertIMInboundDedupParams{
		ChannelID: row.ID,
		EventKey:  ev.EventKey,
		CreatedAt: now,
	})
	if err != nil {
		return IMInboundResponse{}, fmt.Errorf("insert IM inbound dedup: %w", err)
	}
	if inserted == 0 {
		return IMInboundResponse{Duplicate: true}, nil
	}

	chatID, err := s.resolveOrCreateThreadChat(ctx, row, ev.ExternalThreadKey)
	if err != nil {
		return IMInboundResponse{}, err
	}
	sendRes, err := s.chats.SendMessage(ctx, row.WorkspaceID, row.OwnerUserID, chatID, SendChatMessageInput{
		Body:       ev.Text,
		BusyAction: "queue",
	})
	if errors.Is(err, ErrChatNotFound) || errors.Is(err, ErrChatArchived) {
		chatID, err = s.createFreshThreadChat(ctx, row, ev.ExternalThreadKey)
		if err == nil {
			sendRes, err = s.chats.SendMessage(ctx, row.WorkspaceID, row.OwnerUserID, chatID, SendChatMessageInput{
				Body:       ev.Text,
				BusyAction: "queue",
			})
		}
	}
	if err != nil {
		return IMInboundResponse{}, err
	}

	_ = s.queries.UpdateMessagingChannelLastMessage(ctx, db.UpdateMessagingChannelLastMessageParams{
		ID:            row.ID,
		LastMessageAt: pgconv.Timestamptz(now),
	})
	s.publish(row.WorkspaceID, Actor{Type: ActorMember, ID: row.OwnerUserID}, EventMessagingChannelChanged, MessagingChannelChanged{
		ID:      row.ID,
		AgentID: row.AgentID,
	})

	var runIDPtr *uuid.UUID
	if sendRes.Run != nil {
		rid := sendRes.Run.ID
		runIDPtr = &rid
		s.spawnReplyDelivery(row, chatID, sendRes.Message, rid, ev.ExternalThreadKey, ev.SessionWebhook)
	}

	return IMInboundResponse{
		ChatID: &chatID,
		RunID:  runIDPtr,
	}, nil
}

func (s *IMChannelService) verifyAndParseInbound(provider, signingSecret string, req IMInboundRequest) (parsedIMInboundEvent, error) {
	switch provider {
	case "feishu":
		return s.parseFeishuInbound(signingSecret, req)
	case "slack":
		return s.parseSlackInbound(signingSecret, req)
	case "telegram":
		return s.parseTelegramInbound(signingSecret, req)
	case "dingtalk":
		return s.parseDingTalkInbound(signingSecret, req)
	case "wecom":
		return s.parseWeComInbound(signingSecret, req)
	default:
		return parsedIMInboundEvent{}, ErrMessagingChannelNotFound
	}
}

func (s *IMChannelService) parseFeishuInbound(signingSecret string, req IMInboundRequest) (parsedIMInboundEvent, error) {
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
			} `json:"sender"`
			Message struct {
				MessageID   string `json:"message_id"`
				ChatID      string `json:"chat_id"`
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

	if body.Event.Sender.SenderType != "user" {
		return parsedIMInboundEvent{Ignored: true}, nil
	}

	text := strings.TrimSpace(body.Event.Message.Content)
	var contentJSON struct {
		Text string `json:"text"`
	}
	if strings.HasPrefix(text, "{") && json.Unmarshal([]byte(text), &contentJSON) == nil {
		text = contentJSON.Text
	}
	text = strings.TrimSpace(feishuMentionPattern.ReplaceAllString(text, ""))

	eventKey := strings.TrimSpace(body.Event.Message.MessageID)
	if eventKey == "" {
		eventKey = strings.TrimSpace(body.Header.EventID)
	}
	threadKey := strings.TrimSpace(body.Event.Message.ChatID)
	return parsedIMInboundEvent{
		EventKey:          eventKey,
		ExternalThreadKey: threadKey,
		Text:              text,
	}, nil
}

func (s *IMChannelService) parseSlackInbound(signingSecret string, req IMInboundRequest) (parsedIMInboundEvent, error) {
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
		Type      string `json:"type"`
		Challenge string `json:"challenge"`
		EventID   string `json:"event_id"`
		Event     struct {
			Type        string `json:"type"`
			Subtype     string `json:"subtype"`
			BotID       string `json:"bot_id"`
			User        string `json:"user"`
			Text        string `json:"text"`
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
	if body.Event.BotID != "" || body.Event.Subtype != "" {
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
	if rootTS == "" {
		rootTS = strings.TrimSpace(body.Event.TS)
	}
	threadKey := ""
	if body.Event.Channel != "" && rootTS != "" {
		threadKey = body.Event.Channel + ":" + rootTS
	} else {
		threadKey = strings.TrimSpace(body.Event.Channel)
	}
	text := strings.TrimSpace(slackMentionPattern.ReplaceAllString(body.Event.Text, ""))
	return parsedIMInboundEvent{
		EventKey:          eventKey,
		ExternalThreadKey: threadKey,
		Text:              text,
	}, nil
}

func (s *IMChannelService) parseTelegramInbound(signingSecret string, req IMInboundRequest) (parsedIMInboundEvent, error) {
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
			MessageID int64 `json:"message_id"`
			From      *struct {
				ID    int64 `json:"id"`
				IsBot bool  `json:"is_bot"`
			} `json:"from"`
			Chat struct {
				ID int64 `json:"id"`
			} `json:"chat"`
			Text    string `json:"text"`
			Caption string `json:"caption"`
		} `json:"message"`
	}
	if err := json.Unmarshal(req.RawBody, &body); err != nil {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	if body.Message == nil || (body.Message.From != nil && body.Message.From.IsBot) {
		return parsedIMInboundEvent{Ignored: true}, nil
	}
	text := strings.TrimSpace(body.Message.Text)
	if text == "" {
		text = strings.TrimSpace(body.Message.Caption)
	}
	return parsedIMInboundEvent{
		EventKey:          strconv.FormatInt(body.UpdateID, 10),
		ExternalThreadKey: strconv.FormatInt(body.Message.Chat.ID, 10),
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
		MsgID          string `json:"msgId"`
		ConversationID string `json:"conversationId"`
		SenderType     string `json:"senderType"`
		SessionWebhook string `json:"sessionWebhook"`
		Content        string `json:"content"`
		Text           struct {
			Content string `json:"content"`
		} `json:"text"`
	}
	if err := json.Unmarshal(req.RawBody, &body); err != nil {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	if strings.EqualFold(body.SenderType, "bot") {
		return parsedIMInboundEvent{Ignored: true}, nil
	}
	text := strings.TrimSpace(body.Text.Content)
	if text == "" {
		text = strings.TrimSpace(body.Content)
	}
	return parsedIMInboundEvent{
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

func (s *IMChannelService) parseWeComInbound(signingSecret string, req IMInboundRequest) (parsedIMInboundEvent, error) {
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

	trimmed := bytes.TrimSpace(req.RawBody)
	if len(trimmed) > 0 && trimmed[0] == '<' {
		var xmlMsg struct {
			XMLName      xml.Name `xml:"xml"`
			MsgID        string   `xml:"MsgId"`
			ChatID       string   `xml:"ChatId"`
			FromUserName string   `xml:"FromUserName"`
			MsgType      string   `xml:"MsgType"`
			Content      string   `xml:"Content"`
		}
		if err := xml.Unmarshal(trimmed, &xmlMsg); err != nil {
			return parsedIMInboundEvent{}, ErrIMPayloadInvalid
		}
		threadKey := strings.TrimSpace(xmlMsg.ChatID)
		if threadKey == "" {
			threadKey = strings.TrimSpace(xmlMsg.FromUserName)
		}
		return parsedIMInboundEvent{
			EventKey:          strings.TrimSpace(xmlMsg.MsgID),
			ExternalThreadKey: threadKey,
			Text:              strings.TrimSpace(xmlMsg.Content),
		}, nil
	}

	var body struct {
		MsgID   json.RawMessage `json:"msgid"`
		ChatID  string          `json:"chatid"`
		MsgType string          `json:"msgtype"`
		Content string          `json:"content"`
		From    struct {
			UserID string `json:"userid"`
		} `json:"from"`
		Text struct {
			Content string `json:"content"`
		} `json:"text"`
	}
	if err := json.Unmarshal(trimmed, &body); err != nil {
		return parsedIMInboundEvent{}, ErrIMPayloadInvalid
	}
	msgID := strings.Trim(strings.TrimSpace(string(body.MsgID)), `"`)
	threadKey := strings.TrimSpace(body.ChatID)
	if threadKey == "" {
		threadKey = strings.TrimSpace(body.From.UserID)
	}
	text := strings.TrimSpace(body.Text.Content)
	if text == "" {
		text = strings.TrimSpace(body.Content)
	}
	return parsedIMInboundEvent{
		EventKey:          msgID,
		ExternalThreadKey: threadKey,
		Text:              text,
	}, nil
}

func (s *IMChannelService) resolveOrCreateThreadChat(ctx context.Context, row db.AgentMessagingChannel, externalThreadKey string) (uuid.UUID, error) {
	sess, err := s.queries.GetIMThreadSession(ctx, db.GetIMThreadSessionParams{
		ChannelID:         row.ID,
		ExternalThreadKey: externalThreadKey,
	})
	if err == nil {
		chat, chatErr := s.queries.GetChatInternal(ctx, db.GetChatInternalParams{
			WorkspaceID: row.WorkspaceID,
			ID:          sess.ChatID,
		})
		if chatErr == nil && !chat.ArchivedAt.Valid {
			return chat.ID, nil
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("lookup IM thread session: %w", err)
	}
	return s.createFreshThreadChat(ctx, row, externalThreadKey)
}

func (s *IMChannelService) createFreshThreadChat(ctx context.Context, row db.AgentMessagingChannel, externalThreadKey string) (uuid.UUID, error) {
	agent, err := s.queries.GetAgent(ctx, db.GetAgentParams{
		WorkspaceID: row.WorkspaceID,
		ID:          row.AgentID,
	})
	if err != nil {
		return uuid.Nil, agentWriteError("get agent for IM chat", err)
	}
	if agent.ArchivedAt.Valid {
		return uuid.Nil, ErrAgentAlreadyArchived
	}
	title := imProviderDisplayName(row.Provider) + " · " + strings.TrimSpace(agent.Name)
	if utf8.RuneCountInString(title) > 200 {
		title = string([]rune(title)[:200])
	}
	chat, err := s.chats.Create(ctx, row.WorkspaceID, row.OwnerUserID, CreateChatInput{
		AgentID:    row.AgentID,
		Title:      title,
		Visibility: ChatVisibilityPrivate,
	})
	if err != nil {
		return uuid.Nil, err
	}
	if _, err := s.queries.UpsertIMThreadSession(ctx, db.UpsertIMThreadSessionParams{
		WorkspaceID:       row.WorkspaceID,
		ChannelID:         row.ID,
		ExternalThreadKey: externalThreadKey,
		ChatID:            chat.ID,
		UpdatedAt:         s.now(),
	}); err != nil {
		return uuid.Nil, fmt.Errorf("upsert IM thread session: %w", err)
	}
	return chat.ID, nil
}

func (s *IMChannelService) spawnReplyDelivery(
	row db.AgentMessagingChannel,
	chatID uuid.UUID,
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
		reply := s.waitForRunReply(s.rootCtx, row.WorkspaceID, row.OwnerUserID, chatID, userMsg, runID)
		if reply == "" || s.rootCtx.Err() != nil {
			return
		}
		if err := s.deliverOutboundReply(s.rootCtx, row, externalThreadKey, sessionWebhook, reply); err != nil && s.rootCtx.Err() == nil {
			s.logger.Warn("IM outbound reply failed", "provider", row.Provider, "channel_id", row.ID, "error", err)
			_ = s.queries.UpdateMessagingChannelStatus(s.rootCtx, db.UpdateMessagingChannelStatusParams{
				ID:        row.ID,
				Status:    "error",
				LastError: truncateInboxText(err.Error(), 300),
				UpdatedAt: s.now(),
			})
			return
		}
		_ = s.queries.UpdateMessagingChannelLastMessage(s.rootCtx, db.UpdateMessagingChannelLastMessageParams{
			ID:            row.ID,
			LastMessageAt: pgconv.Timestamptz(s.now()),
		})
	}()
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
			return ""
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
	preference, err := memberInterfaceLanguage(ctx, s.queries, wsID, ownerUserID)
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
	botToken := ""
	if row.BotTokenEnc != "" {
		dec, err := DecryptWeixinToken(s.jwtSecret, row.BotTokenEnc)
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
		return nil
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
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("IM outbound status %d", resp.StatusCode)
	}
	return nil
}

func hasNonRootPath(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && u.Path != "" && u.Path != "/"
}

func (s *IMChannelService) buildOutboundRequest(
	provider, baseURL, botToken, externalThreadKey, sessionWebhook, reply string,
) (targetURL string, headers map[string]string, payload []byte, err error) {
	headers = make(map[string]string)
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
		if hasNonRootPath(baseURL) {
			targetURL = baseURL
			payload, err = json.Marshal(map[string]any{
				"msg_type": "text",
				"content":  map[string]string{"text": reply},
				"chat_id":  externalThreadKey,
			})
			return
		}
		targetURL = baseURL + "/open-apis/im/v1/messages?receive_id_type=chat_id"
		contentBytes, _ := json.Marshal(map[string]string{"text": reply})
		payload, err = json.Marshal(map[string]any{
			"receive_id": externalThreadKey,
			"msg_type":   "text",
			"content":    string(contentBytes),
		})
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
		payload, err = json.Marshal(map[string]any{
			"chat_id": externalThreadKey,
			"text":    reply,
		})
		return

	case "dingtalk":
		target := baseURL
		if target == "" && sessionWebhook != "" {
			validated, vErr := validateWebhookTargetURL(sessionWebhook, s.allowPrivateURLs())
			if vErr == nil {
				target = validated
			}
		}
		if target == "" {
			return "", nil, nil, nil
		}
		if botToken != "" {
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
