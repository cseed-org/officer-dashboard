package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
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

func TestConnectDriveServiceAccountFallback(t *testing.T) {
	db := testDB(t) // no member account connected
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
	fake := drivefake.New()
	s := settings{ServiceAccountJSON: string(account), DriveRoot: fake.RootID}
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
		s.ServiceAccountJSON = string(account)
		drive, err := connectDrive(context.Background(), s, db, fakeHTTP(fake))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := drive.EnsureFolder(context.Background(), []string{"Backups"}); err != nil {
			t.Fatalf("the service account the uploader uses was not chosen: %v", err)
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
