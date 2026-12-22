package store

import (
	"context"
	"time"
)

// WidgetPlacement is ordered in the layout array; size is W×H blocks ("2x2"), or a V0.3 S/M/L.
type WidgetPlacement struct {
	ID   string `json:"id"`
	Size string `json:"size"`
}

// UserPrefs are somebody's preferences, or the defaults while they saved none.
type UserPrefs struct {
	TimezonePref
	WidgetLayout string // empty while they saved none
	TutorialSeen bool   // they finished or skipped the current tour; an older one doesn't count
	SidebarWidth int64  // of the left nav, in px; 0 means they never resized it
	// Effective is their zone: the club's, until they choose one or an automatic one is detected.
	Effective *time.Location
}

func (q *Queries) UserPrefs(ctx context.Context, userID string) (UserPrefs, error) {
	var p UserPrefs
	var tour int64
	var zone string
	err := q.queryRow(ctx, `SELECT coalesce(widget_layout,''),coalesce(timezone_mode,'club'),coalesce(timezone,''),coalesce(tour_version,0),coalesce(sidebar_width,0),
		CASE WHEN timezone_mode<>'club' AND timezone<>'' THEN timezone ELSE club_timezone END
		FROM club_settings LEFT JOIN user_prefs ON user_id=? WHERE id=1`, userID).Scan(&p.WidgetLayout, &p.Mode, &p.Zone, &tour, &p.SidebarWidth, &zone)
	if err != nil {
		return p, err
	}
	p.TutorialSeen = tour >= TourVersion
	p.Effective, err = time.LoadLocation(zone)
	return p, err
}
func (q *Queries) WidgetLayout(ctx context.Context, userID string) (string, error) {
	var layout string
	err := q.q.QueryRowContext(ctx, `SELECT widget_layout FROM user_prefs WHERE user_id=?`, userID).Scan(&layout)
	return layout, notFound(err)
}
func (q *Queries) SaveWidgetLayout(ctx context.Context, userID, layout string, now int64) error {
	return q.Exec(ctx, `INSERT INTO user_prefs(user_id,widget_layout,updated_at) VALUES(?,?,?) ON CONFLICT(user_id) DO UPDATE SET widget_layout=excluded.widget_layout,updated_at=excluded.updated_at`, userID, layout, now)
}

// TourVersion is the current dashboard tour. Bump it to show everyone a new one, once.
const TourVersion = 2

func (q *Queries) SaveDashboardTutorialSeen(ctx context.Context, userID string, seen bool) error {
	version := 0
	if seen {
		version = TourVersion
	}
	return q.Exec(ctx, `UPDATE user_prefs SET tour_version=?,dashboard_tutorial_seen=? WHERE user_id=?`, version, seen, userID)
}
func (q *Queries) SaveSidebarWidth(ctx context.Context, userID string, w int64) error {
	return q.Exec(ctx, `UPDATE user_prefs SET sidebar_width=? WHERE user_id=?`, w, userID)
}
