package store

import (
	"context"
	"strings"
	"testing"
)

// Migration 0064 replaces the trigger that keeps the audit log append-only. The entries that are
// there already stay as they were, and only the two new actions may be blanked that couldn't be.
func TestDuplicateDismissalsMigrationKeepsTheAuditLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, must := upgradeFrom(t, "0064")
	must(`INSERT INTO audit_log(id,action,entity_type,entity_id,before_json,after_json,created_at) VALUES
		('old-edit','member.updated','member','m-kept','{"a":1}','{"a":2}',1),
		('old-visit','attendance.moved','event','e1',NULL,'{"memberId":"m-gone"}',2),
		('old-gone','member.updated','member','m-gone','{"b":1}',NULL,3)`)
	log := func() string {
		t.Helper()
		var all string
		if err := db.QueryRow(`SELECT group_concat(id||coalesce(before_json,'-')||coalesce(after_json,'-')||created_at, ' ') FROM (SELECT * FROM audit_log ORDER BY created_at)`).Scan(&all); err != nil {
			t.Fatal(err)
		}
		return all
	}
	before := log()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if after := log(); after != before {
		t.Fatalf("the log was %s, now %s", before, after)
	}

	must(`INSERT INTO audit_log(id,action,entity_type,entity_id,after_json,created_at) VALUES
		('said','member.duplicate_dismissed','member','m-kept','{"otherId":"m-gone"}',4),
		('undone','member.duplicate_dismissal_undone','member','m-kept','{"otherId":"m-gone"}',5),
		('unnamed','member.duplicate_dismissed','member','m-kept','{"otherId":"m-else"}',6)`)
	blank := func(id string, allowed bool) {
		t.Helper()
		_, err := db.Exec(`UPDATE audit_log SET before_json=NULL, after_json=NULL WHERE id=?`, id)
		if allowed != (err == nil) || err != nil && !strings.Contains(err.Error(), "append-only") {
			t.Errorf("blanking %s: %v, want allowed %v", id, err, allowed)
		}
	}
	all := []string{"old-edit", "old-visit", "old-gone", "said", "undone", "unnamed"}
	for _, id := range all {
		blank(id, false)
	}
	must(`INSERT INTO audit_log(id,action,entity_type,entity_id,after_json,created_at) VALUES('deleted','member.deleted','member','m-gone','{"alsoBlanked":["old-edit","old-visit","said","undone"]}',7)`)
	for id, allowed := range map[string]bool{"old-edit": false, "old-visit": true, "old-gone": true, "said": true, "undone": true, "unnamed": false, "deleted": false} {
		blank(id, allowed)
	}
	for _, change := range []string{`UPDATE audit_log SET entity_id='x' WHERE id='said'`, `UPDATE audit_log SET after_json='{}' WHERE id='unnamed'`, `DELETE FROM audit_log WHERE id='said'`} {
		if _, err := db.Exec(change); err == nil {
			t.Errorf("%s was allowed", change)
		}
	}
}
