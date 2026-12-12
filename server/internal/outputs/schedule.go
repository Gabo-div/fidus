package outputs

import (
	"errors"
	"regexp"
	"slices"
	"time"
)

const (
	maxTimes = 8
	// grace is how late a summary may still go out, e.g. after a restart; older slots are skipped.
	grace = 2 * time.Hour
)

var clock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

var ErrBadSchedule = errors.New("outputs: schedule needs 1 to 8 distinct HH:MM times and at least one day from 0 to 6")

func validSchedule(times []string, days []int) error {
	if len(times) == 0 || len(times) > maxTimes || len(days) == 0 || len(days) > 7 {
		return ErrBadSchedule
	}
	seen := map[string]bool{}
	for _, t := range times {
		if !clock.MatchString(t) || seen[t] {
			return ErrBadSchedule
		}
		seen[t] = true
	}
	seenDay := map[int]bool{}
	for _, d := range days {
		if d < 0 || d > 6 || seenDay[d] {
			return ErrBadSchedule
		}
		seenDay[d] = true
	}
	return nil
}

// dueSlot returns the latest scheduled time after since that has passed, unless it is older than the grace period.
func dueSlot(now time.Time, loc *time.Location, times []string, days []int, since time.Time) (time.Time, bool) {
	local := now.In(loc)
	var best time.Time
	for back := 0; back <= 1; back++ {
		day := local.AddDate(0, 0, -back)
		if !slices.Contains(days, int(day.Weekday())) {
			continue
		}
		for _, t := range times {
			hm, err := time.Parse("15:04", t)
			if err != nil {
				continue
			}
			slot := time.Date(day.Year(), day.Month(), day.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
			if slot.After(since) && !slot.After(now) && now.Sub(slot) <= grace && slot.After(best) {
				best = slot
			}
		}
	}
	return best, !best.IsZero()
}
