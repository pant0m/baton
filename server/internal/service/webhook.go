package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrWebhookNotFound     = errors.New("webhook not found")
	ErrInvalidWebhookToken = errors.New("invalid or disabled webhook token")
)

var inboundTokenPattern = regexp.MustCompile(`^bat_whk_[0-9a-f]{40}$`)

var allowedWebhookEvents = []string{
	EventIssueCreated,
	EventIssueUpdated,
	EventRunChanged,
}

const (
	webhookDeliveryTimeout = 10 * time.Second
	maxWebhookWorkers      = 8
	maxDeliveryErrorRunes  = 500
)

type Webhook struct {
	db.WorkspaceWebhook
	EventsList []string
}

type CreatedWebhook struct {
	Webhook      Webhook
	Secret       string
	InboundToken string
}

type CreateWebhookInput struct {
	Name      string
	Kind      string
	TargetURL string
	Events    []string
	Enabled   *bool
}

type UpdateWebhookInput struct {
	Name      *string
	TargetURL *string
	Events    *[]string
	Enabled   *bool
}

type InboundWebhookInput struct {
	Action        string `json:"action"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Priority      string `json:"priority"`
	Issue         string `json:"issue"`
	Reason        string `json:"reason"`
	BackStatusKey string `json:"back_status_key"`
}

type InboundWebhookResult struct {
	OK         bool      `json:"ok"`
	Action     string    `json:"action"`
	IssueID    uuid.UUID `json:"issue_id"`
	Identifier string    `json:"identifier,omitempty"`
}

type WebhookService struct {
	pool       *pgxpool.Pool
	queries    *db.Queries
	issues     *IssueService
	config     config.Config
	now        func() time.Time
	logger     *slog.Logger
	httpClient *http.Client

	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func NewWebhookService(pool *pgxpool.Pool, queries *db.Queries, issues *IssueService, cfg config.Config, now func() time.Time, logger *slog.Logger) *WebhookService {
	ctx, cancel := context.WithCancel(context.Background())
	return &WebhookService{
		pool:       pool,
		queries:    queries,
		issues:     issues,
		config:     cfg,
		now:        now,
		logger:     logger,
		httpClient: newWebhookHTTPClient(cfg.AllowPrivateWebhookURLs),
		ctx:        ctx,
		cancel:     cancel,
		sem:        make(chan struct{}, maxWebhookWorkers),
	}
}

func (s *WebhookService) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

func decodeWebhookRow(row db.WorkspaceWebhook) Webhook {
	events := []string{}
	if len(row.Events) > 0 {
		_ = json.Unmarshal(row.Events, &events)
	}
	if events == nil {
		events = []string{}
	}
	return Webhook{WorkspaceWebhook: row, EventsList: events}
}

func validateWebhookKind(kind string) (string, error) {
	kind = strings.TrimSpace(kind)
	switch kind {
	case "generic", "slack", "feishu", "telegram":
		return kind, nil
	default:
		return "", ErrValidation{Field: "kind", Message: "webhook kind must be generic, slack, feishu or telegram"}
	}
}

func validateWebhookEvents(events []string) ([]string, error) {
	if len(events) > 16 {
		return nil, ErrValidation{Field: "events", Message: "too many webhook events"}
	}
	out := make([]string, 0, len(events))
	seen := make(map[string]bool, len(events))
	for _, ev := range events {
		ev = strings.TrimSpace(ev)
		if !slices.Contains(allowedWebhookEvents, ev) {
			return nil, ErrValidation{Field: "events", Message: "events must be chosen from issue:created, issue:updated, run:changed"}
		}
		if !seen[ev] {
			seen[ev] = true
			out = append(out, ev)
		}
	}
	return out, nil
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isBlockedWebhookAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	return !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr)
}

func isBlockedWebhookHostname(host string) bool {
	lower := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if lower == "" || lower == "localhost" ||
		strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") ||
		strings.HasSuffix(lower, ".internal") {
		return true
	}
	if addr, err := netip.ParseAddr(lower); err == nil {
		return isBlockedWebhookAddr(addr)
	}
	return false
}

func validateWebhookTargetURL(raw string, allowPrivate bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 2048 || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", ErrValidation{Field: "target_url", Message: "target_url must be a valid http or https URL of at most 2048 bytes"}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", ErrValidation{Field: "target_url", Message: "target_url must be an http or https URL without embedded credentials"}
	}
	if !allowPrivate && isBlockedWebhookHostname(u.Hostname()) {
		return "", ErrValidation{Field: "target_url", Message: "target_url cannot point to a loopback or private address"}
	}
	return u.String(), nil
}

func newWebhookHTTPClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if allowPrivate {
				return dialer.DialContext(ctx, network, address)
			}
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if isBlockedWebhookHostname(host) {
				return nil, errors.New("webhook target resolved to a blocked host")
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("resolve webhook host: %w", err)
			}
			for _, ip := range ips {
				if isBlockedWebhookAddr(ip) {
					return nil, errors.New("webhook target resolved to a private or loopback IP")
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
		},
	}
	return &http.Client{
		Timeout:   webhookDeliveryTimeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (s *WebhookService) List(ctx context.Context, wsID uuid.UUID) ([]Webhook, error) {
	rows, err := s.queries.ListWorkspaceWebhooks(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list workspace webhooks: %w", err)
	}
	out := make([]Webhook, 0, len(rows))
	for _, row := range rows {
		out = append(out, decodeWebhookRow(row))
	}
	return out, nil
}

func (s *WebhookService) Create(ctx context.Context, wsID, actorID uuid.UUID, in CreateWebhookInput) (CreatedWebhook, error) {
	name, err := validateDisplayName(in.Name)
	if err != nil {
		return CreatedWebhook{}, err
	}
	kind, err := validateWebhookKind(in.Kind)
	if err != nil {
		return CreatedWebhook{}, err
	}
	targetURL, err := validateWebhookTargetURL(in.TargetURL, s.config.AllowPrivateWebhookURLs)
	if err != nil {
		return CreatedWebhook{}, err
	}
	events, err := validateWebhookEvents(in.Events)
	if err != nil {
		return CreatedWebhook{}, err
	}
	eventsJSON, err := json.Marshal(events)
	if err != nil {
		return CreatedWebhook{}, fmt.Errorf("encode webhook events: %w", err)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	secret, err := auth.NewWebhookSecret()
	if err != nil {
		return CreatedWebhook{}, err
	}
	inboundPlain, inboundHash, inboundPrefix, err := auth.NewWebhookInboundToken()
	if err != nil {
		return CreatedWebhook{}, err
	}
	now := s.now()
	row, err := s.queries.CreateWorkspaceWebhook(ctx, db.CreateWorkspaceWebhookParams{
		WorkspaceID:        wsID,
		Name:               name,
		Kind:               kind,
		TargetUrl:          targetURL,
		Secret:             secret,
		Events:             eventsJSON,
		Enabled:            enabled,
		InboundTokenHash:   inboundHash,
		InboundTokenPrefix: inboundPrefix,
		CreatedBy:          actorID,
		CreatedAt:          now,
		UpdatedAt:          now,
	})
	if err != nil {
		return CreatedWebhook{}, fmt.Errorf("create workspace webhook: %w", err)
	}
	return CreatedWebhook{
		Webhook:      decodeWebhookRow(row),
		Secret:       secret,
		InboundToken: inboundPlain,
	}, nil
}

func (s *WebhookService) Update(ctx context.Context, wsID, id uuid.UUID, in UpdateWebhookInput) (Webhook, error) {
	existing, err := s.queries.GetWorkspaceWebhook(ctx, db.GetWorkspaceWebhookParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, ErrWebhookNotFound
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("get workspace webhook: %w", err)
	}

	name := existing.Name
	if in.Name != nil {
		name, err = validateDisplayName(*in.Name)
		if err != nil {
			return Webhook{}, err
		}
	}
	targetURL := existing.TargetUrl
	if in.TargetURL != nil {
		targetURL, err = validateWebhookTargetURL(*in.TargetURL, s.config.AllowPrivateWebhookURLs)
		if err != nil {
			return Webhook{}, err
		}
	}
	eventsJSON := existing.Events
	if in.Events != nil {
		events, err := validateWebhookEvents(*in.Events)
		if err != nil {
			return Webhook{}, err
		}
		eventsJSON, err = json.Marshal(events)
		if err != nil {
			return Webhook{}, fmt.Errorf("encode webhook events: %w", err)
		}
	}
	enabled := existing.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	row, err := s.queries.UpdateWorkspaceWebhook(ctx, db.UpdateWorkspaceWebhookParams{
		WorkspaceID: wsID,
		ID:          id,
		Name:        name,
		TargetUrl:   targetURL,
		Events:      eventsJSON,
		Enabled:     enabled,
		UpdatedAt:   s.now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, ErrWebhookNotFound
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("update workspace webhook: %w", err)
	}
	return decodeWebhookRow(row), nil
}

func (s *WebhookService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	rows, err := s.queries.DeleteWorkspaceWebhook(ctx, db.DeleteWorkspaceWebhookParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return fmt.Errorf("delete workspace webhook: %w", err)
	}
	if rows == 0 {
		return ErrWebhookNotFound
	}
	return nil
}

func (s *WebhookService) Test(ctx context.Context, wsID, id uuid.UUID) (Webhook, error) {
	row, err := s.queries.GetWorkspaceWebhook(ctx, db.GetWorkspaceWebhookParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, ErrWebhookNotFound
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("get workspace webhook for test: %w", err)
	}
	if strings.TrimSpace(row.TargetUrl) == "" {
		return Webhook{}, ErrValidation{Field: "target_url", Message: "target_url is required to test outbound delivery"}
	}
	if _, err := validateWebhookTargetURL(row.TargetUrl, s.config.AllowPrivateWebhookURLs); err != nil {
		return Webhook{}, err
	}
	preference, err := workspaceInterfaceLanguage(ctx, s.queries, wsID)
	if err != nil {
		return Webhook{}, err
	}
	summary := fmt.Sprintf(locale.Text(preference, "接力测试通知：%s", "Baton test notification for %s"), row.Name)
	updated, err := s.deliverToWebhook(ctx, row, "webhook:test", summary, preference, map[string]any{
		"webhook_id": row.ID,
		"name":       row.Name,
		"kind":       row.Kind,
	})
	if err != nil {
		return Webhook{}, err
	}
	return decodeWebhookRow(updated), nil
}

func (s *WebhookService) Enqueue(event Event) {
	if s == nil || !slices.Contains(allowedWebhookEvents, event.Type) {
		return
	}
	if event.Type == EventRunChanged {
		if rc, ok := event.Value.(RunChanged); ok && (rc.Scope == "chat" || rc.ChatID != nil) {
			return
		}
	}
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
		case <-s.ctx.Done():
			return
		}
		s.dispatchEvent(s.ctx, event)
	}()
}

func (s *WebhookService) dispatchEvent(ctx context.Context, event Event) {
	if ctx.Err() != nil {
		return
	}
	hooks, err := s.queries.ListEnabledWorkspaceWebhooks(ctx, event.WorkspaceID)
	if err != nil || len(hooks) == 0 {
		return
	}
	preference, err := workspaceInterfaceLanguage(ctx, s.queries, event.WorkspaceID)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("read workspace webhook language", "workspace_id", event.WorkspaceID, "error", err)
		}
		preference = locale.Chinese
	}
	summary, data := summarizeEventForWebhook(event, preference)
	for _, hook := range hooks {
		if ctx.Err() != nil {
			return
		}
		if strings.TrimSpace(hook.TargetUrl) == "" {
			continue
		}
		decoded := decodeWebhookRow(hook)
		if !slices.Contains(decoded.EventsList, event.Type) {
			continue
		}
		if _, err := validateWebhookTargetURL(hook.TargetUrl, s.config.AllowPrivateWebhookURLs); err != nil {
			continue
		}
		if _, err := s.deliverToWebhook(ctx, hook, event.Type, summary, preference, data); err != nil && ctx.Err() == nil && s.logger != nil {
			s.logger.Warn("deliver workspace webhook", "webhook_id", hook.ID, "error", err)
		}
	}
}

func webhookEventLabel(eventType, preference string) string {
	switch eventType {
	case EventIssueCreated:
		return locale.Text(preference, "新建任务", "Issue created")
	case EventIssueUpdated:
		return locale.Text(preference, "任务已更新", "Issue updated")
	case EventRunChanged:
		return locale.Text(preference, "运行状态更新", "Run status changed")
	case "webhook:test":
		return locale.Text(preference, "测试通知", "Test notification")
	default:
		return eventType
	}
}

var webhookStatuses = map[string]struct{ chinese, english string }{
	"backlog":     {"待规划", "Backlog"},
	"todo":        {"待处理", "To do"},
	"in_progress": {"处理中", "In progress"},
	"in_review":   {"审核中", "In review"},
	"blocked":     {"已阻塞", "Blocked"},
	"done":        {"已完成", "Done"},
	"cancelled":   {"已取消", "Canceled"},
	"queued":      {"排队中", "Queued"},
	"claimed":     {"已认领", "Claimed"},
	"running":     {"运行中", "Running"},
	"completed":   {"已完成", "Completed"},
	"failed":      {"失败", "Failed"},
}

func webhookStatusLabel(status, preference string) string {
	if label, ok := webhookStatuses[status]; ok {
		return locale.Text(preference, label.chinese, label.english)
	}
	return status
}

func summarizeEventForWebhook(event Event, preference string) (string, any) {
	switch event.Type {
	case EventIssueCreated, EventIssueUpdated:
		if issue, ok := event.Value.(Issue); ok {
			summary := fmt.Sprintf("[%s] %s: %s — %s (%s)", locale.Text(preference, "接力", "Baton"),
				webhookEventLabel(event.Type, preference), issue.Identifier, issue.Title, webhookStatusLabel(issue.StatusKey, preference))
			return summary, map[string]any{
				"id":          issue.ID,
				"identifier":  issue.Identifier,
				"title":       issue.Title,
				"status_key":  issue.StatusKey,
				"priority":    issue.Priority,
				"description": NeutralDocMentions(issue.Description),
			}
		}
	case EventCommentCreated, EventCommentUpdated:
		if c, ok := event.Value.(Comment); ok {
			c.Body = NeutralDocMentions(c.Body)
			event.Value = c
		}
	case EventRunChanged:
		if run, ok := event.Value.(RunChanged); ok {
			summary := fmt.Sprintf(locale.Text(preference, "[接力] 运行 %s 的状态：%s", "[Baton] Run %s status: %s"),
				run.ID.String()[:8], webhookStatusLabel(run.Status, preference))
			return summary, run
		}
	}
	return fmt.Sprintf("[%s] %s", locale.Text(preference, "接力", "Baton"), webhookEventLabel(event.Type, preference)), event.Value
}

func formatWebhookPayload(hook db.WorkspaceWebhook, deliveryID uuid.UUID, eventType, summary, preference string, data any, now time.Time) ([]byte, error) {
	switch hook.Kind {
	case "slack":
		return json.Marshal(map[string]any{
			"text": summary,
			"blocks": []map[string]any{
				{
					"type": "section",
					"text": map[string]string{
						"type": "mrkdwn",
						"text": fmt.Sprintf("*%s*\n%s: %s", summary, locale.Text(preference, "事件", "Event"), webhookEventLabel(eventType, preference)),
					},
				},
			},
		})
	case "feishu":
		return json.Marshal(map[string]any{
			"msg_type": "interactive",
			"card": map[string]any{
				"header": map[string]any{
					"title": map[string]string{
						"tag":     "plain_text",
						"content": fmt.Sprintf("%s · %s", locale.Text(preference, "接力", "Baton"), webhookEventLabel(eventType, preference)),
					},
				},
				"elements": []map[string]string{
					{
						"tag":     "markdown",
						"content": summary,
					},
				},
			},
		})
	case "telegram":
		payload := map[string]any{
			"text":       summary,
			"parse_mode": "Markdown",
		}
		if u, err := url.Parse(hook.TargetUrl); err == nil {
			if chatID := strings.TrimSpace(u.Query().Get("chat_id")); chatID != "" {
				payload["chat_id"] = chatID
			}
		}
		return json.Marshal(payload)
	default:
		return json.Marshal(map[string]any{
			"id":           deliveryID,
			"event":        eventType,
			"workspace_id": hook.WorkspaceID,
			"timestamp":    now.UTC().Format(time.RFC3339Nano),
			"summary":      summary,
			"data":         data,
		})
	}
}

func signWebhookBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *WebhookService) deliverToWebhook(ctx context.Context, hook db.WorkspaceWebhook, eventType, summary, preference string, data any) (db.WorkspaceWebhook, error) {
	now := s.now()
	deliveryID := uuid.New()
	body, err := formatWebhookPayload(hook, deliveryID, eventType, summary, preference, data, now)
	if err != nil {
		return db.WorkspaceWebhook{}, fmt.Errorf("encode webhook payload: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, webhookDeliveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, hook.TargetUrl, bytes.NewReader(body))
	if err != nil {
		return db.WorkspaceWebhook{}, fmt.Errorf("build webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Baton-Webhook/1.0")
	req.Header.Set("X-Baton-Event", eventType)
	req.Header.Set("X-Baton-Delivery", deliveryID.String())
	req.Header.Set("X-Baton-Signature-256", signWebhookBody(hook.Secret, body))

	var status pgtype.Int4
	var deliveryErr string
	resp, doErr := s.httpClient.Do(req)
	if doErr != nil {
		deliveryErr = sanitizeSessionField(doErr.Error(), maxDeliveryErrorRunes)
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		status = pgconv.Int4(int32(resp.StatusCode))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			deliveryErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
	}

	triggeredAt := s.now()
	saved, recErr := s.queries.RecordWebhookDelivery(ctx, db.RecordWebhookDeliveryParams{
		WorkspaceID:        hook.WorkspaceID,
		ID:                 hook.ID,
		LastDeliveryStatus: status,
		LastDeliveryError:  deliveryErr,
		LastTriggeredAt:    pgconv.Timestamptz(triggeredAt),
		UpdatedAt:          triggeredAt,
	})
	if recErr != nil {
		return db.WorkspaceWebhook{}, fmt.Errorf("record webhook delivery: %w", recErr)
	}
	return saved, nil
}

func (s *WebhookService) ExecuteInbound(ctx context.Context, rawToken string, in InboundWebhookInput) (InboundWebhookResult, error) {
	rawToken = strings.TrimSpace(rawToken)
	if !inboundTokenPattern.MatchString(rawToken) {
		return InboundWebhookResult{}, ErrInvalidWebhookToken
	}
	hook, err := s.queries.GetEnabledWebhookByInboundHash(ctx, auth.HashAccessToken(rawToken))
	if errors.Is(err, pgx.ErrNoRows) {
		return InboundWebhookResult{}, ErrInvalidWebhookToken
	}
	if err != nil {
		return InboundWebhookResult{}, fmt.Errorf("look up inbound webhook: %w", err)
	}
	creatorMember, err := s.queries.GetMember(ctx, db.GetMemberParams{
		WorkspaceID: hook.WorkspaceID,
		UserID:      hook.CreatedBy,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return InboundWebhookResult{}, ErrNotMember
	}
	if err != nil {
		return InboundWebhookResult{}, fmt.Errorf("verify webhook creator membership: %w", err)
	}

	action := strings.TrimSpace(in.Action)
	switch action {
	case "create_issue":
		title := in.Title
		input := IssueInput{Title: &title}
		if in.Description != "" {
			desc := in.Description
			input.Description = &desc
		}
		if strings.TrimSpace(in.Priority) != "" {
			prio := strings.TrimSpace(in.Priority)
			input.Priority = &prio
		}
		actorCtx := WithMemberActor(ctx, hook.CreatedBy)
		created, err := s.issues.Create(actorCtx, hook.WorkspaceID, Actor{Type: ActorMember, ID: hook.CreatedBy}, input)
		if err != nil {
			return InboundWebhookResult{}, err
		}
		_ = s.queries.TouchWebhookTriggered(ctx, db.TouchWebhookTriggeredParams{
			ID:              hook.ID,
			LastTriggeredAt: pgconv.Timestamptz(s.now()),
		})
		return InboundWebhookResult{
			OK:         true,
			Action:     "create_issue",
			IssueID:    created.ID,
			Identifier: created.Identifier,
		}, nil

	case "approve_review", "return_review":
		issueRef := strings.TrimSpace(in.Issue)
		if issueRef == "" {
			return InboundWebhookResult{}, ErrValidation{Field: "issue", Message: "issue identifier or ID is required"}
		}
		issueRow, err := s.issues.reviewIssue(ctx, hook.WorkspaceID, issueRef)
		if err != nil {
			return InboundWebhookResult{}, err
		}
		rounds, err := s.queries.ListIssueReviews(ctx, db.ListIssueReviewsParams{
			WorkspaceID: hook.WorkspaceID,
			IssueID:     issueRow.ID,
		})
		if err != nil {
			return InboundWebhookResult{}, fmt.Errorf("list issue reviews for inbound webhook: %w", err)
		}
		if len(rounds) == 0 || rounds[0].State != "pending" {
			return InboundWebhookResult{}, ErrReviewConflict
		}
		pending := rounds[0]
		reviewerActorID := hook.CreatedBy
		if pending.ReviewerID != hook.CreatedBy && CanAdministerWorkspace(creatorMember.Role) {
			if ok, mErr := isIssueMember(ctx, s.queries, hook.WorkspaceID, pending.ReviewerID); mErr == nil && ok {
				reviewerActorID = pending.ReviewerID
			}
		}

		decision := ReviewDecision{
			ID:     pending.ID,
			Reason: in.Reason,
		}
		if action == "approve_review" {
			decision.State = "approved"
		} else {
			decision.State = "returned"
			decision.BackStatusKey = strings.TrimSpace(in.BackStatusKey)
			if !pending.BackStatusKey.Valid && decision.BackStatusKey == "" {
				steps, stepsErr := ApplicableIssueSteps(ctx, s.queries, hook.WorkspaceID, issueRow.ProjectID, issueRow.IssueTypeKey)
				if stepsErr == nil {
					if gate, hasGate := findIssueStep(steps, pending.StatusKey); hasGate {
						for _, candidate := range steps {
							if candidate.Position < gate.Position && reviewReturnTarget(candidate) {
								decision.BackStatusKey = candidate.StatusKey
							}
						}
					}
				}
			}
		}

		actorCtx := WithMemberActor(ctx, reviewerActorID)
		result, err := s.issues.DecideReview(actorCtx, hook.WorkspaceID, issueRef, decision)
		if err != nil {
			return InboundWebhookResult{}, err
		}
		_ = s.queries.TouchWebhookTriggered(ctx, db.TouchWebhookTriggeredParams{
			ID:              hook.ID,
			LastTriggeredAt: pgconv.Timestamptz(s.now()),
		})
		return InboundWebhookResult{
			OK:      true,
			Action:  action,
			IssueID: result.Issue.ID,
		}, nil

	default:
		return InboundWebhookResult{}, ErrValidation{Field: "action", Message: "action must be create_issue, approve_review or return_review"}
	}
}
