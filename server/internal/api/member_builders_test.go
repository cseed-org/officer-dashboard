package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// linkBuilder saves a Launchpad builder with this member record, as the builder form does.
func (e *testEnv) linkBuilder(id string, member any, who actor) {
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// lateUndo asks for an Undo that D1 gets only when the caller runs it.
func lateUndo(t *testing.T, e *testEnv, p *d1Proxy, owner actor) string {
	t.Helper()
	late := ""
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, "INSERT INTO People") {
			late = b
			panic(http.ErrAbortHandler)
		}
		return false
	})
	expectStatus(t, "late undo", e.post("/api/members/m-priya/restore", map[string]any{}, owner), 502)
	p.on(nil)
	return late
}

// syncBeforeUndo runs a sync, and the late Undo right after that sync read the member list.
func syncBeforeUndo(t *testing.T, e *testEnv, p *d1Proxy, undo string) {
	t.Helper()
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, "FROM People WHERE person_id=?") && undo != "" {
			p.d1.later(undo)
			undo = ""
		}
		return false
	})
	syncMembers(t, e)
	p.on(nil)
}

// A sync that finds them back in D1 finishes the Undo by itself.
func TestMemberSyncFinishingAnUndoLinksTheirBuilders(t *testing.T) {
	t.Parallel()
	copies := `SELECT count(*) FROM member_status`
	for _, undone := range []bool{false, true} {
		t.Run(fmt.Sprintf("undone before %v", undone), func(t *testing.T) {
			e := newEnv(t)
			d1 := withD1(t, e)
			p := proxyD1(t, e, d1)
			owner := e.owner()
			e.linkBuilder("b-kept", "m-priya", owner)
			late := p.dropDeletes(false)
			expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
			p.on(nil)
			if undone {
				e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
			}
			d1.later(*late)
			syncMembers(t, e)
			e.wantBuilder("gone", "b-kept", nil)
			undo := lateUndo(t, e, p, owner)
			e.clock = e.clock.Add(16 * time.Minute)
			syncBeforeUndo(t, e, p, undo)
			if d1.person("m-priya") != 1 || e.scalar(copies) != int64(1) {
				t.Fatal("the copy went before they were in the directory")
			}
			syncMembers(t, e)
			if e.scalar(copies) != int64(0) {
				t.Fatal("not settled")
			}
			e.wantBuilder("settled", "b-kept", "m-priya")
		})
	}
	t.Run("back before it can settle", func(t *testing.T) {
		e := newEnv(t)
		d1 := withD1(t, e)
		p := proxyD1(t, e, d1)
		owner := e.owner()
		e.linkBuilder("b-kept", "m-priya", owner)
		e.linkBuilder("b-cleared", "m-priya", owner)
		late := p.dropDeletes(false)
		expectStatus(t, "unanswered", e.post("/api/members/m-priya/remove", map[string]any{}, owner), 502)
		p.on(nil)
		e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
		d1.later(*late)
		syncMembers(t, e)
		e.wantBuilder("gone", "b-kept", nil)
		flag := `SELECT mismatch FROM member_status`
		syncBeforeUndo(t, e, p, lateUndo(t, e, p, owner))
		if got := e.scalar(flag); got != "gone" {
			t.Fatalf("flag %v before they were in the directory", got)
		}
		syncMembers(t, e)
		if got := e.scalar(flag); got != nil {
			t.Fatalf("flag %v once they are back", got)
		}
		e.wantBuilder("back", "b-kept", "m-priya")
		e.wantBuilder("back", "b-cleared", "m-priya")
		e.linkBuilder("b-cleared", nil, owner)
		e.clock = e.clock.Add(16 * time.Minute)
		syncMembers(t, e)
		if e.scalar(copies) != int64(0) {
			t.Fatal("not settled")
		}
		e.wantBuilder("settled", "b-kept", "m-priya")
		e.wantBuilder("settled", "b-cleared", nil)
	})
	t.Run("unlinked since", func(t *testing.T) {
		e, _, _, owner := undoneEarly(t)
		e.linkBuilder("b-cleared", "m-priya", owner)
		e.exec(`UPDATE member_status SET undo_json=json_set(undo_json,'$.builders',json('["b-cleared"]'))`)
		e.linkBuilder("b-cleared", nil, owner)
		e.clock = e.clock.Add(16 * time.Minute)
		syncMembers(t, e)
		if e.scalar(copies) != int64(0) {
			t.Fatal("not settled")
		}
		e.wantBuilder("settled", "b-cleared", nil)
	})
}

func TestMemberUndoLinksABuilderAddedDuringTheRemoval(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := proxyD1(t, e, withD1(t, e))
	owner := e.owner()
	e.linkBuilder("b-late", nil, owner)
	p.on(func(w http.ResponseWriter, b string, pass func()) bool {
		if strings.Contains(b, deletePeople) {
			e.exec(`UPDATE buildspace_launchpad_people SET member_id='m-priya' WHERE id='b-late'`)
		}
		return false
	})
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.wantBuilder("removed", "b-late", nil)
	e.mustOK(e.post("/api/members/m-priya/restore", map[string]any{}, owner))
	e.wantBuilder("undone", "b-late", "m-priya")
}

func TestMemberRemovalForgetsTheirBuilders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	withD1(t, e)
	owner := e.owner()
	e.linkBuilder("b-priya", "m-priya", owner)
	e.mustOK(e.post("/api/members/m-priya/remove", map[string]any{}, owner))
	e.clock = e.clock.Add(31 * 24 * time.Hour)
	e.srv.MemberUpkeep(context.Background())
	if got := fmt.Sprint(e.scalar(`SELECT undo_json FROM member_status`)); strings.Contains(got, "builders") {
		t.Errorf("kept after 30 days: %s", got)
	}
}
