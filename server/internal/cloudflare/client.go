// Package cloudflare integrates the account's GraphQL analytics and membership D1.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

var ErrNotConnected = errors.New("Cloudflare is not connected")

// ErrRejected means Cloudflare definitively refused an operation (not a transport ambiguity).
var ErrRejected = errors.New("Cloudflare rejected the operation")

// ErrUnreadable means Cloudflare answered with something that can't be read, however often it is
// asked: too much of it, or rows that aren't what they should be.
var ErrUnreadable = errors.New("the answer from Cloudflare can't be read")

// mostAnswer bounds an answer's size.
const mostAnswer = 16 << 20

// RejectedError is an ErrRejected with what Cloudflare said, for the officer who asked. Error()
// leaves the detail out, so stored sync errors and logs read as before.
type RejectedError struct {
	what string
	// Detail is Cloudflare's own message ("" when it gave none).
	Detail string
}

func (e *RejectedError) Error() string { return ErrRejected.Error() + ": " + e.what }
func (e *RejectedError) Unwrap() error { return ErrRejected }

// ByCheck: D1 ran a statement and a rule or a trigger of the database itself stopped it.
func ByCheck(err error) bool {
	e, ok := errors.AsType[*RejectedError](err)
	return ok && strings.Contains(e.Detail, "SQLITE_CONSTRAINT")
}

// apiErrors is the errors list of a Cloudflare API answer.
type apiErrors []struct {
	Message string `json:"message"`
}

func (a apiErrors) detail() string {
	if len(a) == 0 {
		return ""
	}
	runes := []rune(strings.TrimSpace(a[0].Message))
	return string(runes[:min(len(runes), 300)])
}

type Config struct{ Token, AccountID, ZoneID, DatabaseID string }

func FromEnv(get func(string) string) Config {
	return Config{get("CLOUDFLARE_API_TOKEN"), get("CLOUDFLARE_ACCOUNT_ID"), get("CLOUDFLARE_ZONE_ID"), get("D1_DATABASE_ID")}
}

type Client struct {
	Config  Config
	HTTP    *http.Client
	BaseURL string
	Log     *slog.Logger
}

func New(cfg Config) *Client {
	return &Client{Config: cfg, HTTP: &http.Client{Timeout: 30 * time.Second}, BaseURL: "https://api.cloudflare.com/client/v4"}
}
func (c *Client) D1Connected() bool {
	return c != nil && c.Config.Token != "" && c.Config.AccountID != "" && c.Config.DatabaseID != ""
}
func (c *Client) AnalyticsConnected() bool {
	return c != nil && c.Config.Token != "" && c.Config.AccountID != ""
}
func (c *Client) post(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Config.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return errors.New("Cloudflare request failed")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		// 408 is a timeout, not an answer: what was asked may still run.
		if res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != http.StatusRequestTimeout {
			var body struct {
				Errors apiErrors `json:"errors"`
			}
			_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body)
			return &RejectedError{what: fmt.Sprintf("HTTP %d", res.StatusCode), Detail: body.Errors.detail()}
		}
		return fmt.Errorf("Cloudflare returned HTTP %d", res.StatusCode)
	}
	answer := &io.LimitedReader{R: res.Body, N: mostAnswer}
	if err = json.NewDecoder(answer).Decode(out); err != nil {
		// Not complete at the limit. Asking for more could wait for a stalled connection.
		if errors.Is(err, io.ErrUnexpectedEOF) && answer.N == 0 {
			return ErrUnreadable
		}
		return errors.New("Cloudflare returned an invalid response")
	}
	return nil
}

type Result struct {
	Success bool              `json:"success"`
	Results []json.RawMessage `json:"results"`
	Meta    struct {
		Changes int `json:"changes"`
	} `json:"meta"`
}

func (c *Client) Query(ctx context.Context, sql string, params ...any) ([]Result, error) {
	if params == nil {
		params = []any{}
	}
	return c.d1(ctx, Statement{SQL: sql, Params: params})
}

// Statement is one statement of a Batch.
type Statement struct {
	SQL    string `json:"sql"`
	Params []any  `json:"params"`
}

// Batch runs statements in order in one request. Cloudflare documents a batch as one
// transaction for Workers but not for this API, so a caller must not assume a failed batch
// changed nothing: it reads the rows back (see DeleteMember).
func (c *Client) Batch(ctx context.Context, statements []Statement) ([]Result, error) {
	return c.d1(ctx, batchBody(statements))
}

func batchBody(statements []Statement) map[string]any { return map[string]any{"batch": statements} }

func (c *Client) d1(ctx context.Context, body any) ([]Result, error) {
	if !c.D1Connected() {
		return nil, ErrNotConnected
	}
	var out struct {
		Success bool      `json:"success"`
		Result  []Result  `json:"result"`
		Errors  apiErrors `json:"errors"`
	}
	err := c.post(ctx, "/accounts/"+url.PathEscape(c.Config.AccountID)+"/d1/database/"+url.PathEscape(c.Config.DatabaseID)+"/query", body, &out)
	if err != nil {
		return nil, err
	}
	if !out.Success || len(out.Result) == 0 {
		return nil, &RejectedError{what: "D1 query failed", Detail: out.Errors.detail()}
	}
	for _, r := range out.Result {
		if !r.Success {
			return nil, &RejectedError{what: "D1 statement failed", Detail: out.Errors.detail()}
		}
	}
	return out.Result, nil
}

// Person mirrors the source schema exactly; nullable source columns stay nullable.
type Person struct {
	ID             string  `json:"person_id"`
	UWEmail        *string `json:"uw_email"`
	FirstName      string  `json:"first_name"`
	LastName       string  `json:"last_name"`
	PreferredName  *string `json:"preferred_name"`
	Major          *string `json:"major"`
	GradYear       *string `json:"grad_year"`
	Pronouns       *string `json:"pronouns"`
	Demographics   *string `json:"demographics"`
	CSEmail        *string `json:"cs_email"`
	JoinDate       string  `json:"join_date"`
	Campus         *string `json:"campus"`
	PersonalEmail  *string `json:"personal_email"`
	Agreement      int     `json:"agreed_to_membership_agreement"`
	HasBeenOfficer int     `json:"has_been_cseed_officer"`
}

// Majors reads the stored text of a major, which can hold several: docs/api.md, "Several majors".
func Majors(text string) []string {
	var out []string
	for major := range strings.SplitSeq(text, ",") {
		major = strings.TrimSpace(major)
		if major != "" && !slices.ContainsFunc(out, func(m string) bool { return strings.EqualFold(m, major) }) {
			out = append(out, major)
		}
	}
	return out
}

type Submission struct {
	ID         string `json:"submission_id"`
	PersonID   string `json:"person_id"`
	Payload    string `json:"payload_json"`
	ReceivedAt string `json:"received_at"`
}

// Pull pages by primary key: no offset scans and no API result-size truncation.
func (c *Client) Pull(ctx context.Context) ([]Person, []Submission, error) {
	people := []Person{}
	submissions := []Submission{}
	for _, table := range []string{"People", "Membership_submissions"} {
		key := "person_id"
		if table != "People" {
			key = "submission_id"
		}
		cursor := ""
		for {
			res, err := c.Query(ctx, "SELECT * FROM "+table+" WHERE "+key+" > ? ORDER BY "+key+" LIMIT 250", cursor)
			if err != nil {
				return nil, nil, err
			}
			rows := res[0].Results
			for _, raw := range rows {
				if table == "People" {
					var p Person
					if err = json.Unmarshal(raw, &p); err != nil {
						return nil, nil, err
					}
					if p.ID <= cursor {
						return nil, nil, errors.New("D1 returned unordered people")
					}
					cursor = p.ID
					people = append(people, p)
				} else {
					var s Submission
					if err = json.Unmarshal(raw, &s); err != nil {
						return nil, nil, err
					}
					if s.ID <= cursor {
						return nil, nil, errors.New("D1 returned unordered submissions")
					}
					cursor = s.ID
					submissions = append(submissions, s)
				}
			}
			if len(rows) < 250 {
				break
			}
		}
	}
	// A signup can appear between primary-key pages. Fetch missing parents before
	// replacing the local mirror, rather than failing the complete pull's FK check.
	known := map[string]bool{}
	for _, p := range people {
		known[p.ID] = true
	}
	for _, submission := range submissions {
		if known[submission.PersonID] {
			continue
		}
		res, err := c.Query(ctx, "SELECT * FROM People WHERE person_id=?", submission.PersonID)
		if err != nil {
			return nil, nil, err
		}
		if len(res[0].Results) != 1 {
			return nil, nil, errors.New("D1 submission parent missing; retry sync")
		}
		var p Person
		if err = json.Unmarshal(res[0].Results[0], &p); err != nil {
			return nil, nil, err
		}
		if p.ID != submission.PersonID {
			return nil, nil, errors.New("D1 returned mismatched submission parent")
		}
		people = append(people, p)
		known[p.ID] = true
	}
	return people, submissions, nil
}

// GraphQLError retains diagnostic details for server logs, never user-facing errors.
type GraphQLError struct {
	Message    string `json:"message"`
	Path       []any  `json:"path"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

type GraphQLErrors []GraphQLError

func (e GraphQLErrors) Error() string {
	return "Cloudflare analytics query failed (check token permissions and dataset access)"
}

// GraphQL returns the scoped dataset without exposing credentials or raw API errors.
func (c *Client) GraphQL(ctx context.Context, query string, variables map[string]any) (json.RawMessage, error) {
	if !c.AnalyticsConnected() {
		return nil, ErrNotConnected
	}
	var out struct {
		Data   json.RawMessage `json:"data"`
		Errors GraphQLErrors   `json:"errors"`
	}
	if err := c.post(ctx, "/graphql", map[string]any{"query": query, "variables": variables}, &out); err != nil {
		return nil, err
	}
	if len(out.Errors) > 0 {
		log := c.Log
		if log == nil {
			log = slog.Default()
		}
		for _, detail := range out.Errors {
			log.Warn("Cloudflare GraphQL error", "message", detail.Message, "path", detail.Path, "code", detail.Extensions.Code)
		}
		return nil, out.Errors
	}
	if len(out.Data) == 0 || string(out.Data) == "null" {
		return nil, errors.New("Cloudflare analytics query failed (check token permissions and dataset access)")
	}
	return out.Data, nil
}

// AnalyticsConnectedFor gates zone datasets separately from account datasets.
func (c *Client) AnalyticsConnectedFor(kind string) bool {
	return c.AnalyticsConnected() && (kind != "traffic-security" || c.Config.ZoneID != "")
}
