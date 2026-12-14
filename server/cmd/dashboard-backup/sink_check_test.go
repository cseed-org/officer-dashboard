//go:build linux

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// scripts/update runs sink-check while production is up and stops nothing when it fails, so
// it must fail whenever the backup would be refused, and change nothing in the sink.
func TestSinkCheck(t *testing.T) {
	usage := func(writes, uploads int) string {
		return fmt.Sprintf(`{"bytes":0,"writes":%d,"uploads":%d,"byte_limit":450000000,"write_limit":40000}`, writes, uploads)
	}
	for name, test := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"usable":             {200, usage(0, 199), ""},
		"access refused":     {403, "", "backup sink returned status 403"},
		"access sign-in":     {302, "", "backup sink returned status 302"},
		"worker down":        {503, "", "backup sink returned status 503"},
		"not the Worker":     {200, "<html>", "invalid JSON in backup sink response"},
		"uploads used up":    {200, usage(0, 200), "daily backup budget exhausted"},
		"writes used up":     {200, usage(39900, 0), "daily backup budget exhausted"},
		"answer without use": {200, "{}", "daily backup budget exhausted"},
	} {
		t.Run(name, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			}))
			defer server.Close()
			t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "dashboard.db"))
			t.Setenv("BACKUP_SINK_URL", server.URL)
			t.Setenv("BACKUP_BEARER_SECRET", "synthetic-test-bearer")
			got := ""
			if err := run([]string{"sink-check"}); err != nil {
				got = sanitize(err, t.Output())
			}
			if got != test.want {
				t.Errorf("sink-check = %q, want %q", got, test.want)
			}
			if len(requests) != 1 || requests[0] != "GET /usage Bearer synthetic-test-bearer" {
				t.Errorf("requests = %v", requests)
			}
		})
	}
}
