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
	"officerdashboard/internal/cfsync"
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

// D1 holds something no step leaves: it says so and shows none of it. Once somebody has corrected it as
// the guide says, looking again finishes it.
func TestMergeFoundWhatWasChanged(t *testing.T) {
	t.Parallel()
	l := mergeStep{kind: mergeKinds[1], k: 3}.lost(t)
	l.d1.exec(`UPDATE People SET site_only='edited', demographics='other', major='Art', first_name='Wren' WHERE person_id='m-rowan'`)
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
	for _, column := range []string{"first_name", "last_name", "join_date", "uw_email", "preferred_name", "major", "has_been_cseed_officer", "duplicate_person"} {
		l.d1.exec(`UPDATE People SET `+column+`=? WHERE person_id='m-rowan'`, kept[column])
	}
	l.d1.exec(`UPDATE Membership_submissions SET payload_json='{"q":"it''s “extra”"}' WHERE submission_id='v1'`)
	l.d1.exec(`INSERT INTO Membership_submissions VALUES('v2','m-rowan','{}','2025-11-01')`)
	if got := l.lookAgain(); got != "done" || l.state() != store.MergeMerged {
		t.Fatalf("%s, state %q: %s", got, l.state(), l.found().Raw)
	}
}

// wayLab is a merge or undo of a potential alum that got no answer after its first steps.
func wayLab(t *testing.T, s mergeStep) *mergeLab {
	t.Helper()
	l := newMergeLab(t, s.kind)
	l.exec(`INSERT INTO member_flags(person_id,potential_alum_at,name) VALUES('m-vale',1,'Rowan Vale')`)
	act := l.merge
	if s.undo {
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		act = l.undo
	}
	l.once(func(w http.ResponseWriter, body string) { l.some(body, s.k); dropD1(w, body) })
	if err := act(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		t.Fatal(err)
	}
	return l
}

// inTheWay is what the page lists: the kind, the name and the person of each.
func (l *mergeLab) inTheWay() string {
	l.t.Helper()
	lines, seen := []string{}, l.found()
	if seen.str("answer") != "read" {
		l.t.Errorf("the answer is %s", seen.Raw)
	}
	for i := range seen.list("inTheWay") {
		words := []string{seen.str("inTheWay", i, "kind"), seen.str("inTheWay", i, "name")}
		if seen.at("inTheWay", i, "person") != nil {
			words = append(words, seen.str("inTheWay", i, "person", "id"), seen.str("inTheWay", i, "person", "name"))
		}
		lines = append(lines, strings.TrimSpace(strings.Join(words, " ")))
	}
	return strings.Join(lines, "; ")
}

// What stops a merge or undo both ways is named, and only that. Once it is gone the page doesn't say so
// any more, and looking again finishes it.
func TestMergeFoundInTheWay(t *testing.T) {
	t.Parallel()
	const (
		contacts = `CREATE TABLE Alt_contacts(contact TEXT PRIMARY KEY NOT NULL, person_id TEXT NOT NULL REFERENCES People(person_id))`
		taken    = `UPDATE People SET uw_email='RVALE@uw.example' WHERE person_id='m-plain'`
		free     = `UPDATE People SET uw_email='plain@uw.example' WHERE person_id='m-plain'`
		plain    = " m-plain Plain O'Member"
	)
	d1 := func(sql string) func(*mergeLab) { return func(l *mergeLab) { l.d1.exec(sql) } }
	here := func(sql string) func(*mergeLab) { return func(l *mergeLab) { l.exec(sql) } }
	for name, c := range map[string]struct {
		kind          int
		undo          bool
		k             int
		block, settle func(*mergeLab)
		want          string // kind, name and person of each; "" when one direction is free
		result        string // of looking again: at once when nothing is in the way, else once it is gone
	}{
		"address":                    {0, false, 2, d1(taken), d1(free), "address rvale@uw.example" + plain, "done"},
		"address, undo":              {0, true, 2, d1(taken), d1(free), "address rvale@uw.example" + plain, "done"},
		"address, back is free":      {0, false, 1, d1(taken), nil, "", "back"},
		"table, back is free":        {0, false, 1, d1(`INSERT INTO Alt_contacts VALUES('late@mail.example','m-vale')`), nil, "", "back"},
		"record, back is free":       {0, false, 1, d1(`UPDATE People SET duplicate_person='m-vale' WHERE person_id='m-plain'`), nil, "", "back"},
		"table, undo goes on":        {0, true, 2, d1(`INSERT INTO Alt_contacts VALUES('late@mail.example','m-vale')`), nil, "", "done"},
		"record, undo goes on":       {0, true, 2, d1(`UPDATE People SET duplicate_person='m-vale' WHERE person_id='m-plain'`), nil, "", "done"},
		"structure":                  {0, false, 1, d1(`CREATE INDEX later ON People(major)`), d1(`DROP INDEX later`), "structure", "done"},
		"structure, a table is gone": {0, false, 1, d1(`DROP TABLE Alt_contacts`), d1(contacts), "structure", "done"},
		"visit":                      {3, false, 3, func(l *mergeLab) { l.visit("g-1", "rvale@uw.example", "m-plain") }, here(`DELETE FROM event_guests`), "visit rvale@uw.example" + plain, "done"},
		"confirmed email and officer": {0, false, 3, func(l *mergeLab) {
			l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,personal_email) VALUES('u-vale','910000000000000009','Ro','officer',0,1,'vale@cs.example')`)
			l.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('vale@cs.example','m-plain',1)`)
		}, here(`DELETE FROM member_emails`), "address vale@cs.example" + plain + "; officer Ro" + plain, "done"},
		"alum": {0, true, 3, here(`UPDATE member_flags SET note='edited'`), here(`UPDATE member_flags SET note=NULL`), "alum", "done"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := wayLab(t, mergeStep{kind: mergeKinds[c.kind], undo: c.undo, k: c.k})
			c.block(l)
			l.expired()
			if got := l.inTheWay(); got != c.want {
				t.Errorf("in the way: %q, want %q", got, c.want)
			}
			if c.want != "" {
				before := l.d1.dump()
				if got := l.lookAgain(); got != "stuck" || !c.undo && l.d1.dump() != before { // an undo can go back a step
					t.Fatalf("%s:\n%s", got, l.d1.dump())
				}
				l.expired()
				if got := l.inTheWay(); got != c.want {
					t.Errorf("after a look: %q, want %q", got, c.want)
				}
				c.settle(l)
				// Between two steps only the reason of the last look is left; at the end nothing is.
				if got := l.inTheWay(); c.k < 3 != strings.HasPrefix(got, "other ") || c.k == 3 && got != "" || strings.Contains(got, "D1") {
					t.Errorf("once it is gone: %q", got)
				}
			}
			if got := l.lookAgain(); got != c.result {
				t.Fatalf("%s, want %s", got, c.result)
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
	if got := needs(); got != string(auth.DeactivateAccounts) {
		t.Fatalf("needs %v", got)
	}
	l.d1.seen = nil
	refused("an officer's account", admin)
	l.exec(`UPDATE users SET is_owner=1, role='leadership' WHERE id='u-vale'`)
	if needs() != "owner" {
		t.Fatalf("needs %v", needs())
	}
	l.d1.seen = nil
	refused("an owner's account", admin)
	l.exec(`DELETE FROM users WHERE id='u-vale'`)
	if needs() != nil {
		t.Fatalf("needs %v", needs())
	}
	// Admin goes between the first check and the one that counts: this transaction holds up the second.
	l.d1.seen = nil
	answer := make(chan reply, 1)
	if err := l.db.Write(t.Context(), func(q *store.Queries) error {
		go func() { answer <- l.post(mergePath+"/look-again", nil, admin) }()
		for l.svc().Lock() { // until the request has it, which is after its first check
			l.svc().Unlock()
			time.Sleep(time.Millisecond)
		}
		return q.SetTeamPermission(t.Context(), "team-operations", auth.Admin, false)
	}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, "Admin just went", <-answer, 403)
	if len(l.d1.seen) != 0 || l.auditCount("member.merge_looked_again", keptID) != 0 {
		t.Fatalf("Cloudflare was asked %q", l.d1.seen)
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
		first      string // before the merge
	}{
		"a name": {`UPDATE People SET first_name='Wren' WHERE person_id='m-rowan'`, `UPDATE People SET first_name='Rowan' WHERE person_id='m-rowan'`,
			[]string{"It is about: first name.", "Right after the merge it had: first name “Rowan”. If this is still the same person, put that back, undo"}, []string{"Wren"}, ""},
		"a detail the merge changed": {`UPDATE People SET major='Art' WHERE person_id='m-rowan'`, `UPDATE People SET major='Physics' WHERE person_id='m-rowan'`,
			[]string{"Right after the merge it had: major “Physics”. If this"}, []string{"Math"}, ""},
		"an email the form doesn't take": {`UPDATE People SET uw_email='new@uw.edu' WHERE person_id='m-rowan'`, `UPDATE People SET uw_email='rvale@uw.example' WHERE person_id='m-rowan'`,
			[]string{"UW email “rvale@uw.example”", "put that back in the membership database, because"}, nil, ""},
		"the join date": {`UPDATE People SET join_date='2026-05-05' WHERE person_id='m-rowan'`, `UPDATE People SET join_date='2025-10-01' WHERE person_id='m-rowan'`,
			nil, []string{"put that back", "Right after"}, ""},
		"any detail, without a form of their own": {`DELETE FROM Membership_submissions WHERE submission_id='r1'; UPDATE People SET campus='Tacoma', demographics='other' WHERE person_id='m-rowan'`,
			`UPDATE People SET campus='Seattle', demographics='kept private' WHERE person_id='m-rowan'`,
			[]string{"campus “Seattle”. A detail that isn't shown here differs too.", "put that back in the membership database, undo"}, []string{"private", "demographics", "other"}, ""},
		"a name and a detail": {`UPDATE People SET first_name='Wren', major='Art' WHERE person_id='m-rowan'`, `UPDATE People SET first_name='Rowan', major='Physics' WHERE person_id='m-rowan'`,
			[]string{"first name “Rowan”", "major “Physics”"}, []string{"Wren", "Art"}, ""},
		"an empty text": {`DELETE FROM Membership_submissions WHERE submission_id='r1'; UPDATE People SET campus='Tacoma' WHERE person_id='m-rowan'`, `UPDATE People SET campus='' WHERE person_id='m-rowan'`,
			[]string{"no campus", "put that back in the membership database"}, nil, `UPDATE People SET campus='' WHERE person_id='m-rowan'`},
		"a former officer mark": {`DELETE FROM Membership_submissions WHERE submission_id='r1'; UPDATE People SET has_been_cseed_officer=1 WHERE person_id='m-rowan'`, `UPDATE People SET has_been_cseed_officer=0 WHERE person_id='m-rowan'`,
			[]string{"It is about: former officer mark. Right after the merge it had: no former officer mark. If", "put that back, undo"}, []string{"isn't shown"}, `UPDATE People SET has_been_cseed_officer=0`},
		"an email that isn't one": {`DELETE FROM Membership_submissions WHERE submission_id='r1'; UPDATE People SET personal_email=NULL WHERE person_id='m-rowan'`, `UPDATE People SET personal_email='none yet' WHERE person_id='m-rowan'`,
			[]string{"“none yet”", "put that back in the membership database"}, nil, `UPDATE People SET personal_email='none yet' WHERE person_id='m-rowan'`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := openMergeLab(t)
			if c.first != "" {
				l.d1.exec(c.first)
				syncMembers(t, l.testEnv)
			}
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

// The mark that a merge brought along, taken off and put back with the buttons of the profile. It ends
// the undo only without a form of their own: else having none is as before the merge.
func TestMergeUndoAfterTheFormerMark(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	l.mustOK(l.confirm(l.look(l.owner()), l.owner()))
	l.mustOK(l.do("DELETE", "/api/members/"+keptID+"/former-officer", nil, l.owner()))
	l.mustOK(l.get(mergePath+"/undo", l.owner()))
	l.d1.exec(`DELETE FROM Membership_submissions WHERE submission_id='r1'`)
	r := l.get(mergePath+"/undo", l.owner())
	wantRefusal(t, "without the mark", r, 409, "It is about: former officer mark. Right after the merge it had: the former officer mark. If this is still the same person, put that back, undo")
	l.mustOK(l.do("PUT", "/api/members/"+keptID+"/former-officer", nil, l.owner()))
	l.mustOK(l.confirmUndo(l.mustOK(l.get(mergePath+"/undo", l.owner())), l.owner()))
}
