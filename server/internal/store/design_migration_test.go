package store

import (
	"context"
	"testing"
)

// Upgrading a populated board must preserve both kinds of dependent records.
func TestDesignStaffMoveMigration(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0014")
	must(`INSERT INTO users(id,discord_id,name,role) VALUES('u','123','Requester','officer')`)
	must(`INSERT INTO design_requests(id,title,type,brief,requester_id,created_at,updated_at) VALUES('r','Poster','poster','Brief','u',0,0)`)
	must(`INSERT INTO design_request_comments(id,request_id,author_id,body,created_at) VALUES('c','r','u','Keep me',0)`)
	must(`INSERT INTO design_request_files(id,request_id,kind,filename,mime_type,size_bytes,storage,storage_key,uploaded_by,created_at) VALUES('f','r','reference','logo.png','image/png',8,'local','logo','u',0)`)
	// An approved delivery made under the old rules must satisfy the new CHECK unchanged.
	must(`INSERT INTO users(id,discord_id,name,role) VALUES('d','456','Designer','officer')`)
	must(`INSERT INTO design_requests(id,title,type,brief,stage,requester_id,assignee_id,approved_by,approved_at,program,created_at,updated_at) VALUES('done','Final','merch','Brief','delivered','u','d','u',5,'Spring',1,6)`)
	snapshot := func() string {
		var s string
		if err := db.QueryRow(`SELECT group_concat(quote(id)||quote(title)||quote(stage)||quote(assignee_id)||quote(approved_by)||quote(approved_at)||quote(program)||quote(created_at)||quote(updated_at), '|') FROM (SELECT * FROM design_requests ORDER BY id)`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snapshot()
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(); after != before {
		t.Fatalf("rows changed:\n%s\n%s", before, after)
	}
	for _, index := range []string{"design_requests_stage_idx", "design_requests_event_idx"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name=? AND tbl_name='design_requests'`, index).Scan(&n); err != nil || n != 1 {
			t.Fatalf("index %s missing: %v", index, err)
		}
	}
	var schema string
	if err := db.QueryRow(`SELECT group_concat(sql, ';') FROM sqlite_master`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var again string
	if err := db.QueryRow(`SELECT group_concat(sql, ';') FROM sqlite_master`).Scan(&again); err != nil || again != schema || snapshot() != before {
		t.Fatalf("second migrate was not a no-op: %v", err)
	}
	for _, table := range []string{"design_request_comments", "design_request_files"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table + " WHERE request_id='r'").Scan(&n); err != nil || n != 1 {
			t.Fatalf("lost %s: %d %v", table, n, err)
		}
	}
	must(`UPDATE design_requests SET stage='in-progress' WHERE id='r'`)
	must(`UPDATE design_requests SET stage='delivered' WHERE id='r'`)
	must(`DELETE FROM design_requests`)
	for _, table := range []string{"design_request_comments", "design_request_files"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("cascade broken for %s: %d %v", table, n, err)
		}
	}
}
