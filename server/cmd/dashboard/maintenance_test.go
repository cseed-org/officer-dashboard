package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"testing"

	"officerdashboard/internal/files"
	"officerdashboard/internal/files/drivefake"
)

func TestConnectDriveIgnoresTheStoredAccountWithoutAnOAuthClient(t *testing.T) {
	db := testDB(t)
	insertDriveAccount(t, db)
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
	for _, s := range []settings{{}, {GoogleClientID: "synthetic-client-id"}, {GoogleSecret: testClientSecret}} {
		s.DriveRoot = fake.RootID
		if _, err := connectDrive(context.Background(), s, db, fake); !errors.Is(err, files.ErrNotConnected) {
			t.Fatalf("without a service account: %v, want ErrNotConnected", err)
		}
		s.ServiceAccountJSON = string(account)
		drive, err := connectDrive(context.Background(), s, db, fake)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := drive.EnsureFolder(context.Background(), []string{"Backups"}); err != nil {
			t.Fatalf("the service account the uploader uses was not chosen: %v", err)
		}
	}
}
