package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// /api/agent/dobby/* is for Dobby, the club's Discord bot (docs/integrations.md#dobby). A request
// needs a service token with the route's dobby:* scope, and names the officer it is for. It runs as
// that officer, through the same handlers as the dashboard, so it can do what both the scope and the
// officer may. The answers are their own small shapes (dobby_*.go), without email addresses except the
// named officer's own (dobby_people.go).

// dobbyOfficerHeader holds the Discord ID of the officer a request is for.
const dobbyOfficerHeader = "X-Dobby-Officer"

// dobbyWrite is a change Dobby makes for an officer. Ctx.write checks and records it in the
// transaction that makes it.
type dobbyWrite struct {
	scope       string
	key         string // the Idempotency-Key
	fingerprint string // of the request that came with the key
	id          string // of what it changes, or of what it is about to make
	// check refuses the change for what the stored record is, beyond the handler's own rules.
	check func(w *store.Queries) error
	// files: it creates or submits a purchase request, which its token's creator then can't approve.
	files bool
}

// errDobbyRepeated stops a change that a request with the same key made in the meantime.
var errDobbyRepeated = errors.New("dobby: repeated request")

// dobbyLimits are the requests a minute that Dobby may make.
type dobbyLimits struct {
	reads, writes *rateLimiter // keyed by token ID
	officerWrites *rateLimiter // keyed by the officer's user ID
	checks        *rateLimiter // addresses, keyed by token ID
	// touching is set while a read's last_used_at waits for the writer.
	touching *atomic.Bool
}

func newDobbyLimits(reads, writes, officerWrites, checks int, now func() time.Time) dobbyLimits {
	return dobbyLimits{newRateLimiter(reads, now), newRateLimiter(writes, now), newRateLimiter(officerWrites, now), newRateLimiter(checks, now), new(atomic.Bool)}
}

func (c *Ctx) dobbyLimited(wait time.Duration, message string) error {
	c.W.Header().Set("Retry-After", strconv.Itoa(retryAfter(wait)))
	return fail(http.StatusTooManyRequests, "rate_limited", message)
}

// dobbyCountWrite moves a request that is about to change something from the token's reads, where
// dobbyRead counted it, to its writes and the officer's. A refused one stays a read.
func (c *Ctx) dobbyCountWrite() error {
	l := c.S.dobbyLimit
	if ok, wait := l.officerWrites.allow(c.User.ID); !ok {
		return c.dobbyLimited(wait, "Too many changes for this officer; try again in a minute")
	}
	if ok, wait := l.writes.allow(c.Token.ID); !ok {
		l.officerWrites.refund(c.User.ID, 1)
		return c.dobbyLimited(wait, "Too many changes; try again in a minute")
	}
	l.reads.refund(c.Token.ID, 1)
	return nil
}

// tokenUsedEvery is how often reads record that the token was used.
const tokenUsedEvery = 5 * time.Minute

// tokenUsed records that a bot's token was used, so that one used only to read doesn't look unused in
// Settings. It doesn't hold up the request: with the writer busy, it waits in the background.
func (c *Ctx) tokenUsed(t *store.ServiceToken) {
	s, now := c.S, c.S.nowMs()
	if t.LastUsedAt != nil && now-*t.LastUsedAt < tokenUsedEvery.Milliseconds() || !s.dobbyLimit.touching.CompareAndSwap(false, true) {
		return
	}
	s.bg.Go(func() {
		defer s.dobbyLimit.touching.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.db.Write(ctx, func(w *store.Queries) error { return w.TouchToken(ctx, t.ID, now) }); err != nil {
			s.log.Warn("could not record that a bot's token was used", "error", err)
		}
	})
}

// dobbyRead authenticates a request: the token and its scope, then the officer, who may be left out
// only where no officer sees more than another. It counts as a read until dobbyChange makes it a write.
func (c *Ctx) dobbyRead(scope string, needsOfficer bool) error {
	t, err := c.authenticateToken(scope)
	if err != nil {
		return err
	}
	c.tokenUsed(t)
	if ok, wait := c.S.dobbyLimit.reads.allow(t.ID); !ok {
		return c.dobbyLimited(wait, "Too many requests; try again in a minute")
	}
	if !needsOfficer && len(c.R.Header.Values(dobbyOfficerHeader)) == 0 {
		return nil
	}
	u, err := c.dobbyOfficerIn(c.S.db.Read())
	c.User = u
	return err
}

// dobbyOfficerIn is the officer the request names: an active one who finished setup.
func (c *Ctx) dobbyOfficerIn(q *store.Queries) (*store.User, error) {
	sent := c.R.Header.Values(dobbyOfficerHeader)
	if len(sent) == 0 {
		return nil, forbidden("Name the officer this is for, by Discord ID, in " + dobbyOfficerHeader)
	}
	// One answer for all of these, so a token can't tell a former officer from a stranger.
	refused := forbidden("Not an active officer of this dashboard")
	if len(sent) != 1 || !validate.IsDiscordID(sent[0]) {
		return nil, refused
	}
	u, err := q.UserByDiscordID(c.Context(), sent[0])
	if errors.Is(err, store.ErrNotFound) || err == nil && !u.Active {
		return nil, refused
	}
	if err != nil {
		return nil, err
	}
	pending, err := onboardingPendingIn(c.Context(), q, u.ID)
	if err != nil {
		return nil, err
	}
	if pending {
		return nil, fail(403, "onboarding_required", "This officer hasn't finished setting up their account")
	}
	return u, nil
}

// write is db.Write. A change by Dobby is checked again there, and recorded with its key.
func (c *Ctx) write(fn func(w *store.Queries) error) error {
	return c.S.db.Write(c.Context(), func(w *store.Queries) error {
		if c.dobby != nil {
			if err := c.dobbyCommit(w); err != nil {
				return err
			}
		}
		if err := fn(w); err != nil || c.dobby == nil || !c.dobby.files {
			return err
		}
		return w.RequestFiledByToken(c.Context(), c.dobby.id, c.Token.CreatedBy)
	})
}

func (c *Ctx) dobbyCommit(w *store.Queries) error {
	d := c.dobby
	if _, err := c.serviceTokenIn(w, d.scope); err != nil {
		return err
	}
	u, err := c.dobbyOfficerIn(w)
	if err != nil {
		return err
	}
	if u.ID != c.User.ID {
		return forbidden("Not an active officer of this dashboard")
	}
	c.User = u
	if _, err := w.DobbyRequest(c.Context(), u.ID, d.key); err == nil {
		return errDobbyRepeated
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if d.check != nil {
		if err := d.check(w); err != nil {
			return err
		}
	}
	now := c.S.nowMs()
	if err := w.TouchToken(c.Context(), c.Token.ID, now); err != nil {
		return err
	}
	return w.InsertDobbyRequest(c.Context(), store.DobbyRequest{UserID: u.ID, Key: d.key, Fingerprint: d.fingerprint, ResultID: d.id, CreatedAt: now})
}

// newID is the ID of a record about to be made. Dobby's is chosen before, to be recorded with the key.
func (c *Ctx) newID() string {
	if c.dobby != nil {
		return c.dobby.id
	}
	return auth.UUID()
}

var idempotencyKeyRE = regexp.MustCompile(`^[A-Za-z0-9_.:-]{8,128}$`)

// dobbyChange makes a change once for its Idempotency-Key and returns the ID it is recorded with.
// run gets the officer's own request, with body for its body; what it answers is dropped, since
// Dobby's answer is read afterwards, the same way for the first request and a repeated one.
// content is what tells this request from another one, besides its method and address.
func (c *Ctx) dobbyChange(d dobbyWrite, content, body []byte, run func(as *Ctx) error) (string, error) {
	keys := c.R.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotencyKeyRE.MatchString(keys[0]) {
		return "", badRequest("Send an Idempotency-Key of 8 to 128 letters, digits, or . _ : -")
	}
	sum := sha256.Sum256(slices.Concat([]byte(c.R.Method+" "+c.R.URL.RequestURI()+"\n"), content))
	d.key, d.fingerprint = keys[0], hex.EncodeToString(sum[:])
	repeated := func() (string, error) {
		made, err := c.S.db.Read().DobbyRequest(c.Context(), c.User.ID, d.key)
		if err != nil {
			return "", err
		}
		if made.Fingerprint != d.fingerprint {
			return "", conflict("This Idempotency-Key was used for another request")
		}
		return made.ResultID, nil
	}
	if id, err := repeated(); !errors.Is(err, store.ErrNotFound) {
		return id, err
	}
	if err := c.dobbyCountWrite(); err != nil {
		return "", err
	}
	as := *c
	as.dobby, as.W, as.R = &d, droppedAnswer{}, c.R.WithContext(c.Context())
	if body != nil {
		as.R.Body, as.R.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	}
	if err := run(&as); errors.Is(err, errDobbyRepeated) {
		return repeated()
	} else if err != nil {
		return "", err
	}
	return d.id, nil
}

// droppedAnswer is a response nobody reads.
type droppedAnswer struct{}

func (droppedAnswer) Header() http.Header         { return http.Header{} }
func (droppedAnswer) Write(b []byte) (int, error) { return len(b), nil }
func (droppedAnswer) WriteHeader(int)             {}

// dobbyBody reads a JSON object that has only these fields. The handlers it goes to take more.
func (c *Ctx) dobbyBody(allowed ...string) (map[string]json.RawMessage, error) {
	raw, err := readBody(c, 1<<20)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, badRequest("Expected a JSON object")
	}
	for name := range fields {
		if !slices.Contains(allowed, name) {
			return nil, badRequest("Unknown field: " + name)
		}
	}
	return fields, nil
}

// dobbyPatch is dobbyBody for a change to a record, with the updatedAt Dobby last read. body is
// what else it sent, and content all of it.
func (c *Ctx) dobbyPatch(allowed ...string) (body, content []byte, readAt int64, err error) {
	fields, err := c.dobbyBody(append(allowed, "expectedUpdatedAt")...)
	if err != nil {
		return nil, nil, 0, err
	}
	if content, err = json.Marshal(fields); err != nil {
		return nil, nil, 0, err
	}
	at := ""
	_ = json.Unmarshal(fields["expectedUpdatedAt"], &at)
	if readAt, err = dobbyReadAt(at); err != nil {
		return nil, nil, 0, err
	}
	delete(fields, "expectedUpdatedAt")
	if len(fields) == 0 {
		return nil, nil, 0, badRequest("Nothing to change")
	}
	body, err = json.Marshal(fields)
	return body, content, readAt, err
}

func dobbyReadAt(at string) (int64, error) {
	t, err := luma.ParseInstant(at)
	if err != nil || !validate.IsDateTime(at) {
		return 0, badRequest("Send expectedUpdatedAt, the updatedAt you last read")
	}
	return t.UnixMilli(), nil
}

// dobbyUnchanged refuses a change to a record that isn't as Dobby showed it to the officer.
func dobbyUnchanged(updatedAt, readAt int64) error {
	if updatedAt != readAt {
		return errDobbyStale
	}
	return nil
}

var errDobbyStale = conflict("This changed since you last read it. Read it again, then ask the officer again.")

type dobbyRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func dobbyQuery(v url.Values, allowed ...string) error {
	for name := range v {
		if !slices.Contains(allowed, name) {
			return badRequest("Unknown query parameter: " + name)
		}
	}
	return nil
}
