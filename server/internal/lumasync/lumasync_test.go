package lumasync

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/lumasync/lumamock"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

// fakeProvider is a provider whose answers a test sets.
type fakeProvider struct {
	mu    sync.Mutex
	snaps []*Snapshot
	err   error
	reads int
}

func (f *fakeProvider) Publish(_ context.Context, e Event) (Link, error) {
	return Link{EventID: e.ID, URL: e.LumaURL}, nil
}
func (f *fakeProvider) Update(context.Context, Link, Event) error { return nil }
func (f *fakeProvider) Status(context.Context, Link) (*Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.err != nil {
		return nil, f.err
	}
	s := f.snaps[0]
	if len(f.snaps) > 1 {
		f.snaps = f.snaps[1:]
	}
	return s, nil
}
func (f *fakeProvider) Guests(context.Context, Link) ([]Guest, error)        { return nil, ErrOff }
func (f *fakeProvider) SetGuest(context.Context, Link, string, string) error { return ErrOff }

type env struct {
	t      *testing.T
	db     *store.DB
	s      *Service
	now    time.Time
	alerts *[]string
	ctx    context.Context
}

func n(v int) *int { return &v }

func newEnv(t *testing.T, d Deps) *env {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/luma.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, now: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC), ctx: context.Background()}
	var mu sync.Mutex
	var sent []string
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		sent = append(sent, string(b))
		mu.Unlock()
		w.WriteHeader(204)
	}))
	t.Cleanup(discord.Close)
	e.alerts = &sent
	d.DB, d.Now, d.Log = db, func() time.Time { return e.now }, slog.New(slog.NewTextHandler(io.Discard, nil))
	d.Alerts = notify.NewAlerter(discord.URL, d.Log)
	d.FreeGap = time.Millisecond
	if d.AppURL == "" {
		d.AppURL = "https://dash.example.org"
	}
	e.s = New(d)
	return e
}

// allowed is the commit of a caller whose permission still holds.
func allowed(*store.Queries) error { return nil }

func (e *env) write(fn func(w *store.Queries) error) {
	e.t.Helper()
	if err := e.db.Write(e.ctx, fn); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) event(id, status, lumaURL string, starts time.Time) {
	e.t.Helper()
	ev := store.Event{ID: id, Name: "Demo night " + id, StartsAt: starts.UTC().Format("2006-01-02T15:04:05.000Z"), Status: status, DesignNeed: "unknown", CreatedAt: store.Ms(e.now.UnixMilli()), UpdatedAt: store.Ms(e.now.UnixMilli())}
	end := starts.Add(2 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	ev.EndsAt = &end
	loc, desc := "Room 101", "Bring a **laptop**."
	ev.Location, ev.Description = &loc, &desc
	if lumaURL != "" {
		ev.LumaURL = &lumaURL
	}
	e.write(func(w *store.Queries) error { return w.InsertEvent(e.ctx, ev) })
}

func (e *env) plan(p string) {
	e.t.Helper()
	e.write(func(w *store.Queries) error { _, err := e.s.SetPlan(e.ctx, w, p, ""); return err })
}

func (e *env) saved(id string, noLuma *bool) {
	e.t.Helper()
	e.write(func(w *store.Queries) error { return e.s.Saved(e.ctx, w, id, noLuma) })
}

func (e *env) view(id string) *View {
	e.t.Helper()
	ev, err := e.db.Read().EventByID(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	v, err := e.s.View(e.ctx, e.db.Read(), ev)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *env) scalar(query string, args ...any) any {
	e.t.Helper()
	var v any
	if err := e.db.Read().Conn().QueryRowContext(e.ctx, query, args...).Scan(&v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func TestNextCheckSchedule(t *testing.T) {
	end := time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)
	cases := []struct {
		now  time.Time
		want time.Duration // after now; -1 for stop
	}{
		{end.Add(-48 * time.Hour), 30 * time.Minute},
		{end.Add(-time.Minute), 30 * time.Minute},
		{end.Add(time.Minute), 24 * time.Hour},
		{end.Add(29 * 24 * time.Hour), 24 * time.Hour},
		{end.Add(30*24*time.Hour + time.Minute), -1},
	}
	for _, c := range cases {
		got := NextCheck(c.now, end)
		if c.want < 0 && !got.IsZero() || c.want >= 0 && got.Sub(c.now) != c.want {
			t.Errorf("at %v: %v", c.now, got)
		}
	}
}

// On Free, chosen or by default, a new event needs its Luma link unless it is No Luma;
// No Luma and Plus never do.
func TestFreeNeedsALinkOnCreate(t *testing.T) {
	e := newEnv(t, Deps{Host: func(k string) string {
		if k == managed.LumaAPIKey {
			return "secret-key"
		}
		return ""
	}})
	check := func(in SaveCheck) string {
		msg, err := e.s.CheckSave(e.ctx, e.db.Read(), "", in)
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	yes := true
	freeRule := func(why string) {
		t.Helper()
		if check(SaveCheck{Create: true}) == "" || check(SaveCheck{Create: true, NoLuma: &yes}) != "" || check(SaveCheck{Create: true, LumaURL: "https://lu.ma/x"}) != "" || check(SaveCheck{}) != "" {
			t.Fatal(why)
		}
	}
	freeRule("default Free link rule")
	e.plan(PlanNone)
	if check(SaveCheck{Create: true}) != "" {
		t.Fatal("No Luma plan asked for a link")
	}
	e.plan(PlanFree)
	freeRule("Free link rule")
	e.plan(PlanPlus)
	if check(SaveCheck{Create: true}) != "" {
		t.Fatal("Plus asked for a link")
	}
}

// The plan in force: Free when no owner has chosen one, an explicit No Luma kept, and Plus
// without a key running as Free until a key is saved.
func TestEffectivePlan(t *testing.T) {
	e := newEnv(t, Deps{Dir: managed.Dir{Path: t.TempDir()}})
	// Default Free was never switched to, so start queues the linked events never read.
	e.event("ev-old", "published", "https://lu.ma/old", e.now.Add(48*time.Hour))
	if err := e.s.queueUnread(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id = 'ev-old'`) != e.now.UnixMilli() {
		t.Fatal("the linked event was not queued")
	}
	want := func(chosen, plan, reason string) {
		t.Helper()
		st, err := e.s.Settings(e.ctx, e.db.Read())
		if err != nil {
			t.Fatal(err)
		}
		if p, _ := e.s.Plan(e.ctx); st.Plan != chosen || st.EffectivePlan != plan || st.PlanReason != reason || p != plan {
			t.Fatalf("want %s/%s/%s, got %s/%s/%s, Plan %s", chosen, plan, reason, st.Plan, st.EffectivePlan, st.PlanReason, p)
		}
	}
	want(PlanFree, PlanFree, ReasonDefault)
	e.plan(PlanNone)
	want(PlanNone, PlanNone, ReasonChosen)
	e.plan(PlanPlus)
	want(PlanPlus, PlanFree, ReasonNoKey)
	e.event("ev-k", "published", "https://lu.ma/k", e.now.Add(96*time.Hour))
	e.saved("ev-k", nil)
	if v := e.view("ev-k"); v.Plan != PlanFree {
		t.Fatalf("view plan %s", v.Plan)
	}
	if e.scalar(`SELECT count(*) FROM luma_links WHERE push_pending = 1`) != int64(0) {
		t.Fatal("Plus work queued without a key")
	}
	// Saving a key brings Plus back and adopts the events that link to Luma.
	if err := e.s.SaveKey(e.ctx, "secret-key", allowed); err != nil {
		t.Fatal(err)
	}
	want(PlanPlus, PlanPlus, ReasonChosen)
	if e.scalar(`SELECT push_pending FROM luma_links WHERE event_id = 'ev-k'`) != int64(1) {
		t.Fatal("the linked event was not adopted")
	}
	if err := e.s.RemoveKey(e.ctx, allowed); err != nil {
		t.Fatal(err)
	}
	want(PlanPlus, PlanFree, ReasonNoKey)
}

// When queueing fails after the key file changed, the key change is undone: the API reports
// the failure and a retry still sees the plan change and queues its work.
func TestKeyChangeIsUndoneWhenQueueingFails(t *testing.T) {
	dir := managed.Dir{Path: t.TempDir()}
	e := newEnv(t, Deps{Dir: dir})
	e.plan(PlanPlus)
	e.event("ev-u", "published", "https://lu.ma/u", e.now.Add(96*time.Hour))
	fail := func(table string) {
		e.write(func(w *store.Queries) error {
			return w.Exec(e.ctx, `CREATE TRIGGER luma_fail BEFORE INSERT ON `+table+` BEGIN SELECT RAISE(ABORT, 'queue failed'); END`)
		})
	}
	healed := func() {
		e.write(func(w *store.Queries) error { return w.Exec(e.ctx, `DROP TRIGGER luma_fail`) })
	}
	// Saving the key: the Plus adoption fails, so the key is not left saved.
	fail("luma_links")
	if err := e.s.SaveKey(e.ctx, "secret-key", allowed); err == nil {
		t.Fatal("a failed adoption was not reported")
	}
	if _, _, ok, _ := dir.Read(managed.LumaAPIKey); ok {
		t.Fatal("the key stayed saved after the transaction failed")
	}
	healed()
	if err := e.s.SaveKey(e.ctx, "secret-key", allowed); err != nil {
		t.Fatal(err)
	}
	if e.scalar(`SELECT push_pending FROM luma_links WHERE event_id = 'ev-u'`) != int64(1) {
		t.Fatal("the retry did not adopt the linked event")
	}
	// Removing the key: the Free status reads fail to queue, so the key is put back.
	fail("luma_status")
	if err := e.s.RemoveKey(e.ctx, allowed); err == nil {
		t.Fatal("a failed queue was not reported")
	}
	if v, _, ok, _ := dir.Read(managed.LumaAPIKey); !ok || v != "secret-key" {
		t.Fatal("the key was not put back after the transaction failed")
	}
	healed()
	if err := e.s.RemoveKey(e.ctx, allowed); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.s.Plan(e.ctx); p != PlanFree {
		t.Fatalf("plan after removing the key %s", p)
	}
}

// Free reads the page on a schedule, keeps the last good values when a read fails, and
// sends each milestone once.
func TestFreeStatusRefreshAndMilestones(t *testing.T) {
	fake := &fakeProvider{snaps: []*Snapshot{
		{Registered: n(60), Capacity: n(100), Registration: RegOpen},
		{Registered: n(100), Capacity: n(100), Registration: RegWaitlist, ApprovalRequired: new(bool)},
	}}
	e := newEnv(t, Deps{Provider: func(plan string) Provider {
		if plan == PlanFree {
			return fake
		}
		return noneProvider{}
	}})
	starts := e.now.Add(72 * time.Hour)
	e.event("ev-1", "published", "https://lu.ma/demo", starts)
	e.plan(PlanNone)
	e.plan(PlanFree)
	e.s.Pass(e.ctx)
	v := e.view("ev-1")
	if *v.Registered != 60 || *v.Capacity != 100 || *v.Registration != RegOpen || *v.Phase != "upcoming" || v.Unavailable || *v.CheckedAt != e.now.UnixMilli() {
		t.Fatalf("first read %+v", v)
	}
	if got := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id='ev-1'`); got != e.now.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("next check %v", got)
	}
	if len(*e.alerts) != 1 || !strings.Contains((*e.alerts)[0], "half full (60 of 100)") {
		t.Fatalf("alerts %v", *e.alerts)
	}
	// Not due yet: no read.
	e.now = e.now.Add(10 * time.Minute)
	e.s.Pass(e.ctx)
	if fake.reads != 1 {
		t.Fatalf("read before due: %d", fake.reads)
	}
	e.now = e.now.Add(25 * time.Minute)
	e.s.Pass(e.ctx)
	if v := e.view("ev-1"); *v.Registration != RegWaitlist {
		t.Fatalf("second read %+v", v)
	}
	if len(*e.alerts) != 3 {
		t.Fatalf("sold out and waitlist should fire once each: %v", *e.alerts)
	}
	// A failing read keeps the last good values and says when it was checked.
	fake.err = errors.New("the page has no Luma event data")
	e.now = e.now.Add(time.Minute)
	if err := e.s.Refresh(e.ctx, "ev-1"); err == nil {
		t.Fatal("refresh hid the error")
	}
	v = e.view("ev-1")
	if !v.Unavailable || *v.Registered != 100 || *v.CheckedAt == *v.OkAt {
		t.Fatalf("after failure %+v", v)
	}
	if err := e.s.Refresh(e.ctx, "ev-1"); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("second refresh within a minute: %v", err)
	}
	// Milestones never fire twice, even when reached again.
	fake.err = nil
	e.now = e.now.Add(2 * time.Minute)
	if err := e.s.Refresh(e.ctx, "ev-1"); err != nil {
		t.Fatal(err)
	}
	if len(*e.alerts) != 3 {
		t.Fatalf("milestone repeated: %v", *e.alerts)
	}
	// After the event, daily; No Luma stops the reads.
	e.now = starts.Add(3 * time.Hour)
	e.write(func(w *store.Queries) error { return checkSoon(e.ctx, w, "ev-1", e.now.UnixMilli()) })
	e.s.Pass(e.ctx)
	if got := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id='ev-1'`); got != e.now.Add(24*time.Hour).UnixMilli() {
		t.Fatalf("after the event %v", got)
	}
	if v := e.view("ev-1"); *v.Phase != "ended" {
		t.Fatalf("phase %v", *v.Phase)
	}
	yes := true
	e.saved("ev-1", &yes)
	e.write(func(w *store.Queries) error { return checkSoon(e.ctx, w, "ev-1", e.now.UnixMilli()) })
	reads := fake.reads
	e.s.Pass(e.ctx)
	if fake.reads != reads || e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id='ev-1'`) != nil {
		t.Fatal("No Luma event was still read")
	}
	if v := e.view("ev-1"); !v.NoLuma || v.Registered != nil {
		t.Fatalf("no luma view %+v", v)
	}
}

func plusEnv(t *testing.T) (*env, *lumamock.Server) {
	mock := lumamock.New(t, "secret-key")
	e := newEnv(t, Deps{PlusBase: mock.URL, PlusHTTP: mock.Server.Client(), Host: func(k string) string {
		switch k {
		case managed.LumaAPIKey:
			return "secret-key"
		case managed.LumaWebhookSecret:
			return mock.Secret
		}
		return ""
	}})
	return e, mock
}

// Plus creates the Luma event when the event is published, pushes edits, reads guests,
// matches members, and approves guests.
func TestPlusPublishUpdateAndGuests(t *testing.T) {
	e, mock := plusEnv(t)
	msg, err := e.s.TestKey(e.ctx)
	if err != nil || !strings.Contains(msg, "CSEED") {
		t.Fatalf("test key %q %v", msg, err)
	}
	e.plan(PlanPlus)
	e.event("ev-p", "draft", "", e.now.Add(96*time.Hour))
	e.saved("ev-p", nil)
	e.s.Pass(e.ctx)
	if mock.Called("POST /v1/events/create") != 0 {
		t.Fatal("a draft was published")
	}
	e.write(func(w *store.Queries) error {
		return w.UpdateEvent(e.ctx, "ev-p", store.EventPatch{Status: store.Opt[string]{Set: true, V: "published"}}, e.now.UnixMilli())
	})
	e.saved("ev-p", nil)
	e.s.Pass(e.ctx)
	body := mock.Last("POST /v1/events/create")
	if body == nil || body["name"] != "Demo night ev-p" || body["timezone"] != "America/Los_Angeles" || body["description_md"] != "Bring a **laptop**." ||
		body["geo_address_json"].(map[string]any)["address"] != "Room 101" {
		t.Fatalf("create body %v", body)
	}
	v := e.view("ev-p")
	if v.LumaEventID == nil || !strings.HasPrefix(*v.LumaEventID, "evt-") || v.URL == nil || v.SyncError != nil {
		t.Fatalf("link %+v", v)
	}
	lumaID := *v.LumaEventID
	// An edit goes to Luma as an update.
	e.write(func(w *store.Queries) error {
		return w.UpdateEvent(e.ctx, "ev-p", store.EventPatch{Name: store.Opt[string]{Set: true, V: "Demo night (moved)"}}, e.now.UnixMilli())
	})
	e.saved("ev-p", nil)
	e.s.Pass(e.ctx)
	if b := mock.Last("POST /v1/events/update"); b == nil || b["event_id"] != lumaID || b["name"] != "Demo night (moved)" || b["suppress_email"] != true {
		t.Fatalf("update body %v", b)
	}
	if mock.Called("POST /v1/events/create") != 1 {
		t.Fatal("created twice")
	}
	// Guests: counts, check-ins and member matching.
	e.write(func(w *store.Queries) error {
		return w.Exec(e.ctx, `INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES('m-1','Ada','L','ada@uw.edu','2026-01-01',0,'{}')`)
	})
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-1", Email: "Ada@UW.edu", Name: "Ada", Status: "approved", RegisteredAt: "2026-11-20T10:00:00Z", CheckedInAt: "2026-12-05T18:05:00Z"})
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-2", Email: "guest@example.org", Name: "Guest", Status: "pending_approval", RegisteredAt: "2026-11-21T10:00:00Z"})
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-3", Email: "wait@example.org", Status: "waitlist", RegisteredAt: "2026-11-22T10:00:00Z"})
	mock.PageSize = 2
	e.now = e.now.Add(time.Hour)
	e.s.Pass(e.ctx)
	rows, counts, err := e.s.Guests(e.ctx, e.db.Read(), "ev-p")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || counts.Approved != 1 || counts.Pending != 1 || counts.Waitlist != 1 || counts.CheckedIn != 1 || counts.Registered != 1 {
		t.Fatalf("guests %+v %+v", rows, counts)
	}
	for _, g := range rows {
		if (g.Email == "ada@uw.edu") != (g.MemberID != nil) {
			t.Fatalf("member match %+v", g)
		}
	}
	if got := e.scalar(`SELECT count(*) FROM event_guests WHERE event_id='ev-p' AND luma_guest_id IS NOT NULL`); got != int64(3) {
		t.Fatalf("attendance mirror %v", got)
	}
	if err := e.s.SetGuest(e.ctx, "ev-p", "gst-2", "approved", allowed); err != nil {
		t.Fatal(err)
	}
	if b := mock.Last("POST /v1/events/guests/update-status"); b["guest_id"] != "gst-2" || b["status"] != "approved" {
		t.Fatalf("approve %v", b)
	}
	// The attendance copy changes at once, not at the next check.
	if got := e.scalar(`SELECT approval_status FROM event_guests WHERE event_id='ev-p' AND luma_guest_id='gst-2'`); got != "approved" {
		t.Fatalf("attendance mirror after approve: %v", got)
	}
	if _, c, _ := e.s.Guests(e.ctx, e.db.Read(), "ev-p"); c.Registered != 2 || c.Pending != 0 {
		t.Fatalf("counts after approve %+v", c)
	}
	if err := e.s.SetGuest(e.ctx, "ev-p", "gst-404", "declined", allowed); !errors.Is(err, ErrNoGuest) {
		t.Fatalf("unknown guest %v", err)
	}
}

// Switching to Plus adopts upcoming events that already link to Luma, by their Luma id,
// without creating or overwriting anything.
func TestPlusAdoptsLinkedEvents(t *testing.T) {
	e, mock := plusEnv(t)
	mock.AddEvent(lumamock.Event{ID: "evt-existing", Name: "On Luma", StartAt: "2026-12-10T02:00:00Z", EndAt: "2026-12-10T04:00:00Z", Timezone: "America/Los_Angeles"}, "demo-night")
	e.event("ev-a", "published", "https://lu.ma/demo-night", e.now.Add(9*24*time.Hour))
	e.event("ev-old", "published", "https://lu.ma/old", e.now.Add(-9*24*time.Hour))
	e.plan(PlanPlus)
	e.s.Pass(e.ctx)
	if mock.Called("POST /v1/events/create") != 0 || mock.Called("POST /v1/events/update") != 0 {
		t.Fatal("adoption wrote to Luma")
	}
	if v := e.view("ev-a"); v.LumaEventID == nil || *v.LumaEventID != "evt-existing" {
		t.Fatalf("adopted %+v", v)
	}
	if v := e.view("ev-old"); v.LumaEventID != nil {
		t.Fatal("a past event was adopted")
	}
	// A link Luma cannot resolve is an error on the event, never a new Luma event.
	e.event("ev-bad", "published", "https://lu.ma/no-such-event", e.now.Add(9*24*time.Hour))
	for _, status := range []int{0, 404} { // Luma's "no entity" answer, then a plain 404
		mock.After = func(op string) int {
			if op == "GET /v1/entities/lookup" {
				return status
			}
			return 0
		}
		e.saved("ev-bad", nil)
		e.s.Pass(e.ctx)
		if n := mock.Called("POST /v1/events/create"); n != 0 {
			t.Fatalf("lookup status %d: created %d Luma events for an unresolved link", status, n)
		}
		if v := e.view("ev-bad"); v.LumaEventID != nil || v.SyncError == nil || !strings.Contains(*v.SyncError, "fix the Luma link") {
			t.Fatalf("lookup status %d: unresolved link %+v", status, v)
		}
	}
	mock.After = nil
	// The corrected link is adopted at once and clears the error.
	mock.AddEvent(lumamock.Event{ID: "evt-fixed", Name: "Fixed", StartAt: "2026-12-10T02:00:00Z", EndAt: "2026-12-10T04:00:00Z", Timezone: "America/Los_Angeles"}, "right-link")
	e.write(func(w *store.Queries) error {
		return w.UpdateEvent(e.ctx, "ev-bad", store.EventPatch{LumaURL: store.Opt[string]{Set: true, V: "https://lu.ma/right-link"}}, e.now.UnixMilli())
	})
	e.saved("ev-bad", nil)
	e.s.Pass(e.ctx)
	if v := e.view("ev-bad"); v.LumaEventID == nil || *v.LumaEventID != "evt-fixed" || v.SyncError != nil {
		t.Fatalf("corrected link %+v", v)
	}
	if mock.Called("POST /v1/events/create") != 0 || mock.Called("POST /v1/events/update") != 0 {
		t.Fatal("adoption wrote to Luma")
	}
}

// When the read after a create fails, the new Luma id is kept: the next try sends the event's
// details to that Luma event and reads its link, and creates nothing.
func TestPlusFailedReadAfterCreateKeepsTheLumaEvent(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-r", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-r", nil)
	mock.After = func(op string) int {
		if op == "GET /v1/events/get" {
			return 500
		}
		return 0
	}
	e.s.Pass(e.ctx)
	first := e.view("ev-r")
	if first.SyncError == nil || !strings.Contains(*first.SyncError, "500") {
		t.Fatalf("the failed read is not shown: %+v", first)
	}
	mock.After = nil
	e.write(func(w *store.Queries) error {
		return w.UpdateEvent(e.ctx, "ev-r", store.EventPatch{Name: store.Opt[string]{Set: true, V: "Edited meanwhile"}}, e.now.UnixMilli())
	})
	e.now = e.now.Add(retryPush + time.Minute)
	e.s.Pass(e.ctx)
	if n := mock.Called("POST /v1/events/create"); n != 1 {
		t.Fatalf("created %d Luma events", n)
	}
	v := e.view("ev-r")
	if first.LumaEventID == nil || v.LumaEventID == nil || *v.LumaEventID != *first.LumaEventID || v.URL == nil || v.SyncError != nil {
		t.Fatalf("after the retry %+v, before %+v", v, first)
	}
	if b := mock.Last("POST /v1/events/update"); b == nil || b["event_id"] != *v.LumaEventID || b["name"] != "Edited meanwhile" {
		t.Fatalf("update body %v", b)
	}
	if e.scalar(`SELECT push_pending FROM luma_links WHERE event_id = 'ev-r'`) != int64(0) {
		t.Fatal("still queued")
	}
}

// What happens here while Luma makes the event does not lose its id.
func TestPlusKeepsTheNewLumaIDWhateverHappensMeanwhile(t *testing.T) {
	during := func(t *testing.T, change func(e *env, stop context.CancelFunc) error) (*env, *lumamock.Server, error) {
		e, mock := plusEnv(t)
		e.plan(PlanPlus)
		e.event("ev-m", "published", "", e.now.Add(96*time.Hour))
		e.saved("ev-m", nil)
		ctx, stop := context.WithCancel(e.ctx)
		defer stop()
		mock.After = func(op string) int {
			if op == "POST /v1/events/create" {
				if err := change(e, stop); err != nil {
					t.Error(err)
				}
			}
			return 0
		}
		err := e.s.push(ctx, "ev-m")
		mock.After = nil
		return e, mock, err
	}
	again := func(t *testing.T, e *env, mock *lumamock.Server) {
		t.Helper()
		e.now = e.now.Add(retryPush + time.Minute)
		e.s.Pass(e.ctx)
		if n := mock.Called("POST /v1/events/create"); n != 1 {
			t.Fatalf("created %d Luma events", n)
		}
		if v := e.view("ev-m"); v.LumaEventID == nil || v.URL == nil || v.SyncError != nil {
			t.Fatalf("link %+v", v)
		}
	}
	t.Run("the server stops", func(t *testing.T) {
		e, mock, err := during(t, func(_ *env, stop context.CancelFunc) error { stop(); return nil })
		if err == nil {
			t.Fatal("the push outlived the stop")
		}
		again(t, e, mock)
	})
	t.Run("No Luma is chosen", func(t *testing.T) {
		choose := func(e *env, noLuma bool) error {
			return e.db.Write(e.ctx, func(w *store.Queries) error { return e.s.Saved(e.ctx, w, "ev-m", &noLuma) })
		}
		e, mock, err := during(t, func(e *env, _ context.CancelFunc) error { return choose(e, true) })
		if err != nil {
			t.Fatal(err)
		}
		if v := e.view("ev-m"); !v.NoLuma || v.LumaEventID == nil {
			t.Fatalf("link %+v", v)
		}
		if err := choose(e, false); err != nil {
			t.Fatal(err)
		}
		again(t, e, mock)
	})
	t.Run("the event is deleted", func(t *testing.T) {
		e, mock, err := during(t, func(e *env, _ context.CancelFunc) error {
			return e.db.Write(e.ctx, func(w *store.Queries) error { return w.Exec(e.ctx, `DELETE FROM events WHERE id = 'ev-m'`) })
		})
		// Nothing is left to link: the error names the Luma event, so it can be removed there.
		if err == nil || !strings.Contains(err.Error(), "evt-") {
			t.Fatalf("push error %v", err)
		}
		e.s.Pass(e.ctx)
		if n := mock.Called("POST /v1/events/create"); n != 1 {
			t.Fatalf("created %d Luma events", n)
		}
	})
}

// A stop while the cover uploads creates nothing: the event would be made without its cover.
func TestPlusStopDuringTheCoverCreatesNothing(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-c", "published", "", e.now.Add(96*time.Hour))
	e.write(func(w *store.Queries) error {
		return w.PutEventCover(e.ctx, store.Cover{EventID: "ev-c", MimeType: "image/png", Bytes: []byte("png"), Filename: "c.png", UpdatedAt: 1})
	})
	e.saved("ev-c", nil)
	ctx, stop := context.WithCancel(e.ctx)
	mock.After = func(op string) int {
		if op == "POST /v1/images/create-upload-url" {
			stop()
		}
		return 0
	}
	if err := e.s.push(ctx, "ev-c"); !errors.Is(err, context.Canceled) {
		t.Fatalf("push error %v", err)
	}
	if n := mock.Called("POST /v1/events/create"); n != 0 {
		t.Fatalf("created %d Luma events", n)
	}
}

// The webhook needs a valid signature, applies Luma's change unless the dashboard's is
// newer, records it in the event's history, and skips repeats.
func TestPlusWebhook(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-w", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-w", nil)
	e.s.Pass(e.ctx)
	lumaID := *e.view("ev-w").LumaEventID
	mux := http.NewServeMux()
	e.s.Routes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	hookURL := srv.URL + HookPath

	data := mock.EventJSON(lumaID)
	data["name"] = "Renamed on Luma"
	data["max_capacity"] = 80
	// Unsigned or wrongly signed: refused.
	req, _ := http.NewRequest(http.MethodPost, hookURL, strings.NewReader(`{"type":"event.updated","data":{}}`))
	req.Header.Set("Webhook-Signature", "t=1,v1=00")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("bad signature: %v %v", res, err)
	}
	stale := e.now.Add(-time.Hour)
	if res, _ := mock.Hook(hookURL, "msg-old", "event.updated", data, stale); res.StatusCode != 401 {
		t.Fatalf("stale delivery %d", res.StatusCode)
	}
	// Luma's change is newer: applied and recorded.
	e.now = e.now.Add(time.Minute)
	res, err := mock.Hook(hookURL, "msg-1", "event.updated", data, e.now)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("hook %v %v", res, err)
	}
	got, _ := e.db.Read().EventByID(e.ctx, "ev-w")
	if got.Name != "Renamed on Luma" || *got.Capacity != 80 {
		t.Fatalf("not applied %+v", got)
	}
	if h := e.scalar(`SELECT after_json FROM audit_log WHERE entity_id='ev-w' AND action='event.updated'`); !strings.Contains(h.(string), `"source":"luma"`) {
		t.Fatalf("history %v", h)
	}
	// A repeat is skipped.
	res, _ = mock.Hook(hookURL, "msg-1", "event.updated", data, e.now)
	b, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(b), "duplicate") {
		t.Fatalf("repeat %s", b)
	}
	// The dashboard's later edit wins over an older Luma change, and is sent again.
	e.now = e.now.Add(time.Minute)
	e.write(func(w *store.Queries) error {
		return w.UpdateEvent(e.ctx, "ev-w", store.EventPatch{Name: store.Opt[string]{Set: true, V: "Dashboard name"}}, e.now.UnixMilli())
	})
	data["name"] = "Older Luma name"
	res, _ = mock.Hook(hookURL, "msg-2", "event.updated", data, e.now.Add(-30*time.Second))
	b, _ = io.ReadAll(res.Body)
	got, _ = e.db.Read().EventByID(e.ctx, "ev-w")
	if !strings.Contains(string(b), "dashboard newer") || got.Name != "Dashboard name" {
		t.Fatalf("conflict %s %+v", b, got)
	}
	if e.scalar(`SELECT count(*) FROM audit_log WHERE entity_id='ev-w' AND action='event.luma_conflict'`) != int64(1) || e.scalar(`SELECT push_pending FROM luma_links WHERE event_id='ev-w'`) != int64(1) {
		t.Fatal("conflict not recorded or not resent")
	}
	// A guest registering arrives by webhook.
	res, _ = mock.Hook(hookURL, "msg-3", "guest.registered", map[string]any{"id": "gst-9", "user_email": "new@example.org", "user_name": "New", "approval_status": "approved",
		"registered_at": "2026-12-01T18:00:00Z", "event_tickets": []any{}, "event": map[string]any{"id": lumaID}}, e.now)
	if res.StatusCode != 200 || e.scalar(`SELECT status FROM luma_guests WHERE guest_id='gst-9'`) != "approved" {
		t.Fatal("guest webhook")
	}
	// Cancelled on Luma: cancelled here.
	res, _ = mock.Hook(hookURL, "msg-4", "event.canceled", data, e.now)
	if got, _ := e.db.Read().EventByID(e.ctx, "ev-w"); res.StatusCode != 200 || got.Status != "cancelled" {
		t.Fatalf("cancel %+v", got)
	}
}

func TestRegisterWebhookSavesNothingVisible(t *testing.T) {
	e, mock := plusEnv(t)
	dir := managed.Dir{Path: t.TempDir()}
	e.s.d.Dir = dir
	if err := e.s.RegisterWebhook(e.ctx, "", allowed, allowed); err != nil {
		t.Fatal(err)
	}
	if mock.HookURL != "https://dash.example.org/api/hooks/luma" {
		t.Fatalf("hook url %s", mock.HookURL)
	}
	// Registering the webhook is not a plan choice: a plan never chosen stays Free (default).
	if e.scalar(`SELECT updated_at IS NULL FROM luma_settings WHERE id = 1`) != int64(1) {
		t.Fatal("registering the webhook set updated_at")
	}
	if st, _ := e.s.Settings(e.ctx, e.db.Read()); st.PlanReason != ReasonDefault || st.EffectivePlan != PlanFree {
		t.Fatalf("registering the webhook chose a plan: %+v", st)
	}
	if v, _, ok, _ := dir.Read(managed.LumaWebhookSecret); !ok || v != mock.Secret {
		t.Fatal("secret not saved")
	}
	// Registering again (say the id was never saved) replaces the webhook: Luma keeps one,
	// and webhooks for other addresses are left alone.
	mock.Webhooks["whk-other"] = map[string]any{"id": "whk-other", "url": "https://elsewhere.example.org/hook"}
	e.write(func(w *store.Queries) error { return w.Exec(e.ctx, `UPDATE luma_settings SET webhook_id = NULL`) })
	if err := e.s.RegisterWebhook(e.ctx, "", allowed, allowed); err != nil {
		t.Fatal(err)
	}
	ours := 0
	for _, h := range mock.Webhooks {
		if h["url"] == "https://dash.example.org/api/hooks/luma" {
			ours++
		}
	}
	if ours != 1 || mock.Webhooks["whk-other"] == nil {
		t.Fatalf("webhooks after registering again %v", mock.Webhooks)
	}
	st, err := e.s.Settings(e.ctx, e.db.Read())
	if err != nil || !st.WebhookRegistered || !st.KeySaved || !st.KeyFromHost {
		t.Fatalf("settings %+v %v", st, err)
	}
	if err := e.s.SaveKey(e.ctx, "bad key with spaces", allowed); !errors.Is(err, ErrBadKey) {
		t.Fatal("accepted a key with spaces")
	}
	if err := e.s.SaveKey(e.ctx, "secret-key-2", allowed); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.s.Settings(e.ctx, e.db.Read()); st.KeyFromHost || st.KeySavedAt == nil {
		t.Fatalf("saved key %+v", st)
	}
	if st, _ := e.s.Settings(e.ctx, e.db.Read()); st.PlanReason != ReasonDefault {
		t.Fatalf("registering the webhook chose a plan: %+v", st)
	}
	if e.s.key() != "secret-key-2" {
		t.Fatal("saved key not used")
	}
}

// A failed send is kept (shown on the event) and retried after retryPush, not every pass.
func TestPlusFailedSendIsRecordedAndBacksOff(t *testing.T) {
	mock := lumamock.New(t, "secret-key")
	e := newEnv(t, Deps{PlusBase: mock.URL, PlusHTTP: mock.Server.Client(), Host: func(string) string { return "wrong-key" }})
	e.plan(PlanPlus)
	e.event("ev-f", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-f", nil)
	e.s.Pass(e.ctx)
	v := e.view("ev-f")
	if v.SyncError == nil || !strings.Contains(*v.SyncError, "key") {
		t.Fatalf("sync error not kept: %+v", v)
	}
	if e.scalar(`SELECT pushed_at IS NOT NULL FROM luma_links WHERE event_id = 'ev-f'`) != int64(1) {
		t.Fatal("the attempt time was not kept")
	}
	e.now = e.now.Add(time.Minute)
	e.s.Pass(e.ctx)
	if got := e.scalar(`SELECT pushed_at FROM luma_links WHERE event_id = 'ev-f'`); got != e.now.Add(-time.Minute).UnixMilli() {
		t.Fatalf("retried within a minute: pushed_at %v", got)
	}
}

// guestFail reads a status but cannot read the guest list.
type guestFail struct{ fakeProvider }

func (g *guestFail) Guests(context.Context, Link) ([]Guest, error) {
	return nil, errors.New("Luma answered 500")
}

// A failed guest-list read keeps the fresh status, fires milestones, and is shown on its own.
func TestPlusGuestFailureKeepsTheStatus(t *testing.T) {
	fake := &guestFail{fakeProvider{snaps: []*Snapshot{{Registered: n(60), Capacity: n(100), Registration: RegOpen}}}}
	e := newEnv(t, Deps{Provider: func(string) Provider { return fake }, Host: func(string) string { return "secret-key" }})
	e.plan(PlanPlus)
	e.event("ev-g", "published", "", e.now.Add(72*time.Hour))
	e.write(func(w *store.Queries) error {
		return w.Exec(e.ctx, `INSERT INTO luma_links(event_id, luma_event_id, url) VALUES('ev-g','evt-g','https://luma.com/g')`)
	})
	if err := e.s.Refresh(e.ctx, "ev-g"); err != nil {
		t.Fatalf("a guest-list failure failed the refresh: %v", err)
	}
	v := e.view("ev-g")
	if v.Unavailable || v.Registered == nil || *v.Registered != 60 || v.GuestsError == nil || !strings.Contains(*v.GuestsError, "500") {
		t.Fatalf("view %+v", v)
	}
	if len(*e.alerts) != 1 || !strings.Contains((*e.alerts)[0], "half full") {
		t.Fatalf("milestone not fired: %v", *e.alerts)
	}
}

// A tentative event (no date) is read daily for 30 days after its last edit and fires no
// milestones.
func TestTentativeEventIsReadDailyThenStops(t *testing.T) {
	fake := &fakeProvider{snaps: []*Snapshot{{Registered: n(90), Capacity: n(100), Registration: RegOpen}}}
	e := newEnv(t, Deps{Provider: func(string) Provider { return fake }})
	e.event("ev-t", "published", "https://lu.ma/tbd", e.now)
	e.write(func(w *store.Queries) error {
		return w.Exec(e.ctx, `UPDATE events SET starts_at = NULL, ends_at = NULL, starts_at_ms = NULL, tentative_from = '2027-01-10', tentative_to = '2027-01-20' WHERE id = 'ev-t'`)
	})
	e.plan(PlanFree)
	e.saved("ev-t", nil)
	e.s.Pass(e.ctx)
	if got := e.scalar(`SELECT next_check_at FROM luma_status WHERE event_id='ev-t'`); got != e.now.Add(24*time.Hour).UnixMilli() {
		t.Fatalf("next check %v", got)
	}
	if len(*e.alerts) != 0 {
		t.Fatalf("a tentative event fired %v", *e.alerts)
	}
	if got := NextCheckTentative(e.now.Add(31*24*time.Hour), e.now); !got.IsZero() {
		t.Fatalf("still reading after 30 days: %v", got)
	}
}

// Truncation never splits a character.
func TestClipKeepsWholeCharacters(t *testing.T) {
	s := strings.Repeat("a", 4999) + "é" + "tail" // é is 2 bytes and straddles byte 5000
	got := luma.Clip(s, 5000)
	if !utf8.ValidString(got) || len(got) != 4999 {
		t.Fatalf("clip gave %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	if got := short(errors.New(strings.Repeat("x", 299) + "😀")); !utf8.ValidString(got) || len(got) != 299 {
		t.Fatalf("short gave %q", got[len(got)-3:])
	}
	if luma.Clip("café", 10) != "café" {
		t.Fatal("clip changed a short string")
	}
}

// Plus writes through the matcher the CSV import uses, so an API read updates the rows a CSV
// made, and it fills the event's Luma hosts.
func TestPlusSharesTheGuestMatcherAndReadsHosts(t *testing.T) {
	e, mock := plusEnv(t)
	e.plan(PlanPlus)
	e.event("ev-p", "published", "", e.now.Add(96*time.Hour))
	e.saved("ev-p", nil)
	e.s.Pass(e.ctx)
	lumaID := *e.view("ev-p").LumaEventID
	e.write(func(w *store.Queries) error {
		if err := w.Exec(e.ctx, `INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES('m-1','Ada','Lovell','ada@uw.example','2026-01-01',0,'{}')`); err != nil {
			return err
		}
		if err := w.Exec(e.ctx, `INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('ada@home.example','m-1',1)`); err != nil {
			return err
		}
		gid := "gst-1"
		_, err := w.AttachGuests(e.ctx, "ev-p", []store.GuestIn{{Email: "lena@mail.example", LumaGuestID: &gid}}, store.GuestSource{Kind: store.SourceCSV}, 1)
		return err
	})
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-1", Email: "lena@mail.example", Name: "Lena", Status: "approved", RegisteredAt: "2026-11-20T10:00:00Z"})
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-2", Email: "Ada@home.example", Name: "Ada", Status: "approved", RegisteredAt: "2026-11-20T10:00:00Z"})
	mock.AddGuest(lumaID, lumamock.Guest{ID: "gst-3", Email: "al@mail.example", Name: "Ada Lovell", Status: "approved", RegisteredAt: "2026-11-20T10:00:00Z"})
	mock.Events[lumaID].Hosts = []lumamock.Host{{ID: "usr-1", Email: "ADA@uw.example", Name: "Ada"}, {ID: "usr-2", Email: "lena@mail.example", Name: "Lena"}}
	for range 2 {
		e.now = e.now.Add(time.Hour)
		e.s.Pass(e.ctx)
		if got := e.scalar(`SELECT group_concat(line, ' ') FROM (SELECT luma_guest_id || ':' || coalesce(member_id, 'attendee') || ':' || match || ':' || source AS line FROM event_guests ORDER BY luma_guest_id)`); got != "gst-1:attendee:none:csv gst-2:m-1:alias:api gst-3:attendee:name_pending:api" {
			t.Fatalf("guests %v", got)
		}
		if got := e.scalar(`SELECT group_concat(line, ' ') FROM (SELECT person_kind || ':' || rsvp || ':' || hosted AS line FROM person_events WHERE hosted ORDER BY person_kind)`); got != "attendee:1:1 member:1:1" {
			t.Fatalf("hosts %v", got)
		}
	}
	if got := e.scalar(`SELECT member_id FROM luma_guests WHERE guest_id = 'gst-2'`); got != "m-1" {
		t.Fatalf("Plus guest list member %v", got)
	}
	mock.Events[lumaID].Hosts = mock.Events[lumaID].Hosts[:1]
	e.now = e.now.Add(time.Hour)
	e.s.Pass(e.ctx)
	if got := e.scalar(`SELECT count(*) FROM event_luma_hosts`); got != int64(1) {
		t.Fatalf("a removed host stayed: %v", got)
	}
}

// A save that lands while a push waits for Luma stays queued: an edit goes to the same Luma
// event, and a changed link wins over the one the push was working on.
func TestPlusSaveDuringAPushIsKept(t *testing.T) {
	const create, get, update = "POST /v1/events/create", "GET /v1/events/get", "POST /v1/events/update"
	link := func(url string) store.EventPatch {
		return store.EventPatch{LumaURL: store.Opt[string]{Set: true, V: url}}
	}
	edit := store.EventPatch{Name: store.Opt[string]{Set: true, V: "Edited meanwhile"}}
	for _, c := range []struct {
		name, lumaURL, op string // the save lands during op
		patch             store.EventPatch
		creates           int
		linked            string // "": the Luma event made here
	}{
		{"an edit during the create", "", create, edit, 1, ""},
		{"an edit during the read", "", get, edit, 1, ""},
		{"a link during the create", "", create, link("https://lu.ma/second"), 1, "evt-second"},
		{"an edit while adopting", "https://lu.ma/first", get, edit, 0, "evt-first"},
		{"another link while adopting", "https://lu.ma/first", get, link("https://lu.ma/second"), 0, "evt-second"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, mock := plusEnv(t)
			mock.AddEvent(lumamock.Event{ID: "evt-first", StartAt: "2026-12-10T02:00:00Z", EndAt: "2026-12-10T04:00:00Z"}, "first")
			mock.AddEvent(lumamock.Event{ID: "evt-second", StartAt: "2026-12-10T02:00:00Z", EndAt: "2026-12-10T04:00:00Z"}, "second")
			e.plan(PlanPlus)
			e.event("ev-d", "published", c.lumaURL, e.now.Add(96*time.Hour))
			e.saved("ev-d", nil)
			done := false
			mock.After = func(op string) int {
				if op == c.op && !done {
					done = true
					was := e.get("ev-d")
					if err := e.db.Write(e.ctx, func(w *store.Queries) error {
						if err := w.UpdateEvent(e.ctx, "ev-d", c.patch, e.now.UnixMilli()); err != nil {
							return err
						}
						if err := e.s.Relinked(e.ctx, w, was); err != nil {
							return err
						}
						return e.s.Saved(e.ctx, w, "ev-d", nil)
					}); err != nil {
						t.Error(err)
					}
				}
				return 0
			}
			err := e.s.push(e.ctx, "ev-d")
			// Only a Luma event made here and left without a link is an error, which names it.
			if left := c.creates == 1 && c.linked != ""; left != (err != nil) || left && !strings.Contains(err.Error(), "evt-mock") {
				t.Fatalf("push error %v", err)
			}
			e.s.Pass(e.ctx)
			v := e.view("ev-d")
			if v.LumaEventID == nil || c.linked != "" && *v.LumaEventID != c.linked || v.URL == nil || v.SyncError != nil || mock.Called(create) != c.creates {
				t.Fatalf("link %+v, created %d", v, mock.Called(create))
			}
			if b := mock.Last(update); c.patch.Name.Set && (b == nil || b["event_id"] != *v.LumaEventID || b["name"] != "Edited meanwhile") {
				t.Fatalf("the edit was not sent: %v", b)
			}
			if e.scalar(`SELECT push_pending FROM luma_links WHERE event_id = 'ev-d'`) != int64(0) {
				t.Fatal("still queued")
			}
		})
	}
}
