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

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	defaultAutopilotTickInterval  = 30 * time.Second
	defaultAutopilotCatchUpWindow = 5 * time.Minute
)

var (
	ErrAutopilotNotFound       = errors.New("autopilot not found")
	ErrAutopilotWebhookInvalid = errors.New("invalid or disabled autopilot webhook token")
	templateTokenPattern       = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`)
)

type CronSchedule struct {
	minutes    [60]bool
	hours      [24]bool
	dom        [32]bool
	months     [13]bool
	dow        [7]bool
	domWild    bool
	dowWild    bool
}

func parseCronField(field string, minVal, maxVal int, isDOW bool) ([]bool, bool, error) {
	size := maxVal + 1
	if isDOW {
		size = 7
	}
	bits := make([]bool, size)
	field = strings.TrimSpace(field)
	if field == "" {
		return nil, false, errors.New("empty cron field")
	}
	if field == "*" {
		for i := minVal; i <= maxVal; i++ {
			if isDOW && i == 7 {
				bits[0] = true
			} else {
				bits[i] = true
			}
		}
		return bits, true, nil
	}
	parts := strings.Split(field, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false, fmt.Errorf("empty cron list item in %q", field)
		}
		rangePart, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n < 1 {
				return nil, false, fmt.Errorf("invalid cron step %q", stepStr)
			}
			step = n
		}
		var start, end int
		if rangePart == "*" {
			start, end = minVal, maxVal
			if isDOW {
				end = 6
			}
		} else if aStr, bStr, hasDash := strings.Cut(rangePart, "-"); hasDash {
			a, err1 := strconv.Atoi(aStr)
			b, err2 := strconv.Atoi(bStr)
			if err1 != nil || err2 != nil {
				return nil, false, fmt.Errorf("invalid cron range %q", rangePart)
			}
			if a < minVal || a > maxVal || b < minVal || b > maxVal || a > b {
				return nil, false, fmt.Errorf("cron range %q out of bounds [%d,%d]", rangePart, minVal, maxVal)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(rangePart)
			if err != nil || v < minVal || v > maxVal {
				return nil, false, fmt.Errorf("cron value %q out of bounds [%d,%d]", rangePart, minVal, maxVal)
			}
			start = v
			if hasStep {
				end = maxVal
				if isDOW && end == 7 {
					end = 6
				}
			} else {
				end = v
			}
		}
		for v := start; v <= end; v += step {
			if isDOW && v == 7 {
				bits[0] = true
			} else {
				bits[v] = true
			}
		}
	}
	return bits, false, nil
}

// ParseCron parses a standard 5-field cron expression: min hour dom month dow.
func ParseCron(expr string) (*CronSchedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, errors.New("cron expression must have exactly 5 fields (minute hour day-of-month month day-of-week)")
	}
	mins, _, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return nil, fmt.Errorf("minute: %w", err)
	}
	hours, _, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return nil, fmt.Errorf("hour: %w", err)
	}
	doms, domWild, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return nil, fmt.Errorf("day-of-month: %w", err)
	}
	months, _, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return nil, fmt.Errorf("month: %w", err)
	}
	dows, dowWild, err := parseCronField(fields[4], 0, 7, true)
	if err != nil {
		return nil, fmt.Errorf("day-of-week: %w", err)
	}
	sched := &CronSchedule{domWild: domWild, dowWild: dowWild}
	copy(sched.minutes[:], mins)
	copy(sched.hours[:], hours)
	copy(sched.dom[:], doms)
	copy(sched.months[:], months)
	copy(sched.dow[:], dows)
	return sched, nil
}

func (c *CronSchedule) dayMatches(t time.Time) bool {
	domMatch := c.dom[t.Day()]
	dowMatch := c.dow[int(t.Weekday())]
	if !c.domWild && !c.dowWild {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// Next returns the next execution time strictly after `after` in `loc`.
func (c *CronSchedule) Next(after time.Time, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	t := after.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(4, 0, 0)
	for t.Before(limit) {
		if !c.months[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !c.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if !c.hours[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if !c.minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t, nil
	}
	return time.Time{}, errors.New("no matching cron occurrence within 4 years")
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

type AutopilotView struct {
	ID                       uuid.UUID  `json:"id"`
	WorkspaceID              uuid.UUID  `json:"workspace_id"`
	Name                     string     `json:"name"`
	Description              string     `json:"description"`
	TriggerKind              string     `json:"trigger_kind"`
	Enabled                  bool       `json:"enabled"`
	CronExpression           string     `json:"cron_expression"`
	Timezone                 string     `json:"timezone"`
	WebhookToken             string     `json:"webhook_token,omitempty"`
	WebhookPath              string     `json:"webhook_path,omitempty"`
	PayloadFilterPath        string     `json:"payload_filter_path"`
	PayloadFilterValue       string     `json:"payload_filter_value"`
	ProjectID                *uuid.UUID `json:"project_id"`
	AssigneeType             string     `json:"assignee_type"`
	AssigneeID               *uuid.UUID `json:"assignee_id"`
	IssueTitleTemplate       string     `json:"issue_title_template"`
	IssueDescriptionTemplate string     `json:"issue_description_template"`
	LastRunAt                *time.Time `json:"last_run_at"`
	NextRunAt                *time.Time `json:"next_run_at"`
	RunCount                 int32      `json:"run_count"`
	CreatedBy                uuid.UUID  `json:"created_by"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

type AutopilotRunView struct {
	ID              uuid.UUID  `json:"id"`
	WorkspaceID     uuid.UUID  `json:"workspace_id"`
	AutopilotID     uuid.UUID  `json:"autopilot_id"`
	Source          string     `json:"source"`
	Status          string     `json:"status"`
	IssueID         *uuid.UUID `json:"issue_id"`
	IssueIdentifier string     `json:"issue_identifier"`
	ErrorMessage    string     `json:"error_message"`
	CreatedAt       time.Time  `json:"created_at"`
}

type CreateAutopilotInput struct {
	Name                     string
	Description              string
	TriggerKind              string
	Enabled                  *bool
	CronExpression           string
	Timezone                 string
	PayloadFilterPath        string
	PayloadFilterValue       string
	ProjectID                *uuid.UUID
	AssigneeType             string
	AssigneeID               *uuid.UUID
	IssueTitleTemplate       string
	IssueDescriptionTemplate string
}

type UpdateAutopilotInput struct {
	Name                     *string
	Description              *string
	TriggerKind              *string
	Enabled                  *bool
	CronExpression           *string
	Timezone                 *string
	PayloadFilterPath        *string
	PayloadFilterValue       *string
	ProjectID                *pgtype.UUID
	AssigneeType             *string
	AssigneeID               *pgtype.UUID
	IssueTitleTemplate       *string
	IssueDescriptionTemplate *string
}

type AutopilotService struct {
	pool          *pgxpool.Pool
	q             *db.Queries
	issues        *IssueService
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
	return &AutopilotService{
		pool:          pool,
		q:             q,
		issues:        issues,
		now:           now,
		logger:        logger,
		TickInterval:  defaultAutopilotTickInterval,
		CatchUpWindow: defaultAutopilotCatchUpWindow,
	}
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

func toAutopilotView(row db.Autopilot) AutopilotView {
	webhookPath := ""
	if row.WebhookToken != "" {
		webhookPath = "/api/webhooks/autopilots/" + row.WebhookToken
	}
	return AutopilotView{
		ID:                       row.ID,
		WorkspaceID:              row.WorkspaceID,
		Name:                     row.Name,
		Description:              row.Description,
		TriggerKind:              row.TriggerKind,
		Enabled:                  row.Enabled,
		CronExpression:           row.CronExpression,
		Timezone:                 row.Timezone,
		WebhookToken:             row.WebhookToken,
		WebhookPath:              webhookPath,
		PayloadFilterPath:        row.PayloadFilterPath,
		PayloadFilterValue:       row.PayloadFilterValue,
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
	return AutopilotRunView{
		ID:              row.ID,
		WorkspaceID:     row.WorkspaceID,
		AutopilotID:     row.AutopilotID,
		Source:          row.Source,
		Status:          row.Status,
		IssueID:         pgconv.PtrUUID(row.IssueID),
		IssueIdentifier: row.IssueIdentifier,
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
	ctx context.Context,
	wsID uuid.UUID,
	name, desc, triggerKind string,
	enabled bool,
	cronExpr, tz, filterPath, filterVal string,
	projectID pgtype.UUID,
	assigneeType string,
	assigneeID pgtype.UUID,
	titleTpl, descTpl string,
	existingToken string,
) (
	cleanName, cleanDesc, cleanTrigger, cleanCron, cleanTZ, cleanToken, cleanFilterPath, cleanFilterVal, cleanAssigneeType, cleanTitleTpl, cleanDescTpl string,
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
	cleanTrigger = strings.TrimSpace(triggerKind)
	if cleanTrigger != "schedule" && cleanTrigger != "webhook" {
		err = ErrValidation{Field: "trigger_kind", Message: "trigger_kind must be schedule or webhook"}
		return
	}
	cleanTZ = strings.TrimSpace(tz)
	if cleanTZ == "" {
		cleanTZ = "UTC"
	}
	loc, locErr := time.LoadLocation(cleanTZ)
	if locErr != nil {
		err = ErrValidation{Field: "timezone", Message: "invalid IANA timezone"}
		return
	}
	cleanCron = strings.TrimSpace(cronExpr)
	cleanToken = existingToken
	if cleanTrigger == "schedule" {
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
	} else {
		if cleanToken == "" {
			cleanToken, err = newAutopilotWebhookToken()
			if err != nil {
				return
			}
		}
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
		if _, pErr := s.q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID.Bytes}); pErr != nil {
			if errors.Is(pErr, pgx.ErrNoRows) {
				err = ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
				return
			}
			err = fmt.Errorf("check autopilot project: %w", pErr)
			return
		}
	}
	cleanAssigneeType = strings.TrimSpace(assigneeType)
	if cleanAssigneeType == "" && assigneeID.Valid {
		err = ErrValidation{Field: "assignee_type", Message: "assignee_type is required when assignee_id is set"}
		return
	}
	if cleanAssigneeType != "" {
		if !ValidAssigneeActorType(cleanAssigneeType) || !assigneeID.Valid {
			err = ErrValidation{Field: "assignee_type", Message: "assignee must specify member, agent or squad with an assignee_id"}
			return
		}
		switch cleanAssigneeType {
		case ActorMember:
			ok, mErr := isIssueMember(ctx, s.q, wsID, assigneeID.Bytes)
			if mErr != nil || !ok {
				err = ErrValidation{Field: "assignee_id", Message: "assignee must be a member of this workspace"}
				return
			}
		case ActorAgent:
			ag, aErr := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: assigneeID.Bytes})
			if aErr != nil || ag.ArchivedAt.Valid {
				err = ErrValidation{Field: "assignee_id", Message: "assignee must be an active agent in this workspace"}
				return
			}
		case ActorSquad:
			sq, sErr := s.q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: assigneeID.Bytes})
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

func (s *AutopilotService) List(ctx context.Context, wsID uuid.UUID) ([]AutopilotView, error) {
	rows, err := s.q.ListAutopilots(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list autopilots: %w", err)
	}
	out := make([]AutopilotView, 0, len(rows))
	for _, r := range rows {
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
	return toAutopilotView(row), nil
}

func (s *AutopilotService) Create(ctx context.Context, wsID, actorID uuid.UUID, in CreateAutopilotInput) (AutopilotView, error) {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	projID := pgconv.UUIDPtr(in.ProjectID)
	assigneeID := pgconv.UUIDPtr(in.AssigneeID)
	name, desc, triggerKind, cronExpr, tz, token, filterPath, filterVal, assigneeType, titleTpl, descTpl, nextRun, err := s.validateAutopilotConfig(
		ctx, wsID, in.Name, in.Description, in.TriggerKind, enabled,
		in.CronExpression, in.Timezone, in.PayloadFilterPath, in.PayloadFilterValue,
		projID, in.AssigneeType, assigneeID, in.IssueTitleTemplate, in.IssueDescriptionTemplate, "",
	)
	if err != nil {
		return AutopilotView{}, err
	}
	row, err := s.q.CreateAutopilot(ctx, db.CreateAutopilotParams{
		WorkspaceID:              wsID,
		Name:                     name,
		Description:              desc,
		TriggerKind:              triggerKind,
		Enabled:                  enabled,
		CronExpression:           cronExpr,
		Timezone:                 tz,
		WebhookToken:             token,
		PayloadFilterPath:        filterPath,
		PayloadFilterValue:       filterVal,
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
		return AutopilotView{}, fmt.Errorf("create autopilot: %w", err)
	}
	return toAutopilotView(row), nil
}

func (s *AutopilotService) Update(ctx context.Context, wsID, id uuid.UUID, in UpdateAutopilotInput) (AutopilotView, error) {
	cur, err := s.q.GetAutopilot(ctx, db.GetAutopilotParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return AutopilotView{}, ErrAutopilotNotFound
	}
	if err != nil {
		return AutopilotView{}, fmt.Errorf("get autopilot for update: %w", err)
	}
	name, desc, triggerKind, enabled := cur.Name, cur.Description, cur.TriggerKind, cur.Enabled
	cronExpr, tz := cur.CronExpression, cur.Timezone
	filterPath, filterVal := cur.PayloadFilterPath, cur.PayloadFilterValue
	projID, assigneeType, assigneeID := cur.ProjectID, cur.AssigneeType, cur.AssigneeID
	titleTpl, descTpl := cur.IssueTitleTemplate, cur.IssueDescriptionTemplate

	if in.Name != nil {
		name = *in.Name
	}
	if in.Description != nil {
		desc = *in.Description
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

	name, desc, triggerKind, cronExpr, tz, token, filterPath, filterVal, assigneeType, titleTpl, descTpl, nextRun, err := s.validateAutopilotConfig(
		ctx, wsID, name, desc, triggerKind, enabled,
		cronExpr, tz, filterPath, filterVal,
		projID, assigneeType, assigneeID, titleTpl, descTpl, cur.WebhookToken,
	)
	if err != nil {
		return AutopilotView{}, err
	}
	updated, err := s.q.UpdateAutopilot(ctx, db.UpdateAutopilotParams{
		Name:                     name,
		Description:              desc,
		TriggerKind:              triggerKind,
		Enabled:                  enabled,
		CronExpression:           cronExpr,
		Timezone:                 tz,
		WebhookToken:             token,
		PayloadFilterPath:        filterPath,
		PayloadFilterValue:       filterVal,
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
		return AutopilotView{}, ErrAutopilotNotFound
	}
	if err != nil {
		return AutopilotView{}, fmt.Errorf("update autopilot: %w", err)
	}
	return toAutopilotView(updated), nil
}

func (s *AutopilotService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		affected, err := q.DeleteAutopilot(ctx, db.DeleteAutopilotParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return fmt.Errorf("delete autopilot: %w", err)
		}
		if affected == 0 {
			return ErrAutopilotNotFound
		}
		return q.DeleteAutopilotRuns(ctx, db.DeleteAutopilotRunsParams{WorkspaceID: wsID, AutopilotID: id})
	})
}

func (s *AutopilotService) ListRuns(ctx context.Context, wsID, autopilotID uuid.UUID, limit int32) ([]AutopilotRunView, error) {
	if _, err := s.q.GetAutopilot(ctx, db.GetAutopilotParams{WorkspaceID: wsID, ID: autopilotID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAutopilotNotFound
		}
		return nil, fmt.Errorf("get autopilot for runs: %w", err)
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
	out := make([]AutopilotRunView, 0, len(rows))
	for _, r := range rows {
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
	return s.executeAutopilot(ctx, ap, "manual", payload)
}

func (s *AutopilotService) TriggerWebhook(ctx context.Context, token string, payload map[string]any) (AutopilotRunView, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return AutopilotRunView{}, ErrAutopilotWebhookInvalid
	}
	ap, err := s.q.GetAutopilotByWebhookToken(ctx, token)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!ap.Enabled || ap.TriggerKind != "webhook")) {
		return AutopilotRunView{}, ErrAutopilotWebhookInvalid
	}
	if err != nil {
		return AutopilotRunView{}, fmt.Errorf("lookup autopilot by webhook token: %w", err)
	}
	if ap.PayloadFilterPath != "" {
		val, found := extractPayloadPath(payload, ap.PayloadFilterPath)
		if !found || val != ap.PayloadFilterValue {
			runRow, recErr := s.q.CreateAutopilotRun(ctx, db.CreateAutopilotRunParams{
				WorkspaceID: ap.WorkspaceID,
				AutopilotID: ap.ID,
				Source:      "webhook",
				Status:      "skipped",
				CreatedAt:   s.now(),
			})
			if recErr != nil {
				return AutopilotRunView{}, fmt.Errorf("record skipped autopilot webhook run: %w", recErr)
			}
			return toAutopilotRunView(runRow), nil
		}
	}
	return s.executeAutopilot(ctx, ap, "webhook", payload)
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
			return ""
		}
	})
}

func (s *AutopilotService) executeAutopilot(ctx context.Context, ap db.Autopilot, source string, payload map[string]any) (AutopilotRunView, error) {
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

	actorCtx := WithMemberActor(ctx, ap.CreatedBy)
	created, createErr := s.issues.Create(actorCtx, ap.WorkspaceID, Actor{Type: ActorMember, ID: ap.CreatedBy}, in)
	if createErr != nil {
		errMsg := truncateInboxText(createErr.Error(), 500)
		runRow, recErr := s.q.CreateAutopilotRun(ctx, db.CreateAutopilotRunParams{
			WorkspaceID:  ap.WorkspaceID,
			AutopilotID:  ap.ID,
			Source:       source,
			Status:       "failed",
			ErrorMessage: errMsg,
			CreatedAt:    now,
		})
		if recErr != nil {
			return AutopilotRunView{}, fmt.Errorf("record failed autopilot run: %w", recErr)
		}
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
		Source:          source,
		Status:          "completed",
		IssueID:         pgconv.UUID(created.ID),
		IssueIdentifier: created.Identifier,
		CreatedAt:       now,
	})
	if err != nil {
		return AutopilotRunView{}, fmt.Errorf("record completed autopilot run: %w", err)
	}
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
				WorkspaceID:  claimed.WorkspaceID,
				AutopilotID:  claimed.ID,
				Source:       "schedule",
				Status:       "skipped",
				ErrorMessage: "missed schedule lateness window; advanced to latest next run",
				CreatedAt:    now,
			}); recErr != nil {
				s.logger.WarnContext(ctx, "record skipped stale autopilot run", "autopilot_id", claimed.ID, "error", recErr)
			}
			continue
		}
		if _, execErr := s.executeAutopilot(ctx, claimed, "schedule", nil); execErr != nil {
			s.logger.WarnContext(ctx, "execute scheduled autopilot", "autopilot_id", claimed.ID, "error", execErr)
		}
	}
}
