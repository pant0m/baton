package service

import (
	"fmt"
	"time"
	_ "time/tzdata"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	defaultWakeupMaxFires    = 20
	hardWakeupMaxFires       = 200
	maxWakeupIntervalMinutes = 7 * 24 * 60
)

func prepareWakeupOptions(p *db.CreateWakeupParams, in CreateIssueWakeupInput, defaultZone string) error {
	periodic := in.Condition != nil && in.Condition.Type == "periodic"
	p.Mode = in.Mode
	if p.Mode == "" {
		p.Mode = "once"
		if periodic {
			p.Mode = "repeat"
		}
	}
	if p.Mode != "once" && p.Mode != "repeat" || p.Mode == "repeat" && in.Condition == nil || periodic && p.Mode != "repeat" {
		return ErrValidation{Field: "mode", Message: "time wakeups fire once, periodic wakeups repeat, and event wakeups allow once or repeat"}
	}
	p.MaxFires = 1
	if p.Mode == "repeat" {
		p.MaxFires = defaultWakeupMaxFires
		if in.MaxFires != nil {
			if *in.MaxFires < 1 || *in.MaxFires > hardWakeupMaxFires {
				return ErrValidation{Field: "max_fires", Message: "max_fires must be between 1 and 200"}
			}
			p.MaxFires = int32(*in.MaxFires)
		}
	} else if in.MaxFires != nil && *in.MaxFires != 1 {
		return ErrValidation{Field: "max_fires", Message: "a one-time wakeup can fire only once"}
	}

	p.DeadlineAction = in.DeadlineAction
	if p.DeadlineAction == "" {
		p.DeadlineAction = "wake"
		if periodic {
			p.DeadlineAction = "end"
		}
	}
	if p.DeadlineAction != "wake" && p.DeadlineAction != "end" || p.DeadlineAction == "end" && in.Condition == nil || periodic && p.DeadlineAction != "end" {
		return ErrValidation{Field: "deadline_action", Message: "event wakeups allow wake or end; a periodic rule ends at its deadline"}
	}
	if in.Condition != nil && !p.FireAt.After(p.Now) {
		return ErrValidation{Field: "fire_at", Message: "the deadline must be in the future"}
	}
	if !periodic {
		return nil
	}
	if in.FireAt == nil || in.FireAt.IsZero() || in.DelayMinutes != nil {
		return ErrValidation{Field: "fire_at", Message: "a periodic wakeup requires an explicit end time"}
	}
	c := in.Condition
	if c.IntervalMinutes < 0 || c.IntervalMinutes > maxWakeupIntervalMinutes || (c.DailyTime != "") == (c.IntervalMinutes > 0) {
		return ErrValidation{Field: "condition.interval_minutes", Message: "provide a daily time or an interval of 1 to 10080 minutes"}
	}
	if c.TimeZone != "" && c.DailyTime == "" {
		return ErrValidation{Field: "condition.time_zone", Message: "time_zone requires daily_time"}
	}
	p.IntervalMinutes, p.DailyTime, p.TimeZone = int32(c.IntervalMinutes), c.DailyTime, c.TimeZone
	if p.DailyTime != "" && p.TimeZone == "" {
		if defaultZone != "" {
			p.TimeZone = defaultZone
		} else {
			p.TimeZone = "UTC"
		}
	}
	next, err := nextWakeupSlot(p.Now, time.Time{}, p.IntervalMinutes, p.DailyTime, p.TimeZone)
	if err != nil {
		return err
	}
	if !next.Before(p.FireAt) {
		return ErrValidation{Field: "fire_at", Message: "the end time must follow the first periodic check"}
	}
	p.NextFireAt = pgconv.Timestamptz(next)
	return nil
}

func nextWakeupSlot(now, slot time.Time, intervalMinutes int32, dailyTime, zone string) (time.Time, error) {
	if slot.After(now) {
		return slot, nil
	}
	if intervalMinutes > 0 {
		interval := time.Duration(intervalMinutes) * time.Minute
		if slot.IsZero() {
			slot = now
		}
		return slot.Add((now.Sub(slot)/interval + 1) * interval).UTC(), nil
	}
	clock, err := time.Parse("15:04", dailyTime)
	if err != nil || clock.Format("15:04") != dailyTime {
		return time.Time{}, ErrValidation{Field: "condition.daily_time", Message: "daily_time must be HH:mm"}
	}
	location, err := time.LoadLocation(zone)
	if err != nil || zone == "Local" {
		return time.Time{}, ErrValidation{Field: "condition.time_zone", Message: "provide an IANA time zone"}
	}
	local := now.In(location)
	next := time.Date(local.Year(), local.Month(), local.Day(), clock.Hour(), clock.Minute(), 0, 0, location)
	if !next.After(now) {
		tomorrow := local.AddDate(0, 0, 1)
		next = time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), clock.Hour(), clock.Minute(), 0, 0, location)
	}
	return next.UTC(), nil
}

func rescheduleWakeupSlot(row db.Wakeup, now, deadline time.Time) (time.Time, error) {
	next, err := nextWakeupSlot(now, row.NextFireAt.Time, row.IntervalMinutes, row.DailyTime, row.TimeZone)
	if err != nil {
		return time.Time{}, fmt.Errorf("compute periodic wakeup time: %w", err)
	}
	if !next.Before(deadline) {
		return time.Time{}, ErrValidation{Field: "fire_at", Message: "the end time must follow the next periodic check"}
	}
	return next, nil
}
