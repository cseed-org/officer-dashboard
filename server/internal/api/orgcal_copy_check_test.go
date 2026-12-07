//go:build dev

package api

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestCalendarCopyLiveCheckAgainstFake(t *testing.T) {
	defer func(d time.Duration) { copyCheckSettle = d }(copyCheckSettle)
	copyCheckSettle = 0
	for _, refuse := range []bool{false, true} {
		e, f := orgGoogleEnv(t)
		f.mu.Lock()
		f.refuseCopyGuests = refuse
		f.mu.Unlock()
		var out bytes.Buffer
		if err := e.srv.CheckCalendarCopy(t.Context(), &out); err != nil {
			t.Fatal(err, out.String())
		}
		got := out.String()
		for _, line := range []string{"PASS create temporary calendar", "PASS import private copy with guests", "PASS copy keeps guest answers", "PASS update copy guest answers", "PASS copy stays off guests' calendars", "PASS cleanup temporary copy", "PASS cleanup temporary calendar"} {
			if !strings.Contains(got, line) {
				t.Fatal(refuse, "missing", line, "\n"+got)
			}
		}
		if strings.Contains(got, "FAIL") || strings.Contains(got, "description fallback") != refuse {
			t.Fatal(refuse, got)
		}
		imports := f.writes("POST", "/events/import")
		if len(imports) < 2 {
			t.Fatal("check did not import", len(imports))
		}
		for _, w := range imports {
			if w.Query != "" || w.Body["id"] != nil || !validGoogleID(strings.TrimSuffix(w.Body["iCalUID"].(string), "@cseed-copy")) {
				t.Fatal("invalid import:", w)
			}
		}
	}
}
