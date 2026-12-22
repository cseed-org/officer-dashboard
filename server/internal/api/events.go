package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/files"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/notion"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

const csvMaxBytes = 5 * 1024 * 1024

// Event list DTOs use people and teams, without the finance catalog or full event history.
func loadEventCatalog(ctx context.Context, q *store.Queries) (*catalog, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	teams, err := q.Subteams(ctx)
	if err != nil {
		return nil, err
	}
	cat := &catalog{users: make(map[string]*store.User, len(users)), teamByID: make(map[string]*store.Subteam, len(teams))}
	for i := range users {
		cat.users[users[i].ID] = &users[i]
	}
	for i := range teams {
		cat.teamByID[teams[i].ID] = &teams[i]
	}
	return cat, nil
}

func (c *Ctx) eventsList() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var when string
	var qtext, from, to validate.Field[string]
	var cursor string
	var limit int
	if err := c.query(func(r *validate.Reader) {
		cursor, limit = pageQuery(r)
		when = r.Str("when", validate.S{Enum: []string{"upcoming", "past", "all"}, HasDef: true, Default: "all"}).V
		qtext = r.Str("q", validate.S{Max: 100})
		from = r.Str("from", validate.S{Format: "date"})
		to = r.Str("to", validate.S{Format: "date"})
	}); err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	cat, err := loadEventCatalog(ctx, q)
	if err != nil {
		return err
	}
	f := store.EventFilter{When: when, Search: qtext.V, Limit: limit + 1, Now: c.S.now()}
	if from.V != "" || to.V != "" {
		zone := c.S.effectiveZone(ctx, c.User.ID)
		if from.V != "" {
			day, _ := time.ParseInLocation("2006-01-02", from.V, zone)
			f.From = &day
		}
		if to.V != "" {
			day, _ := time.ParseInLocation("2006-01-02", to.V, zone)
			end := day.AddDate(0, 0, 1)
			f.To = &end
		}
	}
	if cursor != "" {
		f.CursorMs, f.CursorID, err = parseCursor(cursor)
		if err != nil || cursorKey(f.CursorMs, f.CursorID) != cursor {
			// Preserve the lexical cursors older clients could send. Canonical cursors
			// use the indexed tuple comparison.
			f.CursorRaw = cursor
		} else {
			f.HasCursor = true
		}
	}
	rows, err := q.EventPage(ctx, f)
	if err != nil {
		return err
	}
	p := page[EventListItem]{Items: []EventListItem{}}
	if len(rows) > limit {
		last := eventKey(rows[limit-1])
		p.NextCursor = &last
		rows = rows[:limit]
	}
	ids := make([]string, 0, len(rows))
	for _, e := range rows {
		ids = append(ids, e.ID)
	}
	counts, err := q.EventCounts(ctx, "", ids)
	if err != nil {
		return err
	}
	hosts, err := q.EventHostsFor(ctx, ids)
	if err != nil {
		return err
	}
	if err := cat.loadFormer(ctx, q); err != nil {
		return err
	}
	for _, e := range rows {
		p.Items = append(p.Items, eventItem(cat, e, counts[e.ID], hosts[e.ID]))
	}
	writeJSON(c.W, 200, p)
	return nil
}

type eventInput struct {
	TentativeFrom validate.Field[string]
	TentativeTo   validate.Field[string]
	Name          validate.Field[string]
	StartsAt      validate.Field[string]
	EndsAt        validate.Field[string]
	Location      validate.Field[string]
	URL           validate.Field[string]
	LumaID        validate.Field[string]
	HostUserID    validate.Field[string]
	Status        validate.Field[string]
	Description   validate.Field[string]
	Capacity      validate.Field[int64]
	HostSubteamID validate.Field[string]
	LumaURL       validate.Field[string]
	DesignNeed    validate.Field[string]
	NoLuma        validate.Field[bool]
	Hosts         hostInput
}

func readEvent(r *validate.Reader, create bool) eventInput {
	in := eventInput{
		Name:          r.Str("name", validate.S{Req: create, Trim: true, Min: 1, Max: 200}),
		StartsAt:      r.Str("startsAt", validate.S{Null: true, Format: "datetime"}),
		TentativeFrom: r.Str("tentativeFrom", validate.S{Null: true, Format: "date"}),
		TentativeTo:   r.Str("tentativeTo", validate.S{Null: true, Format: "date"}),
		EndsAt:        r.Str("endsAt", validate.S{Null: true, Format: "datetime"}),
		Location:      r.Str("location", validate.S{Null: true, Max: 200}),
		URL:           r.Str("url", validate.S{Null: true, Format: "url"}),
		LumaID:        r.Str("lumaId", validate.S{Null: true, Max: 100}),
		HostUserID:    r.Str("hostUserId", validate.S{Null: true, Min: 1, Max: 64}),
		Status:        r.Str("status", validate.S{Enum: store.EventStatuses, HasDef: create, Default: "draft"}),
		Description:   r.Str("description", validate.S{Null: true, Max: 5000}),
		Capacity:      r.Int("capacity", validate.I{Null: true, Min: validate.Lo(1), Max: validate.Lo(100000)}),
		HostSubteamID: r.Str("hostSubteamId", validate.S{Null: true, Min: 1, Max: 64}),
		LumaURL:       r.Str("lumaUrl", validate.S{Null: true, Max: 300}),
		DesignNeed:    r.Str("designNeed", validate.S{Enum: store.DesignNeeds, HasDef: create, Default: "unknown"}),
		NoLuma:        r.BoolField("noLuma"),
		Hosts:         readHosts(r),
	}
	if in.HostUserID.Set && in.HostUserID.Null {
		r.Issues.Add("hostUserId", leadRequired)
	}
	// D-48: a new event needs a host team, and no change may clear them. An older client's
	// hostSubteamId alone counts.
	clearsTeams := (in.Hosts.TeamsSet && len(in.Hosts.Teams) == 0) || (!in.Hosts.TeamsSet && in.HostSubteamID.Set && in.HostSubteamID.Null)
	if clearsTeams || (create && !in.Hosts.TeamsSet && !in.HostSubteamID.Has()) {
		r.Issues.Add("hostTeamIds", teamRequired)
	}
	if in.LumaURL.Has() {
		if norm, err := luma.NormalizeEventURL(in.LumaURL.V); err != nil {
			r.Issues.Add("lumaUrl", err.Error())
		} else {
			in.LumaURL.V = norm
		}
	}
	return in
}

// statusOnly reports a change of status alone (publish, cancel, complete). D-53: it needs no
// lead or host team, so events a Luma ingest or CSV import created without them can still
// change state.
func (in eventInput) statusOnly() bool {
	others := []bool{in.TentativeFrom.Set, in.TentativeTo.Set, in.Name.Set, in.StartsAt.Set, in.EndsAt.Set, in.Location.Set, in.URL.Set, in.LumaID.Set,
		in.HostUserID.Set, in.Description.Set, in.Capacity.Set, in.HostSubteamID.Set, in.LumaURL.Set, in.DesignNeed.Set, in.NoLuma.Set, in.Hosts.TeamsSet, in.Hosts.OfficersSet}
	return in.Status.Set && !slices.Contains(others, true)
}

func endsBeforeStarts(starts, ends string) bool {
	a, err1 := luma.ParseInstant(starts)
	b, err2 := luma.ParseInstant(ends)
	return err1 == nil && err2 == nil && b.Before(a)
}

// refsOK checks the host user, the host subteam, and that no other event links the Luma page.
func (c *Ctx) refsOK(ctx context.Context, w *store.Queries, cat *catalog, in eventInput, eventID string) error {
	if in.HostUserID.Has() {
		// Re-sending the event's current host is fine even after they were deactivated, so
		// others can still edit or cancel an event whose host left (the editor always sends it).
		unchanged := false
		if eventID != "" {
			if cur, err := w.EventByID(ctx, eventID); err == nil && cur.HostUserID != nil && *cur.HostUserID == in.HostUserID.V {
				unchanged = true
			}
		}
		if u := cat.users[in.HostUserID.V]; !unchanged && (u == nil || !u.Active) {
			return badRequest("Invalid host")
		}
	}
	if in.HostSubteamID.Has() && cat.teamByID[in.HostSubteamID.V] == nil {
		return badRequest("Invalid host subteam")
	}
	if in.LumaURL.Has() {
		other, err := w.EventByLumaURL(ctx, in.LumaURL.V)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if other != nil && other.ID != eventID {
			return conflict("That Luma page is already linked to " + other.Name)
		}
	}
	return nil
}

func ptrIf(f validate.Field[string]) *string {
	if !f.Has() {
		return nil
	}
	v := f.V
	return &v
}

func intPtrIf(f validate.Field[int64]) *int64 {
	if !f.Set || f.Null {
		return nil
	}
	v := f.V
	return &v
}

func notionEvent(e *store.Event) notion.Event {
	return notion.Event{ID: e.ID, Name: e.Name, StartsAt: e.StartsAt, EndsAt: e.EndsAt, Location: e.Location, Description: e.Description, LumaURL: e.LumaURL}
}

func (c *Ctx) eventCreate() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var in eventInput
	if err := c.jsonBody(func(r *validate.Reader) { in = readEvent(r, true) }); err != nil {
		return err
	}
	if in.StartsAt.V == "" && (in.TentativeFrom.V == "" || in.TentativeTo.V < in.TentativeFrom.V) {
		return badRequest("Set startsAt or an inclusive tentative date range")
	}
	if in.StartsAt.V == "" {
		in.EndsAt = validate.Field[string]{Set: true, Null: true}
	} else {
		in.TentativeFrom = validate.Field[string]{}
		in.TentativeTo = validate.Field[string]{}
	}
	if !in.HostUserID.Set && c.User != nil {
		// Whoever creates an event leads it unless they pick someone else.
		in.HostUserID = validate.Field[string]{Set: true, V: c.User.ID}
	}
	ctx := c.Context()
	id := auth.UUID()
	var out EventListItem
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		cat, err := loadCatalog(ctx, w, false)
		if err != nil {
			return err
		}
		if err := c.refsOK(ctx, w, cat, in, id); err != nil {
			return err
		}
		if msg, err := c.S.luma.CheckSave(ctx, w, id, lumasync.SaveCheck{Create: true, NoLuma: boolIf(in.NoLuma), LumaURL: in.LumaURL.V}); err != nil {
			return err
		} else if msg != "" {
			return fieldIssue("lumaUrl", msg)
		}
		teams, officers := planHosts(in, nil, ptrIf(in.HostUserID))
		if err := hostsOK(cat, teams, officers, nil); err != nil {
			return err
		}
		if in.EndsAt.Has() && endsBeforeStarts(in.StartsAt.V, in.EndsAt.V) {
			return badRequest("Event ends before it starts")
		}
		if in.DesignNeed.V == "not_needed" && !canSkipDesign(c.User, c.hasIn(w, auth.HandlesDesign), ptrIf(in.HostUserID)) {
			return forbidden(skipDesignDenied)
		}
		now := store.Ms(c.S.nowMs())
		e := store.Event{ID: id, Name: in.Name.V, TentativeFrom: ptrIf(in.TentativeFrom), TentativeTo: ptrIf(in.TentativeTo), StartsAt: in.StartsAt.V, EndsAt: ptrIf(in.EndsAt), Location: ptrIf(in.Location), URL: ptrIf(in.URL),
			LumaID: ptrIf(in.LumaID), HostUserID: ptrIf(in.HostUserID), Status: in.Status.V, Description: ptrIf(in.Description), Capacity: intPtrIf(in.Capacity),
			HostSubteamID: ptrIf(in.HostSubteamID), LumaURL: ptrIf(in.LumaURL), DesignNeed: in.DesignNeed.V, CreatedAt: now, UpdatedAt: now}
		// TODO(notion): the stub only hands back a placeholder link. A real client must not
		// call Notion inside this transaction; queue the draft and store the link afterwards.
		if page, err := c.S.cfg.Notion.DraftEventPage(ctx, notionEvent(&e)); err != nil {
			c.S.log.Warn("notion draft failed", "event", id, "err", err)
		} else if page.URL != "" {
			u := page.URL
			e.NotionURL = &u
		}
		if err := w.InsertEvent(ctx, e); err != nil {
			return err
		}
		hosts, err := saveHosts(ctx, w, id, teams, officers, int64(now))
		if err != nil {
			return err
		}
		if len(teams) > 0 {
			e.HostSubteamID = &teams[0]
		}
		if err := c.S.luma.Saved(ctx, w, id, boolIf(in.NoLuma)); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "event.created", "event", id, nil, hostSnapshot(eventSnapshot(&e), hosts)); err != nil {
			return err
		}
		if err := c.S.projectOrgEvent(ctx, w, id); err != nil {
			return err
		}
		items, err := c.S.eventItems(ctx, w, cat, []store.Event{e}, id)
		if err != nil {
			return err
		}
		out = items[0]
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	c.S.luma.Kick()
	writeJSON(c.W, 200, map[string]any{"event": out})
	return nil
}

// boolIf is a set (non-null) boolean field, or nil.
func boolIf(f validate.Field[bool]) *bool {
	if !f.Set {
		return nil
	}
	return &f.V
}

func (c *Ctx) eventUpdate() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var in eventInput
	if err := c.jsonBody(func(r *validate.Reader) { in = readEvent(r, false) }); err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	var out EventListItem
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		e, err := w.EventByID(ctx, id)
		if err != nil {
			return err
		}
		cat, err := loadCatalog(ctx, w, false)
		if err != nil {
			return err
		}
		if err := c.refsOK(ctx, w, cat, in, id); err != nil {
			return err
		}
		// Plus stays with the Luma event it is linked to, so another link would do nothing.
		if in.LumaURL.Has() && (e.LumaURL == nil || in.LumaURL.V != *e.LumaURL) {
			if v, err := c.S.luma.View(ctx, w, e); err != nil {
				return err
			} else if v.Plan == lumasync.PlanPlus && v.LumaEventID != nil {
				return fieldIssue("lumaUrl", "Luma Plus already keeps this event on Luma, so its link can't be changed")
			}
		}
		curHosts, err := currentHosts(ctx, w, id)
		if err != nil {
			return err
		}
		lead := e.HostUserID
		if in.HostUserID.Has() {
			lead = &in.HostUserID.V
		}
		// D-39 and D-48: an event saved before leads or required host teams, or made by a Luma
		// ingest or CSV import, may have neither; any change but its status must pick them (D-53).
		statusOnly := in.statusOnly()
		if lead == nil && !statusOnly {
			return leadMissing()
		}
		teams, officers := planHosts(in, curHosts, lead)
		if len(teams) == 0 && !statusOnly {
			return teamMissing()
		}
		if err := hostsOK(cat, teams, officers, curHosts); err != nil {
			return err
		}
		if (in.Hosts.TeamsSet || in.HostSubteamID.Set) && len(teams) > 0 {
			// hostSubteamId is the first host team, whatever a body that names both says.
			in.HostSubteamID = validate.Field[string]{Set: true, V: teams[0]}
		}
		startsAt, endsAt := e.StartsAt, e.EndsAt
		if in.StartsAt.Has() {
			startsAt = in.StartsAt.V
		}
		if in.EndsAt.Set {
			endsAt = ptrIf(in.EndsAt)
		}
		if endsAt != nil && endsBeforeStarts(startsAt, *endsAt) {
			return badRequest("Event ends before it starts")
		}
		// Once an event has a host, only that host or an Organization settings holder hands it to someone else;
		// otherwise any officer could make themselves host and then rule out design.
		// Clearing the host (null) counts as a change too.
		if in.HostUserID.Set && e.HostUserID != nil && (in.HostUserID.Null || in.HostUserID.V != *e.HostUserID) && !canSkipDesign(c.User, c.hasIn(w, auth.OrganizationSettings), e.HostUserID) {
			return forbidden("Only the current host or someone with Organization settings can change the host")
		}
		// Ruling an event out of design is the host's call (the host as it was) or a Handles design requests holder's.
		if in.DesignNeed.V == "not_needed" && e.DesignNeed != "not_needed" && !canSkipDesign(c.User, c.hasIn(w, auth.HandlesDesign), e.HostUserID) {
			return forbidden(skipDesignDenied)
		}
		tf, tt := e.TentativeFrom, e.TentativeTo
		if in.TentativeFrom.Set {
			tf = ptrIf(in.TentativeFrom)
		}
		if in.TentativeTo.Set {
			tt = ptrIf(in.TentativeTo)
		}
		if in.StartsAt.Null {
			startsAt = ""
			in.EndsAt = validate.Field[string]{Set: true, Null: true}
		}
		if startsAt == "" && (tf == nil || tt == nil || *tt < *tf) {
			return badRequest("Set startsAt or an inclusive tentative range")
		}
		if startsAt != "" && !in.StartsAt.Has() && (in.TentativeFrom.Has() || in.TentativeTo.Has()) {
			return badRequest("This event has a date. Send startsAt null with the tentative range to replace it")
		}
		before := hostSnapshot(eventSnapshot(e), curHosts)
		patch := store.EventPatch{TentativeFrom: optOf(in.TentativeFrom), TentativeTo: optOf(in.TentativeTo), Name: optOf(in.Name), StartsAt: optOf(in.StartsAt), EndsAt: optOf(in.EndsAt), Location: optOf(in.Location),
			URL: optOf(in.URL), LumaID: optOf(in.LumaID), HostUserID: optOf(in.HostUserID), Status: optOf(in.Status), Description: optOf(in.Description),
			Capacity: optOf(in.Capacity), HostSubteamID: optOf(in.HostSubteamID), LumaURL: optOf(in.LumaURL), DesignNeed: optOf(in.DesignNeed)}
		if err := w.UpdateEvent(ctx, id, patch, c.S.nowMs()); err != nil {
			return err
		}
		if err := c.S.luma.Relinked(ctx, w, e); err != nil {
			return err
		}
		hosts := curHosts
		if !slices.Equal(teams, curHosts.Teams) || !slices.Equal(officers, curHosts.Officers) {
			if hosts, err = saveHosts(ctx, w, id, teams, officers, c.S.nowMs()); err != nil {
				return err
			}
		}
		if err := c.S.luma.Saved(ctx, w, id, boolIf(in.NoLuma)); err != nil {
			return err
		}
		updated, err := w.EventByID(ctx, id)
		if err != nil {
			return err
		}
		if err := c.audit(ctx, w, "event.updated", "event", id, before, hostSnapshot(eventSnapshot(updated), hosts)); err != nil {
			return err
		}
		if err := c.S.projectOrgEvent(ctx, w, id); err != nil {
			return err
		}
		items, err := c.S.eventItems(ctx, w, cat, []store.Event{*updated}, id)
		if err != nil {
			return err
		}
		out = items[0]
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	c.S.luma.Kick()
	writeJSON(c.W, 200, map[string]any{"event": out})
	return nil
}

func (c *Ctx) eventDelete() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		e, err := w.EventByID(ctx, id)
		if err != nil {
			return err // ErrNotFound answers 404; anything else stays a 500
		}
		n, err := w.EventRequestCount(ctx, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return conflict(fmt.Sprintf("%s has %d purchase request%s. Move them to another event before deleting it.", e.Name, n, map[bool]string{true: "", false: "s"}[n == 1]))
		}
		hosts, err := currentHosts(ctx, w, id)
		if err != nil {
			return err
		}
		before := hostSnapshot(eventSnapshot(e), hosts)
		if err := w.DeleteOrgSource(ctx, "event", id, c.S.nowMs()); err != nil {
			return err
		}
		if err := w.DeleteEvent(ctx, id); err != nil {
			return err
		}
		return c.audit(ctx, w, "event.deleted", "event", id, before, nil)
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// eventDesignRequest is a design request as its event's detail names it.
type eventDesignRequest struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Stage string `json:"stage"`
}

func (c *Ctx) eventDetail() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	e, err := q.EventByID(ctx, c.R.PathValue("id"))
	if err != nil {
		return err
	}
	cat, err := loadCatalog(ctx, q, false)
	if err != nil {
		return err
	}
	items, err := c.S.eventItems(ctx, q, cat, []store.Event{*e}, e.ID)
	if err != nil {
		return err
	}
	profiles, err := hostProfiles(ctx, q, cat, e)
	if err != nil {
		return err
	}
	lumaView, err := c.S.luma.View(ctx, q, e)
	if err != nil {
		return err
	}
	filter := store.RequestFilter{EventID: e.ID}
	if !c.has(auth.ApprovePurchases) {
		filter.DraftsOf = u.ID
	}
	reqs, err := q.Requests(ctx, filter)
	if err != nil {
		return err
	}
	list := []RequestListItem{}
	var spent int64
	for i := range reqs {
		it, err := requestItem(&reqs[i], cat)
		if err != nil {
			return err
		}
		list = append(list, it)
		if reqs[i].ActualTotalCents != nil {
			spent += *reqs[i].ActualTotalCents
		}
	}
	rows, err := q.EventDesignRequests(ctx, e.ID)
	if err != nil {
		return err
	}
	designs := []eventDesignRequest{}
	for _, d := range rows {
		designs = append(designs, eventDesignRequest{d.ID, d.Title, d.Stage})
	}
	writeJSON(c.W, 200, map[string]any{
		"event": EventDetail{EventListItem: items[0], URL: e.URL, Description: e.Description, UpdatedAt: isoMs(int64(e.UpdatedAt)),
			Notion: NotionLink{URL: e.NotionURL, Placeholder: e.NotionURL == nil || notion.IsPlaceholder(*e.NotionURL)}, HostProfiles: profiles, Luma: lumaView},
		"requests":       list,
		"spentCents":     spent,
		"designRequests": designs,
	})
	return nil
}

const coverMaxBytes = 5 * 1024 * 1024

var coverMIME = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp"}

func (c *Ctx) eventCoverPut() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	if _, err := c.S.db.Read().EventByID(ctx, id); err != nil {
		return err
	}
	c.R.Body = http.MaxBytesReader(c.W, c.R.Body, coverMaxBytes+1<<20)
	if err := c.R.ParseMultipartForm(8 << 20); err != nil {
		return badRequest("Expected multipart/form-data with an image file (maximum 5 MB)")
	}
	fhs := c.R.MultipartForm.File["file"]
	if len(fhs) == 0 {
		return badRequest("Image file required")
	}
	fh := fhs[0]
	mime := strings.ToLower(strings.TrimSpace(strings.SplitN(fh.Header.Get("Content-Type"), ";", 2)[0]))
	if _, ok := coverMIME[mime]; !ok {
		return badRequest("Cover must be a JPG, PNG or WebP image")
	}
	if fh.Size == 0 || fh.Size > coverMaxBytes {
		return badRequest("Cover must be at most 5 MB")
	}
	f, err := fh.Open()
	if err != nil {
		return badRequest("Image file required")
	}
	body, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		return badRequest("Image file required")
	}
	if err := files.CheckContent(mime, body); err != nil {
		return err
	}
	name := strings.TrimSpace(fh.Filename)
	if name == "" || len(name) > 200 {
		name = "cover" + coverMIME[mime]
	}
	var out EventListItem
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		e, err := w.EventByID(ctx, id)
		if err != nil {
			return err
		}
		now := c.S.nowMs()
		if err := w.PutEventCover(ctx, store.Cover{EventID: id, MimeType: mime, Bytes: body, Filename: name, UpdatedAt: now}); err != nil {
			return err
		}
		if err := w.UpdateEvent(ctx, id, store.EventPatch{}, now); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "event.cover_set", "event", id, map[string]any{"hasCover": e.CoverUpdatedAt != nil},
			map[string]any{"hasCover": true, "mimeType": mime, "sizeBytes": len(body), "filename": name}); err != nil {
			return err
		}
		if err := c.S.luma.Saved(ctx, w, id, nil); err != nil {
			return err
		}
		updated, err := w.EventByID(ctx, id)
		if err != nil {
			return err
		}
		cat, err := loadCatalog(ctx, w, false)
		if err != nil {
			return err
		}
		items, err := c.S.eventItems(ctx, w, cat, []store.Event{*updated}, id)
		if err != nil {
			return err
		}
		out = items[0]
		return nil
	})
	if err != nil {
		return err
	}
	c.S.luma.Kick()
	writeJSON(c.W, 200, map[string]any{"event": out})
	return nil
}

func (c *Ctx) eventCoverDelete() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	id := c.R.PathValue("id")
	var out EventListItem
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := w.EventByID(ctx, id); err != nil {
			return err
		}
		had, err := w.DeleteEventCover(ctx, id)
		if err != nil {
			return err
		}
		if had {
			if err := w.UpdateEvent(ctx, id, store.EventPatch{}, c.S.nowMs()); err != nil {
				return err
			}
			if err := c.audit(ctx, w, "event.cover_removed", "event", id, map[string]any{"hasCover": true}, map[string]any{"hasCover": false}); err != nil {
				return err
			}
		}
		updated, err := w.EventByID(ctx, id)
		if err != nil {
			return err
		}
		cat, err := loadCatalog(ctx, w, false)
		if err != nil {
			return err
		}
		items, err := c.S.eventItems(ctx, w, cat, []store.Event{*updated}, id)
		if err != nil {
			return err
		}
		out = items[0]
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"event": out})
	return nil
}

func (c *Ctx) eventCoverGet() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	cov, err := c.S.db.Read().EventCover(c.Context(), c.R.PathValue("id"))
	if err != nil {
		return err
	}
	h := c.W.Header()
	h.Set("Content-Type", cov.MimeType)
	h.Set("Content-Length", fmt.Sprint(len(cov.Bytes)))
	h.Set("Content-Disposition", "inline; filename*=UTF-8''"+encodeRFC5987(cov.Filename))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400")
	c.W.WriteHeader(200)
	_, _ = c.W.Write(cov.Bytes)
	return nil
}

func (c *Ctx) eventMetrics() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	e, err := q.EventByID(ctx, c.R.PathValue("id"))
	if err != nil {
		return err
	}
	guests, err := q.GuestsForChart(ctx, e.ID)
	if err != nil {
		return err
	}
	times, err := q.ReflectionTimes(ctx, e.ID)
	if err != nil {
		return err
	}
	counts, err := q.EventCounts(ctx, e.ID)
	if err != nil {
		return err
	}
	start, startErr := luma.ParseInstant(e.StartsAt)
	zone := c.S.effectiveZone(ctx, c.User.ID)
	registrations, responses := map[string]int{}, map[string]int{}
	for _, g := range guests {
		if g.RegisteredAt != nil && (startErr != nil || *g.RegisteredAt <= start.UnixMilli()) && luma.IsRegistered(g.ApprovalStatus, g.CheckedIn) {
			registrations[time.UnixMilli(*g.RegisteredAt).In(zone).Format("2006-01-02")]++
		}
	}
	for _, t := range times {
		responses[time.UnixMilli(t).In(zone).Format("2006-01-02")]++
	}
	type regDay struct {
		Date       string `json:"date"`
		Cumulative int    `json:"cumulative"`
	}
	type respDay struct {
		Date  string `json:"date"`
		Count int    `json:"count"`
	}
	regDays, respDays := []regDay{}, []respDay{}
	for _, d := range sortedKeys(registrations) {
		cum := 0
		if len(regDays) > 0 {
			cum = regDays[len(regDays)-1].Cumulative
		}
		regDays = append(regDays, regDay{d, cum + registrations[d]})
	}
	for _, d := range sortedKeys(responses) {
		respDays = append(respDays, respDay{d, responses[d]})
	}
	writeJSON(c.W, 200, map[string]any{"eventId": e.ID, "totals": eventCounts(counts[e.ID]), "registrationsByDay": regDays, "reflectionsByDay": respDays})
	return nil
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// errRollback aborts a write transaction on purpose (dry runs) after the result is captured.
var errRollback = errors.New("rollback")

// importResult is the ingest API's answer; a CSV import says more (csvImportResult).
type importResult struct {
	EventID string      `json:"eventId"`
	Rows    int         `json:"rows"`
	Created int         `json:"created"`
	Updated int         `json:"updated"`
	Skipped int         `json:"skipped"`
	Errors  []rowError  `json:"errors"`
	Metrics EventCounts `json:"metrics"`
}

type rowError struct {
	Row     int    `json:"row"`
	Message string `json:"message"`
}

func msOf(s *string) *int64 {
	if s == nil {
		return nil
	}
	t, err := luma.ParseInstant(*s)
	if err != nil {
		return nil
	}
	v := t.UnixMilli()
	return &v
}

// applyReflections upserts survey responses inside the caller's transaction and returns the
// created/updated counts.
func (c *Ctx) applyReflections(ctx context.Context, w *store.Queries, eventID string, reflections []store.ReflectionIn) (created, updated int, err error) {
	if len(reflections) == 0 {
		return 0, 0, nil
	}
	old, err := w.ExistingReflections(ctx, eventID)
	if err != nil {
		return 0, 0, err
	}
	for i := range reflections {
		if id, ok := old[reflections[i].Email]; ok {
			reflections[i].ID = id
			updated++
		} else {
			reflections[i].ID = auth.UUID()
			created++
		}
	}
	return created, updated, w.UpsertReflections(ctx, eventID, reflections, c.S.nowMs())
}

func (c *Ctx) eventsImport() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	r := c.R
	r.Body = http.MaxBytesReader(c.W, r.Body, csvMaxBytes+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return badRequest("Expected multipart/form-data with a CSV file")
	}
	rd := validate.FromValues(r.MultipartForm.Value)
	kind := rd.Str("kind", validate.S{Req: true, Enum: []string{"luma_guests", "reflections"}})
	eventID := rd.Str("eventId", validate.S{Min: 1, Max: 64})
	// The same limits as create/update (readEvent), so an import cannot store a name or id
	// the editor would reject.
	lumaEventID := rd.Str("lumaEventId", validate.S{Trim: true, Max: 100})
	eventName := rd.Str("eventName", validate.S{Trim: true, Min: 1, Max: 200})
	startsAt := rd.Str("eventStartsAt", validate.S{Format: "datetime"})
	dry := rd.Str("dryRun", validate.S{Enum: []string{"true", "false"}, HasDef: true, Default: "false"})
	if rd.Issues.Any() {
		return validationError(rd.Issues)
	}
	dryRun := dry.V == "true"
	var text string
	fhs := r.MultipartForm.File["file"]
	if len(fhs) == 0 || fhs[0].Size > csvMaxBytes {
		return badRequest("CSV file required (maximum 5 MB)")
	}
	f, err := fhs[0].Open()
	if err != nil {
		return badRequest("CSV file required (maximum 5 MB)")
	}
	var csv strings.Builder
	csv.Grow(int(fhs[0].Size))
	_, err = io.Copy(&csv, f)
	f.Close()
	if err != nil {
		return badRequest("CSV file required (maximum 5 MB)")
	}
	text = csv.String()
	if err := csvText(text); err != nil {
		return err
	}
	settings, err := c.S.db.Read().ClubSettings(c.Context())
	if err != nil {
		return err
	}
	zone := settings.ClubTimezone
	if zone == "" {
		zone = store.DefaultTimezone
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return err
	}

	var guestRows []luma.Guest
	var reflRows []luma.Reflection
	var errs []rowError
	total := 0
	if kind.V == "luma_guests" {
		res, perr := luma.ParseGuests(text, location)
		if perr != nil {
			return fail(422, "import_failed", perr.Error())
		}
		guestRows, total = res.Rows, res.TotalRows
		for _, e := range res.Errors {
			errs = append(errs, rowError(e))
		}
	} else {
		res, perr := luma.ParseReflections(text, location)
		if perr != nil {
			return fail(422, "import_failed", perr.Error())
		}
		reflRows, total = res.Rows, res.TotalRows
		for _, e := range res.Errors {
			errs = append(errs, rowError(e))
		}
	}
	if errs == nil {
		errs = []rowError{}
	}
	if total > csvMaxRows {
		return fail(422, "import_failed", fmt.Sprintf("This file has %d rows. The limit is %d per file, so split it and import the parts one after the other.", total, csvMaxRows))
	}
	// Nothing to import must not leave an empty event behind. A check still lists the bad rows.
	if total == 0 {
		return fail(422, "import_failed", "This file has a header row and nothing under it, so nothing was saved.")
	}
	if len(guestRows)+len(reflRows) == 0 && !dryRun {
		return fail(422, "import_failed", fmt.Sprintf("No row in this file could be read, so nothing was saved. Row %d: %s.", errs[0].Row, errs[0].Message))
	}
	now := c.S.nowMs()
	file := newCSVBatch(kind.V, location.String(), text, fhs[0].Filename, total, c.User, now)
	file.Guests, file.Survey = csvGuests(guestRows), csvReflections(reflRows)
	ctx := c.Context()
	var result csvImportResult
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		var existing *store.Event
		var answer *store.SameAnswer
		var qerr error
		switch {
		case eventID.V != "":
			existing, qerr = w.EventByID(ctx, eventID.V)
		case lumaEventID.V != "":
			existing, answer, qerr = eventForLuma(ctx, w, lumaEventID.V)
		}
		if qerr != nil && !errors.Is(qerr, store.ErrNotFound) {
			return qerr
		}
		unknown := false // an officer put a Luma event nobody knew yet into this event
		if eventID.V != "" && existing != nil && lumaEventID.V != "" {
			_, _, err := eventForLuma(ctx, w, lumaEventID.V)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			unknown = err != nil
		}
		if eventID.V == "" && existing != nil && answer == nil {
			// Matched through its lu.ma/event/<id> link: store the id, so the event is still found
			// if the link later changes to a vanity URL.
			if err := w.KeepLumaID(ctx, existing, lumaEventID.V, now); err != nil {
				return err
			}
		}
		if eventID.V != "" && existing == nil {
			return notFoundErr("Event not found")
		}
		if existing == nil && (lumaEventID.V == "" || eventName.V == "" || startsAt.V == "") {
			return badRequest("Supply eventId or lumaEventId, eventName and eventStartsAt")
		}
		var held *eventHoldDTO
		var similar *similarEventDTO
		if existing == nil {
			// A new event that looks like one the dashboard has waits for an officer.
			like, err := w.LikelyDuplicates(ctx, eventName.V, startsAt.V, location)
			if err != nil {
				return err
			}
			if len(like) > 0 && !dryRun {
				result, err = c.holdImport(ctx, w, file, like, lumaEventID.V, eventName.V, startsAt.V, errs)
				return err
			}
			if len(like) > 0 {
				held = previewHold(file, like, eventName.V, startsAt.V)
			} else if dryRun {
				people := file.Emails()
				e, shared, err := w.SharedGuests(ctx, people, startsAt.V, location)
				if err != nil {
					return err
				}
				if e != nil {
					similar = &similarEventDTO{holdEventDTO(*e), shared, len(people)}
				}
			}
		}
		id := ""
		if existing != nil {
			id = existing.ID
		} else if id, err = insertLumaEvent(ctx, w, lumaEventID.V, eventName.V, startsAt.V, now); err != nil {
			return err
		}
		if unknown {
			result, err = c.importInto(ctx, w, existing, lumaEventID.V, file, errs)
		} else {
			result, err = c.importFile(ctx, w, id, file, errs)
		}
		if err != nil {
			return err
		}
		if unknown && !dryRun {
			if result.Chosen, err = savedChoice(ctx, w, lumaEventID.V); err != nil {
				return err
			}
		}
		if answer != nil {
			result.Chosen = &chosenDTO{answer.HoldID, isoMs(answer.At), answer.By}
		}
		result.Hold, result.SimilarEvent = held, similar
		if dryRun {
			result.preview(existing == nil)
			return errRollback
		}
		return nil
	})
	if err != nil && !errors.Is(err, errRollback) {
		return err
	}
	if err == nil && result.Status == importImported {
		c.S.kickOrgCalendar()
	}
	writeJSON(c.W, 200, result)
	return nil
}

// publishOnLumaImport moves a draft to published once Luma guests arrive for it: guests mean
// the event exists in Luma. Other statuses are left alone. Audited as an event update.
func (c *Ctx) publishOnLumaImport(ctx context.Context, w *store.Queries, id string) error {
	e, err := w.EventByID(ctx, id)
	if err != nil {
		return err
	}
	if e.Status != "draft" {
		return nil
	}
	before := eventSnapshot(e)
	if err := w.UpdateEvent(ctx, id, store.EventPatch{Status: store.Opt[string]{V: "published", Set: true}}, c.S.nowMs()); err != nil {
		return err
	}
	after, err := w.EventByID(ctx, id)
	if err != nil {
		return err
	}
	snap := eventSnapshot(after)
	snap["reason"] = "luma_import"
	return c.audit(ctx, w, "event.updated", "event", id, before, snap)
}

// ingestLuma is the service-token import: the event plus its guests as JSON.
func (c *Ctx) ingestLuma() error {
	tok, err := c.authenticateToken("ingest:luma")
	if err != nil {
		return err
	}
	type guestIn struct {
		Email          string
		Name           validate.Field[string]
		LumaGuestID    validate.Field[string]
		ApprovalStatus validate.Field[string]
		RegisteredAt   validate.Field[string]
		CheckedInAt    validate.Field[string]
	}
	var ev eventInput
	var guests []guestIn
	err = c.jsonBody(func(r *validate.Reader) {
		// The nested `event` object has its own required fields.
		raw := r.Raw("event")
		if raw == nil {
			r.Issues.Add("event", "Invalid input: expected object, received undefined")
		} else {
			sub := validate.FromJSON(raw)
			sub.Issues = r.Issues
			ev.LumaID = sub.Str("lumaId", validate.S{Req: true, Trim: true, Min: 1, Max: 100})
			ev.Name = sub.Str("name", validate.S{Req: true, Trim: true, Min: 1, Max: 200})
			ev.StartsAt = sub.Str("startsAt", validate.S{Req: true, Format: "datetime"})
			ev.EndsAt = sub.Str("endsAt", validate.S{Null: true, Format: "datetime"})
			ev.Location = sub.Str("location", validate.S{Null: true, Max: 200})
			ev.URL = sub.Str("url", validate.S{Null: true, Format: "url"})
		}
		r.Objects("guests", true, 5000, func(_ int, sub *validate.Reader) {
			e := sub.Str("email", validate.S{Req: true, Format: "email"})
			guests = append(guests, guestIn{
				Email:          strings.ToLower(e.V),
				Name:           sub.Str("name", validate.S{Null: true}),
				LumaGuestID:    sub.Str("lumaGuestId", validate.S{Null: true, Trim: true}),
				ApprovalStatus: sub.Str("approvalStatus", validate.S{Null: true}),
				RegisteredAt:   sub.Str("registeredAt", validate.S{Null: true, Format: "datetime"}),
				CheckedInAt:    sub.Str("checkedInAt", validate.S{Null: true, Format: "datetime"}),
			})
		})
	})
	if err != nil {
		return err
	}
	ctx := c.Context()
	var result importResult
	err = c.S.db.Write(ctx, func(w *store.Queries) error {
		tok, err = c.serviceTokenIn(w, "ingest:luma")
		if err != nil {
			return err
		}
		existing, answer, qerr := eventForLuma(ctx, w, ev.LumaID.V)
		if qerr != nil && !errors.Is(qerr, store.ErrNotFound) {
			return qerr
		}
		now := c.S.nowMs()
		// An officer said this Luma event is one the dashboard has under another id: its guests
		// go there, and the event keeps its own name, time and place.
		chosen := existing != nil && answer != nil && (existing.LumaID == nil || *existing.LumaID != ev.LumaID.V)
		ends := ptrIf(ev.EndsAt)
		if !ev.EndsAt.Set && existing != nil && !chosen {
			ends = existing.EndsAt
		}
		if ends != nil && endsBeforeStarts(ev.StartsAt.V, *ends) {
			return badRequest("Event ends before it starts")
		}
		var id string
		if chosen {
			id = existing.ID
		} else if existing != nil {
			id = existing.ID
			patch := store.EventPatch{Name: optOf(ev.Name), StartsAt: optOf(ev.StartsAt), EndsAt: optOf(ev.EndsAt), Location: optOf(ev.Location), URL: optOf(ev.URL)}
			if err := w.UpdateEvent(ctx, id, patch, now); err != nil {
				return err
			}
			if err := w.KeepLumaID(ctx, existing, ev.LumaID.V, now); err != nil { // matched through its lu.ma/event link
				return err
			}
		} else {
			id = auth.UUID()
			lid := ev.LumaID.V
			like, err := likelyDuplicates(ctx, w, ev.Name.V, ev.StartsAt.V)
			if err != nil {
				return err
			}
			e := store.Event{ID: id, LumaID: &lid, Name: ev.Name.V, StartsAt: ev.StartsAt.V, EndsAt: ptrIf(ev.EndsAt), Location: ptrIf(ev.Location), URL: ptrIf(ev.URL), CreatedAt: store.Ms(now), UpdatedAt: store.Ms(now)}
			if err := w.InsertEvent(ctx, e); err != nil {
				return err
			}
			// An automatic import never waits; an officer is asked to look.
			if err := w.FlagDuplicate(ctx, store.EventRef{ID: id, Name: e.Name, StartsAt: e.StartsAt}, lid, like, now); err != nil {
				return err
			}
		}
		gm := map[string]store.GuestIn{}
		var order []string
		for _, g := range guests {
			if chosen { // "not checked in" on this list does not undo a check-in from the event's own
				g.CheckedInAt.Null = false
			}
			var clear []string
			for name, f := range map[string]validate.Field[string]{"name": g.Name, "lumaGuestId": g.LumaGuestID, "approvalStatus": g.ApprovalStatus, "registeredAt": g.RegisteredAt, "checkedInAt": g.CheckedInAt} {
				if f.Null {
					clear = append(clear, name)
				}
			}
			sort.Strings(clear)
			if _, ok := gm[g.Email]; !ok {
				order = append(order, g.Email)
			}
			gm[g.Email] = store.GuestIn{Email: g.Email, Name: ptrIf(g.Name), LumaGuestID: ptrIf(g.LumaGuestID), ApprovalStatus: ptrIf(g.ApprovalStatus),
				RegisteredAt: msOf(ptrIf(g.RegisteredAt)), CheckedInAt: msOf(ptrIf(g.CheckedInAt)), Clear: clear}
		}
		list := make([]store.GuestIn, 0, len(order))
		for _, e := range order {
			list = append(list, gm[e])
		}
		attached, err := w.AttachGuests(ctx, id, list, store.GuestSource{Kind: store.SourceIngest, Who: c.auditActor()}, now)
		if err != nil {
			return err
		}
		created, updated := attached.Created, attached.Updated
		if len(list) > 0 {
			if err := c.publishOnLumaImport(ctx, w, id); err != nil {
				return err
			}
		}
		if err := w.TouchToken(ctx, tok.ID, now); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "event.imported", "event", id, nil, map[string]any{"kind": "luma_guests", "created": created, "updated": updated, "errors": []rowError{}}); err != nil {
			return err
		}
		counts, err := w.EventCounts(ctx, id)
		if err != nil {
			return err
		}
		total := len(guests)
		result = importResult{EventID: id, Rows: total, Created: created, Updated: updated, Skipped: total - created - updated, Errors: []rowError{}, Metrics: eventCounts(counts[id])}
		if err := c.S.projectOrgEvent(ctx, w, id); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, result)
	return nil
}

// likelyDuplicates compares with the events on the same day in the club's time zone.
func likelyDuplicates(ctx context.Context, w *store.Queries, name, startsAt string) ([]store.EventRef, error) {
	settings, err := w.ClubSettings(ctx)
	if err != nil {
		return nil, err
	}
	zone := settings.ClubTimezone
	if zone == "" {
		zone = store.DefaultTimezone
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	return w.LikelyDuplicates(ctx, name, startsAt, location)
}

// lumaPage is a Luma event's page by its id, as a pasted link is stored.
func lumaPage(lumaID string) string { return "https://lu.ma/event/" + lumaID }

// eventForLuma finds the event for a Luma event id: by its stored id, by the link Luma Plus
// keeps, by a linked page that is that event's lu.ma/event/<id> URL (an officer pasted it
// before any import), or else the event an officer said it is the same as. answer is what the
// officer said, when it names the event found.
func eventForLuma(ctx context.Context, w *store.Queries, lumaID string) (e *store.Event, answer *store.SameAnswer, err error) {
	if answer, err = w.SameAnswerFor(ctx, lumaID); errors.Is(err, store.ErrNotFound) {
		answer = nil
	} else if err != nil {
		return nil, nil, err
	}
	for _, find := range []func() (*store.Event, error){
		func() (*store.Event, error) { return w.EventByLumaID(ctx, lumaID) },
		func() (*store.Event, error) { return w.EventByLumaLink(ctx, lumaID) },
		func() (*store.Event, error) { return w.EventByLumaURL(ctx, lumaPage(lumaID)) },
	} {
		if e, err = find(); errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err == nil && answer != nil && answer.EventID != e.ID {
			answer = nil
		}
		return e, answer, err
	}
	if answer == nil {
		return nil, nil, store.ErrNotFound
	}
	e, err = w.EventByID(ctx, answer.EventID)
	return e, answer, err
}

// savedChoice is the "same event" answer that was just saved about a Luma event, if one was.
func savedChoice(ctx context.Context, w *store.Queries, lumaID string) (*chosenDTO, error) {
	a, err := w.SameAnswerFor(ctx, lumaID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &chosenDTO{a.HoldID, isoMs(a.At), a.By}, nil
}

// importInto applies a file to the event an officer chose for a Luma event nobody knew yet, and
// remembers the choice. It answers a question that waits about that Luma event, so the files
// waiting for it are imported too: before this one, which is newer.
func (c *Ctx) importInto(ctx context.Context, w *store.Queries, e *store.Event, lumaID string, file store.ImportBatch, errs []rowError) (csvImportResult, error) {
	waiting, err := w.HoldsFor(ctx, lumaID)
	if err != nil {
		return csvImportResult{}, err
	}
	var same *store.EventHold // this very file waits
	var others *waitingFiles
	for i := range waiting {
		if waiting[i].SHA256 == file.SHA256 {
			same = &waiting[i]
			continue
		}
		res, err := c.importHeld(ctx, w, &waiting[i], e.ID, true)
		if err != nil {
			return csvImportResult{}, err
		}
		others = others.arrived(res)
	}
	if same != nil {
		res, err := c.importHeld(ctx, w, same, e.ID, true)
		res.Errors, res.Waiting = errs, others
		return res, err
	}
	res, err := c.importFile(ctx, w, e.ID, file, errs)
	res.Waiting = others
	if err != nil || len(waiting) > 0 || len(file.Guests)+len(file.Survey) == 0 {
		return res, err
	}
	return res, w.RememberSame(ctx, file, lumaID, e)
}
