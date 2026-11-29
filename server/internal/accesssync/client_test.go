package accesssync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"officerdashboard/internal/accesssync/accessfake"
)

func fakeClient(t *testing.T) (*accessfake.Fake, *Client) {
	tok := secretToken()
	f := accessfake.New(testAccount, testGroup, tok)
	t.Cleanup(f.Close)
	c := NewClient(Config{Token: tok, AccountID: testAccount, GroupID: testGroup})
	c.BaseURL = f.URL
	return f, c
}

// The request shapes come from the Cloudflare reference (URLs beside each method in client.go).
func TestClientRequestShapes(t *testing.T) {
	f, c := fakeClient(t)
	ctx := context.Background()
	g, err := c.GetGroup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PutGroup(ctx, g.WithInclude(g.Change([]string{"a@x.org"}, nil))); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RevokeUser(ctx, "gone@x.org"); err != nil {
		t.Fatal(err)
	}
	if info, err := c.VerifyToken(ctx); err != nil || info.Status != "active" || info.Endpoint != "account" {
		t.Fatalf("verify = %+v, %v", info, err)
	}
	calls := f.Calls()
	want := []struct{ method, path string }{
		{"GET", "/accounts/" + testAccount + "/access/groups/" + testGroup},
		{"PUT", "/accounts/" + testAccount + "/access/groups/" + testGroup},
		{"POST", "/accounts/" + testAccount + "/access/organizations/revoke_user"},
		{"GET", "/accounts/" + testAccount + "/tokens/verify"},
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %+v", calls)
	}
	for i, w := range want {
		if calls[i].Method != w.method || calls[i].Path != w.path {
			t.Errorf("call %d = %s %s, want %s %s", i, calls[i].Method, calls[i].Path, w.method, w.path)
		}
	}
	var revoke map[string]any
	if json.Unmarshal(calls[2].Body, &revoke) != nil || len(revoke) != 1 || revoke["email"] != "gone@x.org" {
		t.Errorf("revoke body = %s, want only the email", calls[2].Body)
	}
	if !strings.Contains(string(calls[1].Body), `{"email":{"email":"a@x.org"}}`) {
		t.Errorf("put body = %s", calls[1].Body)
	}
}

func TestReadOnlyClientSendsOnlyGets(t *testing.T) {
	f, c := fakeClient(t)
	c.ReadOnly = true
	g, err := c.GetGroup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PutGroup(context.Background(), g.Raw); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("put = %v", err)
	}
	if _, err := c.RevokeUser(context.Background(), "a@x.org"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("revoke = %v", err)
	}
	for _, call := range f.Calls() {
		if call.Method != "GET" {
			t.Fatalf("a read-only client sent %s", call.Method)
		}
	}
}

func TestUserOwnedTokenVerifiesThroughTheUserCall(t *testing.T) {
	f, c := fakeClient(t)
	f.UserTokenOnly, f.TokenExpires = true, "2027-01-01T00:00:00Z"
	info, err := c.VerifyToken(context.Background())
	if err != nil || info.Endpoint != "user" || info.ExpiresOn == nil || info.ExpiresOn.Year() != 2027 {
		t.Fatalf("verify = %+v, %v", info, err)
	}
}

func TestClientErrorsNameTheStatusAndNothingElse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("case") {
		default:
			w.WriteHeader(403)
			w.Write([]byte(`{"success":false,"errors":[{"message":"token secret-echo for jo@x.org"}]}`))
		}
	}))
	defer srv.Close()
	tok := secretToken()
	c := NewClient(Config{Token: tok, AccountID: testAccount, GroupID: testGroup})
	c.BaseURL = srv.URL
	_, err := c.GetGroup(context.Background())
	if err == nil || err.Error() != "Cloudflare Access group read: HTTP 403" {
		t.Fatalf("err = %v", err)
	}
	c.BaseURL = "http://127.0.0.1:1/" + tok
	_, err = c.RevokeUser(context.Background(), "jo@x.org")
	if err == nil || strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), "jo@x.org") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("err = %v", err)
	}
	// A 2xx that doesn't say success, or names another group, is an error too.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"result":{"id":"aaaaaaaa-0000-4000-8000-000000000009","name":"Officers","include":[]}}`))
	}))
	defer other.Close()
	c.BaseURL = other.URL
	if _, err := c.GetGroup(context.Background()); err == nil || statusOf(err) != 200 {
		t.Fatalf("another group's answer was accepted: %v", err)
	}
}
