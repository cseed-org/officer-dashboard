//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/drivebackup"
)

const chunkSize = 1900000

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
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "host.docker.internal"))) { //nolint:staticcheck // moved as it was from main.go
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

// filePart is a part of a file as a request body, read while it is sent. It keeps a read error, which
// the HTTP client would otherwise report as a failed request.
type filePart struct {
	file         io.ReaderAt
	offset, size int64
	failed       atomic.Pointer[error]
}

func (p *filePart) body() (io.ReadCloser, error) {
	return io.NopCloser(&filePartReader{part: p, src: io.NewSectionReader(p.file, p.offset, p.size), left: p.size}), nil
}

type filePartReader struct {
	part *filePart
	src  io.Reader
	left int64
}

func (r *filePartReader) Read(b []byte) (int, error) {
	n, err := r.src.Read(b)
	r.left -= int64(n)
	if err == io.EOF && r.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		r.part.failed.Store(&err)
	}
	return n, err
}

// requestContext sends body as JSON, or a filePart as it is, without holding it in memory.
// An io.Writer as result gets the bytes of one chunk; anything else is decoded from JSON.
func (s *sink) requestContext(ctx context.Context, path, method string, body any, result any) error {
	var data []byte
	part, isPart := body.(*filePart)
	if !isPart && body != nil {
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
	if isPart && part.size > 0 {
		// As NewRequest does for bytes: the length is declared, and a connection that the other
		// side had closed is tried again from the start of the part.
		req.ContentLength, req.GetBody = part.size, part.body
		req.Body, _ = part.body()
	}
	req.Header.Set("Authorization", "Bearer "+setting("BACKUP_BEARER_SECRET"))
	req.Header.Set("CF-Access-Client-Id", setting("BACKUP_ACCESS_CLIENT_ID"))
	req.Header.Set("CF-Access-Client-Secret", setting("BACKUP_ACCESS_CLIENT_SECRET"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if isPart {
		if failed := part.failed.Load(); failed != nil {
			if err == nil {
				resp.Body.Close()
			}
			return *failed
		}
	}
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
	if target, ok := result.(io.Writer); ok {
		chunk := &io.LimitedReader{R: resp.Body, N: chunkSize + 1}
		_, err := io.Copy(target, chunk)
		if err != nil { // what is wrong with the chunk itself comes before a full disk
			if _, readErr := io.Copy(io.Discard, chunk); readErr != nil {
				err = readErr
			}
		}
		if chunk.N <= 0 {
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

func (s *sink) download(m snapshot, path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".dashboard-download-*")
	if err != nil {
		return err
	}
	temporary := f.Name()
	defer os.Remove(temporary)
	hash := sha256.New()
	received := io.MultiWriter(f, hash)
	for n := 0; n < m.Chunks && err == nil; n++ {
		err = s.request(fmt.Sprintf("/snapshots/%s/chunks/%d", m.ID, n), "GET", nil, received)
	}
	var total int64
	if err == nil {
		total, err = f.Seek(0, io.SeekCurrent)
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
	sha, size, err := drivebackup.Digest(path)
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
		return snapshot{}, backupBlocked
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
		// What the file holds now: if it is no longer what was hashed, the sink refuses the commit.
		info, statErr := f.Stat()
		if statErr != nil {
			return m, statErr
		}
		offset := int64(n) * chunkSize
		part := &filePart{file: f, offset: offset, size: max(0, min(chunkSize, info.Size()-offset))}
		if err = s.request(fmt.Sprintf("/snapshots/%s/chunks/%d", m.ID, n), "PUT", part, nil); err != nil {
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
