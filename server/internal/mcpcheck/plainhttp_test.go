package mcpcheck

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPlainHTTPIsRedirectedOrRefused(t *testing.T) {
	for _, tc := range []struct {
		name, location string
		status         int
		want           Status
	}{
		{"redirected", "https://officers.example.org/mcp", 301, Pass},
		{"refused by the dashboard", "", 400, Pass},
		{"forbidden", "", 403, Pass},
		{"redirected elsewhere", "https://other.example.org/mcp", 301, Fail},
		{"redirected to http", "http://officers.example.org/mcp", 301, Fail},
		{"served", "", 405, Fail},
		{"no answer", "", 0, Info},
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
			return &http.Response{StatusCode: tc.status, Header: h, Body: http.NoBody}, nil
		})}
		res, err := Run(context.Background(), Options{URL: "https://officers.example.org", Client: hc, AccessClientID: testClientID, AccessClientSecret: testClientSecret})
		if err != nil {
			t.Fatal(err)
		}
		r := find(res, "GET http://officers.example.org/mcp")
		if r.Status != tc.want || (tc.want == Fail) != strings.Contains(r.Hint, "step 9") {
			t.Errorf("%s: %+v", tc.name, r)
		}
	}
}
