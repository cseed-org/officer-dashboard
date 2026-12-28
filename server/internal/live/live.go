// Package live is the live typing channel (docs/live-typing.md): one Server-Sent Events stream
// per browser tab, plus a small POST to join a record, send a draft, or leave.
//
// Nothing is stored: the hub holds who is connected and their latest draft in memory, and
// forgets both when the stream closes. The caller decides who may read which record through
// the Allow function given to New; this package knows nothing about the dashboard's features.
package live

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// User is the signed-in person behind a connection, as peers see them.
type User struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatarUrl"`
}

// Allow reports whether userID may read record ("kind:id"). It is asked on every join and
// heartbeat; an error means it could not be looked up.
type Allow func(ctx context.Context, userID, record string) (bool, error)

// Limits keep memory small on the Pi. Exported so tests can shrink them.
var (
	MaxConns              = 400   // streams open at once
	MaxConnsPerUser       = 12    // a person's tabs
	MaxRecords            = 64    // records one tab follows
	MaxText               = 20000 // characters in one draft
	MaxBody         int64 = 256 << 10
	MaxUserBytes          = 1 << 20  // draft text held for one person
	MaxHubBytes           = 32 << 20 // and for everyone
	QueueLen              = 64       // events waiting for a slow tab before it is dropped
	Heartbeat             = 25 * time.Second
	// CheckTimeout bounds the session check and the pass over a tab's records. Both fit in a Heartbeat.
	CheckTimeout = 5 * time.Second
	// OpsPerWindow posts per tab in OpsWindow: typing is debounced to ~300 ms by the client.
	OpsPerWindow = 40
	OpsWindow    = 5 * time.Second
)

var recordRe = regexp.MustCompile(`^[a-z]{2,16}:[A-Za-z0-9_.:-]{1,100}$`)

// Hub routes drafts between the tabs that follow the same record.
type Hub struct {
	allow  Allow
	fields map[string][]string // record kind → its fields
	now    func() time.Time

	mu       sync.Mutex
	conns    map[string]*conn
	byRecord map[string]map[*conn]struct{}
	closed   bool
}

type draft struct {
	Editing bool
	Text    *string
	At      int64
}

func (d draft) size() int {
	if d.Text == nil {
		return 0
	}
	return len(*d.Text)
}

type conn struct {
	id      string
	user    User
	out     chan []byte
	done    chan struct{}
	once    sync.Once
	records map[string]bool
	drafts  map[string]map[string]draft // record → field → draft
	ops     []time.Time
}

func (c *conn) close() { c.once.Do(func() { close(c.done) }) }

// New builds a hub that asks allow before a tab may follow a record, and takes drafts for the
// fields of each record kind.
func New(allow Allow, fields map[string][]string) *Hub {
	return &Hub{allow: allow, fields: fields, now: time.Now, conns: map[string]*conn{}, byRecord: map[string]map[*conn]struct{}{}}
}

// Close ends every stream (server shutdown) and refuses new ones.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, c := range h.conns {
		c.close()
	}
}

// Conns is the number of open streams (tests).
func (h *Hub) Conns() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns)
}

// Event is one message to a tab.
type Event struct {
	Type   string `json:"-"`
	Record string `json:"record,omitempty"`
	Conn   string `json:"conn,omitempty"`
	User   *User  `json:"user,omitempty"`
	Field  string `json:"field,omitempty"`
	// Editing: the peer's cursor is in the field. Text: their draft, when they typed.
	Editing bool    `json:"editing"`
	Text    *string `json:"text,omitempty"`
	// Saved: the peer says they saved the field. Their word carries no text: read the record.
	Saved bool  `json:"saved,omitempty"`
	At    int64 `json:"at,omitempty"`
}

func frame(e Event) []byte {
	b, _ := json.Marshal(e)
	return []byte("event: " + e.Type + "\ndata: " + string(b) + "\n\n")
}

// send queues an event; a tab that cannot keep up is dropped rather than buffered.
func (h *Hub) send(c *conn, b []byte) {
	select {
	case c.out <- b:
	default:
		c.close()
	}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ServeStream holds a tab's event stream open until the tab goes away. The first event,
// "hello", carries the connection id the tab sends with each post, and who it is. The stream
// ends once signedIn says no; after an error it is asked again on the next heartbeat.
func (h *Hub) ServeStream(w http.ResponseWriter, r *http.Request, u User, signedIn func(context.Context) (bool, error)) {
	c := &conn{id: newID(), user: u, out: make(chan []byte, QueueLen), done: make(chan struct{}), records: map[string]bool{}, drafts: map[string]map[string]draft{}}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	mine := 0
	for _, o := range h.conns {
		if o.user.ID == u.ID {
			mine++
		}
	}
	if len(h.conns) >= MaxConns || mine >= MaxConnsPerUser {
		h.mu.Unlock()
		w.Header().Set("Retry-After", "30")
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many live connections; close a tab")
		return
	}
	h.conns[c.id] = c
	h.mu.Unlock()
	defer h.drop(c)

	rc := http.NewResponseController(w)
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache, no-transform")
	// Proxies (nginx, and Cloudflare honours it too) must not buffer the stream.
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	write := func(b []byte) bool {
		// A per-write deadline replaces the server's WriteTimeout, so a dead peer is noticed.
		_ = rc.SetWriteDeadline(h.now().Add(20 * time.Second))
		if _, err := w.Write(b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !write(append([]byte("retry: 3000\n"), frame(Event{Type: "hello", Conn: c.id, User: &u})...)) {
		return
	}
	// The recheck reads the database: it ends before the handler returns, so a shutdown waits for it.
	ctx, cancel := context.WithCancel(r.Context())
	rechecked := make(chan struct{})
	go func() {
		defer close(rechecked)
		h.recheck(ctx, c, signedIn, Heartbeat)
	}()
	defer func() {
		cancel()
		<-rechecked
	}()
	tick := time.NewTicker(Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c.done:
			return
		case b := <-c.out:
			if !write(b) {
				return
			}
		case <-tick.C:
			// A comment line: keeps Cloudflare and other proxies from closing an idle stream.
			if !write([]byte(": ping\n\n")) {
				return
			}
		}
	}
}

// recheck asks on every heartbeat whether the tab may still listen: a session that ended ends
// the stream, and a record its person may no longer read is dropped.
func (h *Hub) recheck(ctx context.Context, c *conn, signedIn func(context.Context) (bool, error), every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	var queue []string // the tab's records, the one checked longest ago first
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		check, cancel := context.WithTimeout(ctx, CheckTimeout)
		ok, err := signedIn(check)
		cancel()
		if err == nil && !ok {
			h.drop(c)
			return
		}
		if err == nil {
			queue = h.recheckRecords(ctx, c, queue)
		}
	}
}

// recheckRecords checks the tab's records until its time is up and returns the order for the
// next pass. The first one always gets the whole time, so each is reached within as many
// passes as the tab has records.
func (h *Hub) recheckRecords(ctx context.Context, c *conn, queue []string) []string {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	h.mu.Lock()
	queue = slices.DeleteFunc(queue, func(rec string) bool { return !c.records[rec] })
	for rec := range c.records {
		if !slices.Contains(queue, rec) {
			queue = append(queue, rec)
		}
	}
	h.mu.Unlock()
	for i := range len(queue) {
		rec := queue[0]
		ok, err := h.allow(ctx, c.user.ID, rec)
		if i > 0 && ctx.Err() != nil {
			break // cut short: first next time
		}
		queue = append(queue[1:], rec)
		if err != nil || ok {
			continue
		}
		h.shutOut(c, rec)
	}
	return queue
}

// shutOut takes a record away from a tab, which forgets the peers it was shown there.
func (h *Hub) shutOut(c *conn, rec string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !c.records[rec] {
		return
	}
	h.leaveLocked(c, rec)
	for p := range h.byRecord[rec] {
		h.send(c, frame(Event{Type: "gone", Record: rec, Conn: p.id}))
	}
}

// Recheck asks at once, not at the next heartbeat, whether the tabs on a record may still read it.
// One that can't be checked is shut out too.
func (h *Hub) Recheck(rec string) {
	h.mu.Lock()
	on := slices.Collect(maps.Keys(h.byRecord[rec]))
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), CheckTimeout)
	defer cancel()
	for _, c := range on {
		if ok, err := h.allow(ctx, c.user.ID, rec); err != nil || !ok {
			h.shutOut(c, rec)
		}
	}
}

// Saved tells every tab on a record that the server itself changed a field, for u: they read the
// record again, as after a peer's save.
func (h *Hub) Saved(record, field string, u User) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := Event{Type: "state", Record: record, Conn: "server", User: &u, Field: field, Saved: true, At: h.now().UnixMilli()}
	saved := frame(e)
	gone := frame(Event{Type: "gone", Record: record, Conn: "server"}) // nobody is left in the field
	for c := range h.byRecord[record] {
		h.send(c, saved)
		h.send(c, gone)
	}
}

// drop forgets a closed tab and tells the peers on its records that it left.
func (h *Hub) drop(c *conn) {
	c.close()
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, c.id)
	for rec := range c.records {
		h.leaveLocked(c, rec)
	}
}

func (h *Hub) leaveLocked(c *conn, rec string) {
	delete(c.records, rec)
	delete(c.drafts, rec)
	peers := h.byRecord[rec]
	delete(peers, c)
	if len(peers) == 0 {
		delete(h.byRecord, rec)
	}
	b := frame(Event{Type: "gone", Record: rec, Conn: c.id})
	for p := range peers {
		h.send(p, b)
	}
}

// fitsLocked reports whether more bytes of draft text fit in userID's share and the hub's.
func (h *Hub) fitsLocked(userID string, more int) bool {
	person, all := more, more
	for _, c := range h.conns {
		for _, fields := range c.drafts {
			for _, d := range fields {
				all += d.size()
				if c.user.ID == userID {
					person += d.size()
				}
			}
		}
	}
	return person <= MaxUserBytes && all <= MaxHubBytes
}

// Op is one post from a tab.
type Op struct {
	Conn   string `json:"conn"`
	Op     string `json:"op"` // join, typing, leave
	Record string `json:"record"`
	Field  string `json:"field"`
	// typing: whether the cursor is in the field, the draft (omitted = unchanged), and
	// whether the field was just saved.
	Editing bool    `json:"editing"`
	Text    *string `json:"text"`
	Saved   bool    `json:"saved"`
}

// ServePost handles join, typing and leave for the tab named by the post's conn, which must
// belong to u.
func (h *Hub) ServePost(w http.ResponseWriter, r *http.Request, u User) {
	var op Op
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&op); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "Draft too large")
			return
		}
		writeErr(w, http.StatusBadRequest, "bad_request", "Invalid JSON body")
		return
	}
	if !recordRe.MatchString(op.Record) {
		writeErr(w, http.StatusBadRequest, "bad_request", "Invalid record")
		return
	}
	kind, _, _ := strings.Cut(op.Record, ":")
	if op.Op == "typing" && !slices.Contains(h.fields[kind], op.Field) {
		writeErr(w, http.StatusBadRequest, "bad_request", "Invalid field")
		return
	}
	if op.Text != nil && utf8.RuneCountInString(*op.Text) > MaxText {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "Draft too large")
		return
	}
	h.mu.Lock()
	c := h.conns[op.Conn]
	if c == nil || c.user.ID != u.ID {
		h.mu.Unlock()
		// Unknown, closed, or another person's tab: the client reconnects and joins again.
		writeErr(w, http.StatusNotFound, "not_found", "Live connection not found")
		return
	}
	now := h.now()
	cut := 0
	for cut < len(c.ops) && now.Sub(c.ops[cut]) > OpsWindow {
		cut++
	}
	c.ops = append(c.ops[cut:], now)
	if len(c.ops) > OpsPerWindow {
		h.mu.Unlock()
		w.Header().Set("Retry-After", "5")
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many live updates")
		return
	}
	switch op.Op {
	case "join":
		if c.records[op.Record] {
			h.mu.Unlock()
			break
		}
		if len(c.records) >= MaxRecords {
			h.mu.Unlock()
			writeErr(w, http.StatusTooManyRequests, "rate_limited", "Following too many records")
			return
		}
		h.mu.Unlock()
		// The permission check may read the database: not under the hub lock.
		if ok, err := h.allow(r.Context(), u.ID, op.Record); err != nil || !ok {
			writeErr(w, http.StatusNotFound, "not_found", "Record not found")
			return
		}
		h.mu.Lock()
		if h.conns[c.id] != c || c.records[op.Record] {
			h.mu.Unlock()
			break
		}
		// Other joins may have taken the last places meanwhile.
		if len(c.records) >= MaxRecords {
			h.mu.Unlock()
			writeErr(w, http.StatusTooManyRequests, "rate_limited", "Following too many records")
			return
		}
		c.records[op.Record] = true
		peers := h.byRecord[op.Record]
		if peers == nil {
			peers = map[*conn]struct{}{}
			h.byRecord[op.Record] = peers
		}
		// Catch the newcomer up on who is already in the record's fields.
		for p := range peers {
			for f, d := range p.drafts[op.Record] {
				// A past save is already in what the newcomer loads; only open drafts matter.
				if d.Editing {
					pu := p.user
					h.send(c, frame(Event{Type: "state", Record: op.Record, Conn: p.id, User: &pu, Field: f, Editing: true, Text: d.Text, At: d.At}))
				}
			}
		}
		peers[c] = struct{}{}
		h.mu.Unlock()
	case "leave":
		if c.records[op.Record] {
			h.leaveLocked(c, op.Record)
		}
		h.mu.Unlock()
	case "typing":
		if !c.records[op.Record] {
			h.mu.Unlock()
			writeErr(w, http.StatusConflict, "conflict", "Join the record first")
			return
		}
		fields := c.drafts[op.Record]
		if fields == nil {
			fields = map[string]draft{}
			c.drafts[op.Record] = fields
		}
		d := fields[op.Field]
		before := d.size()
		d.Editing, d.At = op.Editing, now.UnixMilli()
		if op.Text != nil {
			d.Text = op.Text
		}
		if op.Saved || !op.Editing {
			d.Text = nil
		}
		if more := d.size() - before; more > 0 && !h.fitsLocked(u.ID, more) {
			h.mu.Unlock()
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "Too much unsaved text is open")
			return
		}
		if d.Editing {
			fields[op.Field] = d
		} else {
			delete(fields, op.Field)
		}
		cu := c.user
		b := frame(Event{Type: "state", Record: op.Record, Conn: c.id, User: &cu, Field: op.Field, Editing: d.Editing, Text: d.Text, Saved: op.Saved, At: d.At})
		for p := range h.byRecord[op.Record] {
			if p != c {
				h.send(p, b)
			}
		}
		h.mu.Unlock()
	default:
		h.mu.Unlock()
		writeErr(w, http.StatusBadRequest, "bad_request", "Unknown op")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg}})
}
