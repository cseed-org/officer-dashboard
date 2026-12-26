package api

import (
	"fmt"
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
	if s := seen.list("stays"); len(s) != 1 || seen.str("stays", 0, "kind") != "confirmed" || seen.str("stays", 0, "name") != "a1@mail.example" || seen.str("stays", 0, "goes") != "kept" {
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
	if want := []string{fmt.Sprint("guests", "rowan@home.example", "Test night", "kept", false), fmt.Sprint("guests", "vale@cs.example", "Second night", "extra", true)}; !slices.Equal(got, want) {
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
	expectStatus(t, "undoing an owner's", l.confirmUndo(undo, editor), 403)
	if l.state() != store.MergeMerged {
		t.Fatalf("state %q", l.state())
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
	l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement,personal_email) VALUES('m-third','third@uw.example','Vera','Lane','2026-12-01',1,'Rowan@home.example')`)
	syncMembers(t, l.testEnv)
	seen := l.look(editor)
	if len(seen.list("shared")) != 1 || seen.str("shared", 0, "email") != "rowan@home.example" || seen.str("shared", 0, "member") != "Vera Lane" {
		t.Errorf("shared %v", seen.at("shared"))
	}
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
	owner := l.owner()
	refuse := func() { l.once(func(w http.ResponseWriter, _ string) { refuseD1(w) }) }
	seen := l.look(owner)
	refuse()
	wantRefusal(t, "refused", l.confirm(seen, owner), 502, "Both records are as they were")
	l.mustOK(l.confirm(l.look(owner), owner))
	undo := l.mustOK(l.get(mergePath+"/undo", owner))
	refuse()
	wantRefusal(t, "a refused undo", l.confirmUndo(undo, owner), 502, "still merged")

	l = openMergeLab(t)
	seen = l.look(l.owner())
	l.once(dropD1)
	r := l.confirm(seen, l.owner())
	l.heard()
	wantRefusal(t, "no answer", r, 502, "Both original records are saved")
	wantRefusal(t, "meanwhile", l.post(mergePath+"/preview", mergeBody(), l.owner()), 409, "try again in 20 minutes")
}
