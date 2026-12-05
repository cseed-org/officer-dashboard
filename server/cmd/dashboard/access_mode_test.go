package main

import (
	"bytes"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An unknown CLOUDFLARE_ACCESS_MODE stops the dashboard before it opens the database,
// like a partial Access configuration does.
func TestServeRefusesAnUnknownAccessMode(t *testing.T) {
	var out, errb bytes.Buffer
	env := map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "d.db"), "CLOUDFLARE_ACCESS_MODE": "on"}
	if code := run([]string{"serve"}, envOf(env), &out, &errb); code != 1 || !strings.Contains(errb.String(), "CLOUDFLARE_ACCESS_MODE must be enforce, report or off") {
		t.Fatalf("code %d, stderr %s", code, errb.String())
	}
	if _, err := os.Stat(env["DB_PATH"]); err == nil {
		t.Fatal("serve opened the database before refusing the configuration")
	}
}

// Only serve refuses an unknown CLOUDFLARE_ACCESS_MODE: the subcommands that never check
// Access (migrate here; backups, restores and the sign-in sync alike) still run, so a typo
// in the mode cannot stop a recovery. buildServer refuses it too.
func TestOnlyServeRefusesAnUnknownAccessMode(t *testing.T) {
	var out, errb bytes.Buffer
	vars := map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "d.db"), "CLOUDFLARE_ACCESS_MODE": "on"}
	if code := run([]string{"migrate"}, envOf(vars), &out, &errb); code != 0 || !strings.Contains(out.String(), "migrations applied") {
		t.Fatalf("migrate with a bad mode: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
	s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, envOf(vars))
	if err != nil || s.AccessModeErr == nil {
		t.Fatalf("loadSettings: %v, mode error %v", err, s.AccessModeErr)
	}
	db, err := openDB(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := buildServer(s, db, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))); err == nil || !strings.Contains(err.Error(), "CLOUDFLARE_ACCESS_MODE must be enforce, report or off") {
		t.Fatalf("buildServer accepted a bad mode: %v", err)
	}
}

// The startup log states the Access mode, and off ignores even a partial set of the three
// settings (which enforce and report refuse).
func TestStartupLogsTheAccessMode(t *testing.T) {
	dir := t.TempDir()
	full := map[string]string{"CLOUDFLARE_ACCESS_TEAM_DOMAIN": "club.cloudflareaccess.com", "CLOUDFLARE_ACCESS_AUD": "site-aud", "CLOUDFLARE_ACCESS_SERVICE_AUD": "service-aud"}
	build := func(vars map[string]string) (string, error) {
		vars["DB_PATH"] = filepath.Join(dir, "d.db")
		s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, env(vars))
		if err != nil {
			return "", err
		}
		db, err := openDB(s.DBPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var logs bytes.Buffer
		_, err = buildServer(s, db, slog.New(slog.NewTextHandler(&logs, nil)))
		return logs.String(), err
	}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range full {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for name, tc := range map[string]struct {
		vars map[string]string
		want string
	}{
		"unset with all three":   {with(nil), "Cloudflare Access verification on: requests without a valid assertion are refused\" mode=enforce"},
		"enforce":                {with(map[string]string{"CLOUDFLARE_ACCESS_MODE": "enforce"}), "mode=enforce"},
		"report":                 {with(map[string]string{"CLOUDFLARE_ACCESS_MODE": "Report"}), "Cloudflare Access verification in report mode"},
		"off with all three":     {with(map[string]string{"CLOUDFLARE_ACCESS_MODE": "off"}), "CLOUDFLARE_ACCESS_MODE=off, so the team domain and audience settings are ignored\" mode=off"},
		"off with a partial set": {map[string]string{"CLOUDFLARE_ACCESS_MODE": "off", "CLOUDFLARE_ACCESS_AUD": "site-aud"}, "mode=off"},
		"nothing set":            {map[string]string{}, "are not set\" mode=off"},
		"report, nothing set":    {map[string]string{"CLOUDFLARE_ACCESS_MODE": "report"}, "are not set\" mode=off"},
	} {
		t.Run(name, func(t *testing.T) {
			logs, err := build(tc.vars)
			if err != nil || !strings.Contains(logs, tc.want) {
				t.Fatalf("err %v, log:\n%s", err, logs)
			}
		})
	}
	for _, mode := range []string{"", "enforce", "report"} {
		if _, err := build(map[string]string{"CLOUDFLARE_ACCESS_MODE": mode, "CLOUDFLARE_ACCESS_AUD": "site-aud"}); err == nil || !strings.Contains(err.Error(), "CLOUDFLARE_ACCESS_TEAM_DOMAIN") {
			t.Errorf("mode %q accepted a partial set: %v", mode, err)
		}
	}
}
