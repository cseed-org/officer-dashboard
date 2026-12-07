package main

import (
	"bytes"
	"strings"
	"testing"

	"officerdashboard/internal/lumasync/lumamock"
)

func TestLumaCheckNeedsLiveAndReadsOnly(t *testing.T) {
	m := lumamock.New(t, "secret-key")
	m.AddEvent(lumamock.Event{ID: "evt-1", Name: "Demo", StartAt: "2026-12-10T02:00:00Z", EndAt: "2026-12-10T04:00:00Z"}, "")
	m.AddGuest("evt-1", lumamock.Guest{ID: "gst-1", Email: "a@example.org", Status: "approved"})
	env := func(k string) string {
		if k == "LUMA_API_KEY" {
			return "secret-key"
		}
		return ""
	}
	var out, errs bytes.Buffer
	if code := lumaCheckCmd(nil, env, &out, &errs, m.URL); code != 2 || !strings.Contains(errs.String(), "--live") {
		t.Fatalf("without --live: %d %s", code, errs.String())
	}
	out.Reset()
	if code := lumaCheckCmd([]string{"--live", "-event", "evt-1"}, env, &out, &errs, m.URL); code != 0 {
		t.Fatalf("live: %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "calendar CSEED") || !strings.Contains(out.String(), "1 guests") || strings.Contains(out.String(), "secret-key") {
		t.Fatalf("output %s", out.String())
	}
	for _, op := range []string{"POST /v1/events/create", "POST /v1/events/update", "POST /v1/events/guests/update-status"} {
		if m.Called(op) != 0 {
			t.Fatalf("the check wrote: %s", op)
		}
	}
	out.Reset()
	if code := lumaCheckCmd([]string{"--live"}, func(string) string { return "" }, &out, &errs, m.URL); code != 1 {
		t.Fatalf("no key: %d", code)
	}
}
