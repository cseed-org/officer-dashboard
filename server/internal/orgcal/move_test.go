package orgcal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Dates added to and removed from a series when its first date moves.
func TestMoveDates(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	const weekly, monthly = "RRULE:FREQ=WEEKLY", "RRULE:FREQ=MONTHLY"
	for name, c := range map[string]struct {
		from, to, before, after string // after "": the same rule
		added, removed          string
		wantAdded, wantRemoved  string
	}{
		"an hour later":                                {"2026-09-01 10:00", "2026-09-01 11:00", weekly, "", "2026-10-07 10:00,2026-12-01 14:00", "2026-09-08 10:00", "2026-10-07 11:00,2026-12-01 15:00", "2026-09-08 11:00"},
		"to the next weekday":                          {"2026-09-01 10:00", "2026-09-02 10:00", weekly, "", "2026-12-04 10:00", "2026-09-08 10:00", "2026-12-05 10:00", "2026-09-09 10:00"},
		"two weeks later":                              {"2026-09-01 10:00", "2026-09-15 10:00", weekly, "", "2026-12-04 10:00", "2026-09-22 10:00", "2026-12-04 10:00", "2026-09-22 10:00"},
		"a week earlier":                               {"2026-09-01 10:00", "2026-08-25 10:00", weekly, "", "2026-12-04 10:00", "2026-09-22 10:00", "2026-12-04 10:00", "2026-09-22 10:00"},
		"every other week, a week later":               {"2026-09-01 10:00", "2026-09-08 10:00", weekly + ";INTERVAL=2", "", "2026-12-04 10:00", "2026-09-15 10:00", "2026-12-11 10:00", "2026-09-22 10:00"},
		"every other week, a week earlier":             {"2026-09-01 10:00", "2026-08-25 10:00", weekly + ";INTERVAL=2", "", "2026-12-04 10:00", "2026-09-15 10:00", "2026-11-27 10:00", "2026-09-08 10:00"},
		"two weekdays, every other week, a week later": {"2026-09-07 10:00", "2026-09-14 10:00", weekly + ";INTERVAL=2;BYDAY=MO,WE", "", "2026-12-04 10:00", "2026-09-21 10:00,2026-09-23 10:00", "2026-12-11 10:00", "2026-09-28 10:00,2026-09-30 10:00"},
		"every other week now, a week earlier":         {"2026-09-08 10:00", "2026-09-01 10:00", weekly, weekly + ";INTERVAL=2", "2026-12-04 10:00", "2026-09-22 10:00", "2026-12-04 10:00", "2026-09-22 10:00"},
		"every week now, eight days later":             {"2027-01-28 10:00", "2027-02-05 10:00", weekly + ";INTERVAL=2", weekly, "", "2027-06-03 10:00", "", "2027-06-04 10:00"},
		"past a removed date, its weekdays kept":       {"2027-11-19 10:00", "2027-11-22 10:00", weekly + ";WKST=SU;BYDAY=FR,SA", "", "", "2027-11-20 10:00", "", "2027-11-20 10:00"},
		"the same with another end":                    {"2027-11-19 10:00", "2027-11-22 10:00", weekly + ";WKST=SU;BYDAY=FR,SA", weekly + ";WKST=SU;BYDAY=FR,SA;COUNT=9", "", "2027-11-20 10:00", "", "2027-11-20 10:00"},
		"every other week, Wednesday to Monday":        {"2026-09-09 10:00", "2026-09-14 10:00", weekly + ";INTERVAL=2;BYDAY=MO,WE", "", "2026-12-04 10:00", "2026-09-23 10:00", "2026-12-11 10:00", "2026-09-30 10:00"},
		"every other week, Monday to Wednesday":        {"2026-09-07 10:00", "2026-09-16 10:00", weekly + ";INTERVAL=2;BYDAY=MO,WE", "", "", "2026-09-21 10:00", "", "2026-09-28 10:00"},
		"one of two weekdays left":                     {"2026-09-09 10:00", "2026-09-07 10:00", weekly + ";BYDAY=MO,WE", weekly, "", "2026-09-23 10:00", "", "2026-09-23 10:00"},
		"every day, then weekly a day earlier":         {"2026-09-02 10:00", "2026-09-01 10:00", "RRULE:FREQ=DAILY", weekly, "", "2026-09-23 10:00", "", "2026-09-23 10:00"},
		"one takes the place of the other":             {"2026-03-11 10:00", "2026-03-12 10:00", weekly + ";BYDAY=TU,WE", weekly + ";BYDAY=WE,TH", "", "2026-03-17 10:00,2026-03-18 10:00", "", "2026-03-18 10:00,2026-03-19 10:00"},
		"every day, a day later":                       {"2026-09-01 10:00", "2026-09-02 10:00", "RRULE:FREQ=DAILY", "", "2026-12-04 15:00", "2026-09-08 10:00", "2026-12-04 15:00", "2026-09-08 10:00"},
		"over the end of the rule":                     {"2026-09-01 10:00", "2026-09-29 10:00", weekly + ";UNTIL=20260915T235959Z", weekly + ";UNTIL=20261031T235959Z", "2026-12-01 10:00", "2026-10-06 10:00", "2026-12-01 10:00", "2026-10-06 10:00"},
		"over the end of its count":                    {"2026-09-01 10:00", "2026-09-30 10:00", weekly + ";COUNT=3", "", "2026-12-01 10:00", "2026-10-06 10:00", "2026-12-02 10:00", "2026-10-07 10:00"},
		"second Tuesday, start on Wednesday":           {"2026-09-08 10:00", "2026-09-09 10:00", monthly + ";BYDAY=2TU", "", "2026-12-04 10:00", "2026-10-13 10:00", "2026-12-04 10:00", "2026-10-13 10:00"},
		"Monday and Wednesday, start on Tuesday":       {"2026-09-07 10:00", "2026-09-08 10:00", weekly + ";WKST=SU;BYDAY=MO,WE", "", "2026-12-04 10:00", "2026-09-14 10:00,2026-09-16 10:00", "2026-12-04 10:00", "2026-09-14 10:00,2026-09-16 10:00"},
		"one of two weekdays moves":                    {"2026-09-07 10:00", "2026-09-08 10:00", weekly + ";BYDAY=MO,WE", weekly + ";BYDAY=TU,WE", "", "2026-09-14 10:00,2026-09-16 10:00", "", "2026-09-14 10:00,2026-09-16 10:00"},
		"and every other week now":                     {"2026-09-01 10:00", "2026-09-02 10:00", weekly, weekly + ";INTERVAL=2", "", "2026-09-08 10:00,2026-09-15 10:00", "", "2026-09-09 10:00,2026-09-16 10:00"},
		"every other week, start stays":                {"2026-09-01 10:00", "2026-09-01 11:00", weekly, weekly + ";INTERVAL=2", "2026-12-04 10:00", "2026-09-08 10:00", "2026-12-04 11:00", "2026-09-08 11:00"},
		"monthly, into the next month":                 {"2026-09-15 10:00", "2026-10-10 10:00", monthly, "", "2026-12-01 10:00", "2026-12-15 10:00", "2026-11-26 10:00", "2026-12-10 10:00"},
		"monthly, into the month before":               {"2026-09-15 10:00", "2026-08-20 10:00", monthly, "", "2026-12-01 10:00", "2026-10-15 10:00", "2026-12-06 10:00", "2026-10-20 10:00"},
		"monthly, over the end of a month":             {"2026-09-28 10:00", "2026-10-02 10:00", monthly, "", "2026-12-01 10:00", "2026-10-28 10:00,2027-02-28 10:00", "2026-12-01 10:00", "2026-10-28 10:00,2027-02-28 10:00"},
		"monthly, off the 31st":                        {"2026-08-31 10:00", "2026-08-30 10:00", monthly, "", "", "2026-10-31 10:00", "", "2026-10-30 10:00"},
		"monthly, to the 31st":                         {"2026-10-15 10:00", "2026-10-31 10:00", monthly, "", "2026-11-20 10:00,2026-12-12 10:00", "2026-11-15 10:00,2026-12-15 10:00", "2026-11-20 10:00,2026-12-12 10:00", "2026-11-15 10:00,2026-12-15 10:00"},
		"monthly, 31st to 30th of the next month":      {"2026-08-31 10:00", "2026-09-30 10:00", monthly, "", "2026-11-03 10:00", "2026-10-31 10:00", "2026-11-02 10:00", "2026-10-30 10:00"},
		"monthly, 31st to 28th of the next month":      {"2027-01-31 10:00", "2027-02-28 10:00", monthly, "", "2027-03-29 10:00", "2027-03-31 10:00", "2027-03-26 10:00", "2027-03-28 10:00"},
		"every other month, a month later":             {"2026-09-15 10:00", "2026-10-15 10:00", monthly + ";INTERVAL=2", "", "2026-12-01 10:00", "2026-11-15 10:00", "2026-12-01 10:00", "2026-11-15 10:00"},
		"second Tuesday, then the third":               {"2026-09-08 10:00", "2026-09-15 10:00", monthly + ";BYDAY=2TU", monthly + ";BYDAY=3TU", "2026-12-04 10:00", "2026-10-13 10:00", "2026-12-11 10:00", "2026-10-20 10:00"},
		"every year, a day later":                      {"2026-09-01 10:00", "2026-09-02 10:00", "RRULE:FREQ=YEARLY", "", "2026-12-04 10:00", "2027-09-01 10:00", "2026-12-05 10:00", "2027-09-02 10:00"},
		"monthly, then weekly":                         {"2028-03-07 10:00", "2028-03-20 10:00", monthly, weekly, "2028-05-01 10:00", "2029-02-07 10:00", "2028-05-01 10:00", "2029-02-07 10:00"},
		"the new first date stays on":                  {"2026-09-01 10:00", "2026-09-07 10:00", weekly, "", "", "2026-09-08 10:00,2026-09-15 10:00", "", "2026-09-14 10:00"},
		"every other week, the same":                   {"2026-09-01 10:00", "2026-09-09 10:00", weekly + ";INTERVAL=2", "", "", "2026-09-15 10:00", "", ""},
		"monthly, the same":                            {"2026-09-15 10:00", "2026-10-10 10:00", monthly, "", "", "2026-10-15 10:00", "", ""},
		"the first date was removed":                   {"2026-09-01 10:00", "2026-09-07 10:00", weekly, "", "", "2026-09-01 10:00,2026-09-08 10:00", "", "2026-08-31 10:00,2026-09-07 10:00"},
		"onto a removed date":                          {"2026-09-01 10:00", "2026-09-15 10:00", weekly, "", "", "2026-09-15 10:00", "", "2026-09-15 10:00"},
		"added, then removed again":                    {"2026-09-01 10:00", "2026-09-02 10:00", weekly, "", "2026-12-04 10:00", "2026-12-04 10:00", "2026-12-05 10:00", "2026-12-05 10:00"},
		"added dates alone":                            {"2026-09-01 10:00", "2026-09-03 11:00", "none", "none", "2026-12-01 10:00", "2026-09-01 10:00", "2026-12-03 11:00", "2026-09-03 11:00"},
		"added dates alone, then weekly":               {"2026-09-01 10:00", "2026-09-03 11:00", "none", weekly, "2026-12-01 10:00", "2026-09-22 10:00", "2026-12-01 11:00", "2026-09-22 11:00"},
		"one common date in five years":                {"2026-09-01 10:00", "2026-09-03 10:00", monthly + ";INTERVAL=52", weekly, "2026-12-01 10:00", "2031-01-01 10:00", "2026-12-01 10:00", "2031-01-01 10:00"},
		"into the hour the clock skips":                {"2027-03-07 10:00", "2027-03-07 02:30", weekly, "", "2027-03-14 10:00", "", "2027-03-14 02:30", ""},
	} {
		list := func(s string) (out []time.Time) {
			for _, v := range strings.Split(s, ",") {
				if d, err := time.ParseInLocation("2006-01-02 15:04", v, la); err == nil {
					out = append(out, d)
				}
			}
			return out
		}
		text := func(dates []time.Time) string {
			out := []string{}
			for _, d := range dates {
				out = append(out, d.Format("2006-01-02 15:04"))
			}
			return strings.Join(out, ",")
		}
		if c.after == "" {
			c.after = c.before
		}
		added, removed := MoveDates(list(c.from)[0], list(c.to)[0], strings.TrimPrefix(c.before, "none"), strings.TrimPrefix(c.after, "none"), list(c.added), list(c.removed))
		if text(added) != c.wantAdded || text(removed) != c.wantRemoved {
			t.Errorf("%s: added %s, removed %s; want %s and %s", name, text(added), text(removed), c.wantAdded, c.wantRemoved)
		}
	}
}

// Whatever the edit: a removed date moves by the one shift of the series or stays, that shift takes
// all regular dates of one rule onto the other's, and the new first date is on.
func TestMoveDatesCancelsNothingElse(t *testing.T) {
	const day = 24 * time.Hour
	rules := []string{"DAILY", "WEEKLY", "WEEKLY;INTERVAL=2", "WEEKLY;BYDAY=MO,WE", "WEEKLY;INTERVAL=2;BYDAY=MO,WE", "MONTHLY", "MONTHLY;BYDAY=2MO", "YEARLY"}
	dates := func(start time.Time, rule string) (out []time.Time) {
		return Occurrences(start, rule, "", "2028-12-01")
	}
	// every date of a, moved, that both lists reach is in b
	inside := func(a, b []time.Time, shift time.Duration) bool {
		for _, d := range a {
			if d = d.Add(shift); !d.Before(b[0].Add(shift)) && !d.Before(a[0]) && !d.Before(b[0]) && !d.After(b[len(b)-1]) && !slices.Contains(b, d) {
				return false
			}
		}
		return true
	}
	for _, from := range []time.Time{time.Date(2026, 8, 31, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)} {
		for i, before := range rules {
			before = "RRULE:FREQ=" + before
			was := dates(from, before)
			for j, after := range rules {
				after = "RRULE:FREQ=" + after
				for move := -40; move <= 60; move++ {
					if i != j && move%15 != 0 { // fewer when the rule changes too
						continue
					}
					to := from.AddDate(0, 0, move)
					gone := was[(move+40)%min(len(was), 9)]
					added, removed := MoveDates(from, to, before, after, []time.Time{gone.Add(day)}, []time.Time{gone})
					shift, name := added[0].Sub(gone.Add(day)), before+" to "+after+" "+from.Format("2006-01-02")+" "+to.Format("2006-01-02")+" "+gone.Format("2006-01-02")
					if first := gone.Add(shift).Equal(to) && !gone.Equal(from) && !gone.Equal(to); first && len(removed) != 0 || !first && !slices.Equal(removed, []time.Time{gone.Add(shift)}) {
						t.Errorf("%s: shift %s, removed %v", name, shift, removed)
					}
					if now := dates(to, after); shift != 0 && !inside(was, now, shift) && !inside(now, was, -shift) {
						t.Errorf("%s: shift %s fits neither way", name, shift)
					}
				}
			}
		}
	}
}
