package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// Re-review of #151 (head 0baf549), items N1 and N4.

// N1: the migration never turns a self-typed profile school email into a sign-in address.
// The school email is kept on the account, unconfirmed; people who had a sign-in address
// keep it exactly; inactive accounts get nothing either; a legacy sign-in address that fails
// the application's email rule is not copied into the school email.
func TestRereview151MigrationDoesNotEnrolSelfTypedEmails(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0046")
	ins := func(id, discord string, active int, access any) {
		t.Helper()
		must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,access_email,created_at,updated_at) VALUES(?,?,?,'officer',0,?,?,1,1)`, id, discord, "Name "+id, active, access)
	}
	prof := func(id string, school any) {
		t.Helper()
		must(`INSERT INTO officer_profiles(user_id,phone,birthday,school_email) VALUES(?,'+12065550100','01-15',?)`, id, school)
	}
	ins("u-typed", "100000000000000001", 1, nil)
	prof("u-typed", "victim@gmail.com")
	ins("u-off", "100000000000000002", 0, nil)
	prof("u-off", "off@school.edu")
	ins("u-kept", "100000000000000003", 1, "kept@school.edu")
	prof("u-kept", "kept@school.edu")
	// Stored before the rule was checked by the schema's looser CHECK only.
	ins("u-legacy", "100000000000000004", 1, "a@b")
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	got := column(t, db, `SELECT id||'|'||coalesce(school_email,'-')||'|'||coalesce(access_email,'-') FROM users ORDER BY rowid`)
	if want := "u-typed|victim@gmail.com|-,u-off|off@school.edu|-,u-kept|kept@school.edu|kept@school.edu,u-legacy|-|a@b"; got != want {
		t.Fatalf("users:\n got %s\nwant %s", got, want)
	}
	if got := column(t, db, `SELECT count(*) FROM audit_log WHERE action='access_email.conflict'`); got != "0" {
		t.Fatalf("conflicts: %s", got)
	}
	if got := column(t, db, `SELECT json_extract(after_json,'$.field')||'='||json_extract(after_json,'$.value') FROM audit_log WHERE action='access_email.migration_rejected' AND entity_id='u-legacy'`); got != "accessEmail=a@b" {
		t.Fatalf("legacy sign-in address not on record: %q", got)
	}
}

// N4: SQLite drops a table's triggers when the table is rebuilt, so a later migration that
// rebuilds users would silently stop recording owner addresses. ownerTriggersMissing finds
// that after all migrations, and the second half proves it notices a rebuild.
func ownerTriggersMissing(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var missing []string
	for _, name := range []string{"owner_access_emails_insert", "owner_access_emails_update"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE type='trigger' AND name=? AND tbl_name='users'`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			missing = append(missing, name)
		}
	}
	return missing
}

func TestRereview151OwnerTriggersSurviveEveryMigration(t *testing.T) {
	t.Parallel()
	d, err := Open(filepath.Join(t.TempDir(), "triggers.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if m := ownerTriggersMissing(t, d.W); len(m) > 0 {
		t.Fatalf("after all migrations, users lacks %v: a migration rebuilt users without recreating them (see 0046)", m)
	}
	// What a future rebuild of users would do.
	for _, stmt := range []string{`PRAGMA foreign_keys=OFF`, `PRAGMA legacy_alter_table=ON`, `CREATE TABLE users_copy AS SELECT * FROM users`, `DROP TABLE users`, `ALTER TABLE users_copy RENAME TO users`} {
		if _, err := d.W.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if m := ownerTriggersMissing(t, d.W); len(m) != 2 {
		t.Fatalf("the check missed a rebuild: %v", m)
	}
}
