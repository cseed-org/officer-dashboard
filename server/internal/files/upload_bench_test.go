package files

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type benchToken struct{}

func (benchToken) Token(context.Context) (string, time.Time, error) {
	return "synthetic-token", time.Now().Add(time.Hour), nil
}

// drain answers like Drive, reading an upload in small pieces and keeping none of it.
type drain struct{ buf []byte }

func (d drain) Do(req *http.Request) (*http.Response, error) {
	answer := `{"files":[{"id":"folder","name":"Finance","mimeType":"application/vnd.google-apps.folder"}],"ids":["new"],"id":"new"}`
	if req.Body != nil {
		for {
			if _, err := req.Body.Read(d.buf); err == io.EOF {
				break
			} else if err != nil {
				return nil, err
			}
		}
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer))}, nil
}

// BenchmarkUpload is a receipt or design file sent to Drive. 1 MB is an assumption for an ordinary
// photo or PDF; MaxBytes is the largest file the dashboard takes. The club's size makes no difference.
func BenchmarkUpload(b *testing.B) {
	for name, size := range map[string]int{"1MB": 1 << 20, "10MB": MaxBytes} {
		b.Run(name, func(b *testing.B) {
			d := NewDriveWithTokens(benchToken{}, "root", drain{make([]byte, 32<<10)})
			body := append([]byte("%PDF-"), bytes.Repeat([]byte("x"), size-5)...)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := d.Put(context.Background(), PutInput{Folder: []string{"Finance"}, Filename: "r.pdf", MimeType: "application/pdf", Body: body}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
