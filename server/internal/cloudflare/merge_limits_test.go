package cloudflare

import (
	"encoding/json"
	"strings"
	"testing"
)

// D1's limits, at the last size it takes and one more.
func TestMergeLimitsToTheByte(t *testing.T) {
	sql := func(n int) []Statement { return []Statement{{SQL: strings.Repeat("s", n), Params: []any{}}} }
	value := func(n int) []Statement { return []Statement{{Params: []any{strings.Repeat("v", n)}}} }
	params := func(n int) []Statement {
		s := Statement{}
		for range n {
			s.Params = append(s.Params, "")
		}
		return []Statement{s}
	}
	// request is a body of n bytes, as Batch sends it.
	request := func(n int) []Statement {
		out := []Statement{}
		for range 26 {
			out = append(out, value(1_900_000)...)
		}
		out = append(out, Statement{Params: []any{""}})
		raw, err := json.Marshal(batchBody(out))
		if err != nil {
			t.Fatal(err)
		}
		out[26].Params[0] = strings.Repeat("v", n-len(raw))
		if raw, _ = json.Marshal(batchBody(out)); len(raw) != n || !strings.HasPrefix(string(raw), `{"batch":[`) {
			t.Fatalf("%d bytes, want %d", len(raw), n)
		}
		return out
	}
	for name, c := range map[string]struct {
		most int
		make func(n int) []Statement
	}{"SQL": {100_000, sql}, "a value": {2_000_000, value}, "parameters": {100, params}, "a request": {50_000_000, request}} {
		if !takes(c.make(c.most)) {
			t.Errorf("%s: refused at %d", name, c.most)
		}
		if takes(c.make(c.most + 1)) {
			t.Errorf("%s: taken at %d", name, c.most+1)
		}
	}
}

// A merge starts only while its forms take half of what a value may, as they are sent.
func TestMergeLeavesRoomForLaterForms(t *testing.T) {
	for n, want := range map[int]bool{1_000_000: true, 1_000_001: false} {
		const around = `[{"q":"\\u003c"}]`
		form := json.RawMessage(`{"q":"<` + strings.Repeat("x", n-len(around)+1) + `"}`)
		raw, err := json.Marshal([]json.RawMessage{form})
		if err != nil || len(raw) != n {
			t.Fatalf("%d bytes, want %d: %v", len(raw), n, err)
		}
		if got := (MergePlan{Submissions: []json.RawMessage{form}}).FormsFit(); got != want {
			t.Errorf("%d bytes fit: %v", n, got)
		}
	}
}
