package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/files/drivefake"
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

var (
	hostKey  = []byte("the key on this host, 32 bytes..")
	otherKey = []byte("the key the tokens were sealed..")
)

// Final review item 1: drive-backup checks the sealing key the database expects and
// writes nothing under another one.
func TestDriveBackupRefusesAMismatchedSealingKey(t *testing.T) {
	db := testDB(t)
	insertDriveAccount(t, db) // legacy row: sealed with the client secret
	ctx := context.Background()
	if err := db.Write(ctx, func(q *store.Queries) error {
		return q.SetSealingKeyFingerprint(ctx, calendar.SealingKeyFingerprint(otherKey), 1)
	}); err != nil {
		t.Fatal(err)
	}
	var before string
	if err := db.R.QueryRow(`SELECT sealed_access||sealed_refresh FROM drive_google_account`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	fake := drivefake.New()
	s := settings{GoogleClientID: "synthetic-client-id", GoogleSecret: testClientSecret, DriveRoot: fake.RootID, SealingKey: hostKey}
	drive, err := connectDrive(ctx, s, db, fakeHTTP(fake))
	if err == nil {
		_, err = drive.EnsureFolder(ctx, []string{"Backups"})
	}
	if err == nil || !strings.Contains(err.Error(), "drive-backup stopped and wrote nothing: the token sealing key") {
		t.Fatalf("drive-backup ran under a mismatched key: %v", err)
	}
	var after string
	if err := db.R.QueryRow(`SELECT sealed_access||sealed_refresh FROM drive_google_account`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatal("a token was written under a mismatched key")
	}
	// The matching key works.
	s.SealingKey = otherKey
	drive, err = connectDrive(ctx, s, db, fakeHTTP(fake))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drive.EnsureFolder(ctx, []string{"Backups"}); err != nil {
		t.Fatalf("matching key: %v", err)
	}
}

// Final review item 3: accept-sealing-key says how many grants stay unreadable, needs
// --yes, and leaves an audit entry by the host CLI.
func TestAcceptSealingKeyNeedsYesCountsAndAudits(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	db, err := storetest.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	old, host := calendar.NewKeyedSealer(otherKey, ""), calendar.NewKeyedSealer(hostKey, "")
	if err := db.Write(ctx, func(q *store.Queries) error {
		if err := q.SetSealingKeyFingerprint(ctx, calendar.SealingKeyFingerprint(otherKey), 1); err != nil {
			return err
		}
		// One grant the host key opens (Drive), one it does not (the organization calendar).
		if err := q.ConnectDriveGoogle(ctx, store.DriveGoogleAccount{Subject: "d", Email: "d@example.org", SealedRefresh: host.Seal("b"), SealedAccess: host.Seal("c"), ConnectedAt: 1}); err != nil {
			return err
		}
		return q.SaveOrgGoogleAccount(ctx, store.OrgGoogleAccount{Subject: "org", Email: "o@example.org", SealedRefresh: old.Seal("a"), SealedAccess: old.Seal("a2"), ExpiresAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	keyFile := filepath.Join(dir, "token-sealing-key")
	if err := os.WriteFile(keyFile, []byte(hexOf(hostKey)+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"TOKEN_SEALING_KEY_FILE": keyFile, "DB_PATH": dbPath}
	var out, logs bytes.Buffer
	if code := run([]string{"accept-sealing-key"}, env(vars), &out, &logs); code == 0 || !strings.Contains(out.String()+logs.String(), "1 stored Google grant") || !strings.Contains(out.String()+logs.String(), "--yes") {
		t.Fatalf("without --yes: exit %d\n%s\n%s", code, out.String(), logs.String())
	}
	check := func() (string, []store.AuditEntry) {
		db, err := store.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		fp, _ := db.Read().SealingKeyFingerprint(ctx)
		rows, _ := db.Read().Audit(ctx, store.AuditFilter{EntityType: "token_sealing_key", Limit: 10})
		return fp, rows
	}
	if fp, rows := check(); fp != calendar.SealingKeyFingerprint(otherKey) || len(rows) != 0 {
		t.Fatal("without --yes something changed")
	}
	out.Reset()
	if code := run([]string{"accept-sealing-key", "--yes"}, env(vars), &out, &logs); code != 0 {
		t.Fatalf("--yes: exit %d\n%s", code, logs.String())
	}
	fp, rows := check()
	if fp != calendar.SealingKeyFingerprint(hostKey) || len(rows) != 1 || rows[0].Action != "token_sealing_key.accepted" ||
		rows[0].AfterJSON == nil || !strings.Contains(*rows[0].AfterJSON, `"actor":"host CLI"`) || !strings.Contains(*rows[0].AfterJSON, `"unreadableGrants":1`) {
		t.Fatalf("after --yes: %q %+v", fp, rows)
	}
	if strings.Contains(out.String()+logs.String()+*rows[0].AfterJSON, hexOf(hostKey)) {
		t.Fatal("the key was printed or audited")
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}
