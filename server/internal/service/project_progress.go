package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

const (
	projectProgressWeeks           = 26
	projectProgressVelocityDays    = 28
	projectProgressMinHistoryDays  = 7
	projectProgressMaxForecastDays = 3 * 365
)

type ProjectProgressPoint struct {
	WeekStart string `json:"week_start"`
	Scope     int64  `json:"scope"`
	Completed int64  `json:"completed"`
}

type ProjectProgressTrend struct {
	Points                 []ProjectProgressPoint `json:"points"`
	ForecastCompletionDate *string                `json:"forecast_completion_date"`
	WeeklyCompletionRate   *float64               `json:"weekly_completion_rate"`
}

type progressStatusTransition struct {
	at   time.Time
	from string
}

type progressIssueHistory struct {
	currentStatus string
	createdAt     time.Time
	// transitions holds status_changed activities sorted ascending by timestamp.
	transitions []progressStatusTransition
}

func (h progressIssueHistory) statusAt(t time.Time) string {
	idx := sort.Search(len(h.transitions), func(i int) bool {
		return !h.transitions[i].at.Before(t)
	})
	for i := idx; i < len(h.transitions); i++ {
		if h.transitions[i].from != "" {
			return h.transitions[i].from
		}
	}
	return h.currentStatus
}

func utcStartOfDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func utcWeekMonday(t time.Time) time.Time {
	day := utcStartOfDay(t)
	offset := (int(day.Weekday()) + 6) % 7
	return day.AddDate(0, 0, -offset)
}

func computeProjectProgressTrend(
	projectCreatedAt time.Time,
	issues []progressIssueHistory,
	categoryOf func(string) string,
	now time.Time,
) ProjectProgressTrend {
	nowUTC := now.UTC()
	currentMonday := utcWeekMonday(nowUTC)
	points := make([]ProjectProgressPoint, projectProgressWeeks)

	for i := range projectProgressWeeks {
		weekStart := currentMonday.AddDate(0, 0, -7*(projectProgressWeeks-1-i))
		point := ProjectProgressPoint{WeekStart: weekStart.Format(time.DateOnly)}
		if i == projectProgressWeeks-1 {
			for _, issue := range issues {
				switch categoryOf(issue.currentStatus) {
				case "closed":
					continue
				case "done":
					point.Completed++
				}
				point.Scope++
			}
		} else {
			sampleAt := weekStart.AddDate(0, 0, 7)
			for _, issue := range issues {
				if !issue.createdAt.Before(sampleAt) {
					continue
				}
				switch categoryOf(issue.statusAt(sampleAt)) {
				case "closed":
					continue
				case "done":
					point.Completed++
				}
				point.Scope++
			}
		}
		points[i] = point
	}

	forecastDate, weeklyRate := computeProjectForecast(projectCreatedAt, issues, points[projectProgressWeeks-1], categoryOf, nowUTC)
	return ProjectProgressTrend{
		Points:                 points,
		ForecastCompletionDate: forecastDate,
		WeeklyCompletionRate:   weeklyRate,
	}
}

func computeProjectForecast(
	projectCreatedAt time.Time,
	issues []progressIssueHistory,
	current ProjectProgressPoint,
	categoryOf func(string) string,
	now time.Time,
) (*string, *float64) {
	remaining := current.Scope - current.Completed
	if remaining <= 0 || len(issues) == 0 {
		return nil, nil
	}
	earliest := projectCreatedAt.UTC()
	for _, issue := range issues {
		if issue.createdAt.UTC().Before(earliest) {
			earliest = issue.createdAt.UTC()
		}
	}
	today := utcStartOfDay(now)
	baseDay := utcStartOfDay(earliest)
	windowStart := today.AddDate(0, 0, -projectProgressVelocityDays)
	if baseDay.Before(windowStart) {
		baseDay = windowStart
	}
	elapsedDays := today.Sub(baseDay).Hours() / 24
	if elapsedDays < projectProgressMinHistoryDays {
		return nil, nil
	}

	var completedAtBase int64
	for _, issue := range issues {
		if !issue.createdAt.Before(baseDay) {
			continue
		}
		if categoryOf(issue.statusAt(baseDay)) == "done" {
			completedAtBase++
		}
	}
	delta := current.Completed - completedAtBase
	if delta <= 0 {
		return nil, nil
	}
	weeklyRate := float64(delta) / (elapsedDays / 7.0)
	if weeklyRate <= 0 {
		return nil, nil
	}
	daysAhead := int(math.Ceil(float64(remaining) / weeklyRate * 7.0))
	if daysAhead > projectProgressMaxForecastDays {
		return nil, nil
	}
	completionDate := today.AddDate(0, 0, daysAhead).Format(time.DateOnly)
	roundedRate := math.Round(weeklyRate*100) / 100
	return &completionDate, &roundedRate
}

func (s *ProjectService) Progress(ctx context.Context, wsID, projectID uuid.UUID) (ProjectProgressTrend, error) {
	var out ProjectProgressTrend
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		proj, err := visibleProject(ctx, q, wsID, projectID)
		if err != nil {
			return err
		}
		issueRows, err := q.ListProjectProgressIssues(ctx, db.ListProjectProgressIssuesParams{
			WorkspaceID: wsID,
			ProjectID:   proj.ID,
		})
		if err != nil {
			return fmt.Errorf("list project progress issues: %w", err)
		}
		statusRows, err := q.ListIssueStatuses(ctx, wsID)
		if err != nil {
			return fmt.Errorf("list issue statuses for progress: %w", err)
		}
		categories := make(map[string]string, len(statusRows))
		for _, st := range statusRows {
			categories[st.Key] = st.Category
		}
		categoryOf := func(key string) string {
			if cat, ok := categories[key]; ok {
				return cat
			}
			switch key {
			case "done":
				return "done"
			case "cancelled":
				return "closed"
			default:
				return "unstarted"
			}
		}

		now := s.now().UTC()
		earliestWeek := utcWeekMonday(now).AddDate(0, 0, -7*(projectProgressWeeks-1))

		issues := make([]progressIssueHistory, len(issueRows))
		ids := make([]uuid.UUID, len(issueRows))
		index := make(map[uuid.UUID]int, len(issueRows))
		for i, row := range issueRows {
			issues[i] = progressIssueHistory{
				currentStatus: row.StatusKey,
				createdAt:     row.CreatedAt.UTC(),
			}
			ids[i] = row.ID
			index[row.ID] = i
		}

		if len(ids) > 0 {
			changes, err := q.ListProjectIssueStatusChangesSince(ctx, db.ListProjectIssueStatusChangesSinceParams{
				WorkspaceID: wsID,
				IssueIds:    ids,
				Since:       earliestWeek,
			})
			if err != nil {
				return fmt.Errorf("list project issue status changes: %w", err)
			}
			for _, change := range changes {
				idx, ok := index[change.IssueID]
				if !ok {
					continue
				}
				var details struct {
					From string `json:"from"`
				}
				_ = json.Unmarshal(change.Details, &details)
				issues[idx].transitions = append(issues[idx].transitions, progressStatusTransition{
					at:   change.CreatedAt.UTC(),
					from: details.From,
				})
			}
		}

		out = computeProjectProgressTrend(proj.CreatedAt, issues, categoryOf, now)
		return nil
	})
	return out, err
}
