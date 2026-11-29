// Package accessfake is a fake of the four Cloudflare Access endpoints the officer access
// sync calls (group get and put, revoke_user, token verify), for tests and dev builds. It
// keeps the group as raw JSON, exactly as written, and can be told to fail in the ways the
// sync must survive. It is separate from internal/setup's cffake on purpose: the two clients
// share nothing.
package accessfake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Call is one request the fake received.
type Call struct {
	Method, Path, Auth string
	Body               []byte
}

// Failure makes the next matching requests fail.
type Failure struct {
	Op         string // "get", "put", "revoke", "verify"
	Status     int    // HTTP status; 0 with Hang means no answer
	RetryAfter int    // seconds, for 429
	Times      int    // how many requests to fail; 0 = 1
	// ApplyThenFail applies a PUT first, then answers Status (or drops the connection when
	// Status is 0): a write that landed but couldn't be confirmed.
	ApplyThenFail bool
	// Email limits a revoke failure to one address.
	Email string
}

// Fake is an httptest server that plays Cloudflare.
type Fake struct {
	*httptest.Server
	AccountID, GroupID, Token string

	mu       sync.Mutex
	group    []byte
	calls    []Call
	revoked  []string
	failures []*Failure
	clock    int
	inFlight int
	maxInFl  int
	// BeforePut runs just before a PUT is applied, with the lock released: a hand edit made
	// while the sync's write is in flight (the window no read can close: no ETag).
	BeforePut func(f *Fake)
	// AfterGet runs after the n-th group GET has been answered (n counts from 1), with the lock
	// released: a hand edit made between the sync's planning read and its write.
	AfterGet func(f *Fake, n int)
	gets     int
	// DropOnPut names a top-level field the fake silently drops when it stores a PUT
	// (a PUT that clears an omitted or unknown field).
	DropOnPut string
	// NoUpdatedAt leaves updated_at out of every answer.
	NoUpdatedAt bool
	// TokenExpires is the verify call's expires_on ("" for none).
	TokenExpires string
	// UserTokenOnly makes the account verify call answer 401, as for a user-owned token.
	UserTokenOnly bool
	// RevokeResult is the boolean revoke_user answers (default true).
	RevokeResult *bool
	// Delay holds every answer this long (for the concurrency test).
	Delay time.Duration
}

// New starts a fake holding an empty group.
func New(accountID, groupID, token string) *Fake {
	f := &Fake{AccountID: accountID, GroupID: groupID, Token: token}
	f.group = []byte(fmt.Sprintf(`{"id":%q,"name":"Officers (dashboard)","include":[],"exclude":[],"require":[],"is_default":false,"created_at":"2026-11-01T00:00:00Z","updated_at":"2026-11-01T00:00:00Z"}`, groupID))
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// SetGroup replaces the stored group JSON (a hand edit, or a starting state).
func (f *Fake) SetGroup(raw string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.group = []byte(raw)
}

// Group is the stored group JSON.
func (f *Fake) Group() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.group...)
}

// Emails lists the plain email rules in the stored group, in order.
func (f *Fake) Emails() []string {
	var g struct {
		Include []map[string]json.RawMessage `json:"include"`
	}
	_ = json.Unmarshal(f.Group(), &g)
	out := []string{}
	for _, r := range g.Include {
		var e struct {
			Email string `json:"email"`
		}
		if raw, ok := r["email"]; ok && len(r) == 1 && json.Unmarshal(raw, &e) == nil {
			out = append(out, e.Email)
		}
	}
	return out
}

// HandAdd and HandRemove edit the stored group's include list as a person in the Cloudflare
// dashboard would, bumping updated_at.
func (f *Fake) HandAdd(rule string) {
	f.editInclude(func(in []json.RawMessage) []json.RawMessage { return append(in, json.RawMessage(rule)) })
}
func (f *Fake) HandRemove(email string) {
	f.editInclude(func(in []json.RawMessage) []json.RawMessage {
		out := in[:0]
		for _, r := range in {
			if !bytes.Contains(r, []byte(strconv.Quote(email))) {
				out = append(out, r)
			}
		}
		return out
	})
}

func (f *Fake) editInclude(fn func([]json.RawMessage) []json.RawMessage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var g map[string]json.RawMessage
	_ = json.Unmarshal(f.group, &g)
	var in []json.RawMessage
	_ = json.Unmarshal(g["include"], &in)
	g["include"], _ = json.Marshal(fn(in))
	f.clock++
	if _, ok := g["updated_at"]; ok {
		g["updated_at"], _ = json.Marshal(fmt.Sprintf("2026-12-01T00:00:%02dZ", f.clock%60))
	}
	f.group, _ = json.Marshal(g)
}

// Fail queues a failure.
func (f *Fake) Fail(x Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x.Times == 0 {
		x.Times = 1
	}
	f.failures = append(f.failures, &x)
}

// Calls lists every request received, in order.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

// Revoked lists the emails revoke_user succeeded for, in order.
func (f *Fake) Revoked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.revoked...)
}

// MaxInFlight is the most requests the fake ever served at once.
func (f *Fake) MaxInFlight() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maxInFl
}

// Reset forgets the recorded calls.
func (f *Fake) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls, f.revoked = nil, nil
}

func (f *Fake) takeFailure(op, email string) *Failure {
	for i, x := range f.failures {
		if x.Op == op && (x.Email == "" || x.Email == email) {
			x.Times--
			if x.Times <= 0 {
				f.failures = append(f.failures[:i], f.failures[i+1:]...)
			}
			return x
		}
	}
	return nil
}

func envelope(result string) []byte {
	return []byte(`{"success":true,"errors":[],"messages":[],"result":` + result + `}`)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, Call{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body})
	f.inFlight++
	if f.inFlight > f.maxInFl {
		f.maxInFl = f.inFlight
	}
	delay := f.Delay
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.inFlight--; f.mu.Unlock() }()
	if delay > 0 {
		time.Sleep(delay)
	}
	if r.Header.Get("Authorization") != "Bearer "+f.Token {
		http.Error(w, `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`, 401)
		return
	}
	group := "/accounts/" + f.AccountID + "/access/groups/" + f.GroupID
	switch {
	case r.URL.Path == group && r.Method == http.MethodGet:
		f.mu.Lock()
		x := f.takeFailure("get", "")
		raw := f.answerGroup()
		f.mu.Unlock()
		if f.fail(w, x) {
			return
		}
		w.Write(envelope(string(raw)))
		f.mu.Lock()
		f.gets++
		n, after := f.gets, f.AfterGet
		f.mu.Unlock()
		if after != nil {
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			after(f, n)
		}
	case r.URL.Path == group && r.Method == http.MethodPut:
		f.mu.Lock()
		x := f.takeFailure("put", "")
		before := f.BeforePut
		f.mu.Unlock()
		if x != nil && !x.ApplyThenFail {
			f.fail(w, x)
			return
		}
		if before != nil {
			before(f)
		}
		var check map[string]json.RawMessage
		if json.Unmarshal(body, &check) != nil || check["name"] == nil || check["include"] == nil {
			http.Error(w, `{"success":false,"errors":[{"code":12130,"message":"name and include are required"}]}`, 400)
			return
		}
		f.mu.Lock()
		f.store(body)
		raw := f.answerGroup()
		f.mu.Unlock()
		if x != nil {
			f.fail(w, x)
			return
		}
		w.Write(envelope(string(raw)))
	case r.URL.Path == "/accounts/"+f.AccountID+"/access/organizations/revoke_user" && r.Method == http.MethodPost:
		var b struct {
			Email string `json:"email"`
		}
		_ = json.Unmarshal(body, &b)
		f.mu.Lock()
		x := f.takeFailure("revoke", b.Email)
		result := true
		if f.RevokeResult != nil {
			result = *f.RevokeResult
		}
		f.mu.Unlock()
		if f.fail(w, x) {
			return
		}
		f.mu.Lock()
		f.revoked = append(f.revoked, b.Email)
		f.mu.Unlock()
		fmt.Fprintf(w, `{"result":%t,"success":true}`, result)
	case (r.URL.Path == "/accounts/"+f.AccountID+"/tokens/verify" || r.URL.Path == "/user/tokens/verify") && r.Method == http.MethodGet:
		f.mu.Lock()
		x := f.takeFailure("verify", "")
		userOnly, exp := f.UserTokenOnly, f.TokenExpires
		f.mu.Unlock()
		if f.fail(w, x) {
			return
		}
		if userOnly && strings.HasPrefix(r.URL.Path, "/accounts/") {
			http.Error(w, `{"success":false,"errors":[{"code":1000,"message":"Invalid API Token"}]}`, 401)
			return
		}
		res := `{"id":"` + strings.Repeat("0f", 16) + `","status":"active"`
		if exp != "" {
			res += `,"expires_on":"` + exp + `"`
		}
		w.Write(envelope(res + "}"))
	default:
		http.Error(w, `{"success":false,"errors":[{"code":7003,"message":"Could not route"}]}`, 404)
	}
}

// fail answers a queued failure; it reports whether it did.
func (f *Fake) fail(w http.ResponseWriter, x *Failure) bool {
	if x == nil {
		return false
	}
	if x.Status == 0 {
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				conn.Close()
				return true
			}
		}
		x.Status = 502
	}
	if x.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(x.RetryAfter))
	}
	w.WriteHeader(x.Status)
	fmt.Fprintf(w, `{"success":false,"errors":[{"code":%d,"message":"fake failure"}],"messages":[],"result":null}`, x.Status)
	return true
}

// store keeps a PUT body as the group: byte for byte, except a new updated_at and an
// optional dropped field. Callers hold f.mu.
func (f *Fake) store(body []byte) {
	f.clock++
	stamp := fmt.Sprintf("2026-12-02T00:00:%02dZ", f.clock%60)
	var check map[string]json.RawMessage
	_ = json.Unmarshal(body, &check)
	if _, ok := check["updated_at"]; ok || f.DropOnPut != "" {
		if _, ok := check["updated_at"]; ok {
			check["updated_at"], _ = json.Marshal(stamp)
		}
		if f.DropOnPut != "" {
			delete(check, f.DropOnPut)
		}
		// Re-encoding sorts keys, but keeps every value's bytes (RawMessage).
		body, _ = json.Marshal(check)
	}
	f.group = append([]byte(nil), body...)
}

func (f *Fake) answerGroup() []byte {
	if !f.NoUpdatedAt {
		return f.group
	}
	var g map[string]json.RawMessage
	_ = json.Unmarshal(f.group, &g)
	delete(g, "updated_at")
	raw, _ := json.Marshal(g)
	return raw
}
