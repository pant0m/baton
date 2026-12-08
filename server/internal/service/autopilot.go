package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/robfig/cron/v3"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	defaultAutopilotTickInterval      = 30 * time.Second
	defaultAutopilotCatchUpWindow     = 5 * time.Minute
	AutopilotExecutionModeCreateIssue = "create_issue"
	AutopilotExecutionModeRunOnly     = "run_only"
)

var (
	ErrAutopilotNotFound       = errors.New("autopilot not found")
	ErrAutopilotWebhookInvalid = errors.New("invalid or disabled autopilot webhook token")
	templateTokenPattern       = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`)
)

type autopilotExecutionKey struct{}

func withAutopilotExecution(ctx context.Context, creator uuid.UUID) context.Context {
	return context.WithValue(ctx, autopilotExecutionKey{}, creator)
}

func isAutopilotExecution(ctx context.Context) bool {
	_, active := ctx.Value(autopilotExecutionKey{}).(uuid.UUID)
	return active
}

var standardCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

type CronSchedule struct {
	sched cron.Schedule
}

func parseCronDOWAtom(s string) (int, bool) {
	switch strings.ToLower(s) {
	case "sun":
		return 0, true
	case "mon":
		return 1, true
	case "tue":
		return 2, true
	case "wed":
		return 3, true
	case "thu":
		return 4, true
	case "fri":
		return 5, true
	case "sat":
		return 6, true
	}
	if len(s) != 1 || s[0] < '0' || s[0] > '7' {
		return 0, false
	}
	return int(s[0] - '0'), true
}

// normalizeCronDOWField rewrites POSIX day-of-week 7 (Sunday) to 0 so robfig/cron
// (which accepts 0-6) stays compatible with standard 5-field cron expressions.
func normalizeCronDOWField(field string) string {
	parts := strings.Split(field, ",")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		rangePart, stepPart, hasStep := strings.Cut(seg, "/")
		if !strings.Contains(rangePart, "7") {
			out = append(out, seg)
			continue
		}
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepPart)
			if err != nil || n <= 0 {
				out = append(out, seg)
				continue
			}
			step = n
		}
		var start, end int
		if lo, hi, isRange := strings.Cut(rangePart, "-"); isRange {
			var ok1, ok2 bool
			start, ok1 = parseCronDOWAtom(lo)
			end, ok2 = parseCronDOWAtom(hi)
			if !ok1 || !ok2 || start > end {
				out = append(out, seg)
				continue
			}
		} else {
			var ok bool
			start, ok = parseCronDOWAtom(rangePart)
			if !ok {
				out = append(out, seg)
				continue
			}
			end = start
		}
		var seen [7]bool
		for v := start; v <= end; v += step {
			day := v % 7
			if !seen[day] {
				seen[day] = true
				out = append(out, strconv.Itoa(day))
			}
		}
	}
	return strings.Join(out, ",")
}

// ParseCron parses a standard 5-field cron expression: min hour dom month dow.
func ParseCron(expr string) (*CronSchedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, errors.New("cron expression must have exactly 5 fields (minute hour day-of-month month day-of-week)")
	}
	upperFirst := strings.ToUpper(fields[0])
	if strings.HasPrefix(upperFirst, "TZ=") || strings.HasPrefix(upperFirst, "CRON_TZ=") {
		return nil, errors.New("inline timezone prefixes are not allowed in cron expressions")
	}
	fields[4] = normalizeCronDOWField(fields[4])
	sched, err := standardCronParser.Parse(strings.Join(fields, " "))
	if err != nil {
		return nil, err
	}
	return &CronSchedule{sched: sched}, nil
}

// Next returns the next execution time strictly after `after` in `loc`.
func (c *CronSchedule) Next(after time.Time, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	base := after.In(loc)
	next := c.sched.Next(base)
	if next.IsZero() || next.After(base.AddDate(4, 0, 0)) {
		return time.Time{}, errors.New("no matching cron occurrence within 4 years")
	}
	return next, nil
}

type CronPreviewResult struct {
	Valid    bool     `json:"valid"`
	NextRuns []string `json:"next_runs"`
	Error    string   `json:"error"`
}

func PreviewCron(expr, tz string, now time.Time, count int) CronPreviewResult {
	if count <= 0 {
		count = 5
	}
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return CronPreviewResult{Valid: false, NextRuns: []string{}, Error: fmt.Sprintf("invalid timezone %q", tz)}
	}
	sched, err := ParseCron(expr)
	if err != nil {
		return CronPreviewResult{Valid: false, NextRuns: []string{}, Error: err.Error()}
	}
	runs := make([]string, 0, count)
	cur := now
	for range count {
		next, err := sched.Next(cur, loc)
		if err != nil {
			return CronPreviewResult{Valid: false, NextRuns: []string{}, Error: err.Error()}
		}
		runs = append(runs, next.Format(time.RFC3339))
		cur = next
	}
	return CronPreviewResult{Valid: true, NextRuns: runs, Error: ""}
}

type AutopilotStatusTrigger struct {
	Enabled       bool   `json:"enabled"`
	FromStatusKey string `json:"from_status_key,omitempty"`
	ToStatusKey   string `json:"to_status_key"`
}

type AutopilotCommentTrigger struct {
	Enabled bool   `json:"enabled"`
	Phrase  string `json:"phrase"`
}

type AutopilotConditions struct {
	EnableSchedule bool                     `json:"enable_schedule"`
	EnableWebhook  bool                     `json:"enable_webhook"`
	StatusTrigger  *AutopilotStatusTrigger  `json:"status_trigger,omitempty"`
	CommentTrigger *AutopilotCommentTrigger `json:"comment_trigger,omitempty"`
}

type AutopilotView struct {
	ID                       uuid.UUID           `json:"id"`
	WorkspaceID              uuid.UUID           `json:"workspace_id"`
	Name                     string              `json:"name"`
	Description              string              `json:"description"`
	ExecutionMode            string              `json:"execution_mode"`
	RunChatID                *uuid.UUID          `json:"run_chat_id"`
	TriggerKind              string              `json:"trigger_kind"`
	Enabled                  bool                `json:"enabled"`
	CronExpression           string              `json:"cron_expression"`
	Timezone                 string              `json:"timezone"`
	WebhookToken             string              `json:"webhook_token,omitempty"`
	WebhookPath              string              `json:"webhook_path,omitempty"`
	PayloadFilterPath        string              `json:"payload_filter_path"`
	PayloadFilterValue       string              `json:"payload_filter_value"`
	Conditions               AutopilotConditions `json:"conditions"`
	ProjectID                *uuid.UUID          `json:"project_id"`
	AssigneeType             string              `json:"assignee_type"`
	AssigneeID               *uuid.UUID          `json:"assignee_id"`
	IssueTitleTemplate       string              `json:"issue_title_template"`
	IssueDescriptionTemplate string              `json:"issue_description_template"`
	LastRunAt                *time.Time          `json:"last_run_at"`
	NextRunAt                *time.Time          `json:"next_run_at"`
	RunCount                 int32               `json:"run_count"`
	CreatedBy                uuid.UUID           `json:"created_by"`
	CreatedAt                time.Time           `json:"created_at"`
	UpdatedAt                time.Time           `json:"updated_at"`
}

type AutopilotRunView struct {
	ID              uuid.UUID  `json:"id"`
	WorkspaceID     uuid.UUID  `json:"workspace_id"`
	AutopilotID     uuid.UUID  `json:"autopilot_id"`
	Source          string     `json:"source"`
	TriggerSource   string     `json:"trigger_source"`
	Status          string     `json:"status"`
	IssueID         *uuid.UUID `json:"issue_id"`
	IssueIdentifier string     `json:"issue_identifier"`
	ChatID          *uuid.UUID `json:"chat_id"`
	RunID           *uuid.UUID `json:"run_id"`
	SourceIssueID   *uuid.UUID `json:"source_issue_id"`
	SourceCommentID *uuid.UUID `json:"source_comment_id"`
	ErrorMessage    string     `json:"error_message"`
	CreatedAt       time.Time  `json:"created_at"`
}

type CreateAutopilotInput struct {
	Name                     string
	Description              string
	ExecutionMode            string
	TriggerKind              string
	Enabled                  *bool
	CronExpression           string
	Timezone                 string
	PayloadFilterPath        string
	PayloadFilterValue       string
	Conditions               *AutopilotConditions
	ProjectID                *uuid.UUID
	AssigneeType             string
	AssigneeID               *uuid.UUID
	IssueTitleTemplate       string
	IssueDescriptionTemplate string
}

type UpdateAutopilotInput struct {
	Name                     *string
	Description              *string
	ExecutionMode            *string
	TriggerKind              *string
	Enabled                  *bool
	CronExpression           *string
	Timezone                 *string
	PayloadFilterPath        *string
	PayloadFilterValue       *string
	Conditions               *AutopilotConditions
	ProjectID                *pgtype.UUID
	AssigneeType             *string
	AssigneeID               *pgtype.UUID
	IssueTitleTemplate       *string
	IssueDescriptionTemplate *string
}

type AutopilotService struct {
	eventSource
	pool          *pgxpool.Pool
	q             *db.Queries
	issues        *IssueService
	Runs          *RunService
	now           func() time.Time
	logger        *slog.Logger
	TickInterval  time.Duration
	CatchUpWindow time.Duration

	mu     sync.Mutex
	closed bool
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewAutopilotService(pool *pgxpool.Pool, q *db.Queries, issues *IssueService, now func() time.Time, logger *slog.Logger) *AutopilotService {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &AutopilotService{
		pool:          pool,
		q:             q,
		issues:        issues,
		now:           now,
		logger:        logger,
		TickInterval:  defaultAutopilotTickInterval,
		CatchUpWindow: defaultAutopilotCatchUpWindow,
	}
	if issues != nil {
		issues.Autopilots = s
	}
	return s
}

func (s *AutopilotService) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		close(done)
		return done
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.wg.Add(1)
	s.mu.Unlock()

	interval := s.TickInterval
	if interval <= 0 {
		interval = defaultAutopilotTickInterval
	}
	go func() {
		defer close(done)
		defer s.wg.Done()
		defer cancel()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				s.RunDueOnce(runCtx)
			}
		}
	}()
	return done
}

func (s *AutopilotService) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func decodeAutopilotConditions(row db.Autopilot) AutopilotConditions {
	var conds AutopilotConditions
	if len(row.Conditions) > 0 {
		_ = json.Unmarshal(row.Conditions, &conds)
	}
	switch row.TriggerKind {
	case "schedule":
		conds.EnableSchedule = true
	case "webhook":
		conds.EnableWebhook = true
	}
	return conds
}

func toAutopilotView(row db.Autopilot) AutopilotView {
	webhookPath := ""
	if row.WebhookToken != "" {
		webhookPath = "/api/webhooks/autopilots/" + row.WebhookToken
	}
	mode := row.ExecutionMode
	if mode == "" {
		mode = AutopilotExecutionModeCreateIssue
	}
	return AutopilotView{
		ID:                       row.ID,
		WorkspaceID:              row.WorkspaceID,
		Name:                     row.Name,
		Description:              row.Description,
		ExecutionMode:            mode,
		RunChatID:                pgconv.PtrUUID(row.RunChatID),
		TriggerKind:              row.TriggerKind,
		Enabled:                  row.Enabled,
		CronExpression:           row.CronExpression,
		Timezone:                 row.Timezone,
		WebhookToken:             row.WebhookToken,
		WebhookPath:              webhookPath,
		PayloadFilterPath:        row.PayloadFilterPath,
		PayloadFilterValue:       row.PayloadFilterValue,
		Conditions:               decodeAutopilotConditions(row),
		ProjectID:                pgconv.PtrUUID(row.ProjectID),
		AssigneeType:             row.AssigneeType,
		AssigneeID:               pgconv.PtrUUID(row.AssigneeID),
		IssueTitleTemplate:       row.IssueTitleTemplate,
		IssueDescriptionTemplate: row.IssueDescriptionTemplate,
		LastRunAt:                pgconv.PtrTimestamptz(row.LastRunAt),
		NextRunAt:                pgconv.PtrTimestamptz(row.NextRunAt),
		RunCount:                 row.RunCount,
		CreatedBy:                row.CreatedBy,
		CreatedAt:                row.CreatedAt,
		UpdatedAt:                row.UpdatedAt,
	}
}

func toAutopilotRunView(row db.AutopilotRun) AutopilotRunView {
	triggerSource := row.TriggerSource
	if triggerSource == "" {
		triggerSource = row.Source
	}
	return AutopilotRunView{
		ID:              row.ID,
		WorkspaceID:     row.WorkspaceID,
		AutopilotID:     row.AutopilotID,
		Source:          row.Source,
		TriggerSource:   triggerSource,
		Status:          row.Status,
		IssueID:         pgconv.PtrUUID(row.IssueID),
		IssueIdentifier: row.IssueIdentifier,
		ChatID:          pgconv.PtrUUID(row.ChatID),
		RunID:           pgconv.PtrUUID(row.RunID),
		SourceIssueID:   pgconv.PtrUUID(row.SourceIssueID),
		SourceCommentID: pgconv.PtrUUID(row.SourceCommentID),
		ErrorMessage:    row.ErrorMessage,
		CreatedAt:       row.CreatedAt,
	}
}

func newAutopilotWebhookToken() (string, error) {
	var buf [20]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate autopilot webhook token: %w", err)
	}
	return "bat_ap_" + hex.EncodeToString(buf[:]), nil
}

func (s *AutopilotService) validateAutopilotConfig(
	ctx context.Context, q *db.Queries,
	wsID uuid.UUID,
	name, desc, executionMode string,
	allowDefaultMode bool,
	triggerKind string,
	enabled bool,
	cronExpr, tz, filterPath, filterVal string,
	inConds AutopilotConditions,
	projectID pgtype.UUID,
	assigneeType string,
	assigneeID pgtype.UUID,
	titleTpl, descTpl string,
	existingToken string,
) (
	cleanName, cleanDesc, cleanMode, cleanTrigger, cleanCron, cleanTZ, cleanToken, cleanFilterPath, cleanFilterVal, cleanAssigneeType, cleanTitleTpl, cleanDescTpl string,
	condBytes []byte,
	nextRun pgtype.Timestamptz,
	err error,
) {
	cleanName, err = validateDisplayName(name)
	if err != nil {
		return
	}
	if utf8.RuneCountInString(desc) > 500 || strings.ContainsRune(desc, 0) {
		err = ErrValidation{Field: "description", Message: "description must be at most 500 characters without NUL"}
		return
	}
	cleanDesc = strings.TrimSpace(desc)
	cleanMode = strings.TrimSpace(executionMode)
	if cleanMode == "" && allowDefaultMode {
		cleanMode = AutopilotExecutionModeCreateIssue
	}
	switch cleanMode {
	case AutopilotExecutionModeCreateIssue, AutopilotExecutionModeRunOnly:
	default:
		err = ErrValidation{Field: "execution_mode", Message: "execution_mode must be create_issue or run_only"}
		return
	}
	cleanTrigger = strings.TrimSpace(triggerKind)
	switch cleanTrigger {
	case "schedule", "webhook", "issue_status", "comment_phrase", "multi":
	default:
		err = ErrValidation{Field: "trigger_kind", Message: "trigger_kind must be schedule, webhook, issue_status, comment_phrase or multi"}
		return
	}

	conds := inConds
	switch cleanTrigger {
	case "schedule":
		conds.EnableSchedule = true
	case "webhook":
		conds.EnableWebhook = true
	case "issue_status":
		if conds.StatusTrigger == nil {
			err = ErrValidation{Field: "conditions", Message: "status_trigger is required when trigger_kind is issue_status"}
			return
		}
		st := *conds.StatusTrigger
		st.Enabled = true
		conds.StatusTrigger = &st
	case "comment_phrase":
		if conds.CommentTrigger == nil {
			err = ErrValidation{Field: "conditions", Message: "comment_trigger is required when trigger_kind is comment_phrase"}
			return
		}
		ct := *conds.CommentTrigger
		ct.Enabled = true
		conds.CommentTrigger = &ct
	}

	scheduleActive := cleanTrigger == "schedule" || (cleanTrigger == "multi" && conds.EnableSchedule)
	webhookActive := cleanTrigger == "webhook" || (cleanTrigger == "multi" && conds.EnableWebhook)
	statusActive := (cleanTrigger == "issue_status" || cleanTrigger == "multi") && conds.StatusTrigger != nil && conds.StatusTrigger.Enabled
	commentActive := (cleanTrigger == "comment_phrase" || cleanTrigger == "multi") && conds.CommentTrigger != nil && conds.CommentTrigger.Enabled

	if cleanTrigger == "multi" && !scheduleActive && !webhookActive && !statusActive && !commentActive {
		err = ErrValidation{Field: "conditions", Message: "multi trigger_kind requires at least one enabled trigger condition"}
		return
	}

	cleanTZ = strings.TrimSpace(tz)
	if cleanTZ == "" {
		cleanTZ = "UTC"
	}
	loc, locErr := time.LoadLocation(cleanTZ)
	if locErr != nil {
		err = ErrValidation{Field: "timezone", Message: fmt.Sprintf("invalid IANA timezone %q; pass a valid IANA zone name such as \"UTC\", \"America/New_York\", or \"Asia/Shanghai\"", sanitizeErrorValue(cleanTZ))}
		return
	}
	cleanCron = strings.TrimSpace(cronExpr)
	cleanToken = existingToken
	if scheduleActive {
		sched, parseErr := ParseCron(cleanCron)
		if parseErr != nil {
			err = ErrValidation{Field: "cron_expression", Message: parseErr.Error()}
			return
		}
		if enabled {
			next, nextErr := sched.Next(s.now(), loc)
			if nextErr != nil {
				err = ErrValidation{Field: "cron_expression", Message: nextErr.Error()}
				return
			}
			nextRun = pgconv.Timestamptz(next.UTC())
		}
	}
	if webhookActive && cleanToken == "" {
		cleanToken, err = newAutopilotWebhookToken()
		if err != nil {
			return
		}
	}

	if conds.StatusTrigger != nil {
		st := *conds.StatusTrigger
		st.FromStatusKey = strings.TrimSpace(st.FromStatusKey)
		st.ToStatusKey = strings.TrimSpace(st.ToStatusKey)
		if st.Enabled {
			if st.ToStatusKey == "" || len(st.ToStatusKey) > 64 || strings.ContainsRune(st.ToStatusKey, 0) {
				err = ErrValidation{Field: "conditions", Message: "status_trigger.to_status_key is required"}
				return
			}
			if _, stErr := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: st.ToStatusKey}); stErr != nil {
				if errors.Is(stErr, pgx.ErrNoRows) {
					err = ErrValidation{Field: "conditions", Message: "status_trigger.to_status_key must be an active workspace status"}
					return
				}
				err = fmt.Errorf("validate autopilot to_status_key: %w", stErr)
				return
			}
			if st.FromStatusKey != "" {
				if _, stErr := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: st.FromStatusKey}); stErr != nil {
					if errors.Is(stErr, pgx.ErrNoRows) {
						err = ErrValidation{Field: "conditions", Message: "status_trigger.from_status_key must be an active workspace status"}
						return
					}
					err = fmt.Errorf("validate autopilot from_status_key: %w", stErr)
					return
				}
			}
		}
		conds.StatusTrigger = &st
	}

	if conds.CommentTrigger != nil {
		ct := *conds.CommentTrigger
		ct.Phrase = strings.TrimSpace(ct.Phrase)
		if ct.Enabled {
			rc := utf8.RuneCountInString(ct.Phrase)
			if rc < 3 || rc > 200 || strings.ContainsRune(ct.Phrase, 0) {
				err = ErrValidation{Field: "conditions", Message: "comment_trigger.phrase must be between 3 and 200 characters"}
				return
			}
		}
		conds.CommentTrigger = &ct
	}

	condBytes, err = json.Marshal(conds)
	if err != nil {
		err = fmt.Errorf("encode autopilot conditions: %w", err)
		return
	}

	cleanFilterPath = strings.TrimSpace(filterPath)
	cleanFilterVal = strings.TrimSpace(filterVal)
	if len(cleanFilterPath) > 256 || strings.ContainsRune(cleanFilterPath, 0) {
		err = ErrValidation{Field: "payload_filter_path", Message: "payload_filter_path must be at most 256 bytes without NUL"}
		return
	}
	if len(cleanFilterVal) > 512 || strings.ContainsRune(cleanFilterVal, 0) {
		err = ErrValidation{Field: "payload_filter_value", Message: "payload_filter_value must be at most 512 bytes without NUL"}
		return
	}
	if projectID.Valid {
		proj, pErr := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID.Bytes})
		if pErr != nil {
			if errors.Is(pErr, pgx.ErrNoRows) {
				err = ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
				return
			}
			err = fmt.Errorf("check autopilot project: %w", pErr)
			return
		}
		if vErr := ensureProjectVisible(ctx, q, proj, ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}); vErr != nil {
			err = vErr
			return
		}
	}
	cleanAssigneeType = strings.TrimSpace(assigneeType)
	if cleanAssigneeType == "" && assigneeID.Valid {
		err = ErrValidation{Field: "assignee_type", Message: "assignee_type is required when assignee_id is set"}
		return
	}
	if cleanMode == AutopilotExecutionModeRunOnly {
		if cleanAssigneeType == "" && !assigneeID.Valid {
			err = ErrValidation{Field: "assignee_id", Message: "run_only autopilots require an active workspace-visible agent"}
			return
		}
		if cleanAssigneeType != ActorAgent {
			err = ErrValidation{Field: "assignee_type", Message: "run_only autopilots must target an agent"}
			return
		}
		if !assigneeID.Valid {
			err = ErrValidation{Field: "assignee_id", Message: "run_only autopilots require an active workspace-visible agent"}
			return
		}
	}
	if cleanAssigneeType != "" {
		if !ValidAssigneeActorType(cleanAssigneeType) || !assigneeID.Valid {
			err = ErrValidation{Field: "assignee_type", Message: "assignee must specify member, agent or squad with an assignee_id"}
			return
		}
		switch cleanAssigneeType {
		case ActorMember:
			ok, mErr := isIssueMember(ctx, q, wsID, assigneeID.Bytes)
			if mErr != nil || !ok {
				err = ErrValidation{Field: "assignee_id", Message: "assignee must be a member of this workspace"}
				return
			}
		case ActorAgent:
			ag, aErr := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: assigneeID.Bytes})
			if aErr != nil || ag.ArchivedAt.Valid || ag.Visibility != AgentVisibilityWorkspace {
				err = ErrValidation{Field: "assignee_id", Message: "assignee must be an active workspace-visible agent"}
				return
			}
		case ActorSquad:
			sq, sErr := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: assigneeID.Bytes})
			if sErr != nil || sq.ArchivedAt.Valid {
				err = ErrValidation{Field: "assignee_id", Message: "assignee must be an active squad in this workspace"}
				return
			}
		}
	}
	cleanTitleTpl = strings.TrimSpace(titleTpl)
	if utf8.RuneCountInString(cleanTitleTpl) > 200 || strings.ContainsRune(cleanTitleTpl, 0) {
		err = ErrValidation{Field: "issue_title_template", Message: "issue_title_template must be at most 200 characters without NUL"}
		return
	}
	cleanDescTpl = strings.TrimSpace(descTpl)
	if utf8.RuneCountInString(cleanDescTpl) > 32000 || strings.ContainsRune(cleanDescTpl, 0) {
		err = ErrValidation{Field: "issue_description_template", Message: "issue_description_template must be at most 32000 characters without NUL"}
		return
	}
	return
}

func ensureAutopilotVisible(ctx context.Context, q *db.Queries, ap db.Autopilot) error {
	return ensureOptionalProjectIDVisible(ctx, q, ap.WorkspaceID, ap.ProjectID, ErrAutopilotNotFound)
}

func autopilotCreatorCanViewProject(ctx context.Context, q *db.Queries, proj db.Project, creatorID uuid.UUID) (bool, error) {
	if proj.Visibility != ProjectVisibilityPrivate {
		return true, nil
	}
	role, err := memberRole(ctx, q, proj.WorkspaceID, creatorID)
	if err != nil {
		return false, err
	}
	if role == "" {
		return false, nil
	}
	if role == RoleOwner {
		return true, nil
	}
	return isProjectVisibleToUser(ctx, q, proj, creatorID)
}

func (s *AutopilotService) List(ctx context.Context, wsID uuid.UUID) ([]AutopilotView, error) {
	rows, err := s.q.ListAutopilots(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list autopilots: %w", err)
	}
	out := make([]AutopilotView, 0, len(rows))
	for _, r := range rows {
		if err := ensureAutopilotVisible(ctx, s.q, r); err != nil {
			if errors.Is(err, ErrAutopilotNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, toAutopilotView(r))
	}
	return out, nil
}

func (s *AutopilotService) Get(ctx context.Context, wsID, id uuid.UUID) (AutopilotView, error) {
	row, err := s.q.GetAutopilot(ctx, db.GetAutopilotParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return AutopilotView{}, ErrAutopilotNotFound
	}
	if err != nil {
		return AutopilotView{}, fmt.Errorf("get autopilot: %w", err)
	}
	if err := ensureAutopilotVisible(ctx, s.q, row); err != nil {
		return AutopilotView{}, err
	}
	return toAutopilotView(row), nil
}

func (s *AutopilotService) Create(ctx context.Context, wsID, actorID uuid.UUID, in CreateAutopilotInput) (AutopilotView, error) {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	var inConds AutopilotConditions
	if in.Conditions != nil {
		inConds = *in.Conditions
	}
	projID := pgconv.UUIDPtr(in.ProjectID)
	assigneeID := pgconv.UUIDPtr(in.AssigneeID)
	var row db.Autopilot
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := lockActiveMember(ctx, q, wsID, actorID); err != nil {
			return err
		}
		name, desc, mode, triggerKind, cronExpr, tz, token, filterPath, filterVal, assigneeType, titleTpl, descTpl, condBytes, nextRun, err := s.validateAutopilotConfig(
			ctx, q, wsID, in.Name, in.Description, in.ExecutionMode, true, in.TriggerKind, enabled,
			in.CronExpression, in.Timezone, in.PayloadFilterPath, in.PayloadFilterValue,
			inConds, projID, in.AssigneeType, assigneeID, in.IssueTitleTemplate, in.IssueDescriptionTemplate, "",
		)
		if err != nil {
			return err
		}
		if err := ensureProjectAcceptsIssues(ctx, q, wsID, projID); err != nil {
			return err
		}
		row, err = q.CreateAutopilot(ctx, db.CreateAutopilotParams{
			WorkspaceID:              wsID,
			Name:                     name,
			Description:              desc,
			ExecutionMode:            mode,
			TriggerKind:              triggerKind,
			Enabled:                  enabled,
			CronExpression:           cronExpr,
			Timezone:                 tz,
			WebhookToken:             token,
			PayloadFilterPath:        filterPath,
			PayloadFilterValue:       filterVal,
			Conditions:               condBytes,
			ProjectID:                projID,
			AssigneeType:             assigneeType,
			AssigneeID:               assigneeID,
			IssueTitleTemplate:       titleTpl,
			IssueDescriptionTemplate: descTpl,
			NextRunAt:                nextRun,
			CreatedBy:                actorID,
			CreatedAt:                s.now(),
		})
		if err != nil {
			return fmt.Errorf("create autopilot: %w", err)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return AutopilotView{}, ErrNotMember
	}
	if err != nil {
		return AutopilotView{}, err
	}
	s.publishProjectEvent(wsID, Actor{Type: ActorMember, ID: actorID}, pgconv.PtrUUID(row.ProjectID), EventAutopilotChanged, row.ID)
	return toAutopilotView(row), nil
}

func (s *AutopilotService) Update(ctx context.Context, wsID, id uuid.UUID, in UpdateAutopilotInput) (AutopilotView, error) {
	var updated db.Autopilot
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.LockAutopilot(ctx, db.LockAutopilotParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAutopilotNotFound
		}
		if err != nil {
			return fmt.Errorf("get autopilot for update: %w", err)
		}
		if err := ensureAutopilotVisible(ctx, q, cur); err != nil {
			return err
		}
		name, desc, mode, triggerKind, enabled := cur.Name, cur.Description, cur.ExecutionMode, cur.TriggerKind, cur.Enabled
		if mode == "" {
			mode = AutopilotExecutionModeCreateIssue
		}
		cronExpr, tz := cur.CronExpression, cur.Timezone
		filterPath, filterVal := cur.PayloadFilterPath, cur.PayloadFilterValue
		conds := decodeAutopilotConditions(cur)
		projID, assigneeType, assigneeID := cur.ProjectID, cur.AssigneeType, cur.AssigneeID
		titleTpl, descTpl := cur.IssueTitleTemplate, cur.IssueDescriptionTemplate
		runChatID := cur.RunChatID

		if in.Name != nil {
			name = *in.Name
		}
		if in.Description != nil {
			desc = *in.Description
		}
		if in.ExecutionMode != nil {
			mode = *in.ExecutionMode
		}
		if in.TriggerKind != nil {
			triggerKind = *in.TriggerKind
		}
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		if in.CronExpression != nil {
			cronExpr = *in.CronExpression
		}
		if in.Timezone != nil {
			tz = *in.Timezone
		}
		if in.PayloadFilterPath != nil {
			filterPath = *in.PayloadFilterPath
		}
		if in.PayloadFilterValue != nil {
			filterVal = *in.PayloadFilterValue
		}
		if in.Conditions != nil {
			conds = *in.Conditions
		}
		if in.ProjectID != nil {
			projID = *in.ProjectID
		}
		if in.AssigneeType != nil {
			assigneeType = *in.AssigneeType
		}
		if in.AssigneeID != nil {
			assigneeID = *in.AssigneeID
		}
		if in.IssueTitleTemplate != nil {
			titleTpl = *in.IssueTitleTemplate
		}
		if in.IssueDescriptionTemplate != nil {
			descTpl = *in.IssueDescriptionTemplate
		}

		name, desc, mode, triggerKind, cronExpr, tz, token, filterPath, filterVal, assigneeType, titleTpl, descTpl, condBytes, nextRun, err := s.validateAutopilotConfig(
			ctx, q, wsID, name, desc, mode, false, triggerKind, enabled,
			cronExpr, tz, filterPath, filterVal,
			conds, projID, assigneeType, assigneeID, titleTpl, descTpl, cur.WebhookToken,
		)
		if err != nil {
			return err
		}
		// Resuming or retargeting automation into an archived project would only produce failed runs.
		if projID != cur.ProjectID || enabled && !cur.Enabled {
			if err := ensureProjectAcceptsIssues(ctx, q, wsID, projID); err != nil {
				return err
			}
		}
		// Changing the target agent invalidates the previously bound dedicated chat.
		if assigneeType != cur.AssigneeType || assigneeID != cur.AssigneeID {
			runChatID = pgtype.UUID{}
		}
		updated, err = q.UpdateAutopilot(ctx, db.UpdateAutopilotParams{
			Name:                     name,
			Description:              desc,
			ExecutionMode:            mode,
			RunChatID:                runChatID,
			TriggerKind:              triggerKind,
			Enabled:                  enabled,
			CronExpression:           cronExpr,
			Timezone:                 tz,
			WebhookToken:             token,
			PayloadFilterPath:        filterPath,
			PayloadFilterValue:       filterVal,
			Conditions:               condBytes,
			ProjectID:                projID,
			AssigneeType:             assigneeType,
			AssigneeID:               assigneeID,
			IssueTitleTemplate:       titleTpl,
			IssueDescriptionTemplate: descTpl,
			NextRunAt:                nextRun,
			UpdatedAt:                s.now(),
			WorkspaceID:              wsID,
			ID:                       id,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAutopilotNotFound
		}
		if err != nil {
			return fmt.Errorf("update autopilot: %w", err)
		}
		return nil
	})
	if err != nil {
		return AutopilotView{}, err
	}
	s.publishProjectScoped(ctx, wsID, pgconv.PtrUUID(updated.ProjectID), EventAutopilotChanged, updated.ID)
	return toAutopilotView(updated), nil
}

func (s *AutopilotService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	var deletedProjectID *uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.LockAutopilot(ctx, db.LockAutopilotParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAutopilotNotFound
		}
		if err != nil {
			return fmt.Errorf("lock autopilot for delete: %w", err)
		}
		if err := ensureAutopilotVisible(ctx, q, cur); err != nil {
			return err
		}
		deletedProjectID = pgconv.PtrUUID(cur.ProjectID)
		affected, err := q.DeleteAutopilot(ctx, db.DeleteAutopilotParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return fmt.Errorf("delete autopilot: %w", err)
		}
		if affected == 0 {
			return ErrAutopilotNotFound
		}
		return q.DeleteAutopilotRuns(ctx, db.DeleteAutopilotRunsParams{WorkspaceID: wsID, AutopilotID: id})
	})
	if err == nil {
		s.publishProjectScoped(ctx, wsID, deletedProjectID, EventAutopilotChanged, id)
	}
	return err
}

func (s *AutopilotService) ListRuns(ctx context.Context, wsID, autopilotID uuid.UUID, limit int32) ([]AutopilotRunView, error) {
	ap, err := s.q.GetAutopilot(ctx, db.GetAutopilotParams{WorkspaceID: wsID, ID: autopilotID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAutopilotNotFound
		}
		return nil, fmt.Errorf("get autopilot for runs: %w", err)
	}
	if err := ensureAutopilotVisible(ctx, s.q, ap); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.q.ListAutopilotRuns(ctx, db.ListAutopilotRunsParams{
		WorkspaceID: wsID,
		AutopilotID: autopilotID,
		PageSize:    limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list autopilot runs: %w", err)
	}
	var issueIDs []uuid.UUID
	for _, r := range rows {
		for _, id := range []pgtype.UUID{r.IssueID, r.SourceIssueID} {
			if id.Valid {
				issueIDs = append(issueIDs, id.Bytes)
			}
		}
	}
	visible, err := visibleIssueFilter(ctx, s.q, wsID, issueIDs)
	if err != nil {
		return nil, err
	}
	out := make([]AutopilotRunView, 0, len(rows))
	for _, r := range rows {
		if visible != nil && (r.IssueID.Valid && !visible[r.IssueID.Bytes] || r.SourceIssueID.Valid && !visible[r.SourceIssueID.Bytes]) {
			continue
		}
		out = append(out, toAutopilotRunView(r))
	}
	return out, nil
}

func (s *AutopilotService) TriggerManual(ctx context.Context, wsID, id uuid.UUID, payload map[string]any) (AutopilotRunView, error) {
	ap, err := s.q.GetAutopilot(ctx, db.GetAutopilotParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return AutopilotRunView{}, ErrAutopilotNotFound
	}
	if err != nil {
		return AutopilotRunView{}, fmt.Errorf("get autopilot for trigger: %w", err)
	}
	if err := ensureAutopilotVisible(ctx, s.q, ap); err != nil {
		return AutopilotRunView{}, err
	}
	return s.executeAutopilotWithProvenance(ctx, ap, "manual", payload, nil, nil)
}

func autopilotWebhookAllowed(ap db.Autopilot) bool {
	if !ap.Enabled {
		return false
	}
	if ap.TriggerKind == "webhook" {
		return true
	}
	if ap.TriggerKind == "multi" {
		return decodeAutopilotConditions(ap).EnableWebhook
	}
	return false
}

func (s *AutopilotService) TriggerWebhook(ctx context.Context, token string, payload map[string]any) (AutopilotRunView, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return AutopilotRunView{}, ErrAutopilotWebhookInvalid
	}
	ap, err := s.q.GetAutopilotByWebhookToken(ctx, token)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !autopilotWebhookAllowed(ap)) {
		return AutopilotRunView{}, ErrAutopilotWebhookInvalid
	}
	if err != nil {
		return AutopilotRunView{}, fmt.Errorf("lookup autopilot by webhook token: %w", err)
	}
	if ap.PayloadFilterPath != "" {
		val, found := extractPayloadPath(payload, ap.PayloadFilterPath)
		if !found || val != ap.PayloadFilterValue {
			runRow, recErr := s.q.CreateAutopilotRun(ctx, db.CreateAutopilotRunParams{
				WorkspaceID:   ap.WorkspaceID,
				AutopilotID:   ap.ID,
				Source:        "webhook",
				TriggerSource: "webhook",
				Status:        "skipped",
				CreatedAt:     s.now(),
			})
			if recErr != nil {
				return AutopilotRunView{}, fmt.Errorf("record skipped autopilot webhook run: %w", recErr)
			}
			s.publishProjectEvent(ap.WorkspaceID, Actor{Type: ActorMember, ID: ap.CreatedBy}, pgconv.PtrUUID(ap.ProjectID), EventAutopilotChanged, ap.ID)
			return toAutopilotRunView(runRow), nil
		}
	}
	return s.executeAutopilotWithProvenance(ctx, ap, "webhook", payload, nil, nil)
}

func shouldEvaluateAutopilotEvent(ctx context.Context, actor Actor) bool {
	if isAutopilotExecution(ctx) {
		return false
	}
	if _, fromRun := RunPrincipalFrom(ctx); fromRun {
		return false
	}
	// A guest's changes never set agents to work, automated or not.
	if actorIsGuest(ctx, actor) {
		return false
	}
	return actor.Type == ActorMember && actor.ID != uuid.Nil
}

// OnIssueStatusChanged evaluates enabled status-triggered autopilots when a human
// member transitions an issue's status, skipping any autopilot whose target
// assignee already had a run queued by workflow handoff.
func (s *AutopilotService) OnIssueStatusChanged(
	ctx context.Context,
	wsID uuid.UUID,
	actor Actor,
	fromStatus string,
	issue Issue,
	handoffActor *Actor,
	queuedRuns []db.Run,
) {
	if !shouldEvaluateAutopilotEvent(ctx, actor) || fromStatus == issue.StatusKey {
		return
	}
	list, err := s.q.ListEnabledEventAutopilots(ctx, wsID)
	if err != nil {
		s.logger.WarnContext(ctx, "list event autopilots for status change", "workspace_id", wsID, "error", err)
		return
	}
	payload := map[string]any{
		"from_status_key": fromStatus,
		"to_status_key":   issue.StatusKey,
		"issue": map[string]any{
			"id":         issue.ID.String(),
			"identifier": issue.Identifier,
			"title":      issue.Title,
			"status_key": issue.StatusKey,
		},
	}
	var issueProject *db.Project
	if issue.ProjectID.Valid {
		proj, pErr := s.q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: issue.ProjectID.Bytes})
		if pErr != nil && !errors.Is(pErr, pgx.ErrNoRows) {
			s.logger.WarnContext(ctx, "load issue project for status autopilot", "workspace_id", wsID, "project_id", issue.ProjectID.Bytes, "error", pErr)
			return
		}
		if pErr == nil {
			issueProject = &proj
		}
	}
	for _, ap := range list {
		conds := decodeAutopilotConditions(ap)
		if conds.StatusTrigger == nil || !conds.StatusTrigger.Enabled {
			continue
		}
		if ap.TriggerKind != "issue_status" && ap.TriggerKind != "multi" {
			continue
		}
		if ap.ProjectID.Valid && (!issue.ProjectID.Valid || issue.ProjectID.Bytes != ap.ProjectID.Bytes) {
			continue
		}
		if issueProject != nil && issueProject.Visibility == ProjectVisibilityPrivate {
			visible, vErr := autopilotCreatorCanViewProject(ctx, s.q, *issueProject, ap.CreatedBy)
			if vErr != nil || !visible {
				continue
			}
		}
		if conds.StatusTrigger.ToStatusKey != issue.StatusKey {
			continue
		}
		if conds.StatusTrigger.FromStatusKey != "" && conds.StatusTrigger.FromStatusKey != fromStatus {
			continue
		}
		if ap.AssigneeID.Valid && handoffAlreadyQueuedForAssignee(ap.AssigneeID.Bytes, handoffActor, queuedRuns) {
			continue
		}
		sourceIssueID := issue.ID
		if _, execErr := s.executeAutopilotWithProvenance(WithMemberActor(ctx, actor.ID), ap, "status_change", payload, &sourceIssueID, nil); execErr != nil {
			s.logger.WarnContext(ctx, "execute status_change autopilot", "autopilot_id", ap.ID, "error", execErr)
		}
	}
}

func handoffAlreadyQueuedForAssignee(targetAssigneeID uuid.UUID, handoffActor *Actor, queuedRuns []db.Run) bool {
	if handoffActor != nil && handoffActor.ID == targetAssigneeID {
		return true
	}
	for _, r := range queuedRuns {
		if r.AgentID == targetAssigneeID || (r.SquadID.Valid && r.SquadID.Bytes == targetAssigneeID) {
			return true
		}
	}
	return false
}

// OnCommentCreated evaluates enabled comment-phrase autopilots when a human
// member posts an issue comment matching the configured phrase.
func (s *AutopilotService) OnCommentCreated(
	ctx context.Context,
	wsID uuid.UUID,
	actor Actor,
	issuePrefix string,
	issue db.Issue,
	comment Comment,
) {
	if !shouldEvaluateAutopilotEvent(ctx, actor) || comment.DeletedAt.Valid || comment.IsNote {
		return
	}
	list, err := s.q.ListEnabledEventAutopilots(ctx, wsID)
	if err != nil {
		s.logger.WarnContext(ctx, "list event autopilots for comment", "workspace_id", wsID, "error", err)
		return
	}
	bodyLower := strings.ToLower(comment.Body)
	identifier := FormatIssueIdentifier(issuePrefix, issue.Number)
	payload := map[string]any{
		"issue": map[string]any{
			"id":         issue.ID.String(),
			"identifier": identifier,
			"title":      issue.Title,
			"status_key": issue.StatusKey,
		},
		"comment": map[string]any{
			"id":   comment.ID.String(),
			"body": comment.Body,
		},
	}
	var issueProject *db.Project
	if issue.ProjectID.Valid {
		proj, pErr := s.q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: issue.ProjectID.Bytes})
		if pErr != nil && !errors.Is(pErr, pgx.ErrNoRows) {
			s.logger.WarnContext(ctx, "load issue project for comment autopilot", "workspace_id", wsID, "project_id", issue.ProjectID.Bytes, "error", pErr)
			return
		}
		if pErr == nil {
			issueProject = &proj
		}
	}
	for _, ap := range list {
		conds := decodeAutopilotConditions(ap)
		if conds.CommentTrigger == nil || !conds.CommentTrigger.Enabled {
			continue
		}
		if ap.TriggerKind != "comment_phrase" && ap.TriggerKind != "multi" {
			continue
		}
		if ap.ProjectID.Valid && (!issue.ProjectID.Valid || issue.ProjectID.Bytes != ap.ProjectID.Bytes) {
			continue
		}
		if issueProject != nil && issueProject.Visibility == ProjectVisibilityPrivate {
			visible, vErr := autopilotCreatorCanViewProject(ctx, s.q, *issueProject, ap.CreatedBy)
			if vErr != nil || !visible {
				continue
			}
		}
		phrase := strings.ToLower(strings.TrimSpace(conds.CommentTrigger.Phrase))
		if phrase == "" || !strings.Contains(bodyLower, phrase) {
			continue
		}
		sourceIssueID := issue.ID
		sourceCommentID := comment.ID
		if _, execErr := s.executeAutopilotWithProvenance(WithMemberActor(ctx, actor.ID), ap, "comment_phrase", payload, &sourceIssueID, &sourceCommentID); execErr != nil {
			s.logger.WarnContext(ctx, "execute comment_phrase autopilot", "autopilot_id", ap.ID, "error", execErr)
		}
	}
}

func extractPayloadPath(payload map[string]any, dotPath string) (string, bool) {
	if payload == nil || dotPath == "" {
		return "", false
	}
	var current any = payload
	for part := range strings.SplitSeq(dotPath, ".") {
		switch node := current.(type) {
		case map[string]any:
			val, ok := node[part]
			if !ok {
				return "", false
			}
			current = val
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(node) {
				return "", false
			}
			current = node[idx]
		default:
			return "", false
		}
	}
	if current == nil {
		return "", false
	}
	switch v := current.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	default:
		if encoded, err := json.Marshal(v); err == nil {
			return string(encoded), true
		}
		return fmt.Sprint(v), true
	}
}

func renderAutopilotTemplate(tpl string, ap db.Autopilot, now time.Time, payload map[string]any) string {
	loc, err := time.LoadLocation(ap.Timezone)
	if err != nil || loc == nil {
		loc = time.UTC
	}
	localNow := now.In(loc)
	return templateTokenPattern.ReplaceAllStringFunc(tpl, func(match string) string {
		sub := templateTokenPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		key := sub[1]
		switch {
		case key == "date":
			return localNow.Format(time.DateOnly)
		case key == "datetime":
			return localNow.Format(time.RFC3339)
		case key == "autopilot.name":
			return ap.Name
		case strings.HasPrefix(key, "payload."):
			path := strings.TrimPrefix(key, "payload.")
			if val, ok := extractPayloadPath(payload, path); ok {
				return val
			}
			return ""
		default:
			if val, ok := extractPayloadPath(payload, key); ok {
				return val
			}
			return ""
		}
	})
}

type autopilotRunFailureError struct {
	message string
}

func (e autopilotRunFailureError) Error() string { return e.message }

func renderRunOnlyAutopilotPrompt(ap db.Autopilot, now time.Time, payload map[string]any) string {
	prompt := strings.TrimSpace(renderAutopilotTemplate(ap.IssueDescriptionTemplate, ap, now, payload))
	if prompt == "" {
		prompt = strings.TrimSpace(renderAutopilotTemplate(ap.Description, ap, now, payload))
	}
	if prompt == "" {
		prompt = strings.TrimSpace(ap.Name)
	}
	prompt = NeutralDocMentions(strings.ReplaceAll(prompt, "\x00", ""))
	if utf8.RuneCountInString(prompt) > CommentBodyMaxChars {
		prompt = string([]rune(prompt)[:CommentBodyMaxChars])
	}
	return prompt
}

func (s *AutopilotService) executeRunOnlyAutopilot(
	ctx context.Context,
	ap db.Autopilot,
	triggerSource string,
	payload map[string]any,
	sourceIssueID *uuid.UUID,
	sourceCommentID *uuid.UUID,
) (AutopilotRunView, error) {
	now := s.now()
	var (
		chat   db.Chat
		msg    db.ChatMessage
		run    db.Run
		runRow db.AutopilotRun
	)

	// Lock order: workspaces (1, FOR SHARE) -> autopilots (FOR UPDATE) -> chats (5b, when checking run_chat_id)
	// -> agents (11, FOR UPDATE) -> runs (INSERT) -> autopilot_runs (INSERT).
	txErr := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, ap.WorkspaceID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return autopilotRunFailureError{message: "workspace is no longer active"}
			}
			return fmt.Errorf("lock workspace for run-only autopilot: %w", err)
		}
		locked, err := q.LockAutopilot(ctx, db.LockAutopilotParams{WorkspaceID: ap.WorkspaceID, ID: ap.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAutopilotNotFound
		}
		if err != nil {
			return fmt.Errorf("lock autopilot: %w", err)
		}
		if locked.ExecutionMode != AutopilotExecutionModeRunOnly {
			return autopilotRunFailureError{message: "autopilot execution mode changed before firing"}
		}
		if locked.AssigneeType != ActorAgent || !locked.AssigneeID.Valid {
			return autopilotRunFailureError{message: "run_only autopilot requires an active workspace-visible agent"}
		}
		member, err := isIssueMember(ctx, q, locked.WorkspaceID, locked.CreatedBy)
		if err != nil {
			return fmt.Errorf("check autopilot creator membership: %w", err)
		}
		if !member {
			return autopilotRunFailureError{message: "autopilot creator is no longer a member of this workspace"}
		}
		if locked.ProjectID.Valid {
			proj, pErr := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: locked.WorkspaceID, ID: locked.ProjectID.Bytes})
			if errors.Is(pErr, pgx.ErrNoRows) {
				return autopilotRunFailureError{message: "autopilot project was deleted"}
			}
			if pErr != nil {
				return fmt.Errorf("load autopilot project: %w", pErr)
			}
			canView, vErr := autopilotCreatorCanViewProject(ctx, q, proj, locked.CreatedBy)
			if vErr != nil {
				return fmt.Errorf("check autopilot creator project access: %w", vErr)
			}
			if !canView {
				return autopilotRunFailureError{message: "autopilot creator no longer has access to the target project"}
			}
		}

		reuseChat := false
		if locked.RunChatID.Valid {
			existing, err := q.LockChatInternal(ctx, db.LockChatInternalParams{
				WorkspaceID: locked.WorkspaceID,
				ID:          locked.RunChatID.Bytes,
			})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("lock autopilot run chat: %w", err)
			}
			if err == nil && existing.OwnerUserID == locked.CreatedBy && existing.AgentID == locked.AssigneeID.Bytes && !existing.ArchivedAt.Valid && !existing.DocID.Valid {
				chat = existing
				reuseChat = true
			}
		}

		agent, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{
			WorkspaceID: locked.WorkspaceID,
			ID:          locked.AssigneeID.Bytes,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return autopilotRunFailureError{message: "autopilot agent was not found"}
		}
		if err != nil {
			return fmt.Errorf("lock autopilot agent: %w", err)
		}
		if agent.ArchivedAt.Valid {
			return autopilotRunFailureError{message: "autopilot agent is archived"}
		}
		if agent.Visibility != AgentVisibilityWorkspace {
			return autopilotRunFailureError{message: "autopilot agent must be workspace-visible"}
		}

		if !reuseChat {
			title, err := chatTitle(locked.Name)
			if err != nil {
				title = locked.Name
			}
			chat, err = q.CreateChat(ctx, db.CreateChatParams{
				WorkspaceID:            locked.WorkspaceID,
				OwnerUserID:            locked.CreatedBy,
				AgentID:                agent.ID,
				Title:                  title,
				Visibility:             ChatVisibilityPrivate,
				AutoMode:               false,
				CreatedAt:              now,
				IssueCreation:          false,
				IssueCreationProjectID: pgtype.UUID{},
				TitleIsAutomatic:       false,
			})
			if err != nil {
				return fmt.Errorf("create dedicated autopilot chat: %w", err)
			}
		}

		seq, err := q.NextChatTurnSeq(ctx, db.NextChatTurnSeqParams{
			WorkspaceID: chat.WorkspaceID,
			OwnerUserID: chat.OwnerUserID,
			ID:          chat.ID,
			UpdatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("advance autopilot chat turn seq: %w", err)
		}
		chat.NextTurnSeq, chat.UpdatedAt = seq, now

		prompt := renderRunOnlyAutopilotPrompt(locked, now, payload)
		msg, err = q.InsertChatMessage(ctx, db.InsertChatMessageParams{
			WorkspaceID: chat.WorkspaceID,
			ChatID:      chat.ID,
			TurnSeq:     seq,
			Role:        "user",
			AuthorType:  ActorAutopilot,
			AuthorID:    locked.ID,
			Body:        prompt,
			Status:      "committed",
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("insert autopilot chat message: %w", err)
		}

		run, err = enqueueChatMessageWithContext(ctx, q, chat, agent, msg, "autopilot", now, chatTriggerContext{
			UserMessageID:    msg.ID,
			TurnSeq:          msg.TurnSeq,
			ContextProjectID: pgconv.PtrUUID(locked.ProjectID),
			AutopilotID:      &locked.ID,
			AutopilotName:    locked.Name,
		}, Actor{Type: ActorMember, ID: locked.CreatedBy})
		if err != nil {
			return fmt.Errorf("enqueue autopilot chat run: %w", err)
		}
		msg.RunID = pgconv.UUID(run.ID)

		if err := q.RecordAutopilotRunChatExecution(ctx, db.RecordAutopilotRunChatExecutionParams{
			RunChatID:   pgconv.UUID(chat.ID),
			LastRunAt:   pgconv.Timestamptz(now),
			UpdatedAt:   now,
			WorkspaceID: locked.WorkspaceID,
			ID:          locked.ID,
		}); err != nil {
			return fmt.Errorf("record autopilot chat execution: %w", err)
		}

		runRow, err = q.InsertAutopilotRun(ctx, db.InsertAutopilotRunParams{
			WorkspaceID:     locked.WorkspaceID,
			AutopilotID:     locked.ID,
			Source:          triggerSource,
			TriggerSource:   triggerSource,
			Status:          "completed",
			ChatID:          pgconv.UUID(chat.ID),
			RunID:           pgconv.UUID(run.ID),
			SourceIssueID:   pgconv.UUIDPtr(sourceIssueID),
			SourceCommentID: pgconv.UUIDPtr(sourceCommentID),
			CreatedAt:       now,
		})
		if err != nil {
			return fmt.Errorf("record completed run-only autopilot run: %w", err)
		}
		return nil
	})
	if txErr != nil {
		var failErr autopilotRunFailureError
		if errors.As(txErr, &failErr) {
			failedRow, recErr := s.q.CreateAutopilotRun(ctx, db.CreateAutopilotRunParams{
				WorkspaceID:     ap.WorkspaceID,
				AutopilotID:     ap.ID,
				Source:          triggerSource,
				TriggerSource:   triggerSource,
				Status:          "failed",
				SourceIssueID:   pgconv.UUIDPtr(sourceIssueID),
				SourceCommentID: pgconv.UUIDPtr(sourceCommentID),
				ErrorMessage:    truncateInboxText(failErr.message, 500),
				CreatedAt:       now,
			})
			if recErr != nil {
				return AutopilotRunView{}, fmt.Errorf("record failed run-only autopilot run: %w", recErr)
			}
			s.publishProjectEvent(ap.WorkspaceID, Actor{Type: ActorMember, ID: ap.CreatedBy}, pgconv.PtrUUID(ap.ProjectID), EventAutopilotChanged, ap.ID)
			return toAutopilotRunView(failedRow), nil
		}
		return AutopilotRunView{}, txErr
	}

	audience := chatAudience(chat)
	autopilotActor := Actor{Type: ActorAutopilot, ID: ap.ID}
	s.publishScoped(ap.WorkspaceID, autopilotActor, audience, EventChatChanged, chat)
	s.publishScoped(ap.WorkspaceID, autopilotActor, audience, EventChatMessageChanged, msg)
	if s.Runs != nil {
		s.Runs.publishQueued(autopilotActor, run, audience)
	}
	s.publishProjectEvent(ap.WorkspaceID, Actor{Type: ActorMember, ID: ap.CreatedBy}, pgconv.PtrUUID(ap.ProjectID), EventAutopilotChanged, ap.ID)
	return toAutopilotRunView(runRow), nil
}

func (s *AutopilotService) executeAutopilotWithProvenance(
	ctx context.Context,
	ap db.Autopilot,
	triggerSource string,
	payload map[string]any,
	sourceIssueID *uuid.UUID,
	sourceCommentID *uuid.UUID,
) (AutopilotRunView, error) {
	var appMember uuid.UUID
	switch triggerSource {
	case "schedule":
		appMember = ap.CreatedBy
	case "manual", "status_change", "comment_phrase":
		if actor, err := ActorFromContext(ctx); err == nil && actor.Type == ActorMember {
			appMember = actor.ID
		}
	}
	ctx = context.WithValue(ctx, appTriggerMemberKey{}, appMember)
	if ap.ExecutionMode == AutopilotExecutionModeRunOnly {
		return s.executeRunOnlyAutopilot(ctx, ap, triggerSource, payload, sourceIssueID, sourceCommentID)
	}
	now := s.now()
	title := strings.TrimSpace(renderAutopilotTemplate(ap.IssueTitleTemplate, ap, now, payload))
	if title == "" {
		loc, err := time.LoadLocation(ap.Timezone)
		if err != nil || loc == nil {
			loc = time.UTC
		}
		title = fmt.Sprintf("%s (%s)", ap.Name, now.In(loc).Format(time.DateOnly))
	}
	if utf8.RuneCountInString(title) > 200 {
		title = string([]rune(title)[:200])
	}
	desc := renderAutopilotTemplate(ap.IssueDescriptionTemplate, ap, now, payload)

	in := IssueInput{
		Title:       &title,
		Description: &desc,
	}
	if ap.ProjectID.Valid {
		pid := ap.ProjectID
		in.ProjectID = &pid
	}
	if ap.AssigneeType != "" && ap.AssigneeID.Valid {
		in.SetAssignee = true
		in.Assignee = &Actor{Type: ap.AssigneeType, ID: ap.AssigneeID.Bytes}
	}

	creatorRole, roleErr := memberRole(ctx, s.q, ap.WorkspaceID, ap.CreatedBy)
	if roleErr != nil {
		return AutopilotRunView{}, fmt.Errorf("check autopilot creator membership: %w", roleErr)
	}
	var createErr error
	var created Issue
	if creatorRole == "" {
		createErr = errors.New("autopilot creator is no longer a member of this workspace")
	} else {
		actorCtx := withExplicitRunOrigin(
			withAutopilotExecution(WithViewer(WithMemberActor(ctx, ap.CreatedBy), ap.CreatedBy, creatorRole), ap.CreatedBy),
			pgconv.UUID(ap.CreatedBy),
		)
		creator := Actor{Type: ActorMember, ID: ap.CreatedBy}
		if triggerSource == "schedule" {
			creator = Actor{Type: "system", ID: ap.ID}
		}
		created, createErr = s.issues.Create(actorCtx, ap.WorkspaceID, creator, in)
	}
	if createErr != nil {
		errMsg := truncateInboxText(createErr.Error(), 500)
		runRow, recErr := s.q.CreateAutopilotRun(ctx, db.CreateAutopilotRunParams{
			WorkspaceID:     ap.WorkspaceID,
			AutopilotID:     ap.ID,
			Source:          triggerSource,
			TriggerSource:   triggerSource,
			Status:          "failed",
			SourceIssueID:   pgconv.UUIDPtr(sourceIssueID),
			SourceCommentID: pgconv.UUIDPtr(sourceCommentID),
			ErrorMessage:    errMsg,
			CreatedAt:       now,
		})
		if recErr != nil {
			return AutopilotRunView{}, fmt.Errorf("record failed autopilot run: %w", recErr)
		}
		s.publishProjectEvent(ap.WorkspaceID, Actor{Type: ActorMember, ID: ap.CreatedBy}, pgconv.PtrUUID(ap.ProjectID), EventAutopilotChanged, ap.ID)
		return toAutopilotRunView(runRow), nil
	}
	_ = s.q.RecordAutopilotExecution(ctx, db.RecordAutopilotExecutionParams{
		LastRunAt:   pgconv.Timestamptz(now),
		UpdatedAt:   now,
		WorkspaceID: ap.WorkspaceID,
		ID:          ap.ID,
	})
	runRow, err := s.q.CreateAutopilotRun(ctx, db.CreateAutopilotRunParams{
		WorkspaceID:     ap.WorkspaceID,
		AutopilotID:     ap.ID,
		Source:          triggerSource,
		TriggerSource:   triggerSource,
		Status:          "completed",
		IssueID:         pgconv.UUID(created.ID),
		IssueIdentifier: created.Identifier,
		SourceIssueID:   pgconv.UUIDPtr(sourceIssueID),
		SourceCommentID: pgconv.UUIDPtr(sourceCommentID),
		CreatedAt:       now,
	})
	if err != nil {
		return AutopilotRunView{}, fmt.Errorf("record completed autopilot run: %w", err)
	}
	s.publishProjectEvent(ap.WorkspaceID, Actor{Type: ActorMember, ID: ap.CreatedBy}, pgconv.PtrUUID(ap.ProjectID), EventAutopilotChanged, ap.ID)
	return toAutopilotRunView(runRow), nil
}

// RunDueOnce scans and executes due scheduled autopilots with CatchUpLatestOnly (5m lateness window).
func (s *AutopilotService) RunDueOnce(ctx context.Context) {
	now := s.now()
	dueList, err := s.q.ListDueAutopilots(ctx, pgconv.Timestamptz(now))
	if err != nil {
		if ctx.Err() == nil {
			s.logger.WarnContext(ctx, "list due autopilots", "error", err)
		}
		return
	}
	catchUpWindow := s.CatchUpWindow
	if catchUpWindow <= 0 {
		catchUpWindow = defaultAutopilotCatchUpWindow
	}
	for _, ap := range dueList {
		if ctx.Err() != nil {
			return
		}
		if ap.TriggerKind == "multi" && !decodeAutopilotConditions(ap).EnableSchedule {
			continue
		}
		loc, err := time.LoadLocation(ap.Timezone)
		if err != nil {
			loc = time.UTC
		}
		sched, err := ParseCron(ap.CronExpression)
		if err != nil {
			continue
		}
		nextAt, err := sched.Next(now, loc)
		if err != nil {
			continue
		}
		claimed, err := s.q.ClaimDueAutopilot(ctx, db.ClaimDueAutopilotParams{
			NextRunAt:         pgconv.Timestamptz(nextAt.UTC()),
			UpdatedAt:         now,
			ID:                ap.ID,
			ExpectedNextRunAt: ap.NextRunAt,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			s.logger.WarnContext(ctx, "claim due autopilot", "autopilot_id", ap.ID, "error", err)
			continue
		}
		dueAt := ap.NextRunAt.Time
		if now.Sub(dueAt) > catchUpWindow {
			if _, recErr := s.q.CreateAutopilotRun(ctx, db.CreateAutopilotRunParams{
				WorkspaceID:   claimed.WorkspaceID,
				AutopilotID:   claimed.ID,
				Source:        "schedule",
				TriggerSource: "schedule",
				Status:        "skipped",
				ErrorMessage:  "missed schedule lateness window; advanced to latest next run",
				CreatedAt:     now,
			}); recErr != nil {
				s.logger.WarnContext(ctx, "record skipped stale autopilot run", "autopilot_id", claimed.ID, "error", recErr)
			}
			s.publishProjectEvent(claimed.WorkspaceID, Actor{Type: ActorMember, ID: claimed.CreatedBy}, pgconv.PtrUUID(claimed.ProjectID), EventAutopilotChanged, claimed.ID)
			continue
		}
		if _, execErr := s.executeAutopilotWithProvenance(ctx, claimed, "schedule", nil, nil, nil); execErr != nil {
			s.logger.WarnContext(ctx, "execute scheduled autopilot", "autopilot_id", claimed.ID, "error", execErr)
		}
	}
}
