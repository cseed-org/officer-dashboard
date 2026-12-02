// Package backupcadence defines the backup sidecar's schedule and freshness policy.
package backupcadence

import (
	"errors"
	"fmt"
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
	Mode    D1Mode
	UTCHour int
}

type D1Mode string

const (
	D1Hourly   D1Mode = "hourly"
	D1SixHours D1Mode = "6h"
	D1Daily    D1Mode = "daily"
)

func (m D1Mode) Valid() bool {
	return m == D1Hourly || m == D1SixHours || m == D1Daily
}

func ParseD1(getenv func(string) string) (D1, error) {
	s := DefaultSettings().D1()
	if mode := D1Mode(strings.TrimSpace(getenv(D1ScheduleKey))); mode != "" {
		if !mode.Valid() {
			return D1{}, errors.New(D1ScheduleKey + " must be hourly, 6h or daily")
		}
		s.Mode = mode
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
	switch s.Mode {
	case D1Hourly:
		return time.Hour
	case D1SixHours:
		return 6 * time.Hour
	default:
		return 24 * time.Hour
	}
}

// Slot returns the start of the backup period that contains now.
func (s D1) Slot(now time.Time) time.Time {
	now = now.UTC()
	if s.Mode != D1Daily {
		return now.Truncate(s.Interval())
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
	DriveWeekly  Drive = "weekly"
	DriveOff     Drive = "off"
)

func (d Drive) Valid() bool {
	return d == DriveMonthly || d == DriveWeekly || d == DriveOff
}

func ParseDrive(value string) (Drive, error) {
	d := Drive(strings.TrimSpace(value))
	if d == "" {
		d = DefaultSettings().DriveSchedule
	}
	if !d.Valid() {
		return "", errors.New(DriveKey + " must be off, weekly or monthly")
	}
	return d, nil
}

func (d Drive) Period(now time.Time) string {
	now = now.UTC()
	switch d {
	case DriveWeekly:
		year, week := now.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", year, week)
	case DriveMonthly:
		return now.Format("2006-01")
	default:
		return ""
	}
}

type Settings struct {
	D1Schedule    D1Mode `json:"d1Schedule"`
	D1UTCHour     int    `json:"d1UtcHour"`
	DriveSchedule Drive  `json:"driveSchedule"`
}

func DefaultSettings() Settings {
	return Settings{D1Schedule: D1Daily, D1UTCHour: 3, DriveSchedule: DriveMonthly}
}

func (s Settings) D1() D1 {
	return D1{Mode: s.D1Schedule, UTCHour: s.D1UTCHour}
}

func (s Settings) Valid() bool {
	return s.D1Schedule.Valid() && s.D1UTCHour >= 0 && s.D1UTCHour <= 23 && s.DriveSchedule.Valid()
}

func FromEnv(getenv func(string) string) (Settings, error) {
	d1, err := ParseD1(getenv)
	if err != nil {
		return Settings{}, err
	}
	drive, err := ParseDrive(getenv(DriveKey))
	if err != nil {
		return Settings{}, err
	}
	return Settings{D1Schedule: d1.Mode, D1UTCHour: d1.UTCHour, DriveSchedule: drive}, nil
}
