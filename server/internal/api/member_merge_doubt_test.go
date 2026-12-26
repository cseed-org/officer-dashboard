package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// What a merge must not take for granted: that a row with the same ID is the same one, that two
// clocks agree, that nobody else is at it, that D1's structure stays, or that D1 takes any size.

// second is another dashboard process on the same database file, with its own way to D1.
func (l *mergeLab) second(url string) *cfsync.Service {
	l.t.Helper()
	db, err := store.Open(fmt.Sprint(l.scalar(`SELECT file FROM pragma_database_list WHERE name='main'`)))
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(db.Close)
	client := cloudflare.New(l.svc().Client.Config)
	client.BaseURL = url
	return &cfsync.Service{Client: client, DB: db, Now: l.svc().Now}
}

func dropD1(http.ResponseWriter, string) { panic(http.ErrAbortHandler) }

// lost makes the merge or undo, of which D1 runs k statements and never answers.
func (s mergeStep) lost(t *testing.T) *mergeLab {
	t.Helper()
	l, act := s.start(t)
	l.once(func(w http.ResponseWriter, body string) { l.some(body, s.k); dropD1(w, body) })
	if err := act(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
		t.Fatal(err)
	}
	return l
}

// waits: the operation is still there with its copies, and says why.
func (l *mergeLab) waits(state string) {
	l.t.Helper()
	all := l.merges()
	if len(all) != 1 || all[0].State != state || all[0].Problem == nil {
		l.t.Fatalf("want %s and a reason, got %q:\n%s", state, l.state(), l.d1.dump())
	}
	l.kept(state)
}

func TestMergeUndoRefusesReusedIDs(t *testing.T) {
	t.Parallel()
	for name, do := range map[string][]string{
		"another person under the kept ID": {
			`DELETE FROM Membership_submissions WHERE person_id='m-rowan'`, `DELETE FROM Alt_contacts`, `DELETE FROM People WHERE person_id='m-rowan'`,
			`INSERT INTO People(person_id,uw_email,first_name,last_name,preferred_name,join_date,agreed_to_membership_agreement,has_been_cseed_officer) VALUES('m-rowan','rvale@uw.example','Wren','Else','Ro','2025-10-01',1,1)`,
		},
		"the same name again, without the forms": {
			`DELETE FROM Membership_submissions WHERE person_id='m-rowan'`, `DELETE FROM Alt_contacts`, `DELETE FROM People WHERE person_id='m-rowan'`,
			`INSERT INTO People(person_id,uw_email,first_name,last_name,preferred_name,join_date,agreed_to_membership_agreement,has_been_cseed_officer) VALUES('m-rowan','rvale@uw.example','Rowan','Vale','Ro','2025-10-01',1,1)`,
		},
		"another form under an old ID": {`DELETE FROM Membership_submissions WHERE submission_id='v2'`, `INSERT INTO Membership_submissions VALUES('v2','m-rowan','{"new":1}','2026-12-01')`},
		"a form that is gone":          {`DELETE FROM Membership_submissions WHERE submission_id='v2'`},
		"another person, and the forms came back": {
			`UPDATE Membership_submissions SET person_id='m-plain' WHERE submission_id IN ('v1','v2')`,
			`DELETE FROM Membership_submissions WHERE person_id='m-rowan'`, `DELETE FROM Alt_contacts`, `DELETE FROM People WHERE person_id='m-rowan'`,
			`INSERT INTO People(person_id,uw_email,first_name,last_name,preferred_name,join_date,agreed_to_membership_agreement,has_been_cseed_officer) VALUES('m-rowan','rvale@uw.example','Rowan','Vale','Ro','2025-10-01',1,1)`,
			`UPDATE Membership_submissions SET person_id='m-rowan' WHERE submission_id IN ('v1','v2')`,
		},
		"a form with something new in it": {`ALTER TABLE Membership_submissions ADD COLUMN note TEXT`, `UPDATE Membership_submissions SET note='new' WHERE submission_id='v2'`},
		"a form with a new column":        {`ALTER TABLE Membership_submissions ADD COLUMN note TEXT`},
		"a form of a third member":        {`UPDATE Membership_submissions SET person_id='m-plain' WHERE submission_id='v2'`},
	} {
		t.Run(name, func(t *testing.T) {
			l, _ := mergeStep{kind: mergeKinds[1], undo: true}.start(t)
			for _, q := range do {
				l.d1.exec(q)
			}
			before := l.d1.dump()
			var refused *cfsync.MergeRefused
			if err := l.undo(); !errors.As(err, &refused) || l.d1.dump() != before || l.state() != store.MergeMerged {
				t.Fatalf("%v, state %q:\n%s", err, l.state(), l.d1.dump())
			}
		})
	}
}

// The dashboard's clock and D1's don't have to agree, or go at the same speed.
func TestMergeWaitsForD1sClock(t *testing.T) {
	t.Parallel()
	for _, undo := range []bool{false, true} {
		t.Run(fmt.Sprintf("undo=%v", undo), func(t *testing.T) {
			s := mergeStep{kind: mergeKinds[0], undo: undo}
			l, act := s.start(t)
			d1 := l.clock.Add(-40 * time.Minute)
			l.d1.clock = func() time.Time { return d1 }
			before, state := l.d1.dump(), l.state()
			body := l.once(dropD1)
			if err := act(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
				t.Fatal(err)
			}
			d1 = d1.Add(time.Minute)
			l.settle() // 16 minutes here, one there
			l.unsettled(undo)
			l.d1.later(*body)
			if l.d1.dump() == before {
				t.Fatal("it could no longer run, so this test shows nothing")
			}
			l.kept("late")
			// D1 has moved on, and no time has passed here.
			d1 = d1.Add(5 * time.Minute)
			l.srv.MemberUpkeep(t.Context())
			if want := map[bool]string{false: store.MergeMerged, true: ""}[undo]; l.state() != want {
				t.Fatalf("state %q, want %q", l.state(), want)
			}
			// The other end: nothing ran, and it is given up only once it can't.
			l, act = s.start(t)
			d1 = l.clock
			l.d1.clock = func() time.Time { return d1 }
			body = l.once(dropD1)
			_ = act()
			d1 = d1.Add(6 * time.Minute)
			l.srv.MemberUpkeep(t.Context())
			l.d1.later(*body)
			if l.d1.dump() != before || l.state() != state {
				t.Fatalf("given up, and then it ran: %q\n%s", l.state(), l.d1.dump())
			}
		})
	}
}

// Another process on the same file makes an overlapping merge while this one looks.
func TestMergeOverlapIsCheckedWhenItIsSaved(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	other, did := l.second(l.d1.URL), false
	l.on(func(_ http.ResponseWriter, body string, _ func()) bool {
		if !did && strings.Contains(body, "lower(trim(uw_email)) IN") {
			did = true
			r := l.request()
			r.KeptID, r.ExtraID = "m-plain", keptID
			r.Changes = nil
			l.d1.exec(`DELETE FROM Alt_contacts`)
			if _, err := other.Merge(t.Context(), r); err != nil {
				t.Error(err)
			}
		}
		return false
	})
	var refused *cfsync.MergeRefused
	if err := l.merge(); !errors.As(err, &refused) || !did {
		t.Fatalf("%v", err)
	}
	if all := l.merges(); len(all) != 1 || all[0].KeptID != "m-plain" || l.d1.person(extraID) != 1 {
		t.Fatalf("%d merges:\n%s", len(all), l.d1.dump())
	}
}

// Two processes look at the same half-done merge. The one with the older record sends nothing, and
// leaves the other's attempt on file.
func TestMergeOnlyOneProcessGoesOn(t *testing.T) {
	t.Parallel()
	for _, undo := range []bool{false, true} {
		t.Run(fmt.Sprintf("undo=%v", undo), func(t *testing.T) {
			l := mergeStep{kind: mergeKinds[1], undo: undo, k: 1}.lost(t)
			l.clock = l.clock.Add(16 * time.Minute)
			// The other one's attempt gets no answer.
			deaf := proxyD1(t, l.testEnv, l.d1)
			l.svc().Client.BaseURL = l.p.URL
			deaf.on(func(_ http.ResponseWriter, body string, _ func()) bool {
				if isMergeWrite(body) {
					panic(http.ErrAbortHandler)
				}
				return false
			})
			other, sent, did := l.second(deaf.URL), 0, false
			row := func() string {
				return fmt.Sprint(l.scalar(`SELECT json_array(state,expires_at,revision,problem) FROM member_merges`))
			}
			theirs := ""
			l.on(func(_ http.ResponseWriter, body string, _ func()) bool {
				if isMergeWrite(body) {
					sent++
				} else if !did {
					did = true
					_ = other.SettleMerges(t.Context())
					theirs = row()
				}
				return false
			})
			before := l.d1.dump()
			l.srv.MemberUpkeep(t.Context())
			l.heard()
			if !did || sent != 0 || l.d1.dump() != before || row() != theirs {
				t.Fatalf("sent %d, the record is %s, theirs %s", sent, row(), theirs)
			}
			// Later, one of them finishes it.
			l.settle()
			if want := map[bool]string{false: store.MergeMerged, true: ""}[undo]; l.state() != want {
				t.Fatalf("state %q", l.state())
			}
		})
	}
}

// Recovery drops a copy only when D1 is shown to hold every original.
func TestMergeRecoveryNeedsProof(t *testing.T) {
	t.Parallel()
	kind := mergeKinds[0]
	wren := `INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-vale','rvale@uw.example','Wren','Else','2025-10-01',1)`
	for name, c := range map[string]struct {
		undo bool
		k    int
		do   []string
	}{
		"forms gone before the delete":    {k: 1, do: []string{`DELETE FROM Membership_submissions WHERE submission_id IN ('v1','v2')`}},
		"forms gone, nothing ran":         {do: []string{`DELETE FROM Membership_submissions WHERE submission_id='v1'`}},
		"forms gone, all of it ran":       {k: 3, do: []string{`DELETE FROM Membership_submissions WHERE submission_id='v1'`}},
		"a form with a third member":      {k: 3, do: []string{`UPDATE Membership_submissions SET person_id='m-plain' WHERE submission_id='v1'`}},
		"an old form's ID used again":     {k: 3, do: []string{`UPDATE Membership_submissions SET payload_json='{"new":1}',received_at='2026-12-01' WHERE submission_id='v1'`}},
		"a form that can't be told apart": {k: 1, do: []string{`INSERT INTO Membership_submissions VALUES('','m-rowan','{}','2026-12-01')`}},
		"another person, same join date":  {undo: true, do: []string{`UPDATE People SET uw_email=NULL WHERE person_id='m-rowan'`, wren}},
		"another person, nothing ran":     {do: []string{`DELETE FROM Membership_submissions WHERE person_id='m-vale'`, `DELETE FROM People WHERE person_id='m-vale'`, wren}},
		"another person with the forms, undone": {undo: true, k: 3, do: []string{
			`UPDATE Membership_submissions SET person_id='m-plain' WHERE submission_id IN ('v1','v2')`, `DELETE FROM People WHERE person_id='m-vale'`,
			`INSERT INTO People(person_id,uw_email,first_name,last_name,demographics,join_date,agreed_to_membership_agreement) VALUES('m-vale','rvale@uw.example','Rowan','Vale','somebody else','2025-10-01',1)`,
			`UPDATE Membership_submissions SET person_id='m-vale' WHERE submission_id IN ('v1','v2')`}},
		"another person with the forms, nothing ran": {do: []string{
			`UPDATE Membership_submissions SET person_id='m-plain' WHERE submission_id IN ('v1','v2')`, `DELETE FROM People WHERE person_id='m-vale'`,
			`INSERT INTO People(person_id,uw_email,first_name,last_name,demographics,join_date,agreed_to_membership_agreement) VALUES('m-vale','rvale@uw.example','Rowan','Vale','somebody else','2025-10-01',1)`,
			`UPDATE Membership_submissions SET person_id='m-vale' WHERE submission_id IN ('v1','v2')`}},
		"an edit of the kept one, undone":      {undo: true, k: 3, do: []string{`UPDATE People SET site_only='edited' WHERE person_id='m-rowan'`}},
		"an edit of the kept one, nothing ran": {do: []string{`UPDATE People SET site_only='edited' WHERE person_id='m-rowan'`}},
		"an edit of the restored one":          {undo: true, k: 3, do: []string{`UPDATE People SET site_only='edited' WHERE person_id='m-vale'`}},
		"the kept one is another, merged":      {k: 3, do: []string{`UPDATE People SET first_name='Wren',last_name='Else',site_only=NULL WHERE person_id='m-rowan'`}},
	} {
		t.Run(name, func(t *testing.T) {
			l := mergeStep{kind: kind, undo: c.undo, k: c.k}.lost(t)
			for _, q := range c.do {
				l.d1.exec(q)
			}
			before := l.d1.dump()
			l.settle()
			l.waits(map[bool]string{false: store.MergeMerging, true: store.MergeUndoing}[c.undo])
			if l.d1.dump() != before {
				t.Fatal("something was written")
			}
		})
	}
	// Members without any form: a replacement with the same name and date isn't the original either.
	t.Run("a replacement without forms", func(t *testing.T) {
		l := newMergeLab(t, kind)
		l.d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-vale'`)
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		l.once(func(w http.ResponseWriter, body string) { l.some(body, 1); dropD1(w, body) }) // all but the insert
		if err := l.undo(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
			t.Fatal(err)
		}
		l.d1.exec(`INSERT INTO People(person_id,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-vale','Rowan','Vale','2025-10-01',1)`)
		l.settle()
		if all := l.merges(); len(all) != 1 || all[0].State != store.MergeUndoing || all[0].Problem == nil {
			t.Fatalf("dropped the only copy: %q", l.state())
		}
	})
}

// The dashboard stopped after it saved a merge or undo and before it sent anything. That one is
// dropped, whatever D1 holds by now: no statement of it is under way.
func TestMergeNeverSentIsDropped(t *testing.T) {
	t.Parallel()
	for _, undo := range []bool{false, true} {
		for name, do := range map[string]string{
			"nothing else": `SELECT 1`,
			"a new name":   `UPDATE People SET last_name='Else' WHERE person_id='m-rowan'`,
			"a trigger":    `CREATE TRIGGER u AFTER UPDATE ON People BEGIN SELECT 1; END`,
			"too much":     `INSERT INTO Membership_submissions SELECT 'big'||value,'m-rowan','{"q":"'||printf('%.*c',1900000,'x')||'"}','2026-01-01' FROM json_each('[1,2,3,4,5,6,7,8,9,10]')`,
		} {
			t.Run(fmt.Sprintf("undo=%v %s", undo, name), func(t *testing.T) {
				l, act := mergeStep{kind: mergeKinds[0], undo: undo}.start(t)
				state, saved := l.state(), map[bool]string{false: store.MergeMerging, true: store.MergeUndoing}[undo]
				l.on(func(http.ResponseWriter, string, func()) bool {
					if l.state() == saved {
						panic(http.ErrAbortHandler)
					}
					return false
				})
				if err := act(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) || l.state() != saved {
					t.Fatalf("%v, state %q", err, l.state())
				}
				l.p.on(nil)
				l.d1.exec(do)
				before := l.d1.dump()
				if seen := l.found(); seen.str("answer") != "read" || seen.str("stands") != "start" || len(seen.list("inTheWay")) != 0 {
					t.Errorf("the page says %s", seen.Raw)
				}
				l.srv.MemberUpkeep(t.Context())
				if l.d1.dump() != before || l.state() != state {
					t.Fatalf("state %q, want %q", l.state(), state)
				}
			})
		}
	}
}

// D1's structure changes after the merge was planned.
func TestMergeStopsWhenTheStructureChanges(t *testing.T) {
	t.Parallel()
	changes := map[string][]string{
		"a column with a value": {`ALTER TABLE People ADD COLUMN locker TEXT`, `UPDATE People SET locker='12' WHERE person_id='m-vale'`},
		"an empty column":       {`ALTER TABLE People ADD COLUMN locker TEXT`},
		"a trigger":             {`CREATE TRIGGER u AFTER UPDATE ON People BEGIN SELECT 1; END`},
		"a cascading key":       {`CREATE TABLE Badges(id TEXT PRIMARY KEY, person_id TEXT REFERENCES People(person_id) ON DELETE CASCADE)`, `INSERT INTO Badges VALUES('b1','m-vale')`},
		"a unique rule":         {`CREATE UNIQUE INDEX one_name ON People(first_name,join_date,person_id)`},
	}
	for name, change := range changes {
		for _, inside := range []bool{false, true} { // between the check and the statements
			t.Run(fmt.Sprintf("%s inside=%v", name, inside), func(t *testing.T) {
				s := mergeStep{kind: mergeKinds[1], k: 2}
				l := newMergeLab(t, s.kind)
				alter := func() {
					for _, q := range change {
						l.d1.exec(q)
					}
				}
				changed := ""
				if inside {
					l.once(func(w http.ResponseWriter, body string) {
						alter()
						changed = l.d1.dump()
						l.d1.later(body)
						dropD1(w, body)
					})
					if err := l.merge(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
						t.Fatal(err)
					}
				} else {
					l = s.lost(t)
					alter()
					changed = l.d1.dump()
				}
				if l.d1.dump() != changed {
					t.Fatalf("written anyway:\n%s", l.d1.dump())
				}
				l.settle()
				if l.d1.dump() != changed || l.d1.person(extraID) != 1 {
					t.Fatalf("written anyway, later:\n%s", l.d1.dump())
				}
				if !inside {
					l.waits(store.MergeMerging)
					// With another column a record isn't the saved one; otherwise only the structure is new.
					if why := *l.merges()[0].Problem; strings.Contains(why, "structure") == strings.Contains(name, "column") {
						t.Fatalf("it says %q", why)
					}
				}
			})
		}
	}
}

// The structure that was looked at is the one that was written down. A trigger that comes and goes
// between the requests isn't missed.
func TestMergeInspectsWhatItWritesDown(t *testing.T) {
	t.Parallel()
	const trigger = `CREATE TRIGGER d AFTER DELETE ON People BEGIN INSERT INTO Copies VALUES(OLD.first_name); END`
	l, n := newMergeLab(t, mergeKinds[1]), 0
	l.d1.exec(`CREATE TABLE Copies(name TEXT)`)
	l.d1.exec(trigger)
	l.on(func(_ http.ResponseWriter, body string, _ func()) bool {
		n++
		switch {
		case strings.Contains(body, "unixepoch('now') AS clock") && n > 1:
			l.d1.exec(`DROP TRIGGER IF EXISTS d`)
			l.d1.exec(trigger)
		case n == 2:
			l.d1.exec(`DROP TRIGGER d`)
		}
		return false
	})
	var refused *cfsync.MergeRefused
	if err := l.merge(); !errors.As(err, &refused) || l.d1.person(extraID) != 1 || l.d1.count(`SELECT count(*) FROM Copies`) != 0 {
		t.Fatalf("%v; D1 has\n%s", err, l.d1.dump())
	}
}

// A new column between a merge and its undo is no obstacle: the record comes back without a value.
func TestMergeUndoAfterANewColumn(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	l.d1.exec(`ALTER TABLE People ADD COLUMN locker TEXT`)
	l.d1.exec(`UPDATE People SET locker='7' WHERE person_id='m-rowan'`)
	if err := l.undo(); err != nil {
		t.Fatal(err)
	}
	if l.d1.count(`SELECT count(*) FROM People WHERE person_id='m-vale' AND locker IS NULL AND site_only='extra only'`) != 1 || l.d1.count(`SELECT count(*) FROM People WHERE person_id='m-rowan' AND locker='7'`) != 1 {
		t.Fatalf("D1 has\n%s", l.d1.dump())
	}
}

// Somebody new has one of the addresses when a merge or undo is taken back.
func TestMergeNeverSharesAnAddressAnew(t *testing.T) {
	t.Parallel()
	const claim = `INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','rvale@uw.example','Rowan','Vale','2026-12-01',1)`
	for _, kind := range []mergeKind{mergeKinds[0], mergeKinds[3]} {
		t.Run(kind.name, func(t *testing.T) {
			l := mergeStep{kind: kind, k: 2}.lost(t) // the extra record is gone
			l.d1.exec(claim)
			l.settle()
			l.waits(store.MergeMerging)
			if l.d1.person(extraID) != 0 || l.d1.count(`SELECT count(*) FROM People WHERE person_id='m-new' AND uw_email='rvale@uw.example'`) != 1 {
				t.Fatalf("D1 has\n%s", l.d1.dump())
			}
		})
	}
	// Taking an undo back would give the kept member the merge's address again.
	t.Run("the kept member's", func(t *testing.T) {
		l := newMergeLab(t, mergeKinds[3])
		l.d1.exec(`UPDATE People SET uw_email='other@uw.example' WHERE person_id='m-rowan'`)
		syncMembers(t, l.testEnv)
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		l.once(func(w http.ResponseWriter, body string) { l.some(body, 1); dropD1(w, body) })
		if err := l.undo(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
			t.Fatal(err)
		}
		l.d1.exec(claim)
		before := l.d1.dump()
		l.settle()
		l.waits(store.MergeUndoing)
		if l.d1.dump() != before {
			t.Fatalf("D1 has\n%s", l.d1.dump())
		}
	})
	// Someone who shared one address may not take the other.
	l := newMergeLab(t, mergeKinds[3])
	l.d1.exec(`UPDATE People SET uw_email='other@uw.example' WHERE person_id='m-rowan'`)
	l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','other@uw.example','Rowan','Vale','2026-01-01',1),('m-too','other@uw.example','Rowan','Vale','2026-01-01',1)`)
	syncMembers(t, l.testEnv)
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	l.d1.exec(`UPDATE People SET uw_email='rvale@uw.example' WHERE person_id='m-new'`)
	var refused *cfsync.MergeRefused
	if err := l.undo(); !errors.As(err, &refused) || l.state() != store.MergeMerged {
		t.Fatalf("%v", err)
	}
	l.d1.exec(`UPDATE People SET uw_email='other@uw.example' WHERE person_id='m-new'`)
	if err := l.undo(); err != nil {
		t.Fatal(err)
	}
}

// What D1 would never take is refused before anything is saved or sent.
func TestMergeKeepsToD1sLimits(t *testing.T) {
	t.Parallel()
	big := func(l *mergeLab, id, person string) {
		l.d1.exec(`INSERT INTO Membership_submissions VALUES(?,?,?,'2026-01-01')`, id, person, `{"q":"`+strings.Repeat("x", 900_000)+`"}`)
	}
	refusedBy := func(t *testing.T, l *mergeLab, act func() error, state string) {
		t.Helper()
		before := l.d1.dump()
		l.d1.seen = nil
		var refused *cfsync.MergeRefused
		if err := act(); !errors.As(err, &refused) || slices.ContainsFunc(l.d1.seen, isMergeWrite) || l.d1.dump() != before || l.state() != state {
			t.Fatalf("%v, state %q", err, l.state())
		}
	}
	t.Run("two large forms", func(t *testing.T) {
		l := newMergeLab(t, mergeKinds[0])
		big(l, "b1", keptID)
		big(l, "b2", extraID)
		refusedBy(t, l, l.merge, "")
	})
	t.Run("a large form since", func(t *testing.T) {
		l := newMergeLab(t, mergeKinds[0])
		big(l, "b1", extraID)
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		big(l, "b2", keptID)
		big(l, "b3", keptID)
		refusedBy(t, l, l.undo, store.MergeMerged)
	})
	t.Run("an odd column since", func(t *testing.T) {
		l := newMergeLab(t, mergeKinds[0])
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		l.d1.exec(`ALTER TABLE People ADD COLUMN "odd'name" TEXT`)
		refusedBy(t, l, l.undo, store.MergeMerged)
	})
	t.Run("a hundred columns", func(t *testing.T) {
		l := newMergeLab(t, mergeKinds[1])
		for i := l.d1.count(`SELECT count(*) FROM pragma_table_info('People')`); i < 100; i++ {
			l.d1.exec(fmt.Sprintf(`ALTER TABLE People ADD COLUMN one_of_many_columns_%d TEXT DEFAULT 'v'`, i))
		}
		before := l.d1.dump()
		if err := l.merge(); err != nil {
			t.Fatal(err)
		}
		if err := l.undo(); err != nil || l.d1.dump() != before {
			t.Fatal(err)
		}
	})
}

// Cloudflare's own words can hold a member's data. They go nowhere.
func TestMergeRepeatsNothingCloudflareSays(t *testing.T) {
	t.Parallel()
	const secret = "sentinel-7f3a"
	for _, undo := range []bool{false, true} {
		writes := map[bool]string{false: "DELETE FROM People", true: "INSERT INTO People"}
		for _, refuse := range []string{"FROM sqlite_master", "SELECT * FROM Membership_submissions", "PRAGMA index_list", "UPDATE", writes[undo]} {
			t.Run(fmt.Sprintf("undo=%v %s", undo, refuse), func(t *testing.T) {
				l, act := mergeStep{kind: mergeKinds[1], undo: undo}.start(t)
				var log bytes.Buffer
				l.svc().Log = slog.New(slog.NewJSONHandler(&log, nil))
				l.d1.refuse, l.d1.reason = refuse, "constraint failed: "+secret
				err := act()
				if l.d1.refused == 0 {
					t.Fatal("nothing was refused, so this test shows nothing")
				}
				l.settle()
				var said *cloudflare.RejectedError
				if errors.As(err, &said) {
					t.Errorf("Cloudflare's error is in %T", err)
				}
				answer, _ := json.Marshal(err)
				everything := fmt.Sprintf("%v %+v %s %s ", err, err, answer, log.String()) +
					fmt.Sprint(l.scalar(`SELECT group_concat(coalesce(before_json,'')||coalesce(after_json,'')) FROM audit_log`), l.scalar(`SELECT group_concat(problem) FROM member_merges`))
				if strings.Contains(everything, secret) {
					t.Errorf("repeated: %s", everything)
				}
			})
		}
	}
}

// D1 runs a statement until 300 seconds after its clock was read, and a minute later the dashboard
// goes on.
func TestMergeDeadlineToTheSecond(t *testing.T) {
	t.Parallel()
	for after, want := range map[int]struct{ runs, waits bool }{299: {true, true}, 300: {false, true}, 359: {false, true}, 360: {false, false}} {
		t.Run(fmt.Sprint(after), func(t *testing.T) {
			l := newMergeLab(t, mergeKinds[0])
			d1 := l.clock
			l.d1.clock = func() time.Time { return d1 }
			body := l.once(dropD1)
			if err := l.merge(); !errors.Is(err, cfsync.ErrMergeUnconfirmed) {
				t.Fatal(err)
			}
			before := l.d1.dump()
			d1 = d1.Add(time.Duration(after) * time.Second)
			l.srv.MemberUpkeep(t.Context())
			if (l.state() == store.MergeMerging) != want.waits {
				t.Errorf("state %q", l.state())
			}
			l.d1.later(*body)
			if (l.d1.dump() != before) != want.runs {
				t.Errorf("D1 has\n%s", l.d1.dump())
			}
		})
	}
}

// Two rows with one ID can't be told apart, so nothing is planned. By itself the statement moves
// only the previous owner's.
func TestMergeNeverMovesAThirdMembersForm(t *testing.T) {
	t.Parallel()
	for table, key := range map[string]string{"Membership_submissions": "submission_id TEXT", "People": "person_id TEXT"} {
		for name, instead := range map[string]string{"no key": "", "a partial one": `CREATE UNIQUE INDEX k ON %s(%s) WHERE %[2]s<>'v1'`, "a pair": `CREATE UNIQUE INDEX k ON %s(%s,rowid_)`} {
			t.Run(table+" "+name, func(t *testing.T) {
				l := newMergeLab(t, mergeKinds[3])
				column := strings.Fields(key)[0]
				l.d1.exec(`DROP TABLE Alt_contacts`)
				if table == "People" { // a key that is referred to has to be unique
					l.d1.replaceIn("Membership_submissions", " REFERENCES People(person_id)", "")
					l.d1.replaceIn("People", " REFERENCES People(person_id)", "")
				}
				l.d1.replaceIn(table, key+" PRIMARY KEY", key)
				instead = strings.Replace(instead, "rowid_", map[string]string{"People": "join_date", "Membership_submissions": "received_at"}[table], 1)
				if instead != "" {
					l.d1.exec(fmt.Sprintf(instead, table, column))
				}
				if table == "Membership_submissions" && name != "a partial one" {
					l.d1.exec(`INSERT INTO Membership_submissions VALUES('v1','m-plain','{"theirs":1}','2026-05-05')`)
				}
				before := l.d1.dump()
				var refused *cfsync.MergeRefused
				if err := l.merge(); !errors.As(err, &refused) || l.d1.dump() != before {
					t.Fatalf("%v; D1 has\n%s", err, l.d1.dump())
				}
			})
		}
	}
	l := newMergeLab(t, mergeKinds[3])
	l.d1.replaceIn("Membership_submissions", "submission_id TEXT PRIMARY KEY", "submission_id TEXT")
	l.d1.exec(`INSERT INTO Membership_submissions VALUES('v1','m-plain','{"theirs":1}','2026-05-05')`)
	c := l.svc().Client
	now, err := c.ReadMerge(t.Context(), keptID, extraID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := cloudflare.PlanMerge(keptID, extraID, now, cloudflare.Structure{Text: now.Structure}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, way := range [][2]int{{0, 1}, {1, 0}} {
		statements, err := plan.Statements(way[0], way[1], now.Clock+60)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Batch(t.Context(), statements); err != nil {
			t.Fatal(err)
		}
		if l.d1.submissions(extraID) != 2*way[0] || l.d1.count(`SELECT count(*) FROM Membership_submissions WHERE submission_id='v1' AND person_id='m-plain'`) != 1 {
			t.Fatalf("%v: D1 has\n%s", way, l.d1.dump())
		}
	}
}

// A read that can't work any more, or never does, asks for a person. The copies stay.
func TestMergeSaysWhenD1CantBeRead(t *testing.T) {
	t.Parallel()
	t.Run("an answer that is too large", func(t *testing.T) {
		l := mergeStep{kind: mergeKinds[1], k: 1}.lost(t)
		for i := range 10 {
			l.d1.exec(`INSERT INTO Membership_submissions VALUES(?,'m-rowan',?,'2026-01-01')`, fmt.Sprintf("b%d", i), `{"q":"`+strings.Repeat("x", 1_900_000)+`"}`)
		}
		l.settle()
		l.waits(store.MergeMerging)
	})
	t.Run("a read that is always refused", func(t *testing.T) {
		l := mergeStep{kind: mergeKinds[1], k: 1}.lost(t)
		l.d1.refuse, l.d1.reason = "SELECT * FROM People WHERE person_id IN", "no such column"
		for look := 0; look <= 13; look++ { // the first try was look 0
			if asked := l.merges()[0].Problem != nil; asked != (look >= 12) || l.auditCount("member.merge_unfinished", keptID) != map[bool]int64{true: 1}[asked] {
				t.Fatalf("after %d looks: asked is %v", look, asked)
			}
			l.settle()
		}
		if n, err := l.db.Read().StuckMerges(t.Context(), true); err != nil || len(n) != 1 || l.state() != store.MergeMerging {
			t.Fatalf("%v stuck, %v, state %q", n, err, l.state())
		}
		// Once D1 can be read again, the upkeep finishes it by itself.
		l.d1.refuse = ""
		l.settle()
		if l.state() != store.MergeMerged || l.merges()[0].Problem != nil {
			t.Fatalf("state %q", l.state())
		}
	})
}
