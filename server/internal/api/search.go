package api

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

type searchResult struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Href     string `json:"href"`
}

var kindOrder = map[string]int{"event": 0, "request": 1, "user": 2, "account": 3, "contact": 4, "meeting": 5}

// search is the sidebar search: GET /api/search?q=&limit=. Everyone signed in finds events,
// contacts, submitted purchase requests and their own drafts. Each other kind follows the
// permission that guards it elsewhere: other officers' drafts and chart-of-accounts rows
// need Approve purchases; people need Edit officers or Deactivate accounts, as the admin
// user list. Owners hold every permission. Meeting notes show to whoever may read them, never to an agent.
func (c *Ctx) search() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	var text string
	var limit int64
	if err := c.query(func(r *validate.Reader) {
		text = r.Str("q", validate.S{Req: true, Trim: true, Min: 1, Max: 100}).V
		limit = r.Int("limit", validate.I{Min: validate.Lo(1), Max: validate.Lo(50), HasDef: true, Def: 20}).V
	}); err != nil {
		return err
	}
	hits, err := c.S.db.Read().Search(c.Context(), text, int(limit), store.SearchScope{
		ViewerID:  u.ID,
		AllDrafts: c.has(auth.ApprovePurchases),
		People:    c.has(auth.EditOfficers) || c.has(auth.DeactivateAccounts),
		Accounts:  c.has(auth.ApprovePurchases),
		Meetings:  c.Agent == "",
	})
	if err != nil {
		return err
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.Score != b.Score {
			return a.Score < b.Score
		}
		if kindOrder[a.Kind] != kindOrder[b.Kind] {
			return kindOrder[a.Kind] < kindOrder[b.Kind]
		}
		return a.Sort > b.Sort
	})
	if len(hits) > int(limit) {
		hits = hits[:limit]
	}
	out := make([]searchResult, 0, len(hits))
	// One zone lookup per request, only when an event is in the results.
	zone := sync.OnceValue(func() *time.Location { return c.S.effectiveZone(c.Context(), c.User.ID) })
	for _, h := range hits {
		r := searchResult{Kind: h.Kind, ID: h.ID}
		switch h.Kind {
		case "contact":
			r.Title, r.Href = h.Primary, "/contacts?person="+h.ID
			r.Subtitle = joinNonEmpty(" · ", h.A, h.B, h.C)
		case "event":
			r.Title, r.Href = h.Primary, "/events?id="+h.ID
			day := eventDay(h.A, zone())
			if from, to, ok := strings.Cut(h.C, "|"); ok && h.A == "" {
				day = "Tentative " + from + " – " + to
			}
			r.Subtitle = joinNonEmpty(" · ", day, h.B)
		case "meeting":
			r.Title, r.Href = h.Primary, "/meeting-notes?id="+h.ID
			r.Subtitle = joinNonEmpty(" · ", time.UnixMilli(h.Sort).In(zone()).Format("2006-01-02"), map[string]string{store.MeetingDraft: "Draft", store.MeetingPrivate: "Private"}[h.A])
		case "request":
			r.Title, r.Href = h.Primary, "/finance?id="+h.ID
			r.Subtitle = joinNonEmpty(" · ", h.A, h.B, h.C)
		case "user":
			r.Title, r.Href = h.Primary, "/officers?person="+h.ID
			r.Subtitle = joinNonEmpty(" · ", h.A, h.C)
		case "account":
			r.Title, r.Href = fmt.Sprintf("%s %s", h.A, h.Primary), "/finance?tab=reports&report=trial-balance"
			r.Subtitle = strings.ReplaceAll(h.B, "_", " ")
		}
		out = append(out, r)
	}
	writeJSON(c.W, 200, map[string]any{"results": out})
	return nil
}

func eventDay(startsAt string, zone *time.Location) string {
	t, err := luma.ParseInstant(startsAt)
	if err != nil {
		return ""
	}
	return t.In(zone).Format("2006-01-02")
}

func joinNonEmpty(sep string, parts ...string) string {
	var keep []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, sep)
}
