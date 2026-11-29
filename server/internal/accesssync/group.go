package accesssync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
)

// Group is an Access group exactly as Cloudflare sent it. Raw is the `result` object byte
// for byte; a write replaces only the value of its "include" key and sends every other byte
// back unchanged, so fields and rule types this code has never heard of survive.
type Group struct {
	Raw       []byte
	ID        string
	Name      string
	UpdatedAt string
	// Include is the include array, each rule as received.
	Include []Rule
	// fields maps each top-level key to its raw value; span is the include value's byte range.
	fields   map[string]json.RawMessage
	keys     []string
	incStart int
	incEnd   int
}

// Rule is one include rule. Email is set only for a plain email rule,
// {"email":{"email":"<address>"}}, whose address is already lower-case and trimmed: the
// only kind of rule the sync ever adds or removes. Every other rule is opaque.
type Rule struct {
	Raw   json.RawMessage
	Email string
}

// ParseGroup reads a group result object. It refuses anything ambiguous (duplicate keys,
// a missing or non-array include) rather than guess.
func ParseGroup(raw []byte) (*Group, error) {
	raw = bytes.TrimSpace(raw)
	g := &Group{Raw: append([]byte(nil), raw...), fields: map[string]json.RawMessage{}, incStart: -1}
	dec := json.NewDecoder(bytes.NewReader(g.Raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, errors.New("the group was not a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, errors.New("the group was not valid JSON")
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("the group was not valid JSON")
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, errors.New("the group was not valid JSON")
		}
		if _, dup := g.fields[key]; dup {
			return nil, errors.New("the group repeated a field")
		}
		end := int(dec.InputOffset())
		g.fields[key], g.keys = v, append(g.keys, key)
		if key == "include" {
			g.incStart, g.incEnd = end-len(v), end
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, errors.New("the group was not valid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the group had trailing data")
	}
	if g.incStart < 0 || !bytes.Equal(g.Raw[g.incStart:g.incEnd], g.fields["include"]) {
		return nil, errors.New("the group had no include list")
	}
	var include []json.RawMessage
	if err := json.Unmarshal(g.fields["include"], &include); err != nil {
		return nil, errors.New("the group's include was not a list")
	}
	for _, r := range include {
		g.Include = append(g.Include, Rule{Raw: r, Email: emailOf(r)})
	}
	_ = json.Unmarshal(g.fields["id"], &g.ID)
	_ = json.Unmarshal(g.fields["name"], &g.Name)
	_ = json.Unmarshal(g.fields["updated_at"], &g.UpdatedAt)
	return g, nil
}

// emailOf returns the address of a plain email rule, or "" for any other rule. A rule whose
// address isn't in the dashboard's stored form (lower-case, trimmed) is never matched, so
// a hand-typed "Jo@Example.org" is left alone even if the dashboard manages jo@example.org.
func emailOf(raw json.RawMessage) string {
	var outer map[string]json.RawMessage
	if json.Unmarshal(raw, &outer) != nil || len(outer) != 1 {
		return ""
	}
	inner, ok := outer["email"]
	if !ok {
		return ""
	}
	var e struct {
		Email *string `json:"email"`
	}
	if json.Unmarshal(inner, &e) != nil || e.Email == nil {
		return ""
	}
	addr := *e.Email
	if addr == "" || addr != strings.ToLower(strings.TrimSpace(addr)) || !strings.Contains(addr, "@") {
		return ""
	}
	return addr
}

// EmailRule is the rule the sync adds, as the reference gives it: {"email":{"email":"…"}}.
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/groups/methods/update/
func EmailRule(email string) json.RawMessage {
	b, _ := json.Marshal(map[string]map[string]string{"email": {"email": email}})
	return b
}

// Emails is the set of plain email rules in the group.
func (g *Group) Emails() map[string]bool {
	out := map[string]bool{}
	for _, r := range g.Include {
		if r.Email != "" {
			out[r.Email] = true
		}
	}
	return out
}

// Change computes the include list after removing every plain email rule for the addresses
// in remove and appending one rule per address in add. Every other rule keeps its bytes and
// its place.
func (g *Group) Change(add, remove []string) []Rule {
	drop := map[string]bool{}
	for _, e := range remove {
		drop[e] = true
	}
	out := make([]Rule, 0, len(g.Include)+len(add))
	for _, r := range g.Include {
		if r.Email != "" && drop[r.Email] {
			continue
		}
		out = append(out, r)
	}
	for _, e := range add {
		out = append(out, Rule{Raw: EmailRule(e), Email: e})
	}
	return out
}

// WithInclude is the PUT body: the group's raw bytes with only the include value replaced.
func (g *Group) WithInclude(rules []Rule) []byte {
	var inc bytes.Buffer
	inc.WriteByte('[')
	for i, r := range rules {
		if i > 0 {
			inc.WriteByte(',')
		}
		inc.Write(r.Raw)
	}
	inc.WriteByte(']')
	out := make([]byte, 0, len(g.Raw)+inc.Len())
	out = append(out, g.Raw[:g.incStart]...)
	out = append(out, inc.Bytes()...)
	return append(out, g.Raw[g.incEnd:]...)
}

// Fingerprint hashes the group's content: every top-level field but updated_at (which
// changes on every write), with the include rules in sorted order so a reordering by
// Cloudflare is not mistaken for an edit. JSON whitespace is ignored.
func (g *Group) Fingerprint() string { return fingerprint(g.fields, g.Include) }

// FingerprintWith is the fingerprint the group would have with this include list.
func (g *Group) FingerprintWith(rules []Rule) string { return fingerprint(g.fields, rules) }

func fingerprint(fields map[string]json.RawMessage, include []Rule) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		if k != "updated_at" && k != "include" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write(compact(fields[k]))
		h.Write([]byte{0})
	}
	rules := make([]string, len(include))
	for i, r := range include {
		rules[i] = string(compact(r.Raw))
	}
	sort.Strings(rules)
	h.Write([]byte("include\x00"))
	for _, r := range rules {
		h.Write([]byte(r))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func compact(raw []byte) []byte {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return raw
	}
	return b.Bytes()
}

// verifyWrite is G8: after a write, the group read back must hold exactly what was planned.
// Every field but include and updated_at is unchanged, every rule the sync didn't plan to
// touch is still there, unchanged and not duplicated, every planned add is present and every
// planned removal gone. It is a package variable so the mutation test can replace it.
var verifyWrite = func(before, after *Group, add, remove []string) error {
	for _, k := range before.keys {
		if k == "include" || k == "updated_at" {
			continue
		}
		v, ok := after.fields[k]
		if !ok {
			return errors.New("a field of the group was missing after the write: " + k)
		}
		if !bytes.Equal(compact(before.fields[k]), compact(v)) {
			return errors.New("a field of the group changed with the write: " + k)
		}
	}
	for _, k := range after.keys {
		if _, ok := before.fields[k]; !ok && k != "updated_at" {
			return errors.New("the group gained a field with the write: " + k)
		}
	}
	want := map[string]int{}
	for _, r := range before.Change(nil, remove) {
		want[string(compact(r.Raw))]++
	}
	added := map[string]bool{}
	for _, e := range add {
		added[e] = true
	}
	removed := map[string]bool{}
	for _, e := range remove {
		removed[e] = true
	}
	seenAdd := map[string]int{}
	for _, r := range after.Include {
		if r.Email != "" && added[r.Email] && seenAdd[r.Email] == 0 {
			seenAdd[r.Email]++
			continue
		}
		if r.Email != "" && removed[r.Email] {
			return errors.New("an email planned for removal was still in the group")
		}
		key := string(compact(r.Raw))
		if want[key] == 0 {
			return errors.New("the group held a rule the write did not plan")
		}
		want[key]--
	}
	for _, n := range want {
		if n != 0 {
			return errors.New("a rule the sync did not touch went missing")
		}
	}
	for _, e := range add {
		if seenAdd[e] == 0 {
			return errors.New("an email planned for adding was not in the group")
		}
	}
	return nil
}
