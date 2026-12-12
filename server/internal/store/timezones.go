package store

import (
	"context"
	"errors"
	"time"
	_ "time/tzdata"
)

const DefaultTimezone = "America/Los_Angeles"

const DefaultWebsiteURL = "https://cseed.co"
const DefaultNotionURL = ""
const DefaultDriveURL = ""

type ClubSettings struct {
	WebsiteURL   string `json:"websiteUrl"`
	NotionURL    string `json:"notionUrl"`
	DriveURL     string `json:"driveUrl"`
	ClubTimezone string `json:"clubTimezone"`
	Location     string `json:"location"`
	// OrgName is the organization's own name, shown where the dashboard names it. Empty
	// until leadership sets it during organization setup.
	OrgName string `json:"orgName"`
	// The icons of the three links, in a table of their own (club_pictures.go).
	LinkIcons
}

// Private workspace links are configured in club_settings by leadership, never in source.
// Blank Notion/Drive settings stay empty; only the public website has a default.
func (s ClubSettings) WithDefaultLinks() ClubSettings {
	if s.WebsiteURL == "" {
		s.WebsiteURL = DefaultWebsiteURL
	}
	if s.NotionURL == "" {
		s.NotionURL = DefaultNotionURL
	}
	if s.DriveURL == "" {
		s.DriveURL = DefaultDriveURL
	}
	return s
}

type TimezonePref struct {
	Mode string `json:"timezoneMode"`
	Zone string `json:"timezone"`
}

func (q *Queries) ClubSettings(ctx context.Context) (ClubSettings, error) {
	var s ClubSettings
	err := q.queryRow(ctx, `SELECT club_timezone,location,website_url,notion_url,drive_url,org_name FROM club_settings WHERE id=1`).Scan(&s.ClubTimezone, &s.Location, &s.WebsiteURL, &s.NotionURL, &s.DriveURL, &s.OrgName)
	if err == nil {
		s.LinkIcons, err = q.linkIcons(ctx)
	}
	return s.WithDefaultLinks(), err
}

// SaveClubSettings saves everything but the link icons (SetLinkIcon).
func (q *Queries) SaveClubSettings(ctx context.Context, s ClubSettings) error {
	return q.Exec(ctx, `UPDATE club_settings SET club_timezone=?,location=?,website_url=?,notion_url=?,drive_url=?,org_name=? WHERE id=1`, s.ClubTimezone, s.Location, s.WebsiteURL, s.NotionURL, s.DriveURL, s.OrgName)
}

// OrgSetupCompletedAt is when leadership finished organization setup (ms), or nil while a
// new install still needs it.
func (q *Queries) OrgSetupCompletedAt(ctx context.Context) (*int64, error) {
	var at *int64
	err := q.queryRow(ctx, `SELECT org_setup_completed_at FROM club_settings WHERE id=1`).Scan(&at)
	return at, err
}

// CompleteOrgSetup records that organization setup is finished. It only ever happens
// once: first is false when it was already complete, and the recorded time is kept.
func (q *Queries) CompleteOrgSetup(ctx context.Context, now int64) (first bool, err error) {
	res, err := q.q.ExecContext(ctx, `UPDATE club_settings SET org_setup_completed_at=? WHERE id=1 AND org_setup_completed_at IS NULL`, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// OrgSetupSteps are the steps of organization setup, in order. The first four come before
// setup is finished; "invite" is the step shown once after it, and "done" means the wizard
// was left for good.
var OrgSetupSteps = []string{"organization", "teams", "connections", "review", "invite", "done"}

// OrgSetupStepIndex is a step's place in OrgSetupSteps, or -1.
func OrgSetupStepIndex(step string) int {
	for i, s := range OrgSetupSteps {
		if s == step {
			return i
		}
	}
	return -1
}

// OrgSetupStep is the furthest step of organization setup reached so far.
func (q *Queries) OrgSetupStep(ctx context.Context) (string, error) {
	var step string
	err := q.queryRow(ctx, `SELECT org_setup_step FROM club_settings WHERE id=1`).Scan(&step)
	return step, err
}

// AdvanceOrgSetupStep records step when it is further than the one stored; the stored step
// never moves back. It returns the step now stored.
func (q *Queries) AdvanceOrgSetupStep(ctx context.Context, step string) (string, error) {
	cur, err := q.OrgSetupStep(ctx)
	if err != nil {
		return "", err
	}
	if OrgSetupStepIndex(step) <= OrgSetupStepIndex(cur) {
		return cur, nil
	}
	return step, q.Exec(ctx, `UPDATE club_settings SET org_setup_step=? WHERE id=1`, step)
}
func (q *Queries) TimezonePref(ctx context.Context, userID string) (TimezonePref, error) {
	p := TimezonePref{Mode: "club"}
	err := q.q.QueryRowContext(ctx, `SELECT timezone_mode,timezone FROM user_prefs WHERE user_id=?`, userID).Scan(&p.Mode, &p.Zone)
	if errors.Is(notFound(err), ErrNotFound) {
		return p, nil
	}
	return p, err
}
func (q *Queries) SaveTimezonePref(ctx context.Context, userID string, p TimezonePref, now int64) error {
	return q.Exec(ctx, `INSERT INTO user_prefs(user_id,widget_layout,updated_at,timezone_mode,timezone) VALUES(?,'[]',?,?,?) ON CONFLICT(user_id) DO UPDATE SET timezone_mode=excluded.timezone_mode,timezone=excluded.timezone,updated_at=excluded.updated_at`, userID, now, p.Mode, p.Zone)
}

// EffectiveTimezone falls back to the club location until an automatic zone is detected.
func (q *Queries) EffectiveTimezone(ctx context.Context, userID string) (*time.Location, error) {
	s, err := q.ClubSettings(ctx)
	if err != nil {
		return nil, err
	}
	p, err := q.TimezonePref(ctx, userID)
	if err != nil {
		return nil, err
	}
	zone := s.ClubTimezone
	if p.Mode != "club" && p.Zone != "" {
		zone = p.Zone
	}
	return time.LoadLocation(zone)
}
