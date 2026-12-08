package service

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	qrcode "github.com/skip2/go-qrcode"

	"baton/server/internal/config"
	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	DefaultWeixinILinkBaseURL  = "https://ilinkai.weixin.qq.com"
	weixinProviderName         = "weixin"
	weixinUserAgent            = "Baton/0.6"
	weixinChannelVersion       = "1.6.3"
	weixinQRSessionTTL         = 5 * time.Minute
	weixinQRSessionTTLSeconds  = 300
	weixinMaxPendingSessions   = 1000
	weixinQRRequestTimeout     = 15 * time.Second
	weixinSendRequestTimeout   = 15 * time.Second
	weixinPollRequestTimeout   = 60 * time.Second
	weixinDefaultRunPollEvery  = 1 * time.Second
	weixinDefaultReplyTimeout  = 180 * time.Second
	weixinDefaultRetryBase     = 2 * time.Second
	weixinDefaultRetryMax      = 30 * time.Second
	weixinMaxReplyChunkRunes   = 1800
	weixinSessionExpiredCode   = -14
	weixinSessionExpiredReason = "WeChat session expired; please scan again"
)

var (
	ErrMessagingChannelNotFound  = errors.New("messaging channel not found")
	ErrMessagingChannelForbidden = errors.New("only the channel owner or a workspace admin can manage this messaging channel")
	ErrWeixinUpstream            = errors.New("WeChat iLink upstream error")
)

type MessagingChannelView struct {
	ID               uuid.UUID  `json:"id"`
	WorkspaceID      uuid.UUID  `json:"workspace_id"`
	AgentID          uuid.UUID  `json:"agent_id"`
	OwnerUserID      uuid.UUID  `json:"owner_user_id"`
	Provider         string     `json:"provider"`
	AppID            string     `json:"app_id"`
	ExternalBotID    string     `json:"external_bot_id"`
	ExternalUserID   string     `json:"external_user_id"`
	BaseURL          string     `json:"base_url"`
	HasBotToken      bool       `json:"has_bot_token"`
	HasSigningSecret bool       `json:"has_signing_secret"`
	WebhookURL       string     `json:"webhook_url"`
	ActiveChatID     *uuid.UUID `json:"active_chat_id"`
	Status           string     `json:"status"`
	LastMessageAt    *time.Time `json:"last_message_at"`
	LastError        string     `json:"last_error"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type WeixinQRStartResult struct {
	SessionID        string `json:"session_id"`
	QRCodeContent    string `json:"qrcode_content"`
	QRSVG            string `json:"qr_svg"`
	Status           string `json:"status"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
}

type WeixinQRPollResult struct {
	Status  string                `json:"status"`
	Channel *MessagingChannelView `json:"channel,omitempty"`
}

type pendingWeixinQRSession struct {
	ID          string
	WorkspaceID uuid.UUID
	AgentID     uuid.UUID
	OwnerUserID uuid.UUID
	QRCode      string
	ExpiresAt   time.Time
}

type weixinPollerHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type WeixinService struct {
	eventSource
	pool         *pgxpool.Pool
	queries      *db.Queries
	chats        *ChatService
	appOrigin    string
	jwtSecret    []byte
	now          func() time.Time
	logger       *slog.Logger
	ILinkBaseURL string
	HTTPClient   *http.Client

	RunPollInterval time.Duration
	ReplyTimeout    time.Duration
	RetryBaseDelay  time.Duration
	RetryMaxDelay   time.Duration

	sessionsMu sync.Mutex
	sessions   map[string]pendingWeixinQRSession

	rootCtx    context.Context
	rootCancel context.CancelFunc
	bridgeMu   sync.Mutex
	closed     bool
	pollers    map[uuid.UUID]*weixinPollerHandle
	wg         sync.WaitGroup
}

func NewWeixinService(
	pool *pgxpool.Pool,
	queries *db.Queries,
	chats *ChatService,
	cfg config.Config,
	now func() time.Time,
	logger *slog.Logger,
) *WeixinService {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.WeixinILinkBaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultWeixinILinkBaseURL
	}
	appOrigin := strings.TrimRight(config.Origin(cfg.AppURL), "/")
	secret := append([]byte(nil), cfg.JWTSecret...)
	rootCtx, rootCancel := context.WithCancel(context.Background())
	return &WeixinService{
		pool:            pool,
		queries:         queries,
		chats:           chats,
		appOrigin:       appOrigin,
		jwtSecret:       secret,
		now:             now,
		logger:          logger,
		ILinkBaseURL:    baseURL,
		HTTPClient:      &http.Client{},
		RunPollInterval: weixinDefaultRunPollEvery,
		ReplyTimeout:    weixinDefaultReplyTimeout,
		RetryBaseDelay:  weixinDefaultRetryBase,
		RetryMaxDelay:   weixinDefaultRetryMax,
		sessions:        make(map[string]pendingWeixinQRSession),
		rootCtx:         rootCtx,
		rootCancel:      rootCancel,
		pollers:         make(map[uuid.UUID]*weixinPollerHandle),
	}
}

func toMessagingChannelView(row db.AgentMessagingChannel) MessagingChannelView {
	return toMessagingChannelViewForViewer(row, "", uuid.Nil, "")
}

func toMessagingChannelViewForViewer(row db.AgentMessagingChannel, appOrigin string, viewerUserID uuid.UUID, viewerRole string) MessagingChannelView {
	webhookURL := ""
	if row.WebhookToken != "" && (row.OwnerUserID == viewerUserID || CanAdministerWorkspace(viewerRole)) {
		prefix := strings.TrimRight(appOrigin, "/")
		webhookURL = prefix + "/api/im/inbound/" + row.Provider + "/" + row.WebhookToken
	}
	return MessagingChannelView{
		ID:               row.ID,
		WorkspaceID:      row.WorkspaceID,
		AgentID:          row.AgentID,
		OwnerUserID:      row.OwnerUserID,
		Provider:         row.Provider,
		AppID:            row.AppID,
		ExternalBotID:    row.ExternalBotID,
		ExternalUserID:   row.ExternalUserID,
		BaseURL:          row.BaseUrl,
		HasBotToken:      row.BotTokenEnc != "",
		HasSigningSecret: row.SigningSecretEnc != "",
		WebhookURL:       webhookURL,
		ActiveChatID:     pgconv.PtrUUID(row.ActiveChatID),
		Status:           row.Status,
		LastMessageAt:    pgconv.PtrTimestamptz(row.LastMessageAt),
		LastError:        row.LastError,
		CreatedAt:        row.CreatedAt,
		UpdatedAt:        row.UpdatedAt,
	}
}

func deriveWeixinTokenKey(jwtSecret []byte) []byte {
	h := sha256.New()
	h.Write([]byte("baton-weixin-token-v1:"))
	h.Write(jwtSecret)
	return h.Sum(nil)
}

func EncryptWeixinToken(jwtSecret []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(deriveWeixinTokenKey(jwtSecret))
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

func DecryptWeixinToken(jwtSecret []byte, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode base64 token: %w", err)
	}
	block, err := aes.NewCipher(deriveWeixinTokenKey(jwtSecret))
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("encrypted token too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt token: %w", err)
	}
	return string(plain), nil
}

func GenerateQRSVG(content string) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", errors.New("empty qr content")
	}
	qr, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("generate qr code: %w", err)
	}
	bitmap := qr.Bitmap()
	size := len(bitmap)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, size, size)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/>`, size, size)
	b.WriteString(`<path fill="#000" d="`)
	for y, row := range bitmap {
		x := 0
		for x < len(row) {
			if !row[x] {
				x++
				continue
			}
			start := x
			for x < len(row) && row[x] {
				x++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", start, y, x-start, x-start)
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

func ChunkWeixinReply(text string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = weixinMaxReplyChunkRunes
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	for len(runes) > maxRunes {
		split := maxRunes
		// Prefer splitting at a newline near the end of the window for readability.
		minSplit := max(1, maxRunes-200)
		for i := maxRunes; i >= minSplit; i-- {
			if runes[i-1] == '\n' {
				split = i
				break
			}
		}
		chunk := strings.TrimRight(string(runes[:split]), "\n")
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		runes = runes[split:]
		for len(runes) > 0 && runes[0] == '\n' {
			runes = runes[1:]
		}
	}
	if len(runes) > 0 {
		chunks = append(chunks, string(runes))
	}
	if len(chunks) == 0 {
		return []string{text}
	}
	return chunks
}

func generateWechatUIN() string {
	var b [4]byte
	_, _ = io.ReadFull(rand.Reader, b[:])
	n := binary.BigEndian.Uint32(b[:])
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(n), 10)))
}

func (s *WeixinService) httpClient() *http.Client {
	if s.HTTPClient != nil {
		return s.HTTPClient
	}
	return http.DefaultClient
}

func (s *WeixinService) ilinkBaseURL() string {
	base := strings.TrimRight(strings.TrimSpace(s.ILinkBaseURL), "/")
	if base == "" {
		return DefaultWeixinILinkBaseURL
	}
	return base
}

func (s *WeixinService) gcSessionsLocked(now time.Time) {
	for id, sess := range s.sessions {
		if !now.Before(sess.ExpiresAt) {
			delete(s.sessions, id)
		}
	}
}

type ilinkQRResponse struct {
	Ret              int    `json:"ret"`
	Errcode          int    `json:"errcode"`
	Errmsg           string `json:"errmsg"`
	QRCode           string `json:"qrcode"`
	QRCodeImgContent string `json:"qrcode_img_content"`
}

type ilinkQRStatusResponse struct {
	Ret         int    `json:"ret"`
	Errcode     int    `json:"errcode"`
	Errmsg      string `json:"errmsg"`
	Status      string `json:"status"`
	BotToken    string `json:"bot_token"`
	ILinkBotID  string `json:"ilink_bot_id"`
	ILinkUserID string `json:"ilink_user_id"`
	BaseURL     string `json:"baseurl"`
}

func (s *WeixinService) ListChannels(ctx context.Context, wsID uuid.UUID, agentID *uuid.UUID) ([]MessagingChannelView, error) {
	return s.ListChannelsForViewer(ctx, wsID, agentID, uuid.Nil, "owner")
}

func (s *WeixinService) ListChannelsForViewer(ctx context.Context, wsID uuid.UUID, agentID *uuid.UUID, viewerUserID uuid.UUID, viewerRole string) ([]MessagingChannelView, error) {
	rows, err := s.queries.ListAgentMessagingChannels(ctx, db.ListAgentMessagingChannelsParams{
		WorkspaceID: wsID,
		AgentID:     pgconv.UUIDPtr(agentID),
	})
	if err != nil {
		return nil, fmt.Errorf("list messaging channels: %w", err)
	}
	out := make([]MessagingChannelView, 0, len(rows))
	for _, row := range rows {
		out = append(out, toMessagingChannelViewForViewer(row, s.appOrigin, viewerUserID, viewerRole))
	}
	return out, nil
}

func (s *WeixinService) StartQRLogin(ctx context.Context, wsID, agentID, ownerUserID uuid.UUID) (WeixinQRStartResult, error) {
	agent, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID})
	if err != nil {
		return WeixinQRStartResult{}, agentWriteError("get agent for weixin qr", err)
	}
	if agent.ArchivedAt.Valid {
		return WeixinQRStartResult{}, ErrAgentAlreadyArchived
	}

	reqCtx, cancel := context.WithTimeout(ctx, weixinQRRequestTimeout)
	defer cancel()
	endpoint := s.ilinkBaseURL() + "/ilink/bot/get_bot_qrcode?bot_type=3"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return WeixinQRStartResult{}, fmt.Errorf("build weixin qr request: %w", err)
	}
	req.Header.Set("User-Agent", weixinUserAgent)

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return WeixinQRStartResult{}, fmt.Errorf("%w: fetch qr code: %v", ErrWeixinUpstream, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return WeixinQRStartResult{}, fmt.Errorf("%w: read qr response: %v", ErrWeixinUpstream, err)
	}
	if resp.StatusCode != http.StatusOK {
		return WeixinQRStartResult{}, fmt.Errorf("%w: get_bot_qrcode status %d", ErrWeixinUpstream, resp.StatusCode)
	}
	var payload ilinkQRResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return WeixinQRStartResult{}, fmt.Errorf("%w: decode qr response: %v", ErrWeixinUpstream, err)
	}
	if payload.Ret != 0 || payload.Errcode != 0 || strings.TrimSpace(payload.QRCode) == "" {
		return WeixinQRStartResult{}, fmt.Errorf("%w: invalid qr response (ret=%d errcode=%d)", ErrWeixinUpstream, payload.Ret, payload.Errcode)
	}

	content := strings.TrimSpace(payload.QRCodeImgContent)
	if content == "" {
		content = strings.TrimSpace(payload.QRCode)
	}
	svg, err := GenerateQRSVG(content)
	if err != nil {
		return WeixinQRStartResult{}, fmt.Errorf("render qr svg: %w", err)
	}

	now := s.now()
	sessionID := uuid.NewString()
	s.sessionsMu.Lock()
	s.gcSessionsLocked(now)
	if len(s.sessions) >= weixinMaxPendingSessions {
		var oldestID string
		var oldestExp time.Time
		for id, existing := range s.sessions {
			if oldestID == "" || existing.ExpiresAt.Before(oldestExp) {
				oldestID = id
				oldestExp = existing.ExpiresAt
			}
		}
		if oldestID != "" {
			delete(s.sessions, oldestID)
		}
	}
	s.sessions[sessionID] = pendingWeixinQRSession{
		ID:          sessionID,
		WorkspaceID: wsID,
		AgentID:     agentID,
		OwnerUserID: ownerUserID,
		QRCode:      payload.QRCode,
		ExpiresAt:   now.Add(weixinQRSessionTTL),
	}
	s.sessionsMu.Unlock()

	return WeixinQRStartResult{
		SessionID:        sessionID,
		QRCodeContent:    content,
		QRSVG:            svg,
		Status:           "wait",
		ExpiresInSeconds: weixinQRSessionTTLSeconds,
	}, nil
}

func (s *WeixinService) PollQRLogin(ctx context.Context, wsID, agentID, ownerUserID uuid.UUID, sessionID string) (WeixinQRPollResult, error) {
	now := s.now()
	s.sessionsMu.Lock()
	s.gcSessionsLocked(now)
	sess, ok := s.sessions[sessionID]
	s.sessionsMu.Unlock()
	if !ok || sess.WorkspaceID != wsID || sess.AgentID != agentID || sess.OwnerUserID != ownerUserID {
		return WeixinQRPollResult{Status: "expired"}, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, weixinQRRequestTimeout)
	defer cancel()
	endpoint := s.ilinkBaseURL() + "/ilink/bot/get_qrcode_status?qrcode=" + url.QueryEscape(sess.QRCode)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return WeixinQRPollResult{}, fmt.Errorf("build weixin qr status request: %w", err)
	}
	req.Header.Set("iLink-App-ClientVersion", "1")
	req.Header.Set("User-Agent", weixinUserAgent)

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return WeixinQRPollResult{}, fmt.Errorf("%w: poll qr status: %v", ErrWeixinUpstream, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return WeixinQRPollResult{}, fmt.Errorf("%w: read qr status response: %v", ErrWeixinUpstream, err)
	}
	if resp.StatusCode != http.StatusOK {
		return WeixinQRPollResult{}, fmt.Errorf("%w: get_qrcode_status status %d", ErrWeixinUpstream, resp.StatusCode)
	}
	var payload ilinkQRStatusResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return WeixinQRPollResult{}, fmt.Errorf("%w: decode qr status response: %v", ErrWeixinUpstream, err)
	}
	if payload.Ret != 0 || payload.Errcode != 0 {
		return WeixinQRPollResult{}, fmt.Errorf("%w: qr status failed (ret=%d errcode=%d)", ErrWeixinUpstream, payload.Ret, payload.Errcode)
	}

	switch strings.ToLower(strings.TrimSpace(payload.Status)) {
	case "", "wait":
		return WeixinQRPollResult{Status: "wait"}, nil
	case "scaned", "scanned":
		return WeixinQRPollResult{Status: "scanned"}, nil
	case "expired":
		s.sessionsMu.Lock()
		delete(s.sessions, sessionID)
		s.sessionsMu.Unlock()
		return WeixinQRPollResult{Status: "expired"}, nil
	case "confirmed":
		if strings.TrimSpace(payload.BotToken) == "" {
			return WeixinQRPollResult{}, fmt.Errorf("%w: confirmed qr status missing bot_token", ErrWeixinUpstream)
		}
		agent, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID})
		if err != nil {
			return WeixinQRPollResult{}, agentWriteError("get agent for weixin confirm", err)
		}
		if agent.ArchivedAt.Valid {
			return WeixinQRPollResult{}, ErrAgentAlreadyArchived
		}
		tokenEnc, err := encryptWorkspaceSecretString(ctx, s.queries, wsID, s.jwtSecret, s.now(), payload.BotToken)
		if err != nil {
			return WeixinQRPollResult{}, fmt.Errorf("encrypt weixin bot token: %w", err)
		}
		baseURL := strings.TrimRight(strings.TrimSpace(payload.BaseURL), "/")
		if baseURL == "" {
			baseURL = s.ilinkBaseURL()
		}
		row, err := s.queries.UpsertAgentMessagingChannel(ctx, db.UpsertAgentMessagingChannelParams{
			WorkspaceID:    wsID,
			AgentID:        agentID,
			OwnerUserID:    ownerUserID,
			Provider:       weixinProviderName,
			ExternalBotID:  strings.TrimSpace(payload.ILinkBotID),
			ExternalUserID: strings.TrimSpace(payload.ILinkUserID),
			BaseUrl:        baseURL,
			BotTokenEnc:    tokenEnc,
			CreatedAt:      s.now(),
		})
		if err != nil {
			return WeixinQRPollResult{}, fmt.Errorf("upsert weixin messaging channel: %w", err)
		}
		s.sessionsMu.Lock()
		delete(s.sessions, sessionID)
		s.sessionsMu.Unlock()

		s.StartChannel(row)
		s.publish(wsID, Actor{Type: ActorMember, ID: ownerUserID}, EventMessagingChannelChanged, MessagingChannelChanged{
			ID:      row.ID,
			AgentID: row.AgentID,
		})
		view := toMessagingChannelViewForViewer(row, s.appOrigin, ownerUserID, "")
		return WeixinQRPollResult{Status: "confirmed", Channel: &view}, nil
	default:
		return WeixinQRPollResult{Status: "wait"}, nil
	}
}

func (s *WeixinService) DeleteChannel(ctx context.Context, wsID, channelID, callerUserID uuid.UUID, callerRole string) error {
	row, err := s.queries.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{
		WorkspaceID: wsID,
		ID:          channelID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMessagingChannelNotFound
	}
	if err != nil {
		return fmt.Errorf("get messaging channel: %w", err)
	}
	if row.OwnerUserID != callerUserID && !CanAdministerWorkspace(callerRole) {
		return ErrMessagingChannelForbidden
	}
	s.StopChannel(channelID)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		if err := q.DeleteChannelIMBindingCodes(ctx, db.DeleteChannelIMBindingCodesParams{WorkspaceID: wsID, ChannelID: channelID}); err != nil {
			return err
		}
		if err := q.DeleteChannelIMBindings(ctx, db.DeleteChannelIMBindingsParams{WorkspaceID: wsID, ChannelID: channelID}); err != nil {
			return err
		}
		if err := q.DeleteIMThreadSessionsByChannel(ctx, db.DeleteIMThreadSessionsByChannelParams{WorkspaceID: wsID, ChannelID: channelID}); err != nil {
			return err
		}
		if err := q.DeleteIMInboundDedupByChannel(ctx, db.DeleteIMInboundDedupByChannelParams{WorkspaceID: wsID, ChannelID: channelID}); err != nil {
			return err
		}
		affected, err := q.DeleteAgentMessagingChannel(ctx, db.DeleteAgentMessagingChannelParams{
			WorkspaceID: wsID,
			ID:          channelID,
		})
		if err != nil {
			return fmt.Errorf("delete messaging channel: %w", err)
		}
		if affected == 0 {
			return ErrMessagingChannelNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: callerUserID}, EventMessagingChannelChanged, MessagingChannelChanged{
		ID:      row.ID,
		AgentID: row.AgentID,
	})
	return nil
}

// Start resumes polling for all connected WeChat channels in the database and
// shuts them down cleanly when ctx is cancelled or Close is called.
func (s *WeixinService) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	channels, err := s.queries.ListConnectedWeixinChannels(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error("load connected weixin channels", "error", err)
		}
	} else {
		for _, ch := range channels {
			s.StartChannel(ch)
		}
	}
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.rootCtx.Done():
			s.wg.Wait()
		}
	}()
	return done
}

func (s *WeixinService) StartChannel(row db.AgentMessagingChannel) {
	s.bridgeMu.Lock()
	if s.closed {
		s.bridgeMu.Unlock()
		return
	}
	old := s.pollers[row.ID]
	if old != nil {
		old.cancel()
	}
	s.bridgeMu.Unlock()
	if old != nil {
		<-old.done
	}

	s.bridgeMu.Lock()
	for {
		if s.closed {
			s.bridgeMu.Unlock()
			return
		}
		existing := s.pollers[row.ID]
		if existing == nil {
			break
		}
		existing.cancel()
		s.bridgeMu.Unlock()
		<-existing.done
		s.bridgeMu.Lock()
	}
	chCtx, chCancel := context.WithCancel(s.rootCtx)
	done := make(chan struct{})
	handle := &weixinPollerHandle{cancel: chCancel, done: done}
	s.pollers[row.ID] = handle
	s.wg.Add(1)
	s.bridgeMu.Unlock()

	go func() {
		defer s.wg.Done()
		defer close(done)
		defer func() {
			s.bridgeMu.Lock()
			if s.pollers[row.ID] == handle {
				delete(s.pollers, row.ID)
			}
			s.bridgeMu.Unlock()
		}()
		s.pollChannelLoop(chCtx, row)
	}()
}

func (s *WeixinService) StopChannel(channelID uuid.UUID) {
	s.bridgeMu.Lock()
	handle := s.pollers[channelID]
	if handle != nil {
		handle.cancel()
		delete(s.pollers, channelID)
	}
	s.bridgeMu.Unlock()
	if handle != nil {
		<-handle.done
	}
}

func (s *WeixinService) Close() {
	s.bridgeMu.Lock()
	if s.closed {
		s.bridgeMu.Unlock()
		s.wg.Wait()
		return
	}
	s.closed = true
	s.rootCancel()
	s.bridgeMu.Unlock()
	s.wg.Wait()
}

type ilinkBaseInfo struct {
	ChannelVersion string `json:"channel_version"`
}

type ilinkGetUpdatesRequest struct {
	GetUpdatesBuf string        `json:"get_updates_buf"`
	BaseInfo      ilinkBaseInfo `json:"base_info"`
}

type ilinkGetUpdatesResponse struct {
	Ret                  int            `json:"ret"`
	Errcode              int            `json:"errcode"`
	Errmsg               string         `json:"errmsg"`
	Msgs                 []ilinkMessage `json:"msgs"`
	GetUpdatesBuf        string         `json:"get_updates_buf"`
	LongpollingTimeoutMs int            `json:"longpolling_timeout_ms"`
}

type ilinkMessage struct {
	Seq          int64          `json:"seq"`
	MessageID    int64          `json:"message_id"`
	FromUserID   string         `json:"from_user_id"`
	ToUserID     string         `json:"to_user_id"`
	ClientID     string         `json:"client_id"`
	CreateTimeMs int64          `json:"create_time_ms"`
	MessageType  int            `json:"message_type"`
	MessageState int            `json:"message_state"`
	ContextToken string         `json:"context_token"`
	ItemList     []ilinkMsgItem `json:"item_list"`
}

type ilinkMsgItem struct {
	Type     int            `json:"type"`
	TextItem *ilinkTextItem `json:"text_item,omitempty"`
}

type ilinkTextItem struct {
	Text string `json:"text"`
}

type ilinkSendMessageRequest struct {
	Msg      ilinkOutboundMessage `json:"msg"`
	BaseInfo ilinkBaseInfo        `json:"base_info"`
}

type ilinkOutboundMessage struct {
	FromUserID   string         `json:"from_user_id"`
	ToUserID     string         `json:"to_user_id"`
	ClientID     string         `json:"client_id"`
	MessageType  int            `json:"message_type"`
	MessageState int            `json:"message_state"`
	ContextToken string         `json:"context_token,omitempty"`
	ItemList     []ilinkMsgItem `json:"item_list"`
}

func (s *WeixinService) pollChannelLoop(ctx context.Context, row db.AgentMessagingChannel) {
	botToken, err := decryptWorkspaceSecretString(ctx, s.queries, row.WorkspaceID, s.jwtSecret, row.BotTokenEnc)
	if err != nil {
		s.logger.Warn("weixin bot token decrypt failed", "channel_id", row.ID, "error", err)
		_ = s.queries.UpdateMessagingChannelStatus(ctx, db.UpdateMessagingChannelStatusParams{
			ID:        row.ID,
			Status:    "error",
			LastError: "WeChat bot credentials invalid; please scan again",
			UpdatedAt: s.now(),
		})
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(row.BaseUrl), "/")
	if baseURL == "" {
		baseURL = s.ilinkBaseURL()
	}
	updatesBuf := row.UpdatesBuf
	retryDelay := s.retryBaseDelay()
	maxDelay := s.retryMaxDelay()

	for ctx.Err() == nil {
		resp, err := s.callGetUpdates(ctx, baseURL, botToken, updatesBuf)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.logger.Warn("weixin getupdates failed", "channel_id", row.ID, "error", err)
			if !sleepWithContext(ctx, retryDelay) {
				return
			}
			retryDelay = min(retryDelay*2, maxDelay)
			continue
		}
		if resp.Errcode == weixinSessionExpiredCode || resp.Ret == weixinSessionExpiredCode {
			s.logger.Warn("weixin session expired", "channel_id", row.ID)
			_ = s.queries.UpdateMessagingChannelStatus(ctx, db.UpdateMessagingChannelStatusParams{
				ID:        row.ID,
				Status:    "error",
				LastError: weixinSessionExpiredReason,
				UpdatedAt: s.now(),
			})
			return
		}
		if resp.Errcode != 0 || resp.Ret != 0 {
			s.logger.Warn("weixin getupdates returned error", "channel_id", row.ID, "ret", resp.Ret, "errcode", resp.Errcode)
			if !sleepWithContext(ctx, retryDelay) {
				return
			}
			retryDelay = min(retryDelay*2, maxDelay)
			continue
		}
		retryDelay = s.retryBaseDelay()

		if resp.GetUpdatesBuf != "" && resp.GetUpdatesBuf != updatesBuf {
			updatesBuf = resp.GetUpdatesBuf
			if err := s.queries.UpdateMessagingChannelUpdatesBuf(ctx, db.UpdateMessagingChannelUpdatesBufParams{
				ID:         row.ID,
				UpdatesBuf: updatesBuf,
				UpdatedAt:  s.now(),
			}); err != nil && ctx.Err() == nil {
				s.logger.Warn("persist weixin updates_buf failed", "channel_id", row.ID, "error", err)
			}
		}

		for _, msg := range resp.Msgs {
			if ctx.Err() != nil {
				return
			}
			if msg.MessageType != 1 {
				continue
			}
			// Strict owner-only security check.
			if row.ExternalUserID == "" || msg.FromUserID != row.ExternalUserID {
				continue
			}
			text := extractILinkText(msg.ItemList)
			if text == "" {
				continue
			}
			s.handleIncomingMessageSafe(ctx, &row, baseURL, botToken, msg, text)
		}
	}
}

func extractILinkText(items []ilinkMsgItem) string {
	var parts []string
	for _, item := range items {
		if item.Type == 1 && item.TextItem != nil {
			if t := strings.TrimSpace(item.TextItem.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func (s *WeixinService) handleIncomingMessageSafe(
	ctx context.Context,
	row *db.AgentMessagingChannel,
	baseURL, botToken string,
	msg ilinkMessage,
	text string,
) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("panic in weixin message handler", "channel_id", row.ID, "panic", r)
		}
	}()
	s.handleIncomingMessage(ctx, row, baseURL, botToken, msg, text)
}

func (s *WeixinService) handleIncomingMessage(
	ctx context.Context,
	row *db.AgentMessagingChannel,
	baseURL, botToken string,
	msg ilinkMessage,
	text string,
) {
	preference, err := imReplyLanguage(ctx, s.queries, row.WorkspaceID, row.OwnerUserID)
	if err != nil {
		s.logger.Warn("read WeChat notification language", "channel_id", row.ID, "error", err)
	}
	if title, desc, ok := parseMessageIssueCommand(text); ok {
		reply, err := s.processIssueCommand(ctx, *row, msg, title, desc, preference)
		if err != nil {
			if errors.Is(err, ErrMessagingChannelForbidden) || errors.Is(err, ErrNotMember) {
				reply = imAccessReply(preference)
			} else {
				s.logger.Warn("save WeChat task draft failed", "channel_id", row.ID)
				return
			}
		}
		if reply != "" {
			if err := s.sendWeixinReply(ctx, baseURL, botToken, msg.FromUserID, msg.ContextToken, reply); err != nil {
				s.logger.Warn("send WeChat task draft reply failed", "channel_id", row.ID)
			}
		}
		return
	}
	if strings.EqualFold(text, "/new") {
		row.ActiveChatID = pgtype.UUID{}
		if err := s.queries.UpdateMessagingChannelActiveChat(ctx, db.UpdateMessagingChannelActiveChatParams{
			ID:           row.ID,
			ActiveChatID: pgtype.UUID{},
			UpdatedAt:    s.now(),
		}); err != nil {
			s.logger.Warn("clear weixin active chat failed", "channel_id", row.ID, "error", err)
		}
		reply := locale.Text(preference, "已开启新对话，请直接发送消息。", "New chat started. Send a message to continue.")
		if err := s.sendWeixinReply(ctx, baseURL, botToken, msg.FromUserID, msg.ContextToken, reply); err != nil {
			s.logger.Warn("send weixin /new reply failed", "channel_id", row.ID, "error", err)
		}
		s.touchLastMessageAt(ctx, row.WorkspaceID, row.ID)
		return
	}

	chatID, err := s.ensureActiveChat(ctx, row)
	if err != nil {
		if errors.Is(err, ErrAgentNotFound) || errors.Is(err, ErrAgentAlreadyArchived) {
			_ = s.sendWeixinReply(ctx, baseURL, botToken, msg.FromUserID, msg.ContextToken,
				locale.Text(preference, "该智能体已归档或不存在，无法继续对话。", "This agent is archived or unavailable. The chat can't continue."))
			return
		}
		s.logger.Warn("ensure active chat for weixin failed", "channel_id", row.ID, "error", err)
		_ = s.sendWeixinReply(ctx, baseURL, botToken, msg.FromUserID, msg.ContextToken,
			locale.Text(preference, "无法创建对话，请稍后重试。", "Couldn't create the chat. Try again later."))
		return
	}

	sendRes, err := s.chats.SendMessage(ctx, row.WorkspaceID, row.OwnerUserID, chatID, SendChatMessageInput{
		Body:       text,
		BusyAction: "queue",
	})
	if errors.Is(err, ErrChatNotFound) || errors.Is(err, ErrChatArchived) {
		row.ActiveChatID = pgtype.UUID{}
		chatID, err = s.ensureActiveChat(ctx, row)
		if err == nil {
			sendRes, err = s.chats.SendMessage(ctx, row.WorkspaceID, row.OwnerUserID, chatID, SendChatMessageInput{
				Body:       text,
				BusyAction: "queue",
			})
		}
	}
	if err != nil {
		if errors.Is(err, ErrAgentAlreadyArchived) || errors.Is(err, ErrAgentNotFound) {
			_ = s.sendWeixinReply(ctx, baseURL, botToken, msg.FromUserID, msg.ContextToken,
				locale.Text(preference, "该智能体已归档或不存在，无法回复消息。", "This agent is archived or unavailable and can't reply."))
			return
		}
		s.logger.Warn("send weixin chat message failed", "channel_id", row.ID, "error", err)
		_ = s.sendWeixinReply(ctx, baseURL, botToken, msg.FromUserID, msg.ContextToken,
			locale.Text(preference, "消息发送失败，请稍后重试。", "Couldn't send the message. Try again later."))
		return
	}

	var reply string
	if sendRes.Run != nil {
		reply = s.waitForRunAndCollectReply(ctx, row.WorkspaceID, row.OwnerUserID, chatID, sendRes.Message, sendRes.Run.ID, preference)
	} else {
		reply = locale.Text(preference, "消息已发送，请稍后在 Baton 中查看回复。", "Message sent. Check Baton for a reply.")
	}
	if ctx.Err() != nil {
		return
	}
	if err := s.sendWeixinReply(ctx, baseURL, botToken, msg.FromUserID, msg.ContextToken, reply); err != nil {
		s.logger.Warn("send weixin assistant reply failed", "channel_id", row.ID, "error", err)
		return
	}
	s.touchLastMessageAt(ctx, row.WorkspaceID, row.ID)
}

func (s *WeixinService) ensureActiveChat(ctx context.Context, row *db.AgentMessagingChannel) (uuid.UUID, error) {
	if row.ActiveChatID.Valid {
		chat, err := s.queries.GetChatInternal(ctx, db.GetChatInternalParams{
			WorkspaceID: row.WorkspaceID,
			ID:          row.ActiveChatID.Bytes,
		})
		if err == nil && !chat.ArchivedAt.Valid {
			return chat.ID, nil
		}
	}
	agent, err := s.queries.GetAgent(ctx, db.GetAgentParams{
		WorkspaceID: row.WorkspaceID,
		ID:          row.AgentID,
	})
	if err != nil {
		return uuid.Nil, agentWriteError("get agent for weixin chat", err)
	}
	if agent.ArchivedAt.Valid {
		return uuid.Nil, ErrAgentAlreadyArchived
	}
	title := "微信 · " + strings.TrimSpace(agent.Name)
	if runes := []rune(title); len(runes) > 200 {
		title = string(runes[:200])
	}
	chat, err := s.chats.Create(ctx, row.WorkspaceID, row.OwnerUserID, CreateChatInput{
		AgentID:    row.AgentID,
		Title:      title,
		Visibility: ChatVisibilityPrivate,
	})
	if err != nil {
		return uuid.Nil, err
	}
	row.ActiveChatID = pgconv.UUID(chat.ID)
	if err := s.queries.UpdateMessagingChannelActiveChat(ctx, db.UpdateMessagingChannelActiveChatParams{
		ID:           row.ID,
		ActiveChatID: row.ActiveChatID,
		UpdatedAt:    s.now(),
	}); err != nil {
		s.logger.Warn("save weixin active_chat_id failed", "channel_id", row.ID, "error", err)
	}
	return chat.ID, nil
}

func (s *WeixinService) waitForRunAndCollectReply(
	ctx context.Context,
	wsID, ownerUserID, chatID uuid.UUID,
	userMsg db.ChatMessage,
	runID uuid.UUID,
	preference string,
) string {
	pollEvery := s.runPollInterval()
	timeout := s.replyTimeout()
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

	var terminalRun db.Run
	var done bool
	terminalRun, done = check()
	for !done {
		select {
		case <-ctx.Done():
			return ""
		case <-deadline.C:
			return locale.Text(preference, "任务仍在后台执行，请稍后在 Baton 中查看完整回复。",
				"The agent is still running. Check Baton for the full reply.")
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

	switch terminalRun.Status {
	case "failed":
		message := PublicRunFailureMessage(terminalRun.Status, terminalRun.FailureKind, terminalRun.FailureMessage)
		if translated, ok := chineseRunFailures[message]; ok {
			return locale.Text(preference, "任务执行失败："+translated, message)
		}
		return locale.Text(preference, "任务执行失败，请稍后在 Baton 中查看详情。", "Run failed. Check Baton for details.")
	case "cancelled":
		return locale.Text(preference, "任务已取消。", "Run canceled.")
	default:
		return locale.Text(preference, "（已完成，无文本输出）", "(Completed without text output)")
	}
}

func (s *WeixinService) touchLastMessageAt(ctx context.Context, wsID, channelID uuid.UUID) {
	if err := s.queries.UpdateMessagingChannelLastMessage(ctx, db.UpdateMessagingChannelLastMessageParams{
		WorkspaceID:   wsID,
		ID:            channelID,
		LastMessageAt: pgconv.Timestamptz(s.now()),
	}); err != nil && ctx.Err() == nil {
		s.logger.Warn("update weixin last_message_at failed", "channel_id", channelID, "error", err)
	}
}

func (s *WeixinService) callGetUpdates(ctx context.Context, baseURL, botToken, updatesBuf string) (ilinkGetUpdatesResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, weixinPollRequestTimeout)
	defer cancel()
	payload, err := json.Marshal(ilinkGetUpdatesRequest{
		GetUpdatesBuf: updatesBuf,
		BaseInfo:      ilinkBaseInfo{ChannelVersion: weixinChannelVersion},
	})
	if err != nil {
		return ilinkGetUpdatesResponse{}, err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/ilink/bot/getupdates", bytes.NewReader(payload))
	if err != nil {
		return ilinkGetUpdatesResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("AuthorizationType", "ilink_bot_token")
	req.Header.Set("Authorization", "Bearer "+botToken)
	req.Header.Set("X-WECHAT-UIN", generateWechatUIN())
	req.Header.Set("User-Agent", weixinUserAgent)

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return ilinkGetUpdatesResponse{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return ilinkGetUpdatesResponse{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return ilinkGetUpdatesResponse{}, fmt.Errorf("getupdates status %d", resp.StatusCode)
	}
	var out ilinkGetUpdatesResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return ilinkGetUpdatesResponse{}, err
	}
	return out, nil
}

func (s *WeixinService) sendWeixinReply(ctx context.Context, baseURL, botToken, toUserID, contextToken, reply string) error {
	chunks := ChunkWeixinReply(reply, weixinMaxReplyChunkRunes)
	for _, chunk := range chunks {
		if err := s.callSendMessage(ctx, baseURL, botToken, toUserID, contextToken, chunk); err != nil {
			return err
		}
	}
	return nil
}

func (s *WeixinService) callSendMessage(ctx context.Context, baseURL, botToken, toUserID, contextToken, text string) error {
	reqCtx, cancel := context.WithTimeout(ctx, weixinSendRequestTimeout)
	defer cancel()
	payload, err := json.Marshal(ilinkSendMessageRequest{
		Msg: ilinkOutboundMessage{
			FromUserID:   "",
			ToUserID:     toUserID,
			ClientID:     "baton-" + uuid.NewString(),
			MessageType:  2,
			MessageState: 2,
			ContextToken: contextToken,
			ItemList: []ilinkMsgItem{
				{
					Type:     1,
					TextItem: &ilinkTextItem{Text: text},
				},
			},
		},
		BaseInfo: ilinkBaseInfo{ChannelVersion: weixinChannelVersion},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/ilink/bot/sendmessage", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("AuthorizationType", "ilink_bot_token")
	req.Header.Set("Authorization", "Bearer "+botToken)
	req.Header.Set("X-WECHAT-UIN", generateWechatUIN())
	req.Header.Set("User-Agent", weixinUserAgent)

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sendmessage status %d", resp.StatusCode)
	}
	return nil
}

func (s *WeixinService) runPollInterval() time.Duration {
	if s.RunPollInterval > 0 {
		return s.RunPollInterval
	}
	return weixinDefaultRunPollEvery
}

func (s *WeixinService) replyTimeout() time.Duration {
	if s.ReplyTimeout > 0 {
		return s.ReplyTimeout
	}
	return weixinDefaultReplyTimeout
}

func (s *WeixinService) retryBaseDelay() time.Duration {
	if s.RetryBaseDelay > 0 {
		return s.RetryBaseDelay
	}
	return weixinDefaultRetryBase
}

func (s *WeixinService) retryMaxDelay() time.Duration {
	if s.RetryMaxDelay > 0 {
		return s.RetryMaxDelay
	}
	return weixinDefaultRetryMax
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
