package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/cfsync"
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
		d1.exec(`INSERT INTO d1_migrations(name) VALUES(?)`, filepath.Base(file))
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
	case "addresses", "form":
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
	if kind.site == "form" {
		d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-rowan'`)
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
	rows := map[string]string{"People WHERE demographics='%s'": "kept private|extra private", "Membership_submissions WHERE payload_json LIKE '%%form of %s%%'": "extra private"}
	if l.kind.site != "form" {
		rows["Membership_submissions WHERE payload_json LIKE '%%form of %s%%'"] += "|kept private"
	}
	if _, extra := siteRows(l.kind.site); extra.cs != "" {
		rows["Member_identities WHERE email='%s'"] = "rowan@uw.edu|rvale@uw.edu|vale@cs.washington.edu"
		rows["Graduation_email_submissions WHERE personal_email='%s'"] = "vale@home.example|vale2@home.example|rowan@home.example"
	} else {
		rows["Member_identities WHERE email='%s'"] = "rowan@uw.edu"
	}
	for from, values := range rows {
		for value := range strings.SplitSeq(values, "|") {
			if l.d1.count(`SELECT count(*) FROM `+fmt.Sprintf(from, value)) == 0 && !strings.Contains(copies, value) {
				l.t.Fatalf("%s: lost %s of "+from, when, value)
			}
		}
	}
}
