package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// linkBuilder saves a Launchpad builder with this member record, as the builder form does.
func (e *testEnv) linkBuilder(id, member string, who actor) {
	e.t.Helper()
	e.mustOK(e.do("PUT", "/api/buildspace-launchpad/people/"+id, map[string]any{"name": "Builder", "projectId": "bs-moss", "joinedOn": "2026-10-01", "memberId": member}, who))
}

func (e *testEnv) wantBuilder(when, id string, member any) {
	e.t.Helper()
	if got := e.scalar(`SELECT member_id FROM buildspace_launchpad_people WHERE id=?`, id); got != member {
		e.t.Errorf("%s: %s is linked to %v, want %v", when, id, got, member)
	}
}

func TestMemberUndoLinksTheirBuildersAgain(t *testing.T) {
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	for _, id := range []string{"b-kept", "b-moved", "b-deleted"} {
		e.linkBuilder(id, "m-priya", owner)
	}
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.wantBuilder("removed", "b-kept", nil)
	e.linkBuilder("b-moved", "m-plain", owner)
	e.exec(`DELETE FROM buildspace_launchpad_people WHERE id='b-deleted'`)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	e.wantBuilder("undone", "b-kept", "m-priya")
	e.wantBuilder("undone", "b-moved", "m-plain")
	if n := e.scalar(`SELECT count(*) FROM audit_log WHERE entity_type='member' AND coalesce(after_json,'') LIKE '%b-kept%'`); n != int64(0) {
		t.Errorf("%v audit entries name the builder", n)
	}
}

func TestMemberUndoOfARemovalWithoutBuilders(t *testing.T) {
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	e.linkBuilder("b-kept", "m-priya", owner)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.exec(`UPDATE member_status SET undo_json=json_remove(undo_json,'$.builders')`)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	e.wantBuilder("undone", "b-kept", nil)
}

func TestMemberUndoKeepingNewerDetailsLinksTheirBuilders(t *testing.T) {
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	e.linkBuilder("b-kept", "m-priya", owner)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	d1.exec(priyaAgain)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{"registeredAgain": true}, owner))
	e.wantBuilder("undone", "b-kept", "m-priya")
}

// A sync can drop the member before the removal, or its Undo, is finished.
func TestMemberUnfinishedRemovalKeepsTheirBuilders(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprintf("removed again %v", again), func(t *testing.T) {
			e := newEnv(t)
			p := proxyD1(t, e, withD1(t, e))
			owner := e.owner()
			e.linkBuilder("b-kept", "m-priya", owner)
			p.loseDelete()
			expectStatus(t, "unheard", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
			p.on(nil)
			syncMembers(t, e)
			e.wantBuilder("synced", "b-kept", nil)
			if again {
				e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
			}
			e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
			e.wantBuilder("undone", "b-kept", "m-priya")
		})
	}
	t.Run("undone twice", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		p := proxyD1(t, e, d1)
		owner := e.owner()
		e.linkBuilder("b-kept", "m-priya", owner)
		late := p.dropDeletes(false)
		expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
		p.on(nil)
		e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
		d1.later(*late)
		syncMembers(t, e)
		e.wantBuilder("gone again", "b-kept", nil)
		e.clock = e.clock.Add(16 * time.Minute)
		e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
		e.wantBuilder("undone", "b-kept", "m-priya")
	})
}

func TestMemberRemovalForgetsTheirBuilders(t *testing.T) {
	e := newEnv(t)
	d1 := withD1(t, e)
	owner := e.owner()
	e.linkBuilder("b-priya", "m-priya", owner)
	e.linkBuilder("b-plain", "m-plain", owner)
	for _, id := range []string{"m-priya", "m-plain"} {
		e.mustOK(e.post("/api/members/"+id+"/remove", map[string]any{}, owner))
	}
	e.mustOK(e.deleteMember("m-plain", map[string]any{"confirmName": "Plain O'Member"}, owner))
	e.wantBuilder("deleted", "b-plain", nil)
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	owner = e.owner()
	e.srv.MemberUpkeep(context.Background())
	if got := fmt.Sprint(e.scalar(`SELECT group_concat(undo_json) FROM member_status`)); strings.Contains(got, "b-p") || strings.Contains(got, "builders") {
		t.Errorf("kept after 30 days: %s", got)
	}
	// Back later, they are linked by hand: the removal of that time has nothing to give back.
	d1.exec(priyaAgain)
	syncMembers(t, e)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	e.wantBuilder("back after 30 days", "b-priya", nil)
}
