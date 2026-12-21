//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBackupAlertProcess(t *testing.T) {
	if command := os.Getenv("BACKUP_ALERT_TEST_COMMAND"); command != "" {
		os.Args = []string{"dashboard-backup", command, "--output", dbPath() + ".download"}
		main()
		os.Exit(0)
	}
	for _, test := range []struct {
		command string
		stop    bool
		code    int
		want    string
	}{
		{"loop", true, 0, "Backups paused"},
		{"download", true, 1, "Backup download stopped by shutdown"},
		{"download", false, 1, "Backup download failed: backup sink returned status 403"},
	} {
		t.Run(fmt.Sprintf("%s/shutdown=%t", test.command, test.stop), func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "dashboard.db")
			staged := []byte("staged ciphertext")
			if err := os.WriteFile(db+".recovery.age", staged, 0600); err != nil {
				t.Fatal(err)
			}
			requested := make(chan struct{}, 1)
			alerts := make(chan string, 4)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/alert" {
					var body struct{ Content string }
					_ = json.NewDecoder(r.Body).Decode(&body)
					alerts <- body.Content
					return
				}
				if !test.stop {
					http.Error(w, "synthetic response-body secret", http.StatusForbidden)
					return
				}
				if test.command == "loop" {
					fmt.Fprintf(w, `[{"kind":"hourly","size":%d,"sha256":"%x"}]`, len(staged), sha256.Sum256(staged))
				}
				requested <- struct{}{}
				if test.command == "download" {
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			proc := exec.Command(os.Args[0], "-test.run=^TestBackupAlertProcess$")
			proc.Env = append(os.Environ(), "BACKUP_ALERT_TEST_COMMAND="+test.command,
				"DB_PATH="+db, "BACKUP_SINK_URL="+server.URL,
				"BACKUP_BEARER_SECRET=synthetic-token", "BACKUP_BEARER_SECRET_FILE=",
				"DISCORD_WEBHOOK_URL="+server.URL+"/alert", "DISCORD_WEBHOOK_URL_FILE=")
			var stderr bytes.Buffer
			proc.Stderr = &stderr
			if err := proc.Start(); err != nil {
				t.Fatal(err)
			}
			defer proc.Process.Kill()
			done := make(chan error, 1)
			go func() { done <- proc.Wait() }()
			if test.stop {
				select {
				case <-requested:
				case err := <-done:
					t.Fatalf("process exited before the sink request: %v", err)
				case <-time.After(5 * time.Second):
					t.Fatal("backup did not reach the sink")
				}
				if test.command == "loop" {
					// Let the successful first iteration finish and enter the scheduled pause.
					time.Sleep(50 * time.Millisecond)
				}
				if err := proc.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("backup process did not exit")
			}
			if proc.ProcessState.ExitCode() != test.code {
				t.Errorf("exit code = %d, want %d", proc.ProcessState.ExitCode(), test.code)
			}
			close(alerts)
			if len(alerts) != 1 || !strings.Contains(<-alerts, test.want) {
				t.Errorf("expected exactly one Discord alert containing %q", test.want)
			}
			if !strings.Contains(stderr.String(), test.want) || strings.Contains(stderr.String(), "synthetic") {
				t.Errorf("stderr must include the safe diagnostic %q", test.want)
			}
		})
	}
}

func TestLoopRejectsInvalidScheduleAtStartup(t *testing.T) {
	for _, key := range []string{"BACKUP_D1_SCHEDULE", "BACKUP_D1_UTC_HOUR", "BACKUP_DRIVE_SCHEDULE"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "invalid-value")
			// Restoring stderr must be safe once loop returns, even on startup failure.
			stderr := os.Stderr
			defer func() { os.Stderr = stderr }()
			if err := run([]string{"loop"}); err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "invalid-value") {
				t.Fatalf("invalid schedule returned %v", err)
			}
		})
	}
}

func TestSanitizeOnlyReportsSafeReasons(t *testing.T) {
	secret := "planted-secret-value"
	t.Setenv("BACKUP_BEARER_SECRET", secret)
	unsafe := errors.New("Authorization: Bearer " + secret + "\nhttps://example.test/?key=" + secret + " AGE-SECRET-KEY-1TEST")
	for _, err := range []error{unsafe, &os.PathError{Op: secret, Path: secret, Err: syscall.EACCES}} {
		got := sanitize(err, io.Discard)
		for _, forbidden := range []string{secret, "Authorization", "AGE-SECRET-KEY", "?key=", "\n"} {
			if strings.Contains(got, forbidden) {
				t.Error("unsafe diagnostic")
			}
		}
	}
	if got := sanitize(&os.PathError{Op: "open", Path: secret, Err: syscall.EACCES}, io.Discard); got != "permission denied" {
		t.Error("expected the filesystem cause without the path")
	}
}

type unlistedBackupError string

func (e unlistedBackupError) Error() string { return string(e) }

func (e unlistedBackupError) Format(state fmt.State, _ rune) {
	io.WriteString(state, string(e))
}

func TestSanitizeLogsOnlyTheTypeOfAnUnexpectedError(t *testing.T) {
	const secret = "synthetic secret in error text"
	cause := unlistedBackupError(secret)
	if fmt.Sprintf("%v", cause) != secret {
		t.Fatal("expected the custom formatter to emit the planted text")
	}
	err := fmt.Errorf("backup stage: %w", cause)
	var stderr bytes.Buffer
	reason := sanitize(err, &stderr)
	if reason != "unexpected error; check the backup configuration and local storage" {
		t.Error("expected the safe fallback reason")
	}
	if stderr.String() != "backup error type: main.unlistedBackupError\n" {
		t.Error("expected only the unwrapped error type in stderr")
	}
}

func TestVerifyDiscordUsesBothBackupSenders(t *testing.T) {
	oldSecrets := secretValues
	t.Cleanup(func() { secretValues = oldSecrets })
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/alert":
			if r.URL.Query().Get("wait") != "true" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected webhook request")
			}
			fmt.Fprint(w, `{"id":"123"}`)
		case "/verify-discord":
			if r.Header.Get("Authorization") != "Bearer synthetic" || r.Method != "POST" {
				t.Error("unexpected Worker probe")
			}
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Error("unexpected route")
		}
	}))
	defer server.Close()
	t.Setenv("BACKUP_SINK_URL", server.URL)
	t.Setenv("BACKUP_BEARER_SECRET", "synthetic")
	t.Setenv("BACKUP_BEARER_SECRET_FILE", "")
	t.Setenv("DISCORD_WEBHOOK_URL", server.URL+"/alert")
	t.Setenv("DISCORD_WEBHOOK_URL_FILE", "")
	if err := run([]string{"verify-discord"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, ",") != "/alert,/verify-discord" {
		t.Fatal("expected one request from each sender")
	}
}

func TestBadSecretFileStillAlertsThroughTheWebhookFile(t *testing.T) {
	for name, bad := range map[string]string{
		"missing secret file": "BACKUP_BEARER_SECRET_FILE=/nonexistent/bearer",
		"unpinned image":      "DEPLOY_IMAGE=example.test/dashboard:latest",
	} {
		t.Run(name, func(t *testing.T) {
			alerts := make(chan string, 4)
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				var body struct{ Content string }
				_ = json.NewDecoder(r.Body).Decode(&body)
				alerts <- body.Content
			}))
			defer server.Close()
			dir := t.TempDir()
			webhook := filepath.Join(dir, "discord-webhook-url")
			if err := os.WriteFile(webhook, []byte(server.URL+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			proc := exec.Command(os.Args[0], "-test.run=^TestBackupSignalHelper$")
			proc.Env = append(os.Environ(), "BACKUP_SIGNAL_HELPER=1", "BACKUP_SIGNAL_COMMAND=loop",
				"DB_PATH="+filepath.Join(dir, "dashboard.db"), "BACKUP_BEARER_SECRET=",
				"DISCORD_WEBHOOK_URL=", "DISCORD_WEBHOOK_URL_FILE="+webhook, bad)
			if err := proc.Run(); err == nil {
				t.Fatal("the service started")
			}
			close(alerts)
			if len(alerts) != 1 || !strings.Contains(<-alerts, "Backup loop failed") {
				t.Fatal("expected one Discord alert about the failed start")
			}
		})
	}
}
