package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The take-over's real responses, recorded for the contract (review 2, R2-1). The contract check
// runs the release binary, which can't reach a fake Cloudflare, so its scenarios only ever see the
// sync off (takeOver null). This test drives the real API against the fake through a take-over,
// a held plan with a taken-over item, an approval, a removal and a release, and records each
// response in testdata/access-sync-contract.json. It fails when the server's output no longer
// matches the recording, and scripts/access-sync-contract.test.mjs (npm run test:scripts) parses
// every recorded response with both published zod contracts. Together they catch a field the
// contract requires that the server doesn't send, and one the server sends that the contract lacks.
//
// After an intended change to these responses: UPDATE_CONTRACT_RECORDINGS=1 go test -run
// TestAccessSyncResponsesAreRecordedForTheContract ./internal/api/
func TestAccessSyncResponsesAreRecordedForTheContract(t *testing.T) {
	s := startedSync(t)
	owner := s.as("user-leadership")
	rec := map[string]json.RawMessage{}
	takeOver := func(email string) {
		t.Helper()
		fp := s.mustOK(s.get("/api/admin/access-sync", owner)).str("takeOver", "fingerprint")
		p := s.mustOK(s.post("/api/admin/access-sync/take-over/preview", map[string]any{"emails": []string{email}, "fingerprint": fp}, owner))
		r := s.mustOK(s.post("/api/admin/access-sync/take-over", map[string]any{"emails": []string{email}, "fingerprint": fp, "previewFingerprint": p.str("previewFingerprint"), "confirm": p.str("confirmPhrase")}, owner))
		rec["accessSyncTakeOverPreview"], rec["accessSyncTakeOver"] = p.Raw, r.Raw
	}

	// An active officer's email still in the group whose record was lost (as after a restore):
	// taken over, it stays, as a taken-over row an active account holds.
	s.exec(`DELETE FROM access_sync_members WHERE email='priya@example.org'`)
	s.pass()
	takeOver("priya@example.org")
	// Three emails in the group with no record, by hand (a change behind the dashboard's back).
	for _, e := range []string{"s1@example.org", "s2@example.org", "s3@example.org"} {
		s.fake.HandAdd(`{"email":{"email":"` + e + `"}}`)
	}
	s.pass()
	// s1: taken over, held (G5), approved, removed: it is listed as removed after a take-over.
	takeOver("s1@example.org")
	s.pass()
	st := s.mustOK(s.get("/api/admin/access-sync", owner))
	s.mustOK(s.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": st.str("held", "fingerprint")}, owner))
	s.pass()
	// s2: another hand edit, then taken over: held again, as a taken-over item of the held plan.
	s.fake.HandAdd(`{"email":{"email":"s4@example.org"}}`)
	s.pass()
	takeOver("s2@example.org")
	s.pass()
	// A refusal: a preview fingerprint the owner never saw.
	fp := s.mustOK(s.get("/api/admin/access-sync", owner)).str("takeOver", "fingerprint")
	refused := s.post("/api/admin/access-sync/take-over", map[string]any{"emails": []string{"s3@example.org"}, "fingerprint": fp, "previewFingerprint": "not-the-preview", "confirm": "take over 1"}, owner)
	if refused.Status != 409 {
		t.Fatalf("refusal: %d %s", refused.Status, refused.Raw)
	}
	rec["refusal"] = refused.Raw

	st = s.mustOK(s.get("/api/admin/access-sync", owner))
	rec["accessSyncStatus"] = st.Raw
	matches := map[string]string{}
	for i := range st.at("takeOver", "takenOver").([]any) {
		matches[st.str("takeOver", "takenOver", i, "email")] = st.str("takeOver", "takenOver", i, "match")
	}
	if matches["priya@example.org"] != "active" || matches["s2@example.org"] != "nobody" {
		t.Fatalf("taken-over rows' match = %v", matches)
	}
	// What the recording must contain to be worth checking.
	for _, want := range []struct {
		path []any
		what string
	}{
		{[]any{"takeOver", "candidates", 0, "email"}, "a candidate"},
		{[]any{"takeOver", "takenOver", 0, "email"}, "a taken-over row"},
		{[]any{"takeOver", "removed", 0, "email"}, "a removal after a take-over"},
		{[]any{"held", "plan", "removes", 0, "takenOver"}, "a held plan with a taken-over item"},
	} {
		if st.at(want.path...) == nil {
			t.Fatalf("the status lacks %s: %s", want.what, st.Raw)
		}
	}
	rec["accessSyncRelease"] = s.mustOK(s.post("/api/admin/access-sync/release", map[string]any{"accessEmail": "s2@example.org"}, owner)).Raw

	path := filepath.Join("testdata", "access-sync-contract.json")
	if os.Getenv("UPDATE_CONTRACT_RECORDINGS") != "" {
		out, err := json.MarshalIndent(rec, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v: record it with UPDATE_CONTRACT_RECORDINGS=1", err)
	}
	var want, got map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	cur, _ := json.Marshal(rec)
	_ = json.Unmarshal(cur, &got)
	for name := range got {
		if !reflect.DeepEqual(want[name], got[name]) {
			now, _ := json.MarshalIndent(got[name], "", "  ")
			t.Errorf("%s no longer matches %s (re-record with UPDATE_CONTRACT_RECORDINGS=1, then run npm run test:scripts):\n%s", name, path, now)
		}
	}
	if len(want) != len(got) {
		t.Errorf("recorded %d responses, produced %d", len(want), len(got))
	}
}
