package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRecoverHandlerPanic(t *testing.T) {
	for _, mode := range []string{"early", "header", "body", "flush"} {
		t.Run(mode, func(t *testing.T) {
			var log bytes.Buffer
			s := &Server{log: slog.New(slog.NewTextHandler(&log, nil))}
			w := httptest.NewRecorder()
			s.withRecover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "header":
					w.WriteHeader(202)
				case "body":
					_, _ = w.Write([]byte("started"))
				case "flush":
					if err := http.NewResponseController(w).Flush(); err != nil {
						t.Fatal(err)
					}
				}
				panic("boom")
			})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			if !strings.Contains(log.String(), "server_test.go:") {
				t.Error("missing panic location")
			}
			if mode == "early" {
				if w.Code != 500 || !strings.Contains(w.Body.String(), "Operation failed") {
					t.Errorf("response %d %s", w.Code, w.Body)
				}
			} else if w.Body.String() != map[string]string{"body": "started"}[mode] {
				t.Errorf("unexpected body %q", w.Body)
			}
		})
	}
}
