package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/store"
)

// The merge tests on the membership site's own tables (testdata/membership-site), with rows written
// by the site's own statements (backend/src/index.js and email-check.js, same commit).

// siteKinds are pairs that really occur there. The tests of every kind of database run on them too.
var siteKinds = []mergeKind{
	{name: "site: one address, the older stays", site: "older"},
	{name: "site: one address, the later stays", site: "later"},
	{name: "site: two addresses", site: "addresses"},
	{name: "site: only the extra one has a form", site: "form", atomic: true},
}

// formStep is a text of each statement of a merge about forms and linked rows.
func (k mergeKind) formStep() []string {
	switch k.site {
	case "":
		return []string{"UPDATE Membership_submissions SET person_id=?"}
	case "older": // the later one's address was taken, so it has none in Member_identities
		return []string{"DELETE FROM Membership_submissions"}
	case "form":
		return []string{"UPDATE Membership_submissions SET person_id=?", `UPDATE "Member_identities"`}
	}
	return []string{"DELETE FROM Membership_submissions", `UPDATE "Member_identities"`}
}

// newSiteD1 has the site's tables. early runs before the migration that gave each address one owner.
func newSiteD1(t *testing.T, early func(d1 *fakeD1)) *fakeD1 {
	t.Helper()
	d1 := emptyD1(t)
	d1.tally = "Member_wall_sync"
	d1.exec(`CREATE TABLE d1_migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE, applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
	files, err := filepath.Glob("testdata/membership-site/*.sql")
	if err != nil || len(files) != 6 {
		t.Fatalf("%d migrations, %v", len(files), err)
	}
	for _, file := range files {
		if strings.Contains(file, "0003_") {
			early(d1)
		}
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		d1.exec(string(text))
		d1.exec(`INSERT INTO d1_migrations(name,applied_at) VALUES(?,'2026-10-01 10:00:00')`, filepath.Base(file))
	}
	return d1
}

// signup is what somebody sends with the form. cs is "" for none.
type signup struct{ id, uw, cs, preferred, major, year, private, at string }

func (s signup) payload() string {
	return fmt.Sprintf(`{"submission_id":%q,"uw_email":%q,"interests":["it's “all”"],"answer":%q}`, s.id, s.uw, "form of "+s.private)
}

// canonical is canonicalEmail of the site.
func canonical(address string) string {
	local, domain, _ := strings.Cut(strings.ToLower(strings.TrimSpace(address)), "@")
	if name, _, tag := strings.Cut(local, "+"); tag && name != "" {
		local = name
	}
	return local + "@" + domain
}

func (s signup) emails() []string {
	out := []string{canonical(s.uw)}
	if s.cs != "" {
		out = append(out, canonical(s.cs))
	}
	return out
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// join writes a sign-up as index.js does, or as it did before Member_identities.
func (f *fakeD1) join(s signup, identities bool) {
	f.t.Helper()
	if identities {
		for _, email := range s.emails() {
			if f.count(`SELECT count(*) FROM Member_identities WHERE email IN (?)`, email) > 0 {
				return // "claimed": the same answer, and nothing is written
			}
		}
	}
	f.exec(`INSERT INTO People (
          person_id, uw_email, first_name, last_name, preferred_name, major,
          grad_year, pronouns, demographics, cs_email, campus, join_date,
          agreed_to_membership_agreement, has_been_cseed_officer
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 0)
        ON CONFLICT(person_id) DO NOTHING`, s.id, s.uw, "Rowan", "Vale", orNull(s.preferred), orNull(s.major), orNull(s.year), nil, orNull(s.private), orNull(s.cs), "Seattle", s.at)
	f.exec(`INSERT INTO Membership_submissions
          (submission_id, person_id, payload_json, received_at) VALUES (?, ?, ?, ?)
          ON CONFLICT(submission_id) DO NOTHING`, s.id, s.id, s.payload(), s.at)
	if identities {
		for _, email := range s.emails() {
			f.exec(`INSERT INTO Member_identities (email, person_id) VALUES (?, ?)`, email, s.id)
		}
	}
}

// confirmJoin is a sign-up whose address is confirmed by email (email-check.js): the pending row,
// written when it was sent unless the address has an owner, and what the link does.
func (f *fakeD1) confirmJoin(s signup) {
	f.t.Helper()
	const now, later = "2026-12-01T00:00:00.000Z", "2026-12-02T00:00:00.000Z"
	email, hash := canonical(s.uw), strings.Repeat("a", 64)
	f.exec(`INSERT INTO Signup_emails (send_id, email, submission_id, sent_at) VALUES (?, ?, ?, ?)`, "send-"+s.id, email, s.id, now)
	f.exec(`INSERT OR REPLACE INTO Pending_signups
        (email, token_hash, payload_json, created_at, expires_at)
      SELECT ?, ?, ?, ?, ?
      WHERE EXISTS (SELECT 1 FROM Signup_emails WHERE send_id = ?)
        AND NOT EXISTS (SELECT 1 FROM Member_identities WHERE email = ?)`, email, hash, s.payload(), now, later, "send-"+s.id, email)
	f.confirm(s.id, hash, now)
	f.exec(`DELETE FROM Signup_emails`)
}

func (f *fakeD1) confirm(id, hash, now string) {
	f.t.Helper()
	const live = `FROM Pending_signups AS p WHERE p.token_hash = ? AND p.expires_at > ?`
	const unclaimed = live + `
    AND NOT EXISTS (SELECT 1 FROM Member_identities AS i WHERE i.email = p.email)`
	f.exec(`INSERT INTO People (
        person_id, uw_email, first_name, last_name, join_date,
        agreed_to_membership_agreement, has_been_cseed_officer
      ) SELECT ?, p.payload_json ->> '$.uw_email', 'Rowan', 'Vale', ?, 1, 0 `+unclaimed, id, now, hash, now)
	f.exec(`INSERT INTO Membership_submissions (submission_id, person_id, payload_json, received_at)
      SELECT ?, ?, p.payload_json, p.created_at `+unclaimed, id, id, hash, now)
	f.exec(`INSERT INTO Member_identities (email, person_id) SELECT p.email, ? `+unclaimed, id, hash, now)
	f.exec(`DELETE FROM Pending_signups WHERE token_hash = ? AND expires_at > ? RETURNING 1 AS used`, hash, now)
}

// siteRows are the two records of a kind.
func siteRows(kind string) (kept, extra signup) {
	kept = signup{id: keptID, uw: "rowan@uw.edu", major: "Math", year: "2027", private: "kept private", at: "2026-02-03T10:00:00.000Z"}
	extra = signup{id: extraID, uw: "Rowan+club@uw.edu", preferred: "Ro", major: "Physics", year: "2028", private: "extra private", at: "2026-09-01T10:00:00.000Z"}
	switch kind {
	case "later":
		extra.at = "2025-10-01T10:00:00.000Z"
	case "addresses", "form", "formless":
		extra.uw, extra.cs = "rvale@uw.edu", "vale@cs.washington.edu"
	}
	return kept, extra
}

func newSiteLab(t *testing.T, kind mergeKind) *mergeLab {
	t.Helper()
	e := newEnv(t)
	kept, extra := siteRows(kind.site)
	two := extra.cs != ""
	d1 := newSiteD1(t, func(d1 *fakeD1) {
		d1.join(signup{id: "m-plain", uw: "plain@uw.edu", at: "2026-01-03T10:00:00.000Z"}, false)
		if !two {
			d1.join(kept, false)
			d1.join(extra, false)
		}
	})
	d1.atomic, d1.clock = kind.atomic, func() time.Time { return e.clock }
	d1.join(signup{id: "m-priya", uw: "priya@uw.edu", cs: "priya@cs.washington.edu", at: "2026-10-02T10:00:00.000Z"}, true)
	if two {
		d1.join(kept, true)
		d1.join(extra, true)
		d1.exec(`INSERT INTO Graduation_email_submissions VALUES('g1','m-vale','vale@home.example','2026-06-01T00:00:00.000Z'),('g2','m-vale','vale2@home.example','2026-07-01T00:00:00.000Z'),('g3','m-rowan','rowan@home.example','2026-06-02T00:00:00.000Z')`)
	}
	switch kind.site {
	case "form":
		d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-rowan'`)
	case "formless":
		d1.exec(`DELETE FROM Membership_submissions WHERE person_id IN ('m-rowan','m-vale')`)
	}
	d1.exec(`UPDATE People SET has_been_cseed_officer=1 WHERE person_id='m-vale'`)
	for id, of := range map[string]string{keptID: map[string]string{"later": extraID}[kind.site], extraID: map[string]string{"older": keptID}[kind.site]} {
		if d1.count(`SELECT count(*) FROM People WHERE person_id=? AND duplicate_of IS ?`, id, orNull(of)) != 1 {
			t.Fatalf("the site's own migration didn't mark %s as a duplicate of %q:\n%s", id, of, d1.dump())
		}
	}
	connectD1(t, e, d1)
	return &mergeLab{testEnv: e, t: t, kind: kind, d1: d1, p: proxyD1(t, e, d1)}
}

func (l *mergeLab) siteRequest() cfsync.MergeRequest {
	_, extra := siteRows(l.kind.site)
	return cfsync.MergeRequest{KeptID: keptID, ExtraID: extraID, By: "user-leadership", Changes: map[string]any{
		"uw_email": extra.uw, "preferred_name": "Ro", "major": nil, "join_date": extra.at,
	}}
}

// keptSiteRows is mergeLab.kept for these tables.
func (l *mergeLab) keptSiteRows(when, copies string) {
	l.t.Helper()
	// By what is in the copy, and the row in D1.
	rows := map[string]string{
		"kept private": "People WHERE demographics='kept private'", "extra private": "People WHERE demographics='extra private'",
		"form of extra private": "Membership_submissions WHERE submission_id='m-vale'", "rowan@uw.edu": "Member_identities WHERE email='rowan@uw.edu'",
	}
	if l.kind.site != "form" {
		rows["form of kept private"] = "Membership_submissions WHERE submission_id='m-rowan'"
	}
	if _, extra := siteRows(l.kind.site); extra.cs != "" {
		for _, email := range extra.emails() {
			rows[email] = "Member_identities WHERE email='" + email + "'"
		}
		rows["vale@home.example"], rows["vale2@home.example"] = "Graduation_email_submissions WHERE submission_id='g1'", "Graduation_email_submissions WHERE submission_id='g2'"
		rows["rowan@home.example"] = "Graduation_email_submissions WHERE submission_id='g3'"
	}
	for value, from := range rows {
		if l.d1.count(`SELECT count(*) FROM `+from) == 0 && !strings.Contains(copies, value) {
			l.t.Fatalf("%s: lost %s", when, value)
		}
	}
}

// arrivalsOf is mergeArrivals for a kind of database. The fifth and sixth name the extra member.
func arrivalsOf(kind mergeKind) []mergeArrival {
	if kind.site == "" {
		return mergeArrivals
	}
	kept, extra := siteRows(kind.site)
	back := func(s signup) string { return strings.ReplaceAll(s.payload(), "'", "''") }
	out := []mergeArrival{
		{"a form of the kept member", `INSERT INTO Membership_submissions VALUES('n1','m-rowan','{"new":1}','2026-12-01')`, `Membership_submissions WHERE submission_id='n1' AND person_id='m-rowan'`, `DELETE FROM Membership_submissions WHERE submission_id='n1'`},
		{"a form of the extra member", `INSERT INTO Membership_submissions VALUES('n1','m-vale','{"new":1}','2026-12-01')`, `Membership_submissions WHERE submission_id='n1' AND person_id='m-vale'`, `DELETE FROM Membership_submissions WHERE submission_id='n1'`},
		{"an edit of the kept member", `UPDATE People SET pronouns='edited' WHERE person_id='m-rowan'`, `People WHERE person_id='m-rowan' AND pronouns='edited'`, `UPDATE People SET pronouns=NULL WHERE person_id='m-rowan'`},
		{"an edit of the extra member", `UPDATE People SET pronouns='edited' WHERE person_id='m-vale'`, `People WHERE person_id='m-vale' AND pronouns='edited'`, `UPDATE People SET pronouns=NULL WHERE person_id='m-vale'`},
		{"a row linked to the extra member", `INSERT INTO Graduation_email_submissions VALUES('n1','m-vale','new@mail.example','2026-12-01')`, `Graduation_email_submissions WHERE submission_id='n1' AND person_id='m-vale'`, `DELETE FROM Graduation_email_submissions WHERE submission_id='n1'`},
		{"a record that points at the extra member", `UPDATE People SET duplicate_of='m-vale' WHERE person_id='m-plain'`, `People WHERE person_id='m-plain' AND duplicate_of='m-vale'`, `UPDATE People SET duplicate_of=NULL WHERE person_id='m-plain'`},
		{"a new registration with the address", `INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','` + extra.uw + `','Rowan','Vale','2026-12-01',1)`, `People WHERE person_id='m-new'`, `DELETE FROM People WHERE person_id='m-new'`},
		{"an edit of the extra form", `UPDATE Membership_submissions SET payload_json='{"edited":1}' WHERE submission_id='m-vale'`, `Membership_submissions WHERE submission_id='m-vale' AND payload_json='{"edited":1}'`, `UPDATE Membership_submissions SET payload_json='` + back(extra) + `' WHERE submission_id='m-vale'`},
		{"an edit of the kept form", `UPDATE Membership_submissions SET payload_json='{"edited":1}' WHERE submission_id='m-rowan'`, `Membership_submissions WHERE submission_id='m-rowan' AND payload_json='{"edited":1}'`, `UPDATE Membership_submissions SET payload_json='` + back(kept) + `' WHERE submission_id='m-rowan'`},
	}
	if kind.site == "later" {
		return out
	}
	return append(out,
		mergeArrival{"an edit of a linked row", `UPDATE Graduation_email_submissions SET personal_email='edited' WHERE submission_id='g1'`, `Graduation_email_submissions WHERE submission_id='g1' AND personal_email='edited'`, `UPDATE Graduation_email_submissions SET personal_email='vale@home.example' WHERE submission_id='g1'`},
		mergeArrival{"a linked row given to somebody else", `UPDATE Member_identities SET person_id='m-plain' WHERE email='rvale@uw.edu'`, `Member_identities WHERE email='rvale@uw.edu' AND person_id='m-plain'`, ``},
	)
}

// The officer keeps the later duplicate: the site's mark on it names the record that goes, and the
// address and the form are the older one's.
func TestMergeKeepsTheLaterDuplicate(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, siteKinds[1])
	before := l.d1.dump()
	owner := l.owner()
	ask := map[string]any{"extraId": extraID, "take": []string{"join_date"}}
	seen := l.mustOK(l.post(mergePath+"/preview", ask, owner))
	if seen.num("moves", "forms") != 0 || seen.num("moves", "formsDeleted") != 1 || fmt.Sprint(seen.at("moves", "linked")) != "[map[rows:1 table:Member_identities]]" {
		t.Errorf("moves %v", seen.at("moves"))
	}
	if l.d1.dump() != before {
		t.Fatal("looking changed something")
	}
	l.mustOK(l.post(mergePath, with(ask, "fingerprint", seen.str("fingerprint")), owner))
	if l.d1.count(`SELECT count(*) FROM People WHERE person_id='m-rowan' AND duplicate_of IS NULL AND uw_email='rowan@uw.edu' AND join_date LIKE '2025%'`) != 1 ||
		l.d1.count(`SELECT count(*) FROM Member_identities WHERE email='rowan@uw.edu' AND person_id='m-rowan'`) != 1 ||
		l.d1.count(`SELECT count(*) FROM Membership_submissions WHERE person_id='m-rowan' AND submission_id='m-rowan'`) != 1 ||
		l.d1.count(`SELECT count(*) FROM Membership_submissions WHERE submission_id='m-vale'`)+l.d1.person(extraID) != 0 {
		t.Fatalf("merged, D1 has\n%s", l.d1.dump())
	}
	if n := l.count(`members_submissions_mirror WHERE person_id='m-rowan'`); n != 1 {
		t.Errorf("the dashboard has %d forms", n)
	}
	undo := l.mustOK(l.get(mergePath+"/undo", owner))
	if undo.num("back", "forms") != 1 || undo.num("back", "formsDeleted") != 0 || fmt.Sprint(undo.at("back", "linked")) != "[map[rows:1 table:Member_identities]]" {
		t.Errorf("back %v", undo.at("back"))
	}
	l.mustOK(l.confirmUndo(undo, owner))
	if l.d1.dump() != before || l.state() != "" {
		t.Fatalf("undone, D1 has\n%s\nwant\n%s", l.d1.dump(), before)
	}
	if n := l.count(`members_submissions_mirror WHERE submission_id=person_id AND person_id IN ('m-rowan','m-vale')`); n != 2 {
		t.Errorf("the dashboard has %d forms", n)
	}
}

// addressesOwned: every school address of a member is somebody's, and no owner is gone.
func (l *mergeLab) addressesOwned(when string) {
	l.t.Helper()
	for _, row := range l.d1.rows(`SELECT uw_email FROM People WHERE uw_email IS NOT NULL UNION SELECT cs_email FROM People WHERE cs_email IS NOT NULL`) {
		if email := canonical(fmt.Sprint(row[0])); l.d1.count(`SELECT count(*) FROM Member_identities i JOIN People p ON p.person_id=i.person_id WHERE i.email=?`, email) != 1 {
			l.t.Errorf("%s: %s is nobody's", when, email)
		}
	}
}

// Whoever signs up again with an address of the two doesn't become a second member, after the merge and
// after its undo, on either of the site's ways to sign up.
func TestSignUpAfterAMerge(t *testing.T) {
	t.Parallel()
	for _, kind := range siteKinds {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			l := newMergeLab(t, kind)
			kept, extra := siteRows(kind.site)
			again := func(when string) {
				t.Helper()
				l.addressesOwned(when)
				before := l.d1.dump()
				for i, email := range append(append(kept.emails(), extra.emails()...), kept.uw, extra.uw, "rowan+new@uw.edu") {
					if strings.HasSuffix(email, "@uw.edu") {
						l.d1.join(signup{id: fmt.Sprintf("again-%d", i), uw: email, at: "2026-12-01T00:00:00.000Z"}, true)
						l.d1.confirmJoin(signup{id: fmt.Sprintf("mailed-%d", i), uw: email})
					}
				}
				// The browser sends the form of the record that went once more.
				l.d1.join(extra, true)
				if got := l.d1.dump(); got != before {
					t.Fatalf("%s: signing up again left\n%s\nwant\n%s", when, got, before)
				}
			}
			if err := l.merge(); err != nil {
				t.Fatal(err)
			}
			again("merged")
			if err := l.undo(); err != nil {
				t.Fatal(err)
			}
			again("undone")
			// The same statements do make a member of somebody new.
			l.d1.join(signup{id: "new-1", uw: "new1@uw.edu", at: "2026-12-01T00:00:00.000Z"}, true)
			l.d1.confirmJoin(signup{id: "new-2", uw: "new2@uw.edu"})
			if l.d1.person("new-1") != 1 || l.d1.person("new-2") != 1 {
				t.Fatal("nobody can sign up here, so this test shows nothing")
			}
		})
	}
}

// Remove, its Undo and Delete take the rows along that the merge moved.
func TestMergedOnTheSiteThenRemovedAndDeleted(t *testing.T) {
	t.Parallel()
	for _, kind := range siteKinds {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			l := newMergeLab(t, kind)
			if err := l.merge(); err != nil {
				t.Fatal(err)
			}
			merged := l.d1.dump()
			l.refusedWith(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()), "Undo the merge first")
			l.later(30)
			if l.state() != "" || strings.Contains(fmt.Sprint(l.scalar(`SELECT group_concat(plan_json) FROM member_merges`)), "private") {
				t.Fatal("the copy is still here after 30 days")
			}
			gone := func(when string) {
				t.Helper()
				for _, table := range []string{"People", "Membership_submissions", "Member_identities", "Graduation_email_submissions"} {
					if n := l.d1.count(`SELECT count(*) FROM ` + table + ` WHERE person_id IN ('m-rowan','m-vale')`); n != 0 {
						t.Errorf("%s: %d rows in %s", when, n, table)
					}
				}
			}
			l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()))
			gone("removed")
			l.mustOK(l.post("/api/members/"+keptID+"/restore", map[string]any{}, l.owner()))
			if got := l.d1.dump(); got != merged {
				t.Fatalf("put back, D1 has\n%s\nwant\n%s", got, merged)
			}
			l.addressesOwned("put back")
			l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
			gone("deleted")
			syncMembers(t, l.testEnv)
			if l.member(keptID)+l.member(extraID) != 0 {
				t.Error("a sync brought one back")
			}
		})
	}
	t.Run("deleted while it can be undone", func(t *testing.T) {
		t.Parallel()
		l := newMergeLab(t, siteKinds[2])
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
		if n := l.count(`member_merges`) + l.count(`merged_members`); n != 0 || l.d1.count(`SELECT count(*) FROM Member_identities WHERE email LIKE 'r%'`) != 0 {
			t.Errorf("%d copies are left, D1 has\n%s", n, l.d1.dump())
		}
	})
}

// Undo gives back exactly the rows that came, or nothing.
func TestMergeUndoOnTheSite(t *testing.T) {
	t.Parallel()
	merged := func(t *testing.T) *mergeLab {
		t.Parallel()
		l := newMergeLab(t, siteKinds[2])
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		return l
	}
	t.Run("what came since stays", func(t *testing.T) {
		l := merged(t)
		l.d1.exec(`INSERT INTO Member_identities VALUES('third@uw.edu','m-rowan')`)
		l.d1.exec(`INSERT INTO Graduation_email_submissions VALUES('g9','m-rowan','later@home.example','2026-12-01')`)
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
		if l.d1.count(`SELECT count(*) FROM Member_identities WHERE person_id='m-rowan' AND email IN ('rowan@uw.edu','third@uw.edu')`) != 2 || l.d1.count(`SELECT count(*) FROM Member_identities WHERE person_id='m-vale'`) != 2 ||
			l.d1.count(`SELECT count(*) FROM Graduation_email_submissions WHERE person_id='m-rowan' AND submission_id IN ('g3','g9')`) != 2 || l.d1.count(`SELECT count(*) FROM Graduation_email_submissions WHERE person_id='m-vale'`) != 2 {
			t.Fatalf("D1 has\n%s", l.d1.dump())
		}
	})
	for name, change := range map[string]string{
		"a linked row is gone":                 `DELETE FROM Member_identities WHERE email='rvale@uw.edu'`,
		"a linked row was changed":             `UPDATE Graduation_email_submissions SET personal_email='x@y.example' WHERE submission_id='g2'`,
		"a linked row is somebody else's":      `UPDATE Member_identities SET person_id='m-plain' WHERE email='rvale@uw.edu'`,
		"somebody has a form under the old ID": `DELETE FROM Membership_submissions WHERE person_id='m-plain'; INSERT INTO Membership_submissions VALUES('m-vale','m-plain','{}','2026-12-01')`,
		"a new rule on a linked table":         `CREATE UNIQUE INDEX one_address ON Member_identities(person_id,email)`,
		"a linked table is gone":               `DROP TABLE Graduation_email_submissions`,
	} {
		t.Run(name, func(t *testing.T) {
			l := merged(t)
			l.d1.exec(change)
			before := l.d1.dump()
			var refused *cfsync.MergeRefused
			if err := l.undo(); !errors.As(err, &refused) || l.d1.dump() != before || l.state() != store.MergeMerged {
				t.Fatalf("%v; D1 has\n%s", err, l.d1.dump())
			}
		})
	}
	// Somebody takes the form's ID between the look and the undo.
	t.Run("a form under the old ID at the last moment", func(t *testing.T) {
		l := merged(t)
		merged := l.d1.dump()
		l.once(func(w http.ResponseWriter, body string) {
			l.d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-plain'`)
			l.d1.exec(`INSERT INTO Membership_submissions VALUES('m-vale','m-plain','{}','2026-12-01')`)
			merged = l.d1.dump()
			l.d1.later(body)
			panic(http.ErrAbortHandler)
		})
		if err := l.undo(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
			t.Fatal(err)
		}
		l.settle()
		if l.d1.dump() != merged || l.state() != store.MergeMerged {
			t.Fatalf("state %q, D1 has\n%s", l.state(), l.d1.dump())
		}
	})
}

// A linked table disappears while a merge is half way: a person is asked at once.
func TestMergeHalfWayWithoutItsTable(t *testing.T) {
	t.Parallel()
	l := mergeStep{kind: siteKinds[2], k: 2}.lost(t)
	l.d1.exec(`DROP TABLE Graduation_email_submissions`)
	l.settle()
	if m := l.merges()[0]; m.Problem == nil || m.State != store.MergeMerging {
		t.Fatalf("%q %v", m.State, m.Problem)
	}
}

// A check of the database's own stops a merge or its undo: all of it is taken back, and the officer
// reads that nothing was changed.
func TestMergeStoppedByACheck(t *testing.T) {
	t.Parallel()
	for _, atomic := range []bool{true, false} {
		for _, undo := range []bool{false, true} {
			t.Run(fmt.Sprintf("atomic=%v undo=%v", atomic, undo), func(t *testing.T) {
				t.Parallel()
				kind := siteKinds[2]
				kind.atomic = atomic
				l := newMergeLab(t, kind)
				owner := l.owner()
				major := map[bool]string{false: "Physics", true: "Math"}[undo]
				l.d1.exec(`CREATE TRIGGER majors BEFORE UPDATE OF major ON People WHEN NEW.major='` + major + `' BEGIN SELECT RAISE(ABORT,'No such major'); END`)
				ask := map[string]any{"extraId": extraID, "take": []string{"major"}}
				merge := func() reply {
					seen := l.mustOK(l.post(mergePath+"/preview", ask, owner))
					return l.post(mergePath, with(ask, "fingerprint", seen.str("fingerprint")), owner)
				}
				state := ""
				if undo {
					l.mustOK(merge())
					state = store.MergeMerged
				}
				before := l.d1.dump()
				var r reply
				if undo {
					r = l.confirmUndo(l.mustOK(l.get(mergePath+"/undo", owner)), owner)
				} else {
					r = merge()
				}
				wantRefusal(t, "a check", r, 502, "Nothing was changed: a check in the membership database refused this")
				if l.d1.dump() != before {
					t.Fatalf("D1 has\n%s\nwant\n%s", l.d1.dump(), before)
				}
				l.unsettled(undo)
				l.settle()
				if l.d1.dump() != before || l.state() != state {
					t.Fatalf("state %q, D1 has\n%s", l.state(), l.d1.dump())
				}
			})
		}
	}
}

// The page says what is in the way, by the name of the trigger or the table and nothing else.
func TestMergeNamesWhatIsInTheWay(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		do   []string
		want []string
	}{
		"a trigger":      {[]string{`CREATE TABLE Copies(x TEXT)`, `CREATE TRIGGER copy_names AFTER UPDATE ON People BEGIN INSERT INTO Copies VALUES(NEW.first_name); END`}, []string{"“copy_names”", "“People”"}},
		"a linked table": {[]string{`CREATE UNIQUE INDEX one ON Member_identities(person_id,email)`}, []string{"“Member_identities”", "unique values"}},
		"a cascade":      {[]string{`CREATE TABLE Badges(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People(person_id) ON DELETE CASCADE)`}, []string{"“Badges”"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newMergeLab(t, siteKinds[2])
			for _, q := range c.do {
				l.d1.exec(q)
			}
			r := l.post(mergePath+"/preview", map[string]any{"extraId": extraID, "take": []string{}}, l.owner())
			for _, want := range append(c.want, "othing was changed") {
				wantRefusal(t, name, r, 409, want)
			}
			for _, private := range []string{"uw.edu", "Vale", "log"} {
				if strings.Contains(string(r.Raw), private) {
					t.Errorf("it says %q: %s", private, r.Raw)
				}
			}
		})
	}
}

// A merge without linked rows or a deleted form is saved as 1.4.0 did, so what 1.4.0 saved is read as
// what it was.
func TestMergePlansReadAsBefore(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[1])
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	var plan map[string]any
	if err := json.Unmarshal([]byte(fmt.Sprint(l.scalar(`SELECT plan_json FROM member_merges`))), &plan); err != nil {
		t.Fatal(err)
	}
	if plan["rows"] != nil {
		t.Error("the plan has rows")
	}
	for _, s := range plan["states"].([]any) {
		if s := s.(map[string]any); s["gone"] != nil || s["moved"] != nil {
			t.Errorf("a state has %v", s)
		}
	}
}

// Two members without any form.
func TestMergeWithoutForms(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKind{site: "formless"})
	before := l.d1.dump()
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	if l.d1.person(extraID)+l.d1.submissions(keptID) != 0 || l.d1.count(`SELECT count(*) FROM Member_identities WHERE person_id='m-rowan'`) != 3 {
		t.Fatalf("merged, D1 has\n%s", l.d1.dump())
	}
	if err := l.undo(); err != nil {
		t.Fatal(err)
	}
	if got := l.d1.dump(); got != before || l.state() != "" {
		t.Fatalf("undone, D1 has\n%s\nwant\n%s", got, before)
	}
}

// The trial in the dashboard's own database is of the forms that stay: the one that the merge deletes
// is never given to the kept member.
func TestMergeTriesOnlyTheFormsThatStay(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, siteKinds[0])
	for _, when := range []string{"INSERT", "UPDATE"} {
		l.exec(`CREATE TRIGGER gone_` + when + ` BEFORE ` + when + ` ON members_submissions_mirror WHEN NEW.submission_id='m-vale' AND NEW.person_id='m-rowan' BEGIN SELECT RAISE(ABORT,'this form is deleted'); END`)
	}
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
}

// testdata/merge-1.4.0.json is the row that release 1.4.0 saved for the merge of mergeKinds[1].
func TestMergeSavedBy140(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/merge-1.4.0.json")
	if err != nil {
		t.Fatal(err)
	}
	var saved struct{ Plan, Local, Moved json.RawMessage }
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	l := newMergeLab(t, mergeKinds[1])
	before := l.d1.dump()
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	text := func(raw json.RawMessage) string {
		return strings.ReplaceAll(string(raw), "5ba5206a-4cdf-4a88-a4b4-0047fd3d9631", l.merges()[0].ID)
	}
	l.exec(`UPDATE member_merges SET plan_json=?, local_json=?, moved_json=?`, text(saved.Plan), text(saved.Local), text(saved.Moved))
	l.restart()
	if err := l.undo(); err != nil {
		t.Fatal(err)
	}
	if got := l.d1.dump(); got != before || l.state() != "" {
		t.Fatalf("undone, D1 has\n%s\nwant\n%s", got, before)
	}
	if l.member(keptID) != 1 || l.member(extraID) != 1 {
		t.Error("the dashboard doesn't have both records")
	}
}
