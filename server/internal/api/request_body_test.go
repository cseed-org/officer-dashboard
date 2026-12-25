package api

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadBodyNamesTheFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		body   io.Reader
		status int
		code   string
	}{
		{"over the limit", strings.NewReader("12345"), 413, "too_large"},
		{"dropped connection", io.MultiReader(strings.NewReader("12"), iotest.ErrReader(io.ErrUnexpectedEOF)), 400, "bad_request"},
	} {
		c := &Ctx{W: httptest.NewRecorder(), R: httptest.NewRequest("POST", "/", tc.body)}
		_, err := readBody(c, 4)
		var e *APIError
		if !errors.As(err, &e) || e.Status != tc.status || e.Code != tc.code || strings.Contains(e.Message, "too large") != (tc.status == 413) {
			t.Errorf("%s: %+v", tc.name, err)
		}
	}
}
