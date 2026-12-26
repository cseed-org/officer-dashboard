package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/store"
)

// The rest of a merged member's life, one test per row of the lifecycle: the 30 days end, they are
// removed or deleted, and one of the two IDs is somebody else's by then.

// lateLab is mergedLab, also with an entry in the log that has the extra member's old details, an
// officer account with their address, and a visit under one of the kept member's.
func lateLab(t *testing.T) *mergeLab {
	t.Helper()
	l := newMergeLab(t, mergeKinds[0])
	l.visit("g-1", "vale@cs.example", extraID)
	l.exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,before_json,created_at) VALUES('x-old','member.updated','member','m-vale','{"first_name":"Rowan","last_name":"Oldname","uw_email":"oldvale@uw.example"}',1),
	 ('x-kept','member.updated','member','m-rowan','{"first_name":"Rowan","last_name":"Vale","major":"Secret"}',1)`)
	l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,email,personal_email) VALUES('u-vale','d-vale','Rowan Vale','officer',0,1,'desk@desk.example','vale@cs.example')`)
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	return l
}

// later goes on by some days, with the upkeep.
func (l *mergeLab) later(days int) {
	l.t.Helper()
	l.clock = l.clock.Add(time.Duration(days)*24*time.Hour + time.Minute)
	l.srv.MemberUpkeep(l.t.Context())
	l.heard()
}

func (l *mergeLab) count(from string) int64 {
	l.t.Helper()
	return l.scalar(`SELECT count(*) FROM ` + from).(int64)
}

func (l *mergeLab) refusedWith(r reply, words string) {
	l.t.Helper()
	if r.Status != 409 || !strings.Contains(string(r.Raw), words) {
		l.t.Fatalf("%d %s, want a refusal with %q", r.Status, r.Raw, words)
	}
}

var rowanVale = map[string]any{"confirmName": "Rowan Vale"}

// nothingLeft checks that a deleted member who was merged left nothing private.
func (l *mergeLab) nothingLeft() {
	l.t.Helper()
	if n := l.count(`member_merges`) + l.count(`merged_members`) + l.count(`member_status`); n != 0 {
		l.t.Errorf("%d private rows are left", n)
	}
	for _, id := range []string{keptID, extraID} {
		if l.d1.person(id) != 0 || l.member(id) != 0 {
			l.t.Errorf("%s is still there", id)
		}
		if n := l.scalar(`SELECT count(*) FROM audit_log WHERE action='member.deleted' AND entity_id=?`, id); n != int64(1) {
			l.t.Errorf("%v entries say that %s was deleted", n, id)
		}
	}
	log := fmt.Sprint(l.scalar(`SELECT group_concat(coalesce(before_json,'')||coalesce(after_json,'')) FROM audit_log WHERE entity_type IN ('member','attendee')`))
	for _, leak := range []string{"Vale", "Oldname", "Secret", "example"} {
		if strings.Contains(log, leak) {
			l.t.Errorf("the log still has %q", leak)
		}
	}
	if n := l.count(`audit_log WHERE action LIKE 'member.merge%' AND after_json IS NOT NULL`); n != 0 {
		l.t.Errorf("%d entries still say who was merged", n)
	}
	if got := fmt.Sprint(l.scalar(`SELECT email||coalesce(name,'')||coalesce(member_id,'') FROM event_guests WHERE id='g-1'`)); !strings.HasSuffix(got, "@removed.invalid") {
		l.t.Errorf("the visit: %s", got)
	}
	if l.scalar(`SELECT active FROM users WHERE id='u-vale'`) != int64(0) {
		l.t.Error("the officer account is still on")
	}
}

func TestMergedThenDeleted(t *testing.T) {
	t.Parallel()
	for name, wait := range map[string]func(l *mergeLab){
		"while it can be undone": func(*mergeLab) {},
		"after 30 days":          func(l *mergeLab) { l.later(30) },
		"removed after that": func(l *mergeLab) {
			l.later(30)
			l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()))
		},
		"and after its 30 days": func(l *mergeLab) {
			l.later(30)
			l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()))
			l.later(30)
			if got := fmt.Sprint(l.scalar(`SELECT trace_json||(SELECT group_concat(snapshot_json||undo_json) FROM member_status) FROM merged_members`)); strings.Contains(got, "Vale") || strings.Contains(got, "example") {
				l.t.Fatalf("the private copy is still here: %s", got)
			}
			rowanVale := map[string]any{"confirmName": keptID}
			l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := lateLab(t)
			wait(l)
			if l.count(`merged_members`) > 0 {
				l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
			}
			l.nothingLeft()
			syncMembers(t, l.testEnv)
			if l.member(keptID)+l.member(extraID) != 0 {
				t.Error("a sync brought one back")
			}
		})
	}
}

// Remove waits until the merge can't be undone; Undo of that Remove brings back one member.
func TestMergedThenRemovedAndRestored(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	owner := l.owner()
	before := l.d1.dump()
	l.refusedWith(l.post("/api/members/"+keptID+"/remove", map[string]any{}, owner), "Undo the merge first")
	if l.d1.dump() != before || l.member(keptID) != 1 {
		t.Fatal("something changed")
	}
	l.later(30)
	if l.state() != "" || l.count(`merged_members`) != 1 {
		t.Fatalf("after 30 days: state %q, %d old IDs", l.state(), l.count(`merged_members`))
	}
	owner = l.owner()
	l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, owner))
	if l.scalar(`SELECT active FROM users WHERE id='u-vale'`) != int64(0) {
		t.Error("the account with an address of the merged record is still on")
	}
	expectStatus(t, "the old profile of somebody removed", l.get("/api/people/"+extraID, owner), 404)
	l.mustOK(l.post("/api/members/"+keptID+"/restore", map[string]any{}, owner))
	if l.d1.dump() != before || l.member(keptID) != 1 || l.member(extraID) != 0 {
		t.Fatalf("restored: %d extra\n%s", l.member(extraID), l.d1.dump())
	}
	if got := l.mustOK(l.get("/api/people/"+extraID, owner)).str("id"); got != keptID {
		t.Errorf("the old profile leads to %q", got)
	}
}

// After an undo both are members of their own: deleting one takes the merge out of the log, and
// leaves the other's history.
func TestMergeUndoneThenDeleted(t *testing.T) {
	t.Parallel()
	for id, other := range map[string]string{keptID: "x-old", extraID: "x-kept"} {
		l := lateLab(t)
		if err := l.undo(); err != nil {
			t.Fatal(err)
		}
		l.mustOK(l.deleteMember(id, rowanVale, l.owner()))
		if n := l.count(`audit_log WHERE action LIKE 'member.merge%' AND after_json IS NOT NULL`); n != 0 {
			t.Errorf("%s deleted: %d entries still say who was merged", id, n)
		}
		if l.scalar(`SELECT before_json IS NULL FROM audit_log WHERE id=?`, other) != int64(0) {
			t.Errorf("%s deleted: the other's history is gone", id)
		}
		if l.member(keptID)+l.member(extraID) != 1 {
			t.Errorf("%s deleted: %d and %d", id, l.member(keptID), l.member(extraID))
		}
	}
}

// Someone registers under the merged record's ID.
func TestMergedIDRegisteredAgain(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	again := func(id, uw string) {
		l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('` + id + `','` + uw + `','Wren','Else','2026-12-01',1)`)
	}
	again(extraID, "wren@uw.example")
	// Before a sync and after it; nothing says to undo or to delete somebody.
	for range 2 {
		l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), "on you can remove them instead")
		l.refusedWith(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()), "It can't be undone while")
		syncMembers(t, l.testEnv)
	}
	wren := map[string]any{"confirmName": "Wren Else"}
	l.refusedWith(l.deleteMember(extraID, wren, l.owner()), "had this ID before")
	l.refusedWith(l.post("/api/members/"+extraID+"/remove", map[string]any{}, l.owner()), "had this ID before")
	l.later(30)
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), ". You can remove them instead")
	// The new one can go, with what is theirs and nothing else.
	l.exec(`INSERT INTO audit_log(id,action,entity_type,entity_id,before_json,created_at) VALUES('x-new','member.updated','member','m-vale','{"last_name":"Else"}',?)`, l.clock.UnixMilli())
	if got := string(l.mustOK(l.get("/api/members/"+extraID+"/delete-preview", l.owner())).Raw); strings.Contains(got, "vale") {
		t.Errorf("their list has something of the old one: %s", got)
	}
	l.mustOK(l.deleteMember(extraID, wren, l.owner()))
	if l.scalar(`SELECT before_json IS NULL FROM audit_log WHERE id='x-new'`) != int64(1) || l.scalar(`SELECT before_json IS NULL FROM audit_log WHERE id='x-old'`) != int64(0) {
		t.Error("the log lost something else than theirs")
	}
	if n := l.count(`audit_log WHERE action='member.merged' AND after_json IS NOT NULL`); n != 1 {
		t.Error("the merge is gone from the kept member's log")
	}
	if l.scalar(`SELECT member_id FROM event_guests WHERE id='g-1'`) != any(keptID) {
		t.Error("a visit of the kept member is gone")
	}
	l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
	if n := l.count(`merged_members`) + l.count(`audit_log WHERE id='x-old' AND before_json IS NOT NULL`); n != 0 {
		t.Errorf("%d things of the merged record are left", n)
	}
}

// Someone else is registered under the kept member's own ID by now.
func TestMergeKeptIDRegisteredAgain(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	l.d1.exec(`UPDATE People SET join_date='2026-12-05' WHERE person_id='m-rowan'`)
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), "Run a sync")
	syncMembers(t, l.testEnv)
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), "join date changed after a merge, or another")
	l.exec(`DELETE FROM member_emails`) // so only the old record knows the address of u-vale
	l.later(30)
	if got := l.scalar(`SELECT trace_json FROM merged_members`); got != any("{}") {
		t.Errorf("names and addresses that nobody needs: %v", got)
	}
	list := l.mustOK(l.get("/api/members/"+keptID+"/delete-preview", l.owner()))
	if list.str("merged", 0, "id") != extraID || list.at("merged", 0, "name") != nil {
		t.Errorf("the list doesn't name the other ID: %s", list.Raw)
	}
	l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
	if n := l.count(`audit_log WHERE action='member.deleted'`); n != 2 {
		t.Errorf("%d IDs were deleted", n)
	}
	if n := l.count(`merged_members`) + l.count(`audit_log WHERE id='x-old' AND before_json IS NOT NULL`); n != 0 {
		t.Errorf("%d things of the merged record are left", n)
	}
	if l.scalar(`SELECT active FROM users WHERE id='u-vale'`) != int64(1) {
		t.Error("an account was found by an address of the old record")
	}
}

// D1 refused a removal and could still run it, which would take the merged record: no merge until
// that is settled.
func TestMergeWaitsForARefusedRemoval(t *testing.T) {
	t.Parallel()
	for _, id := range []string{keptID, extraID} {
		l := newMergeLab(t, mergeKinds[0])
		l.p.on(func(w http.ResponseWriter, body string, _ func()) bool {
			if strings.Contains(body, deletePeople) {
				refuseD1(w)
				return true
			}
			return false
		})
		expectStatus(t, "refused", l.post("/api/members/"+id+"/remove", map[string]any{}, l.owner()), 502)
		l.p.on(nil)
		var refused *cfsync.MergeRefused
		if err := l.merge(); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "isn't settled yet") {
			t.Fatalf("%s: %v", id, err)
		}
		l.clock = l.clock.Add(16 * time.Minute)
		l.srv.MemberUpkeep(t.Context())
		if err := l.merge(); err != nil {
			t.Fatalf("%s, settled: %v", id, err)
		}
	}
}

// D1 never confirmed the kept member's removal, and they registered again since: a sync can't help.
func TestMergeKeptRemovalUnheard(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	l.later(30)
	l.p.loseDelete()
	expectStatus(t, "unheard", l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()), 502)
	l.p.on(nil)
	l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-rowan','rowan.new@uw.example','Rowan','Vale','2027-01-05',1)`)
	both := map[string]any{"confirmName": "Rowan Vale", "registeredAgain": true}
	for range 2 {
		l.refusedWith(l.post("/api/members/"+keptID+"/remove", both, l.owner()), "Undo the removal first")
		l.refusedWith(l.deleteMember(keptID, both, l.owner()), "Undo the removal first")
		syncMembers(t, l.testEnv)
	}
	l.mustOK(l.post("/api/members/"+keptID+"/restore", map[string]any{"registeredAgain": true}, l.owner()))
	if got := l.d1.rows(`SELECT join_date FROM People WHERE person_id='m-rowan'`); fmt.Sprint(got) != "[[2027-01-05]]" {
		t.Fatalf("the newer registration is gone: %v", got)
	}
	l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()))
	l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
}

// Whoever had the merged record's ID was removed, and their 30 days are over: deleting what is left
// of them is what clears the way.
func TestMergedIDOfAnExpiredRemoval(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	l.later(30)
	l.d1.exec(`INSERT INTO People(person_id,uw_email,first_name,last_name,join_date,agreed_to_membership_agreement) VALUES('m-vale','wren@uw.example','Wren','Else','2026-12-01',1)`)
	syncMembers(t, l.testEnv)
	l.mustOK(l.post("/api/members/"+extraID+"/remove", map[string]any{}, l.owner()))
	l.later(30)
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), "or was and is only removed")
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), "once nothing is kept about them")
	l.mustOK(l.deleteMember(extraID, map[string]any{"confirmName": extraID}, l.owner()))
	l.mustOK(l.deleteMember(keptID, rowanVale, l.owner()))
}

// The kept member left the membership database: nobody can press Delete for them.
func TestMergeForgetsWhoLeft(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	l.later(30)
	if got := fmt.Sprint(l.scalar(`SELECT trace_json FROM merged_members`)); !strings.Contains(got, "vale@cs.example") {
		t.Fatalf("a member still has %s", got)
	}
	l.d1.exec(`DELETE FROM Membership_submissions WHERE person_id='m-rowan'`)
	l.d1.exec(`DELETE FROM Alt_contacts`)
	l.d1.exec(`DELETE FROM People WHERE person_id='m-rowan'`)
	syncMembers(t, l.testEnv)
	l.srv.MemberUpkeep(t.Context())
	if got := l.scalar(`SELECT trace_json FROM merged_members`); got != any("{}") {
		t.Errorf("still kept: %v", got)
	}
}

// What the dialogs say about accounts and records is what Remove and Delete do.
func TestMergedMemberInTheDialogs(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	detail := l.mustOK(l.get("/api/members/"+keptID, l.owner()))
	if len(detail.list("accounts")) != 1 {
		t.Errorf("accounts: %s", detail.Raw)
	}
	list := l.mustOK(l.get("/api/members/"+keptID+"/delete-preview", l.owner()))
	if len(list.list("merged")) != 1 || list.str("merged", 0, "id") != extraID || list.str("merged", 0, "name") != "Rowan Vale" {
		t.Errorf("the list: %s", list.Raw)
	}
	// Another list from before the merge isn't approval for both.
	e := newMergeLab(t, mergeKinds[0])
	seen := e.preview(keptID).str("fingerprint")
	if err := e.merge(); err != nil {
		t.Fatal(err)
	}
	e.refusedWith(e.approve(keptID, rowanVale, seen, e.owner()), "Check the new list")
}

// An address that was taken off the member since the merge finds nobody's account.
func TestMergedAddressTakenOff(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,email,personal_email) VALUES('u-other','d-other','Someone Else','officer',0,1,'other@desk.example','rowan@home.example')`)
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	l.mustOK(l.do("PATCH", "/api/members/"+keptID, map[string]any{"personal_email": nil, "auditNote": "not theirs"}, l.owner()))
	l.later(30)
	l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()))
	if l.scalar(`SELECT active FROM users WHERE id='u-other'`) != int64(1) {
		t.Error("somebody else's account was turned off")
	}
}

// The merged record's ID was given to somebody else, whose record was merged into a third member.
func TestMergedIDOfTwoPeople(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	l.exec(`INSERT INTO merged_members SELECT 'm-vale','2026-12-01',person_id,join_date,'op-x',9999999999999,'{}' FROM members_mirror WHERE person_id='m-plain'`)
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), "merged into somebody else")
	l.later(30)
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), ". You can remove them instead")
	if l.scalar(`SELECT before_json IS NULL FROM audit_log WHERE id='x-old'`) != int64(0) {
		t.Error("the log lost something")
	}
	l.mustOK(l.post("/api/members/"+keptID+"/remove", map[string]any{}, l.owner()))
	l.refusedWith(l.deleteMember(keptID, rowanVale, l.owner()), "when the 30 days of this removal are over")
	l.later(30)
	// Now nothing private is kept of the first one, and the third member can go with that ID.
	name := map[string]any{"confirmName": l.scalar(`SELECT first_name||' '||last_name FROM members_mirror WHERE person_id='m-plain'`)}
	l.mustOK(l.deleteMember("m-plain", name, l.owner()))
	l.mustOK(l.deleteMember(keptID, map[string]any{"confirmName": keptID}, l.owner()))
	if n := l.count(`merged_members`); n != 0 {
		t.Errorf("%d old IDs are left", n)
	}
}

// A third member whom a saved copy points at can't be removed or deleted while that copy may be needed.
func TestMergeNeedsAThirdMember(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.d1.exec(`UPDATE People SET duplicate_person='m-plain' WHERE person_id='m-vale'`)
	syncMembers(t, l.testEnv)
	if err := l.merge(); err != nil {
		t.Fatal(err)
	}
	name := map[string]any{"confirmName": l.scalar(`SELECT first_name||' '||last_name FROM members_mirror WHERE person_id='m-plain'`)}
	l.refusedWith(l.deleteMember("m-plain", name, l.owner()), "Undo that merge first")
	l.refusedWith(l.post("/api/members/m-plain/remove", map[string]any{}, l.owner()), "Undo that merge first")
	l.exec(`UPDATE member_merges SET state='merging'`)
	l.refusedWith(l.post("/api/members/m-plain/remove", map[string]any{}, l.owner()), "isn't finished")
	l.exec(`UPDATE member_merges SET state='merged'`)
	l.later(30)
	l.mustOK(l.deleteMember("m-plain", name, l.owner()))
}

// The end of the 30 days never takes a merge or undo that nobody knows the outcome of.
func TestMergeUnsettledNeverExpires(t *testing.T) {
	t.Parallel()
	l := lateLab(t)
	l.once(func(w http.ResponseWriter, _ string) { dropD1(w, "") })
	if err := l.undo(); err == nil {
		t.Fatal("it said it worked")
	}
	l.on(func(w http.ResponseWriter, _ string, _ func()) bool { refuseD1(w); return true })
	l.later(31)
	if m := l.merges(); len(m) != 1 || m[0].State != store.MergeUndoing || m[0].Moved == nil {
		t.Fatalf("%d merges are left", len(m))
	}
	l.p.on(nil)
	l.settle()
	l.settle()
	if l.state() != "" || l.count(`merged_members`) != 1 {
		t.Fatalf("settled, and still %q", l.state())
	}
}

// Many unsettled merges take turns, and one look ends in time for the sync.
func TestMergeSettlingTakesTurns(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.lostAnswer(func() {})
	l.on(func(w http.ResponseWriter, _ string, _ func()) bool { refuseD1(w); return true })
	l.exec(`UPDATE member_merges SET state='merging'`)
	for i := range 3 {
		l.exec(`INSERT INTO member_merges SELECT 'copy-`+fmt.Sprint(i)+`',kept_id,extra_id,state,started_at+?,started_by,undo_until,plan_json,local_json,undo_json,1,0,0,NULL,NULL FROM member_merges WHERE id NOT LIKE 'copy-%'`, i+1)
	}
	l.exec(`DELETE FROM member_merges WHERE id NOT LIKE 'copy-%'`)
	l.on(func(w http.ResponseWriter, _ string, _ func()) bool {
		l.clock = l.clock.Add(time.Minute)
		refuseD1(w)
		return true
	})
	tries := func() string {
		return fmt.Sprint(l.scalar(`SELECT group_concat(tries,' ') FROM (SELECT tries FROM member_merges ORDER BY id)`))
	}
	for _, want := range []string{"1 1 0", "2 1 1", "2 2 2"} {
		if err := l.svc().SettleMerges(t.Context()); err == nil {
			t.Fatal("nothing was said")
		}
		l.heard()
		if got := tries(); got != want {
			t.Fatalf("looks %s, want %s", got, want)
		}
	}
}

// "Sync now" has less time: a look takes a third of what is left, and one that wasn't made counts
// for nothing.
func TestMergeSettlingFitsAShortSync(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.lostAnswer(func() {})
	for i := range 2 {
		l.exec(`INSERT INTO member_merges SELECT 'copy-`+fmt.Sprint(i)+`',kept_id,extra_id,'merging',started_at+?,started_by,undo_until,plan_json,local_json,NULL,1,0,0,NULL,NULL FROM member_merges WHERE id NOT LIKE 'copy-%'`, i+1)
	}
	l.exec(`DELETE FROM member_merges WHERE id NOT LIKE 'copy-%'`)
	l.on(func(w http.ResponseWriter, _ string, _ func()) bool {
		time.Sleep(1500 * time.Millisecond)
		refuseD1(w)
		return true
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := l.svc().SettleMerges(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("%v, and the sync's own time: %v", err, ctx.Err())
	}
	l.heard()
	if got := l.scalar(`SELECT group_concat(tries,' ') FROM (SELECT tries FROM member_merges ORDER BY id)`); got != any("1 0") {
		t.Fatalf("looks %v", got)
	}
}

// While a merge is unsettled a sync leaves its two members alone, but not a form that is a third
// member's by now.
func TestMergeSyncGivesAHeldFormAway(t *testing.T) {
	t.Parallel()
	l := newMergeLab(t, mergeKinds[0])
	l.once(func(w http.ResponseWriter, _ string) { dropD1(w, "") })
	if err := l.merge(); err == nil {
		t.Fatal("it said it worked")
	}
	l.d1.exec(`UPDATE Membership_submissions SET person_id='m-plain' WHERE submission_id='v2'`)
	syncMembers(t, l.testEnv)
	if got := l.scalar(`SELECT person_id FROM members_submissions_mirror WHERE submission_id='v2'`); got != any("m-plain") {
		t.Errorf("the form is still %v's", got)
	}
	if n := l.scalar(`SELECT count(*) FROM members_submissions_mirror WHERE person_id=?`, extraID); n != int64(1) || l.member(extraID) != 1 {
		t.Errorf("%v forms, %d extra", n, l.member(extraID))
	}
}
