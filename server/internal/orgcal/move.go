package orgcal

import (
	"slices"
	"strings"
	"time"
)

func dateOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func clockOf(t time.Time) time.Duration {
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
}

// MoveDates says where the dates added to and removed from a series go when its start moves and
// its rule changes from before to after ("": no rule). All move by the days the regular dates
// move, and take the new time of day. The new first date is only removed if it or the old first
// date was. The results are wall times, in UTC.
func MoveDates(from, to time.Time, before, after string, added, removed []time.Time) (movedAdded, movedRemoved []time.Time) {
	wall := func(t time.Time) time.Time {
		t = t.In(from.Location())
		return dateOf(t).Add(clockOf(t))
	}
	shift := dateOf(to).Sub(dateOf(from))
	if before != "" && after != "" {
		shift = seriesShift(from, to, before, after)
	}
	shift += clockOf(to) - clockOf(from)
	for _, t := range added {
		movedAdded = append(movedAdded, wall(t).Add(shift))
	}
	firstOff := slices.ContainsFunc(removed, func(t time.Time) bool {
		day := dateOf(wall(t))
		return day.Equal(dateOf(from)) || day.Equal(dateOf(to))
	})
	for _, t := range removed {
		if t = wall(t).Add(shift); firstOff || !dateOf(t).Equal(dateOf(to)) {
			movedRemoved = append(movedRemoved, t)
		}
	}
	return movedAdded, movedRemoved
}

// seriesShift returns the smallest shift that is certain: for five years from the later start, it
// takes all old regular dates onto new ones, or all new ones come from old ones. 0 if there is
// none. It looks two weeks each way, less than half of any month: only one shift can fit a monthly
// series.
func seriesShift(from, to time.Time, before, after string) time.Duration {
	const day = 24 * time.Hour
	start, sign := dateOf(from), time.Duration(1)
	if to.After(from) {
		start = dateOf(to)
	} else {
		sign = -1
	}
	end := start.AddDate(5, 0, 0)
	was, now := regularDates(from, before, end), regularDates(to, after, end)
	fits := func(shift time.Duration) bool {
		first, last := start.Add(max(shift, 0)), end.Add(min(shift, 0))
		within := func(t time.Time) bool { return !t.Before(first) && t.Before(last) }
		olds, news, both := 0, 0, 0
		for t := range was {
			if t = t.Add(shift); within(t) {
				olds++
				if now[t] {
					both++
				}
			}
		}
		for t := range now {
			if within(t) {
				news++
			}
		}
		return both > 1 && both == min(olds, news)
	}
	for n := range time.Duration(15) {
		for _, shift := range []time.Duration{sign * n * day, -sign * n * day} {
			if fits(shift) {
				return shift
			}
		}
	}
	return 0
}

// regularDates returns the dates of rule from start to end, as if it had no UNTIL or COUNT.
func regularDates(start time.Time, rule string, end time.Time) map[time.Time]bool {
	parts := slices.DeleteFunc(strings.Split(rule, ";"), func(p string) bool {
		p = strings.TrimPrefix(p, "RRULE:")
		return strings.HasPrefix(p, "UNTIL=") || strings.HasPrefix(p, "COUNT=")
	})
	out := map[time.Time]bool{}
	for _, t := range Occurrences(start, strings.Join(parts, ";"), "", end.Format("2006-01-02")) {
		out[dateOf(t)] = true
	}
	return out
}
