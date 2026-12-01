package store

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 0045 moves the school and personal emails from officer_profiles to users, keeps every
// existing sign-in email, and derives a sign-in email from the school email for people who
// had none, skipping and listing the ones that would collide.
func TestSignInEmailMigration(t *testing.T) {
	db, must := upgradeFrom(t, "0045")
	must(`INSERT INTO subteams(id,name) VALUES('t1','Events')`)
	user := func(id, discord, access string) {
		t.Helper()
		var a any
		if access != "" {
			a = access
		}
		must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,access_email,created_at,updated_at) VALUES(?,?,?,'officer',0,1,?,1,1)`, id, discord, "Name "+id, a)
	}
	profile := func(id string, school, personal any) {
		t.Helper()
		must(`INSERT INTO officer_profiles(user_id,phone,birthday,school_email,personal_email) VALUES(?,'+12065550100','01-15',?,?)`, id, school, personal)
	}
	// Has a sign-in email and no profile: it becomes the school email.
	user("u-plain", "100000000000000001", "plain@school.edu")
	// Sign-in email equals the school email: nothing to do.
	user("u-same", "100000000000000002", "same@school.edu")
	profile("u-same", "Same@School.edu ", "same@home.example")
	// Sign-in email equals the personal email: the flag goes on.
	user("u-personal", "100000000000000003", "pat@home.example")
	profile("u-personal", "pat@school.edu", "pat@home.example")
	// Sign-in email is neither: it becomes the personal email with the flag on; the personal
	// email they had typed goes to the audit log.
	user("u-third", "100000000000000004", "third@work.example")
	profile("u-third", "third@school.edu", "third@home.example")
	// Sign-in email differs from the school email and there is no personal email.
	user("u-nopersonal", "100000000000000005", "np@work.example")
	profile("u-nopersonal", "np@school.edu", nil)
	// No sign-in email, a school email: derived.
	user("u-derive", "100000000000000006", "")
	profile("u-derive", "derive@school.edu", "not an address")
	// No sign-in email, and the school email is someone else's sign-in email: skipped.
	user("u-clash", "100000000000000007", "")
	profile("u-clash", "plain@school.edu", nil)
	// Two people with the same school email and no sign-in email: the earlier one gets it.
	user("u-twin1", "100000000000000008", "")
	profile("u-twin1", "twin@school.edu", nil)
	user("u-twin2", "100000000000000009", "")
	profile("u-twin2", "twin@school.edu", nil)
	// The school email is on an open invite: skipped.
	must(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,access_email,created_at) VALUES('i1','Invitee','100000000000000020','u-plain','link','h',9999999999999,'held@school.edu',1)`)
	user("u-invite", "100000000000000010", "")
	profile("u-invite", "held@school.edu", nil)
	// Nothing at all.
	user("u-none", "100000000000000011", "")

	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	got := column(t, db, `SELECT id||'|'||coalesce(school_email,'-')||'|'||coalesce(personal_email,'-')||'|'||access_use_personal||'|'||coalesce(access_email,'-') FROM users ORDER BY rowid`)
	want := strings.Join([]string{
		"u-plain|plain@school.edu|-|0|plain@school.edu",
		"u-same|same@school.edu|same@home.example|0|same@school.edu",
		"u-personal|pat@school.edu|pat@home.example|1|pat@home.example",
		"u-third|third@school.edu|third@work.example|1|third@work.example",
		"u-nopersonal|np@school.edu|np@work.example|1|np@work.example",
		"u-derive|derive@school.edu|-|0|derive@school.edu",
		"u-clash|plain@school.edu|-|0|-",
		"u-twin1|twin@school.edu|-|0|twin@school.edu",
		"u-twin2|twin@school.edu|-|0|-",
		"u-invite|held@school.edu|-|0|-",
		"u-none|-|-|0|-",
	}, ",")
	if got != want {
		t.Fatalf("users after the migration:\n got %s\nwant %s", strings.ReplaceAll(got, ",", "\n     "), strings.ReplaceAll(want, ",", "\n     "))
	}
	// Every row obeys the rule, except the three that were skipped.
	if got := column(t, db, `SELECT id FROM users WHERE access_email IS NOT (CASE WHEN access_use_personal=1 THEN personal_email ELSE school_email END) ORDER BY rowid`); got != "u-clash,u-twin2,u-invite" {
		t.Fatalf("rows off the rule = %q", got)
	}
	// The skipped ones are listed as conflicts, naming who has the address.
	if got := column(t, db, `SELECT entity_id||'|'||json_extract(after_json,'$.accessEmail')||'|'||json_extract(after_json,'$.heldBy')||'|'||json_extract(after_json,'$.heldByName')||'|'||json_extract(after_json,'$.source')
 FROM audit_log WHERE action='access_email.conflict' ORDER BY rowid`); got != "u-clash|plain@school.edu|user|Name u-plain|migration,u-twin2|twin@school.edu|user|Name u-twin1|migration,u-invite|held@school.edu|invite|Invitee|migration" {
		t.Fatalf("conflict entries = %q", got)
	}
	if got := column(t, db, `SELECT entity_id||'|'||json_extract(after_json,'$.previousPersonalEmail') FROM audit_log WHERE action='access_email.migrated'`); got != "u-third|third@home.example" {
		t.Fatalf("replaced personal emails on record = %q", got)
	}
	// The open invite's email is its school email; the sign-in email is unchanged.
	if got := column(t, db, `SELECT school_email||'|'||access_email||'|'||access_use_personal FROM invites`); got != "held@school.edu|held@school.edu|0" {
		t.Fatalf("invite = %q", got)
	}
	if got := column(t, db, `SELECT name FROM pragma_table_info('officer_profiles') WHERE name LIKE '%email%'`); got != "" {
		t.Fatalf("officer_profiles still has %q", got)
	}
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
}

// The sign-in email is stored by one function. Anything else that wrote the column could
// leave it different from the school or personal email it is derived from.
func TestOnlyOneFunctionWritesAccessEmail(t *testing.T) {
	write := regexp.MustCompile(`(?is)(UPDATE\s+(users|invites|` + "`" + `\+table\+` + "`" + `)\s+SET\b[^;` + "`" + `]*?\baccess_email\s*=)|(INSERT\s+INTO\s+(users|invites)\s*\([^)]*\baccess_email\b)|("access_email",\s*p\.)`)
	root := filepath.Join("..", "..")
	found := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range write.FindAllString(string(raw), -1) {
			found++
			if filepath.Base(path) != "access_email.go" || filepath.Base(filepath.Dir(path)) != "store" {
				t.Errorf("%s writes access_email outside recomputeAccessEmail: %q", path, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found != 1 {
		t.Fatalf("found %d writes of access_email in the server, want exactly the one in store/access_email.go", found)
	}
}

// Every write of an input recomputes the result in the same transaction.
func TestAccessEmailFollowsItsInputs(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "derive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	str := func(s string) *string { return &s }
	access := func(table, id string) string {
		t.Helper()
		var v *string
		if err := db.R.QueryRow(`SELECT access_email FROM `+table+` WHERE id=?`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v == nil {
			return ""
		}
		return *v
	}
	step := func(label, table, id, want string, fn func(q *Queries) error) {
		t.Helper()
		if err := db.Write(ctx, fn); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if got := access(table, id); got != want {
			t.Fatalf("%s: access_email = %q, want %q", label, got, want)
		}
	}
	step("insert user", "users", "u1", "a@school.edu", func(q *Queries) error {
		// AccessEmail on the struct is ignored: only the rule decides.
		return q.InsertUser(ctx, User{ID: "u1", DiscordID: "100000000000000001", Name: "A", Role: "leadership", IsOwner: true, Active: true, SchoolEmail: str("a@school.edu"), PersonalEmail: str("a@home.example"), AccessEmail: str("ignored@example.org"), CreatedAt: 1, UpdatedAt: 1})
	})
	step("school email changes", "users", "u1", "a2@school.edu", func(q *Queries) error {
		return q.UpdateUser(ctx, "u1", UserPatch{SchoolEmail: Opt[string]{Set: true, V: "a2@school.edu"}}, 2)
	})
	step("flag on", "users", "u1", "a@home.example", func(q *Queries) error {
		return q.UpdateUser(ctx, "u1", UserPatch{AccessUsePersonal: Opt[bool]{Set: true, V: true}}, 3)
	})
	step("personal email changes", "users", "u1", "a2@home.example", func(q *Queries) error {
		return q.UpdateUser(ctx, "u1", UserPatch{PersonalEmail: Opt[string]{Set: true, V: "a2@home.example"}}, 4)
	})
	step("school email changes while the personal one is used", "users", "u1", "a2@home.example", func(q *Queries) error {
		return q.UpdateUser(ctx, "u1", UserPatch{SchoolEmail: Opt[string]{Set: true, V: "a3@school.edu"}}, 5)
	})
	step("flag off", "users", "u1", "a3@school.edu", func(q *Queries) error {
		return q.UpdateUser(ctx, "u1", UserPatch{AccessUsePersonal: Opt[bool]{Set: true, V: false}}, 6)
	})
	step("an unrelated change", "users", "u1", "a3@school.edu", func(q *Queries) error {
		return q.UpdateUser(ctx, "u1", UserPatch{Name: Opt[string]{Set: true, V: "B"}}, 7)
	})
	inv := Invite{ID: "i1", Name: "New", DiscordID: "100000000000000002", InvitedBy: "u1", Method: "link", TokenHash: "h", SchoolEmail: str("n@school.edu"), PersonalEmail: str("n@home.example"), SubteamIDs: []string{}}
	step("insert invite", "invites", "i1", "n@school.edu", func(q *Queries) error { return q.InsertInvite(ctx, inv, 1) })
	step("invite flag on", "invites", "i1", "n@home.example", func(q *Queries) error {
		return q.SetInviteEmails(ctx, "i1", InviteEmails{SchoolEmail: inv.SchoolEmail, PersonalEmail: inv.PersonalEmail, UsePersonal: true})
	})
	inv.SchoolEmail, inv.TokenHash = str("n2@school.edu"), "h2"
	step("reissue", "invites", "i1", "n2@school.edu", func(q *Queries) error { return q.ReissueInvite(ctx, inv, 2) })
	// The unique index still guards the result.
	if err := db.Write(ctx, func(q *Queries) error {
		return q.SetInviteEmails(ctx, "i1", InviteEmails{SchoolEmail: str("a3@school.edu")})
	}); err == nil {
		t.Fatal("an invite took an account's sign-in email")
	}
}
