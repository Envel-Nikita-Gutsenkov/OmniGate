package core

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ResolveRelativeRange converts human-friendly relative periods into explicit
// UTC bounds. The bounds are computed before policy evaluation so history_days
// and audit records always see a concrete range.
func ResolveRelativeRange(now time.Time, period string, hours, days int) (time.Time, time.Time, bool, error) {
	now = now.UTC()
	period = strings.ToLower(strings.TrimSpace(period))
	if period == "" && hours == 0 && days == 0 {
		return time.Time{}, time.Time{}, false, nil
	}
	if period != "" && (hours != 0 || days != 0) {
		return time.Time{}, time.Time{}, false, fmt.Errorf("use either period or hours/days, not both")
	}
	sub := func(d time.Duration) (time.Time, time.Time, bool, error) {
		return now.Add(-d), now, true, nil
	}
	switch period {
	case "today":
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return start, now, true, nil
	case "yesterday":
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return today.AddDate(0, 0, -1), today, true, nil
	case "last_24h", "last_24_hours", "last_day", "lastday", "day", "24h":
		return sub(24 * time.Hour)
	case "last_7_days", "last_week", "week", "7d":
		return sub(7 * 24 * time.Hour)
	case "last_30_days", "last_month", "month", "30d":
		return sub(30 * 24 * time.Hour)
	case "last_90_days", "90d":
		return sub(90 * 24 * time.Hour)
	case "":
		// handled below via hours/days
	default:
		// Support compact forms like 12h, 3d, 2w.
		i := 0
		for i < len(period) && period[i] >= '0' && period[i] <= '9' {
			i++
		}
		if i == 0 {
			return time.Time{}, time.Time{}, false, fmt.Errorf("unknown period %q; use last_24h, today, yesterday, last_7_days, last_30_days or a form like 12h/3d/2w", period)
		}
		n, err := strconv.Atoi(period[:i])
		if err != nil || n <= 0 || n > 3650 {
			return time.Time{}, time.Time{}, false, fmt.Errorf("invalid period %q", period)
		}
		switch strings.TrimSpace(period[i:]) {
		case "h", "hr", "hrs", "hour", "hours":
			hours = n
		case "d", "day", "days":
			days = n
		case "w", "week", "weeks":
			days = n * 7
		default:
			return time.Time{}, time.Time{}, false, fmt.Errorf("invalid period unit in %q; use h, d or w", period)
		}
	}
	if hours < 0 || hours > 8760 {
		return time.Time{}, time.Time{}, false, fmt.Errorf("hours must be between 1 and 8760")
	}
	if days < 0 || days > 3650 {
		return time.Time{}, time.Time{}, false, fmt.Errorf("days must be between 1 and 3650")
	}
	if hours == 0 && days == 0 {
		return time.Time{}, time.Time{}, false, nil
	}
	return sub(time.Duration(hours)*time.Hour + time.Duration(days)*24*time.Hour)
}
