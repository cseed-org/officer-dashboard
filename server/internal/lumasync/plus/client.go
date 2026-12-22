// Package plus is a client for Luma's official API (Luma Plus), built from its OpenAPI
// spec (https://public-api.luma.com/openapi.json), and the check of Luma's webhook
// signatures. It knows nothing about dashboard events.
package plus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"officerdashboard/internal/luma"
)

// BaseURL is Luma's API.
const BaseURL = "https://public-api.luma.com"

// Client calls the API with one key. The key goes only in the x-luma-api-key header; it is
// never put in an error or a log line.
type Client struct {
	Base string
	Key  string
	HTTP *http.Client
}

// Error is a refused call: Status is the HTTP status, Message Luma's explanation.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("Luma answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("Luma answered %d", e.Status)
}

// Unauthorized reports a missing, wrong or revoked key.
func Unauthorized(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden)
}

// sameHost keeps the client on Luma's host: a redirect to any other is an error, with its status.
func sameHost(req *http.Request, via []*http.Request) error {
	if first := via[0].URL; req.URL.Host != first.Host || req.URL.Scheme != first.Scheme || len(via) >= 10 {
		return http.ErrUseLastResponse
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	base := c.Base
	if base == "" {
		base = BaseURL
	}
	u := strings.TrimRight(base, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("x-luma-api-key", c.Key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second, CheckRedirect: sameHost}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Luma could not be reached: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return &Error{Status: res.StatusCode, Message: luma.Clip(e.Message, 200)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("unexpected answer from Luma: %w", err)
	}
	return nil
}

// KeySelf is GET /v1/api-keys/get-self: what the key can reach.
type KeySelf struct {
	Calendar *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"calendar"`
}

// KeySelf is the cheap authenticated call behind Settings' Test button.
func (c *Client) KeySelf(ctx context.Context) (*KeySelf, error) {
	var out KeySelf
	return &out, c.do(ctx, http.MethodGet, "/v1/api-keys/get-self", nil, nil, &out)
}

// EventInput is what the dashboard sends to create or update an event. Nil fields are
// left out (update keeps Luma's value). In an update a MaxCapacity of 0 takes the limit off.
type EventInput struct {
	Name          *string  `json:"name,omitempty"`
	StartAt       *string  `json:"start_at,omitempty"`
	EndAt         *string  `json:"end_at,omitempty"`
	Timezone      *string  `json:"timezone,omitempty"`
	DescriptionMD *string  `json:"description_md,omitempty"`
	MaxCapacity   *int64   `json:"max_capacity,omitempty"`
	CoverURL      *string  `json:"cover_url,omitempty"`
	Location      *Address `json:"geo_address_json,omitempty"`
}

// Address is a free-text location ({type: manual, address}).
type Address struct {
	Type    string `json:"type"`
	Address string `json:"address"`
}

// CreateEvent is POST /v1/events/create; it returns the new event's evt- id.
func (c *Client) CreateEvent(ctx context.Context, in EventInput) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/events/create", nil, in, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("Luma created the event but sent no id")
	}
	return out.ID, nil
}

// UpdateEvent is POST /v1/events/update. Guests get no email about the change.
func (c *Client) UpdateEvent(ctx context.Context, id string, in EventInput) error {
	body := struct {
		EventInput
		MaxCapacity   **int64 `json:"max_capacity,omitempty"` // in place of EventInput's: it can be null
		EventID       string  `json:"event_id"`
		SuppressEmail bool    `json:"suppress_email"`
	}{EventInput: in, EventID: id, SuppressEmail: true}
	if in.MaxCapacity != nil {
		if *in.MaxCapacity == 0 {
			in.MaxCapacity = nil
		}
		body.MaxCapacity = &in.MaxCapacity
	}
	return c.do(ctx, http.MethodPost, "/v1/events/update", nil, body, nil)
}

// Count is a guest_counts entry.
type Count struct {
	Guests int `json:"guests"`
}

// Event is the part of GET /v1/events/get the dashboard reads.
type Event struct {
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	StartAt          string           `json:"start_at"`
	EndAt            string           `json:"end_at"`
	URL              string           `json:"url"`
	DescriptionMD    *string          `json:"description_md"`
	MaxCapacity      *float64         `json:"max_capacity"`
	RegistrationOpen *bool            `json:"registration_open"`
	RequireApproval  *bool            `json:"require_approval"`
	WaitlistStatus   string           `json:"waitlist_status"`
	SpotsRemaining   *float64         `json:"spots_remaining"`
	GuestCounts      map[string]Count `json:"guest_counts"`
	Hosts            []Host           `json:"hosts"`
}

// Host is one of an event's hosts.
type Host struct {
	ID    string  `json:"id"`
	Email string  `json:"email"`
	Name  *string `json:"name"`
}

// GetEvent is GET /v1/events/get.
func (c *Client) GetEvent(ctx context.Context, id string) (*Event, error) {
	var out Event
	return &out, c.do(ctx, http.MethodGet, "/v1/events/get", url.Values{"event_id": {id}}, nil, &out)
}

// Lookup is GET /v1/entities/lookup: the event behind a slug or Luma URL, or nil.
func (c *Client) Lookup(ctx context.Context, slug string) (*Entity, error) {
	var out struct {
		Entity *Entity `json:"entity"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/entities/lookup", url.Values{"slug": {slug}}, nil, &out); err != nil {
		return nil, err
	}
	if out.Entity == nil || out.Entity.Type != "event" || out.Entity.Event == nil {
		return nil, nil
	}
	return out.Entity, nil
}

// Entity is a lookup result.
type Entity struct {
	Type  string `json:"type"`
	Event *struct {
		ID string `json:"id"`
	} `json:"event"`
}

// Guest is the part of a guest the dashboard keeps.
type Guest struct {
	ID             string  `json:"id"`
	Email          string  `json:"user_email"`
	Name           *string `json:"user_name"`
	ApprovalStatus string  `json:"approval_status"`
	RegisteredAt   *string `json:"registered_at"`
	Tickets        []struct {
		CheckedInAt *string `json:"checked_in_at"`
	} `json:"event_tickets"`
	// Event is set on webhook payloads.
	Event *struct {
		ID string `json:"id"`
	} `json:"event,omitempty"`
}

// CheckedInAt is the earliest ticket check-in, or nil.
func (g Guest) CheckedInAt() *string {
	var first *string
	for _, t := range g.Tickets {
		if t.CheckedInAt != nil && (first == nil || *t.CheckedInAt < *first) {
			first = t.CheckedInAt
		}
	}
	return first
}

// Guests is GET /v1/events/guests/list, every page.
func (c *Client) Guests(ctx context.Context, eventID string) ([]Guest, error) {
	var all []Guest
	cursor := ""
	for range 200 {
		q := url.Values{"event_id": {eventID}, "pagination_limit": {"100"}}
		if cursor != "" {
			q.Set("pagination_cursor", cursor)
		}
		var page struct {
			Entries    []Guest `json:"entries"`
			HasMore    bool    `json:"has_more"`
			NextCursor string  `json:"next_cursor"`
		}
		if err := c.do(ctx, http.MethodGet, "/v1/events/guests/list", q, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Entries...)
		if !page.HasMore || page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
	return all, errors.New("too many guest pages")
}

// SetGuestStatus is POST /v1/events/guests/update-status (approved or declined). Luma emails
// the guest about it.
func (c *Client) SetGuestStatus(ctx context.Context, eventID, guestID, status string) error {
	body := map[string]any{"event_id": eventID, "guest_id": guestID, "status": status}
	return c.do(ctx, http.MethodPost, "/v1/events/guests/update-status", nil, body, nil)
}

// UploadCover puts an image on Luma's CDN (POST /v1/images/create-upload-url, then a PUT to
// the URL it returns) and returns the image's address for cover_url.
func (c *Client) UploadCover(ctx context.Context, mime string, body []byte) (string, error) {
	var out struct {
		UploadURL string `json:"upload_url"`
		FileURL   string `json:"file_url"`
	}
	ct := mime
	if ct != "image/png" && ct != "image/jpeg" {
		return "", fmt.Errorf("Luma takes JPG or PNG covers, not %s", mime)
	}
	// The upload goes to the address Luma names: HTTPS, or the API's own origin (the mock).
	if err := c.do(ctx, http.MethodPost, "/v1/images/create-upload-url", nil, map[string]any{"content_type": ct}, &out); err != nil {
		return "", err
	}
	if !strings.HasPrefix(out.UploadURL, "https://") && !strings.HasPrefix(out.UploadURL, strings.TrimRight(c.Base, "/")+"/") {
		return "", errors.New("Luma sent an upload address that is not HTTPS")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, out.UploadURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", ct)
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		if at := (*url.Error)(nil); errors.As(err, &at) {
			err = at.Err // without the address, which is signed
		}
		return "", fmt.Errorf("the cover upload failed: %w", err)
	}
	res.Body.Close()
	if res.StatusCode/100 != 2 {
		return "", &Error{Status: res.StatusCode, Message: "cover upload refused"}
	}
	return out.FileURL, nil
}

// Webhook is a created webhook; Secret signs its deliveries.
type Webhook struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

// HookEvents are the webhook types the dashboard listens to.
var HookEvents = []string{"event.updated", "event.canceled", "guest.registered", "guest.updated"}

// WebhookURLs is GET /v1/webhooks/list: each webhook's id → url, all pages.
func (c *Client) WebhookURLs(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	cursor := ""
	for page := 0; page < 50; page++ {
		q := url.Values{}
		if cursor != "" {
			q.Set("pagination_cursor", cursor)
		}
		var res struct {
			Entries []struct {
				ID  string `json:"id"`
				URL string `json:"url"`
			} `json:"entries"`
			HasMore    bool   `json:"has_more"`
			NextCursor string `json:"next_cursor"`
		}
		if err := c.do(ctx, http.MethodGet, "/v1/webhooks/list", q, nil, &res); err != nil {
			return nil, err
		}
		for _, e := range res.Entries {
			out[e.ID] = e.URL
		}
		if !res.HasMore || res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return out, nil
}

// DeleteWebhook is POST /v1/webhooks/delete.
func (c *Client) DeleteWebhook(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/webhooks/delete", nil, map[string]any{"id": id}, nil)
}

// CreateWebhook is POST /v2/webhooks/create.
func (c *Client) CreateWebhook(ctx context.Context, address string) (*Webhook, error) {
	var out Webhook
	if err := c.do(ctx, http.MethodPost, "/v2/webhooks/create", nil, map[string]any{"url": address, "event_types": HookEvents}, &out); err != nil {
		return nil, err
	}
	if out.ID == "" || out.Secret == "" {
		return nil, errors.New("Luma created the webhook but sent no id or secret")
	}
	return &out, nil
}
