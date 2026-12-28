// Package lumasync is everything the dashboard does with Luma beyond the CSV import: the
// club's plan (No Luma, Luma Free or Luma Plus), the registration status shown on an event,
// Plus publishing and guest lists, the webhook and the milestone alerts.
//
// The events code calls the Service and never sees which plan is on: the Service picks a
// Provider (none, free or plus) each time from the plan in force. Luma state lives in tables
// of its own (luma_*), keyed by event id, so turning Luma off leaves events as they are.
package lumasync

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"officerdashboard/internal/lumasync/free"
	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

const (
	PlanNone = "none"
	PlanFree = "free"
	PlanPlus = "plus"
)

// Plans lists the plans in the order Settings shows them.
var Plans = []string{PlanNone, PlanFree, PlanPlus}

// Registration states, as Luma's public page reports them.
const (
	RegOpen     = "open"
	RegWaitlist = "waitlist"
	RegSoldOut  = "sold_out"
	RegClosed   = "closed"
)

// ErrOff means the current plan does not do this (No Luma, or a Plus feature on Free).
var ErrOff = errors.New("the Luma plan does not include this")

// Event is a dashboard event as Luma sees it.
type Event struct {
	ID            string
	Name          string
	StartsAt      time.Time
	EndsAt        time.Time // zero: StartsAt plus two hours
	TimeZone      string
	Location      string
	DescriptionMD *string // the event's Luma description, never its notes. nil: nobody wrote one, so leave Luma's
	Capacity      *int64  // 0 in an Update: an officer took the limit off
	LumaURL       string  // the link pasted on Free
	LumaID        string  // evt- id from an import, when known
	Cover         func(ctx context.Context) (mime string, body []byte, err error)
	CoverAt       int64 // when the cover was saved: a new one is a new upload
	// Created saves the id of the Luma event Publish just made. Publish calls it before
	// anything else can fail, so a later try never makes a second one.
	Created func(lumaEventID string) error
	// CoverOnly makes Update send the cover and nothing else.
	CoverOnly bool
	// CoverFailed hears why the cover did not reach Luma. The rest of the event is sent without it.
	CoverFailed func(error)
}

// Link ties an event to its Luma event.
type Link struct {
	EventID     string
	LumaEventID string
	URL         string
}

// Snapshot is the registration status read from Luma.
type Snapshot struct {
	Registered       *int
	Capacity         *int
	Registration     string
	ApprovalRequired *bool
	StartsAt, EndsAt time.Time
	Hosts            []store.LumaHost // nil when the source does not list hosts (Free)
}

// Guest is one guest on a Plus event.
type Guest struct {
	ID           string
	Email        string
	Name         string
	Status       string // approved | pending_approval | waitlist | declined | invited | session
	RegisteredAt string
	CheckedInAt  string
	NoTickets    bool // Luma sent no tickets: nothing is known about the check-in
}

// Provider is one plan's way of talking to Luma.
type Provider interface {
	// Publish makes the event's Luma event, or adopts the one its link names.
	Publish(ctx context.Context, e Event) (Link, error)
	// Update sends the event's details to its Luma event.
	Update(ctx context.Context, l Link, e Event) error
	// Status reads the registration status.
	Status(ctx context.Context, l Link) (*Snapshot, error)
	// Guests lists the guests (Plus only).
	Guests(ctx context.Context, l Link) ([]Guest, error)
	// SetGuest approves or declines a guest (Plus only).
	SetGuest(ctx context.Context, l Link, guestID, status string) error
}

// Deps are what the Service needs from the server.
type Deps struct {
	DB     *store.DB
	Dir    managed.Dir         // where the Plus key and webhook secret are saved
	Host   func(string) string // a host value for a managed key ("" when none)
	Alerts *notify.Alerter
	Log    *slog.Logger
	Now    func() time.Time
	AppURL string
	// TimeZone is the club's zone, read for each event sent to Luma (America/Los_Angeles).
	TimeZone func(ctx context.Context) string
	// FreeHTTP and PlusHTTP carry Luma calls (tests); nil uses the defaults. PlusBase
	// replaces https://public-api.luma.com (the mock server).
	FreeHTTP, PlusHTTP *http.Client
	PlusBase           string
	// FreeGap is the least time between two public page fetches (default 5 s).
	FreeGap time.Duration
	// Provider replaces the plan's provider (tests); nil uses none, free or plus.
	Provider func(plan string) Provider
	// Changed runs after a Luma webhook changes an event, in the same transaction (the
	// server updates the club calendar).
	Changed func(ctx context.Context, w *store.Queries, eventID string) error
}

// Service is the dashboard's Luma integration.
type Service struct {
	d    Deps
	free *free.Reader
	kick chan struct{}

	refreshMu sync.Mutex
	refreshed map[string]time.Time // event id → last forced refresh

	// covers has the cover of each event id last sent to Luma. Only the worker changes it, but for
	// retryCover. A restart
	// forgets it: the next push of an event uploads its cover once more.
	covers sync.Map
}

// cover is an upload to Luma's CDN, or why it failed. That is not the event's sync_error: Luma has
// the rest of the event, so an edit made there counts.
type cover struct {
	at      int64  // Event.CoverAt
	url     string // "" when it failed
	problem string
	retry   int64 // when to send it again; 0 for one refused for good
}

func (s *Service) cover(eventID string) cover {
	v, _ := s.covers.Load(eventID)
	c, _ := v.(cover)
	return c
}

// retryCover lets the next pass send a cover again that failed, also one refused for good, and only the cover.
func (s *Service) retryCover(e *store.Event) {
	if c := s.cover(e.ID); c.problem != "" && e.CoverUpdatedAt != nil && c.at == *e.CoverUpdatedAt {
		again := c
		again.retry = s.ms()
		s.covers.CompareAndSwap(e.ID, c, again)
	}
}

// New builds the Service. Nothing runs until Run.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.TimeZone == nil {
		d.TimeZone = func(context.Context) string { return "America/Los_Angeles" }
	}
	if d.Host == nil {
		d.Host = func(string) string { return "" }
	}
	gap := d.FreeGap
	if gap == 0 {
		gap = 5 * time.Second
	}
	return &Service{d: d, free: &free.Reader{HTTP: d.FreeHTTP, MinGap: gap}, kick: make(chan struct{}, 1), refreshed: map[string]time.Time{}}
}

func (s *Service) now() time.Time { return s.d.Now() }
func (s *Service) ms() int64      { return s.now().UnixMilli() }

// Why the plan in force is what it is.
const (
	ReasonChosen  = "chosen"  // an owner chose it
	ReasonDefault = "default" // no owner has chosen a plan: Free
	ReasonNoKey   = "no_key"  // Plus is chosen but no API key is saved: Free until one is
)

// Plan is the plan in force (see effectivePlan).
func (s *Service) Plan(ctx context.Context) (string, error) {
	return s.planOf(ctx, s.d.DB.Read())
}

func (s *Service) planOf(ctx context.Context, q *store.Queries) (string, error) {
	_, plan, _, err := s.effectivePlan(ctx, q)
	return plan, err
}

// effectivePlan is the one place the plan in force is decided. It reads plan_in_use; the column plan
// says none, for versions before the notes, which would send them to Luma (migration 0073). chosen is the owner's
// choice (Free when none was ever saved). Plus with no usable API key runs as Free and
// stays chosen, so saving a key brings Plus back.
func (s *Service) effectivePlan(ctx context.Context, q *store.Queries) (chosen, plan, reason string, err error) {
	var at *int64
	if err := q.Conn().QueryRowContext(ctx, `SELECT plan_in_use, updated_at FROM luma_settings WHERE id = 1`).Scan(&chosen, &at); err != nil {
		return PlanNone, PlanNone, ReasonChosen, err
	}
	switch {
	case at == nil:
		return PlanFree, PlanFree, ReasonDefault, nil
	case chosen == PlanPlus && s.key() == "":
		return chosen, PlanFree, ReasonNoKey, nil
	}
	return chosen, chosen, ReasonChosen, nil
}

func (s *Service) provider(plan string) Provider {
	if s.d.Provider != nil {
		return s.d.Provider(plan)
	}
	switch plan {
	case PlanFree:
		return freeProvider{r: s.free}
	case PlanPlus:
		return plusProvider{c: s.client(), covers: &s.covers}
	}
	return noneProvider{}
}

// Key is the Plus API key in effect: the one saved in Settings, else the host's.
func (s *Service) key() string {
	if v, _, ok, _ := s.d.Dir.Read(managed.LumaAPIKey); ok {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(s.d.Host(managed.LumaAPIKey))
}

func (s *Service) client() *plus.Client {
	return &plus.Client{Base: s.d.PlusBase, Key: s.key(), HTTP: s.d.PlusHTTP}
}

// Kick asks the worker to run a pass now (after a save commits).
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// HookPath is the webhook's public path. Cloudflare Access must let it through, like
// /api/hooks/google-calendar.
const HookPath = "/api/hooks/luma"

// Routes mounts the webhook on the server's mux.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+HookPath, s.hook)
}

// Run is the worker (status checks, Plus pushes, milestone alerts). It returns when ctx ends
// and the call it is on has finished.
func (s *Service) Run(ctx context.Context) {
	if err := s.olderPlanOff(ctx); err != nil {
		s.d.Log.Warn("luma: turning Luma off for older versions failed", "error", err)
	}
	if err := s.queueUnread(ctx); err != nil {
		s.d.Log.Warn("luma: queueing status reads failed", "error", err)
	}
	s.run(ctx)
}
