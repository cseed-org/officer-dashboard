package backupcadence

import (
	"strings"
	"testing"
	"time"
)

func TestDailyScheduleAcrossUTCAndUpgrade(t *testing.T) {
	s, err := ParseD1(func(string) string { return "" })
	if err != nil || s != (D1{Mode: D1Daily, UTCHour: 3}) {
		t.Fatalf("default schedule = %+v, %v", s, err)
	}
	boundary := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name            string
		now, last, next time.Time
	}{
		{"fresh install", boundary.Add(-time.Minute), time.Time{}, boundary.Add(-time.Minute)},
		{"hourly upgrade before the boundary", boundary.Add(-time.Minute), boundary.Add(-time.Hour), boundary},
		{"hourly upgrade after the boundary", boundary.Add(time.Minute), boundary.Add(-time.Hour), boundary.Add(time.Minute)},
		{"restart after success", boundary.Add(time.Hour), boundary, boundary.Add(24 * time.Hour)},
		{"missed a scheduled slot", boundary.Add(28 * time.Hour), boundary, boundary.Add(28 * time.Hour)},
		{"exact boundary is due", boundary, boundary.Add(-24 * time.Hour), boundary},
		{"clock went backwards", boundary, boundary.Add(time.Hour), boundary},
	} {
		t.Run(c.name, func(t *testing.T) {
			local := c.now.In(time.FixedZone("UTC-8", -8*60*60))
			if got := s.Next(local, c.last); !got.Equal(c.next) {
				t.Fatalf("next = %v, want %v", got, c.next)
			}
		})
	}

	if got := (D1{Mode: D1Daily, UTCHour: 19}).Slot(boundary); !got.Equal(boundary.Add(-8 * time.Hour)) {
		t.Fatalf("custom UTC hour: %v", got)
	}
	hourly := D1{Mode: D1Hourly}
	if got := hourly.Next(boundary.Add(15*time.Minute), boundary); !got.Equal(boundary.Add(time.Hour)) {
		t.Fatalf("next hourly backup: %v", got)
	}
	sixHours := D1{Mode: D1SixHours, UTCHour: 19}
	if got := sixHours.Next(boundary, boundary.Add(-time.Hour)); !got.Equal(boundary.Add(3 * time.Hour)) {
		t.Fatalf("next six-hour backup: %v", got)
	}
	if hourly.MaxAge() != 3*time.Hour || sixHours.MaxAge() != 8*time.Hour || s.MaxAge() != 26*time.Hour {
		t.Fatal("unexpected freshness thresholds")
	}
}

func TestInvalidConfigMessagesDoNotEchoValues(t *testing.T) {
	for _, c := range []struct{ key, invalid string }{
		{D1ScheduleKey, "weekly"},
		{D1HourKey, "24"},
		{D1HourKey, "-1"},
		{D1HourKey, "secret-value"},
	} {
		_, err := ParseD1(func(key string) string {
			if key == c.key {
				return c.invalid
			}
			return ""
		})
		if err == nil || !strings.Contains(err.Error(), c.key) || strings.Contains(err.Error(), c.invalid) {
			t.Fatalf("invalid setting %s got %v", c.key, err)
		}
	}
	for _, c := range []struct {
		value string
		want  Drive
	}{{"", DriveMonthly}, {"monthly", DriveMonthly}, {"weekly", DriveWeekly}, {"off", DriveOff}} {
		if got, err := ParseDrive(c.value); err != nil || got != c.want {
			t.Fatalf("ParseDrive(%q) = %q, %v", c.value, got, err)
		}
	}
	if _, err := ParseDrive("secret-value"); err == nil || err.Error() != DriveKey+" must be off, weekly or monthly" {
		t.Fatalf("invalid Drive schedule got %v", err)
	}
}

func TestWeeklyDrivePeriodUsesISOYear(t *testing.T) {
	newYear := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := DriveWeekly.Period(newYear); got != "2026-W53" {
		t.Fatalf("week at the calendar year boundary = %q", got)
	}
	if got := DriveWeekly.Period(newYear.AddDate(0, 0, 3)); got != "2027-W01" {
		t.Fatalf("first week of the ISO year = %q", got)
	}
}
