package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/files"
	"officerdashboard/internal/files/drivefake"
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

const testClientSecret = "synthetic-test-client-secret"

func testDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "dashboard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// insertDriveAccount connects a member account with a stale access token, so the first use
// refreshes through the token endpoint.
func insertDriveAccount(t *testing.T, db *store.DB) {
	t.Helper()
	sealer := calendar.NewSealer(testClientSecret)
	err := db.Write(context.Background(), func(q *store.Queries) error {
		return q.ConnectDriveGoogle(context.Background(), store.DriveGoogleAccount{
			Subject: "sub-test", Email: "drive@example.org",
			SealedRefresh: sealer.Seal("synthetic-refresh-token"),
			SealedAccess:  sealer.Seal("synthetic-stale-access"),
			ConnectedAt:   1,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

type fakeTransport struct{ *drivefake.Fake }

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f.Do(r) }

func fakeHTTP(fake *drivefake.Fake) *http.Client {
	return &http.Client{Transport: fakeTransport{fake}}
}

func TestConnectDriveUsesStoredAccount(t *testing.T) {
	db := testDB(t)
	insertDriveAccount(t, db)
	fake := drivefake.New()
	s := settings{GoogleClientID: "synthetic-client-id", GoogleSecret: testClientSecret, DriveRoot: fake.RootID}
	drive, err := connectDrive(context.Background(), s, db, fakeHTTP(fake))
	if err != nil {
		t.Fatal(err)
	}
	// The refresh token is exchanged through the fake token endpoint, then Drive works.
	if _, err := drive.EnsureFolder(context.Background(), []string{"Backups"}); err != nil {
		t.Fatal(err)
	}
	if fake.Path("Backups") == nil {
		t.Fatal("Drive folder not created through the stored account")
	}
	// The minted access token was persisted, sealed, replacing the stale one.
	var sealedAccess string
	var expires int64
	if err := db.R.QueryRow(`SELECT sealed_access, expires_at FROM drive_google_account WHERE id=1`).Scan(&sealedAccess, &expires); err != nil {
		t.Fatal(err)
	}
	sealer := calendar.NewSealer(testClientSecret)
	access, err := sealer.Open(sealedAccess)
	if err != nil || access != "fake-access-token" {
		t.Fatalf("persisted access token: %q, %v", access, err)
	}
	if expires <= time.Now().UnixMilli() {
		t.Fatalf("access expiry not updated: %d", expires)
	}
	if strings.Contains(sealedAccess, "fake-access-token") {
		t.Fatal("token persisted in clear")
	}
}

func TestConnectDriveRevokedMarksDisconnected(t *testing.T) {
	db := testDB(t)
	insertDriveAccount(t, db)
	fake := drivefake.New()
	fake.RefreshError = "invalid_grant"
	alerts := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		alerts++
		_, _ = io.WriteString(w, `{"id":"1"}`)
	}))
	defer hook.Close()
	s := settings{WebhookURL: hook.URL, GoogleClientID: "synthetic-client-id", GoogleSecret: testClientSecret, DriveRoot: fake.RootID}
	drive, err := connectDrive(context.Background(), s, db, fakeHTTP(fake))
	if err != nil {
		t.Fatal(err)
	}
	_, err = drive.EnsureFolder(context.Background(), []string{"Backups"})
	if !errors.Is(err, files.ErrReconnect) {
		t.Fatalf("error = %v, want ErrReconnect", err)
	}
	var refresh string
	var revoked *int64
	if err := db.R.QueryRow(`SELECT sealed_refresh, revoked_at FROM drive_google_account WHERE id=1`).Scan(&refresh, &revoked); err != nil {
		t.Fatal(err)
	}
	if refresh != "" || revoked == nil {
		t.Fatalf("account not marked disconnected: refresh=%q revoked=%v", refresh, revoked)
	}
	if alerts != 1 {
		t.Fatalf("%d alerts about the revoked grant, want 1", alerts)
	}
}

func serviceAccountJSON(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	account, _ := json.Marshal(map[string]string{
		"client_email": "synthetic@example.invalid",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	})
	return string(account)
}

func TestConnectDriveServiceAccountFallback(t *testing.T) {
	db := testDB(t) // no member account connected
	account := serviceAccountJSON(t)
	fake := drivefake.New()
	s := settings{ServiceAccountJSON: account, DriveRoot: fake.RootID}
	drive, err := connectDrive(context.Background(), s, db, fakeHTTP(fake))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drive.EnsureFolder(context.Background(), []string{"Backups"}); err != nil {
		t.Fatal(err)
	}
	if fake.Path("Backups") == nil {
		t.Fatal("service-account fallback did not reach Drive")
	}
	// A stored member account needs the OAuth client: without it, the uploader's account is used.
	insertDriveAccount(t, db)
	for _, s := range []settings{{}, {GoogleClientID: "synthetic-client-id"}, {GoogleSecret: testClientSecret}} {
		s.DriveRoot = fake.RootID
		if _, err := connectDrive(context.Background(), s, db, fakeHTTP(fake)); !errors.Is(err, files.ErrNotConnected) {
			t.Fatalf("without a service account: %v, want ErrNotConnected", err)
		}
		s.ServiceAccountJSON = account
		drive, err := connectDrive(context.Background(), s, db, fakeHTTP(fake))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := drive.EnsureFolder(context.Background(), []string{"Backups"}); err != nil {
			t.Fatalf("the service account the uploader uses was not chosen: %v", err)
		}
	}
}

func TestDriveBackupListWritesNothing(t *testing.T) {
	db := testDB(t)
	insertDriveAccount(t, db)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Write(ctx, func(q *store.Queries) error { return q.Exec(ctx, sql, args...) }); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE drive_google_account SET expires_at=?`, time.Now().Add(time.Hour).UnixMilli())
	exec(`INSERT INTO org_google_account(id,subject,email,sealed_refresh,sealed_access,expires_at) VALUES(1,'org','org@example.org','sealed','sealed',0)`)
	exec(`INSERT INTO users(id,discord_id,name) VALUES('u1','100000000000000001','Sam Rivera')`)
	exec(`INSERT INTO google_calendar_tokens(user_id,sealed_refresh_token,connected_at) VALUES('u1','sealed',1)`)
	count := func(sql string) (n int) {
		t.Helper()
		if err := db.W.QueryRow(sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	list := func(s settings, fake *drivefake.Fake) {
		t.Helper()
		before := count(`SELECT total_changes()`)
		drive, err := connectDrive(ctx, s, db, fakeHTTP(fake))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := drivebackup.List(ctx, drive, "monthly"); err != nil {
			t.Fatal(err)
		}
		if n := count(`SELECT total_changes()`) - before; n != 0 {
			t.Errorf("%d rows written", n)
		}
		for _, table := range []string{"drive_google_account", "org_google_account", "google_calendar_tokens"} {
			if count(`SELECT count(*) FROM `+table+` WHERE oauth_client_id IS NULL`) != 1 {
				t.Errorf("%s: the grant was bound to a client", table)
			}
		}
		if count(`SELECT count(*) FROM token_sealing_key_check`) != 0 {
			t.Error("a sealing key fingerprint was recorded")
		}
	}
	fake := drivefake.New()
	list(settings{GoogleClientID: "synthetic-client-id", GoogleSecret: testClientSecret, DriveRoot: fake.RootID}, fake)
	exec(`DELETE FROM drive_google_account`)
	exec(`INSERT INTO drive_google_account(id) VALUES(1)`)
	list(settings{GoogleClientID: "synthetic-client-id", GoogleSecret: testClientSecret, DriveRoot: fake.RootID,
		ServiceAccountJSON: serviceAccountJSON(t), SealingKey: hostKey}, fake)
}

func TestConnectDriveSaysWhatToFix(t *testing.T) {
	db := testDB(t)
	insertDriveAccount(t, db)
	s := settings{GoogleClientID: "synthetic-client-id", GoogleSecret: testClientSecret}
	if _, err := connectDrive(context.Background(), s, db, nil); err == nil || !strings.Contains(err.Error(), "DRIVE_ROOT_FOLDER_ID") {
		t.Errorf("no folder: %v", err)
	}
	if err := db.Write(context.Background(), func(q *store.Queries) error {
		_, err := q.MarkDriveGoogleRevoked(context.Background(), "sub-test", 1, 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []settings{s, {}} {
		if _, err := connectDrive(context.Background(), s, db, nil); !errors.Is(err, files.ErrReconnect) {
			t.Errorf("revoked: %v, want ErrReconnect", err)
		}
	}
}

func TestConnectDriveNotConnected(t *testing.T) {
	db := testDB(t)
	if _, err := connectDrive(context.Background(), settings{}, db, nil); !errors.Is(err, files.ErrNotConnected) {
		t.Fatalf("error = %v, want ErrNotConnected", err)
	}
}

func TestDriveBackupRefusesMissingDB(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "dashboard.db")
	getenv := func(key string) string {
		if key == "DB_PATH" {
			return missing
		}
		return ""
	}
	err := driveBackupCmd([]string{"list"}, getenv, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("error = %v, want a missing-DB refusal pointing at the web UI", err)
	}
	if _, statErr := os.Stat(missing); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the command created a database: %v", statErr)
	}
}

// databaseAt makes a database with the first n migrations only, as an older version left it.
func databaseAt(t *testing.T, n int) string {
	t.Helper()
	dir := filepath.Join("..", "..", "internal", "store", "migrations")
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dashboard.db")
	db, err := sql.Open("sqlite3_fold", path) // the store's driver, whose functions the migrations use
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := db.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE schema_migrations(name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`)
	for _, e := range entries[:n] {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range strings.Split(string(raw), "--> statement-breakpoint") {
			if strings.TrimSpace(stmt) != "" {
				exec(stmt)
			}
		}
		exec(`INSERT INTO schema_migrations VALUES(?,0)`, e.Name())
	}
	return path
}

// schemaOf is what the command must leave alone: the whole schema, SQLite's own tables
// included, the record of the migrations and the journal mode.
func schemaOf(t *testing.T, path string) string {
	t.Helper()
	db, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.CloseReadOnly()
	var schema, ran, journal string
	if err := db.R.QueryRow(`SELECT group_concat(name || coalesce(sql,''), char(10)) FROM (SELECT * FROM sqlite_schema ORDER BY name)`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if err := db.R.QueryRow(`SELECT group_concat(name, char(10)) FROM (SELECT * FROM schema_migrations ORDER BY name)`).Scan(&ran); err != nil {
		t.Fatal(err)
	}
	if err := db.R.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err != nil {
		t.Fatal(err)
	}
	return schema + "\n" + ran + "\n" + journal
}

// connectAccount is insertDriveAccount for a database that must not be migrated.
func connectAccount(t *testing.T, path string, also ...string) {
	t.Helper()
	db, err := store.OpenUnmigrated(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	insertDriveAccount(t, db)
	for _, stmt := range also {
		if _, err := db.W.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
}

func driveBackupEnv(path, root string) func(string) string {
	env := map[string]string{"DB_PATH": path, "DRIVE_ROOT_FOLDER_ID": root, "GOOGLE_OAUTH_CLIENT_ID": "synthetic-client-id", "GOOGLE_OAUTH_CLIENT_SECRET": testClientSecret}
	return func(key string) string { return env[key] }
}

func withEnv(base func(string) string, more map[string]string) func(string) string {
	return func(key string) string {
		if v, ok := more[key]; ok {
			return v
		}
		return base(key)
	}
}

func TestDriveBackupNeverMigrates(t *testing.T) {
	for name, test := range map[string]struct {
		migrations int
		also       []string
		sealingKey string
	}{
		"older database":                    {store.MigrationCount() - 1, []string{`PRAGMA journal_mode=DELETE`}, ""},
		"older database, token sealing key": {store.MigrationCount() - 1, nil, hex.EncodeToString(hostKey)},
		"newer database":                    {store.MigrationCount(), []string{`PRAGMA journal_mode=WAL`, `INSERT INTO schema_migrations VALUES('9999_later.sql',0)`, `ALTER TABLE drive_google_account ADD COLUMN later TEXT`}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			path := databaseAt(t, test.migrations)
			connectAccount(t, path, test.also...)
			before := schemaOf(t, path)
			fake := drivefake.New()
			body := []byte("synthetic ciphertext")
			sum := sha256.Sum256(body)
			backups := fake.Add(drivefake.File{Name: "Backups", MimeType: drivefake.FolderMIME, Parent: fake.RootID})
			monthly := fake.Add(drivefake.File{Name: "monthly", MimeType: drivefake.FolderMIME, Parent: backups})
			fake.Add(drivefake.File{Name: "dashboard-2026-11.db.gz.age", Parent: monthly, Body: body, AppProperties: map[string]string{"sha256": hex.EncodeToString(sum[:])}})
			getenv := withEnv(driveBackupEnv(path, fake.RootID), map[string]string{"TOKEN_SEALING_KEY": test.sealingKey})

			var out bytes.Buffer
			if err := driveBackup([]string{"list"}, getenv, &out, fakeHTTP(fake)); err != nil || !strings.Contains(out.String(), "dashboard-2026-11.db.gz.age") {
				t.Fatalf("list: %v\n%s", err, out.String())
			}
			target := filepath.Join(t.TempDir(), "copy.age")
			if err := driveBackup([]string{"restore", "--latest", "--output", target}, getenv, io.Discard, fakeHTTP(fake)); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, body) {
				t.Fatalf("restored %q, %v", got, err)
			}
			if after := schemaOf(t, path); after != before {
				t.Errorf("the database changed from\n%s\nto\n%s", before, after)
			}
			// The first command refreshed the sign-in and saved it.
			db, err := store.OpenReadOnly(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.CloseReadOnly()
			if a, err := db.Read().DriveGoogleAccount(context.Background()); err != nil || a.ExpiresAt == 0 {
				t.Errorf("the refreshed sign-in was not saved: %+v, %v", a, err)
			}
		})
	}
}

func TestDriveBackupRefusesADatabaseItDoesNotFit(t *testing.T) {
	path := databaseAt(t, 1) // before Drive sign-ins and the backup settings
	before := schemaOf(t, path)
	for _, args := range [][]string{{"list"}, {"list", "--kind", "monthly"}, {"restore", "--latest", "--output", filepath.Join(t.TempDir(), "copy.age")}} {
		err := driveBackupCmd(args, driveBackupEnv(path, "root"), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "no such table") || !strings.Contains(err.Error(), "Drive web UI") {
			t.Errorf("%v: %v, want a refusal that names the browser way", args, err)
		}
	}
	if after := schemaOf(t, path); after != before {
		t.Errorf("the database changed from\n%s\nto\n%s", before, after)
	}
}

func TestDriveBackupErrorsNameTheBrowserWay(t *testing.T) {
	for name, test := range map[string]struct {
		change   string
		env      map[string]string
		readOnly bool
		refused  string
		want     string
	}{
		"column gone from an insert": {change: `ALTER TABLE token_sealing_key_check RENAME COLUMN recorded_at TO later`,
			env: map[string]string{"TOKEN_SEALING_KEY": hex.EncodeToString(hostKey)}, want: "has no column named"},
		"bad service account too": {change: `ALTER TABLE drive_google_account RENAME COLUMN subject TO later`,
			env: map[string]string{"GOOGLE_SERVICE_ACCOUNT_JSON": "not json"}, want: "no such column"},
		"bad service account, no account": {change: `DELETE FROM drive_google_account`,
			env: map[string]string{"GOOGLE_SERVICE_ACCOUNT_JSON": "not json"}, want: files.ErrNotConnected.Error()},
		"another sealing key": {change: `INSERT INTO token_sealing_key_check(id,fingerprint,recorded_at) VALUES(1,'another key',0)`,
			env: map[string]string{"TOKEN_SEALING_KEY": hex.EncodeToString(hostKey)}, want: "does not match"},
		"sign-in not saved": {change: `CREATE TRIGGER refuse BEFORE UPDATE ON drive_google_account BEGIN SELECT RAISE(ABORT,'refused by the test'); END`,
			want: "refused by the test"},
		"sign-in refused":       {change: `SELECT 1`, refused: "invalid_grant", want: files.ErrReconnect.Error()},
		"no account":            {change: `DELETE FROM drive_google_account`, want: files.ErrNotConnected.Error()},
		"sign-in can't be read": {change: `SELECT 1`, env: map[string]string{"GOOGLE_OAUTH_CLIENT_SECRET": "synthetic-other-secret"}, want: calendar.ErrGoogleRevoked.Error()},
		"read-only file":        {change: `SELECT 1`, readOnly: true, want: "readonly database"},
	} {
		t.Run(name, func(t *testing.T) {
			if test.readOnly && os.Geteuid() == 0 {
				t.Skip("root may write a read-only file")
			}
			db := testDB(t)
			path := db.Path
			db.Close()
			connectAccount(t, path, test.change)
			if test.readOnly {
				if err := os.Chmod(path, 0o400); err != nil {
					t.Fatal(err)
				}
			}
			before := schemaOf(t, path)
			fake := drivefake.New()
			fake.RefreshError = test.refused
			getenv := withEnv(driveBackupEnv(path, fake.RootID), test.env)
			err := driveBackup([]string{"list"}, getenv, io.Discard, fakeHTTP(fake))
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "Drive web UI") {
				t.Errorf("%v, want %q and the browser way", err, test.want)
			}
			if after := schemaOf(t, path); after != before {
				t.Errorf("the database changed from\n%s\nto\n%s", before, after)
			}
		})
	}
}
