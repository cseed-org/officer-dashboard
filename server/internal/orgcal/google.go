// Package orgcal implements Google Calendar v3 for the organization's four calendars.
// OAuth and token sealing are shared with the existing per-officer calendar client.
package orgcal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"officerdashboard/internal/calendar"
)

const Scope = "openid email https://www.googleapis.com/auth/calendar"

type Client struct{ OAuth *calendar.Google }

// HTTPError carries the diagnostic fields of a non-2xx Calendar response.
type HTTPError struct {
	Status  int `json:"-"`
	Message string
	Details []struct {
		Reason   string
		Location string
	} `json:"errors"`
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("org Google calendar: HTTP %d", e.Status)
	for _, d := range e.Details {
		if detail := strings.TrimSpace(d.Reason + " " + d.Location); detail != "" {
			msg += " (" + detail + ")"
		}
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	return msg
}

// ErrAnswerLost means Google accepted a request but the connection failed while its answer
// was read: what it did is unknown here.
var ErrAnswerLost = errors.New("org calendar response lost")

var googleCredential = regexp.MustCompile(`(?i)(?:(?:proxy-)?authorization["']?\s*[:=]\s*[^\r\n]+|(?:bearer|basic)\s+[^\s,;]+|(?:access_token|refresh_token|id_token|client_secret|token)["']?\s*[:=]\s*["']?[^\s&"',;]+)`)

func IsStatus(err error, status int) bool {
	var e *HTTPError
	return errors.As(err, &e) && e.Status == status
}

// IsReason reports a Google error with one of these reasons.
func IsReason(err error, reasons ...string) bool {
	var e *HTTPError
	if !errors.As(err, &e) {
		return false
	}
	for _, d := range e.Details {
		if slices.Contains(reasons, d.Reason) {
			return true
		}
	}
	return false
}
func (c Client) ConsentURL(state, challenge string) string {
	u, _ := url.Parse(c.OAuth.ConsentURL(state, challenge))
	v := u.Query()
	v.Set("scope", Scope)
	u.RawQuery = v.Encode()
	return u.String()
}
func (c Client) Request(ctx context.Context, token, method, path string, body, out any) error {
	return c.Do(ctx, token, method, path, nil, body, out)
}

// Do is Request with extra headers (If-Match).
func (c Client) Do(ctx context.Context, token, method, path string, header map[string]string, body, out any) error {
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.OAuth.APIBase+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	h := c.OAuth.HTTP
	if h == nil {
		h = http.DefaultClient
	}
	res, err := h.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		var response struct{ Error HTTPError }
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&response)
		scrub := func(value string) string {
			value = googleCredential.ReplaceAllString(value, "[redacted]")
			for _, secret := range []string{token, c.OAuth.ClientSecret} {
				if secret != "" {
					value = strings.ReplaceAll(value, secret, "[redacted]")
				}
			}
			return strings.Join(strings.Fields(value), " ")
		}
		out := &response.Error
		out.Status = res.StatusCode
		out.Message = scrub(out.Message)
		for i, d := range out.Details {
			out.Details[i].Reason = scrub(d.Reason)
			out.Details[i].Location = scrub(d.Location)
		}
		// A 401 is a revoked grant, except Google's refusal of a push address
		// ("Unauthorized WebHook callback channel"), which says nothing about the token.
		if res.StatusCode == 401 && (len(out.Details) == 0 || !strings.HasPrefix(out.Details[0].Reason, "push.")) {
			return calendar.ErrGoogleRevoked
		}
		return out
	}
	if out != nil {
		if err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out); err != nil {
			var syntax *json.SyntaxError
			var field *json.UnmarshalTypeError
			if errors.As(err, &syntax) || errors.As(err, &field) {
				return fmt.Errorf("org calendar response: %w", err) // read in full, not understood
			}
			return fmt.Errorf("%w: %w", ErrAnswerLost, err)
		}
	}
	return nil
}
func CalendarPath(id string) string { return "/calendars/" + url.PathEscape(id) }

type Time struct {
	DateTime string `json:"dateTime,omitempty"`
	Date     string `json:"date,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}
type Attendee struct {
	Email          string `json:"email"`
	ResponseStatus string `json:"responseStatus,omitempty"`
	// Self and Organizer are read-only: the calendar owner's own entry, and the organizer's.
	Self      bool `json:"self,omitempty"`
	Organizer bool `json:"organizer,omitempty"`
	// Kept as Google sent them when a guest list is written back (PATCH replaces it).
	DisplayName      string `json:"displayName,omitempty"`
	Optional         bool   `json:"optional,omitempty"`
	Resource         bool   `json:"resource,omitempty"`
	Comment          string `json:"comment,omitempty"`
	AdditionalGuests int    `json:"additionalGuests,omitempty"`
}
type Person struct {
	Email string `json:"email,omitempty"`
	Self  bool   `json:"self,omitempty"`
}
type Reminder struct {
	Method  string `json:"method"`
	Minutes int    `json:"minutes"`
}
type Reminders struct {
	UseDefault bool       `json:"useDefault"`
	Overrides  []Reminder `json:"overrides"`
}
type Event struct {
	ID                string     `json:"id,omitempty"`
	ETag              string     `json:"etag,omitempty"`
	Summary           string     `json:"summary"`
	Description       string     `json:"description"`
	Location          string     `json:"location"`
	Status            string     `json:"status"`
	Start             Time       `json:"start"`
	End               Time       `json:"end"`
	Recurrence        []string   `json:"recurrence"`
	Attendees         []Attendee `json:"attendees"`
	Reminders         Reminders  `json:"reminders"`
	RecurringEventID  string     `json:"recurringEventId,omitempty"`
	OriginalStartTime *Time      `json:"originalStartTime,omitempty"`
	// Guest permissions. Google's defaults let guests invite others; the dashboard owns
	// the guest list, so it sends false explicitly.
	GuestsCanModify       *bool   `json:"guestsCanModify,omitempty"`
	GuestsCanInviteOthers *bool   `json:"guestsCanInviteOthers,omitempty"`
	Organizer             *Person `json:"organizer,omitempty"`
	EventType             string  `json:"eventType,omitempty"`
}
type EventPage struct {
	Items         []Event `json:"items"`
	NextPageToken string  `json:"nextPageToken"`
	NextSyncToken string  `json:"nextSyncToken"`
}

func (c Client) Events(ctx context.Context, token, calID, syncToken string) ([]Event, string, error) {
	all := []Event{}
	page := ""
	for {
		v := url.Values{"showDeleted": {"true"}, "maxResults": {"2500"}, "singleEvents": {"false"}}
		if syncToken != "" {
			v.Set("syncToken", syncToken)
		}
		if page != "" {
			v.Set("pageToken", page)
		}
		var out EventPage
		if err := c.Request(ctx, token, "GET", CalendarPath(calID)+"/events?"+v.Encode(), nil, &out); err != nil {
			return nil, "", err
		}
		all = append(all, out.Items...)
		if out.NextPageToken == "" {
			return all, out.NextSyncToken, nil
		}
		page = out.NextPageToken
	}
}

// SendUpdates values: "all" emails every guest; "none" only changes calendars that accept
// the change silently. The dashboard always sends one explicitly (Google's default is
// externalOnly).
const (
	SendAll  = "all"
	SendNone = "none"
)

func eventPath(calID, id string) string { return CalendarPath(calID) + "/events/" + url.PathEscape(id) }

// Get reads one event. A deleted event reads as status "cancelled" or 404/410.
func (c Client) Get(ctx context.Context, token, calID, id string) (Event, error) {
	var out Event
	err := c.Request(ctx, token, "GET", eventPath(calID, id), nil, &out)
	return out, err
}

// Insert creates e with its id (a deterministic id makes a repeated insert a 409).
func (c Client) Insert(ctx context.Context, token, calID string, e Event, send string) (Event, error) {
	var out Event
	err := c.Request(ctx, token, "POST", CalendarPath(calID)+"/events?sendUpdates="+send, e, &out)
	if out.ID == "" {
		out.ID = e.ID
	}
	return out, err
}

// Patch writes e over event id. A non-empty etag makes it conditional (If-Match): Google
// answers 412 when the event changed since it was read, e.g. a guest answered meanwhile.
func (c Client) Patch(ctx context.Context, token, calID, id, etag string, e Event, send string) (Event, error) {
	e.ID = ""
	var out Event
	var h map[string]string
	if etag != "" {
		h = map[string]string{"If-Match": etag}
	}
	err := c.Do(ctx, token, "PATCH", eventPath(calID, id)+"?sendUpdates="+send, h, e, &out)
	if out.ID == "" {
		out.ID = id
	}
	return out, err
}

// PatchAttendees replaces only the guest list of event id (If-Match etag), as a guest
// adding people in Google does; every other field is left alone.
func (c Client) PatchAttendees(ctx context.Context, token, calID, id, etag string, attendees []Attendee, send string) (Event, error) {
	var out Event
	err := c.Do(ctx, token, "PATCH", eventPath(calID, id)+"?sendUpdates="+send, map[string]string{"If-Match": etag}, map[string]any{"attendees": attendees}, &out)
	return out, err
}

// Move moves event id from calendar from to calendar to; the event keeps its id.
func (c Client) Move(ctx context.Context, token, from, id, to, send string) (Event, error) {
	var out Event
	err := c.Request(ctx, token, "POST", eventPath(from, id)+"/move?"+url.Values{"destination": {to}, "sendUpdates": {send}}.Encode(), nil, &out)
	return out, err
}

func (c Client) Delete(ctx context.Context, token, calID, id string, invites bool) error {
	v := "none"
	if invites {
		v = "all"
	}
	err := c.Request(ctx, token, "DELETE", CalendarPath(calID)+"/events/"+url.PathEscape(id)+"?sendUpdates="+v, nil, nil)
	if IsStatus(err, 404) || IsStatus(err, 410) {
		return nil
	}
	return err
}

type ACL struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Scope struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	} `json:"scope"`
}

func (c Client) ACLs(ctx context.Context, token, calID string) ([]ACL, error) {
	all := []ACL{}
	page := ""
	for {
		v := url.Values{}
		if page != "" {
			v.Set("pageToken", page)
		}
		var out struct {
			Items []ACL  `json:"items"`
			Next  string `json:"nextPageToken"`
		}
		if err := c.Request(ctx, token, "GET", CalendarPath(calID)+"/acl?"+v.Encode(), nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Items...)
		if out.Next == "" {
			return all, nil
		}
		page = out.Next
	}
}

// Channel is a push notification channel Google opened (events.watch).
type Channel struct {
	ResourceID string
	ExpiresAt  int64 // Unix ms
}

// Watch opens a push channel on a calendar's events: Google POSTs to address (with token
// in X-Goog-Channel-Token) when they change, until the channel expires (at most ttl).
func (c Client) Watch(ctx context.Context, token, calID, id, address, channelToken string, ttl time.Duration) (Channel, error) {
	body := map[string]any{"id": id, "type": "web_hook", "address": address, "token": channelToken, "params": map[string]string{"ttl": strconv.FormatInt(int64(ttl/time.Second), 10)}}
	var out struct {
		ResourceID string          `json:"resourceId"`
		Expiration json.RawMessage `json:"expiration"` // a string of Unix ms
	}
	if err := c.Request(ctx, token, "POST", CalendarPath(calID)+"/events/watch", body, &out); err != nil {
		return Channel{}, err
	}
	exp, _ := strconv.ParseInt(strings.Trim(string(out.Expiration), `"`), 10, 64)
	if out.ResourceID == "" || exp == 0 {
		return Channel{}, errors.New("Google watch returned no resource or expiration")
	}
	return Channel{ResourceID: out.ResourceID, ExpiresAt: exp}, nil
}

// StopChannel ends a push channel. One Google no longer knows (404) is already stopped.
func (c Client) StopChannel(ctx context.Context, token, id, resourceID string) error {
	err := c.Request(ctx, token, "POST", "/channels/stop", map[string]string{"id": id, "resourceId": resourceID}, nil)
	if IsStatus(err, 404) {
		return nil
	}
	return err
}
