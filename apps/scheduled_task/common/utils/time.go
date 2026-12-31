package utils

import (
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/consts"
)

func GetStartMinute(timeStr string) (time.Time, error) {
	return time.ParseInLocation(consts.MinuteFormat, timeStr, time.Local)
}

func GetDayStr(t time.Time) string {
	return t.Format(consts.DayFormat)
}

func GetHourStr(t time.Time) string {
	return t.Format(consts.HourFormat)
}

func GetMinuteStr(t time.Time) string {
	return t.Format(consts.MinuteFormat)
}

func GetStartHour(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.Local)
}

// TruncateToStep rounds t down to the nearest multiple of step counted from
// the start of its local day. step should divide a day evenly so migration
// windows stay contiguous across midnight.
func TruncateToStep(t time.Time, step time.Duration) time.Time {
	if step <= 0 {
		return t
	}
	dayStart := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	elapsed := t.Sub(dayStart)
	return dayStart.Add(elapsed / step * step)
}

func GetMinute(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, t.Location())
}
