package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/accesssync/accessfake"
)

// found lists the tables, and the log, that have any of the words.
func (g *groupEnv) found(words ...string) []string {
	g.t.Helper()
	out := []string{}
	tables := strings.Split(g.scalar(`SELECT group_concat(name) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).(string), ",")
	for _, w := range words {
		for _, table := range tables {
			cols := g.scalar(`SELECT group_concat('coalesce("'||name||'",'''')','||'' ''||') FROM pragma_table_info(?)`, table).(string)
			if n := g.scalar(`SELECT count(*) FROM "`+table+`" WHERE instr(lower(`+cols+`),?)>0`, w).(int64); n > 0 {
				out = append(out, fmt.Sprintf("%s in %s (%d)", w, table, n))
				if table == "audit_log" {
					out = append(out, g.scalar(`SELECT group_concat(DISTINCT action) FROM audit_log WHERE instr(lower(`+cols+`),?)>0`, w).(string))
				}
			}
		}
		if strings.Contains(strings.ToLower(g.log.String()), w) {
			out = append(out, w+" in the log")
		}
	}
	return out
}

// Whoever never joins is gone when the group has ended: from every table, the audit log (which can't be
// cleaned) and the server's log, whatever happened to them on the way.
func TestInviteGroupLeavesNoNameOrEmailBehind(t *testing.T) {
	t.Parallel()
	g := newGroupSyncEnv(t)
	inviter := g.inviter()
	id := func(r reply, name string) string {
		t.Helper()
		for _, p := range r.list("group", "people") {
			if m := p.(map[string]any); m["name"] == name {
				return m["id"].(string)
			}
		}
		t.Fatalf("no %s in %s", name, r.Raw)
		return ""
	}
	quill := func(from, n int) []map[string]any {
		out := []map[string]any{}
		for i := from; i < from+n; i++ {
			out = append(out, person(fmt.Sprintf("Quill Person %d", i), fmt.Sprintf("quill%d@example.edu", i)))
		}
		return out
	}

	// Made by an approver, past the limit, with a skipped one.
	r := g.mustOK(g.post("/api/invite-groups", groupBody(append(quill(0, 12), quill(3, 1)...)), g.boss()))
	if r.str("access") != "approved" || len(r.list("skipped")) != 1 {
		t.Fatalf("setup: %s", r.Raw)
	}
	path, token := "/api/invite-groups/"+r.str("group", "id"), tokenOf(t, r.str("link"))
	g.pass()
	// More by someone who can't approve; then approved by hand, next to a single invite that leaves.
	for i := range 11 {
		g.mustOK(g.post("/api/invites", map[string]any{"name": "Single", "discordId": fmt.Sprintf("2000000000000002%02d", i), "subteamIds": []string{"team-events"}, "schoolEmail": fmt.Sprintf("single%d@example.edu", i)}, g.boss()))
	}
	more := g.mustOK(g.post(path+"/people", map[string]any{"people": quill(20, 11)}, inviter))
	if more.str("access") != "held" {
		t.Fatalf("setup: %s", more.Raw)
	}
	g.mustOK(g.do("DELETE", path+"/people/"+id(more, "Quill Person 11"), nil, g.boss()))
	g.pass()
	g.approve()
	if n := len(g.fake.Emails()); n != 2+11+11+11 {
		t.Fatalf("setup: %d emails in the Access group", n)
	}
	// One joins.
	wantRedirect(t, "joining", g.join(token, newDiscord1, "quill6@example.edu"), "/onboarding")
	g.exec(`UPDATE users SET name='Joined Person' WHERE school_email='quill6@example.edu'`)
	g.pass()
	// Every end of a session: refused, not possible, not needed any more, done.
	g.fake.Fail(accessfake.Failure{Op: "revoke", Status: 403})
	g.mustOK(g.do("DELETE", path+"/people/"+id(more, "Quill Person 0"), nil, g.boss()))
	g.pass()
	for range 5 {
		g.fake.Fail(accessfake.Failure{Op: "revoke", Status: 400})
	}
	g.mustOK(g.do("DELETE", path+"/people/"+id(more, "Quill Person 1"), nil, g.boss()))
	for range 6 {
		g.pass()
		g.clock = g.clock.Add(2 * time.Hour)
	}
	g.fake.Fail(accessfake.Failure{Op: "revoke", Status: 500})
	g.mustOK(g.do("DELETE", path+"/people/"+id(more, "Quill Person 2"), nil, g.ownerNow()))
	g.pass()
	g.mustOK(g.post(path+"/people", map[string]any{"people": quill(2, 1)}, g.ownerNow()))
	g.clock = g.clock.Add(time.Hour)
	g.pass()
	// A new name and email.
	g.mustOK(g.do("PATCH", path+"/people/"+id(more, "Quill Person 3"), map[string]any{"name": "Quillon Fixed", "email": "quillon@example.edu"}, g.ownerNow()))
	g.pass()
	// Taken out by hand and restored; taken out and put back by hand.
	g.fake.HandRemove("quill4@example.edu")
	g.fake.HandRemove("quill5@example.edu")
	g.pass()
	g.mustOK(g.post("/api/admin/access-sync/restore", map[string]any{"accessEmail": "quill4@example.edu"}, g.ownerNow()))
	g.fake.HandAdd(`{"email":{"email":"quill5@example.edu"}}`)
	g.pass()
	g.mustOK(g.do("PATCH", path, map[string]any{"expiresInDays": 14}, g.ownerNow()))
	// This one ends by hand, another by its time.
	g.mustOK(g.do("DELETE", path, nil, g.ownerNow()))
	g.pass()
	// After the hand edits their removal waits for a look, so this approval names people by ids too.
	fp := g.mustOK(g.get("/api/admin/access-sync", g.ownerNow())).str("held", "fingerprint")
	g.mustOK(g.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": fp}, g.ownerNow()))
	g.pass()
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action='access.approved' AND json_array_length(after_json,'$.groupRemoves')>0 AND json_array_length(after_json,'$.removes')=0`); n != int64(2) { // Person 11 left with the first one
		t.Errorf("%v approvals name who leaves, want 2", n)
	}
	second := g.mustOK(g.post("/api/invite-groups", groupBody(quill(40, 2), "expiresInDays", 1), g.ownerNow()))
	if second.str("group", "id") == "" {
		t.Fatalf("setup: %s", second.Raw)
	}
	g.pass()
	g.clock = g.clock.Add(25 * time.Hour)
	g.srv.EndInviteGroups(t.Context())
	for range 3 {
		if g.scalar(`SELECT held_plan IS NOT NULL FROM access_sync_state`) == int64(1) {
			t.Fatalf("setup: still held: %v", g.scalar(`SELECT held_reason FROM access_sync_state`))
		}
		g.pass()
		g.clock = g.clock.Add(time.Hour)
	}

	// The one who joined is an officer, named by the entry of their account.
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action='user.created' AND json_extract(after_json,'$.schoolEmail')='quill6@example.edu' AND json_extract(after_json,'$.name')='Quill Person 6'`); n != int64(1) {
		t.Errorf("the account's own entry: %v", n)
	}
	words := []string{"quillon"}
	for i := range 42 {
		if i != 6 && (i < 12 || i >= 20 && i < 31 || i >= 40) {
			words = append(words, fmt.Sprintf("quill%d@", i), fmt.Sprintf("quill person %d\"", i))
		}
	}
	if got := g.found(words...); len(got) != 0 {
		t.Errorf("left behind:\n%s", strings.Join(got, "\n"))
	}
	// And each of these was really written about the group's people, by ids.
	for _, a := range []string{"access.added", "access.removed", "access.revoked", "access.revoke_skipped", "access.revoke_failed", "access.revoke_cancelled", "access.drift", "access.readded_by_hand", "access.restore_requested"} {
		if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action=? AND entity_type='access_sync' AND json_extract(after_json,'$.groupId') IS NOT NULL AND json_extract(after_json,'$.personId')=entity_id AND length(entity_id)>10`, a); n == int64(0) {
			t.Errorf("no %s about a person of a group", a)
		}
	}
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action='access.approved' AND json_array_length(after_json,'$.groupAdds')>0`); n != int64(2) {
		t.Errorf("%v approvals name people of a group, want 2", n)
	}
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action='access.approved' AND json_array_length(after_json,'$.adds')=11 AND instr(after_json,'single3@example.edu')>0`); n != int64(1) {
		t.Errorf("%v approvals name the single invites, want 1", n)
	}
	for _, a := range []string{"created", "people_added", "person_updated", "person_removed", "expiry_changed", "joined", "turned_off", "expired"} {
		if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action=?`, "invite_group."+a); n == int64(0) {
			t.Errorf("no invite_group.%s", a)
		}
	}
}
