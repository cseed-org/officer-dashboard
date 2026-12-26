package store

import (
	"context"
	"strings"
	"testing"

	"officerdashboard/internal/cloudflare"
)

func openMemberAdminDB(t *testing.T) *DB {
	t.Helper()
	db, err := OpenReady(t.TempDir() + "/member-admin.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func TestMemberStatusRoundTripAndExpiry(t *testing.T) {
	t.Parallel()
	db := openMemberAdminDB(t)
	ctx := context.Background()
	by := "user-director"
	err := db.Write(ctx, func(q *Queries) error {
		for _, m := range []MemberStatus{
			{PersonID: "p-old", State: "removed", RemovedAt: 100, RemovedBy: &by, UndoUntil: 200, Snapshot: `{"person":{"person_id":"p-old","first_name":"Old","last_name":"Person","uw_email":"Old@uw.example"},"submissions":[]}`, Undo: strp(`{"accounts":[{"userId":"user-priya","wasOwner":false}]}`)},
			// Never confirmed: its copy may be the only one, so it doesn't run out.
			{PersonID: "p-stuck", State: "removing", RemovedAt: 100, RemovedBy: &by, UndoUntil: 200, Snapshot: `{"person":{"person_id":"p-stuck"},"submissions":[]}`},
			{PersonID: "p-new", State: "removed", RemovedAt: 300, RemovedBy: &by, UndoUntil: 400, Snapshot: `{"person":{"person_id":"p-new"},"submissions":[]}`, Undo: strp(`{"deactivatedUserId":"user-priya"}`), RegisteredAgain: strp("2026-11-01")},
		} {
			if err := q.SaveMemberStatus(ctx, m); err != nil {
				return err
			}
		}
		if err := q.SaveMemberFlag(ctx, MemberFlag{PersonID: "p-old"}); err != nil {
			return err
		}
		if err := q.Exec(ctx, `INSERT INTO events(id,name,starts_at) VALUES('e1','Event','2026-01-01T00:00:00Z')`); err != nil {
			return err
		}
		if err := q.Exec(ctx, `INSERT INTO reflections(id,event_id,email,submitted_at) VALUES('s1','e1','old@uw.example',1),('s2','e1','new@uw.example',1)`); err != nil {
			return err
		}
		return q.Exec(ctx, `INSERT INTO event_guests(id,event_id,email,name) VALUES('g1','e1','old@uw.example','Old Person'),('g2','e1','new@uw.example','New')`)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.Read().MemberStatus(ctx, "p-new")
	if err != nil {
		t.Fatal(err)
	}
	if got.PersonID != "p-new" || got.State != "removed" || got.RemovedAt != 300 || got.RemovedBy == nil || *got.RemovedBy != by || got.UndoUntil != 400 || got.Undo == nil || *got.Undo != `{"deactivatedUserId":"user-priya"}` || got.RegisteredAgain == nil || *got.RegisteredAgain != "2026-11-01" {
		t.Fatalf("round trip: %+v", got)
	}
	if _, err := db.Read().MemberStatus(ctx, "p-none"); err == nil {
		t.Fatal("missing status must be not found")
	}
	all, err := db.Read().RemovedMembers(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("removed: %+v %v", all, err)
	}
	for _, want := range []int{1, 0} { // the second run has nothing left to do
		n := -1
		err = db.Write(ctx, func(q *Queries) error {
			var e error
			n, e = q.ExpireRemovedMembers(ctx, 250)
			return e
		})
		if err != nil || n != want {
			t.Fatalf("expired n=%d err=%v, want %d", n, err, want)
		}
	}
	// The private copy is gone; who, when, which accounts and which rows stay. No email does.
	old, err := db.Read().MemberStatus(ctx, "p-old")
	if err != nil || old.State != MemberExpired || old.Snapshot != "{}" || old.RemovedAt != 100 || old.Undo == nil || *old.Undo != `{"accounts":[{"userId":"user-priya","wasOwner":false}],"attendance":[{"table":"reflections","id":"s1"}]}` {
		t.Fatalf("expired: %+v %v", old, err)
	}
	// A guest row says whose it is itself.
	var filed string
	if err := db.R.QueryRow(`SELECT group_concat(id||coalesce(member_id,'')) FROM event_guests`).Scan(&filed); err != nil || filed != "g1p-old,g2" {
		t.Fatalf("guest rows: %s %v", filed, err)
	}
	emails, err := db.Read().AttendanceEmails(ctx, []AttendanceRow{{"reflections", "s1"}, {"reflections", "no-longer-there"}})
	if err != nil || len(emails) != 1 || emails[0] != "old@uw.example" {
		t.Fatalf("attendance emails: %v %v", emails, err)
	}
	flags, err := db.Read().MemberFlags(ctx)
	if err != nil || flags["p-old"].Name == nil || *flags["p-old"].Name != "Old Person" {
		t.Fatalf("the mark lost its name: %+v %v", flags, err)
	}
	for id, state := range map[string]string{"p-new": MemberRemoved, "p-stuck": MemberRemoving} {
		if m, err := db.Read().MemberStatus(ctx, id); err != nil || m.State != state || m.Snapshot == "{}" {
			t.Fatalf("%s: %+v %v", id, m, err)
		}
	}
	if err := db.Write(ctx, func(q *Queries) error {
		for _, id := range []string{"p-new", "p-old", "p-stuck"} {
			if err := q.DeleteMemberStatus(ctx, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if all, err := db.Read().RemovedMembers(ctx); err != nil || len(all) != 0 {
		t.Fatalf("after delete: %+v %v", all, err)
	}
}

func TestMemberFlagsRoundTrip(t *testing.T) {
	t.Parallel()
	db := openMemberAdminDB(t)
	ctx := context.Background()
	by := "user-leadership"
	at := int64(1234)
	err := db.Write(ctx, func(q *Queries) error {
		if err := q.SaveMemberFlag(ctx, MemberFlag{PersonID: "p1", PotentialAlumAt: &at, PotentialAlumBy: &by, Note: strp("graduating")}); err != nil {
			return err
		}
		// A second save moves the stamp.
		later := at + 1
		return q.SaveMemberFlag(ctx, MemberFlag{PersonID: "p1", PotentialAlumAt: &later, PotentialAlumBy: &by, Note: nil})
	})
	if err != nil {
		t.Fatal(err)
	}
	flags, err := db.Read().MemberFlags(ctx)
	if err != nil || len(flags) != 1 {
		t.Fatalf("flags: %+v %v", flags, err)
	}
	f := flags["p1"]
	if f.PotentialAlumAt == nil || *f.PotentialAlumAt != 1235 || f.PotentialAlumBy == nil || *f.PotentialAlumBy != by || f.Note != nil {
		t.Fatalf("flag: %+v", f)
	}
	if err := db.Write(ctx, func(q *Queries) error { return q.DeleteMemberFlag(ctx, "p1") }); err != nil {
		t.Fatal(err)
	}
	if flags, err := db.Read().MemberFlags(ctx); err != nil || len(flags) != 0 {
		t.Fatalf("after clear: %+v %v", flags, err)
	}
}

// ReplaceMembers brings the mirror up to date; a removed member's own tables survive, and
// the sync does not bring the person back while their removal stands.
func TestReplaceMembersSkipsRemovedAndKeepsStatus(t *testing.T) {
	t.Parallel()
	db := openMemberAdminDB(t)
	ctx := context.Background()
	err := db.Write(ctx, func(q *Queries) error {
		if err := q.SaveMemberStatus(ctx, MemberStatus{PersonID: "p-gone", State: "removed", RemovedAt: 1, UndoUntil: 1 << 40, Snapshot: `{}`}); err != nil {
			return err
		}
		if err := q.SaveMemberFlag(ctx, MemberFlag{PersonID: "p-gone"}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	people := []cloudflare.Person{{ID: "p-gone", FirstName: "Gone", LastName: "Person", JoinDate: "2026-01-01"}, {ID: "p-stays", FirstName: "Stays", LastName: "Person", JoinDate: "2026-01-01"}}
	subs := []cloudflare.Submission{{ID: "s1", PersonID: "p-gone", Payload: "{}", ReceivedAt: "2026-01-01"}, {ID: "s2", PersonID: "p-stays", Payload: "{}", ReceivedAt: "2026-01-01"}}
	if err := db.Write(ctx, func(q *Queries) error { return q.ReplaceMembers(ctx, people, subs, 10) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Read().Member(ctx, "p-gone"); err == nil {
		t.Fatal("the sync resurrected a removed member")
	}
	if _, err := db.Read().Member(ctx, "p-stays"); err != nil {
		t.Fatal("the sync dropped a live member")
	}
	var subsCount int
	if err := db.R.QueryRow(`SELECT count(*) FROM members_submissions_mirror WHERE person_id='p-gone'`).Scan(&subsCount); err != nil || subsCount != 0 {
		t.Fatalf("removed member's submissions mirrored: %d %v", subsCount, err)
	}
	if _, err := db.Read().MemberStatus(ctx, "p-gone"); err != nil {
		t.Fatal("the refill wiped member_status")
	}
	if flags, err := db.Read().MemberFlags(ctx); err != nil || len(flags) != 1 {
		t.Fatal("the refill wiped member_flags")
	}
}

func TestEraseAnonymizesOneMembersGuestRows(t *testing.T) {
	t.Parallel()
	db := openMemberAdminDB(t)
	ctx := context.Background()
	if _, err := db.W.Exec(`INSERT INTO events(id,name,starts_at) VALUES('e1','Event','2026-01-01T00:00:00Z'),('e2','Other','2026-01-02T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO event_guests(id,event_id,email,name,checked_in_at) VALUES
		('g1','e1','ada@uw.example','Ada Lovelace',1),
		('g2','e1','ada@example.org','Ada Lovelace',NULL),
		('g3','e2','ada@uw.example','Ada Lovelace',1),
		('g4','e1','bob@uw.example','Bob Builder',1)`); err != nil {
		t.Fatal(err)
	}
	n := -1
	err := db.Write(ctx, func(q *Queries) error {
		p, err := q.PlanErase(ctx, MemberTrace{PersonID: "p-ada", Own: []string{"ada@uw.example", "ADA@example.org "}, Names: []string{"Ada Lovelace"}})
		if err != nil {
			return err
		}
		if len(p.Visits) != 3 || len(p.Kept) != 0 {
			t.Errorf("plan: %+v %+v", p.Visits, p.Kept)
		}
		n, err = q.Erase(ctx, p, 1)
		return err
	})
	if err != nil || n != 3 {
		t.Fatalf("anonymized %d %v", n, err)
	}
	rows, err := db.R.Query(`SELECT id,email,name,checked_in_at FROM event_guests ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string][]any{}
	for rows.Next() {
		var id, email string
		var name *string
		var checkedIn *int64
		if err := rows.Scan(&id, &email, &name, &checkedIn); err != nil {
			t.Fatal(err)
		}
		seen[id] = []any{email, name, checkedIn}
	}
	for _, id := range []string{"g1", "g2", "g3"} {
		email := seen[id][0].(string)
		if !strings.HasPrefix(email, "removed-") || !strings.HasSuffix(email, "@removed.invalid") {
			t.Errorf("%s email %q", id, email)
		}
		if seen[id][1].(*string) != nil {
			t.Errorf("%s name kept", id)
		}
	}
	if seen["g1"][2].(*int64) == nil || seen["g3"][2].(*int64) == nil {
		t.Error("check-ins lost: event totals would change")
	}
	if seen["g4"][0].(string) != "bob@uw.example" || seen["g4"][1].(*string) == nil {
		t.Error("another guest was anonymized")
	}
}

// Delete scrubs the member's snapshots from the audit log through the redaction-only
// exception; every other update stays impossible.
func TestScrubMemberAuditRedactsOnlySnapshots(t *testing.T) {
	t.Parallel()
	db := openMemberAdminDB(t)
	ctx := context.Background()
	mk := func(id, action, entityType, entityID, before, after string) {
		t.Helper()
		if _, err := db.W.Exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,before_json,after_json) VALUES(?,?,?,?,?,?)`, id, action, entityType, entityID, before, after); err != nil {
			t.Fatal(err)
		}
	}
	mk("a1", "member.update_requested", "member", "p1", `{"person_id":"p1"}`, `{"changes":{}}`)
	mk("a2", "member.updated", "member", "p1", `{"person_id":"p1"}`, `{"person_id":"p1","first_name":"Ada"}`)
	mk("a3", "user.updated", "user", "user-priya", `{"name":"Priya"}`, `{"name":"P"}`)
	scrub := func(q *Queries) (int, error) { return q.ScrubMemberAudit(ctx, "p1", 0) }
	n := -1
	// Not before the deletion itself is in the log.
	if err := db.Write(ctx, func(q *Queries) error { _, e := scrub(q); return e }); err == nil {
		t.Fatal("snapshots were scrubbed with no member.deleted entry")
	}
	mk("a4", "member.deleted", "member", "p1", `null`, `{"operation":"op"}`)
	mk("a5", "member.updated", "member", "p2", `{"person_id":"p2"}`, `{"person_id":"p2"}`)
	err := db.Write(ctx, func(q *Queries) error {
		var e error
		n, e = scrub(q)
		return e
	})
	if err != nil || n != 2 {
		t.Fatalf("scrubbed %d %v", n, err)
	}
	for _, id := range []string{"a1", "a2"} {
		var before, after *string
		var action string
		if err := db.R.QueryRow(`SELECT before_json,after_json,action FROM audit_log WHERE id=?`, id).Scan(&before, &after, &action); err != nil {
			t.Fatal(err)
		}
		if before != nil || after != nil {
			t.Errorf("%s still holds a snapshot", id)
		}
	}
	var before *string
	if err := db.R.QueryRow(`SELECT before_json FROM audit_log WHERE id='a3'`).Scan(&before); err != nil || before == nil {
		t.Fatalf("another entity's entry was scrubbed: %v", err)
	}
	for _, id := range []string{"a4", "a5"} {
		var after *string
		if err := db.R.QueryRow(`SELECT after_json FROM audit_log WHERE id=?`, id).Scan(&after); err != nil || after == nil {
			t.Errorf("%s was scrubbed: %v", id, err)
		}
		if _, err := db.W.Exec(`UPDATE audit_log SET before_json=NULL,after_json=NULL WHERE id=?`, id); err == nil {
			t.Errorf("%s can be blanked directly", id)
		}
	}
	if _, err := db.W.Exec(`UPDATE audit_log SET action='changed' WHERE id='a1'`); err == nil {
		t.Fatal("a non-redaction update passed the append-only trigger")
	}
	if _, err := db.W.Exec(`UPDATE audit_log SET before_json=NULL WHERE id='a3'`); err == nil {
		t.Fatal("a partial redaction passed the trigger (both snapshots must go)")
	}
}

// The redaction exception names every audit_log column, so a column added later has to be added
// to the trigger too; otherwise it could be rewritten along with a redaction.
func TestAuditRedactionCoversEveryColumn(t *testing.T) {
	t.Parallel()
	db := openMemberAdminDB(t)
	if _, err := db.W.Exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,after_json) VALUES('x1','member.updated','member','p1','{}'),('x2','member.deleted','member','p1',NULL)`); err != nil {
		t.Fatal(err)
	}
	rows, err := db.R.Query(`SELECT name FROM pragma_table_info('audit_log')`)
	if err != nil {
		t.Fatal(err)
	}
	cols := []string{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	rows.Close()
	for _, c := range cols {
		if c == "before_json" || c == "after_json" {
			continue
		}
		if _, err := db.W.Exec(`UPDATE audit_log SET before_json=NULL,after_json=NULL,` + c + `='9' WHERE id='x1'`); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("a redaction could rewrite %s (%v)", c, err)
		}
	}
	if _, err := db.W.Exec(`UPDATE audit_log SET before_json=NULL,after_json=NULL WHERE id='x1'`); err != nil {
		t.Fatalf("the redaction itself: %v", err)
	}
}

// A removal that was interrupted before D1 answered doesn't hide a member D1 still has, and the
// refill never drops its saved copy: D1 may still run the delete (cfsync settles it later).
func TestReplaceMembersKeepsAnUnconfirmedRemoval(t *testing.T) {
	t.Parallel()
	db := openMemberAdminDB(t)
	ctx := context.Background()
	for _, id := range []string{"p-kept", "p-gone"} {
		if err := db.Write(ctx, func(q *Queries) error {
			return q.SaveMemberStatus(ctx, MemberStatus{PersonID: id, State: MemberRemoving, RemovedAt: 1, UndoUntil: 1 << 40, Snapshot: `{}`})
		}); err != nil {
			t.Fatal(err)
		}
	}
	people := []cloudflare.Person{{ID: "p-kept", FirstName: "Still", LastName: "Here", JoinDate: "2026-01-01"}}
	if err := db.Write(ctx, func(q *Queries) error { return q.ReplaceMembers(ctx, people, nil, 10) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Read().Member(ctx, "p-kept"); err != nil {
		t.Fatal("a member D1 still has was hidden")
	}
	for _, id := range []string{"p-kept", "p-gone"} {
		if _, err := db.Read().MemberStatus(ctx, id); err != nil {
			t.Fatalf("the saved copy of %s was dropped", id)
		}
	}
}
