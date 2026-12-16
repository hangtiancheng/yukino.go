package cron

import (
	"fmt"
	"strings"
	"time"

	robcron "github.com/robfig/cron/v3"
)

type CronParser struct{}

// robfig slices a timezone prefix at the first space, even when none exists.
func parse(expr string) (robcron.Schedule, error) {
	expr = strings.TrimSpace(expr)
	if strings.HasPrefix(expr, "TZ=") || strings.HasPrefix(expr, "CRON_TZ=") {
		prefix, rest, ok := strings.Cut(expr, " ")
		if !ok || strings.HasSuffix(prefix, "=") || strings.TrimSpace(rest) == "" {
			return nil, fmt.Errorf("invalid timezone or missing cron schedule: %q", expr)
		}
	}
	return robcron.ParseStandard(expr)
}

func NewCronParser() *CronParser {
	return &CronParser{}
}

func (c *CronParser) IsValidCronExpr(expr string) bool {
	_, err := c.NextFromNow(expr)
	return err == nil
}

func (c *CronParser) NextFromNow(expr string) (time.Time, error) {
	return c.NextAfter(expr, time.Now())
}

func (c *CronParser) NextsBefore(expr string, end time.Time) ([]time.Time, error) {
	return c.NextsBetween(expr, time.Now(), end)
}

func (c *CronParser) NextsBetween(expr string, start, end time.Time) ([]time.Time, error) {
	return c.nexts(expr, start, end, false)
}

// NextsInWindow matches the migrator's [start, end) database range.
func (c *CronParser) NextsInWindow(expr string, start, end time.Time) ([]time.Time, error) {
	return c.nexts(expr, start, end, true)
}

func (c *CronParser) nexts(expr string, start, end time.Time, includeStart bool) ([]time.Time, error) {
	if end.Before(start) {
		return nil, fmt.Errorf("end can not earlier than start, start: %v, end: %v", start, end)
	}

	schedule, err := parse(expr)
	if err != nil {
		return nil, err
	}

	var nexts []time.Time
	cur := start
	// Relative @every schedules must keep their original anchor.
	if _, calendar := schedule.(*robcron.SpecSchedule); calendar && includeStart {
		cur = start.Add(-time.Nanosecond)
	}
	for cur.Before(end) {
		next := schedule.Next(cur)
		if next.IsZero() {
			return nil, fmt.Errorf("fail to parse time from cron: %s", expr)
		}
		if !next.Before(end) {
			break
		}
		nexts = append(nexts, next)
		cur = next
	}
	return nexts, nil
}

func (c *CronParser) NextAfter(expr string, after time.Time) (time.Time, error) {
	schedule, err := parse(expr)
	if err != nil {
		return time.Time{}, err
	}

	next := schedule.Next(after)
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("fail to parse time from cron: %s", expr)
	}
	return next, nil
}
