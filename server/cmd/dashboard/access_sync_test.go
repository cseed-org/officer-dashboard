package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"officerdashboard/internal/accesssync/accessfake"
	"officerdashboard/internal/seed"
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

const syncGroup = "3f2c1a9e-0000-4000-8000-00000000abcd"

// syncAccount is a made-up 32-character account ID, built at run time so no secret-looking
// literal sits in the repository.
var syncAccount = strings.Repeat("0123456789abcdef", 2)

func runtimeToken() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return "cfat_" + hex.EncodeToString(b)
}

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func tokenFile(t *testing.T, tok string) string {
	p := filepath.Join(t.TempDir(), "access-sync-token")
	if err := os.WriteFile(p, []byte(tok+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	return p
}

func resolved(t *testing.T, m map[string]string) (func(string) string, error) {
	t.Helper()
	return fileSettings(envOf(m))
}

func TestAccessSyncIsOffUnlessFullyConfigured(t *testing.T) {
	// An existing install: analytics token and account ID, nothing for the sync.
	existing := map[string]string{"CLOUDFLARE_API_TOKEN": runtimeToken(), "CLOUDFLARE_ACCOUNT_ID": syncAccount}
	get, err := resolved(t, existing)
	if err != nil {
		t.Fatal(err)
	}
	if _, on, err := accessSyncSettings(get); on || err != nil {
		t.Fatalf("an existing install turned the sync on: on=%v err=%v", on, err)
	}
	file := tokenFile(t, runtimeToken())
	partial := map[string]map[string]string{
		"token file only":           {"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": file},
		"group only":                {"CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup},
		"group and account":         {"CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup, "CLOUDFLARE_ACCOUNT_ID": syncAccount},
		"token file and group":      {"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": file, "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup},
		"a group name, not an ID":   {"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": file, "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": "Officers (dashboard)", "CLOUDFLARE_ACCOUNT_ID": syncAccount},
		"an account that isn't one": {"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": file, "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup, "CLOUDFLARE_ACCOUNT_ID": "my-account"},
	}
	for name, m := range partial {
		get, err := resolved(t, m)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, on, err := accessSyncSettings(get); on || err == nil {
			t.Errorf("%s: on=%v err=%v, want startup refused", name, on, err)
		}
	}
	full := map[string]string{"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": file, "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup, "CLOUDFLARE_ACCOUNT_ID": syncAccount}
	get, _ = resolved(t, full)
	cfg, on, err := accessSyncSettings(get)
	if !on || err != nil || cfg.GroupID != syncGroup || cfg.Token == "" || strings.ContainsAny(cfg.Token, "\n ") {
		t.Fatalf("full set: on=%v err=%v", on, err)
	}
}

func TestAccessSyncTokenComesFromAFileOnlyAndIsItsOwn(t *testing.T) {
	tok := runtimeToken()
	if _, err := resolved(t, map[string]string{"CLOUDFLARE_ACCESS_SYNC_TOKEN": tok}); err == nil || strings.Contains(err.Error(), tok) {
		t.Fatalf("a token pasted into the environment was accepted (or echoed): %v", err)
	}
	file := tokenFile(t, tok)
	get, err := resolved(t, map[string]string{"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": file, "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup, "CLOUDFLARE_ACCOUNT_ID": syncAccount, "CLOUDFLARE_API_TOKEN": tok})
	if err != nil {
		t.Fatal(err)
	}
	if _, on, err := accessSyncSettings(get); on || err == nil || strings.Contains(err.Error(), tok) {
		t.Fatalf("sharing the analytics token was accepted: %v", err)
	}
}

func TestServeRefusesAPartialAccessSyncConfiguration(t *testing.T) {
	var out, errb bytes.Buffer
	env := map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "d.db"), "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup}
	if code := run([]string{"serve"}, envOf(env), &out, &errb); code != 1 || !strings.Contains(errb.String(), "CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE") {
		t.Fatalf("code %d, stderr %s", code, errb.String())
	}
	if _, err := os.Stat(env["DB_PATH"]); err == nil {
		t.Fatal("serve opened the database before refusing the configuration")
	}
}

func syncDB(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "plan.db")
	db, err := storetest.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Apply(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(context.Background(), func(w *store.Queries) error {
		return w.Exec(context.Background(), `UPDATE users SET access_email='priya@example.org' WHERE id='user-priya'`)
	}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	return path
}

func TestAccessSyncPlanSendsOnlyGetsAndPrintsThePlan(t *testing.T) {
	tok := runtimeToken()
	fake := accessfake.New(syncAccount, syncGroup, tok)
	defer fake.Close()
	fake.HandAdd(`{"email":{"email":"byhand@example.org"}}`)
	env := map[string]string{"DB_PATH": syncDB(t), "CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": tokenFile(t, tok), "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup, "CLOUDFLARE_ACCOUNT_ID": syncAccount}
	get, err := fileSettings(envOf(env))
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := accessSyncCmd([]string{"plan"}, get, &out, &errb, fake.URL); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	for _, want := range []string{"add (1):", "priya@example.org", "byhand@example.org", "not started yet", "held by G7", "plan fingerprint:"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("plan output lacks %q:\n%s", want, out.String())
		}
	}
	for _, c := range fake.Calls() {
		if c.Method != "GET" {
			t.Fatalf("plan sent %s %s", c.Method, c.Path)
		}
	}
	if strings.Contains(out.String()+errb.String(), tok) {
		t.Fatal("the token was printed")
	}
	// Nothing changed in the database either.
	db, _ := store.Open(env["DB_PATH"])
	defer db.Close()
	if st, _ := db.Read().AccessSyncState(context.Background()); st.HeldPlan != nil || st.GroupID != nil {
		t.Fatalf("plan wrote state: %+v", st)
	}
}

func TestAccessSyncCheckReportsTokenGroupAndRevokePermission(t *testing.T) {
	tok := runtimeToken()
	fake := accessfake.New(syncAccount, syncGroup, tok)
	defer fake.Close()
	fake.TokenExpires = "2027-06-01T00:00:00Z"
	env := map[string]string{"CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": tokenFile(t, tok), "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup, "CLOUDFLARE_ACCOUNT_ID": syncAccount}
	get, _ := fileSettings(envOf(env))
	var out, errb bytes.Buffer
	if code := accessSyncCmd([]string{"check"}, get, &out, &errb, fake.URL); code != 0 {
		t.Fatalf("code %d: %s %s", code, out.String(), errb.String())
	}
	if s := out.String(); !strings.Contains(s, "token:  active (account token), expires 2027-06-01") || !strings.Contains(s, "revoke: allowed") || !strings.Contains(s, `group:  "Officers (dashboard)"`) {
		t.Fatalf("check output:\n%s", s)
	}
	if !has(fake.Revoked(), "access-sync-check@example.invalid") {
		t.Fatal("the revoke probe didn't use the reserved address")
	}
	out.Reset()
	fake.Fail(accessfake.Failure{Op: "revoke", Status: 403})
	if code := accessSyncCmd([]string{"check"}, get, &out, &errb, fake.URL); code != 0 || !strings.Contains(out.String(), "revoke: REFUSED (HTTP 403)") {
		t.Fatalf("code %d, output:\n%s", code, out.String())
	}
	if strings.Contains(out.String(), tok) {
		t.Fatal("the token was printed")
	}
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// `access-sync status` (PR 9, for `setup verify`): the sync's state from the database
// alone, read-only, with no call to Cloudflare and no token in the output.
func TestAccessSyncStatusReadsOnly(t *testing.T) {
	tok := runtimeToken()
	fake := accessfake.New(syncAccount, syncGroup, tok)
	defer fake.Close()
	path := syncDB(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	run := func(env map[string]string) string {
		t.Helper()
		get, err := fileSettings(envOf(env))
		if err != nil {
			t.Fatal(err)
		}
		var out, errb bytes.Buffer
		if code := accessSyncCmd([]string{"status"}, get, &out, &errb, fake.URL); code != 0 {
			t.Fatalf("code %d: %s", code, errb.String())
		}
		if strings.Contains(out.String()+errb.String(), tok) {
			t.Fatal("the token was printed")
		}
		return out.String()
	}
	if got := run(map[string]string{"DB_PATH": path}); !strings.Contains(got, `"state":"off"`) {
		t.Errorf("unconfigured: %s", got)
	}
	got := run(map[string]string{"DB_PATH": path, "CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE": tokenFile(t, tok), "CLOUDFLARE_ACCESS_SYNC_GROUP_ID": syncGroup, "CLOUDFLARE_ACCOUNT_ID": syncAccount})
	if !strings.Contains(got, `"state":"not_started"`) {
		t.Errorf("configured, not started: %s", got)
	}
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("status sent %d requests to Cloudflare", n)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("status changed the database file")
	}
}
