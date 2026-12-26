package files

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"

	"officerdashboard/internal/auth"
)

// newRequest is http.NewRequestWithContext for a body in parts, which are read where they are
// instead of being copied into one. Like a body in one part, it has a Content-Length and can be sent
// again. No parts, or a single nil one, is no body.
func newRequest(ctx context.Context, method, rawURL string, parts [][]byte) (*http.Request, error) {
	if len(parts) == 0 || len(parts) == 1 && parts[0] == nil {
		return http.NewRequestWithContext(ctx, method, rawURL, nil)
	}
	if len(parts) == 1 {
		return http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(parts[0]))
	}
	body := func() io.Reader {
		readers := make([]io.Reader, len(parts))
		for i, p := range parts {
			readers[i] = bytes.NewReader(p)
		}
		return io.MultiReader(readers...)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body())
	if err != nil {
		return nil, err
	}
	for _, p := range parts {
		req.ContentLength += int64(len(p))
	}
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(body()), nil }
	return req, nil
}

// multipartEnds is what goes before and after the file in an upload with its metadata.
func multipartEnds(meta any, mimeType string) (head, tail []byte, contentType string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.SetBoundary("cseed_" + auth.UUID())
	mp, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
	raw, _ := json.Marshal(meta)
	_, _ = mp.Write(raw)
	_, _ = mw.CreatePart(textproto.MIMEHeader{"Content-Type": {mimeType}})
	at := buf.Len()
	_ = mw.Close()
	return buf.Bytes()[:at:at], buf.Bytes()[at:], "multipart/related; boundary=" + mw.Boundary()
}

func (d *Drive) uploadJSON(ctx context.Context, method, path string, meta any, mimeType string, media []byte, out any) error {
	head, tail, ct := multipartEnds(meta, mimeType)
	res, err := d.call(ctx, method, path, http.Header{"Content-Type": {ct}}, head, media, tail)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}
