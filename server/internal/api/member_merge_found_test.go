package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// What an admin sees of a merge that didn't finish, and "Look again". Merging is switched off in these
// labs, except where one is asked for by the routes: settling works anyway.

func (l *mergeLab) found() reply {
	l.t.Helper()
	r := l.mustOK(l.get(mergePath+"/found", l.owner()))
	for _, secret := range []string{"private", "demographics", "kept “only” 7", "extra only", "site_only", "it's"} {
		if strings.Contains(string(r.Raw), secret) {
			l.t.Fatalf("it shows %q: %s", secret, r.Raw)
		}
	}
	return r
}

func (l *mergeLab) lookAgain() string {
	l.t.Helper()
	defer l.heard()
	return l.mustOK(l.post(mergePath+"/look-again", nil, l.owner())).str("result")
}

// expired lets what was sent run out, without a look.
func (l *mergeLab) expired() { l.clock = l.clock.Add(16 * time.Minute) }

func TestMergeFoundAtEveryStep(t *testing.T) {
	t.Parallel()
	eachMergeKind(t, func(t *testing.T, kind mergeKind) {
		eachMergeStep(t, kind, func(s mergeStep) {
			t.Run(s.String(), func(t *testing.T) {
				l := s.lost(t)
				if l.state() == "" || l.state() == store.MergeMerged {
					t.Fatalf("state %q", l.state())
				}
				seen, sent := l.found(), l.d1.dump()
				if seen.at("tryAgainAt") == nil || l.lookAgain() != "waiting" || l.d1.dump() != sent {
					t.Fatalf("too early: %s", seen.Raw)
				}
				l.expired()
				seen = l.found()
				_, _, steps, undoSteps := mergeEnds(t, kind)
				end := map[bool]int{false: steps, true: undoSteps}[s.undo]
				want, result := "step", "done"
				switch s.k {
				case 0:
					want, result = "start", "back"
				case end:
					want = "end"
				}
				if seen.str("answer") != "read" || seen.str("stands") != want || seen.at("tryAgainAt") != nil || seen.str("kind") != map[bool]string{false: "merge", true: "undo"}[s.undo] ||
					len(seen.list("inTheWay")) != 0 || seen.str("kept", "id") != keptID || seen.str("extra", "id") != extraID {
					t.Fatalf("want %s: %s", want, seen.Raw)
				}
				if l.d1.dump() != sent {
					t.Fatal("looking changed something")
				}
				if got := l.lookAgain(); got != result {
					t.Fatalf("%s, want %s", got, result)
				}
				expectStatus(t, "once it is settled", l.get(mergePath+"/found", l.owner()), 404)
				expectStatus(t, "once it is settled", l.post(mergePath+"/look-again", nil, l.owner()), 404)
			})
		})
	})
}

// D1 holds something no step leaves: it says so and shows none of it, and once somebody has corrected it as the guide says, looking again finishes it.
func TestMergeFoundWhatWasChanged(t *testing.T) {
	t.Parallel()
	l := mergeStep{kind: mergeKinds[1], k: 3}.lost(t)
	l.d1.exec(`UPDATE People SET site_only='edited', demographics='other', major='Art' WHERE person_id='m-rowan'`)
	l.d1.exec(`UPDATE Membership_submissions SET payload_json='{"q":"new"}' WHERE submission_id='v1'`)
	l.d1.exec(`DELETE FROM Membership_submissions WHERE submission_id='v2'`)
	l.d1.exec(`INSERT INTO Membership_submissions VALUES('late','m-rowan','{}','2026-12-01')`)
	l.settle()
	l.waits(store.MergeMerging)
	seen := l.found()
	if seen.str("answer") != "read" || seen.str("stands") != "unknown" || len(seen.list("inTheWay")) != 0 || strings.Contains(string(seen.Raw), "Art") {
		t.Fatalf("it says %s", seen.Raw)
	}
	before := l.d1.dump()
	if got := l.lookAgain(); got != "stuck" || l.d1.dump() != before || l.auditCount("member.merge_looked_again", keptID) != 1 {
		t.Fatalf("%s, %d in the log", got, l.auditCount("member.merge_looked_again", keptID))
	}
	if stuck := l.mustOK(l.get("/api/members", l.owner())); stuck.str("stuckMerges", 0, "id") != keptID || len(l.mustOK(l.get("/api/members", l.officer())).list("stuckMerges")) != 0 {
		t.Fatalf("the list: %s", stuck.Raw)
	}
	// The state with a single record, by the guide: a later form and newer other details may stay.
	last := l.merges()[0].Plan.Last()
	var kept map[string]any
	if err := json.Unmarshal(last.Kept, &kept); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"uw_email", "preferred_name", "major", "join_date", "has_been_cseed_officer", "duplicate_person"} {
		l.d1.exec(`UPDATE People SET `+column+`=? WHERE person_id='m-rowan'`, kept[column])
	}
	l.d1.exec(`UPDATE Membership_submissions SET payload_json='{"q":"it''s “extra”"}' WHERE submission_id='v1'`)
	l.d1.exec(`INSERT INTO Membership_submissions VALUES('v2','m-rowan','{}','2025-11-01')`)
	if got := l.lookAgain(); got != "done" || l.state() != store.MergeMerged {
		t.Fatalf("%s, state %q: %s", got, l.state(), l.found().Raw)
	}
}

// What is in the way is named, and looking again works once it is gone.
func TestMergeFoundInTheWay(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		k             int
		block, settle string
		here          bool // in the dashboard, not in D1
		kind, about   string
		person        any
	}{
		"an address": {2, `UPDATE People SET uw_email='RVALE@uw.example' WHERE person_id='m-plain'`, `UPDATE People SET uw_email='plain@uw.example' WHERE person_id='m-plain'`, false,
			"address", "rvale@uw.example", "m-plain"},
		"the structure": {1, `CREATE INDEX later ON People(major)`, `DROP INDEX later`, false, "structure", "", nil},
		"a visit": {3, `UPDATE event_guests SET email='rvale@uw.example', member_id='m-plain' WHERE id='g-1'`, `UPDATE event_guests SET email='else@x.example' WHERE id='g-1'`, true,
			"visit", "rvale@uw.example", "m-plain"},
		"a confirmed address": {3, `INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('vale@cs.example','m-plain',1)`, `DELETE FROM member_emails WHERE email='vale@cs.example'`, true,
			"address", "vale@cs.example", "m-plain"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMergeLab(t, mergeKinds[3])
			l.visit("g-1", "vale@cs.example", extraID)
			run := l.d1.exec
			if c.here {
				run = l.exec
			}
			l.once(func(w http.ResponseWriter, body string) {
				l.some(body, c.k)
				run(c.block)
				dropD1(w, body)
			})
			if err := l.merge(); err == nil {
				t.Fatal("it said it worked")
			}
			l.settle()
			if m := l.merges(); len(m) != 1 || m[0].Problem == nil {
				t.Fatalf("it isn't stuck: %+v\n%s", m, l.d1.dump())
			}
			l.expired()
			before, seen := l.d1.dump(), l.found()
			at := -1
			for i := range seen.list("inTheWay") {
				if seen.str("inTheWay", i, "kind") == c.kind {
					at = i
				}
			}
			if at < 0 || seen.str("inTheWay", at, "name") != c.about {
				t.Fatalf("want %s %s: %s", c.kind, c.about, seen.Raw)
			}
			if c.person == nil && seen.at("inTheWay", at, "person") != nil || c.person != nil && seen.at("inTheWay", at, "person", "id") != c.person {
				t.Fatalf("whose: %s", seen.Raw)
			}
			if got := l.lookAgain(); got != "stuck" || l.d1.dump() != before || l.member(extraID) != 1 {
				t.Fatalf("%s:\n%s", got, l.d1.dump())
			}
			l.expired()
			run(c.settle)
			if got := l.lookAgain(); got != "done" && got != "back" {
				t.Fatalf("%s: %s", got, l.found().Raw)
			}
		})
	}
}

// Without an answer, or a connection, it says so. A merge that waits while D1 isn't connected counts.
func TestMergeFoundWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	l := mergeStep{kind: mergeKinds[1], k: 1}.lost(t)
	l.d1.refuse, l.d1.reason = "SELECT * FROM People WHERE person_id IN", "vale@cs.example isn't good"
	if seen := l.found(); seen.str("answer") != "silent" || seen.at("stands") != nil || strings.Contains(string(seen.Raw), "isn't good") {
		t.Fatalf("no answer: %s", seen.Raw)
	}
	l.d1.refuse = ""
	for i := range 10 {
		l.d1.exec(`INSERT INTO Membership_submissions VALUES(?,'m-rowan',?,'2026-01-01')`, fmt.Sprintf("b%d", i), `{"q":"`+strings.Repeat("x", 1_900_000)+`"}`)
	}
	if seen := l.found(); seen.str("answer") != "unreadable" {
		t.Fatalf("too much: %s", seen.Raw)
	}
	stuck := func() int { return len(l.mustOK(l.get("/api/members", l.owner())).list("stuckMerges")) }
	if stuck() != 0 {
		t.Fatal("it asks for a person too early")
	}
	l.svc().Client.Config.DatabaseID = ""
	if seen := l.found(); seen.str("answer") != "not_connected" || stuck() != 1 {
		t.Fatalf("not connected: %d, %s", stuck(), seen.Raw)
	}
	expectStatus(t, "looking again", l.post(mergePath+"/look-again", nil, l.owner()), 503)
	reminded := l.srv.mergeReminder
	l.srv.MemberUpkeep(t.Context())
	if !l.srv.mergeReminder.After(reminded) {
		t.Fatal("nobody is told")
	}
}

func TestMergeFoundAuthority(t *testing.T) {
	t.Parallel()
	l := mergeStep{kind: mergeKinds[1], k: 1}.lost(t)
	l.expired()
	// With merging switched off the profile still shows it.
	if p := l.mustOK(l.get("/api/people/"+keptID, l.owner())); p.str("merge", "state") != store.MergeMerging || p.at("merging") != false {
		t.Fatalf("the profile: %s", p.Raw)
	}
	l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,personal_email) VALUES('u-vale','910000000000000009','Ro','officer',0,1,'vale@cs.example')`)
	l.d1.seen = nil
	refused := func(who string, a actor) {
		t.Helper()
		expectStatus(t, who, l.post(mergePath+"/look-again", nil, a), 403)
	}
	refused("an officer", l.officer())
	expectStatus(t, "an officer", l.get(mergePath+"/found", l.officer()), 403)
	editor := grant(t, l.testEnv, auth.EditOfficers)
	refused("without Admin", editor)
	expectStatus(t, "without Admin", l.get(mergePath+"/found", editor), 403)
	if len(l.d1.seen) != 0 {
		t.Fatalf("Cloudflare was asked %q", l.d1.seen)
	}
	admin := grant(t, l.testEnv, auth.Admin)
	needs := func() any { return l.mustOK(l.get(mergePath+"/found", admin)).at("needs") }
	if got := needs(); got != nil && got != string(auth.DeactivateAccounts) {
		t.Fatalf("needs %v", got)
	}
	l.exec(`UPDATE users SET is_owner=1, role='leadership' WHERE id='u-vale'`)
	if needs() != "owner" {
		t.Fatalf("needs %v", needs())
	}
	l.d1.seen = nil
	refused("an owner's account", admin)
	// Rights that go between the first check and the one that counts.
	no := errors.New("no more")
	err := l.svc().LookAgain(t.Context(), l.merges()[0], "user-leadership", func(*store.Queries) error { return no })
	if !errors.Is(err, no) || len(l.d1.seen) != 0 || l.auditCount("member.merge_looked_again", keptID) != 0 {
		t.Fatalf("%v, Cloudflare was asked %q", err, l.d1.seen)
	}
	if l.lookAgain() != "done" {
		t.Fatal("an owner can't")
	}
}

// An edit that ends the undo says how the undo becomes possible again, and that is true.
func TestMergeUndoAfterAnEdit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit, back string
		says, not  []string
	}{
		"a name": {`UPDATE People SET first_name='Wren' WHERE person_id='m-rowan'`, `UPDATE People SET first_name='Rowan' WHERE person_id='m-rowan'`,
			[]string{"It is about: first name.", "Right after the merge it had: first name “Rowan”. If this is still the same person, put that back, undo"}, []string{"Wren"}},
		"a detail the merge changed": {`UPDATE People SET major='Art' WHERE person_id='m-rowan'`, `UPDATE People SET major='Physics' WHERE person_id='m-rowan'`,
			[]string{"Right after the merge it had: major “Physics”. If this"}, []string{"Math"}},
		"an email the form doesn't take": {`UPDATE People SET uw_email='new@uw.edu' WHERE person_id='m-rowan'`, `UPDATE People SET uw_email='rvale@uw.example' WHERE person_id='m-rowan'`,
			[]string{"UW email “rvale@uw.example”", "put that back in the membership database, because"}, nil},
		"the join date": {`UPDATE People SET join_date='2026-05-05' WHERE person_id='m-rowan'`, `UPDATE People SET join_date='2025-10-01' WHERE person_id='m-rowan'`,
			nil, []string{"put that back", "Right after"}},
		"any detail, without a form of their own": {`DELETE FROM Membership_submissions WHERE submission_id='r1'; UPDATE People SET campus='Tacoma', demographics='other' WHERE person_id='m-rowan'`,
			`UPDATE People SET campus='Seattle', demographics='kept private' WHERE person_id='m-rowan'`,
			[]string{"campus “Seattle”. A detail that isn't shown here differs too.", "put that back in the membership database, undo"}, []string{"private", "demographics", "other"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := openMergeLab(t)
			l.mustOK(l.confirm(l.look(l.owner()), l.owner()))
			run := func(sql string) {
				for q := range strings.SplitSeq(sql, "; ") {
					l.d1.exec(q)
				}
			}
			run(c.edit)
			r := l.get(mergePath+"/undo", l.owner())
			expectStatus(t, "after the edit", r, 409)
			for _, words := range c.says {
				if !strings.Contains(string(r.Raw), words) {
					t.Errorf("it doesn't say %q: %s", words, r.Raw)
				}
			}
			for _, words := range c.not {
				if strings.Contains(string(r.Raw), words) {
					t.Errorf("it says %q: %s", words, r.Raw)
				}
			}
			run(c.back)
			l.mustOK(l.confirmUndo(l.mustOK(l.get(mergePath+"/undo", l.owner())), l.owner()))
		})
	}
}
