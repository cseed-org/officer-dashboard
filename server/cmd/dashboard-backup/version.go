//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"officerdashboard/internal/setup/sinkbundle"
)

// loopStarted is what scripts/update waits for in the log of the backup service.
const loopStarted = "Backup loop started."

// sayStarted prints loopStarted when the loop has read its settings for the first time.
func sayStarted(before bool) {
	if !before {
		fmt.Println(loopStarted)
	}
}

// versionTimeout bounds the version check, so a hung Worker or Access delays the scheduled
// backup by at most this (the sink client's own timeout is two minutes).
var versionTimeout = 10 * time.Second

// sinkRevisionMarker records the last (reported, required) pair alerted on, beside the
// database.
func sinkRevisionMarker() string {
	return filepath.Join(filepath.Dir(dbPath()), ".sink-revision-alert")
}

// checkSinkRevision asks the backup Worker its revision (GET /version, authenticated like
// every sink request) and alerts through the failure webhook when the Worker reports a
// revision below the required feature support, once per (reported, required) pair.
// A 404 identifies a Worker from before revision reporting. Other probe failures
// are inconclusive. The check never blocks a snapshot or waits longer than versionTimeout.
func checkSinkRevision(s *sink) {
	ctx, cancel := context.WithTimeout(operationContext, versionTimeout)
	defer cancel()
	var v struct {
		Revision *int `json:"revision"`
	}
	err := s.requestContext(ctx, "/version", "GET", nil, &v)
	rev := 1
	switch {
	case err == nil && v.Revision != nil:
		rev = *v.Revision
	case errors.Is(err, statusError(http.StatusNotFound)):
	default:
		return
	}
	need := sinkbundle.MinRevision
	if rev >= need {
		return
	}
	pair := fmt.Sprintf("%d:%d", rev, need)
	if raw, err := os.ReadFile(sinkRevisionMarker()); err == nil && strings.TrimSpace(string(raw)) == pair {
		return
	}
	notifyFor("host.backup.worker-revision", fmt.Sprintf("The backup Worker runs revision %d. Backup uploads continue, and the features in this release require revision %d. "+
		"Redeploy the Worker from this release (docs/deploy/fresh-install.md step 4.6).", rev, need))
	_ = os.WriteFile(sinkRevisionMarker(), []byte(pair+"\n"), 0o600)
}
