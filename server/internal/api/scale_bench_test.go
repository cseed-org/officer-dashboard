package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/files"
	"officerdashboard/internal/seed"
	"officerdashboard/internal/store"
)

// Read endpoints on a club of made-up people, at three sizes. The members and events are the club's
// own estimate (2,000 to 10,000 members, hundreds of events), not a count of a real database; the
// rest is assumed, starting from the sizes of the older benchmarks here. "growth" is ten times "low".
//
//	go test -run '^$' -bench Scale ./internal/api
//
// PERF_DB_DIR keeps the generated databases, so two builds can be measured on the same files.
type scaleSize struct {
	name                                                                                            string
	members, events, guests, attendees, officers, requests, audit, designs, notes, contacts, weekly int
}

var scaleSizes = []scaleSize{
	{"low", 2000, 200, 100, 3000, 30, 300, 6000, 125, 1000, 100, 1},
	{"high", 10000, 500, 100, 10000, 60, 1000, 20000, 400, 3000, 300, 2},
	{"growth", 20000, 2000, 100, 30000, 100, 3000, 60000, 1250, 10000, 1000, 10},
}

var scalePaths = []struct{ name, path string }{
	{"members", "/api/members"},
	{"members-search", "/api/members?q=son1"},
	{"members-search-none", "/api/members?q=zzzzzz"},
	{"members-filter", "/api/members?campus=Seattle&officer=no"},
	{"members-export", "/api/members/export"},
	{"member", "/api/members/m-00043"},
	{"member-officer", "/api/members/m-00042"},
	{"widgets", "/api/cloudflare/widgets"},
	{"analytics-attendance", "/api/analytics/attendance"},
	{"analytics-growth", "/api/analytics/growth"},
	{"analytics-events", "/api/analytics/events"},
	{"analytics-people", "/api/analytics/people?list=active&limit=50"},
	{"person", "/api/people/m-00043"},
	{"person-officer", "/api/people/m-00042"},
	{"person-guest", "/api/people/a-00042"},
	{"people-reviews", "/api/people/reviews"},
	{"people-duplicates", "/api/people/duplicates"},
	{"officer-links", "/api/people/officer-links"},
	{"officers", "/api/officers"},
	{"officer", "/api/officers/user-priya"},
	{"officer-activity", "/api/officers/user-priya/activity"},
	{"admin-users", "/api/admin/users"},
	{"audit", "/api/admin/audit"},
	{"me", "/api/me"},
	{"me-stats", "/api/me/stats"},
	{"lookups", "/api/lookups"},
	{"overview", "/api/overview"},
	{"search", "/api/search?q=event"},
	{"events", "/api/events"},
	{"event", "/api/events/event-kickoff"},
	{"event-metrics", "/api/events/event-kickoff/metrics"},
	{"calendar", "/api/calendar/feed?start=2026-10-01&end=2026-11-01"},
	{"orgcal", "/api/orgcal/events?from=2026-10-01&to=2026-11-01"},
	{"programs", "/api/programs"},
	{"contacts", "/api/contacts"},
	{"requests", "/api/requests?scope=all"},
	{"request", "/api/requests/req-0002"},
	{"designs", "/api/design-requests"},
	{"finance-summary", "/api/finance/summary"},
	{"finance-budgets", "/api/finance/budgets"},
	{"finance-budget-vs-actual", "/api/finance/reports/budget-vs-actual"},
	{"finance-activities", "/api/finance/reports/statement-of-activities"},
	{"buildspace", "/api/buildspace-launchpad"},
}

// scaleChanged are also measured right after a member changed, when nothing kept from the member
// list may be used. The other figures are of a page that was read before.
var scaleChanged = []string{"members", "members-search", "officers", "person", "events", "overview", "analytics-events"}

// scaleFiles are receipts on local disk, by size. The larger one is the upload limit.
var scaleFiles = map[string]int{"receipt-1mb": 1 << 20, "receipt-10mb": 10 << 20}

// discard is a response that keeps only its status and length, so that the memory measured is the
// server's and not the recorder's.
type discard struct {
	h      http.Header
	status int
	n      int64
}

func (d *discard) Header() http.Header { return d.h }
func (d *discard) WriteHeader(status int) {
	if d.status == 0 {
		d.status = status
	}
}
func (d *discard) Write(p []byte) (int, error) {
	d.WriteHeader(200)
	d.n += int64(len(p))
	return len(p), nil
}

func scaleFill(tx *sql.Tx, n scaleSize) error {
	rnd := rand.New(rand.NewPCG(20261031, uint64(n.members))) //nolint:gosec // made-up data, the same every time
	var failed error
	exec := func(query string, args ...any) {
		if failed == nil {
			if _, err := tx.Exec(query, args...); err != nil {
				failed = fmt.Errorf("%s: %w", query, err)
			}
		}
	}
	pick := func(of ...string) string { return of[rnd.IntN(len(of))] }
	first := []string{"Ana", "Björn", "Chloë", "Dmitri", "Emi", "Farah", "Grace", "Hugo", "İpek", "Jun", "Kai", "Lena", "Måns", "Noor", "Omar", "Priya"}
	last := []string{"Anderson", "Baker", "Chen", "Díaz", "Eriksson", "Fox", "García", "Hassan", "Ito", "Johnson", "Kim", "López", "Müller", "Nguyen", "O'Neil", "Park"}
	const ms = int64(1000)
	now := testNow
	str := func(s string) *string { return &s }
	members := n.members
	for i := range members {
		p := cloudflare.Person{ID: fmt.Sprintf("m-%05d", i), FirstName: pick(first...), LastName: pick(last...) + strconv.Itoa(i), Agreement: 1,
			UWEmail: str(fmt.Sprintf("net%d@uw.edu", i)), PersonalEmail: str(fmt.Sprintf("someone%d@mail.example", i)),
			Major: str(pick("Informatics", "Computer Science", "Business", "Design")), GradYear: str(pick("2026", "2027", "2028", "2029", "Graduate")),
			Campus: str(pick("Seattle", "Bothell", "Tacoma")), Pronouns: str("they/them"), Demographics: str(fmt.Sprintf(`{"why":"%0400d"}`, i)),
			JoinDate: now.Add(-time.Duration(i)*2000*24*time.Hour/time.Duration(members) - time.Hour).Format(time.RFC3339)}
		if i%5 == 0 {
			p.CSEmail = str(fmt.Sprintf("net%d@cs.washington.edu", i))
			p.PreferredName = str(pick(first...))
		}
		if i%50 == 0 {
			p.HasBeenOfficer = 1
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		exec(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,major,grad_year,campus,join_date,has_been_officer,record_json) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			p.ID, p.FirstName, p.LastName, p.UWEmail, p.Major, p.GradYear, p.Campus, p.JoinDate, p.HasBeenOfficer, string(raw))
	}
	for i := range n.attendees {
		exec(`INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES(?,?,?,1,1)`, fmt.Sprintf("a-%05d", i), fmt.Sprintf("a%d@guest.example", i), pick(first...)+" "+pick(last...))
	}
	for i := range members / 20 {
		exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(?,?,1)`, fmt.Sprintf("other%d@home.example", i), fmt.Sprintf("m-%05d", i*20))
	}
	officers := n.officers
	for i := range officers {
		id := fmt.Sprintf("u-%04d", i)
		exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,title,email,school_email,personal_email) VALUES(?,?,?,'officer',0,?,?,?,?,?)`, id, fmt.Sprintf("2%017d", i), pick(first...)+" "+pick(last...), i%5/4^1, pick("Lead", "VP", "Director"),
			id+"@desk.example", fmt.Sprintf("net%d@uw.edu", i*7), id+"@home.example")
		exec(`INSERT INTO officer_profiles(user_id,phone,birthday) VALUES(?,'206-555-0100','01-02')`, id)
		exec(`INSERT INTO officer_subteams(user_id,subteam_id) SELECT ?, id FROM subteams ORDER BY id LIMIT 1 OFFSET ?`, id, i%2)
	}
	for i := range n.events {
		// More events are more of them a week, not a longer history.
		at := now.Add(-time.Duration(i/n.weekly)*7*24*time.Hour - time.Duration(1+i%n.weekly)*time.Hour)
		id := fmt.Sprintf("e-%05d", i)
		exec(`INSERT INTO events(id,luma_id,name,starts_at,starts_at_ms,ends_at,location,status,host_user_id,created_at,updated_at) VALUES(?,?,?,?,?,?,'Student Union 210','published',?,1,1)`,
			id, "evt-"+id, pick("Workshop", "Social", "Talk", "Event")+" "+strconv.Itoa(i), isoMs(at.UnixMilli()), at.UnixMilli(), isoMs(at.UnixMilli()+7200*ms), fmt.Sprintf("u-%04d", i%officers))
		exec(`INSERT INTO event_host_officers(event_id,user_id) VALUES(?,?)`, id, fmt.Sprintf("u-%04d", i%officers))
		exec(`INSERT INTO event_luma_hosts(event_id,host_id,email,name) VALUES(?,?,?,'Host')`, id, "usr-"+id, fmt.Sprintf("net%d@uw.edu", i%50*3))
		seen := map[int]bool{}
		for g := range n.guests {
			p := rnd.IntN(members + n.attendees)
			for seen[p] {
				p = rnd.IntN(members + n.attendees)
			}
			seen[p] = true
			var member, attendee, in any
			email := fmt.Sprintf("net%d@uw.edu", p)
			if p < members {
				member = fmt.Sprintf("m-%05d", p)
			} else {
				attendee, email = fmt.Sprintf("a-%05d", p-members), fmt.Sprintf("a%d@guest.example", p-members)
			}
			if g%10 < 7 {
				in = at.UnixMilli()
			}
			guest := fmt.Sprintf("%s-%d", id, g)
			exec(`INSERT INTO event_guests(id,event_id,email,luma_guest_id,approval_status,registered_at,checked_in_at,member_id,attendee_id,created_at) VALUES(?,?,?,?,'approved',?,?,?,?,1)`,
				guest, id, email, "gst-"+guest, at.UnixMilli()-86400*ms, in, member, attendee)
			if g%20 == 0 {
				exec(`INSERT INTO reflections(id,event_id,email,submitted_at,rating,created_at) VALUES(?,?,?,?,4,1)`, guest, id, email, at.UnixMilli()+86400*ms)
			}
		}
	}
	for i := range n.requests {
		id, at := fmt.Sprintf("p-%05d", i), now.UnixMilli()-int64(i)*300*86400*ms/int64(n.requests)
		exec(`INSERT INTO purchase_requests(id,number,requester_id,type,title,vendor,quantity,unit_cost_cents,tax_ship_cents,total_cents,expense_account_id,fund_id,event_id,functional_class,justification,status,submitted_at,decided_at,created_at,updated_at)
			VALUES(?,?,?,'club_purchase',?,'Costco',2,1500,100,3100,'acct-5200','fund-general',?,'program','Food for the event',?,?,?,?,?)`,
			id, fmt.Sprintf("2026-%04d", i+1), fmt.Sprintf("u-%04d", i%officers), "Snacks "+strconv.Itoa(i), fmt.Sprintf("e-%05d", i%n.events), pick("submitted", "approved", "fulfilled", "closed", "denied"), at, at, at, at)
		exec(`INSERT INTO approvals(id,request_id,director_id,decision,created_at) VALUES(?,?,'user-director','approved',?)`, id, id, at)
		exec(`INSERT INTO attachments(id,request_id,kind,filename,mime_type,size_bytes,storage,storage_key,uploaded_by,created_at) VALUES(?,?,'receipt','receipt.pdf','application/pdf',9,'local','none','user-ava',?)`, id, id, at)
		day := now.AddDate(0, 0, -i%30).Format(time.DateOnly)
		exec(`INSERT INTO journal_entries(id,entry_date,memo,status,source,purchase_request_id,created_by,created_at) VALUES(?,?,'Food','draft','purchase_request',?,'user-director',1)`, "j-"+id, day, id)
		exec(`INSERT INTO journal_lines(id,entry_id,line_no,account_id,fund_id,functional_class,debit_cents) VALUES(?,?,1,'acct-5200','fund-general','program',3100)`, "j1-"+id, "j-"+id)
		exec(`INSERT INTO journal_lines(id,entry_id,line_no,account_id,fund_id,credit_cents) VALUES(?,?,2,'acct-1000','fund-general',3100)`, "j2-"+id, "j-"+id)
		exec(`UPDATE journal_entries SET status='posted', posted_at=1, posted_by='user-director' WHERE id=?`, "j-"+id)
	}
	for i := range n.audit {
		exec(`INSERT INTO audit_log(id,actor_user_id,action,entity_type,entity_id,before_json,after_json,created_at) VALUES(?,?,'request.changed','purchase_request',?,'{"status":"submitted"}','{"status":"approved"}',?)`,
			fmt.Sprintf("au-%06d", i), fmt.Sprintf("u-%04d", i%officers), fmt.Sprintf("p-%05d", i%n.requests), now.UnixMilli()-int64(i)*6000*3600*ms/int64(n.audit))
	}
	for i := range n.designs {
		exec(`INSERT INTO design_requests(id,title,brief,type,stage,requester_id,event_id,created_at,updated_at) VALUES(?,'Past work','Past request','poster','delivered','user-priya',?,1,?)`, fmt.Sprintf("d-%05d", i), fmt.Sprintf("e-%05d", i%n.events), i+1)
	}
	for i := range n.notes {
		exec(`INSERT INTO buildspace_launchpad_activity(id,project_id,kind,date,body,status,source,created_at,visibility) VALUES(?,?,'absence',?,'Synthetic history','on-track','manual',?,'team')`,
			fmt.Sprintf("n-%06d", i), pick("bs-moss", "bs-lumen", "bs-sprout"), now.AddDate(0, 0, -i%300).Format(time.DateOnly), i+1)
	}
	for i := range n.contacts {
		exec(`INSERT INTO contacts(id,name,org,topics,email,created_at,updated_at) VALUES(?,?,'Example Labs','["Design"]',?,1,1)`, fmt.Sprintf("c-%04d", i), pick(first...)+" "+pick(last...), fmt.Sprintf("c%d@speaker.example", i))
		exec(`INSERT INTO contact_type_links(contact_id,type_id) VALUES(?,'speaker')`, fmt.Sprintf("c-%04d", i))
		exec(`INSERT INTO contact_outreach(id,contact_id,officer_id,date,channel,outcome,created_at) VALUES(?,?,'user-priya','2026-10-01','email','awaiting_reply',1)`, fmt.Sprintf("o-%04d", i), fmt.Sprintf("c-%04d", i))
	}
	exec(`INSERT INTO cloudflare_sync_state(kind,last_success) VALUES('members',?) ON CONFLICT(kind) DO UPDATE SET last_success=excluded.last_success`, now.UnixMilli())
	return failed
}

// scaleFile is a database of that size, made once.
func scaleFile(t testing.TB, n scaleSize) string {
	t.Helper()
	dir := cmp.Or(os.Getenv("PERF_DB_DIR"), filepath.Join(os.TempDir(), fmt.Sprintf("dashboard-scale-%d", os.Getpid())))
	path := filepath.Join(dir, fmt.Sprintf("scale-%s.db", n.name))
	if _, err := os.Stat(path); err == nil {
		return path
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, left := range []string{"", "-wal", "-shm"} { // by a run that failed
		_ = os.Remove(path + ".new" + left)
	}
	db, err := store.Open(path + ".new")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := seed.Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	tx, err := db.W.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(scaleFill(tx, n), tx.Commit()); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	return path
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// scaleEnv is a server over its own copy of that database, connected to a D1 nobody calls.
func scaleEnv(t testing.TB, n scaleSize) *testEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scale.db")
	if err := copyFile(scaleFile(t, n), path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	root := filepath.Join(filepath.Dir(path), "receipts")
	e := newEnv(t, func(cfg *Config) {
		cfg.DB, cfg.Files = db, files.Local{Root: root}
		cfg.Cloudflare = &cfsync.Service{Client: cloudflare.New(cloudflare.Config{AccountID: "a", DatabaseID: "d", Token: "t"}), DB: db}
	})
	e.db = db
	for name, size := range scaleFiles {
		body := append([]byte("%PDF-"), make([]byte, size-5)...)
		key := fmt.Sprintf("00000000-0000-4000-8000-%012d", size)
		if err := errors.Join(os.MkdirAll(root, 0o750), os.WriteFile(filepath.Join(root, key), body, 0o600), os.WriteFile(filepath.Join(root, key+".json"), []byte(`{"mimeType":"application/pdf"}`), 0o600)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.W.Exec(`INSERT INTO attachments(id,request_id,kind,filename,mime_type,size_bytes,storage,storage_key,uploaded_by) VALUES(?,'req-0002','receipt','r.pdf','application/pdf',?,'local',?,'user-ava')`, name, size, key); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

type scaleCase struct{ name, path string }

func scaleCases() []scaleCase {
	out := []scaleCase{}
	for _, p := range scalePaths {
		out = append(out, scaleCase(p))
	}
	for name := range scaleFiles {
		out = append(out, scaleCase{name, "/api/attachments/" + name})
	}
	slices.SortFunc(out[len(scalePaths):], func(a, b scaleCase) int { return cmp.Compare(a.name, b.name) })
	return out
}

func scaleRequest(path string, who *http.Cookie) *http.Request {
	req := httptest.NewRequest("GET", "http://localhost:8090"+path, nil)
	req.AddCookie(who)
	return req
}

func BenchmarkScale(b *testing.B) {
	for _, size := range scaleSizes {
		b.Run(size.name, func(b *testing.B) {
			e := scaleEnv(b, size)
			ck := e.login("user-leadership")
			for _, p := range scaleCases() {
				req := scaleRequest(p.path, ck)
				get := func(b *testing.B) {
					w := &discard{h: http.Header{}}
					e.h.ServeHTTP(w, req)
					if w.status != 200 || w.n == 0 {
						b.Fatalf("%s: %d, %d bytes", p.path, w.status, w.n)
					}
				}
				b.Run(p.name, func(b *testing.B) {
					get(b)
					b.ReportAllocs()
					for b.Loop() {
						get(b)
					}
				})
				if !slices.Contains(scaleChanged, p.name) {
					continue
				}
				b.Run(p.name+"-changed", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						b.StopTimer()
						if _, err := e.db.W.Exec(`UPDATE members_mirror SET major='Changed' WHERE person_id='m-00001'`); err != nil {
							b.Fatal(err)
						}
						b.StartTimer()
						get(b)
					}
				})
			}
		})
	}
}

// TestScaleLatency prints each endpoint's p50, p95 and p99 at each size.
// PERF_LATENCY=<requests> go test -run ScaleLatency -v ./internal/api
func TestScaleLatency(t *testing.T) {
	count, _ := strconv.Atoi(os.Getenv("PERF_LATENCY"))
	if count == 0 {
		t.Skip("set PERF_LATENCY to the number of requests")
	}
	only := os.Getenv("PERF_ONLY")
	for _, size := range scaleSizes {
		e := scaleEnv(t, size)
		ck := e.login("user-leadership")
		for _, p := range scaleCases() {
			if only != "" && !slices.Contains(strings.Split(only, ","), p.name) {
				continue
			}
			req, took := scaleRequest(p.path, ck), []time.Duration{}
			e.h.ServeHTTP(&discard{h: http.Header{}}, req)
			for range count {
				w, start := &discard{h: http.Header{}}, time.Now()
				e.h.ServeHTTP(w, req)
				took = append(took, time.Since(start))
				if w.status != 200 {
					t.Fatalf("%s: %d", p.path, w.status)
				}
			}
			slices.Sort(took)
			at := func(q float64) float64 {
				return float64(took[int(float64(len(took)-1)*q)].Microseconds()) / 1000
			}
			fmt.Printf("latency %s/%s n=%d p50=%.3fms p95=%.3fms p99=%.3fms\n", size.name, p.name, count, at(.5), at(.95), at(.99))
		}
	}
}

// TestScaleLoad has PERF_LOAD people reload the main pages over HTTP for PERF_SECONDS, and prints
// how many answers they got and how many were errors. With PERF_CHANGE a member changes every so many
// milliseconds.
func TestScaleLoad(t *testing.T) {
	people, _ := strconv.Atoi(os.Getenv("PERF_LOAD"))
	if people == 0 {
		t.Skip("set PERF_LOAD to the number of people")
	}
	seconds, _ := strconv.Atoi(cmp.Or(os.Getenv("PERF_SECONDS"), "10"))
	mix := []string{"members", "members-search", "members-export", "widgets", "analytics-attendance", "analytics-events", "officers", "overview", "events", "requests", "finance-summary", "designs", "receipt-1mb"}
	paths := []string{}
	for _, p := range scaleCases() {
		if slices.Contains(mix, p.name) {
			paths = append(paths, p.path)
		}
	}
	size := scaleSizes[slices.IndexFunc(scaleSizes, func(s scaleSize) bool { return s.name == cmp.Or(os.Getenv("PERF_SIZE"), "low") })]
	e := scaleEnv(t, size)
	ck := e.login("user-leadership")
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: people}}
	var mu sync.Mutex
	took, errs, bad := []time.Duration{}, 0, map[string]int{}
	var wg sync.WaitGroup
	start := time.Now()
	stop := start.Add(time.Duration(seconds) * time.Second)
	for i := range people {
		wg.Go(func() {
			for n := i; time.Now().Before(stop); n++ {
				path := paths[n%len(paths)]
				req, _ := http.NewRequest("GET", srv.URL+path, nil)
				req.AddCookie(ck)
				began := time.Now()
				res, err := client.Do(req)
				problem := ""
				if err != nil {
					problem = err.Error()
				} else {
					if _, err := io.Copy(io.Discard, res.Body); err != nil {
						problem = err.Error()
					} else if res.StatusCode != 200 {
						problem = fmt.Sprint(res.StatusCode)
					}
					res.Body.Close()
				}
				mu.Lock()
				took = append(took, time.Since(began))
				if problem != "" {
					errs++
					bad[path+" "+problem]++
				}
				mu.Unlock()
			}
		})
	}
	if every, _ := strconv.Atoi(os.Getenv("PERF_CHANGE")); every > 0 {
		for time.Now().Before(stop) {
			scaleChange(t, e)
			time.Sleep(time.Duration(every) * time.Millisecond)
		}
	}
	wg.Wait()
	total := time.Since(start).Seconds()
	slices.Sort(took)
	at := func(q float64) float64 {
		return float64(took[int(float64(len(took)-1)*q)].Microseconds()) / 1000
	}
	fmt.Printf("load size=%s people=%d answers=%d per_second=%.1f errors=%d p50=%.1fms p95=%.1fms p99=%.1fms %v\n", size.name, people, len(took), float64(len(took))/total, errs, at(.5), at(.95), at(.99), bad)
}

func scaleChange(t testing.TB, e *testEnv) {
	t.Helper()
	if _, err := e.db.W.Exec(`UPDATE members_mirror SET major='Changed' WHERE person_id='m-00001'`); err != nil {
		t.Fatal(err)
	}
}

// TestScaleCrowd has 1, 5, 10 and 20 people open one page at the same moment, right after a member
// changed, and prints how long it took until all of them had it, as benchstat reads it. PERF_ROUNDS
// sets how often, to compare the memory of two versions after the same work.
// PERF_CROWD=<page> PERF_SIZE=high go test -run ScaleCrowd -v ./internal/api
func TestScaleCrowd(t *testing.T) {
	page := slices.IndexFunc(scalePaths, func(p struct{ name, path string }) bool { return p.name == os.Getenv("PERF_CROWD") })
	if page < 0 {
		t.Skip("set PERF_CROWD to a page")
	}
	size := scaleSizes[slices.IndexFunc(scaleSizes, func(s scaleSize) bool { return s.name == cmp.Or(os.Getenv("PERF_SIZE"), "low") })]
	e := scaleEnv(t, size)
	ck, patience := e.login("user-leadership"), 40*time.Second
	fixed, _ := strconv.Atoi(os.Getenv("PERF_ROUNDS"))
	for _, people := range []int{1, 5, 10, 20} {
		for spent, rounds := time.Duration(0), 0; fixed > 0 && rounds < fixed || fixed == 0 && (rounds < 2 || spent < 1500*time.Millisecond && rounds < 60); rounds++ {
			scaleChange(t, e)
			ctx, cancel := context.WithTimeout(context.Background(), patience)
			var failed atomic.Int32
			var wg sync.WaitGroup
			start := time.Now()
			for range people {
				wg.Go(func() {
					w := &discard{h: http.Header{}}
					e.h.ServeHTTP(w, scaleRequest(scalePaths[page].path, ck).WithContext(ctx))
					if w.status != 200 {
						failed.Add(1)
					}
				})
			}
			wg.Wait()
			took, late := time.Since(start), ctx.Err() != nil
			cancel()
			if n := failed.Load(); n > 0 {
				fmt.Printf("crowd %s/%s people=%d: %d of them had no answer after %.0f s (gave up: %v)\n", size.name, scalePaths[page].name, people, n, took.Seconds(), late)
				break
			}
			fmt.Printf("BenchmarkCrowd/%s/%s/people=%d 1 %d ns/op\n", size.name, scalePaths[page].name, people, took.Nanoseconds())
			spent += took
			if fixed == 0 && took > 8*time.Second {
				break // far too slow for a second look
			}
		}
	}
}
