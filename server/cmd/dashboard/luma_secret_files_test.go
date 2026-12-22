package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLumaSecretsAreReadFromFiles(t *testing.T) {
	dir := t.TempDir()
	file := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := file("good", "test-value\n")
	for _, key := range []string{"LUMA_API_KEY", "LUMA_WEBHOOK_SECRET"} {
		for name, c := range map[string]struct{ direct, path, want, warning string }{
			"file":       {"", good, "test-value", ""},
			"both":       {"direct-value", good, "direct-value", "set " + key + " or " + key + "_FILE, not both"},
			"empty":      {"", file("empty", " \n"), "", key + "_FILE is missing, unreadable, empty or too large"},
			"too large":  {"", file("large", strings.Repeat("x", 262145)), "", key + "_FILE is missing, unreadable, empty or too large"},
			"unreadable": {"", "pasted-secret", "", key + "_FILE is missing, unreadable, empty or too large"},
		} {
			get, warnings, err := resolveSettings(env(map[string]string{key: c.direct, key + "_FILE": c.path}))
			if err != nil {
				t.Errorf("%s, %s: refused to start: %v", key, name, err)
				continue
			}
			if get(key) != c.want || get(hostValuePrefix+key) != c.want {
				t.Errorf("%s, %s: got %q", key, name, get(key))
			}
			said := strings.Join(warnings, "|")
			if (said == "") != (c.warning == "") || len(warnings) > 1 || !strings.Contains(said, c.warning) {
				t.Errorf("%s, %s: warned %q", key, name, said)
			}
			for _, secret := range []string{"direct-value", "test-value", "pasted-secret", dir} {
				if strings.Contains(said, secret) {
					t.Errorf("%s, %s: the warning repeats %q", key, name, secret)
				}
			}
		}
	}
	var out, logs bytes.Buffer
	if code := run([]string{"no-such-command"}, env(map[string]string{"LUMA_API_KEY": "direct-value", "LUMA_API_KEY_FILE": good}), &out, &logs); code != 2 || !strings.Contains(logs.String(), "warning: conflicting secret sources") {
		t.Errorf("both forms: exit %d, %s", code, logs.String())
	}
	// Every other secret still stops startup, and the reason names it.
	for name, values := range map[string]map[string]string{
		"both":       {"DISCORD_BOT_TOKEN": "direct-value", "DISCORD_BOT_TOKEN_FILE": good},
		"unreadable": {"DISCORD_BOT_TOKEN_FILE": "pasted-secret"},
	} {
		if _, _, err := resolveSettings(env(values)); err == nil || !strings.Contains(err.Error(), "DISCORD_BOT_TOKEN_FILE") || strings.Contains(err.Error(), "direct-value") || strings.Contains(err.Error(), "pasted-secret") {
			t.Errorf("another secret, %s: %v", name, err)
		}
	}
}
