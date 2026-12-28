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

func TestDobbyURLSetting(t *testing.T) {
	key := strings.Repeat("ab", 32)
	load := func(env map[string]string) settings {
		s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, envOf(env))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := load(map[string]string{"TOKEN_SEALING_KEY": key}); s.Dobby != nil || s.DobbyErr != nil {
		t.Errorf("unset: %v %v", s.Dobby, s.DobbyErr)
	}
	s := load(map[string]string{"DOBBY_URL": "https://dobby.example.org/", "APP_URL": "https://officers.example.org/", "TOKEN_SEALING_KEY": key})
	if s.DobbyErr != nil || s.Dobby == nil || s.Dobby.Origin != "https://dobby.example.org" {
		t.Errorf("set: %v %v", s.Dobby, s.DobbyErr)
	}
}

// Half a setting would be a page on which nobody can sign in.
func TestServeRefusesAWrongDobbyURL(t *testing.T) {
	key := filepath.Join(t.TempDir(), "sealing-key")
	if err := os.WriteFile(key, []byte(strings.Repeat("ab", 32)), 0o400); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ url, key, want string }{
		"no sealing key": {"https://dobby.example.org", "", "TOKEN_SEALING_KEY_FILE"},
		"a page":         {"https://dobby.example.org/page", key, "DOBBY_URL must be only an address"},
		"plain http":     {"http://dobby.example.org", key, "DOBBY_URL must start with https://"},
	} {
		var out, errb bytes.Buffer
		env := map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "d.db"), "DOBBY_URL": c.url, "TOKEN_SEALING_KEY_FILE": c.key, "CLOUDFLARE_ACCESS_AUD": "stops here at the latest"}
		if code := run([]string{"serve"}, envOf(env), &out, &errb); code != 1 || !strings.Contains(errb.String(), c.want) {
			t.Errorf("%s: exit %d: %s", name, code, errb.String())
		}
		if _, err := os.Stat(env["DB_PATH"]); err == nil {
			t.Errorf("%s: the database was opened", name)
		}
	}
}

// Another domain still starts, because only the sign-in inside the frame suffers.
func TestDobbyOnAnotherDomainIsLogged(t *testing.T) {
	for address, warned := range map[string]bool{"": false, "https://dobby.example.org": false, "https://dobby.example.com": true} {
		env := map[string]string{"DB_PATH": filepath.Join(t.TempDir(), "d.db"), "APP_URL": "https://officers.example.org", "DOBBY_URL": address, "TOKEN_SEALING_KEY": strings.Repeat("ab", 32)}
		s, err := loadSettings(flag.NewFlagSet("t", flag.ContinueOnError), nil, envOf(env))
		if err != nil {
			t.Fatal(err)
		}
		db, err := openDB(s.DBPath)
		if err != nil {
			t.Fatal(err)
		}
		var logs bytes.Buffer
		_, err = buildServer(s, db, slog.New(slog.NewTextHandler(&logs, nil)))
		db.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(logs.String(), "DOBBY_URL and APP_URL are on different domains"); got != warned {
			t.Errorf("%q: warned %v:\n%s", address, got, logs.String())
		}
	}
}
