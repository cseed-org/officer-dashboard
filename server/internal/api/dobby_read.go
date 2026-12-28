package api

import (
	"cmp"
	"errors"
	"net/http"

	"officerdashboard/internal/store"
)

// What dobby:read gives: things every officer may see, so the officer may be left out.

type dobbyEvent struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Status        string         `json:"status"`
	StartsAt      *string        `json:"startsAt"`
	EndsAt        *string        `json:"endsAt"`
	TentativeFrom *string        `json:"tentativeFrom"`
	TentativeTo   *string        `json:"tentativeTo"`
	Location      *string        `json:"location"`
	Capacity      *int64         `json:"capacity"`
	LumaURL       *string        `json:"lumaUrl"`
	Lead          *dobbyRef      `json:"lead"`
	Hosts         []dobbyRef     `json:"hosts"`
	HostTeams     []dobbyRef     `json:"hostTeams"`
	Design        dobbyDesign    `json:"design"`
	Purchases     dobbyPurchases `json:"purchases"`
	RSVPs         dobbyRSVPs     `json:"rsvps"`
	UpdatedAt     string         `json:"updatedAt"`
}

// dobbyDesign: Open requests aren't delivered yet, and DueDate is the first one due.
type dobbyDesign struct {
	Indicator string  `json:"indicator"`
	Open      int     `json:"open"`
	DueDate   *string `json:"dueDate"`
}

// dobbyPurchases counts requests: Waiting for a decision, Approved but not bought or paid yet, and
// Done. NeededBy is the first date of those not done.
type dobbyPurchases struct {
	Waiting  int     `json:"waiting"`
	Approved int     `json:"approved"`
	Done     int     `json:"done"`
	NeededBy *string `json:"neededBy"`
}

type dobbyRSVPs struct {
	Registered int `json:"registered"`
	CheckedIn  int `json:"checkedIn"`
}

// earlier keeps the first of two YYYY-MM-DD dates.
func earlier(a, b *string) *string {
	if a == nil || b != nil && *b < *a {
		return b
	}
	return a
}

func (p *dobbyPurchases) add(r store.EventPurchase) {
	switch r.Status {
	case "submitted":
		p.Waiting++
	case "approved", "fulfilling":
		p.Approved++
	case "fulfilled", "reimbursed", "closed":
		p.Done++
		return
	default: // denied, cancelled
		return
	}
	p.NeededBy = earlier(p.NeededBy, r.NeededBy)
}

func (c *Ctx) dobbyEventViews(rows []store.Event) ([]dobbyEvent, error) {
	ctx, q := c.Context(), c.S.db.Read()
	cat, err := loadEventCatalog(ctx, q)
	if err != nil {
		return nil, err
	}
	items, err := c.eventsListItems(ctx, q, cat, rows)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	linked, err := q.DesignRequestsForEvents(ctx, ids)
	if err != nil {
		return nil, err
	}
	stages, due := map[string][]DesignEventRequest{}, map[string]*string{}
	for _, d := range linked {
		stages[*d.EventID] = append(stages[*d.EventID], DesignEventRequest{Stage: d.Stage})
		if d.Stage != "delivered" {
			due[*d.EventID] = earlier(due[*d.EventID], d.DueDate)
		}
	}
	bought, err := q.EventPurchases(ctx, ids)
	if err != nil {
		return nil, err
	}
	purchases := map[string]*dobbyPurchases{}
	for _, id := range ids {
		purchases[id] = &dobbyPurchases{}
	}
	for _, p := range bought {
		purchases[p.EventID].add(p)
	}
	out := make([]dobbyEvent, len(rows))
	for i, it := range items {
		e := dobbyEvent{ID: it.ID, Name: it.Name, Status: it.Status, EndsAt: it.EndsAt, TentativeFrom: it.TentativeFrom, TentativeTo: it.TentativeTo,
			Location: it.Location, Capacity: it.Capacity, LumaURL: it.LumaURL, Hosts: []dobbyRef{}, HostTeams: []dobbyRef{},
			Design:    dobbyDesign{Indicator: designIndicator(it.DesignNeed, stages[it.ID]), DueDate: due[it.ID]},
			Purchases: *purchases[it.ID], RSVPs: dobbyRSVPs{it.Metrics.Registered, it.Metrics.CheckedIn}, UpdatedAt: isoMs(int64(rows[i].UpdatedAt))}
		if it.StartsAt != "" {
			e.StartsAt = &it.StartsAt
		}
		if it.Host != nil {
			e.Lead = &dobbyRef{it.Host.ID, it.Host.Name}
		}
		for _, h := range it.HostOfficers {
			e.Hosts = append(e.Hosts, dobbyRef{h.ID, h.Name})
		}
		for _, t := range it.HostTeams {
			e.HostTeams = append(e.HostTeams, dobbyRef(t))
		}
		for _, r := range stages[it.ID] {
			if r.Stage != "delivered" {
				e.Design.Open++
			}
		}
		// Without a guest list, Luma's page still gives the count, as on the event's card.
		card, err := c.S.luma.View(ctx, q, &rows[i])
		if err != nil {
			return nil, err
		}
		if card.Registered != nil {
			e.RSVPs.Registered = *card.Registered
		}
		out[i] = e
	}
	return out, nil
}

func (c *Ctx) dobbyEvents() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	rows, next, err := c.eventsPage()
	if err != nil {
		return err
	}
	items, err := c.dobbyEventViews(rows)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, page[dobbyEvent]{Items: items, NextCursor: next})
	return nil
}

func (c *Ctx) dobbyEvent() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	return c.writeDobbyEvent(c.R.PathValue("id"))
}

func (c *Ctx) writeDobbyEvent(id string) error {
	e, err := c.S.db.Read().EventByID(c.Context(), id)
	if err != nil {
		return err
	}
	items, err := c.dobbyEventViews([]store.Event{*e})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"event": items[0]})
	return nil
}

type dobbyProgram struct {
	ID          string                  `json:"id"`
	Name        string                  `json:"name"`
	Track       string                  `json:"track"`
	Weekday     int                     `json:"weekday"`
	StartTime   string                  `json:"startTime"`
	DurationMin int                     `json:"durationMin"`
	Location    string                  `json:"location"`
	StartsOn    string                  `json:"startsOn"`
	EndsOn      string                  `json:"endsOn"`
	Exceptions  []dobbyProgramException `json:"exceptions"`
}

type dobbyProgramException struct {
	OnDate      string  `json:"onDate"`
	Kind        string  `json:"kind"`
	NewStartsAt *string `json:"newStartsAt"`
	NewEndsAt   *string `json:"newEndsAt"`
	NewLocation *string `json:"newLocation"`
}

func (c *Ctx) dobbyPrograms() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	ctx, q := c.Context(), c.S.db.Read()
	tracks, err := q.ProgramTracks(ctx)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, t := range tracks {
		names[t.ID] = t.Name
	}
	all, err := q.Programs(ctx)
	if err != nil {
		return err
	}
	out := make([]dobbyProgram, 0, len(all))
	for _, p := range all {
		v := dobbyProgram{p.ID, p.Name, names[p.TrackID], p.Weekday, p.StartTime, p.DurationMin, p.Location, p.StartsOn, p.EndsOn, []dobbyProgramException{}}
		for _, x := range p.Exceptions {
			v.Exceptions = append(v.Exceptions, dobbyProgramException{x.OnDate, x.Kind, x.NewStartsAt, x.NewEndsAt, x.NewLocation})
		}
		out = append(out, v)
	}
	writeJSON(c.W, 200, map[string]any{"programs": out})
	return nil
}

type dobbyProject struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Track       string `json:"track"`
	Stage       string `json:"stage"`
	Cohort      string `json:"cohort"`
	UpdatedAt   string `json:"updatedAt"`
}

func dobbyProjectView(b *store.Buildspace, p *store.BuildspaceProject) dobbyProject {
	v := dobbyProject{p.ID, p.Name, p.Description, p.Track, p.Stage, "", isoMs(p.UpdatedAt)}
	if cohort := b.Cohort(p.CohortID); cohort != nil {
		v.Cohort = cohort.Name
	}
	return v
}

// dobbyProjects lists the projects that aren't archived, in active cohorts.
func (c *Ctx) dobbyProjects() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	b, err := c.S.db.Read().BuildspaceRoster(c.Context())
	if err != nil {
		return err
	}
	out := []dobbyProject{}
	for i := range b.Projects {
		if p := &b.Projects[i]; b.ProjectLive(p) {
			out = append(out, dobbyProjectView(&b, p))
		}
	}
	writeJSON(c.W, 200, map[string]any{"projects": out})
	return nil
}

// dobbyMeeting is something on the club calendar. The description stays out, since it can hold email
// addresses, and guests by email are only counted.
type dobbyMeeting struct {
	ID            string      `json:"id"`
	CalendarKey   string      `json:"calendarKey"`
	Title         string      `json:"title"`
	StartsAt      *string     `json:"startsAt"`
	EndsAt        *string     `json:"endsAt"`
	AllDay        bool        `json:"allDay"`
	TentativeFrom *string     `json:"tentativeFrom"`
	TentativeTo   *string     `json:"tentativeTo"`
	Location      string      `json:"location"`
	Kind          string      `json:"kind"`
	Done          bool        `json:"done"`
	SourceKind    string      `json:"sourceKind"`
	SourceID      *string     `json:"sourceId"`
	SendInvites   bool        `json:"sendInvites"`
	Guests        dobbyGuests `json:"guests"`
	// Editable: Dobby may change or delete it (dobbyMeetingRefused).
	Editable  bool   `json:"editable"`
	UpdatedAt string `json:"updatedAt"`
}

func dobbyMeetingView(e *store.OrgEvent, people *peopleIndex) dobbyMeeting {
	return dobbyMeeting{ID: e.ID, CalendarKey: e.CalendarKey, Title: e.Title, StartsAt: e.StartsAt, EndsAt: e.EndsAt, AllDay: e.AllDay,
		TentativeFrom: e.TentativeFrom, TentativeTo: e.TentativeTo, Location: e.Location, Kind: e.Kind, Done: e.Done,
		SourceKind: e.SourceKind, SourceID: e.SourceID, SendInvites: e.SendInvites, Guests: dobbyGuestsView(e.Invitees, people), Editable: dobbyMeetingRefused(e) == nil, UpdatedAt: isoMs(e.UpdatedAt)}
}

func (c *Ctx) dobbyCalendar() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	v := c.R.URL.Query()
	if err := dobbyQuery(v, "from", "to"); err != nil {
		return err
	}
	from, to, err := orgRange(v)
	if err != nil {
		return err
	}
	list, err := c.orgOccurrences(from, to, nil)
	if err != nil {
		return err
	}
	people, err := loadPeople(c.Context(), c.S.db.Read())
	if err != nil {
		return err
	}
	out := make([]dobbyMeeting, len(list))
	for i := range list {
		out[i] = dobbyMeetingView(&list[i], people)
	}
	writeJSON(c.W, 200, map[string]any{"items": out})
	return nil
}

type dobbyOfficerDTO struct {
	ID        string     `json:"id"`
	DiscordID *string    `json:"discordId"`
	Name      string     `json:"name"`
	Teams     []dobbyRef `json:"teams"`
	Active    bool       `json:"active"`
}

// dobbyOfficers lists every account. Officers see only active ones in the dashboard, so an inactive
// one is just its ID here, which is enough for Dobby to forget the person.
func (c *Ctx) dobbyOfficers() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	ctx, q := c.Context(), c.S.db.Read()
	people, err := loadPeople(ctx, q)
	if err != nil {
		return err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return err
	}
	teams, err := q.OfficerTeams(ctx)
	if err != nil {
		return err
	}
	out := make([]dobbyOfficerDTO, len(users))
	for i, u := range users {
		o := dobbyOfficerDTO{ID: u.ID, Name: store.FormerOfficer, Teams: []dobbyRef{}}
		if u.Active {
			o.DiscordID, o.Name, o.Active = &u.DiscordID, u.Name, true
			for _, id := range teams[u.ID] {
				if t := people.subteam(id); t != nil {
					o.Teams = append(o.Teams, dobbyRef{t.ID, t.Name})
				}
			}
		}
		out[i] = o
	}
	writeJSON(c.W, 200, map[string]any{"officers": out})
	return nil
}

type dobbyChangeDTO struct {
	Type string  `json:"type"`
	ID   *string `json:"id"`
	// OfficerID is whose request it is, for purchase_request and design_request.
	OfficerID *string `json:"officerId"`
}

// dobbyChangeTypes are the audited records that Dobby can read, by what it calls them.
var dobbyChangeTypes = map[string]string{
	"event": "event", "program": "program", "buildspace_launchpad_project": "project", "org_cal_event": "meeting",
	"user": "officer", "officer_profile": "officer", "subteam": "team",
}

// dobbyChangesPage is how many audit rows one answer covers.
const dobbyChangesPage = 500

// dobbyChanges says what changed after a cursor, the ID of an audit row, so that Dobby can ask often
// and read again only what it must. It gives no more than type and ID; reading the record decides
// what Dobby may see. Requests are named only to a token that may read them.
func (c *Ctx) dobbyChanges() error {
	if err := c.dobbyRead("dobby:read", false); err != nil {
		return err
	}
	v := c.R.URL.Query()
	if err := dobbyQuery(v, "cursor"); err != nil {
		return err
	}
	ctx, q := c.Context(), c.S.db.Read()
	out := struct {
		Items  []dobbyChangeDTO `json:"items"`
		Cursor string           `json:"cursor"`
		More   bool             `json:"more"`
		Reset  bool             `json:"reset"`
	}{Items: []dobbyChangeDTO{}, Cursor: v.Get("cursor")}
	rows, err := q.AuditChangesAfter(ctx, out.Cursor, dobbyChangesPage+1)
	if errors.Is(err, store.ErrNotFound) {
		// The first call, or a database restored from before the cursor: start from here.
		out.Reset = true
		if out.Cursor, err = q.LastAuditID(ctx); err != nil {
			return err
		}
		writeJSON(c.W, 200, out)
		return nil
	}
	if err != nil {
		return err
	}
	if out.More = len(rows) > dobbyChangesPage; out.More {
		rows = rows[:dobbyChangesPage]
	}
	seen := map[[2]string]bool{}
	add := func(kind string, id, officer *string) {
		if id != nil && !seen[[2]string{kind, *id}] {
			seen[[2]string{kind, *id}] = true
			out.Items = append(out.Items, dobbyChangeDTO{kind, id, officer})
		}
	}
	// As on the requests' own routes: the scope, and a creator who may still give it.
	_, err = c.serviceTokenIn(q, "dobby:requests")
	var refused *APIError
	if err != nil && (!errors.As(err, &refused) || refused.Status != http.StatusForbidden) {
		return err
	}
	requests := err == nil
	for _, r := range rows {
		out.Cursor = r.ID
		if r.Status != nil && *r.Status == "draft" { // private to its requester
			continue
		}
		if kind := dobbyChangeTypes[r.EntityType]; kind != "" {
			add(kind, r.EntityID, nil)
		}
		if requests && r.PurchaseID != nil {
			add("purchase_request", r.PurchaseID, r.RequesterID)
		} else if requests && r.DesignID != nil {
			add("design_request", r.DesignID, r.RequesterID)
		}
		add("event", cmp.Or(r.EventID, r.EventBefore), nil) // its readiness
		add("event", r.EventBefore, nil)
	}
	writeJSON(c.W, 200, out)
	return nil
}
