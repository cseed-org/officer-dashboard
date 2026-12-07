package main

import (
	"bytes"
	"officerdashboard/internal/api"
	"strings"
	"testing"
)

func TestCalendarCopyCheckRequiresDevBuild(t *testing.T) {
	if api.DevBuild {
		t.Skip("production command gate")
	}
	var out, logs bytes.Buffer
	code := run([]string{"calendar-copy-check"}, func(string) string { return "" }, &out, &logs)
	if code != 1 || !strings.Contains(logs.String(), "requires a binary built with -tags dev") {
		t.Fatal(code, logs.String())
	}
}
