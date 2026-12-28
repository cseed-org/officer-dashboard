package api

import (
	"net/url"
	"time"

	"officerdashboard/internal/auth"
)

// officerActivity serves a person drawer's hero stats and recent activity for one officer:
// events they host, design requests they requested or design, and purchase requests they
// submitted. Every officer can already see these rows on the Events, Design and Finance pages;
// ex-officers need Edit officers, like GET /api/officers/{id}.
func (c *Ctx) officerActivity() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx, id := c.Context(), c.R.PathValue("id")
	q := c.S.db.Read()
	if _, err := visibleOfficer(ctx, q, id, c.has(auth.EditOfficers)); err != nil {
		return err
	}
	s, items, err := q.PersonActivity(ctx, id, c.S.now().UnixMilli(), 8)
	if err != nil {
		return err
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		href := ""
		switch it.Kind {
		case "event":
			href = "/events?id=" + url.QueryEscape(it.ID)
		case "design":
			href = "/design?id=" + url.QueryEscape(it.ID)
		case "purchase":
			href = "/finance?id=" + url.QueryEscape(it.ID)
		}
		// A tentative event follows EventListItem: "at" is "" and the range is set.
		at := it.At.UTC().Format(time.RFC3339)
		if it.TentativeFrom != nil {
			at = ""
		}
		out = append(out, map[string]any{"kind": it.Kind, "id": it.ID, "title": it.Title, "status": it.Status, "role": nilIfEmpty(it.Role), "at": at, "tentativeFrom": it.TentativeFrom, "tentativeTo": it.TentativeTo, "href": href})
	}
	body := map[string]any{
		"stats": map[string]any{"eventsHosted": s.EventsHosted, "openDesign": s.OpenDesign, "openPurchases": s.OpenPurchases},
		"items": out,
	}
	if c.Agent == "" && c.has(auth.EditOfficers) && c.has(auth.DeactivateAccounts) {
		if body["stopsBots"], err = c.S.botsStoppedWith(ctx, q, id); err != nil {
			return err
		}
	}
	writeJSON(c.W, 200, body)
	return nil
}
