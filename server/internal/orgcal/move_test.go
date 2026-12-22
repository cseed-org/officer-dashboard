package orgcal

import (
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
		"one takes the place of the other":             {"2026-03-11 10:00", "2026-03-12 10:00", weekly + ";BYDAY=TU,WE", weekly + ";BYDAY=WE,TH", "", "2026-03-17 10:00,2026-03-18 10:00", "", "2026-03-17 10:00,2026-03-18 10:00"},
		"every day, a day later":                       {"2026-09-01 10:00", "2026-09-02 10:00", "RRULE:FREQ=DAILY", "", "2026-12-04 15:00", "2026-09-08 10:00", "2026-12-04 15:00", "2026-09-08 10:00"},
		"over the end of the rule":                     {"2026-09-01 10:00", "2026-09-29 10:00", weekly + ";UNTIL=20260915T235959Z", weekly + ";UNTIL=20261031T235959Z", "2026-12-01 10:00", "2026-10-06 10:00", "2026-12-01 10:00", "2026-10-06 10:00"},
		"over the end of its count":                    {"2026-09-01 10:00", "2026-09-30 10:00", weekly + ";COUNT=3", "", "2026-12-01 10:00", "2026-10-06 10:00", "2026-12-02 10:00", "2026-10-07 10:00"},
		"second Tuesday, start on Wednesday":           {"2026-09-08 10:00", "2026-09-09 10:00", monthly + ";BYDAY=2TU", "", "2026-12-04 10:00", "2026-10-13 10:00", "2026-12-04 10:00", "2026-10-13 10:00"},
		"Monday and Wednesday, start on Tuesday":       {"2026-09-07 10:00", "2026-09-08 10:00", weekly + ";WKST=SU;BYDAY=MO,WE", "", "2026-12-04 10:00", "2026-09-14 10:00,2026-09-16 10:00", "2026-12-04 10:00", "2026-09-14 10:00,2026-09-16 10:00"},
		"one of two weekdays moves":                    {"2026-09-07 10:00", "2026-09-08 10:00", weekly + ";BYDAY=MO,WE", weekly + ";BYDAY=TU,WE", "", "2026-09-14 10:00,2026-09-16 10:00", "", "2026-09-15 10:00,2026-09-16 10:00"},
		"and every other week now":                     {"2026-09-01 10:00", "2026-09-02 10:00", weekly, weekly + ";INTERVAL=2", "", "2026-09-08 10:00,2026-09-15 10:00", "", "2026-09-08 10:00,2026-09-16 10:00"},
		"every other week, start stays":                {"2026-09-01 10:00", "2026-09-01 11:00", weekly, weekly + ";INTERVAL=2", "2026-12-04 10:00", "2026-09-08 10:00", "2026-12-04 11:00", "2026-09-08 11:00"},
		"monthly, into the next month":                 {"2026-09-15 10:00", "2026-10-10 10:00", monthly, "", "2026-12-01 10:00", "2026-12-15 10:00", "2026-11-26 10:00", "2026-12-10 10:00"},
		"monthly, into the month before":               {"2026-09-15 10:00", "2026-08-20 10:00", monthly, "", "2026-12-01 10:00", "2026-10-15 10:00", "2026-12-06 10:00", "2026-10-20 10:00"},
		"monthly, over the end of a month":             {"2026-09-28 10:00", "2026-10-02 10:00", monthly, "", "2026-12-01 10:00", "2026-10-28 10:00,2027-02-28 10:00", "2026-12-05 10:00", "2026-11-02 10:00,2027-03-02 10:00"},
		"monthly, off the 31st":                        {"2026-08-31 10:00", "2026-08-30 10:00", monthly, "", "", "2026-10-31 10:00", "", "2026-10-30 10:00"},
		"monthly, to the 31st":                         {"2026-10-15 10:00", "2026-10-31 10:00", monthly, "", "2026-11-20 10:00,2026-12-12 10:00", "2026-11-15 10:00,2026-12-15 10:00", "2026-11-20 10:00,2026-12-28 10:00", "2026-11-15 10:00,2026-12-31 10:00"},
		"added, then removed again":                    {"2026-09-01 10:00", "2026-09-02 10:00", weekly, "", "2026-12-04 10:00", "2026-12-04 10:00", "2026-12-05 10:00", "2026-12-05 10:00"},
		"added dates alone":                            {"2026-09-01 10:00", "2026-09-03 11:00", "none", "none", "2026-12-01 10:00", "2026-09-01 10:00", "2026-12-03 11:00", "2026-09-03 11:00"},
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
