package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrMessageDraftNotFound  = errors.New("task draft not found")
	ErrMessageDraftProcessed = errors.New("task draft already processed or expired")
)

// A command is the first word of the message: a half- or full-width slash,
// then 任务 or issue in any case, optionally addressed as Telegram's /issue@bot.
func parseMessageIssueCommand(text string) (title, description string, command bool) {
	line, body, _ := strings.Cut(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	line = strings.TrimSpace(line)
	rest, ok := strings.CutPrefix(line, "/")
	if !ok {
		rest, ok = strings.CutPrefix(line, "／")
	}
	if !ok {
		return "", "", false
	}
	switch {
	case strings.HasPrefix(rest, "任务"):
		rest = rest[len("任务"):]
	case len(rest) >= len("issue") && strings.EqualFold(rest[:len("issue")], "issue"):
		rest = rest[len("issue"):]
		// Latin command words need a boundary so /issues or /issuetracker stay chat.
		if next, _ := utf8.DecodeRuneInString(rest); isASCIIWordRune(next) {
			return "", "", false
		}
	default:
		return "", "", false
	}
	if bot, ok := strings.CutPrefix(rest, "@"); ok {
		end := strings.IndexFunc(bot, func(r rune) bool { return !isASCIIWordRune(r) })
		if end < 0 {
			end = len(bot)
		}
		if end == 0 {
			return "", "", false
		}
		rest = bot[end:]
	}
	rest = strings.TrimSpace(rest)
	if after, ok := strings.CutPrefix(rest, ":"); ok {
		rest = after
	} else if after, ok := strings.CutPrefix(rest, "："); ok {
		rest = after
	}
	return strings.TrimSpace(rest), strings.TrimSpace(body), true
}

var slackUserMention = regexp.MustCompile(`<@([^>|\s]+)(?:\|([^>]*))?>`)

// readableMentions turns a platform's user mention markup into @name, or drops
// it when the payload carries no name, so draft titles read like the chat did.
func (ev parsedIMInboundEvent) readableMentions(provider, text string) string {
	var pattern *regexp.Regexp
	switch provider {
	case "slack":
		pattern = slackUserMention
	case "feishu":
		pattern = feishuMentionKey
	default:
		return text
	}
	var out strings.Builder
	last := 0
	for _, m := range pattern.FindAllStringSubmatchIndex(text, -1) {
		name := ""
		if provider == "feishu" {
			name = ev.mentionNames[text[m[0]:m[1]]]
		} else if m[4] >= 0 {
			name = text[m[4]:m[5]]
		}
		name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "@"))
		out.WriteString(text[last:m[0]])
		last = m[1]
		if name != "" {
			out.WriteString("@" + name)
			continue
		}
		next := last
		for next < len(text) && (text[next] == ' ' || text[next] == '\t') {
			next++
		}
		kept := out.String()
		trimmed := strings.TrimRight(kept, " \t")
		switch {
		case next == len(text) || text[next] == '\n':
			out.Reset()
			out.WriteString(trimmed)
			last = next
		case trimmed == "" || strings.HasSuffix(trimmed, "\n") || len(trimmed) < len(kept):
			last = next
		}
	}
	out.WriteString(text[last:])
	return out.String()
}

func isASCIIWordRune(r rune) bool {
	return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_')
}

func saveMessageDraft(
	ctx context.Context, q *db.Queries, row db.AgentMessagingChannel, user uuid.UUID,
	ev parsedIMInboundEvent, title, description, language, origin string, secret []byte, now time.Time,
) (string, bool, error) {
	input := IssueInput{Title: &title, Description: &description}
	if title == "" {
		return locale.Text(language, "用法：/任务 标题，后续行可填写描述。", "Use /issue Title, followed by an optional description on the next lines."), false, nil
	}
	if err := validateIssueInput(&input); err != nil {
		return locale.Text(language, "请将标题限制在 200 个字符、描述限制在 100000 个字符以内。", "Use a title of up to 200 characters and a description of up to 100,000 characters."), false, nil
	}
	contextEnc := ""
	if ev.SessionWebhook != "" {
		var err error
		contextEnc, err = encryptWorkspaceSecretString(ctx, q, row.WorkspaceID, secret, now, ev.SessionWebhook)
		if err != nil {
			return "", false, err
		}
	}
	d, err := q.InsertMessageIssueDraft(ctx, db.InsertMessageIssueDraftParams{
		WorkspaceID: row.WorkspaceID, UserID: user, ChannelID: row.ID, Provider: row.Provider,
		ExternalThreadKey: ev.ExternalThreadKey, ReplyContextEnc: contextEnc,
		Title: *input.Title, Description: *input.Description, CreatedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour),
	})
	if err != nil {
		return "", false, fmt.Errorf("save message issue draft: %w", err)
	}
	item, err := inboxItemParams(ctx, q, CreateInboxItemInput{
		WorkspaceID: d.WorkspaceID, UserID: user, Kind: "message_issue_draft",
		Title: d.Title, Details: map[string]any{"draft_id": d.ID},
	}, now)
	if err != nil {
		return "", false, err
	}
	if _, err := q.CreateInboxItem(ctx, item); err != nil {
		return "", false, fmt.Errorf("save message draft inbox item: %w", err)
	}
	ws, err := q.GetWorkspaceByID(ctx, d.WorkspaceID)
	if err != nil {
		return "", false, err
	}
	link := origin + "/" + url.PathEscape(ws.Slug) + "/message-drafts/" + d.ID.String()
	return fmt.Sprintf(locale.Text(language, "已生成任务草稿《%s》，打开链接确认创建： %s", "Task draft “%s” is ready. Review and create it in Baton: %s"), d.Title, link), true, nil
}

type MessageDraftView struct {
	ID              uuid.UUID  `json:"id"`
	Provider        string     `json:"provider"`
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	Status          string     `json:"status"`
	IssueID         *uuid.UUID `json:"issue_id,omitempty"`
	IssueIdentifier string     `json:"issue_identifier,omitempty"`
	IssueTitle      string     `json:"issue_title,omitempty"`
	ExpiresAt       time.Time  `json:"expires_at"`
}

// settleMessageDraft records the outcome on the draft and its inbox item together.
func settleMessageDraft(ctx context.Context, q *db.Queries, ws, user, id uuid.UUID, status string, issue pgtype.UUID, now time.Time) (bool, error) {
	n, err := q.FinishMessageIssueDraft(ctx, db.FinishMessageIssueDraftParams{WorkspaceID: ws, UserID: user, ID: id, Status: status, IssueID: issue})
	if err != nil || n == 0 {
		return false, err
	}
	err = q.SettleMessageDraftInbox(ctx, db.SettleMessageDraftInboxParams{
		Now: pgconv.Timestamptz(now), IssueID: issue, Status: status, WorkspaceID: ws, UserID: user, DraftID: id,
	})
	if err != nil {
		return false, fmt.Errorf("settle message draft inbox item: %w", err)
	}
	return true, nil
}

func (s *IMChannelService) GetDraft(ctx context.Context, ws, user, id uuid.UUID) (MessageDraftView, error) {
	key := db.GetMessageIssueDraftParams{WorkspaceID: ws, UserID: user, ID: id}
	d, err := s.queries.GetMessageIssueDraft(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return MessageDraftView{}, ErrMessageDraftNotFound
	}
	if err != nil {
		return MessageDraftView{}, err
	}
	if d.Status == "pending" && !d.ExpiresAt.After(s.now()) {
		var expired bool
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			var err error
			expired, err = settleMessageDraft(ctx, s.queries.WithTx(tx), ws, user, id, "expired", pgtype.UUID{}, s.now())
			return err
		})
		if err != nil {
			return MessageDraftView{}, err
		}
		if expired {
			s.publishScoped(ws, Actor{Type: ActorMember, ID: user}, &user, EventInboxChanged, nil)
		}
		return s.GetDraft(ctx, ws, user, id)
	}
	view := MessageDraftView{
		ID: d.ID, Provider: d.Provider, Title: d.Title, Description: d.Description,
		Status: d.Status, IssueID: pgconv.PtrUUID(d.IssueID), ExpiresAt: d.ExpiresAt,
	}
	if d.IssueID.Valid {
		issue, err := s.queries.GetMessageDraftIssue(ctx, db.GetMessageDraftIssueParams{WorkspaceID: ws, IssueID: d.IssueID.Bytes, UserID: user})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return MessageDraftView{}, err
		}
		view.IssueIdentifier, view.IssueTitle = issue.Identifier, issue.Title
	}
	return view, nil
}

func lockPendingDraft(ctx context.Context, q *db.Queries, ws, user, id uuid.UUID, now func() time.Time) (db.MessageIssueDraft, error) {
	d, err := q.LockMessageIssueDraft(ctx, db.LockMessageIssueDraftParams{WorkspaceID: ws, UserID: user, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrMessageDraftNotFound
	}
	if err != nil {
		return d, err
	}
	if d.Status != "pending" || !d.ExpiresAt.After(now()) {
		return d, ErrMessageDraftProcessed
	}
	return d, nil
}

func (s *IMChannelService) DiscardDraft(ctx context.Context, ws, user, id uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := lockPendingDraft(ctx, q, ws, user, id, s.now); err != nil {
			return err
		}
		_, err := settleMessageDraft(ctx, q, ws, user, id, "discarded", pgtype.UUID{}, s.now())
		return err
	})
	if err == nil {
		s.publishScoped(ws, Actor{Type: ActorMember, ID: user}, &user, EventInboxChanged, nil)
	}
	return err
}

func (s *IMChannelService) ConfirmDraft(ctx context.Context, ws, user, id uuid.UUID, input IssueInput) (Issue, error) {
	d, err := s.GetDraft(ctx, ws, user, id)
	if err != nil {
		return Issue{}, err
	}
	if d.Status != "pending" {
		return Issue{}, ErrMessageDraftProcessed
	}
	source := db.MessageIssueDraft{ID: id}
	input.messageDraft = &source
	issue, err := s.Issues.Create(ctx, ws, Actor{Type: ActorMember, ID: user}, input)
	if err != nil {
		return Issue{}, err
	}
	s.publishScoped(ws, Actor{Type: ActorMember, ID: user}, &user, EventInboxChanged, nil)
	// Once committed, the receipt belongs to the issue even if its browser request disconnects.
	receiptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), imSendTimeout)
	defer cancel()
	if err := s.deliverIssueReceipt(receiptCtx, source, issue); err != nil {
		s.logger.Warn("message issue receipt delivery failed", "provider", source.Provider, "channel_id", source.ChannelID, "issue_id", issue.ID)
	}
	return issue, nil
}

func (s *IMChannelService) deliverIssueReceipt(ctx context.Context, source db.MessageIssueDraft, issue Issue) error {
	ch, err := s.queries.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{WorkspaceID: source.WorkspaceID, ID: source.ChannelID})
	if err != nil {
		return err
	}
	ws, err := s.queries.GetWorkspaceByID(ctx, source.WorkspaceID)
	if err != nil {
		return err
	}
	token := ""
	if source.ReplyContextEnc != "" {
		token, err = decryptWorkspaceSecretString(ctx, s.queries, source.WorkspaceID, s.jwtSecret, source.ReplyContextEnc)
		if err != nil {
			return err
		}
	}
	reply := issue.Identifier + " " + issue.Title + "\n" + s.appOrigin + "/" + url.PathEscape(ws.Slug) + "/issues/" + url.PathEscape(issue.Identifier)
	if ch.Provider == "weixin" {
		if ch.ExternalUserID != source.ExternalThreadKey || ch.OwnerUserID != source.UserID {
			return ErrMessagingChannelForbidden
		}
		bot, err := decryptWorkspaceSecretString(ctx, s.queries, ch.WorkspaceID, s.jwtSecret, ch.BotTokenEnc)
		if err != nil {
			return err
		}
		return s.Weixin.sendWeixinReply(ctx, ch.BaseUrl, bot, source.ExternalThreadKey, token, reply)
	}
	return s.deliverOutboundReply(ctx, ch, source.ExternalThreadKey, token, reply)
}

func (s *WeixinService) processIssueCommand(ctx context.Context, row db.AgentMessagingChannel, msg ilinkMessage, title, description, language string) (string, error) {
	var reply string
	var created bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockActiveMember(ctx, q, row.WorkspaceID, row.OwnerUserID); err != nil {
			return err
		}
		if err := lockIssueWorkspaceShare(ctx, q, row.WorkspaceID); err != nil {
			return err
		}
		current, err := q.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{WorkspaceID: row.WorkspaceID, ID: row.ID})
		if err != nil {
			return err
		}
		if current.ExternalUserID == "" || current.ExternalUserID != msg.FromUserID || current.OwnerUserID != row.OwnerUserID {
			return ErrMessagingChannelForbidden
		}
		if _, err := imMemberAgent(ctx, q, current, current.OwnerUserID); err != nil {
			return err
		}
		ev := parsedIMInboundEvent{ExternalThreadKey: msg.FromUserID, SessionWebhook: msg.ContextToken}
		key := msg.ClientID
		if msg.MessageID != 0 {
			key = strconv.FormatInt(msg.MessageID, 10)
		} else if key == "" && msg.Seq != 0 {
			key = strconv.FormatInt(msg.Seq, 10)
		}
		if key != "" {
			if err := markIMEvent(ctx, q, row.WorkspaceID, row.ID, key, s.now()); err != nil {
				return err
			}
		}
		reply, created, err = saveMessageDraft(ctx, q, current, current.OwnerUserID, ev, title, description, language, s.appOrigin, s.jwtSecret, s.now())
		return err
	})
	if errors.Is(err, errIMDuplicate) {
		return "", nil
	}
	if err == nil && created {
		s.publishScoped(row.WorkspaceID, Actor{Type: ActorMember, ID: row.OwnerUserID}, &row.OwnerUserID, EventInboxChanged, nil)
	}
	return reply, err
}
