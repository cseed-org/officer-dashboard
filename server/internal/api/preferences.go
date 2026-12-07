package api

import (
	"encoding/json"
	"errors"

	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Keep defaults aligned with the web widget registry (web/src/ui/widgets/registry.ts). Unknown
// IDs remain valid so later feature Panes can register widgets without a database migration.
// Sizes are W×H Home grid blocks; the Links default uses a compact two-block footprint.
var defaultWidgets = []store.WidgetPlacement{
	{ID: "links", Size: "2x1"},
	{ID: "kpi-upcoming", Size: "1x1"},
	{ID: "kpi-checkin", Size: "1x1"},
	{ID: "kpi-reflection", Size: "1x1"},
	{ID: "kpi-budget", Size: "1x1"},
	{ID: "kpi-pending", Size: "1x1"},
	{ID: "web-analytics", Size: "1x1"},
	{ID: "calendar", Size: "4x2"},
	{ID: "recent-events", Size: "2x2"},
	{ID: "budget", Size: "2x2"},
	{ID: "my-action", Size: "2x1"},
	{ID: "activity", Size: "2x1"},
}

// widgetSizes lists V0.4 block sizes, then the V0.3 S/M/L sizes. Layouts saved before V0.4 keep
// S/M/L until Home automatically saves the converted layout on load; an old open tab
// can still save.
var widgetSizes = []string{"1x1", "2x1", "1x2", "2x2", "4x1", "4x2", "S", "M", "L"}

// Left nav sidebar width limits in px (keep in step with web/src/lib/sidebar.ts).
const minSidebarWidth, maxSidebarWidth = 64, 320

func (c *Ctx) prefsGet() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	return c.writePrefs(u.ID)
}
func (c *Ctx) writePrefs(userID string) error {
	q, ctx := c.S.db.Read(), c.Context()
	raw, err := q.WidgetLayout(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		b, _ := json.Marshal(defaultWidgets)
		raw = string(b)
	} else if err != nil {
		return err
	}
	pref, err := q.TimezonePref(ctx, userID)
	if err != nil {
		return err
	}
	zone, err := q.EffectiveTimezone(ctx, userID)
	if err != nil {
		return err
	}
	tutorialSeen, err := q.DashboardTutorialSeen(ctx, userID)
	if err != nil {
		return err
	}
	sidebarWidth, err := q.SidebarWidth(ctx, userID)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"sidebarWidth": sidebarWidth, "dashboardTutorialSeen": tutorialSeen, "widgetLayout": json.RawMessage(raw), "timezoneMode": pref.Mode, "timezone": pref.Zone, "effectiveTimezone": zone.String()})
	return nil
}
func (c *Ctx) prefsPut() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	layout := []store.WidgetPlacement{}
	seen := map[string]bool{}
	var hasLayout bool
	var tutorialSeen validate.Field[bool]
	var mode, zone validate.Field[string]
	var sidebarWidth validate.Field[int64]
	if err := c.jsonBody(func(r *validate.Reader) {
		tutorialSeen = r.BoolField("dashboardTutorialSeen")
		hasLayout = r.Has("widgetLayout")
		r.Objects("widgetLayout", false, 50, func(_ int, sub *validate.Reader) {
			id := sub.Str("id", validate.S{Req: true, Min: 1, Max: 64}).V
			size := sub.Str("size", validate.S{Req: true, Enum: widgetSizes}).V
			if seen[id] {
				r.Issues.Add("widgetLayout", "Widget IDs must be unique")
			}
			seen[id] = true
			layout = append(layout, store.WidgetPlacement{ID: id, Size: size})
		})
		sidebarWidth = r.Int("sidebarWidth", validate.I{Min: validate.Lo(0)})
		if sidebarWidth.Set && sidebarWidth.V != 0 && (sidebarWidth.V < minSidebarWidth || sidebarWidth.V > maxSidebarWidth) {
			r.Issues.Add("sidebarWidth", "Sidebar width must be 0 (default) or 64 to 320 px")
		}
		mode = r.Str("timezoneMode", validate.S{Enum: []string{"auto", "club", "manual"}})
		zone = r.Str("timezone", validate.S{Max: 100})
		if zone.Set && zone.V != "" && !validTimezone(zone.V) {
			r.Issues.Add("timezone", "Choose an IANA time zone")
		}
		if mode.Set && mode.V == "manual" && (!zone.Set || zone.V == "") {
			r.Issues.Add("timezone", "Choose a manual time zone")
		}
		if zone.Set && !mode.Set {
			r.Issues.Add("timezoneMode", "Specify the time zone mode")
		}
		if !hasLayout && !mode.Set && !tutorialSeen.Set && !sidebarWidth.Set {
			r.Issues.AddForm("No preferences supplied")
		}
	}); err != nil {
		return err
	}
	ctx := c.Context()
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		before, e := q.WidgetLayout(ctx, u.ID)
		if e != nil && !errors.Is(e, store.ErrNotFound) {
			return e
		}
		prior, e := q.TimezonePref(ctx, u.ID)
		if e != nil {
			return e
		}
		// A timezone-only update must retain the registry's default widget layout.
		if hasLayout || before == "" {
			widgets := layout
			if !hasLayout {
				widgets = defaultWidgets
			}
			raw, _ := json.Marshal(widgets)
			if err := q.SaveWidgetLayout(ctx, u.ID, string(raw), c.S.nowMs()); err != nil {
				return err
			}
		}
		if tutorialSeen.Set {
			if err := q.SaveDashboardTutorialSeen(ctx, u.ID, tutorialSeen.V); err != nil {
				return err
			}
		}
		if sidebarWidth.Set {
			if err := q.SaveSidebarWidth(ctx, u.ID, sidebarWidth.V); err != nil {
				return err
			}
		}
		// Resizing the sidebar is cosmetic; it is not worth an audit row per drag.
		if sidebarWidth.Set && !hasLayout && !mode.Set && !tutorialSeen.Set {
			return nil
		}
		after := prior
		if mode.Set {
			after = store.TimezonePref{Mode: mode.V, Zone: zone.V}
			if err := q.SaveTimezonePref(ctx, u.ID, after, c.S.nowMs()); err != nil {
				return err
			}
		}
		saved, err := q.WidgetLayout(ctx, u.ID)
		if err != nil {
			return err
		}
		var priorLayout any
		if before != "" {
			priorLayout = json.RawMessage(before)
		}
		return c.audit(ctx, q, "prefs.updated", "user_prefs", u.ID, map[string]any{"widgetLayout": priorLayout, "timezone": prior}, map[string]any{"widgetLayout": json.RawMessage(saved), "timezone": after})
	})
	if err != nil {
		return err
	}
	return c.writePrefs(u.ID)
}

// meStats serves the signed-in user's own hosting numbers (Settings stat tiles).
func (c *Ctx) meStats() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	s, err := c.S.db.Read().MyHostingStats(c.Context(), u.ID, c.S.now().UnixMilli())
	if err != nil {
		return err
	}
	out := map[string]any{"eventsHosted": s.EventsHosted, "attendees": s.Attendees, "lastEvent": nil}
	if s.LastEvent != nil {
		out["lastEvent"] = map[string]any{"id": s.LastEvent.ID, "name": s.LastEvent.Name, "startsAt": s.LastEvent.StartsAt}
	}
	writeJSON(c.W, 200, out)
	return nil
}
