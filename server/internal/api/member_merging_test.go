package api

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// The routes of a merge and its undo. What a merge does is tested in member_merge*_test.go.

const mergePath = "/api/members/" + keptID + "/merge"

// openMergeLab is a mergeLab where merging is on.
func openMergeLab(t *testing.T) *mergeLab {
	t.Helper()
	l := newMergeLab(t, mergeKinds[0])
	l.srv.mergesInTests = true
	return l
}

func mergeBody(kv ...any) map[string]any {
	return with(map[string]any{"extraId": extraID, "take": []string{"uw_email", "preferred_name", "major", "join_date"}}, kv...)
}

func (l *mergeLab) look(who actor) reply {
	l.t.Helper()
	return l.mustOK(l.post(mergePath+"/preview", mergeBody(), who))
}

func (l *mergeLab) confirm(seen reply, who actor) reply {
	l.t.Helper()
	return l.post(mergePath, mergeBody("fingerprint", seen.str("fingerprint")), who)
}

func (l *mergeLab) confirmUndo(seen reply, who actor) reply {
	l.t.Helper()
	return l.post(mergePath+"/undo", map[string]any{"fingerprint": seen.str("fingerprint")}, who)
}

func (l *mergeLab) mark(id, note string) {
	l.t.Helper()
	l.exec(`INSERT INTO member_flags(person_id,potential_alum_at,note) VALUES(?,1,?)`, id, note)
}

// Merging is off until the last pull request of the feature: this test goes away with it.
func TestMergingIsSwitchedOff(t *testing.T) {
	t.Parallel()
	if mergingMembers {
		t.Fatal("merging members is on")
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	uses := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		uses += strings.Count(string(raw), "mergesInTests bool") + strings.Count(string(raw), "|| s.mergesInTests ||")
		if n := strings.Count(string(raw), ".mergesInTests"); n != strings.Count(string(raw), "|| s.mergesInTests ||") || strings.Contains(string(raw), "mergesInTests:") {
			t.Errorf("%s sets mergesInTests", name)
		}
	}
	if uses != 2 {
		t.Errorf("mergesInTests is in %d places, want its declaration and mergingOn", uses)
	}
	l := newMergeLab(t, mergeKinds[0])
	// The setting for the browser tests does nothing in a release build.
	l.srv.cfg.DevMemberMerging = !DevBuild
	if p := l.mustOK(l.get("/api/people/"+keptID, l.owner())); p.at("merging") != false || p.at("merge") != nil {
		t.Errorf("the profile offers merging: %v %v", p.at("merging"), p.at("merge"))
	}
	if d := l.mustOK(l.get("/api/people/duplicates", l.owner())); d.at("merging") != false {
		t.Error("the duplicates offer merging")
	}
	before := l.d1.dump()
	l.d1.seen = nil
	for name, ask := range map[string]func(who actor) reply{
		"preview":      func(who actor) reply { return l.post(mergePath+"/preview", mergeBody(), who) },
		"merge":        func(who actor) reply { return l.post(mergePath, mergeBody("fingerprint", "x"), who) },
		"undo preview": func(who actor) reply { return l.get(mergePath+"/undo", who) },
		"undo":         func(who actor) reply { return l.post(mergePath+"/undo", map[string]any{"fingerprint": "x"}, who) },
	} {
		wantRefusal(t, name+" by an owner", ask(l.owner()), 409, "isn't switched on yet")
		expectStatus(t, name+" by an officer", ask(l.officer()), 403)
	}
	if l.d1.dump() != before || len(l.d1.seen) != 0 || l.state() != "" {
		t.Fatalf("it went to Cloudflare: %q", l.d1.seen)
	}
	l.srv.cfg.DevMemberMerging = true
	if p := l.mustOK(l.get("/api/people/"+keptID, l.owner())); p.at("merging") != DevBuild {
		t.Errorf("with the setting the profile has merging %v, in a dev build: %v", p.at("merging"), DevBuild)
	}
}

func TestMergePreviewIsWhatHappens(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	owner := l.owner()
	l.visit("g-1", "vale@cs.example", extraID)
	l.visit("g-2", "rowan@home.example", keptID)
	l.mark(extraID, "theirs")
	before, rows := l.d1.dump(), l.scalar(`SELECT group_concat(id||member_id) FROM event_guests`)
	seen := l.look(owner)
	if l.d1.dump() != before || l.state() != "" || l.member(extraID) != 1 || l.scalar(`SELECT group_concat(id||member_id) FROM event_guests`) != rows {
		t.Fatal("looking changed something")
	}
	if strings.Contains(string(seen.Raw), "private") || seen.at("result", "demographics") != nil {
		t.Errorf("demographics are in %s", seen.Raw)
	}
	if seen.num("moves", "forms") != 2 || seen.num("moves", "events") != 1 || seen.num("moves", "eventsJoined") != 1 {
		t.Errorf("moves %v", seen.at("moves"))
	}
	if seen.str("alum", "extra", "note") != "theirs" || fmt.Sprint(seen.list("undoEndsWith")) != "[name join_date chosen alum_mark]" {
		t.Errorf("alum %v, undo ends with %v", seen.at("alum"), seen.at("undoEndsWith"))
	}
	if seen.Header.Get("Cache-Control") != "no-store" {
		t.Error("the preview can be cached")
	}
	if again := l.look(owner); again.str("fingerprint") != seen.str("fingerprint") {
		t.Error("the fingerprint changes by itself")
	}
	done := l.mustOK(l.confirm(seen, owner))
	if fmt.Sprint(done.at("member")) != fmt.Sprint(seen.at("result")) {
		t.Errorf("merged %v\nseen %v", done.at("member"), seen.at("result"))
	}
	if l.state() != store.MergeMerged || done.str("undoUntil") != isoMs(l.merges()[0].UndoUntil) {
		t.Fatalf("state %q, %s", l.state(), done.Raw)
	}

	merged := l.d1.dump()
	undo := l.mustOK(l.get(mergePath+"/undo", owner))
	if l.d1.dump() != merged || l.state() != store.MergeMerged || strings.Contains(string(undo.Raw), "private") {
		t.Fatalf("looking at the undo: %s", undo.Raw)
	}
	if fmt.Sprint(undo.at("kept")) != fmt.Sprint(seen.at("kept")) || fmt.Sprint(undo.at("extra")) != fmt.Sprint(seen.at("extra")) || undo.num("back", "forms") != 2 || undo.num("back", "events") != 1 {
		t.Errorf("undo %s\nseen %s", undo.Raw, seen.Raw)
	}
	wantRefusal(t, "an outdated undo", l.post(mergePath+"/undo", map[string]any{"fingerprint": seen.str("fingerprint")}, owner), 409, "Look at it again")
	back := l.mustOK(l.confirmUndo(undo, owner))
	if fmt.Sprint(back.at("member")) != fmt.Sprint(undo.at("kept")) || fmt.Sprint(back.at("extra")) != fmt.Sprint(undo.at("extra")) {
		t.Errorf("undone %s", back.Raw)
	}
	if l.d1.dump() != before || l.state() != "" {
		t.Fatalf("state %q, D1 has\n%s", l.state(), l.d1.dump())
	}
	expectStatus(t, "a second undo", l.confirmUndo(undo, owner), 404)
}

func TestMergeUndoSaysWhatStays(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	owner := l.owner()
	l.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('a1@mail.example','m-vale',1)`)
	l.mustOK(l.confirm(l.look(owner), owner))
	seen := l.mustOK(l.get(mergePath+"/undo", owner))
	if len(seen.list("stays")) != 0 {
		t.Errorf("stays %v", seen.at("stays"))
	}
	l.exec(`UPDATE member_emails SET confirmed_at=5 WHERE email='a1@mail.example'`)
	wantRefusal(t, "the list grew", l.confirmUndo(seen, owner), 409, "Look at it again")
	seen = l.mustOK(l.get(mergePath+"/undo", owner))
	if s := seen.list("stays"); len(s) != 1 || seen.str("stays", 0, "kind") != "confirmed" || seen.str("stays", 0, "name") != "a1@mail.example" || seen.at("stays", 0, "goes") != nil {
		t.Errorf("stays %v", s)
	}
	l.mustOK(l.confirmUndo(seen, owner))

	// One visit goes by another address since, the other can't be shown to be one member's.
	l = openMergeLab(t)
	owner = l.owner()
	l.visit("g-1", "vale@cs.example", extraID)
	l.exec(`INSERT INTO events(id,name,starts_at,status,created_at,updated_at) VALUES('ev-two','Second night','2026-10-02T18:00:00-07:00','published',1,1)`)
	l.exec(`INSERT INTO event_guests(id,event_id,email,luma_guest_id,member_id,match) VALUES('g-2','ev-two','rowan@home.example','gst-2',?,'email')`, keptID)
	l.mustOK(l.confirm(l.look(owner), owner))
	l.exec(`UPDATE event_guests SET email='rowan@home.example' WHERE id='g-1'`)
	l.exec(`UPDATE event_guests SET email='vale@cs.example' WHERE id='g-2'`)
	seen = l.mustOK(l.get(mergePath+"/undo", owner))
	got := []string{}
	for i := range seen.list("stays") {
		s := func(key string) any { return seen.at("stays", i, key) }
		got = append(got, fmt.Sprint(s("kind"), s("name"), s("event"), s("goes"), s("unclear")))
	}
	if want := []string{fmt.Sprint("guests", "rowan@home.example", "Test night", nil, false), fmt.Sprint("guests", "vale@cs.example", "Second night", "extra", true)}; !slices.Equal(got, want) {
		t.Errorf("stays %q, want %q", got, want)
	}
	l.mustOK(l.confirmUndo(seen, owner))
	if l.scalar(`SELECT member_id FROM event_guests WHERE id='g-2'`) != any(extraID) {
		t.Error("the unclear visit didn't go where the list said")
	}
}

// Anything that changed since the preview stops the merge before Cloudflare is written.
func TestMergeRefusesAnOutdatedPreview(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(l *mergeLab){
		"a new visit":  func(l *mergeLab) { l.visit("g-1", "vale@cs.example", extraID) },
		"an alum mark": func(l *mergeLab) { l.mark(extraID, "new") },
		"a form": func(l *mergeLab) {
			l.d1.exec(`INSERT INTO Membership_submissions VALUES('v3','m-vale','{}','2025-12-01')`)
			syncMembers(l.t, l.testEnv)
		},
		"demographics": func(l *mergeLab) {
			l.d1.exec(`UPDATE People SET demographics='edited' WHERE person_id='m-vale'`)
			syncMembers(l.t, l.testEnv)
		},
		"an officer account": func(l *mergeLab) {
			l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,personal_email) VALUES('u-vale','910000000000000009','Ro','officer',0,1,'vale@cs.example')`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := openMergeLab(t)
			seen := l.look(l.owner())
			change(l)
			before := l.d1.dump()
			l.d1.seen = nil
			r := l.confirm(seen, l.owner())
			wantRefusal(t, name, r, 409, "Look at it again")
			if l.d1.dump() != before || slices.ContainsFunc(l.d1.seen, isMergeWrite) || l.state() != "" {
				t.Fatal("something was written")
			}
		})
	}
	l := openMergeLab(t)
	seen := l.look(l.owner())
	wantRefusal(t, "other details", l.post(mergePath, mergeBody("take", []string{"major"}, "fingerprint", seen.str("fingerprint")), l.owner()), 409, "Look at it again")
}

func TestMergeAuthority(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	editor := grant(t, l.testEnv, auth.EditOfficers)
	seen := l.look(editor)
	if seen.at("needs") != nil || seen.at("invites") != nil || len(seen.list("accounts")) != 0 {
		t.Errorf("without accounts: %s", seen.Raw)
	}
	l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,personal_email) VALUES('u-vale','910000000000000009','Ro','officer',0,1,'vale@cs.example')`)
	seen = l.look(editor)
	if seen.str("needs") != string(auth.DeactivateAccounts) || seen.str("accounts", 0, "id") != "u-vale" {
		t.Errorf("with an account: %s", seen.Raw)
	}
	l.d1.seen = nil
	expectStatus(t, "an account's member", l.confirm(seen, editor), 403)
	l.exec(`UPDATE users SET is_owner=1, role='leadership' WHERE id='u-vale'`)
	if seen = l.look(editor); seen.str("needs") != "owner" {
		t.Errorf("with an owner: %s", seen.Raw)
	}
	expectStatus(t, "an owner's member", l.confirm(seen, editor), 403)
	if l.state() != "" {
		t.Fatal("it was merged")
	}
	l.mustOK(l.confirm(l.look(l.owner()), l.owner()))
	// Also when the account has no address of theirs any more.
	l.exec(`UPDATE users SET personal_email=NULL WHERE id='u-vale'`)
	undo := l.mustOK(l.get(mergePath+"/undo", editor))
	if undo.str("needs") != "owner" {
		t.Errorf("undo %s", undo.Raw)
	}
	l.d1.seen = nil
	expectStatus(t, "undoing an owner's", l.confirmUndo(undo, editor), 403)
	if l.state() != store.MergeMerged || len(l.d1.seen) != 0 {
		t.Fatalf("state %q, Cloudflare was asked %q", l.state(), l.d1.seen)
	}
}

// Only Admin may know that there is an alum mark, in what is shown and in what is refused.
func TestMergeKeepsAlumMarksToAdmin(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	editor := grant(t, l.testEnv, auth.EditOfficers)
	none := l.look(editor)
	l.mark(extraID, "a secret note")
	marked := l.look(editor)
	for _, r := range []reply{none, marked} {
		delete(r.Body, "fingerprint")
	}
	if fmt.Sprint(none.Body) != fmt.Sprint(marked.Body) {
		t.Errorf("a mark shows: %s", marked.Raw)
	}
	l.mustOK(l.confirm(l.look(editor), editor))
	l.exec(`UPDATE member_flags SET note='edited'`)
	for name, r := range map[string]reply{
		"looking": l.get(mergePath+"/undo", editor),
		"undoing": l.post(mergePath+"/undo", map[string]any{"fingerprint": "x"}, editor),
	} {
		wantRefusal(t, name, r, 409, "An admin can see why")
		if strings.Contains(strings.ToLower(string(r.Raw)), "alum") {
			t.Errorf("%s: %s", name, r.Raw)
		}
	}
	wantRefusal(t, "an admin", l.get(mergePath+"/undo", l.owner()), 409, "alum mark")
}

func TestMergeRequestsItRefuses(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	owner := l.owner()
	for name, body := range map[string]map[string]any{
		"itself":           mergeBody("extraId", keptID),
		"demographics":     mergeBody("take", []string{"demographics"}),
		"no other record":  {"take": []string{}},
		"no list":          {"extraId": extraID},
		"the wrong column": mergeBody("take", []string{"person_id"}),
	} {
		expectStatus(t, name, l.post(mergePath+"/preview", body, owner), 400)
	}
	expectStatus(t, "no fingerprint", l.post(mergePath, mergeBody(), owner), 400)
	expectStatus(t, "somebody unknown", l.post(mergePath+"/preview", mergeBody("extraId", "m-nobody"), owner), 404)
	expectStatus(t, "an unknown kept member", l.post("/api/members/m-nobody/merge/preview", mergeBody(), owner), 404)
	expectStatus(t, "nothing to undo", l.get(mergePath+"/undo", owner), 404)
	again := openMergeLab(t)
	seen := again.look(again.owner())
	again.mustOK(again.confirm(seen, again.owner()))
	wantRefusal(t, "a second time, after a lost answer", again.confirm(seen, again.owner()), 409, "already merged")
	l.d1.exec(`UPDATE People SET major='Art' WHERE person_id='m-vale'`)
	wantRefusal(t, "changed since the sync", l.post(mergePath+"/preview", mergeBody(), owner), 409, "since the last sync")
	if !l.svc().Lock() {
		t.Fatal("the lock is still taken")
	}
	expectStatus(t, "during a sync", l.post(mergePath+"/preview", mergeBody(), owner), 409)
	l.svc().Unlock()
}

// What the officer reads when Cloudflare says no, or nothing.
func TestMergeAnswersWhenCloudflareFails(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	before := l.d1.dump()
	for name, d1 := range map[string]struct {
		does        func(w http.ResponseWriter, body string)
		merge, undo string
		waits       bool
	}{
		"refused": {func(w http.ResponseWriter, _ string) { refuseD1(w) }, "in about ten minutes. If nothing changed, it closes this, and both members are free again", "in about ten minutes. If nothing changed, the records are still merged, and you can try the undo again", true},
		"nothing done": {func(w http.ResponseWriter, _ string) {
			_, _ = w.Write([]byte(`{"success":true,"result":[{"success":true}]}`))
		}, "Both records are as they were", "still merged", false},
	} {
		closed := func(undo bool, state, want string) {
			t.Helper()
			if d1.waits {
				l.unsettled(undo)
				l.settle()
			}
			if l.state() != state || l.d1.dump() != want {
				t.Fatalf("%s: not closed by itself: %q", name, l.state())
			}
		}
		seen := l.look(l.owner())
		l.once(d1.does)
		wantRefusal(t, name, l.confirm(seen, l.owner()), 502, d1.merge)
		closed(false, "", before)
		l.mustOK(l.confirm(l.look(l.owner()), l.owner()))
		after, undo := l.d1.dump(), l.mustOK(l.get(mergePath+"/undo", l.owner()))
		l.once(d1.does)
		wantRefusal(t, name+", undo", l.confirmUndo(undo, l.owner()), 502, d1.undo)
		closed(true, store.MergeMerged, after)
		l.mustOK(l.confirmUndo(l.mustOK(l.get(mergePath+"/undo", l.owner())), l.owner()))
	}

	l = openMergeLab(t)
	seen := l.look(l.owner())
	l.once(dropD1)
	r := l.confirm(seen, l.owner())
	l.heard()
	wantRefusal(t, "no answer", r, 502, "Both original records are saved")
	wantRefusal(t, "meanwhile", l.post(mergePath+"/preview", mergeBody(), l.owner()), 409, "try again in 20 minutes")
}

// A mark is the officer's own to lose: the preview says what it becomes, and whether an edit ends the undo.
func TestMergePreviewOfTwoMarks(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		kept, extra, want any
		ends              bool
	}{
		"no notes":        {nil, nil, nil, false},
		"the same note":   {"known", "known", "known", false},
		"only the kept's": {"known", nil, "known", false},
		"two notes":       {"first", "second", "first\n\nsecond", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := openMergeLab(t)
			owner := l.owner()
			for id, note := range map[string]any{keptID: c.kept, extraID: c.extra} {
				l.exec(`INSERT INTO member_flags(person_id,potential_alum_at,note) VALUES(?,1,?)`, id, note)
			}
			seen := l.look(owner)
			if seen.at("alum", "note") != c.want || slices.Contains(seen.list("undoEndsWith"), any("alum_mark")) != c.ends {
				t.Errorf("%v, ends with %v", seen.at("alum"), seen.at("undoEndsWith"))
			}
			l.mustOK(l.confirm(seen, owner))
			editor := grant(t, l.testEnv, auth.EditOfficers)
			if p := l.mustOK(l.get("/api/people/"+keptID, owner)); p.at("merge", "alumMark") != c.ends {
				t.Errorf("the profile has %v", p.at("merge"))
			}
			if p := l.mustOK(l.get("/api/people/"+keptID, editor)); p.at("merge", "alumMark") != false {
				t.Error("the profile tells about the mark without Admin")
			}
			if !c.ends {
				l.exec(`UPDATE member_flags SET note='edited'`)
			}
			undo := l.mustOK(l.get(mergePath+"/undo", owner))
			if undo.at("alum", "extra", "note") != c.extra || undo.at("alum", "kept") == nil {
				t.Errorf("after the undo %v", undo.at("alum"))
			}
			if theirs := l.mustOK(l.get(mergePath+"/undo", editor)); theirs.at("alum") != nil {
				t.Error("the marks are shown without Admin")
			}
			l.mustOK(l.confirmUndo(undo, owner))
		})
	}
	l := openMergeLab(t)
	l.mark(keptID, "only theirs")
	if seen := l.look(l.owner()); seen.str("alum", "note") != "only theirs" || slices.Contains(seen.list("undoEndsWith"), any("alum_mark")) {
		t.Errorf("%v, ends with %v", seen.at("alum"), seen.at("undoEndsWith"))
	}
}

// Clearing a mark that only the extra record had is the way back, and marking them anew isn't.
func TestMergedMarkOfTheExtraRecord(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	owner := l.owner()
	l.mark(extraID, "graduated early")
	l.mustOK(l.confirm(l.look(owner), owner))
	ends := func(want bool) {
		t.Helper()
		if p := l.mustOK(l.get("/api/people/"+keptID, owner)); p.at("merge", "alumMark") != want {
			t.Errorf("the profile has %v", p.at("merge"))
		}
	}
	ends(false)
	l.exec(`DELETE FROM member_flags`)
	l.mustOK(l.get(mergePath+"/undo", owner))
	ends(true)
	l.mark(keptID, "again")
	wantRefusal(t, "marked anew", l.get(mergePath+"/undo", owner), 409, "alum mark was changed since the merge")
}

// Which later edits end the undo depends on whether the kept member has a sign-up form of their own.
func TestMergeSaysWhatEndsTheUndo(t *testing.T) {
	t.Parallel()
	for _, own := range []bool{true, false} {
		l := openMergeLab(t)
		owner := l.owner()
		want := "[name join_date]"
		if !own {
			want = "[any_detail]"
			l.d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-rowan'`)
			syncMembers(t, l.testEnv)
		}
		body := mergeBody("take", []string{})
		seen := l.mustOK(l.post(mergePath+"/preview", body, owner))
		if got := fmt.Sprint(seen.list("undoEndsWith")); got != want {
			t.Errorf("own form %v: %s", own, got)
		}
		l.mustOK(l.post(mergePath, with(body, "fingerprint", seen.str("fingerprint")), owner))
		l.d1.exec(`UPDATE People SET major='Art' WHERE person_id='m-rowan'`)
		if r := l.get(mergePath+"/undo", owner); own {
			l.mustOK(r)
		} else {
			wantRefusal(t, "an edit without an own form", r, 409, "Right after the merge it had: major “Math”.")
		}
	}
}

func TestMergeSaysWhatBecomesOfAddresses(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	owner := l.owner()
	l.exec(`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES('a1@mail.example','m-vale',1),('a2@mail.example','m-rowan',1)`)
	// It is their UW email, so it was theirs before.
	l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement,personal_email) VALUES('m-third','vale@cs.example','Vera','Lane','2026-12-01',1,'Rowan@home.example')`)
	syncMembers(t, l.testEnv)
	seen := l.look(owner)
	if fmt.Sprint(seen.list("addresses")) != "[a1@mail.example rowan@uw.example]" || fmt.Sprint(seen.list("dropped")) != "[vale@cs.example]" {
		t.Errorf("confirmed %v, dropped %v", seen.at("addresses"), seen.at("dropped"))
	}
	if len(seen.list("shared")) != 1 || seen.str("shared", 0, "email") != "rowan@home.example" || seen.str("shared", 0, "member") != "Vera Lane" {
		t.Errorf("shared %v", seen.at("shared"))
	}
	l.mustOK(l.confirm(seen, owner))
	if got := l.scalar(`SELECT group_concat(email) FROM (SELECT email FROM member_emails WHERE person_id='m-rowan' ORDER BY email)`); got != any("a1@mail.example,a2@mail.example,rowan@uw.example") {
		t.Errorf("confirmed are %v", got)
	}
	if undo := l.mustOK(l.get(mergePath+"/undo", owner)); fmt.Sprint(undo.list("addresses")) != "[a1@mail.example]" {
		t.Errorf("goes back: %v", undo.at("addresses"))
	}
}

// The undo's preview is worked out from D1 and from what the undo itself does.
func TestMergeUndoPreviewIsWhatHappens(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	owner := l.owner()
	l.visit("g-1", "vale@cs.example", extraID)
	l.exec(`INSERT OR IGNORE INTO buildspace_launchpad_cohorts(id,name,starts_on,created_at,updated_at) VALUES('c-1','Test','2026-01-01',1,1)`)
	l.exec(`INSERT INTO buildspace_launchpad_projects(id,name,track,stage,updated_at,cohort_id) VALUES('p-1','Lamp','Software','Building',1,'c-1')`)
	l.exec(`INSERT INTO buildspace_launchpad_people(id,name,member_id,project_id,joined_on,cohort_id) VALUES('b-1','Rowan','m-vale','p-1','2026-01-01','c-1'),('b-2','Ro','m-vale','p-1','2026-01-01','c-1')`)
	l.exec(`INSERT INTO member_flags(person_id,potential_alum_at) VALUES('m-vale',1)`)
	l.mustOK(l.confirm(l.look(owner), owner))
	seen := l.mustOK(l.get(mergePath+"/undo", owner))
	if seen.num("back", "builders") != 2 || seen.num("back", "events") != 1 || seen.at("alum", "kept") != nil || seen.at("alum", "extra") == nil {
		t.Errorf("back %v, marks %v", seen.at("back"), seen.at("alum"))
	}
	// Since then: a builder is somebody else's, there is a new visit, and the membership site changed a detail.
	l.exec(`UPDATE buildspace_launchpad_people SET member_id=NULL WHERE id='b-2'`)
	l.exec(`INSERT INTO events(id,name,starts_at,status,created_at,updated_at) VALUES('ev-two','Second night','2026-10-02T18:00:00-07:00','published',1,1)`)
	l.exec(`INSERT INTO event_guests(id,event_id,email,member_id,match) VALUES('g-2','ev-two','vale@cs.example',?,'email')`, keptID)
	l.d1.exec(`UPDATE People SET grad_year='2031', has_been_cseed_officer=1 WHERE person_id='m-rowan'`)
	wantRefusal(t, "an outdated undo", l.confirmUndo(seen, owner), 409, "Look at it again")
	seen = l.mustOK(l.get(mergePath+"/undo", owner))
	if seen.num("back", "builders") != 1 || seen.num("back", "events") != 2 || len(seen.list("stays")) != 1 || seen.at("stays", 0, "goes") != nil {
		t.Errorf("back %v, stays %v", seen.at("back"), seen.at("stays"))
	}
	if seen.str("kept", "grad_year") != "2031" {
		t.Errorf("kept %v", seen.at("kept"))
	}
	done := l.mustOK(l.confirmUndo(seen, owner))
	if fmt.Sprint(done.at("member")) != fmt.Sprint(seen.at("kept")) || fmt.Sprint(done.at("extra")) != fmt.Sprint(seen.at("extra")) {
		t.Errorf("undone %s\nseen %s", done.Raw, seen.Raw)
	}
	for table, n := range map[string]int64{`event_guests WHERE member_id='m-vale'`: 2, `buildspace_launchpad_people WHERE member_id='m-vale'`: 1} {
		if got := l.count(table); got != n {
			t.Errorf("%s: %d", table, got)
		}
	}
}

// A guest with an address of both records was nobody, and may have a visit that stays a guest's.
func TestMergeCountsVisitsOfGuests(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	owner := l.owner()
	l.d1.exec(`UPDATE People SET personal_email='rowan@home.example' WHERE person_id='m-vale'`)
	syncMembers(t, l.testEnv)
	l.exec(`INSERT INTO attendees(id,email,first_seen_at,created_at) VALUES('a-1','rowan@home.example',1,1)`)
	for _, id := range []string{"one", "two", "own"} {
		l.exec(`INSERT INTO events(id,name,starts_at,status,created_at,updated_at) VALUES(?1,?1,'2026-10-02T18:00:00-07:00','published',1,1)`, "ev-"+id)
		l.exec(`INSERT INTO event_guests(id,event_id,email,attendee_id,match) VALUES(?,?,'rowan@home.example','a-1','none')`, "g-"+id, "ev-"+id)
	}
	l.exec(`UPDATE event_guests SET name='Somebody Else' WHERE id='g-own'`)
	l.exec(`INSERT INTO guests_apart(guest_row_id) VALUES('g-own')`)
	seen := l.look(owner)
	if seen.num("moves", "guests") != 2 {
		t.Errorf("moves %v", seen.at("moves"))
	}
	l.mustOK(l.confirm(seen, owner))
	if n := l.count(`event_guests WHERE member_id='m-rowan'`); n != 2 {
		t.Fatalf("%d visits moved", n)
	}
	undo := l.mustOK(l.get(mergePath+"/undo", owner))
	if undo.num("back", "guests") != 2 {
		t.Errorf("back %v", undo.at("back"))
	}
	l.mustOK(l.confirmUndo(undo, owner))
	if n := l.count(`event_guests WHERE attendee_id='a-1'`); n != 3 {
		t.Errorf("%d visits of guests", n)
	}
}

// What a page reads to offer merging, and to show one that isn't over.
func TestMergeOnTheProfile(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	editor, plain := grant(t, l.testEnv, auth.EditOfficers), l.officer()
	profile := func(id string, who actor) reply { l.t.Helper(); return l.mustOK(l.get("/api/people/"+id, who)) }
	if p := profile(keptID, editor); p.at("merging") != true || p.at("merge") != nil {
		t.Errorf("before: %v %v", p.at("merging"), p.at("merge"))
	}
	if l.mustOK(l.get("/api/people/duplicates", editor)).at("merging") != true || l.mustOK(l.get("/api/people/duplicates", plain)).at("merging") != false {
		t.Error("the duplicates offer merging to the wrong people")
	}
	seen := l.look(editor)
	l.once(dropD1)
	expectStatus(t, "no answer", l.confirm(seen, editor), 502)
	l.heard()
	for id, other := range map[string]string{keptID: extraID, extraID: keptID} {
		if p := profile(id, editor); p.str("merge", "state") != store.MergeMerging || p.str("merge", "otherId") != other || p.str("merge", "otherName") != "Rowan Vale" || p.at("merge", "stuck") != false {
			t.Errorf("%s: %v", id, p.at("merge"))
		}
		if p := profile(id, plain); p.at("merging") != false || p.at("merge") != nil {
			t.Errorf("a plain officer sees %v", p.at("merge"))
		}
	}
}

func TestMergeLogsWhatCantBeWrittenBack(t *testing.T) {
	t.Parallel()
	l := openMergeLab(t)
	l.d1.exec(`ALTER TABLE People ADD COLUMN initial TEXT AS (substr(first_name,1,1))`)
	var logs bytes.Buffer
	l.svc().Log = slog.New(slog.NewTextHandler(&logs, nil))
	wantRefusal(t, "a computed column", l.post(mergePath+"/preview", mergeBody(), l.owner()), 409, "The dashboard's log says what.")
	if !strings.Contains(logs.String(), "People.initial is a computed column") || strings.Contains(logs.String(), "Rowan") {
		t.Errorf("the log says %q", logs.String())
	}
}
