package api

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// Merging two members of a made-up club (scaleSizes), from the request to the answer. D1 is the fake
// one with the membership site's tables, in a process of its own, so that B/op is the dashboard's.
//
//	go test -run '^$' -bench MemberMerge ./internal/api

const benchKept, benchExtra = "m-00121", "m-00120"

// benchMerged is how many other merges can still be undone: an assumption.
var benchMerged = map[string]int{"low": 5, "high": 20, "growth": 40}

// TestMergeStandIn is that process. It ends with its input.
func TestMergeStandIn(t *testing.T) {
	from := os.Getenv("MERGE_STANDIN")
	if from == "" {
		t.Skip("only for BenchmarkMemberMerge")
	}
	d1 := newSiteD1(t, func(*fakeD1) {})
	d1.atomic = true
	d1.exec(`ATTACH ? AS club`, "file:"+from+"?mode=ro&immutable=1")
	d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,preferred_name,major,grad_year,pronouns,demographics,cs_email,join_date,campus,personal_email,agreed_to_membership_agreement,has_been_cseed_officer)
	 SELECT person_id,uw_email,first_name,last_name,record_json->>'$.preferred_name',major,grad_year,record_json->>'$.pronouns',record_json->>'$.demographics',record_json->>'$.cs_email',join_date,campus,record_json->>'$.personal_email',1,has_been_officer
	 FROM club.members_mirror WHERE uw_email LIKE '%@uw.edu'`)
	d1.exec(`INSERT INTO Membership_submissions SELECT person_id,person_id,json_object('uw_email',uw_email,'answer',printf('%0600d',1)),join_date FROM People`)
	d1.exec(`INSERT INTO Member_identities SELECT lower(uw_email),person_id FROM People UNION SELECT lower(cs_email),person_id FROM People WHERE cs_email IS NOT NULL`)
	d1.exec(`DETACH club`)
	fmt.Println("standin " + d1.URL)
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// d1Meter counts what goes to D1 and how long it takes.
type d1Meter struct {
	requests, statements, sent int
	took                       time.Duration
	lose                       bool // the answer to the next write
}

func (m *d1Meter) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	m.requests, m.sent = m.requests+1, m.sent+len(raw)
	m.statements += max(1, bytes.Count(raw, []byte(`"sql":`)))
	began := time.Now()
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	answer, err := io.ReadAll(res.Body)
	res.Body.Close()
	m.took += time.Since(began)
	if m.lose && isMergeWrite(string(raw)) {
		m.lose = false
		return nil, errors.New("lost")
	}
	res.Body = io.NopCloser(bytes.NewReader(answer))
	return res, err
}

type mergeBench struct {
	*testEnv
	b     *testing.B
	meter *d1Meter
}

func newMergeBench(b *testing.B, size scaleSize) *mergeBench {
	b.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestMergeStandIn$") //nolint:gosec // this test binary
	cmd.Env, cmd.Stderr = append(os.Environ(), "MERGE_STANDIN="+scaleFile(b, size)), os.Stderr
	in, err1 := cmd.StdinPipe()
	out, err2 := cmd.StdoutPipe()
	if err := errors.Join(err1, err2, cmd.Start()); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { in.Close(); _ = cmd.Wait() })
	url := ""
	for lines := bufio.NewScanner(out); url == "" && lines.Scan(); {
		url, _ = strings.CutPrefix(lines.Text(), "standin ")
		if !strings.HasPrefix(url, "http") {
			b.Fatal(lines.Text())
		}
	}
	go func() { _, _ = io.Copy(io.Discard, out) }()
	l := &mergeBench{scaleEnv(b, size), b, &d1Meter{}}
	client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
	client.BaseURL, client.HTTP = url, &http.Client{Transport: l.meter}
	l.srv.cfg.Cloudflare = &cfsync.Service{Client: client, DB: l.db, Now: func() time.Time { return l.clock }}
	_ = l.srv.cfg.Cloudflare.Run(context.Background(), nil) // there are no analytics
	if n := l.scalar(`SELECT count(*) FROM members_mirror`); n != int64(size.members) {
		b.Fatalf("synced %v members", n)
	}
	l.fill(size.officers)
	l.merge("m-00301", "m-00300")
	for i := range benchMerged[size.name] - 1 { // copies: a real one takes seconds
		if _, err := l.db.W.Exec(`INSERT INTO member_merges SELECT ?1,?2,?3,'merged',started_at,started_by,undo_until,plan_json,local_json,undo_json,expires_at,revision,tries,problem,moved_json FROM member_merges WHERE kept_id='m-00301'`,
			fmt.Sprintf("copy-%d", i), fmt.Sprintf("m-%05d", 303+2*i), fmt.Sprintf("m-%05d", 302+2*i)); err != nil {
			b.Fatal(err)
		}
	}
	return l
}

// fill gives the two what an active member could have: 20 and 10 events, 3 of them both, a question,
// and a mark. Every second officer is linked to their member.
func (l *mergeBench) fill(officers int) {
	exec := func(q string, args ...any) {
		if _, err := l.db.W.Exec(q, args...); err != nil {
			l.b.Fatalf("%s: %v", q, err)
		}
	}
	for i := range 27 {
		for id, at := range map[string]bool{benchKept: i < 20, benchExtra: i >= 17} {
			if at {
				event, email := fmt.Sprintf("e-%05d", 30+i), "net"+strings.TrimPrefix(id, "m-00")+"@uw.edu"
				exec(`DELETE FROM event_guests WHERE event_id=? AND (member_id=? OR email=?)`, event, id, email)
				exec(`INSERT INTO event_guests(id,event_id,email,luma_guest_id,approval_status,checked_in_at,member_id,match,created_at) VALUES(?1||?2,?1,?3,?1||?2,'approved',1,?2,'email',1)`, event, id, email)
				exec(`INSERT INTO luma_guests(event_id,guest_id,email,status,member_id,updated_at) VALUES(?1,?1||?2,?3,'approved',?2,1)`, event, id, email)
			}
		}
	}
	exec(`UPDATE event_guests SET match='email' WHERE member_id IS NOT NULL`)
	for i := range officers / 2 {
		exec(`INSERT INTO officer_links(user_id,person_id,join_date,linked_at,revision) SELECT ?,person_id,join_date,1,'r' FROM members_mirror WHERE person_id=?`, fmt.Sprintf("u-%04d", 2*i), fmt.Sprintf("m-%05d", 14*i))
	}
	exec(`INSERT INTO member_flags(person_id,potential_alum_at,note,name) VALUES(?,1,'met at the fair','x')`, benchExtra)
	exec(`INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,created_at) VALUES('bench','a1@guest.example','G',?,1)`, benchExtra)
}

func (l *mergeBench) call(method, path string, body any) reply {
	r := l.do(method, path, body, l.owner())
	if r.Status != 200 {
		l.b.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
	}
	return r
}

func (l *mergeBench) ask(extra string) map[string]any {
	return map[string]any{"extraId": extra, "take": []string{"preferred_name", "cs_email"}}
}

func (l *mergeBench) merge(kept, extra string) {
	path, ask := "/api/members/"+kept+"/merge", l.ask(extra)
	ask["fingerprint"] = l.call("POST", path+"/preview", ask).str("fingerprint")
	l.call("POST", path, ask)
}

func (l *mergeBench) undo() {
	path := "/api/members/" + benchKept + "/merge/undo"
	l.call("POST", path, map[string]any{"fingerprint": l.call("GET", path, nil).str("fingerprint")})
}

// measure times only what `do` runs; before and after bring both databases there and back.
func (l *mergeBench) measure(name string, before func() any, do func(any), after func()) {
	l.b.Run(name, func(b *testing.B) {
		b.ReportAllocs()
		var sum d1Meter
		var took time.Duration
		var each []time.Duration
		for b.Loop() {
			b.StopTimer()
			var with any
			if before != nil {
				with = before()
			}
			*l.meter = d1Meter{lose: l.meter.lose}
			began := time.Now()
			b.StartTimer()
			do(with)
			b.StopTimer()
			each = append(each, time.Since(began))
			took += each[len(each)-1]
			sum.requests, sum.statements, sum.sent, sum.took = sum.requests+l.meter.requests, sum.statements+l.meter.statements, sum.sent+l.meter.sent, sum.took+l.meter.took
			if after != nil {
				after()
			}
			b.StartTimer()
		}
		n := float64(b.N)
		b.ReportMetric(float64(sum.requests)/n, "D1-req/op")
		b.ReportMetric(float64(sum.statements)/n, "D1-stmt/op")
		b.ReportMetric(float64(sum.sent)/n, "D1-sent-B/op")
		b.ReportMetric(float64((took-sum.took).Microseconds())/1000/n, "own-ms/op")
		slices.Sort(each)
		for _, p := range []int{50, 95, 99} {
			b.ReportMetric(float64(each[(len(each)*p+99)/100-1].Microseconds())/1000, fmt.Sprintf("p%d-ms", p))
		}
	})
}

func BenchmarkMemberMerge(b *testing.B) {
	for _, size := range scaleSizes {
		b.Run(size.name, func(b *testing.B) {
			l := newMergeBench(b, size)
			path := "/api/members/" + benchKept + "/merge"
			svc := l.srv.cfg.Cloudflare
			settle := func(any) {
				if err := svc.SettleMerges(context.Background()); err != nil {
					b.Fatal(err)
				}
			}
			var seen map[string]any
			preview := func(any) { seen = l.call("POST", path+"/preview", l.ask(benchExtra)).Body }
			l.measure("preview", nil, preview, nil)
			l.measure("merge", func() any {
				ask := l.ask(benchExtra)
				ask["fingerprint"] = l.call("POST", path+"/preview", ask).str("fingerprint")
				return ask
			}, func(ask any) { l.call("POST", path, ask) }, l.undo)
			l.measure("settle-idle", nil, settle, nil)
			l.measure("settle", func() any {
				ask := l.ask(benchExtra)
				ask["fingerprint"] = l.call("POST", path+"/preview", ask).str("fingerprint")
				l.meter.lose = true
				if r := l.post(path, ask, l.owner()); r.Status != 502 {
					b.Fatalf("a lost answer: %d %s", r.Status, r.Raw)
				}
				if _, err := l.db.W.Exec(`UPDATE member_merges SET expires_at=1 WHERE state='merging'`); err != nil {
					b.Fatal(err)
				}
				return nil
			}, settle, l.undo)
			before := seen
			l.merge(benchKept, benchExtra)
			l.measure("undo-preview", nil, func(any) { l.call("GET", path+"/undo", nil) }, nil)
			l.measure("undo", func() any {
				return map[string]any{"fingerprint": l.call("GET", path+"/undo", nil).str("fingerprint")}
			}, func(ask any) { l.call("POST", path+"/undo", ask) }, func() { l.merge(benchKept, benchExtra) })
			l.undo()
			// All of that has to leave the club as it was.
			preview(nil)
			delete(before, "fingerprint")
			delete(seen, "fingerprint")
			if before != nil && !reflect.DeepEqual(before, seen) {
				b.Fatalf("the club changed:\n%v\n%v", before, seen)
			}
			if n := l.scalar(`SELECT count(*) FROM member_merges WHERE state<>?`, store.MergeMerged); n != int64(0) {
				b.Fatalf("%v merges are unsettled", n)
			}
		})
	}
}
