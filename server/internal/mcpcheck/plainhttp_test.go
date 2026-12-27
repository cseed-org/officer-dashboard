package mcpcheck

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"officerdashboard/internal/api"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPlainHTTPIsRedirectedOrRefused(t *testing.T) {
	for _, tc := range []struct {
		name, location, body string
		status               int
		want                 Status
	}{
		{"redirected", "https://officers.example.org/mcp", "", 301, Pass},
		{"refused by the dashboard", "", "", 400, Pass},
		{"forbidden", "", "", 403, Pass},
		{"blocked by a WAF rule", "", "Sorry, you have been blocked", 403, Pass},
		{"challenged", "", "<title>Just a moment...</title>", 403, Fail},
		{"redirected elsewhere", "https://other.example.org/mcp", "", 301, Fail},
		{"redirected to http", "http://officers.example.org/mcp", "", 301, Fail},
		{"served", "", "", 405, Fail},
		{"no answer", "", "", 0, Info},
	} {
		hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Scheme != "http" {
				return &http.Response{StatusCode: 404, Header: http.Header{}, Body: http.NoBody}, nil
			}
			if r.URL.String() != "http://officers.example.org/mcp" || r.Header.Get("Authorization")+r.Header.Get("CF-Access-Client-Secret") != "" {
				t.Errorf("%s: sent %s %v", tc.name, r.URL, r.Header)
			}
			if tc.status == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			h := http.Header{}
			if tc.location != "" {
				h.Set("Location", tc.location)
			}
			if tc.body != "" {
				h.Set("Server", "cloudflare")
			}
			return &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		res, err := Run(context.Background(), Options{URL: "https://officers.example.org", Client: hc, AccessClientID: testClientID, AccessClientSecret: testClientSecret})
		if err != nil {
			t.Fatal(err)
		}
		r := find(res, "GET http://officers.example.org/mcp")
		if r.Status != tc.want || (tc.want == Fail && tc.body == "") != strings.Contains(r.Hint, "step 9") {
			t.Errorf("%s: %+v", tc.name, r)
		}
	}
}

// An https call that the dashboard takes for plain http points at the proxy's header.
func TestWrongForwardedSchemeIsNamed(t *testing.T) {
	loopback := func(c *api.Config) { c.AppURL = "https://officers.example.org" }
	ts := dashboard(t, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("X-Forwarded-Proto", "http")
			next.ServeHTTP(w, r)
		})
	}, loopback)
	secure := httptest.NewTLSServer(ts.Config.Handler)
	t.Cleanup(secure.Close)
	res, out, ok := checkWith(t, Options{URL: secure.URL, Client: secure.Client()})
	for _, name := range []string{"POST /mcp without a token", "POST /oauth/token", "POST /api/ingest/luma"} {
		if r := find(res, name); ok || r.Status != Fail || !strings.Contains(r.Hint, "TRUSTED_PROXIES") || !strings.Contains(r.Hint, "X-Forwarded-Proto") {
			t.Errorf("%s: %+v\n%s", name, r, out)
		}
	}
	// The same answer to an http address is right, so the proxy is not to blame.
	if _, out, ok := check(t, ts.URL, false); ok || strings.Contains(out, "TRUSTED_PROXIES") {
		t.Errorf("checked over http:\n%s", out)
	}
}
