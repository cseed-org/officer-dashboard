package lumasync

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/lumasync/free"
	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/store"
)

// noneProvider is No Luma: nothing to publish or read.
type noneProvider struct{}

func (noneProvider) Publish(context.Context, Event) (Link, error)         { return Link{}, ErrOff }
func (noneProvider) Update(context.Context, Link, Event) error            { return nil }
func (noneProvider) Status(context.Context, Link) (*Snapshot, error)      { return nil, ErrOff }
func (noneProvider) Guests(context.Context, Link) ([]Guest, error)        { return nil, ErrOff }
func (noneProvider) SetGuest(context.Context, Link, string, string) error { return ErrOff }

// freeProvider is Luma Free: the officers make the event on lu.ma and paste its link;
// the status comes from the public page.
type freeProvider struct{ r *free.Reader }

func (p freeProvider) Publish(_ context.Context, e Event) (Link, error) {
	if e.LumaURL == "" {
		return Link{}, ErrOff
	}
	return Link{EventID: e.ID, URL: e.LumaURL}, nil
}

func (freeProvider) Update(context.Context, Link, Event) error { return nil }

func (p freeProvider) Status(ctx context.Context, l Link) (*Snapshot, error) {
	if l.URL == "" {
		return nil, ErrOff
	}
	pg, err := p.r.Read(ctx, l.URL)
	if err != nil {
		return nil, err
	}
	return &Snapshot{Registered: pg.Registered, Capacity: pg.Capacity, Registration: pg.Registration, ApprovalRequired: pg.ApprovalRequired, StartsAt: pg.StartsAt, EndsAt: pg.EndsAt}, nil
}

func (freeProvider) Guests(context.Context, Link) ([]Guest, error)        { return nil, ErrOff }
func (freeProvider) SetGuest(context.Context, Link, string, string) error { return ErrOff }

// plusProvider is Luma Plus: the official API.
type plusProvider struct {
	c      *plus.Client
	covers *sync.Map // Service.covers
}

func (p plusProvider) ready() error {
	if p.c.Key == "" {
		return errors.New("no Luma API key is saved")
	}
	return nil
}

// errBadLink is shown on the event, whose handoff kit is where its link is edited.
var errBadLink = errors.New("Luma found no event at this event's link. Open the handoff kit and fix the Luma link")

// Publish adopts the Luma event the event already links to (by its evt- id, else by its
// link), or creates one when it links to none. An adopted event keeps Luma's details until
// the next edit. A link Luma cannot resolve is an error, never a new Luma event.
func (p plusProvider) Publish(ctx context.Context, e Event) (Link, error) {
	if err := p.ready(); err != nil {
		return Link{}, err
	}
	id := e.LumaID
	if id == "" && e.LumaURL != "" {
		ent, err := p.c.Lookup(ctx, e.LumaURL)
		var refused *plus.Error
		if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
			return Link{}, errBadLink
		}
		if err != nil {
			return Link{}, err
		}
		if ent == nil || ent.Event.ID == "" {
			return Link{}, errBadLink
		}
		id = ent.Event.ID
	}
	if id == "" {
		in := p.input(ctx, e)
		err := ctx.Err()
		if err != nil {
			return Link{}, err
		}
		// Shutdown waits for the answer, so the new id is saved.
		if id, err = p.c.CreateEvent(context.WithoutCancel(ctx), in); err != nil {
			return Link{}, err
		}
		if err := e.Created(id); err != nil {
			return Link{}, err
		}
	}
	got, err := p.c.GetEvent(ctx, id)
	if err != nil {
		return Link{}, err
	}
	return Link{EventID: e.ID, LumaEventID: id, URL: got.URL}, nil
}

func (p plusProvider) input(ctx context.Context, e Event) plus.EventInput {
	start := e.StartsAt.UTC().Format(time.RFC3339)
	end := e.EndsAt
	if end.IsZero() {
		end = e.StartsAt.Add(2 * time.Hour)
	}
	endS := end.UTC().Format(time.RFC3339)
	in := plus.EventInput{Name: &e.Name, StartAt: &start, EndAt: &endS, Timezone: &e.TimeZone, DescriptionMD: e.DescriptionMD, MaxCapacity: e.Capacity}
	if loc := strings.TrimSpace(e.Location); loc != "" {
		in.Location = &plus.Address{Type: "manual", Address: loc}
	}
	in.CoverURL = p.coverURL(ctx, e)
	return in
}

// coverURL uploads the event's cover, unless Luma has it or refused it. It is nil without one.
func (p plusProvider) coverURL(ctx context.Context, e Event) *string {
	if e.Cover == nil {
		return nil
	}
	v, _ := p.covers.Load(e.ID)
	if c, _ := v.(cover); c.at == e.CoverAt {
		if c.url != "" {
			return &c.url
		}
		if c.retry == 0 {
			return nil
		}
	}
	mime, body, err := e.Cover(ctx)
	var u string
	if err == nil {
		u, err = p.c.UploadCover(ctx, mime, body)
	}
	if err != nil {
		e.CoverFailed(err)
		return nil
	}
	p.covers.Store(e.ID, cover{at: e.CoverAt, url: u})
	return &u
}

func (p plusProvider) Update(ctx context.Context, l Link, e Event) error {
	if err := p.ready(); err != nil {
		return err
	}
	if e.CoverOnly {
		u := p.coverURL(ctx, e)
		if u == nil {
			return nil
		}
		return p.c.UpdateEvent(ctx, l.LumaEventID, plus.EventInput{CoverURL: u})
	}
	in := p.input(ctx, e)
	// A description Luma has over the limit is kept here cut (and trimmed by the editor): Luma keeps
	// its whole one. Older versions cut at 5,000 bytes.
	if own := deref(e.DescriptionMD); len(own) > 4900 {
		ev, err := p.c.GetEvent(ctx, l.LumaEventID)
		if err != nil {
			return err
		}
		whole := deref(ev.DescriptionMD)
		for _, cut := range []string{clipChars(whole, 5000), luma.Clip(whole, 5000)} {
			if cut != whole && strings.TrimSpace(cut) == strings.TrimSpace(own) {
				in.DescriptionMD = nil
			}
		}
	}
	return p.c.UpdateEvent(ctx, l.LumaEventID, in)
}

func (p plusProvider) Status(ctx context.Context, l Link) (*Snapshot, error) {
	if err := p.ready(); err != nil {
		return nil, err
	}
	ev, err := p.c.GetEvent(ctx, l.LumaEventID)
	if err != nil {
		return nil, err
	}
	return plusSnapshot(ev), nil
}

func plusSnapshot(ev *plus.Event) *Snapshot {
	s := &Snapshot{ApprovalRequired: ev.RequireApproval}
	s.StartsAt, _ = time.Parse(time.RFC3339, ev.StartAt)
	s.EndsAt, _ = time.Parse(time.RFC3339, ev.EndAt)
	if ev.GuestCounts != nil {
		n := ev.GuestCounts["approved"].Guests + ev.GuestCounts["checked_in"].Guests
		s.Registered = &n
	}
	if ev.MaxCapacity != nil {
		c := int(*ev.MaxCapacity)
		s.Capacity = &c
	}
	if ev.Hosts != nil {
		s.Hosts = []store.LumaHost{}
		for _, h := range ev.Hosts {
			s.Hosts = append(s.Hosts, store.LumaHost{ID: h.ID, Email: h.Email, Name: deref(h.Name)})
		}
	}
	full := ev.SpotsRemaining != nil && *ev.SpotsRemaining <= 0
	switch {
	case ev.RegistrationOpen != nil && !*ev.RegistrationOpen:
		s.Registration = RegClosed
	case full && ev.WaitlistStatus == "enabled":
		s.Registration = RegWaitlist
	case full:
		s.Registration = RegSoldOut
	default:
		s.Registration = RegOpen
	}
	return s
}

func (p plusProvider) Guests(ctx context.Context, l Link) ([]Guest, error) {
	if err := p.ready(); err != nil {
		return nil, err
	}
	gs, err := p.c.Guests(ctx, l.LumaEventID)
	if err != nil {
		return nil, err
	}
	out := make([]Guest, 0, len(gs))
	for _, g := range gs {
		out = append(out, guestOf(g))
	}
	return out, nil
}

func guestOf(g plus.Guest) Guest {
	out := Guest{ID: g.ID, Email: strings.ToLower(strings.TrimSpace(g.Email)), Status: g.ApprovalStatus, NoTickets: len(g.Tickets) == 0}
	if g.Name != nil {
		out.Name = *g.Name
	}
	if g.RegisteredAt != nil {
		out.RegisteredAt = *g.RegisteredAt
	}
	if c := g.CheckedInAt(); c != nil {
		out.CheckedInAt = *c
	}
	return out
}

func (p plusProvider) SetGuest(ctx context.Context, l Link, guestID, status string) error {
	if err := p.ready(); err != nil {
		return err
	}
	return p.c.SetGuestStatus(ctx, l.LumaEventID, guestID, status)
}
