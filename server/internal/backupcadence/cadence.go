// Package backupcadence defines the backup sidecar's schedule and freshness policy.
package backupcadence

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	D1ScheduleKey = "BACKUP_D1_SCHEDULE"
	D1HourKey     = "BACKUP_D1_UTC_HOUR"
	DriveKey      = "BACKUP_DRIVE_SCHEDULE"
)

type D1 struct {
	Hourly  bool
	UTCHour int
}

func ParseD1(getenv func(string) string) (D1, error) {
	s := D1{UTCHour: 3}
	switch strings.TrimSpace(getenv(D1ScheduleKey)) {
	case "", "daily":
	case "hourly":
		s.Hourly = true
	default:
		return D1{}, errors.New(D1ScheduleKey + " must be daily or hourly")
	}
	if value := strings.TrimSpace(getenv(D1HourKey)); value != "" {
		hour, err := strconv.Atoi(value)
		if err != nil || hour < 0 || hour > 23 {
			return D1{}, errors.New(D1HourKey + " must be a UTC hour from 0 to 23")
		}
		s.UTCHour = hour
	}
	return s, nil
}

func (s D1) Interval() time.Duration {
	if s.Hourly {
		return time.Hour
	}
	return 24 * time.Hour
}

// Slot returns the start of the backup period that contains now.
func (s D1) Slot(now time.Time) time.Time {
	now = now.UTC()
	if s.Hourly {
		return now.Truncate(time.Hour)
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), s.UTCHour, 0, 0, 0, time.UTC)
	if now.Before(start) {
		return start.AddDate(0, 0, -1)
	}
	return start
}

// Next returns now when the current period needs a backup. It also handles
// upgrades and hour changes, capping the wait at one interval after success.
func (s D1) Next(now, lastSuccess time.Time) time.Time {
	slot := s.Slot(now)
	if lastSuccess.Before(slot) || lastSuccess.After(now) {
		return now
	}
	return slot.Add(s.Interval())
}

func (s D1) MaxAge() time.Duration {
	return s.Interval() + 2*time.Hour
}

type Drive string

const (
	DriveMonthly Drive = "monthly"
	DriveDaily   Drive = "daily"
	DriveOff     Drive = "off"

	// DrivePolicyFile carries the backup.env policy to the uploader via the outbox.
	DrivePolicyFile = ".schedule"
)

func ParseDrive(value string) (Drive, error) {
	switch Drive(strings.TrimSpace(value)) {
	case "", DriveMonthly:
		return DriveMonthly, nil
	case DriveDaily:
		return DriveDaily, nil
	case DriveOff:
		return DriveOff, nil
	default:
		return "", errors.New(DriveKey + " must be monthly, daily or off")
	}
}
