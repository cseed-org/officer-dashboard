// Package live is the live typing channel (docs/live-typing.md): one Server-Sent Events stream
// per browser tab, plus a small POST to join a record, send a draft, or leave.
//
// Nothing is stored: the hub holds who is connected and their latest draft in memory, and
// forgets both when the stream closes. The caller decides who may read which record, and what
// a record holds, through the functions given to New; this package knows nothing about the
// dashboard's features.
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

// Allow reports whether userID may read record ("kind:id"). It is asked on every join. An error
// means it could not be looked up, and refuses the join.
type Allow func(ctx context.Context, userID, record string) (bool, error)

// SignedIn is asked on every heartbeat whether the session that opened a stream still stands.
// If so, may tells which records its person may read now, without loading them again for each;
// a nil may means the session is over. An error, from either, means it could not be looked up:
// the stream and its records stay.
type SignedIn func(ctx context.Context) (may func(ctx context.Context, record string) (bool, error), err error)

// Stored returns the text a record's field holds now, or nil when saving the field adds an
// entry instead of replacing text. It is asked before peers hear that a text was saved.
type Stored func(ctx context.Context, record, field string) (*string, error)

// Limits keep memory small on the Pi. Exported so tests can shrink them.
var (
	MaxConns              = 400   // streams open at once
	MaxConnsPerUser       = 12    // a person's tabs
	MaxRecords            = 64    // records one tab follows
	MaxText               = 20000 // characters in one draft
	MaxBody         int64 = 256 << 10
	QueueLen              = 64 // events waiting for a slow tab before it is dropped
	Heartbeat             = 25 * time.Second
	// Draft text held from one tab, from all of a person's tabs, and in all.
	MaxTabBytes, MaxUserBytes, MaxHubBytes = 1 << 20, 4 << 20, 32 << 20
	// OpsPerWindow posts per tab in OpsWindow: typing is debounced to ~300 ms by the client.
	OpsPerWindow = 40
	OpsWindow    = 5 * time.Second
	// CheckTimeout bounds a session check, one pass over a tab's records, and a save's lookup.
	// Two of them fit in a Heartbeat, so slow records never delay the next session check.
	CheckTimeout = 5 * time.Second
)

var recordRe = regexp.MustCompile(`^[a-z]{2,16}:[A-Za-z0-9_.:-]{1,100}$`)

// Hub routes drafts between the tabs that follow the same record.
type Hub struct {
	allow  Allow
	fields map[string][]string // record kind → the fields people type in
	stored Stored
	now    func() time.Time

	mu       sync.Mutex
	conns    map[string]*conn
	byRecord map[string]map[*conn]struct{}
	closed   bool
	// saving has each field whose save is being looked up; closed when its turn ends (turn).
	saving map[string]chan struct{}
	// Bytes of draft text held: in all, and per person (conn.bytes has each tab's).
	bytes     int
	userBytes map[string]int
}

type draft struct {
	Editing bool
	Text    *string
	Saved   bool
	At      int64
}

type conn struct {
	id      string
	user    User
	out     chan []byte
	done    chan struct{}
	once    sync.Once
	records map[string]bool
	drafts  map[string]map[string]draft // record → field → draft
	bytes   int                         // draft text held
	ops     []time.Time
}

func (c *conn) close() { c.once.Do(func() { close(c.done) }) }

// New builds a hub that asks allow before a tab may follow a record, takes drafts only for
// the fields of the record's kind, and asks stored before it passes on that a text was saved.
func New(allow Allow, fields map[string][]string, stored Stored) *Hub {
	return &Hub{allow: allow, fields: fields, stored: stored, now: time.Now, conns: map[string]*conn{}, byRecord: map[string]map[*conn]struct{}{}, saving: map[string]chan struct{}{}, userBytes: map[string]int{}}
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
	// Saved: the peer just saved this text, and the record holds it.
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
// ends once signedIn says the session is over.
func (h *Hub) ServeStream(w http.ResponseWriter, r *http.Request, u User, signedIn SignedIn) {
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
	tick := time.NewTicker(Heartbeat)
	defer tick.Stop()
	// Apart from the writes, so a slow database does not hold up events.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go h.recheck(ctx, c, signedIn, Heartbeat)
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.done:
			return
		case b := <-c.out:
			select {
			case <-c.done: // closed: nothing still queued goes out
				return
			default:
			}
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

// recheck asks on every heartbeat whether the tab may still listen. A session that ended ends
// the stream; a record the person may no longer read is dropped. Either way peers stop seeing
// this tab's drafts. Only a clear no counts: after an error, the next heartbeat asks again.
func (h *Hub) recheck(ctx context.Context, c *conn, signedIn SignedIn, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		check, cancel := context.WithTimeout(ctx, CheckTimeout)
		may, err := signedIn(check)
		cancel()
		if err != nil {
			continue
		}
		if may == nil {
			h.drop(c)
			return
		}
		h.recheckRecords(ctx, c, may)
	}
}

// recheckRecords is one pass over the tab's records. It stops when its time is up; the order
// differs every time, so a later pass reaches the rest.
func (h *Hub) recheckRecords(ctx context.Context, c *conn, may func(context.Context, string) (bool, error)) {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	h.mu.Lock()
	records := slices.Collect(maps.Keys(c.records))
	h.mu.Unlock()
	for _, rec := range records {
		if ctx.Err() != nil {
			return
		}
		if ok, err := may(ctx, rec); err != nil || ok {
			continue
		}
		h.mu.Lock()
		if c.records[rec] {
			h.leaveLocked(c, rec)
			// The tab forgets the peers it was shown there.
			for p := range h.byRecord[rec] {
				h.send(c, frame(Event{Type: "gone", Record: rec, Conn: p.id}))
			}
		}
		h.mu.Unlock()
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

// countLocked adds n (negative to free) to the draft bytes held from c.
func (h *Hub) countLocked(c *conn, n int) {
	c.bytes += n
	h.bytes += n
	if h.userBytes[c.user.ID] += n; h.userBytes[c.user.ID] == 0 {
		delete(h.userBytes, c.user.ID)
	}
}

func (d draft) size() int {
	if d.Text == nil {
		return 0
	}
	return len(*d.Text)
}

func (h *Hub) leaveLocked(c *conn, rec string) {
	for _, d := range c.drafts[rec] {
		h.countLocked(c, -d.size())
	}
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

// turn waits until no other save of the field is being looked up. A field's saves are read and
// announced one at a time, so every tab hears of them in the order the record held them; other
// fields do not wait. ok is false when ctx ended first. Call done either way.
func (h *Hub) turn(ctx context.Context, field string) (done func(), ok bool) {
	for {
		h.mu.Lock()
		before := h.saving[field]
		if before == nil {
			mine := make(chan struct{})
			h.saving[field] = mine
			h.mu.Unlock()
			return func() {
				h.mu.Lock()
				delete(h.saving, field)
				h.mu.Unlock()
				close(mine)
			}, true
		}
		h.mu.Unlock()
		select {
		case <-before:
		case <-ctx.Done():
			return func() {}, false
		}
	}
}

// typing takes a draft, a save or a cleared field from c and tells its peers. A status other
// than 0 refuses it.
func (h *Hub) typing(ctx context.Context, c *conn, op Op, now time.Time) (status int, code, msg string) {
	saved := op.Saved
	var holds *string // what the record holds, when it could be read
	if saved {
		ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
		defer cancel()
		done, ok := h.turn(ctx, op.Record+"\n"+op.Field)
		defer done()
		if ok {
			// Not under the hub lock: this reads the database.
			if text, err := h.stored(ctx, op.Record, op.Field); err == nil {
				holds = text
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !c.records[op.Record] {
		return http.StatusConflict, "conflict", "Join the record first"
	}
	fields := c.drafts[op.Record]
	if fields == nil {
		fields = map[string]draft{}
		c.drafts[op.Record] = fields
	}
	d := fields[op.Field]
	was := d.size()
	if op.Text == nil {
		op.Text = d.Text
	}
	if saved {
		// The saver hears what the record holds on the stream its peers' saves come on, so it can
		// tell which of those its own save replaced.
		h.send(c, frame(Event{Type: "saved", Record: op.Record, Field: op.Field, Text: holds}))
		// Peers hear of a save only when the record holds it, with the stored text. Handlers store
		// text as sent or trimmed, so surrounding space does not count. Anything else (never
		// saved, already replaced, could not be read) goes out as an ordinary update.
		if op.Saved = holds != nil && op.Text != nil && strings.TrimSpace(*holds) == strings.TrimSpace(*op.Text); op.Saved {
			op.Text = holds
		}
	}
	d.Editing, d.Saved, d.At, d.Text = op.Editing, op.Saved, now.UnixMilli(), op.Text
	forget := !d.Editing && !d.Saved
	if forget {
		// Left the field without saving: forget the draft.
		d.Text = nil
	}
	more := d.size() - was
	if more > 0 && (c.bytes+more > MaxTabBytes || h.userBytes[c.user.ID]+more > MaxUserBytes || h.bytes+more > MaxHubBytes) {
		return http.StatusRequestEntityTooLarge, "too_large", "Too much unsaved text is open"
	}
	h.countLocked(c, more)
	if forget {
		delete(fields, op.Field)
	} else {
		fields[op.Field] = d
	}
	cu := c.user
	b := frame(Event{Type: "state", Record: op.Record, Conn: c.id, User: &cu, Field: op.Field, Editing: d.Editing, Text: d.Text, Saved: d.Saved, At: d.At})
	for p := range h.byRecord[op.Record] {
		if p != c {
			h.send(p, b)
		}
	}
	return 0, "", ""
}

// Op is one post from a tab.
type Op struct {
	Conn   string `json:"conn"`
	Op     string `json:"op"` // join, typing, leave
	Record string `json:"record"`
	Field  string `json:"field"`
	// typing: whether the cursor is in the field, the draft (omitted = unchanged), and
	// whether this text was just saved.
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
		joined := c.records[op.Record]
		h.mu.Unlock()
		if !joined {
			writeErr(w, http.StatusConflict, "conflict", "Join the record first")
			return
		}
		if status, code, msg := h.typing(r.Context(), c, op, now); status != 0 {
			writeErr(w, status, code, msg)
			return
		}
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
