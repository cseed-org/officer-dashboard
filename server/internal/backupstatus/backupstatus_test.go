package backupstatus

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/backupcadence"
)

func TestRecordKeepsTheLastSuccessAcrossFailures(t *testing.T) {
	dir := t.TempDir()
	if s, err := Read(dir); s != nil || err != nil {
		t.Fatalf("no note yet: %v %v", s, err)
	}
	t1 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	if err := Record(dir, t1, true, true, backupcadence.D1{UTCHour: 3}); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(time.Hour)
	if err := Record(dir, t2, false, false, backupcadence.D1{UTCHour: 3}); err != nil {
		t.Fatal(err)
	}
	s, err := Read(dir)
	if err != nil || s == nil {
		t.Fatalf("%v %v", s, err)
	}
	if !s.LastSuccess.Equal(t1) || !s.LastAttempt.Equal(t2) || s.RecipientSet {
		t.Fatalf("got %+v", s)
	}
	if s.MaxAge() != 26*time.Hour {
		t.Fatalf("daily max age = %v", s.MaxAge())
	}
	info, err := os.Stat(filepath.Join(dir, File))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("a temporary file was left: %v", entries)
	}
}

func TestReadRefusesANoteItDidNotWrite(t *testing.T) {
	dir := t.TempDir()
	big := `{"last_attempt":"2026-11-28T10:00:00Z","pad":"` + strings.Repeat("x", 5000) + `"}`
	for _, body := range []string{"not json", "{}", `{"last_attempt":"yesterday"}`, big} {
		if err := os.WriteFile(filepath.Join(dir, File), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if s, err := Read(dir); s != nil || err == nil {
			t.Errorf("%q: %v %v", body, s, err)
		}
	}
}
