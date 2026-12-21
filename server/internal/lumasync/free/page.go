// Package free reads the registration status of a Luma event from its public page.
// Luma Free has no API, so this reads the data the page renders on the server (the
// Next.js __NEXT_DATA__ JSON). That is unofficial and can change without notice: every
// field is optional, and a page that no longer looks like an event page is an error the
// caller shows as "Luma status unavailable".
package free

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
	"sync"
	"time"
)

// Page is what a public event page says about registration. Nil fields were not on the page.
type Page struct {
	EventID          string
	StartsAt, EndsAt time.Time // zero when missing
	Registered       *int
	Capacity         *int
	Registration     string // open | waitlist | sold_out | closed; "" when unknown
	ApprovalRequired *bool
}

// ErrNoData means the page has no event data in the expected place.
var ErrNoData = errors.New("the page has no Luma event data")

var nextData = []byte(`id="__NEXT_DATA__"`)

// Parse reads a public event page.
func Parse(html []byte) (*Page, error) {
	i := bytes.Index(html, nextData)
	if i < 0 {
		return nil, ErrNoData
	}
	rest := html[i:]
	start := bytes.IndexByte(rest, '>')
	end := bytes.Index(rest, []byte("</script>"))
	if start < 0 || end < start {
		return nil, ErrNoData
	}
	var doc struct {
		Props struct {
			PageProps struct {
				InitialData *struct {
					Kind string          `json:"kind"`
					Data json.RawMessage `json:"data"`
				} `json:"initialData"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(rest[start+1:end], &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoData, err)
	}
	init := doc.Props.PageProps.InitialData
	if init == nil || init.Kind != "event" || len(init.Data) == 0 {
		return nil, ErrNoData
	}
	// Loose types: a field that changes type is skipped, not fatal.
	var d struct {
		Event struct {
			APIID   string `json:"api_id"`
			StartAt string `json:"start_at"`
			EndAt   string `json:"end_at"`
		} `json:"event"`
		GuestCount   any    `json:"guest_count"`
		Availability string `json:"registration_availability"`
		SoldOut      any    `json:"sold_out"`
		Waitlist     any    `json:"waitlist_active"`
		TicketInfo   struct {
			SoldOut  any `json:"is_sold_out"`
			Spots    any `json:"spots_remaining"`
			Approval any `json:"require_approval"`
		} `json:"ticket_info"`
		TicketTypes []struct {
			MaxCapacity any `json:"max_capacity"`
			Approval    any `json:"require_approval"`
		} `json:"ticket_types"`
	}
	if err := json.Unmarshal(init.Data, &d); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoData, err)
	}
	if !strings.HasPrefix(d.Event.APIID, "evt-") {
		return nil, ErrNoData
	}
	p := &Page{EventID: d.Event.APIID, Registered: intOf(d.GuestCount)}
	p.StartsAt, _ = time.Parse(time.RFC3339, d.Event.StartAt)
	p.EndsAt, _ = time.Parse(time.RFC3339, d.Event.EndAt)
	sold := boolOf(d.SoldOut) || boolOf(d.TicketInfo.SoldOut)
	switch {
	case d.Availability == "waitlist" || (sold && boolOf(d.Waitlist)):
		p.Registration = "waitlist"
	case sold:
		p.Registration = "sold_out"
	case d.Availability == "open":
		p.Registration = "open"
	case d.Availability != "":
		p.Registration = "closed"
	}
	if spots := intOf(d.TicketInfo.Spots); spots != nil && p.Registered != nil {
		c := *p.Registered + *spots
		p.Capacity = &c
	} else if len(d.TicketTypes) > 0 {
		total, all := 0, true
		for _, t := range d.TicketTypes {
			if n := intOf(t.MaxCapacity); n != nil {
				total += *n
			} else {
				all = false
			}
		}
		if all {
			p.Capacity = &total
		}
	}
	if b, ok := d.TicketInfo.Approval.(bool); ok {
		p.ApprovalRequired = &b
	} else if len(d.TicketTypes) > 0 {
		need := false
		for _, t := range d.TicketTypes {
			need = need || boolOf(t.Approval)
		}
		p.ApprovalRequired = &need
	}
	if p.Registered == nil && p.Registration == "" {
		return nil, ErrNoData
	}
	return p, nil
}

func intOf(v any) *int {
	f, ok := v.(float64)
	if !ok || f < 0 || f > 1e7 {
		return nil
	}
	n := int(f)
	return &n
}

func boolOf(v any) bool { b, _ := v.(bool); return b }

// Reader fetches public event pages, one at a time and at most one per MinGap, with a
// plain User-Agent. It only fetches lu.ma and luma.com pages, and only follows redirects
// between them.
type Reader struct {
	HTTP      *http.Client
	UserAgent string
	MinGap    time.Duration

	once sync.Once
	gate chan struct{}
	last time.Time
}

// UserAgent is a plain, generic browser identifier: nothing names the install.
const UserAgent = "Mozilla/5.0 (compatible)"

const maxPage = 4 << 20

var lumaHosts = map[string]bool{"lu.ma": true, "www.lu.ma": true, "luma.com": true, "www.luma.com": true}

// Allowed reports whether u is a page the reader may fetch.
func Allowed(u *url.URL) bool {
	return u.Scheme == "https" && lumaHosts[strings.ToLower(u.Hostname())] && u.Port() == ""
}

// Read fetches and parses one page.
func (r *Reader) Read(ctx context.Context, pageURL string) (*Page, error) {
	u, err := url.Parse(pageURL)
	if err != nil || !Allowed(u) {
		return nil, errors.New("not a Luma event page")
	}
	r.once.Do(func() { r.gate = make(chan struct{}, 1) })
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := r.wait(ctx); err != nil {
		return nil, err
	}
	client := *r.client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !Allowed(req.URL) {
			return errors.New("redirected away from Luma")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	ua := r.UserAgent
	if ua == "" {
		ua = UserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "text/html")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Luma answered %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxPage))
	if err != nil {
		return nil, err
	}
	return Parse(body)
}

func (r *Reader) client() *http.Client {
	if r.HTTP != nil {
		return r.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// wait holds the caller until MinGap has passed since the previous fetch.
func (r *Reader) wait(ctx context.Context) error {
	if d := time.Until(r.last.Add(r.MinGap)); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	r.last = time.Now()
	return nil
}
