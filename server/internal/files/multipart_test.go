package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
	"time"
)

// oneBody is the upload written into one buffer, with the boundary of the request it is compared to.
func oneBody(t *testing.T, contentType string, meta any, mimeType string, media []byte) []byte {
	t.Helper()
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(contentType, "multipart/related; boundary=cseed_") {
		t.Fatal(contentType, err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.SetBoundary(params["boundary"])
	mp, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
	raw, _ := json.Marshal(meta)
	_, _ = mp.Write(raw)
	fp, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {mimeType}})
	_, _ = fp.Write(media)
	_ = mw.Close()
	return buf.Bytes()
}

// Every try of an upload, over real HTTP, sends the whole body with its length: after a busy answer,
// a refused token, a redirect and a connection that was cut.
func TestUploadSendsTheWholeBodyOnEveryTry(t *testing.T) {
	t.Parallel()
	meta := map[string]any{"name": "r <1>.pdf", "parents": []string{"folder"}}
	for _, size := range []int{0, 1, 100, 3 << 20} {
		media := bytes.Repeat([]byte("pdf\r\n--"), size/7+1)[:size]
		tries := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tries++
			body, err := io.ReadAll(r.Body)
			want := oneBody(t, r.Header.Get("Content-Type"), meta, "application/pdf", media)
			if err != nil || !bytes.Equal(body, want) || r.ContentLength != int64(len(want)) || len(r.TransferEncoding) > 0 {
				t.Errorf("size %d, try %d: %d bytes, length %d, encoding %v, %v; want %d", size, tries, len(body), r.ContentLength, r.TransferEncoding, err, len(want))
			}
			switch tries {
			case 1:
				w.WriteHeader(503)
			case 2:
				w.WriteHeader(401)
			case 3:
				http.Redirect(w, r, "/again", http.StatusTemporaryRedirect)
			case 4:
				conn, _, _ := http.NewResponseController(w).Hijack()
				_ = conn.Close()
			default:
				_, _ = fmt.Fprint(w, `{"id":"stored"}`)
			}
		}))
		d := NewDriveWithTokens(benchToken{}, "root", toServer{srv}).WithClock(nil, func(context.Context, time.Duration) error { return nil })
		var out struct{ ID string }
		if err := d.uploadJSON(context.Background(), http.MethodPost, "/upload/drive/v3/files", meta, "application/pdf", media, &out); err != nil || out.ID != "stored" || tries != 5 {
			t.Errorf("size %d: %q after %d tries, %v", size, out.ID, tries, err)
		}
		srv.Close()
	}
}

// toServer sends what is meant for Google to a local server.
type toServer struct{ srv *httptest.Server }

func (s toServer) Do(req *http.Request) (*http.Response, error) {
	to, _ := url.Parse(s.srv.URL)
	req.URL.Scheme, req.URL.Host, req.Host = to.Scheme, to.Host, ""
	return s.srv.Client().Do(req)
}
