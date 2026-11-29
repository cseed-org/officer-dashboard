// Package accesssync keeps one Cloudflare Access group, the dashboard's own (named by
// CLOUDFLARE_ACCESS_SYNC_GROUP_ID), in step with the officers in the database: every active
// account with an access email, and every pending, unexpired invite with one. It touches no
// other group and no rule it did not add, verifies every write, and pauses on anything it
// does not expect. Nothing in this package runs unless the club configured it (Config).
//
// This client is separate from internal/cloudflare (analytics and D1, CLOUDFLARE_API_TOKEN)
// and from the setup tool's clients: it carries its own token and talks to four endpoints only.
package accesssync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is Cloudflare's API v4 root.
const DefaultBaseURL = "https://api.cloudflare.com/client/v4"

// MaxRetryAfter caps how long a 429's Retry-After may make the sync wait.
const MaxRetryAfter = time.Hour

// Client calls the four Access endpoints the sync uses. Its errors never carry the token,
// a request or response body, an email or a URL: an operation name and an HTTP status only.
type Client struct {
	token, accountID, groupID string
	BaseURL                   string
	HTTP                      *http.Client
	// ReadOnly refuses, before sending, every request that is not a GET (access-sync plan).
	ReadOnly bool
}

// NewClient builds a client for one account and one group.
func NewClient(cfg Config) *Client {
	return &Client{token: cfg.Token, accountID: cfg.AccountID, groupID: cfg.GroupID, BaseURL: DefaultBaseURL, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// GroupID is the configured group's ID.
func (c *Client) GroupID() string { return c.groupID }

// APIError is a failed call. Status 0 means no HTTP answer (network error or timeout).
type APIError struct {
	Op         string
	Status     int
	RetryAfter time.Duration
	// Reason is a fixed phrase chosen by this package, never text from Cloudflare.
	Reason string
}

func (e *APIError) Error() string {
	msg := "Cloudflare Access " + e.Op
	switch {
	case e.Status == 0 && e.Reason == "":
		msg += ": no answer (network error or timeout)"
	case e.Status != 0:
		msg += ": HTTP " + strconv.Itoa(e.Status)
	}
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	return msg
}

// ErrReadOnly is returned when a ReadOnly client is asked to write.
var ErrReadOnly = errors.New("access sync client is read-only: only GET requests are allowed")

func (c *Client) groupPath() string {
	return "/accounts/" + url.PathEscape(c.accountID) + "/access/groups/" + url.PathEscape(c.groupID)
}

// envelope is Cloudflare's v4 response wrapper. errors and messages are read but never
// copied into an error (they may quote the request).
type envelope struct {
	Success *bool           `json:"success"`
	Result  json.RawMessage `json:"result"`
}

const maxResponse = 4 << 20

// do sends one request and returns the envelope's result.
func (c *Client) do(ctx context.Context, op, method, path string, body []byte) (json.RawMessage, error) {
	if c.ReadOnly && method != http.MethodGet {
		return nil, ErrReadOnly
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, rd)
	if err != nil {
		return nil, &APIError{Op: op, Reason: "could not build the request"}
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		// The *url.Error names the URL; keep none of it.
		return nil, &APIError{Op: op}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return nil, &APIError{Op: op, Status: res.StatusCode, Reason: "the answer was cut off"}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		e := &APIError{Op: op, Status: res.StatusCode}
		if res.StatusCode == http.StatusTooManyRequests {
			// "The number of seconds, rounded up, until more capacity is available."
			// https://developers.cloudflare.com/fundamentals/api/reference/limits/
			if n, err := strconv.Atoi(strings.TrimSpace(res.Header.Get("Retry-After"))); err == nil && n > 0 {
				e.RetryAfter = time.Duration(n) * time.Second
				if e.RetryAfter > MaxRetryAfter {
					e.RetryAfter = MaxRetryAfter // a huge value would stall the sync until a restart (F-12)
				}
			}
		}
		return nil, e
	}
	if len(raw) > maxResponse {
		return nil, &APIError{Op: op, Status: res.StatusCode, Reason: "the answer was too large"}
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, &APIError{Op: op, Status: res.StatusCode, Reason: "the answer was not JSON"}
	}
	if env.Success == nil || !*env.Success {
		return nil, &APIError{Op: op, Status: res.StatusCode, Reason: "the answer did not say success"}
	}
	return env.Result, nil
}

// GetGroup reads the configured group.
//
//	GET /accounts/{account_id}/access/groups/{group_id}
//	https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/groups/methods/get/
func (c *Client) GetGroup(ctx context.Context) (*Group, error) {
	result, err := c.do(ctx, "group read", http.MethodGet, c.groupPath(), nil)
	if err != nil {
		return nil, err
	}
	g, err := ParseGroup(result)
	if err != nil {
		return nil, &APIError{Op: "group read", Status: 200, Reason: err.Error()}
	}
	if g.ID != "" && g.ID != c.groupID {
		return nil, &APIError{Op: "group read", Status: 200, Reason: "the answer named a different group"}
	}
	return g, nil
}

// PutGroup replaces the configured group with body (built by Group.WithInclude). The
// answer is not trusted as the result: the caller reads the group again to verify.
//
//	PUT /accounts/{account_id}/access/groups/{group_id}   body: the group, name and include required
//	https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/groups/methods/update/
func (c *Client) PutGroup(ctx context.Context, body []byte) error {
	_, err := c.do(ctx, "group write", http.MethodPut, c.groupPath(), body)
	return err
}

// RevokeUser ends an email's Access sessions in every application of the account. It
// reports Cloudflare's boolean result (documented, meaning unstated; false is kept in the audit).
//
//	POST /accounts/{account_id}/access/organizations/revoke_user   body: {"email": "..."}
//	https://developers.cloudflare.com/api/resources/zero_trust/subresources/organizations/methods/revoke_users/
func (c *Client) RevokeUser(ctx context.Context, email string) (bool, error) {
	body, _ := json.Marshal(map[string]string{"email": email})
	result, err := c.do(ctx, "session revoke", http.MethodPost, "/accounts/"+url.PathEscape(c.accountID)+"/access/organizations/revoke_user", body)
	if err != nil {
		return false, err
	}
	var ok bool
	if json.Unmarshal(result, &ok) != nil {
		return false, nil
	}
	return ok, nil
}

// TokenInfo is a token verify result.
type TokenInfo struct {
	Status    string     // active | disabled | expired
	ExpiresOn *time.Time // nil when the token has no expiry
	Endpoint  string     // "account" or "user": which verify call answered
}

// VerifyToken checks the token. An account-owned token answers the account call, a
// user-owned one the user call; the account call is tried first.
//
//	GET /accounts/{account_id}/tokens/verify
//	https://developers.cloudflare.com/api/resources/accounts/subresources/tokens/methods/verify/
//	GET /user/tokens/verify
//	https://developers.cloudflare.com/api/resources/user/subresources/tokens/methods/verify/
func (c *Client) VerifyToken(ctx context.Context) (TokenInfo, error) {
	type result struct {
		Status    string `json:"status"`
		ExpiresOn string `json:"expires_on"`
	}
	try := func(endpoint, path string) (TokenInfo, error) {
		raw, err := c.do(ctx, "token verify", http.MethodGet, path, nil)
		if err != nil {
			return TokenInfo{}, err
		}
		var r result
		if json.Unmarshal(raw, &r) != nil || r.Status == "" {
			return TokenInfo{}, &APIError{Op: "token verify", Status: 200, Reason: "the answer had no status"}
		}
		info := TokenInfo{Status: r.Status, Endpoint: endpoint}
		if r.ExpiresOn != "" {
			if t, err := time.Parse(time.RFC3339, r.ExpiresOn); err == nil {
				info.ExpiresOn = &t
			}
		}
		return info, nil
	}
	info, err := try("account", "/accounts/"+url.PathEscape(c.accountID)+"/tokens/verify")
	var ae *APIError
	if errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500 && ae.Status != http.StatusTooManyRequests {
		return try("user", "/user/tokens/verify")
	}
	return info, err
}

// Status classes the worker acts on.
func statusOf(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return -1
}

func retryAfter(err error) time.Duration {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.RetryAfter
	}
	return 0
}
