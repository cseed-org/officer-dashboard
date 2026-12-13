package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/cloudflare"
)

// The rest of a membership site's database: other tables about the same members, a counter that
// triggers keep, checks on new emails, and records marked as duplicates of one another. The names
// are made up.

// linkTables adds those to the stand-in, with rows for both members.
func (f *fakeD1) linkTables() {
	f.t.Helper()
	for _, q := range []string{
		`ALTER TABLE People ADD COLUMN duplicate_person TEXT REFERENCES People(person_id)`,
		`CREATE TABLE Alt_contacts(contact TEXT PRIMARY KEY NOT NULL, person_id TEXT NOT NULL REFERENCES People(person_id))`,
		`CREATE INDEX alt_contacts_person ON Alt_contacts(person_id)`,
		`CREATE TABLE Address_changes(change_id TEXT PRIMARY KEY NOT NULL, person_id TEXT NOT NULL REFERENCES People(person_id), new_address TEXT NOT NULL, changed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')))`,
		`CREATE TABLE Badge_counter(one INTEGER PRIMARY KEY CHECK(one=1), wanted INTEGER NOT NULL DEFAULT 1, printed INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO Badge_counter DEFAULT VALUES`,
		"CREATE TRIGGER badge_insert AFTER INSERT ON People BEGIN\n  UPDATE Badge_counter SET wanted = wanted + 1 WHERE one = 1;\nEND",
		"CREATE TRIGGER badge_delete AFTER DELETE ON People BEGIN\n  UPDATE Badge_counter SET wanted = wanted + 1 WHERE one = 1;\nEND",
		"CREATE TRIGGER badge_update AFTER UPDATE OF first_name, last_name ON People BEGIN\n  UPDATE Badge_counter SET wanted = wanted + 1 WHERE one = 1;\nEND",
		`CREATE TRIGGER email_insert BEFORE INSERT ON People WHEN NEW.uw_email IS NOT NULL AND instr(NEW.uw_email,'@') <= 1 BEGIN SELECT RAISE(ABORT,'Not an email'); END`,
		`CREATE TRIGGER email_update BEFORE UPDATE OF uw_email ON People WHEN NEW.uw_email IS NOT NULL AND instr(NEW.uw_email,'@') <= 1 BEGIN SELECT RAISE(ABORT,'Not an email'); END`,
		`INSERT INTO Alt_contacts VALUES('priya.alt@mail.example','m-priya'),('priya.old@mail.example','m-priya'),('plain.alt@mail.example','m-plain')`,
		`INSERT INTO Address_changes VALUES('c1','m-priya','priya.after@mail.example','2026-05-01'),('c2','m-plain','plain.after@mail.example','2026-05-02')`,
	} {
		f.exec(q)
	}
}

func withLinkedD1(t *testing.T, e *testEnv) *fakeD1 {
	t.Helper()
	d1 := withD1(t, e)
	d1.linkTables()
	return d1
}

// linked is how many rows a member has in the linked tables.
func (f *fakeD1) linked(id string) int {
	return f.count(`SELECT (SELECT count(*) FROM Alt_contacts WHERE person_id=?1)+(SELECT count(*) FROM Address_changes WHERE person_id=?1)`, id)
}

func (f *fakeD1) wanted() int { return f.count(`SELECT wanted FROM Badge_counter`) }

func (f *fakeD1) rows(q string, args ...any) [][]any {
	f.t.Helper()
	res, err := f.db.Query(q, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Close()
	cols, _ := res.Columns()
	out := [][]any{}
	for res.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := res.Scan(ptrs...); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, vals)
	}
	return out
}

// dump is every row D1 has, one to a line, apart from some tables.
func (f *fakeD1) dump(apart ...string) string {
	f.t.Helper()
	lines := []string{}
	for _, table := range f.rows(`SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`) {
		if name := fmt.Sprint(table[0]); !slices.Contains(apart, name) {
			some := []string{}
			for _, row := range f.rows(`SELECT * FROM "` + name + `"`) {
				some = append(some, fmt.Sprintf("%s %v", name, row))
			}
			slices.Sort(some)
			lines = append(lines, some...)
		}
	}
	return strings.Join(lines, "\n")
}

// without drops a dump's lines about one member.
func without(dump, id string) string {
	return strings.Join(slices.DeleteFunc(strings.Split(dump, "\n"), func(l string) bool { return strings.Contains(l, id) }), "\n")
}

const badgeCounter = "Badge_counter"

// Remove takes the member's rows everywhere, Undo puts each one back, and Delete leaves nothing.
func TestMemberLinkedRowsThereAndBack(t *testing.T) {
	for _, atomic := range []bool{true, false} {
		e := newEnv(t)
		d1 := withLinkedD1(t, e)
		d1.atomic = atomic
		owner := e.owner()
		before, wanted := d1.dump(badgeCounter), d1.wanted()
		others := without(before, "m-priya")

		removed := e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		if got := d1.dump(badgeCounter); got != others || strings.Contains(got, "priya") {
			t.Fatalf("after Remove:\n%s\nwant\n%s", got, others)
		}
		if got := d1.wanted(); got != wanted+1 {
			t.Errorf("the counter went from %d to %d", wanted, got)
		}
		for _, text := range []string{"priya.alt@mail.example", "priya.old@mail.example", "priya.after@mail.example"} {
			if got := e.found(text); len(got) != 1 || !strings.HasPrefix(got[0], "member_status.snapshot_json ") {
				t.Errorf("%s should be in the private copy and nowhere else: %v", text, got)
			}
		}
		detail := e.mustOK(e.get("/api/members/m-priya", owner))
		if detail.str("removal", "state") != "removed" || strings.Contains(string(detail.Raw)+string(removed.Raw), "mail.example") {
			t.Errorf("a linked email was shown: %s %s", removed.Raw, detail.Raw)
		}

		e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
		if got := d1.dump(badgeCounter); got != before {
			t.Fatalf("after Undo:\n%s\nwant\n%s", got, before)
		}
		if d1.wanted() != wanted+2 || savedCopies(e) != "none" {
			t.Errorf("counter %d, copy %s", d1.wanted(), savedCopies(e))
		}

		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
		if got := d1.dump(badgeCounter); got != others || d1.wanted() != wanted+3 {
			t.Fatalf("after Delete:\n%s", got)
		}
		if got := e.found("priya.alt", "priya.old", "priya.after"); len(got) != 0 {
			t.Errorf("after Delete: %v", got)
		}
		// Straight away, without a Remove first.
		e.mustOK(e.deleteMember("m-plain", map[string]any{"confirmName": "Plain O'Member"}, owner))
		if got := d1.dump(badgeCounter); got != "" {
			t.Errorf("after deleting the last one:\n%s", got)
		}
	}
}

// Past events, the directory and the list of what Delete erases work as without linked tables.
func TestMemberLinkedRowsLeaveTheirHistoryAlone(t *testing.T) {
	e := newEnv(t)
	d1 := zeldaEnv(t, e)
	d1.linkTables()
	d1.exec(`INSERT INTO Alt_contacts VALUES('zelda.alt@mail.example','m-zelda')`)
	d1.exec(`INSERT INTO Address_changes VALUES('c3','m-zelda','zelda.after@mail.example','2026-05-03')`)
	owner := e.owner()
	e.lumaEvent(10, "gst-1,Zelda Quillfeather,zelda@home.example,approved,2026-10-11T02:00:00Z\ngst-2,Ben Ferrow,ben@uw.example,approved,\n")
	before, rows := e.history("m-zelda"), d1.dump(badgeCounter)
	if before != "Evening 10:11" {
		t.Fatalf("the fixture: %s", before)
	}
	list := e.mustOK(e.preview("m-zelda")).str("fingerprint")
	e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, owner))
	if got := e.mustOK(e.preview("m-zelda")); got.str("fingerprint") != list || len(got.list("erased")) != 1 {
		t.Errorf("the list after Remove: %s", got.Raw)
	}
	e.lumaEvent(11, "gst-3,Zelda Quillfeather,zelda@uw.example,approved,2026-10-12T02:00:00Z\n")
	syncMembers(t, e)
	e.mustOK(e.post("/api/members/m-zelda/restore", map[string]any{}, owner))
	syncMembers(t, e)
	if got := e.history("m-zelda"); got != before+" Evening 11:11" {
		t.Errorf("after Undo: %s", got)
	}
	if got := d1.dump(badgeCounter); got != rows {
		t.Errorf("after Undo:\n%s\nwant\n%s", got, rows)
	}
	// The profile still saves, and the copy of a later removal has the new details.
	e.mustOK(e.do("PATCH", "/api/members/m-zelda", map[string]any{"major": "History", "auditNote": "asked"}, owner))
	e.mustOK(e.post("/api/members/m-zelda/remove", map[string]any{}, owner))
	if got := savedCopies(e); !strings.Contains(got, `"History"`) || !strings.Contains(got, "zelda.alt@mail.example") {
		t.Errorf("the copy: %s", got)
	}
	e.mustOK(deleteZelda(e))
	if got := e.found("zelda.alt", "zelda.after", "quillfeather"); len(got) != 0 {
		t.Errorf("after Delete: %v", got)
	}
	if got := e.history("m-ben"); got != "Evening 10:10" || d1.linked("m-zelda") != 0 {
		t.Errorf("Ben's history: %s", got)
	}
}

// Whichever statement D1 refuses, and whether or not it undoes the ones before it, everything is
// as it was.
func TestMemberLinkedRemovalRefusedHalfWay(t *testing.T) {
	const twin = `INSERT INTO People(person_id,first_name,last_name,join_date,agreed_to_membership_agreement,duplicate_person) VALUES('m-twin','Pat','Twin','2026-03-01',1,'m-priya')`
	for _, atomic := range []bool{true, false} {
		for _, refuse := range []string{`DELETE FROM "Alt_contacts"`, `DELETE FROM "Address_changes"`, "DELETE FROM Membership_submissions", deletePeople, "a foreign key"} {
			for _, action := range []string{"remove", "delete"} {
				name := fmt.Sprintf("%s, %s, atomic %v", action, refuse, atomic)
				e := newEnv(t)
				d1 := withLinkedD1(t, e)
				d1.atomic = atomic
				p := proxyD1(t, e, d1)
				owner := e.owner()
				before := d1.dump(badgeCounter)
				if refuse == "a foreign key" {
					// Another record starts to point at them after the check, so D1 itself refuses.
					p.on(func(w http.ResponseWriter, b string, pass func()) bool {
						if strings.Contains(b, deletePeople) {
							d1.exec(twin)
						}
						return false
					})
				} else {
					d1.refuse, d1.reason = refuse, "D1 is busy"
				}
				r := e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner)
				d1.refuse = ""
				p.on(nil)
				if r.Status != 502 || !strings.Contains(r.str("error", "message"), "refused, so nothing was changed") {
					t.Errorf("%s: %d %s", name, r.Status, r.Raw)
				}
				if got := without(d1.dump(badgeCounter), "m-twin"); got != before {
					t.Errorf("%s: D1 has\n%s\nwant\n%s", name, got, before)
				}
				if savedCopies(e) != "none" || e.scalar(`SELECT count(*) FROM members_mirror WHERE person_id='m-priya'`) != int64(1) {
					t.Errorf("%s: removed here", name)
				}
			}
		}
	}
}

// A row that arrives between the check and the delete is in the copy, and comes back.
func TestMemberRemoveKeepsALinkedRowThatArrivedInBetween(t *testing.T) {
	e := newEnv(t)
	d1 := withLinkedD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, deletePeople) {
			d1.exec(`INSERT INTO Alt_contacts VALUES('priya.new@mail.example','m-priya')`)
		}
		return false
	})
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	p.on(nil)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.linked("m-priya") != 4 || d1.count(`SELECT count(*) FROM Alt_contacts WHERE contact='priya.new@mail.example'`) != 1 {
		t.Errorf("lost: %s", d1.dump())
	}
}

// The delete ran, nobody heard, and the sync finds them gone: nothing in the copy is dropped.
func TestMemberLinkedRemovalUnheard(t *testing.T) {
	e := newEnv(t)
	d1 := withLinkedD1(t, e)
	p := proxyD1(t, e, d1)
	owner := e.owner()
	before := d1.dump(badgeCounter)
	p.loseDelete()
	expectStatus(t, "unheard", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	p.on(nil)
	syncMembers(t, e)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if got := d1.dump(badgeCounter); got != before {
		t.Errorf("after Undo:\n%s\nwant\n%s", got, before)
	}

	// A linked row the site changes while the removal is unconfirmed isn't a new registration, and
	// the newer one stays.
	p.dropDeletes(false)
	expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
	p.on(nil)
	d1.exec(`UPDATE Address_changes SET new_address='priya.newer@mail.example' WHERE change_id='c1'`)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if d1.count(`SELECT count(*) FROM Address_changes WHERE new_address='priya.newer@mail.example'`) != 1 {
		t.Errorf("the newer row was lost: %s", d1.dump())
	}
}

// One of their linked rows is someone else's by now: Undo says whose, and writes nothing.
func TestMemberUndoNamesWhoHasALinkedRow(t *testing.T) {
	e := newEnv(t)
	d1 := withLinkedD1(t, e)
	owner := e.owner()
	before := d1.dump(badgeCounter)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	d1.exec(`INSERT INTO Alt_contacts VALUES('priya.alt@mail.example','m-plain')`)
	taken := d1.dump()
	r := e.post("/api/members/m-priya/restore", map[string]any{}, owner)
	msg := r.str("error", "message")
	if r.Status != 409 || !strings.Contains(msg, "Plain O'Member’s member record (ID m-plain, joined 2026-01-03)") || !strings.Contains(msg, "“Alt_contacts”") || strings.Contains(msg, "@") {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	if got := d1.dump(); got != taken || !strings.Contains(savedCopies(e), "priya.alt@mail.example") {
		t.Errorf("a refused Undo changed something:\n%s", got)
	}
	if got := fmt.Sprint(e.scalar(`SELECT after_json FROM audit_log WHERE action='member.restore_failed'`)); strings.Contains(got, "Plain") || got == "<nil>" {
		t.Errorf("the log: %s", got)
	}
	d1.exec(`DELETE FROM Alt_contacts WHERE contact='priya.alt@mail.example'`)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	if got := d1.dump(badgeCounter); got != before {
		t.Errorf("after Undo:\n%s\nwant\n%s", got, before)
	}
}

// The same, but the row is taken after the check, or D1 refuses for a reason of its own.
func TestMemberUndoOfLinkedRowsRefusedHalfWay(t *testing.T) {
	for _, atomic := range []bool{true, false} {
		for _, how := range []string{"taken", `INSERT INTO "Address_changes"`, `INSERT INTO "Alt_contacts"`} {
			e := newEnv(t)
			d1 := withLinkedD1(t, e)
			d1.atomic = atomic
			p := proxyD1(t, e, d1)
			owner := e.owner()
			before := d1.dump(badgeCounter)
			e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
			gone := d1.dump(badgeCounter)
			if how == "taken" {
				p.on(func(w http.ResponseWriter, b string, pass func()) bool {
					if strings.Contains(b, "INSERT INTO People") {
						d1.exec(`INSERT INTO Alt_contacts VALUES('priya.alt@mail.example','m-plain')`)
					}
					return false
				})
			} else {
				d1.refuse, d1.reason = how, "D1 is busy"
			}
			r := e.post("/api/members/m-priya/restore", map[string]any{}, owner)
			d1.refuse = ""
			p.on(nil)
			if r.Status != 502 || !strings.Contains(r.str("error", "message"), "still removed") || !strings.Contains(savedCopies(e), "priya.after@mail.example") {
				t.Errorf("%s, atomic %v: %d %s", how, atomic, r.Status, r.Raw)
			}
			d1.exec(`DELETE FROM Alt_contacts WHERE contact='priya.alt@mail.example' AND person_id='m-plain'`)
			if got := d1.dump(badgeCounter); atomic && got != gone {
				t.Errorf("%s: part of them is back:\n%s", how, got)
			}
			e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
			if got := d1.dump(badgeCounter); got != before {
				t.Errorf("%s, atomic %v, after Undo:\n%s\nwant\n%s", how, atomic, got, before)
			}
		}
	}
}

// Records marked as duplicates of one another.
func TestMemberRemoveWithDuplicates(t *testing.T) {
	e := newEnv(t)
	d1 := withLinkedD1(t, e)
	owner := e.owner()
	d1.exec(`INSERT INTO People(person_id,first_name,last_name,join_date,agreed_to_membership_agreement,duplicate_person) VALUES('m-twin','Pat','Twin','2026-03-01',1,'m-priya'),('m-trio','Tri','O','2026-03-02',1,'m-priya')`)
	d1.exec(`UPDATE People SET duplicate_person='m-plain' WHERE person_id='m-plain'`) // of itself: nobody's problem
	syncMembers(t, e)
	before := d1.dump(badgeCounter)
	for _, action := range []string{"remove", "delete"} {
		r := e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, owner)
		if want := "Nothing was changed: 2 other records are marked as duplicates of this member (Tri O, ID m-trio; Pat Twin, ID m-twin). Remove those first, or ask whoever runs the membership site to take the marks off."; r.Status != 409 || r.str("error", "message") != want {
			t.Errorf("%s: %d %s", action, r.Status, r.Raw)
		}
	}
	if d1.dump(badgeCounter) != before || savedCopies(e) != "none" {
		t.Fatal("a refused removal changed something")
	}
	// One that points at another can go, and one left is said in the singular.
	e.mustOK(e.post("/api/members/m-trio/remove", map[string]any{}, owner))
	r := e.post("/api/members/m-priya/remove", map[string]any{}, owner)
	if !strings.Contains(r.str("error", "message"), "1 other record is marked as a duplicate of this member (Pat Twin, ID m-twin). Remove that one first") {
		t.Errorf("one left: %s", r.Raw)
	}
	e.mustOK(e.post("/api/members/m-twin/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))

	// A duplicate can't come back before the record it points at.
	r = e.post("/api/members/m-twin/restore", map[string]any{}, owner)
	if msg := r.str("error", "message"); r.Status != 409 || !strings.Contains(msg, "marked as a duplicate of another one (ID m-priya)") || !strings.Contains(msg, "undo that first") {
		t.Errorf("no target: %d %s", r.Status, r.Raw)
	}
	if d1.person("m-twin") != 0 || !strings.Contains(savedCopies(e), `"duplicate_person":"m-priya"`) {
		t.Error("a refused Undo changed something")
	}
	for _, id := range []string{"m-priya", "m-twin", "m-trio"} {
		e.mustOK(e.post("/api/members/"+id+"/restore", map[string]any{}, owner))
	}
	if got := d1.dump(badgeCounter); got != before {
		t.Errorf("after every Undo:\n%s\nwant\n%s", got, before)
	}
	// The target can't be deleted for good while a copy needs it, whether or not it is removed too.
	for _, id := range []string{"m-twin", "m-trio"} {
		e.mustOK(e.post("/api/members/"+id+"/remove", map[string]any{}, owner))
	}
	confirm := map[string]any{"confirmName": "Priya Member"}
	rows, copies := d1.dump(), savedCopies(e)
	r = e.deleteMember("m-priya", confirm, owner)
	if msg := r.str("error", "message"); r.Status != 409 || !strings.Contains(msg, "the saved copies of 2 other removed members are each marked as a duplicate of this one (") || !strings.Contains(msg, "Pat Twin, ID m-twin") || !strings.Contains(msg, "Tri O, ID m-trio") || !strings.Contains(msg, "Undo those removals or delete them permanently first.") {
		t.Errorf("needed by two copies: %d %s", r.Status, r.Raw)
	}
	if d1.dump() != rows || savedCopies(e) != copies {
		t.Error("a refused Delete changed something")
	}
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.deleteMember("m-trio", map[string]any{"confirmName": "Tri O"}, owner))
	r = e.deleteMember("m-priya", confirm, owner)
	if msg := r.str("error", "message"); r.Status != 409 || !strings.Contains(msg, "the saved copy of another removed member is marked as a duplicate of this one (Pat Twin, ID m-twin)") {
		t.Errorf("removed, and needed by one copy: %d %s", r.Status, r.Raw)
	}
	// So the promised Undo works, in order; and once the copy is gone, so does Delete.
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-twin/restore", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-twin/remove", map[string]any{}, owner))
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	owner = e.owner()
	e.mustOK(e.deleteMember("m-priya", confirm, owner))
	if d1.person("m-priya") != 0 {
		t.Error("an expired copy is still in the way")
	}
	// Someone who is their own duplicate, as SQLite allows, goes and comes back too.
	e.mustOK(e.post("/api/members/m-plain/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-plain/restore", map[string]any{}, owner))
	if d1.count(`SELECT count(*) FROM People WHERE person_id='m-plain' AND duplicate_person='m-plain'`) != 1 {
		t.Errorf("their own: %s", d1.dump())
	}
}

// A column that isn't about duplicates is named as it is.
func TestMemberRemoveWithOtherRecordsPointingAtThem(t *testing.T) {
	e := newEnv(t)
	d1 := withD1(t, e)
	d1.exec(`ALTER TABLE People ADD COLUMN invited_by TEXT REFERENCES People`)
	d1.exec(`UPDATE People SET invited_by='m-priya' WHERE person_id='m-plain'`)
	r := e.post("/api/members/m-priya/remove", map[string]any{}, e.owner())
	if msg := r.str("error", "message"); r.Status != 409 || !strings.Contains(msg, "1 other record points at this member (“invited_by”) (Plain O'Member, ID m-plain)") {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

// What the dashboard can't take apart and put together again it leaves alone, and says why.
func TestMemberRemoveRefusesOtherStructures(t *testing.T) {
	for name, tc := range map[string]struct {
		ddl  []string
		want []string
	}{
		"a table under a linked one":  {[]string{`CREATE TABLE Contact_notes(id TEXT PRIMARY KEY, contact TEXT REFERENCES Alt_contacts(contact))`}, []string{"“Contact_notes”", "“Alt_contacts”"}},
		"a table under submissions":   {[]string{`CREATE TABLE Answer_notes(id TEXT PRIMARY KEY, submission TEXT REFERENCES membership_submissions)`}, []string{"“Answer_notes”"}},
		"a linked table under itself": {[]string{`CREATE TABLE Replies(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People, parent TEXT REFERENCES Replies(id))`}, []string{"“Replies”"}},
		"two members in one row":      {[]string{`CREATE TABLE Mentors(id TEXT PRIMARY KEY, mentor TEXT REFERENCES People, mentee TEXT REFERENCES People)`}, []string{"“Mentors”", "more than one column"}},
		"by email":                    {[]string{`CREATE TABLE Letters(id TEXT PRIMARY KEY, email TEXT REFERENCES People(uw_email))`}, []string{"“Letters”", "other than their ID"}},
		"by two columns": {[]string{`CREATE UNIQUE INDEX both ON People(person_id, uw_email)`,
			`CREATE TABLE Letters(id TEXT PRIMARY KEY, p TEXT, e TEXT, FOREIGN KEY(p,e) REFERENCES People(person_id,uw_email))`}, []string{"“Letters”", "other than their ID"}},
		"no key":                      {[]string{`CREATE TABLE Notes(person_id TEXT REFERENCES People, note TEXT)`}, []string{"“Notes”", "no primary key"}},
		"a row without ID":            {[]string{`CREATE TABLE Notes(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People)`, `INSERT INTO Notes VALUES(NULL,'m-priya')`}, []string{"Notes", "no ID"}},
		"cascade":                     {[]string{`CREATE TABLE Rsvps(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People ON DELETE CASCADE)`}, []string{"“Rsvps”", "ON DELETE CASCADE"}},
		"another key of a submission": {[]string{`ALTER TABLE Membership_submissions ADD COLUMN reviewed_by TEXT REFERENCES People ON DELETE SET NULL`}, []string{"“Membership_submissions”", "ON DELETE SET NULL"}},
		"set null, on self":           {[]string{`ALTER TABLE People ADD COLUMN invited_by TEXT REFERENCES People ON DELETE SET NULL`}, []string{"“People”", "ON DELETE SET NULL"}},
	} {
		for _, action := range []string{"remove", "delete"} {
			e := newEnv(t)
			d1 := withLinkedD1(t, e)
			for _, q := range tc.ddl {
				d1.exec(q)
			}
			before := d1.dump()
			r := e.act("m-priya", action, map[string]any{"confirmName": "Priya Member"}, e.owner())
			msg := r.str("error", "message")
			if r.Status != 409 || !strings.HasPrefix(msg, "Nothing was changed") || slices.ContainsFunc(tc.want, func(w string) bool { return !strings.Contains(msg, w) }) {
				t.Errorf("%s, %s: %d %s", name, action, r.Status, r.Raw)
			}
			if d1.dump() != before || savedCopies(e) != "none" {
				t.Errorf("%s, %s: something changed", name, action)
			}
		}
	}
	// Another plain key of a submission isn't in the way of a member whom no row names there.
	e := newEnv(t)
	d1 := withLinkedD1(t, e)
	d1.exec(`ALTER TABLE Membership_submissions ADD COLUMN reviewed_by TEXT REFERENCES People`)
	d1.exec(`UPDATE Membership_submissions SET reviewed_by='m-plain' WHERE person_id='m-priya'`)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, e.owner()))
	// Computed columns can't be written back, so Remove refuses, and Delete doesn't need to.
	e = newEnv(t)
	d1 = withLinkedD1(t, e)
	d1.exec(`ALTER TABLE Alt_contacts ADD COLUMN lowered TEXT GENERATED ALWAYS AS (lower(contact)) VIRTUAL`)
	if r := e.post("/api/members/m-priya/remove", map[string]any{}, e.owner()); r.Status != 409 || !strings.Contains(r.str("error", "message"), "Alt_contacts.lowered is a computed column") {
		t.Errorf("computed: %d %s", r.Status, r.Raw)
	}
	e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, e.owner()))
	if d1.linked("m-priya") != 0 {
		t.Error("linked rows left")
	}
}

// A trigger may count in a table of its own and nothing more.
func TestMemberRemoveAllowsOnlyCountingTriggers(t *testing.T) {
	e := newEnv(t)
	d1 := withLinkedD1(t, e)
	d1.exec(`CREATE TABLE Tally(n INTEGER, last TEXT)`)
	d1.exec(`CREATE TABLE Watched(n INTEGER PRIMARY KEY)`)
	d1.exec(`CREATE TABLE Follows(n INTEGER REFERENCES Watched(n) ON UPDATE CASCADE)`)
	d1.exec(`CREATE TABLE Echo(n INTEGER)`)
	d1.exec(`CREATE TRIGGER echo_it AFTER UPDATE ON Echo BEGIN DELETE FROM Alt_contacts; END`)
	d1.exec(`CREATE VIEW Seen AS SELECT n FROM Tally`)
	for _, tc := range []struct {
		ok  bool
		ddl string
	}{
		{true, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Tally SET n = n + 1; END`},
		{true, `CREATE TRIGGER x AFTER INSERT ON Membership_submissions FOR EACH ROW BEGIN UPDATE tally SET n = n + 1, last = 'new' WHERE n = 0 AND last = 'old'; END`},
		{true, `CREATE TRIGGER x BEFORE DELETE ON Alt_contacts BEGIN UPDATE Tally SET n = n - 1; END`},
		{true, `CREATE TRIGGER x BEFORE INSERT ON Alt_contacts BEGIN SELECT RAISE(ABORT,'no') WHERE NEW.contact NOT LIKE '%@%'; END`},
		{true, `CREATE TRIGGER x AFTER DELETE ON Echo BEGIN DELETE FROM Tally; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Tally SET last = OLD.person_id; END`},
		{false, `CREATE TRIGGER x AFTER INSERT ON People BEGIN UPDATE Tally SET last = NEW.uw_email; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People WHEN OLD.major IS NULL BEGIN UPDATE Tally SET n = n + 1; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Tally SET last = (SELECT max(uw_email) FROM People); END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Tally SET n = n + 1; DELETE FROM Tally; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE People SET major = 'x'; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE "membership_submissions" SET payload_json = '{}'; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Address_changes SET new_address = ''; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON Alt_contacts BEGIN INSERT INTO Tally VALUES(1, OLD.contact); END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Echo SET n = n + 1; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Watched SET n = n + 1; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Seen SET n = n + 1; END`},
		{false, `CREATE TRIGGER x AFTER DELETE ON People BEGIN UPDATE Missing SET n = n + 1; END`},
	} {
		d1.exec(tc.ddl)
		got, err := e.srv.cfg.Cloudflare.Client.Structure(context.Background())
		if err != nil || (got.Blocked == "") != tc.ok || !tc.ok && !strings.Contains(got.Blocked, "the trigger “x” on “") {
			t.Errorf("allowed should be %v, got %q %v: %s", tc.ok, got.Blocked, err, tc.ddl)
		}
		d1.exec(`DROP TRIGGER x`)
	}
}

// The same road on the structure of the real database, read once by hand. The file has no member
// data, is never committed (this repository is public), and where it is missing this is skipped.
func TestMemberRemoveOnTheRealStructure(t *testing.T) {
	raw, err := os.ReadFile("../../../.pane/prompts/d1-structure.txt")
	if err != nil {
		t.Skip("no structure file here: see docs/releases.md")
	}
	var answer struct {
		Result []struct {
			Results []struct {
				Type, Name string
				SQL        *string
			}
		}
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, `{"result"`) {
			if err := json.Unmarshal([]byte(line), &answer); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if len(answer.Result) == 0 || len(answer.Result[0].Results) == 0 {
		t.Fatal("no tables in the file")
	}
	ddl := []string{}
	for _, o := range answer.Result[0].Results {
		if o.SQL != nil && !strings.HasPrefix(o.Name, "sqlite_") {
			ddl = append(ddl, *o.SQL)
		}
	}
	for _, atomic := range []bool{true, false} {
		d1 := fakeD1With(t, ddl...)
		d1.atomic = atomic
		client := cloudflare.New(cloudflare.Config{Token: "secret", AccountID: "a", DatabaseID: "d"})
		client.BaseURL = d1.URL
		structure, err := client.Structure(context.Background())
		if err != nil || structure.Blocked != "" {
			t.Fatalf("blocked: %q %v", structure.Blocked, err)
		}
		own := []string{"People", "Membership_submissions"}
		d1.exec(`INSERT INTO People(person_id,uw_email,cs_email,personal_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES
 ('m-priya','priya@uw.edu','priya@cs.washington.edu','priya@home.example','Priya','Member','2026-01-02',1),('m-plain','plain@uw.edu',NULL,NULL,'Plain','Member','2026-01-03',1)`)
		for _, column := range structure.Self {
			d1.exec(`UPDATE People SET "` + column + `"='m-plain' WHERE person_id='m-priya'`)
		}
		d1.exec(`INSERT INTO Membership_submissions VALUES('s1','m-priya','{}','2026-01-02'),('s2','m-plain','{}','2026-01-03')`)
		for _, l := range structure.Linked {
			own = append(own, l.Table)
			for _, id := range []string{"m-priya", "m-plain"} {
				for n := range 2 {
					names, values := []string{`"` + l.Column + `"`}, []string{"'" + id + "'"}
					for _, c := range d1.rows(`SELECT name, "notnull", dflt_value FROM pragma_table_info(?)`, l.Table) {
						if name := fmt.Sprint(c[0]); name != l.Column && c[1] == int64(1) && c[2] == nil {
							names, values = append(names, `"`+name+`"`), append(values, fmt.Sprintf("'%s.%d@mail.example'", id, n))
						}
					}
					d1.exec(`INSERT INTO "` + l.Table + `"(` + strings.Join(names, ",") + `) VALUES(` + strings.Join(values, ",") + `)`)
				}
			}
		}
		// Every other table has a row too, to see that nothing happens to it.
		others := map[string][][]any{}
		for _, table := range d1.rows(`SELECT name FROM sqlite_master WHERE type='table' AND sql IS NOT NULL AND name NOT LIKE 'sqlite~_%' ESCAPE '~'`) {
			if name := fmt.Sprint(table[0]); !slices.Contains(own, name) {
				if !strings.HasPrefix(name, "_cf_") {
					d1.exec(`INSERT INTO "` + name + `" DEFAULT VALUES`)
				}
				others[name] = d1.rows(`SELECT * FROM "` + name + `"`)
			}
		}
		// counted checks that the other tables only differ by numbers that went up this much.
		counted := func(when string, want int64) {
			t.Helper()
			var up []int64
			for name, was := range others {
				now := d1.rows(`SELECT * FROM "` + name + `"`)
				if len(now) != len(was) {
					t.Fatalf("%s: %s has %d rows, had %d", when, name, len(now), len(was))
				}
				for i := range was {
					for j := range was[i] {
						if a, ok := was[i][j].(int64); ok && now[i][j] != was[i][j] {
							up = append(up, now[i][j].(int64)-a)
						} else if fmt.Sprint(now[i][j]) != fmt.Sprint(was[i][j]) {
							t.Errorf("%s: %s changed", when, name)
						}
					}
				}
			}
			if counters := len(d1.rows(`SELECT 1 FROM sqlite_master WHERE type='trigger' AND tbl_name='People' AND sql LIKE '%AFTER DELETE%'`)); len(up) != counters || slices.ContainsFunc(up, func(n int64) bool { return n != want }) {
				t.Errorf("%s: the counters went up %v, want %d times %d", when, up, counters, want)
			}
		}
		apart := []string{"sqlite_sequence"}
		for name := range others {
			apart = append(apart, name)
		}

		e := newEnv(t)
		connectD1(t, e, d1)
		owner := e.owner()
		before := d1.dump(apart...)
		rest := without(before, "m-priya")
		if n := len(strings.Split(before, "\n")) - len(strings.Split(rest, "\n")); n != 2+2*len(structure.Linked) {
			t.Fatalf("setup: %d rows with %d linked tables", n, len(structure.Linked))
		}
		// m-priya points at m-plain, who can't go first.
		if len(structure.Self) > 0 {
			if r := e.post("/api/members/m-plain/remove", map[string]any{}, owner); r.Status != 409 || !strings.Contains(r.str("error", "message"), "Priya Member, ID m-priya") {
				t.Errorf("pointed at: %d %s", r.Status, r.Raw)
			}
		}
		gone := func(when string) {
			t.Helper()
			if got := d1.dump(apart...); got != rest {
				t.Fatalf("after %s:\n%s\nwant\n%s", when, got, rest)
			}
		}
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		gone("Remove")
		counted("Remove", 1)
		e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
		if got := d1.dump(apart...); got != before {
			t.Fatalf("after Undo:\n%s\nwant\n%s", got, before)
		}
		counted("Undo", 2)
		e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
		e.mustOK(e.deleteMember("m-priya", map[string]any{"confirmName": "Priya Member"}, owner))
		gone("Delete")
		counted("Delete", 3)
		if got := e.found("priya@cs.washington.edu", "m-priya.0", "m-priya.1"); len(got) != 0 {
			t.Errorf("after Delete: %v", got)
		}
	}
}
