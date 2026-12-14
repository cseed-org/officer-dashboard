//go:build linux

// dashboard-backup is the static container backup and stopped-volume maintenance tool.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"
	sqlite "github.com/mattn/go-sqlite3"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/backupstatus"
	"officerdashboard/internal/drivebackup"
	discord "officerdashboard/internal/notify"
	"officerdashboard/internal/setup/kit"
	"officerdashboard/internal/store"
)

const chunkSize = 1900000

var operationContext = context.Background()

type snapshot struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Chunks    int    `json:"chunks"`
}
type usage struct {
	Bytes      int64 `json:"bytes"`
	Writes     int   `json:"writes"`
	Uploads    int   `json:"uploads"`
	ByteLimit  int64 `json:"byte_limit"`
	WriteLimit int   `json:"write_limit"`
}
type sink struct {
	origin string
	client *http.Client
}

func newSink() (*sink, error) {
	origin := strings.TrimRight(setting("BACKUP_SINK_URL"), "/")
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "host.docker.internal"))) {
		return nil, diagnostic("sink requires HTTPS")
	}
	if setting("BACKUP_BEARER_SECRET") == "" {
		return nil, diagnostic("missing backup bearer")
	}
	return &sink{origin, &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (s *sink) request(path, method string, body any, result any) error {
	return s.requestContext(operationContext, path, method, body, result)
}

func (s *sink) requestContext(ctx context.Context, path, method string, body any, result any) error {
	var data []byte
	if b, ok := body.([]byte); ok {
		data = b
	} else if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, s.origin+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+setting("BACKUP_BEARER_SECRET"))
	req.Header.Set("CF-Access-Client-Id", setting("BACKUP_ACCESS_CLIENT_ID"))
	req.Header.Set("CF-Access-Client-Secret", setting("BACKUP_ACCESS_CLIENT_SECRET"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return diagnostic("backup sink request failed; check network and sink configuration")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return statusError(resp.StatusCode)
	}
	if target, ok := result.(*[]byte); ok {
		*target, err = io.ReadAll(io.LimitReader(resp.Body, chunkSize+1))
		if len(*target) > chunkSize {
			return diagnostic("oversize downloaded chunk")
		}
		return err
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 100000)).Decode(result)
	}
	return nil
}

// statusError is a sink answer outside 2xx.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("backup sink returned status %d", int(e)) }

func (s *sink) list() ([]snapshot, error) {
	var result []snapshot
	err := s.request("/snapshots", "GET", nil, &result)
	return result, err
}

// checkSink reports whether the sink would take a backup now, for scripts/update to ask while
// production still runs. It only reads: pruning and the size of the snapshot are left to the
// backup itself.
func checkSink() error {
	s, err := newSink()
	if err != nil {
		return err
	}
	var u usage
	if err = s.request("/usage", "GET", nil, &u); err != nil {
		return err
	}
	// 120 writes is what upload reserves for the smallest snapshot.
	if u.Uploads >= 200 || u.Writes+120 > u.WriteLimit {
		return diagnostic("daily backup budget exhausted")
	}
	return nil
}

// diagnostic is reserved for fixed, application-authored reasons.
type diagnostic string

func (e diagnostic) Error() string { return string(e) }

// sanitize only renders known error types. For other errors, the host journal
// gets the type because the message may contain sensitive data.
func sanitize(err error, journal io.Writer) string {
	var detail diagnostic
	var status statusError
	var errno syscall.Errno
	var dbErr sqlite.Error
	var syntax *json.SyntaxError
	var field *json.UnmarshalTypeError
	switch {
	case errors.As(err, &detail):
		return detail.Error()
	case errors.As(err, &status):
		return status.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	case errors.As(err, &dbErr):
		return "SQLite: " + dbErr.Code.Error()
	case errors.As(err, &errno):
		return errno.Error()
	case errors.As(err, &syntax), errors.As(err, &field):
		return "invalid JSON in backup sink response"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "incomplete data"
	default:
		for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(err) {
			err = cause
		}
		fmt.Fprintf(journal, "backup error type: %s\n", reflect.TypeOf(err))
		return "unexpected error; check the backup configuration and local storage"
	}
}

func failureMessage(command string, err error) string {
	return "Backup " + command + " failed: " + sanitize(err, os.Stderr)
}

func notify(message string) { notifyFor("host.backup.failed", message) }

func notifyFor(id, message string) {
	fmt.Fprintln(os.Stderr, message)
	if !discordEnabled(id) {
		return
	}
	if endpoint := setting("DISCORD_WEBHOOK_URL"); endpoint != "" {
		if err := discord.PostContent(context.Background(), nil, endpoint, message); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}

func digest(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, f)
	return hex.EncodeToString(hash.Sum(nil)), size, err
}
func (s *sink) download(m snapshot, path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".dashboard-download-*")
	if err != nil {
		return err
	}
	temporary := f.Name()
	defer os.Remove(temporary)
	hash := sha256.New()
	var total int64
	for n := 0; n < m.Chunks; n++ {
		var body []byte
		err = s.request(fmt.Sprintf("/snapshots/%s/chunks/%d", m.ID, n), "GET", nil, &body)
		if err != nil {
			break
		}
		var size int
		size, err = io.MultiWriter(f, hash).Write(body)
		total += int64(size)
		if err != nil {
			break
		}
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil && (total != m.Size || hex.EncodeToString(hash.Sum(nil)) != m.SHA256) {
		err = diagnostic("ciphertext checksum mismatch")
	}
	if err != nil {
		return err
	}
	// A hard link publishes the verified inode atomically without replacing a destination.
	return os.Link(temporary, path)
}
func (s *sink) upload(path, kind string, schedule backupcadence.D1) (snapshot, error) {
	sha, size, err := digest(path)
	if err != nil {
		return snapshot{}, err
	}
	if size < 1 || size > 13*chunkSize {
		return snapshot{}, diagnostic("snapshot exceeds 24.7 MB; upload skipped")
	}
	chunks := int((size + chunkSize - 1) / chunkSize)
	allocation := 2 * ((size+4095)/4096*4096 + int64(chunks)*8192 + 16384)
	var u usage
	prune := map[string]int64{"hourly": 48, "reserve": allocation}
	history := int64(46) // 30 daily, 12 monthly recovery points and four membership exports
	if schedule.Mode != backupcadence.D1Daily {
		history += 48
	} else {
		prune["hourly_max_age_hours"] = 48
	}
	if err = s.request("/prune", "POST", prune, nil); err != nil {
		return snapshot{}, err
	}
	if err = s.request("/usage", "GET", nil, &u); err != nil {
		return snapshot{}, err
	}
	if schedule.Mode != backupcadence.D1Daily && (u.Bytes+allocation > 350000000 || allocation*history > 450000000) {
		notifyFor("host.backup.pressure", "Backup storage pressure: falling back to 24 hourly snapshots")
		prune["hourly"] = 24
		if err = s.request("/prune", "POST", prune, &u); err != nil {
			return snapshot{}, err
		}
	}
	writes := 100 + 20*chunks
	if u.Bytes+allocation >= 350000000 || u.Writes+writes+50000 >= 70000 {
		notifyFor("host.backup.budget", "Backup usage reached 70% of a free-tier limit")
	}
	if u.Bytes+allocation > u.ByteLimit || u.Writes+writes > u.WriteLimit || u.Uploads >= 200 {
		notifyFor("host.backup.blocked", "BACKUP BLOCKED: reservation or daily budget exhausted; operator action required if storage remains full")
		return snapshot{}, diagnostic("backup budget exhausted; upload skipped")
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return snapshot{}, err
	}
	m := snapshot{ID: hex.EncodeToString(id), Kind: kind, SHA256: sha, Size: size, Chunks: chunks}
	if err = s.request("/snapshots", "POST", m, nil); err != nil {
		return m, err
	}
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	for n := 0; n < chunks; n++ {
		data, readErr := io.ReadAll(io.LimitReader(f, chunkSize))
		if readErr != nil {
			return m, readErr
		}
		if err = s.request(fmt.Sprintf("/snapshots/%s/chunks/%d", m.ID, n), "PUT", data, nil); err != nil {
			return m, err
		}
	}
	var committed snapshot
	if err = s.request("/snapshots/"+m.ID+"/commit", "POST", nil, &committed); err != nil {
		return m, err
	}
	if committed.SHA256 != sha {
		return m, diagnostic("remote checksum mismatch")
	}
	verify := path + ".verify"
	defer os.Remove(verify)
	return m, s.download(m, verify)
}
func dbPath() string {
	if p := setting("DB_PATH"); p != "" {
		return p
	}
	return "/data/dashboard.db"
}

// openDB opens a database as a SQLite URI with mode ro, rw or rwc, or as immutable: read
// only the file itself, never a WAL or journal beside it, and create nothing.
func openDB(path, mode string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := url.Values{"_busy_timeout": {"5000"}, "mode": {mode}}
	if mode == "immutable" {
		q.Set("mode", "ro")
		q.Set("immutable", "1")
	}
	u.RawQuery = q.Encode()
	return sql.Open("sqlite3", u.String())
}
func integrity(path string) error {
	db, err := openDB(path, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	return checkIntegrity(db)
}

func checkIntegrity(db *sql.DB) error {
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return diagnostic("SQLite integrity check failed")
	}
	return nil
}
func copyDatabase(source, target string) error { return copyDatabaseFrom(source, "ro", target) }

func copyDatabaseFrom(source, mode, target string) error {
	src, err := openDB(source, mode)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := openDB(target, "rwc")
	if err != nil {
		return err
	}
	defer dst.Close()
	ctx := operationContext
	sc, err := src.Conn(ctx)
	if err != nil {
		return err
	}
	defer sc.Close()
	dc, err := dst.Conn(ctx)
	if err != nil {
		return err
	}
	defer dc.Close()
	err = dc.Raw(func(d any) error {
		return sc.Raw(func(s any) error {
			backup, err := d.(*sqlite.SQLiteConn).Backup("main", s.(*sqlite.SQLiteConn), "main")
			if err != nil {
				return err
			}
			for {
				if err := ctx.Err(); err != nil {
					backup.Finish()
					return err
				}
				done, stepErr := backup.Step(256)
				if stepErr != nil {
					backup.Finish()
					return stepErr
				}
				if done {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			return backup.Finish()
		})
	})
	// Release the borrowed connection before querying through the pool.
	dc.Close()
	sc.Close()
	if err != nil {
		return err
	}
	return integrity(target)
}

// checkpointVersion is what scripts/update requires of cleanup, checkpoint and rollback, and the
// value of the officerdashboard.checkpoint label in server/Dockerfile.
const checkpointVersion = "1"

// updateToolVersion is what scripts/update also requires before it starts a new update: cleanup
// that keeps a checkpoint the update did not save, and sink-check. It is the value of the
// officerdashboard.update-tool label. checkpointVersion stays as it is, because the updater of
// an older checkout takes any other value for an unsafe tool.
const updateToolVersion = "1"

// partialSuffix marks a checkpoint that is still being written. Rollback never reads it, and
// the next checkpoint or cleanup removes one that a crash left behind.
const partialSuffix = ".partial"

func checkpointPath() string { return filepath.Join(filepath.Dir(dbPath()), ".update-before.db") }

// checkpointRecord says which update .update-before.db belongs to and what its bytes are, so
// the file of an earlier update is never taken for this one's. Restored is set once the live
// database is that checkpoint again: the previous app may have written to it since, so it must
// not be restored a second time.
type checkpointRecord struct {
	Transaction string `json:"transaction"`
	SHA256      string `json:"sha256"`
	Restored    bool   `json:"restored"`
}

func checkpointRecordPath() string {
	return filepath.Join(filepath.Dir(dbPath()), ".update-before.json")
}

func writeCheckpointRecord(record checkpointRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	next := checkpointRecordPath() + ".next"
	if err = os.WriteFile(next, data, 0600); err != nil {
		return err
	}
	if err = syncPath(next); err != nil {
		return err
	}
	if err = os.Rename(next, checkpointRecordPath()); err != nil {
		return err
	}
	return syncPath(filepath.Dir(checkpointRecordPath()))
}

// readCheckpointRecord returns nil when there is no record: dashboard 1.0.0 and older did
// not write one.
func readCheckpointRecord() (*checkpointRecord, error) {
	data, err := os.ReadFile(checkpointRecordPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record := new(checkpointRecord)
	if err = json.Unmarshal(data, record); err != nil {
		return nil, diagnostic(".update-before.json is not readable; the live database was not touched")
	}
	return record, nil
}

// unownedCheckpoint is also what scripts/update looks for to name the copy in its alert.
const unownedCheckpoint = diagnostic("an earlier copy of the database, .update-before.db, could not be matched to the update that saved it; it was kept")

// cleanupCheckpoint removes the checkpoint of the named update, or with leftover that of any
// earlier one; scripts/update uses leftover only while no update is open. Both keep a file that
// no update is known to have saved: it may be the only copy of its kind. Without either it
// removes a checkpoint saved by hand and leaves a recorded update's alone. It removes only what
// was there when it was started: a checkpoint published while it waited for the lock belongs to
// a newer command. And a leftover is not in use, so leftover keeps a recorded checkpoint if the
// lock was taken.
func cleanupCheckpoint(args []string) error {
	leftover := len(args) == 1 && args[0] == "--leftover"
	transaction := ""
	if !leftover {
		var err error
		if transaction, err = transactionOption(args); err != nil {
			return err
		}
	}
	current := func() checkpointRecord {
		record, err := readCheckpointRecord()
		if err != nil {
			return checkpointRecord{Transaction: "unreadable"} // never equals an ID: so the checkpoint is kept
		}
		if record == nil {
			return checkpointRecord{}
		}
		return *record
	}
	before := current()
	waited := lockTaken()
	return locked(func() error {
		record := current()
		if leftover && waited && record != (checkpointRecord{}) {
			return diagnostic("another backup command was running, so the checkpoint may be in use; nothing was removed")
		}
		if record.Transaction != before.Transaction || record.SHA256 != before.SHA256 {
			return diagnostic("a newer checkpoint was saved while cleanup waited; nothing was removed")
		}
		if !leftover && record.Transaction != transaction && transactionID.MatchString(record.Transaction) {
			return diagnostic("the checkpoint belongs to an update; pass --transaction with the ID in update-recovery-required.json; nothing was removed")
		}
		byHand := !leftover && transaction == "" && record.Transaction == ""
		if !byHand && !savedByUpdate(record) {
			return unownedCheckpoint
		}
		if err := removeDatabase(filepath.Join(filepath.Dir(dbPath()), ".migration-check.db")); err != nil {
			return err
		}
		return removeCheckpoint()
	})
}

// savedByUpdate reports whether the checkpoint is the file that an update recorded. The ID alone
// does not show that: the record is written before the checkpoint gets its name, and stays when
// another file takes its place. Without a checkpoint there is nothing to mistake.
func savedByUpdate(record checkpointRecord) bool {
	info, err := os.Lstat(checkpointPath())
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() || !transactionID.MatchString(record.Transaction) {
		return false
	}
	sha, _, err := digest(checkpointPath())
	return err == nil && sha == record.SHA256
}

var transactionID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// transactionOption reads the optional --transaction ID that scripts/update keeps in its
// recovery marker.
func transactionOption(args []string) (string, error) {
	flags := flag.NewFlagSet("maintenance", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	transaction := flags.String("transaction", "", "update transaction from the recovery marker")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return "", diagnostic("invalid options; use --transaction with the ID in update-recovery-required.json")
	}
	if *transaction != "" && !transactionID.MatchString(*transaction) {
		return "", diagnostic("invalid transaction; use the ID in update-recovery-required.json")
	}
	return *transaction, nil
}

// removeCheckpoint removes every trace of a checkpoint and returns once that is on disk, so
// that power loss cannot bring an old checkpoint back beside a newer update's marker.
func removeCheckpoint() error {
	for _, path := range []string{checkpointPath(), checkpointPath() + partialSuffix, checkpointRecordPath(), checkpointRecordPath() + ".next"} {
		if err := removeDatabase(path); err != nil {
			return err
		}
	}
	return syncPath(filepath.Dir(checkpointPath()))
}

// removeDatabase removes a closed temporary database and the files SQLite keeps beside it. A
// journal or WAL left behind would be applied to the next database of the same name.
func removeDatabase(path string) error {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// verifyCheckpoint accepts only a complete dashboard database. The integrity check alone is
// not enough: an empty file passes it, and so does any other program's database. Every
// dashboard version has the first migration and these tables. It reads only the bytes that the
// checksum covers.
func verifyCheckpoint(path string) error {
	db, err := openDB(path, "immutable")
	if err != nil {
		return err
	}
	defer db.Close()
	if err = checkIntegrity(db); err != nil {
		return err
	}
	var migrations, tables int
	if err = db.QueryRow(`SELECT (SELECT count(*) FROM schema_migrations WHERE name = '0000_init.sql'),
		(SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name IN
			('accounts', 'audit_log', 'journal_entries', 'purchase_requests', 'service_tokens', 'users'))`).Scan(&migrations, &tables); err != nil {
		return err
	}
	if migrations != 1 || tables != 6 {
		return diagnostic("not a dashboard database")
	}
	return nil
}

// linkCheckpoint is replaced in tests, to let another file take the name first.
var linkCheckpoint = os.Link

// publishCheckpoint copies the stopped database to .update-before.db. That name only ever
// holds a verified copy that is on disk, and an existing checkpoint is never replaced. Call
// it with the backup lock held: the temporary name is fixed.
func publishCheckpoint(transaction string) error {
	checkpoint, partial := checkpointPath(), checkpointPath()+partialSuffix
	if _, err := os.Lstat(checkpoint); err == nil {
		return diagnostic("a .update-before.db checkpoint already exists and was kept")
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := removeCheckpoint(); err != nil {
		return err
	}
	defer removeDatabase(partial)
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	f.Close()
	if err = copyDatabase(dbPath(), partial); err != nil {
		return err
	}
	if err = verifyCheckpoint(partial); err != nil {
		return diagnostic("the live database could not be copied as a complete dashboard database")
	}
	if err = syncPath(partial); err != nil {
		return err
	}
	sha, _, err := digest(partial)
	if err != nil {
		return err
	}
	if err = writeCheckpointRecord(checkpointRecord{Transaction: transaction, SHA256: sha}); err != nil {
		return err
	}
	// A hard link publishes the verified inode atomically without replacing a destination.
	if err = linkCheckpoint(partial, checkpoint); err != nil {
		return err
	}
	return syncPath(filepath.Dir(checkpoint))
}

// restoreCheckpoint puts .update-before.db back as the live database. Nothing live changes
// until the checkpoint is known to be usable. SQLite then writes the copy as one transaction
// through the live WAL, so an interrupted restore leaves either the live database as it was or
// the complete copy, and can be repeated. Call it with the backup lock held.
func restoreCheckpoint(transaction string) error {
	if _, err := os.Stat(checkpointPath()); os.IsNotExist(err) {
		return diagnostic("there is no .update-before.db checkpoint; the live database was not touched")
	} else if err != nil {
		return err
	}
	// A checkpoint is one complete file. Anything beside it is from an unfinished copy or from
	// elsewhere, and SQLite would take it for part of the database.
	for _, suffix := range []string{"-journal", "-wal"} {
		if info, err := os.Stat(checkpointPath() + suffix); err == nil && info.Size() > 0 {
			return diagnostic("there is an unexpected .update-before.db" + suffix + " file beside the checkpoint; the live database was not touched")
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	record, err := readCheckpointRecord()
	if err != nil {
		return err
	}
	if record == nil && transaction != "" {
		return diagnostic(".update-before.db has no record of this update; the live database was not touched")
	}
	if record != nil {
		if record.Transaction != transaction {
			return diagnostic(".update-before.db belongs to another update than --transaction names; the live database was not touched")
		}
		if record.Restored {
			fmt.Println("The original database was already restored; the live database was not touched.")
			return nil
		}
		sha, _, err := digest(checkpointPath())
		if err != nil {
			return err
		}
		if sha != record.SHA256 {
			return diagnostic(".update-before.db is not the file this update saved; the live database was not touched")
		}
	}
	if err := verifyCheckpoint(checkpointPath()); err != nil {
		return diagnostic(".update-before.db could not be verified as a complete dashboard database; the live database was not touched")
	}
	if record == nil {
		sha, _, err := digest(checkpointPath())
		if err != nil {
			return err
		}
		record = &checkpointRecord{SHA256: sha}
	}
	if err := copyDatabaseFrom(checkpointPath(), "immutable", dbPath()); err != nil {
		return err
	}
	// The restored database must be on disk before the record says that it is.
	for _, path := range []string{dbPath(), dbPath() + "-wal", filepath.Dir(dbPath())} {
		if err := syncPath(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	record.Restored = true
	return writeCheckpointRecord(*record)
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

type cancelReader struct{ io.Reader }

func (r cancelReader) Read(p []byte) (int, error) {
	if err := operationContext.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// recipientSet reports whether BACKUP_AGE_RECIPIENT holds a recipient age accepts: the
// template placeholder (age1...) and an empty value do not (review F-6 of #134).
func recipientSet() bool {
	_, err := age.ParseX25519Recipient(setting("BACKUP_AGE_RECIPIENT"))
	return err == nil
}

func encrypt(source, target string) error {
	recipient, err := age.ParseX25519Recipient(setting("BACKUP_AGE_RECIPIENT"))
	if err != nil && kit.IsPostQuantumRecipient(setting("BACKUP_AGE_RECIPIENT")) {
		return diagnostic("BACKUP_AGE_RECIPIENT is a post-quantum age1pq1… recipient, which backups do not use (age 1.4 and later make these by default): " +
			kit.KeygenFix + " on the recovery workstation, then put its age1… recipient in backup.env")
	}
	if err != nil {
		return diagnostic("invalid public age recipient")
	}
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	sealed, err := age.Encrypt(out, recipient)
	if err != nil {
		return err
	}
	zipped := gzip.NewWriter(sealed)
	if _, err = io.Copy(zipped, cancelReader{src}); err != nil {
		return err
	}
	if err = zipped.Close(); err != nil {
		return err
	}
	if err = sealed.Close(); err != nil {
		return err
	}
	return out.Sync()
}

// backupWithPublish takes an encrypted snapshot and uploads it to the D1 sink.
// publish, when set, also hands the same ciphertext to the dashboard's Drive uploader
// through the outbox; its failure only alerts and never stops the D1 copy.
func backupWithPublish(schedule backupcadence.D1, kind string, publish func(string) error) (snapshot, error) {
	work, err := os.MkdirTemp(filepath.Dir(dbPath()), "backup-")
	if err != nil {
		return snapshot{}, err
	}
	defer os.RemoveAll(work)
	if err = copyDatabase(dbPath(), filepath.Join(work, "snapshot.db")); err != nil {
		return snapshot{}, err
	}
	encrypted := filepath.Join(work, "snapshot.age")
	if err = encrypt(filepath.Join(work, "snapshot.db"), encrypted); err != nil {
		return snapshot{}, err
	}
	if publish != nil {
		if err := publish(encrypted); err != nil {
			if errors.Is(err, context.Canceled) {
				return snapshot{}, err
			}
			notifyFor("host.backup.outbox-failed", "Drive backup outbox publish failed ("+sanitize(err, os.Stderr)+"); the D1 snapshot continues")
		}
	}
	s, err := newSink()
	if err != nil {
		return snapshot{}, err
	}
	return s.upload(encrypted, kind, schedule)
}

// outboxManifest is the sidecar's description of one ciphertext waiting for the Drive
// uploader. The data file lands first, the manifest last, so the uploader's hourly pass
// never acts on a half-published pair.
type outboxManifest struct {
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Created string `json:"created"`
	Kind    string `json:"kind"`
}

// driveOutboxDir is the handoff directory the dashboard container reads. Both containers
// mount the same data volume (compose.cloudflare.yml), so it needs no new volume.
func driveOutboxDir() string {
	return filepath.Join(filepath.Dir(dbPath()), "drive-outbox")
}

// The marker survives the uploader deleting the files for a completed period.
func driveOutboxMarker(schedule backupcadence.Drive) string {
	period := "month"
	if schedule == backupcadence.DriveWeekly {
		period = "week"
	}
	return filepath.Join(filepath.Dir(dbPath()), ".drive-outbox-"+period)
}

func driveOutboxPeriod(schedule backupcadence.Drive) string {
	body, err := os.ReadFile(driveOutboxMarker(schedule))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(body))
}

const driveOutboxReplaced = " replaced"

func driveOutboxPublisher(schedule backupcadence.Drive, now time.Time) func(string) error {
	period := schedule.Period(now)
	if period == "" {
		return nil
	}
	marker := period
	switch driveOutboxPeriod(schedule) {
	case period + driveOutboxReplaced:
		return nil
	case period:
		// Replace a pair that the uploader set aside as damaged, but only once: a cause that
		// repeats must not publish at every backup.
		pair := filepath.Join(driveOutboxDir(), "dashboard-"+period)
		_, rejected := os.Stat(pair + ".db.gz.age.rejected")
		_, waiting := os.Stat(pair + ".json")
		if rejected != nil || waiting == nil {
			return nil
		}
		marker += driveOutboxReplaced
	}
	return func(encrypted string) error {
		if err := publishDriveOutbox(encrypted, period, now, schedule); err != nil {
			return err
		}
		return publishBytes([]byte(marker+"\n"), driveOutboxMarker(schedule), 0600)
	}
}

// publishDriveOutbox hands a snapshot and its manifest to the Drive uploader.
func publishDriveOutbox(encrypted, period string, now time.Time, schedule backupcadence.Drive) error {
	dir := driveOutboxDir()
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	sha, size, err := digest(encrypted)
	if err != nil {
		return err
	}
	name := "dashboard-" + period + ".db.gz.age"
	sidecar := filepath.Join(dir, "dashboard-"+period+".json")
	if _, err := os.Stat(sidecar); err == nil {
		return nil // A previous publish can succeed before writing the marker.
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = publishFile(encrypted, filepath.Join(dir, name)); err != nil {
		return err
	}
	manifest, err := json.Marshal(outboxManifest{SHA256: sha, Size: size, Created: now.UTC().Format(time.RFC3339), Kind: string(schedule)})
	if err != nil {
		return err
	}
	if err = publishBytes(manifest, sidecar, 0640); err != nil {
		return err
	}
	return capDriveOutbox(dir, len(period), 3)
}

// publishFile places source at target atomically (same-directory temp, then rename) with
// mode 0640: a hard link when the outbox shares the filesystem, a streamed copy otherwise.
func publishFile(source, target string) error {
	temp, err := os.CreateTemp(filepath.Dir(target), ".publish-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	temp.Close()
	if err = os.Remove(name); err != nil {
		return err
	}
	defer os.Remove(name)
	if err = os.Link(source, name); err != nil {
		in, err := os.Open(source)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, cancelReader{in})
		syncErr := out.Sync()
		closeErr := out.Close()
		switch {
		case copyErr != nil:
			return copyErr
		case syncErr != nil:
			return syncErr
		case closeErr != nil:
			return closeErr
		}
	}
	if err := os.Chmod(name, 0640); err != nil {
		return err
	}
	return os.Rename(name, target)
}

// publishBytes writes data to target atomically (same-directory temp, fsync, rename).
func publishBytes(data []byte, target string, mode os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(target), ".publish-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, target)
}

// capDriveOutbox keeps at most keep ciphertext files, deleting the oldest (their names
// sort chronologically) together with their manifests. A file evicted while it still
// waits for the Drive upload is called out: Drive backups are silently falling behind.
func capDriveOutbox(dir string, periodLength, keep int) error {
	matches, err := filepath.Glob(filepath.Join(dir, "dashboard-"+strings.Repeat("?", periodLength)+".db.gz.age"))
	if err != nil {
		return err
	}
	sort.Strings(matches)
	for len(matches) > keep {
		victim := matches[0]
		matches = matches[1:]
		if err := os.Remove(victim); err != nil {
			return err
		}
		manifest := strings.TrimSuffix(victim, ".db.gz.age") + ".json"
		if err := os.Remove(manifest); err != nil && !os.IsNotExist(err) {
			return err
		}
		notifyFor("host.backup.outbox-dropped", "Drive outbox dropped un-uploaded snapshot "+filepath.Base(victim)+": the dashboard has not uploaded queued Drive backups")
	}
	return nil
}

// Called under the backup lock so no other sidecar can publish while obsolete
// pairs are being removed. Clearing an evicted period's marker allows a later
// switch back to publish again within that period.
func evictInactiveDriveOutbox(active backupcadence.Drive) error {
	dir := driveOutboxDir()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, schedule := range []backupcadence.Drive{backupcadence.DriveWeekly, backupcadence.DriveMonthly} {
		if schedule == active {
			continue
		}
		marker := strings.TrimSuffix(driveOutboxPeriod(schedule), driveOutboxReplaced)
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasSuffix(name, ".json") {
				name = strings.TrimSuffix(name, ".json") + ".db.gz.age"
			}
			if !entry.Type().IsRegular() || !drivebackup.IsQueuedSnapshot(name, schedule) {
				continue
			}
			base := strings.TrimSuffix(name, ".db.gz.age")
			if base == "dashboard-"+marker {
				if err := os.Remove(driveOutboxMarker(schedule)); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func membership(schedule backupcadence.D1) error {
	account, database := setting("BACKUP_MEMBERSHIP_ACCOUNT_ID"), setting("BACKUP_MEMBERSHIP_DATABASE_ID")
	endpoint := "https://api.cloudflare.com/client/v4/accounts/" + url.PathEscape(account) + "/d1/database/" + url.PathEscape(database) + "/export"
	client := &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	bookmark := ""
	for attempt := 0; attempt < 60; attempt++ {
		payload := map[string]string{"output_format": "polling"}
		if bookmark != "" {
			payload["current_bookmark"] = bookmark
		}
		body, _ := json.Marshal(payload)
		req, _ := http.NewRequestWithContext(operationContext, "POST", endpoint, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+setting("BACKUP_MEMBERSHIP_API_TOKEN"))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			return diagnostic("membership export request failed")
		}
		var r struct {
			Success bool `json:"success"`
			Result  struct {
				Status   string `json:"status"`
				Bookmark string `json:"at_bookmark"`
				Result   struct {
					URL string `json:"signed_url"`
				} `json:"result"`
			} `json:"result"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 100000)).Decode(&r)
		resp.Body.Close()
		if errors.Is(err, context.Canceled) {
			return err
		}
		if err != nil || !r.Success || r.Result.Status == "error" {
			return diagnostic("membership export rejected")
		}
		if r.Result.Status == "complete" {
			u, err := url.Parse(r.Result.Result.URL)
			if err != nil || u.Scheme != "https" {
				return diagnostic("invalid export URL")
			}
			work, err := os.MkdirTemp(filepath.Dir(dbPath()), "membership-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(work)
			downloadRequest, err := http.NewRequestWithContext(operationContext, "GET", u.String(), nil)
			if err != nil {
				return err
			}
			resp, err = client.Do(downloadRequest)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return err
				}
				return diagnostic("membership download failed")
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				return diagnostic("membership download rejected")
			}
			path := filepath.Join(work, "membership.sql")
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			size, err := io.Copy(f, io.LimitReader(resp.Body, 500000001))
			f.Close()
			if err != nil {
				return err
			}
			if size > 500000000 {
				return diagnostic("membership export too large")
			}
			encrypted := filepath.Join(work, "membership.age")
			if err = encrypt(path, encrypted); err != nil {
				return err
			}
			s, err := newSink()
			if err != nil {
				return err
			}
			_, err = s.upload(encrypted, "d1-weekly", schedule)
			return err
		}
		bookmark = r.Result.Bookmark
		if err := pause(5 * time.Second); err != nil {
			return err
		}
	}
	return diagnostic("membership export timed out")
}
func scheduled(schedule backupcadence.D1, drive backupcadence.Drive, now time.Time) error {
	if _, err := os.Stat(dbPath()); os.IsNotExist(err) {
		output := dbPath() + ".recovery.age"
		s, err := newSink()
		if err != nil {
			return err
		}
		all, err := s.list()
		if err != nil {
			return err
		}
		// A staged file is trusted only if it still matches a committed manifest.
		if sha, size, err := digest(output); err == nil {
			for _, m := range all {
				if m.Kind != "d1-weekly" && m.Size == size && m.SHA256 == sha {
					return nil
				}
			}
		}
		if err := os.Remove(output); err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, m := range all {
			if m.Kind != "d1-weekly" {
				return s.download(m, output)
			}
		}
		return diagnostic("no recovery snapshot available")
	}
	if s, err := newSink(); err == nil {
		checkSinkRevision(s) // alerts only; never stops the backup
	}
	kind := "daily"
	if schedule.Mode != backupcadence.D1Daily {
		kind = "hourly"
	}
	m, err := backupWithPublish(schedule, kind, driveOutboxPublisher(drive, now))
	// The note the setup page reads (internal/backupstatus): advisory, so a failure to
	// write it never fails the backup.
	_ = backupstatus.Record(filepath.Dir(dbPath()), now, err == nil, recipientSet())
	if err != nil {
		return err
	}
	if err = followUp(schedule, m.ID, now); err != nil {
		return followUpError{err, m.ID}
	}
	return nil
}

// followUpError says that the snapshot is stored but the work after it failed.
type followUpError struct {
	error
	snapshot string
}

func (e followUpError) Unwrap() error { return e.error }

// followUp promotes the snapshot when it is the first of its UTC day and takes the weekly
// membership export when it is due. It can be repeated: the sink says what is missing.
func followUp(schedule backupcadence.D1, snapshotID string, now time.Time) error {
	membershipConfigured := setting("BACKUP_MEMBERSHIP_API_TOKEN") != ""
	if schedule.Mode == backupcadence.D1Daily && !membershipConfigured {
		return nil
	}
	s, err := newSink()
	if err != nil {
		return err
	}
	all, err := s.list()
	if err != nil {
		return err
	}
	now = now.UTC()
	day := now.Format("2006-01-02")
	weekday := (int(now.Weekday()) + 6) % 7
	week := now.AddDate(0, 0, -weekday).Format("2006-01-02")
	daily, weekly := false, false
	for _, m := range all {
		if m.Kind == "daily" && strings.HasPrefix(m.CreatedAt, day) {
			daily = true
		}
		if m.Kind == "d1-weekly" && m.CreatedAt >= week {
			weekly = true
		}
	}
	if schedule.Mode != backupcadence.D1Daily && !daily {
		if err = s.request("/snapshots/"+snapshotID+"/promote", "POST", nil, nil); err != nil {
			return err
		}
	}
	if !weekly && membershipConfigured {
		return membership(schedule)
	}
	return nil
}
func currentBackupSettings(initialize bool) (backupcadence.Settings, bool, error) {
	path := dbPath()
	_, err := os.Stat(path)
	if os.IsNotExist(err) {
		s, err := initialBackupSettings()
		return s, false, err
	}
	if err != nil {
		return backupcadence.Settings{}, true, err
	}
	db, err := openDB(path, "ro")
	if err != nil {
		return backupcadence.Settings{}, true, err
	}
	s, installed, initialized, err := store.ReadBackupSettings(operationContext, db)
	db.Close()
	if err != nil || initialized {
		return s, true, err
	}
	s, err = initialBackupSettings()
	if err != nil || !installed || !initialize {
		return s, true, err
	}
	db, err = openDB(path, "rw")
	if err != nil {
		return s, true, err
	}
	defer db.Close()
	s, err = store.InitializeBackupSettings(operationContext, db, s)
	return s, true, err
}

func initialBackupSettings() (backupcadence.Settings, error) {
	s, err := backupcadence.FromEnv(setting)
	if err != nil {
		return s, diagnostic(err.Error())
	}
	return s, nil
}

func loop() error {
	ctx, cancel := context.WithCancel(operationContext)
	defer cancel()
	go relayDiscordSettings(ctx)
	return runBackupLoop(func() (backupcadence.Settings, bool, error) {
		return currentBackupSettings(true)
	}, time.Now, pause, notify)
}

func runBackupLoop(readSettings func() (backupcadence.Settings, bool, error), clock func() time.Time, wait func(time.Duration) error, alert func(string)) error {
	var lastAlert, retryAt, lastSnapshot, lastRecovery time.Time
	var lastSettingsAlert, lastOutboxAlert time.Time
	var prunedFor backupcadence.Drive
	// unfinished is the stored snapshot whose follow-up work failed. Only that work is tried
	// again, every hour until the next backup is due.
	unfinished := ""
	current := backupcadence.DefaultSettings()
	loaded := false
	for {
		settings, hasDB, err := readSettings()
		now := clock()
		if err != nil {
			var invalidDefault diagnostic
			if errors.Is(err, context.Canceled) || (!loaded && errors.As(err, &invalidDefault)) {
				return err
			}
			slot := current.D1().Slot(now)
			if !lastSettingsAlert.Equal(slot) {
				alert("Cannot read backup settings (" + sanitize(err, os.Stderr) + "). Continuing with the last known or default schedule.")
				lastSettingsAlert = slot
			}
		} else {
			if settings.D1() != current.D1() {
				retryAt, lastAlert = time.Time{}, time.Time{}
			}
			current, loaded = settings, true
			if prunedFor != current.DriveSchedule {
				prunedFor = ""
				err := locked(func() error { return evictInactiveDriveOutbox(current.DriveSchedule) })
				if err == nil {
					prunedFor = current.DriveSchedule
				} else if errors.Is(err, context.Canceled) {
					return err
				} else if slot := current.D1().Slot(now); !lastOutboxAlert.Equal(slot) {
					alert("Cannot evict Drive backups from a previous schedule: " + sanitize(err, os.Stderr))
					lastOutboxAlert = slot
				}
			}
		}
		schedule := current.D1()
		lastSuccess := lastRecovery
		if hasDB {
			lastSuccess = lastSnapshot
			if note, err := backupstatus.Read(filepath.Dir(dbPath())); err == nil && note != nil &&
				note.RecipientSet == recipientSet() && note.LastSuccess.After(lastSuccess) {
				lastSuccess = note.LastSuccess
			}
		}
		next := schedule.Next(now, lastSuccess)
		followUpOnly := unfinished != "" && next.After(now)
		if followUpOnly || retryAt.After(next) {
			next = retryAt
		}
		if !next.After(now) {
			err := locked(func() error {
				if followUpOnly {
					return followUp(schedule, unfinished, now)
				}
				return scheduled(schedule, current.DriveSchedule, now)
			})
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return err
				}
				var stored followUpError
				if errors.As(err, &stored) {
					unfinished, lastSnapshot = stored.snapshot, now
				}
				slot := schedule.Slot(now)
				if !lastAlert.Equal(slot) {
					alert(failureMessage("loop", err))
					lastAlert = slot
				}
				retryAt = clock().Truncate(time.Hour).Add(time.Hour)
				next = retryAt
			} else {
				switch {
				case followUpOnly: // the snapshot was stored earlier
				case hasDB:
					lastSnapshot = now
				default:
					lastRecovery = now
				}
				unfinished, retryAt = "", time.Time{}
				next = schedule.Slot(now).Add(schedule.Interval())
			}
		}
		// Poll the saved setting even when the next backup is hours away.
		if err := wait(min(time.Minute, next.Sub(clock()))); err != nil {
			return err
		}
	}
}

// lockTaken reports whether another command holds the backup lock right now.
func lockTaken() bool {
	f, err := os.OpenFile(filepath.Join(filepath.Dir(dbPath()), ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false // locked reports it
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == syscall.EWOULDBLOCK
}

func locked(fn func() error) error {
	f, err := os.OpenFile(filepath.Join(filepath.Dir(dbPath()), ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK {
			return err
		}
		if err = pause(100 * time.Millisecond); err != nil {
			return err
		}
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if err = reclaimWork(); err != nil {
		return err
	}
	return fn()
}
func run(args []string) error {
	if len(args) == 0 {
		return diagnostic("usage: dashboard-backup backup|loop|download|checkpoint|rollback|cleanup|membership|schedule|sink-check")
	}
	if args[0] == "checkpoint-version" {
		fmt.Println(checkpointVersion)
		return nil
	}
	if args[0] == "update-tool-version" {
		fmt.Println(updateToolVersion)
		return nil
	}
	if args[0] == "discord-setting" && len(args) == 2 {
		return printDiscordSetting(args[1])
	}
	if args[0] == "schedule" {
		s, _, err := currentBackupSettings(false)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(s)
	}
	if err := loadSecretFiles(); err != nil {
		return err
	}
	switch args[0] {
	case "verify-discord":
		var err error
		if discordEnabled("host.test.backup") {
			err = discord.PostContent(operationContext, nil, setting("DISCORD_WEBHOOK_URL"), "TEST: Backup service alert delivery test.")
		}
		s, workerErr := newSink()
		if workerErr == nil {
			var receipt struct{ OK bool }
			workerErr = s.request("/verify-discord", "POST", nil, &receipt)
			if workerErr == nil && !receipt.OK {
				workerErr = diagnostic("Worker did not confirm delivery")
			}
		}
		if workerErr != nil {
			fmt.Fprintln(os.Stderr, "Worker delivery test:", sanitize(workerErr, os.Stderr))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "Backup service delivery test:", err)
		}
		if err != nil || workerErr != nil {
			return diagnostic("Discord delivery check failed")
		}
		return nil
	case "loop":
		return loop()
	case "sink-check":
		return checkSink()
	case "backup":
		return locked(func() error {
			s, _, err := currentBackupSettings(false)
			if err != nil {
				return err
			}
			// The updater always takes a fresh snapshot outside the scheduled cadence.
			m, err := backupWithPublish(s.D1(), "hourly", nil)
			if err == nil {
				fmt.Println(m.ID)
			}
			return err
		})
	case "membership":
		return locked(func() error {
			s, _, err := currentBackupSettings(false)
			if err != nil {
				return err
			}
			return membership(s.D1())
		})
	case "download":
		flags := flag.NewFlagSet("download", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		output := flags.String("output", "", "new ciphertext destination")
		if err := flags.Parse(args[1:]); err != nil {
			return diagnostic("invalid download options; use --output with a new ciphertext destination")
		}
		if *output == "" {
			return diagnostic("output required")
		}
		return locked(func() error {
			s, err := newSink()
			if err != nil {
				return err
			}
			all, err := s.list()
			if err != nil {
				return err
			}
			for _, m := range all {
				if m.Kind != "d1-weekly" {
					return s.download(m, *output)
				}
			}
			return diagnostic("no committed SQLite snapshot")
		})
	case "checkpoint":
		transaction, err := transactionOption(args[1:])
		if err != nil {
			return err
		}
		return locked(func() error {
			if err := publishCheckpoint(transaction); err != nil {
				return err
			}
			return copyDatabase(dbPath(), filepath.Join(filepath.Dir(dbPath()), ".migration-check.db"))
		})
	case "rollback":
		transaction, err := transactionOption(args[1:])
		if err != nil {
			return err
		}
		return locked(func() error { return restoreCheckpoint(transaction) })
	case "cleanup":
		return cleanupCheckpoint(args[1:])
	}
	return diagnostic("unknown backup command")
}
func pause(duration time.Duration) error {
	select {
	case <-operationContext.Done():
		return operationContext.Err()
	case <-time.After(duration):
		return nil
	}
}

// Called only while holding the backup lock. MkdirTemp and CreateTemp use numeric suffixes;
// never follow symlinks or remove unrelated directories in the application volume.
func reclaimWork() error {
	_ = reclaimIn(driveOutboxDir(), `^\.publish-[0-9]+$`) // trouble in the outbox never stops a backup
	return reclaimIn(filepath.Dir(dbPath()), `^(backup-|membership-|\.dashboard-download-|\.publish-|\.backup-status-)[0-9]+$`)
}

func reclaimIn(dir, names string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	owned := regexp.MustCompile(names)
	for _, entry := range entries {
		if !owned.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Getuid()) || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if strings.HasPrefix(entry.Name(), ".publish-") || strings.HasPrefix(entry.Name(), ".backup-status-") {
			if info.Mode().IsRegular() {
				_ = os.Remove(path) // a leftover file never stops a backup
			}
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	syscall.Umask(0077)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	operationContext = ctx
	if err := run(os.Args[1:]); err != nil {
		if len(os.Args) > 1 && os.Args[1] == "verify-discord" {
			fmt.Fprintln(os.Stderr, sanitize(err, os.Stderr))
			os.Exit(1)
		}
		command := "command"
		if len(os.Args) > 1 {
			switch os.Args[1] {
			case "backup", "loop", "download", "checkpoint", "rollback", "cleanup", "membership", "sink-check":
				command = os.Args[1]
			}
		}
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			if command == "loop" {
				notifyFor("host.backup.paused", "Backups paused: the backup service is stopping (host restart, update or manual stop). They resume when it starts again.")
				return
			}
			notifyFor("host.backup.stopped", "Backup "+command+" stopped by shutdown.")
		} else {
			notify(failureMessage(command, err))
		}
		os.Exit(1)
	}
}
