package store

import "context"

// WidgetPlacement is ordered in the layout array; size is W×H blocks ("2x2"), or a V0.3 S/M/L.
type WidgetPlacement struct {
	ID   string `json:"id"`
	Size string `json:"size"`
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

// DashboardTutorialSeen says whether they finished or skipped the current tour; an older one doesn't count.
func (q *Queries) DashboardTutorialSeen(ctx context.Context, userID string) (bool, error) {
	var version int64
	err := q.q.QueryRowContext(ctx, `SELECT tour_version FROM user_prefs WHERE user_id=?`, userID).Scan(&version)
	if notFound(err) == ErrNotFound {
		return false, nil
	}
	return version >= TourVersion, err
}
func (q *Queries) SaveDashboardTutorialSeen(ctx context.Context, userID string, seen bool) error {
	version := 0
	if seen {
		version = TourVersion
	}
	return q.Exec(ctx, `UPDATE user_prefs SET tour_version=?,dashboard_tutorial_seen=? WHERE user_id=?`, version, seen, userID)
}

// SidebarWidth is the user's saved left-nav width in px; 0 means they never resized it.
func (q *Queries) SidebarWidth(ctx context.Context, userID string) (int64, error) {
	var w int64
	err := q.q.QueryRowContext(ctx, `SELECT sidebar_width FROM user_prefs WHERE user_id=?`, userID).Scan(&w)
	if notFound(err) == ErrNotFound {
		return 0, nil
	}
	return w, err
}
func (q *Queries) SaveSidebarWidth(ctx context.Context, userID string, w int64) error {
	return q.Exec(ctx, `UPDATE user_prefs SET sidebar_width=? WHERE user_id=?`, w, userID)
}
