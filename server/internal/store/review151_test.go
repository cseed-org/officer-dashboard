package store

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Findings from the independent review of #151 (head 26b12b1). Each test reproduces one.

// Finding 4: an earlier account that signs in with its personal email does not block a later
// one, and no conflict names an invite that does not exist.
func TestReview151MigrationGivesAFreeSchoolEmail(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0046")
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,access_email,created_at,updated_at) VALUES('u-early','100000000000000001','Early','officer',0,1,'early@home.example',1,1)`)
	must(`INSERT INTO officer_profiles(user_id,phone,birthday,school_email,personal_email) VALUES('u-early','+12065550100','01-15','shared@school.edu','early@home.example')`)
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,created_at,updated_at) VALUES('u-owner','100000000000000002','Owner','leadership',1,1,1,1)`)
	must(`INSERT INTO officer_profiles(user_id,phone,birthday,school_email) VALUES('u-owner','+12065550101','01-15','shared@school.edu')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	// Since the re-review (N1) the migration enrols nobody from a self-typed school email:
	// the owner keeps it, unconfirmed, and a verified sign-in or an admin enrols it
	// (TestReview151CaptureFillsAFreedSchoolEmail). Nothing reports a holder that is not there.
	if got := column(t, db, `SELECT coalesce(school_email,'-')||'|'||coalesce(access_email,'-') FROM users WHERE id='u-owner'`); got != "shared@school.edu|-" {
		t.Fatalf("owner = %q", got)
	}
	if got := column(t, db, `SELECT count(*) FROM audit_log WHERE action='access_email.conflict'`); got != "0" {
		t.Fatalf("conflict entries: %s", column(t, db, `SELECT after_json FROM audit_log WHERE action='access_email.conflict'`))
	}
}

// Finding 6: legacy profile values are checked with the application's email rule. A value
// that fails is neither promoted to a sign-in email nor lost: the original is kept in an
// audit entry for repair.
func TestReview151MigrationValidatesAndKeepsRejectedValues(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0046")
	must(`INSERT INTO users(id,discord_id,name,role,is_owner,active,created_at,updated_at) VALUES('u1','100000000000000001','One','officer',0,1,1,1)`)
	must(`INSERT INTO officer_profiles(user_id,phone,birthday,school_email,personal_email) VALUES('u1','+12065550100','01-15','x@bad domain','bad-value')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if got := column(t, db, `SELECT coalesce(school_email,'-')||'|'||coalesce(personal_email,'-')||'|'||coalesce(access_email,'-') FROM users WHERE id='u1'`); got != "-|-|-" {
		t.Fatalf("invalid values were promoted: %s", got)
	}
	got := column(t, db, `SELECT json_extract(after_json,'$.field')||'='||json_extract(after_json,'$.value') FROM audit_log WHERE action='access_email.migration_rejected' AND entity_id='u1' ORDER BY 1`)
	if got != "personalEmail=bad-value,schoolEmail=x@bad domain" {
		t.Fatalf("rejected originals on record = %q", got)
	}
}

// Finding 3: every way an owner's sign-in address changes is remembered for the sync's
// owner protection, not only admin edits with a user.updated before-image.
func TestReview151OwnerAddressesAreRememberedHoweverTheyChange(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(filepath.Join(t.TempDir(), "owner.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	str := func(s string) *string { return &s }
	must := func(fn func(q *Queries) error) {
		t.Helper()
		if err := db.Write(ctx, fn); err != nil {
			t.Fatal(err)
		}
	}
	must(func(q *Queries) error {
		return q.InsertUser(ctx, User{ID: "o1", DiscordID: "100000000000000001", Name: "Owner", Role: "leadership", IsOwner: true, Active: true, SchoolEmail: str("o@school.edu"), PersonalEmail: str("o@home.example"), CreatedAt: 1, UpdatedAt: 1})
	})
	// Changed with no audit entry at all (as capture and the migration write).
	must(func(q *Queries) error {
		return q.UpdateUser(ctx, "o1", UserPatch{AccessUsePersonal: Opt[bool]{Set: true, V: true}}, 2)
	})
	must(func(q *Queries) error {
		return q.UpdateUser(ctx, "o1", UserPatch{PersonalEmail: Opt[string]{Set: true, V: "o2@home.example"}}, 3)
	})
	var snap *AccessSnapshot
	if err := db.ReadTx(ctx, func(q *Queries) error { var err error; snap, err = q.AccessSnapshot(ctx, 0); return err }); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"o@school.edu", "o@home.example"} {
		if !slices.Contains(snap.FormerOwnerEmails, want) {
			t.Errorf("former owner emails %v lack %s", snap.FormerOwnerEmails, want)
		}
	}
	if strings.Contains(strings.Join(snap.FormerOwnerEmails, ","), "o2@home.example") && len(snap.FormerOwnerEmails) == 1 {
		t.Fatal("only the current address is protected")
	}
}
