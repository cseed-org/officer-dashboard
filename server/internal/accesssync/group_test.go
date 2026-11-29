package accesssync

import (
	"bytes"
	"strings"
	"testing"
)

// A group with rule types and fields this code has never heard of, odd whitespace and key
// order: everything but the planned email rules must go back exactly as received.
const strangeGroup = `{ "id":"3f2c1a9e-0000-4000-8000-00000000abcd",
  "name" : "Officers (dashboard)",
  "include": [
    {"email": {"email": "keep@example.org"}},
    {"email_domain":{"domain":"club.example"}},
    {"future_rule_type": {"x": [1, 2, {"deep": true}], "y": "z"}},
    {"email":{"email":"gone@example.org"}},
    {"email": {"email": "Mixed@Example.org"}},
    {"email":{"email":"extra@example.org","note":"echoed"}},
    {"group":{"id":"aaaaaaaa-0000-4000-8000-000000000001"}}
  ],
  "exclude":[{"geo":{"country_code":"XX"}}],
  "require": [],
  "is_default": false,
  "unknown_top_level": {"keep": ["me", 1.50, null]},
  "created_at":"2026-11-01T00:00:00Z", "updated_at": "2026-11-02T00:00:00Z" }`

func TestWriteKeepsEveryOtherRuleAndFieldByteForByte(t *testing.T) {
	g, err := ParseGroup([]byte(strangeGroup))
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Emails(); !got["keep@example.org"] || !got["gone@example.org"] || !got["extra@example.org"] || got["mixed@example.org"] || len(got) != 3 {
		t.Fatalf("email rules = %v: only plain, lower-case email rules are the sync's kind", got)
	}
	body := g.WithInclude(g.Change([]string{"new@example.org"}, []string{"gone@example.org"}))
	// Only the include value changes: its rules are joined without the original whitespace.
	start := strings.Index(strangeGroup, `[
    {"email": {"email": "keep@example.org"}}`)
	end := strings.Index(strangeGroup, `
  ],
  "exclude"`) + len("\n  ]")
	prefix, suffix := strangeGroup[:start], strangeGroup[end:]
	if !bytes.HasPrefix(body, []byte(prefix)) || !bytes.HasSuffix(body, []byte(suffix)) {
		t.Fatalf("bytes outside include changed:\n%s", body)
	}
	for _, rule := range []string{`{"email": {"email": "keep@example.org"}}`, `{"email_domain":{"domain":"club.example"}}`, `{"future_rule_type": {"x": [1, 2, {"deep": true}], "y": "z"}}`,
		`{"email": {"email": "Mixed@Example.org"}}`, `{"email":{"email":"extra@example.org","note":"echoed"}}`, `{"group":{"id":"aaaaaaaa-0000-4000-8000-000000000001"}}`, `{"email":{"email":"new@example.org"}}`} {
		if !bytes.Contains(body, []byte(rule)) {
			t.Errorf("rule %s not sent back byte for byte", rule)
		}
	}
	if bytes.Contains(body, []byte("gone@example.org")) {
		t.Error("the removed email is still in the body")
	}
	// The rules keep their order, with the new one last.
	if i, j := bytes.Index(body, []byte("future_rule_type")), bytes.Index(body, []byte("new@example.org")); i < 0 || j < i {
		t.Errorf("order changed: %s", body)
	}
}

func TestParseGroupRefusesAmbiguousGroups(t *testing.T) {
	for name, raw := range map[string]string{
		"no include":        `{"name":"x"}`,
		"include not array": `{"name":"x","include":{}}`,
		"duplicate key":     `{"name":"x","include":[],"include":[]}`,
		"not an object":     `[1]`,
		"trailing":          `{"name":"x","include":[]} {}`,
	} {
		if _, err := ParseGroup([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFingerprintIgnoresUpdatedAtOrderAndSpacing(t *testing.T) {
	a, _ := ParseGroup([]byte(`{"name":"G","include":[{"email":{"email":"a@x.org"}},{"ip":{"ip":"1.2.3.4/32"}}],"updated_at":"1"}`))
	b, _ := ParseGroup([]byte(`{ "include": [ {"ip":{"ip":"1.2.3.4/32"}}, {"email": {"email":"a@x.org"}} ], "name": "G", "updated_at": "2" }`))
	c, _ := ParseGroup([]byte(`{"name":"G","include":[{"email":{"email":"a@x.org"}}],"updated_at":"1"}`))
	d, _ := ParseGroup([]byte(`{"name":"G2","include":[{"email":{"email":"a@x.org"}},{"ip":{"ip":"1.2.3.4/32"}}],"updated_at":"1"}`))
	if a.Fingerprint() != b.Fingerprint() {
		t.Error("reordering, spacing or updated_at changed the fingerprint")
	}
	if a.Fingerprint() == c.Fingerprint() || a.Fingerprint() == d.Fingerprint() {
		t.Error("a content change kept the fingerprint")
	}
	if a.FingerprintWith(a.Change(nil, []string{"a@x.org"})) == a.Fingerprint() {
		t.Error("FingerprintWith ignored the change")
	}
}

func TestVerifyWriteCatchesEverySurprise(t *testing.T) {
	before, _ := ParseGroup([]byte(strangeGroup))
	add, remove := []string{"new@example.org"}, []string{"gone@example.org"}
	good := before.WithInclude(before.Change(add, remove))
	ok, _ := ParseGroup(bytes.Replace(good, []byte(`"2026-11-02T00:00:00Z"`), []byte(`"2026-12-02T00:00:00Z"`), 1))
	if err := verifyWrite(before, ok, add, remove); err != nil {
		t.Fatalf("the planned result was refused: %v", err)
	}
	cases := map[string]string{
		"a field dropped":      strings.Replace(string(good), `"unknown_top_level": {"keep": ["me", 1.50, null]},`, ``, 1),
		"a field changed":      strings.Replace(string(good), `"is_default": false`, `"is_default": true`, 1),
		"a field gained":       strings.Replace(string(good), `"require": [],`, `"require": [], "surprise": 1,`, 1),
		"another rule dropped": strings.Replace(string(good), `{"email_domain":{"domain":"club.example"}},`, ``, 1),
		"another rule changed": strings.Replace(string(good), `"y": "z"`, `"y": "Z"`, 1),
		"the add missing":      strings.Replace(string(good), `,{"email":{"email":"new@example.org"}}`, ``, 1),
		"the removal back":     strings.Replace(string(good), `{"email":{"email":"new@example.org"}}`, `{"email":{"email":"new@example.org"}},{"email":{"email":"gone@example.org"}}`, 1),
		"a hand add slipped":   strings.Replace(string(good), `{"email":{"email":"new@example.org"}}`, `{"email":{"email":"new@example.org"}},{"email":{"email":"sneaky@example.org"}}`, 1),
		"a rule duplicated":    strings.Replace(string(good), `{"email_domain":{"domain":"club.example"}},`, `{"email_domain":{"domain":"club.example"}},{"email_domain":{"domain":"club.example"}},`, 1),
	}
	for name, raw := range cases {
		after, err := ParseGroup([]byte(raw))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if raw == string(good) {
			t.Fatalf("%s: the case didn't change anything", name)
		}
		if verifyWrite(before, after, add, remove) == nil {
			t.Errorf("%s: verify passed", name)
		}
	}
}

// F-22 (M9): a rule with any top-level key besides "email" is not a plain email rule, so the
// sync never treats it as its own.
func TestOnlyPlainEmailRulesAreTheSyncs(t *testing.T) {
	for _, raw := range []string{
		`{"email":{"email":"a@x.org"},"extra":1}`,
		`{"email":{"email":"A@x.org"}}`,
		`{"email":{"email":" a@x.org"}}`,
		`{"email":{"mail":"a@x.org"}}`,
		`{"email_domain":{"domain":"x.org"}}`,
	} {
		if got := emailOf([]byte(raw)); got != "" {
			t.Errorf("%s read as the sync's email %q", raw, got)
		}
	}
	if got := emailOf([]byte(`{"email":{"email":"a@x.org","note":"kept"}}`)); got != "a@x.org" {
		t.Errorf("an extra key inside the email object should be tolerated, got %q", got)
	}
}
