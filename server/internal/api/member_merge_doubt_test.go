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
		"a form of a third member":     {`UPDATE Membership_submissions SET person_id='m-plain' WHERE submission_id='v2'`},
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
		"the kept one is another, merged": {k: 3, do: []string{`UPDATE People SET first_name='Wren',last_name='Else',site_only=NULL WHERE person_id='m-rowan'`}},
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
	// A new column between a merge and its undo is no obstacle: the record comes back without a value.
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
	// Someone who shared one address may not take the other.
	l := newMergeLab(t, mergeKinds[3])
	l.d1.exec(`UPDATE People SET uw_email='other@uw.example' WHERE person_id='m-rowan'`)
	l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-new','other@uw.example','Rowan','Vale','2026-01-01',1)`)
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
		l.d1.exec(`INSERT INTO Membership_submissions VALUES(?,?,?,'2026-01-01')`, id, person, `{"q":"`+strings.Repeat("x", 1_200_000)+`"}`)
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
		for _, refuse := range []string{"sqlite_master WHERE type IN", "SELECT * FROM Membership_submissions", "PRAGMA index_list", "UPDATE", "INSERT INTO People", "DELETE FROM People"} {
			t.Run(fmt.Sprintf("undo=%v %s", undo, refuse), func(t *testing.T) {
				l, act := mergeStep{kind: mergeKinds[1], undo: undo}.start(t)
				var log bytes.Buffer
				l.svc().Log = slog.New(slog.NewJSONHandler(&log, nil))
				l.d1.refuse, l.d1.reason = refuse, "constraint failed: "+secret
				err := act()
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
