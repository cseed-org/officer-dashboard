package orgcal

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

func dateOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// MoveDates says where the dates added to and removed from a series go when its start moves and
// its rule changes from before to after ("": no rule). An added date moves as far as the regular
// date nearest to it. A removed date stays while the new rule still has it; otherwise the regular
// date that took its place is removed, never one that was regular before. A date without a
// counterpart stays. All take the new time of day. The results are wall times, in UTC.
func MoveDates(from, to time.Time, before, after string, added, removed []time.Time) (movedAdded, movedRemoved []time.Time) {
	wall := func(t time.Time) time.Time {
		t = t.In(from.Location())
		return dateOf(t).Add(clockOf(t))
	}
	end := to
	for _, t := range slices.Concat([]time.Time{from}, added, removed) {
		if t.After(end) {
			end = t
		}
	}
	was, now := regularDates(from, before, end), regularDates(to, after, end)
	days := dateOf(to).Sub(dateOf(from))
	if before != "" && after != "" {
		days = seriesShift(was, now, days, before, after)
	}
	clock := clockOf(to) - clockOf(from)
	move := func(t time.Time) time.Time {
		if len(was) == 0 || len(now) == 0 {
			return t.Add(days + clock)
		}
		old := nearestDate(was, dateOf(t))
		if days == 0 || slices.Contains(now, old) {
			return t.Add(clock)
		}
		place := nearestDate(now, old.Add(days))
		if !nearestDate(was, place.Add(-days)).Equal(old) || slices.Contains(was, place) {
			return t.Add(clock)
		}
		return t.Add(place.Sub(old) + clock)
	}
	for _, t := range added {
		movedAdded = append(movedAdded, move(wall(t)))
	}
	remove := func(t time.Time) {
		if !slices.Contains(movedRemoved, t) {
			movedRemoved = append(movedRemoved, t)
		}
	}
	for _, t := range removed {
		w := wall(t)
		stays := slices.Contains(now, dateOf(w))
		moves := len(was) == 0 || slices.Contains(was, dateOf(w)) || slices.ContainsFunc(added, t.Equal)
		if stays || !moves {
			remove(w.Add(clock))
		}
		if moves {
			remove(move(w))
		}
	}
	return movedAdded, movedRemoved
}

func clockOf(t time.Time) time.Duration {
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
}

func withoutEnd(rule string) string {
	return strings.Join(slices.DeleteFunc(strings.Split(rule, ";"), func(p string) bool {
		p = strings.TrimPrefix(p, "RRULE:")
		return strings.HasPrefix(p, "UNTIL=") || strings.HasPrefix(p, "COUNT=")
	}), ";")
}

// weeksOf reads the INTERVAL of a weekly rule.
func weeksOf(rule string) int {
	_, text, _ := strings.Cut(rule, "INTERVAL=")
	text, _, _ = strings.Cut(text, ";")
	n, _ := strconv.Atoi(text)
	return max(n, 1)
}

// regularDates lists the dates of rule from start to some years after end, as if it had no end.
func regularDates(start time.Time, rule string, end time.Time) []time.Time {
	if rule == "" {
		return nil
	}
	out := []time.Time{}
	for _, t := range Occurrences(start, withoutEnd(rule), "", end.AddDate(5, 0, 0).Format("2006-01-02")) {
		out = append(out, dateOf(t))
	}
	return out
}

// seriesShift is how far the regular dates move. Weekly ones move by days, less the whole periods
// that change nothing; a rule that keeps its weekdays by whole weeks. Others move from the first
// date both rules could have to the nearest one of the other; a monthly series moved within its
// month moves by just days.
func seriesShift(was, now []time.Time, days time.Duration, before, after string) time.Duration {
	if len(was) == 0 || len(now) == 0 {
		return 0
	}
	if strings.Contains(before, "FREQ=WEEKLY") && strings.Contains(after, "FREQ=WEEKLY") {
		weeks, rest := weeksOf(before), weeksOf(after)
		for rest > 0 { // the greatest common divisor
			weeks, rest = rest, weeks%rest
		}
		week := 7 * 24 * time.Hour
		if strings.Contains(before, "BYDAY=") && withoutEnd(before) == withoutEnd(after) {
			if days < 0 {
				week = -week
			}
			for n := range time.Duration(weeks) {
				for _, by := range []time.Duration{n * week, -n * week} {
					if slices.Contains(now, was[len(was)/2].Add(by)) {
						return by
					}
				}
			}
			return 0
		}
		period := time.Duration(weeks) * week
		days %= period
		if days > period/2 {
			return days - period
		}
		if days < -period/2 {
			return days + period
		}
		return days
	}
	early, first, sign := was, now[0], time.Duration(1)
	if days < 0 {
		early, first, sign = now, was[0], -1
	}
	near := nearestDate(early, first)
	if strings.Contains(before, "FREQ=MONTHLY") && early[0].Format("2006-01") == first.Format("2006-01") && !near.Equal(first) {
		near = early[0]
	}
	return sign * first.Sub(near)
}

// nearestDate returns the date nearest to t, the earlier one of two.
func nearestDate(dates []time.Time, t time.Time) time.Time {
	i, _ := slices.BinarySearchFunc(dates, t, time.Time.Compare)
	if i == len(dates) || i > 0 && t.Sub(dates[i-1]) <= dates[i].Sub(t) {
		return dates[i-1]
	}
	return dates[i]
}
