package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/store"
)

// accessSyncSettings reads the Cloudflare Access sync's settings. Off (ok=false, no error)
// unless the token file or the group ID is set; a partial set stops startup. getenv has the
// *_FILE secrets resolved already, so the token can only have come from its file.
func accessSyncSettings(getenv func(string) string) (accesssync.Config, bool, error) {
	cfg, ok, err := accesssync.ConfigFromEnv(getenv, strings.TrimSpace(getenv(accesssync.EnvTokenFile)) != "")
	if err != nil || !ok {
		return cfg, ok, err
	}
	if other := strings.TrimSpace(getenv("CLOUDFLARE_API_TOKEN")); other != "" && other == cfg.Token {
		return accesssync.Config{}, false, errors.New("CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE holds the same token as CLOUDFLARE_API_TOKEN: the Access sync needs its own token (Access: Groups Write), never the analytics one")
	}
	return cfg, true, nil
}

// accessSyncCmd is `dashboard access-sync plan|check|status`. plan reads the database and the
// group (GET requests only, enforced by a read-only client) and prints what a pass would do;
// it opens the database as serve does, so it applies pending migrations. check verifies the
// token, reads the group, and asks Cloudflare to revoke a reserved address that can't exist,
// to learn whether the token may end sessions; it never opens the database. status is
// accessSyncStatusCmd. None of them prints the token.
func accessSyncCmd(args []string, getenv func(string) string, stdout, stderr io.Writer, baseURL string) int {
	usage := func() {
		fmt.Fprintln(stderr, "usage: dashboard access-sync plan|check|status")
		fmt.Fprintln(stderr, "  plan   print what the sync would add, remove and hold (GET requests only, so Cloudflare is unchanged; applies pending database migrations)")
		fmt.Fprintln(stderr, "  check  verify the token, read the group, and test whether the token may revoke sessions")
		fmt.Fprintln(stderr, "  status print the sync's saved state as one JSON line (reads the database only; no Cloudflare call)")
	}
	if len(args) > 0 && args[0] == "status" {
		return accessSyncStatusCmd(getenv, stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "plan" && args[0] != "check") {
		usage()
		return 2
	}
	sub := args[0]
	cfg, on, err := accessSyncSettings(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "access-sync:", err)
		return 1
	}
	if !on {
		fmt.Fprintln(stderr, "access-sync: not configured. Set "+accesssync.EnvTokenFile+", "+accesssync.EnvGroupID+" and "+accesssync.EnvAccountID+" (docs/deploy/cloudflare.md).")
		return 1
	}
	client := accesssync.NewClient(cfg)
	client.BaseURL = baseURL
	client.HTTP = &http.Client{Timeout: 20 * time.Second}
	ctx := context.Background()
	if sub == "check" {
		return accessSyncCheck(ctx, client, stdout)
	}
	fs := flag.NewFlagSet("access-sync plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	s, err := loadSettings(fs, args[1:], getenv)
	if err != nil {
		return 2
	}
	if _, err := os.Stat(s.DBPath); err != nil {
		fmt.Fprintln(stderr, "access-sync: no database at", s.DBPath)
		return 1
	}
	db, err := openDB(s.DBPath)
	if err != nil {
		fmt.Fprintln(stderr, "access-sync:", err)
		return 1
	}
	defer db.Close()
	svc := accesssync.New(cfg, db, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	client.ReadOnly = true
	svc.Client = client
	plan, snap, err := svc.Preview(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "access-sync:", err)
		return 1
	}
	printPlan(stdout, plan, snap.State.Paused)
	return 0
}

func printPlan(w io.Writer, p *accesssync.Plan, paused bool) {
	fmt.Fprintf(w, "group: %d rules now, %d after this plan\n", p.RulesBefore, p.RulesAfter)
	if paused {
		fmt.Fprintln(w, "the sync is PAUSED: it makes no Cloudflare call until someone with Approve sign-in changes resumes it")
	}
	if p.Preview {
		fmt.Fprintln(w, "not started yet: the first pass is a preview someone with Approve sign-in changes starts in "+accesssync.Where)
	}
	list := func(title string, items []accesssync.Item) {
		fmt.Fprintf(w, "%s (%d):\n", title, len(items))
		for _, it := range items {
			line := "  " + it.Email
			if it.Name != "" {
				line += "  " + it.Name
			}
			switch it.Source {
			case accesssync.SourceInvite:
				line += "  [invite"
				if it.InvitedBy != "" {
					line += " from " + it.InvitedBy
				}
				line += "]"
			case accesssync.SourceExpiredInvite:
				line += "  [from an expired invite]"
			}
			if len(it.AliasOf) > 0 {
				line += "  [alias of " + strings.Join(it.AliasOf, ", ") + "]"
			}
			if it.Note != "" {
				line += "  (" + it.Note + ")"
			}
			fmt.Fprintln(w, line)
		}
	}
	list("add", p.Adds)
	list("remove", p.Removes)
	list("kept (owner)", p.Kept)
	list("removed by hand, left removed", p.Missing)
	plain := func(title string, emails []string) {
		fmt.Fprintf(w, "%s (%d):\n", title, len(emails))
		for _, e := range emails {
			fmt.Fprintln(w, "  "+e)
		}
	}
	plain("in the group, not recorded by the dashboard, for example after a restore (it won't remove these: remove them in Cloudflare by hand when they no longer belong)", p.ByHand)
	plain("still in the group, not managed by the dashboard (remove them in Cloudflare by hand; includes anyone turned off whose email the dashboard never recorded)", p.Unrecorded)
	if p.Drift {
		fmt.Fprintln(w, "the group changed outside the dashboard since its last write: removals wait for someone with Approve sign-in changes")
	}
	if len(p.Holds) == 0 {
		fmt.Fprintln(w, "held: nothing; a pass would write this plan")
	}
	for _, h := range p.Holds {
		fmt.Fprintf(w, "held by %s: %s\n", h.Guard, h.Reason)
	}
	fmt.Fprintln(w, "Officers who are also in the Officers group by hand keep that access when the dashboard removes them: the dashboard never reads that group.")
	fmt.Fprintf(w, "plan fingerprint: %s\n", p.Fingerprint)
}

// probeEmail is a reserved address (RFC 2606 .invalid) that can't have a session.
const probeEmail = "access-sync-check@example.invalid"

func accessSyncCheck(ctx context.Context, c *accesssync.Client, w io.Writer) int {
	ok := true
	info, err := c.VerifyToken(ctx)
	switch {
	case err != nil:
		ok = false
		fmt.Fprintln(w, "token:  FAILED,", err)
	case info.Status != "active":
		ok = false
		fmt.Fprintf(w, "token:  %s (%s token): it must be active\n", info.Status, info.Endpoint)
	default:
		exp := "no expiry"
		if info.ExpiresOn != nil {
			exp = "expires " + info.ExpiresOn.UTC().Format("2006-01-02")
			if time.Until(*info.ExpiresOn) < 30*24*time.Hour {
				exp += " (WITHIN 30 DAYS: roll it soon)"
			}
		}
		fmt.Fprintf(w, "token:  active (%s token), %s\n", info.Endpoint, exp)
	}
	g, err := c.GetGroup(ctx)
	if err != nil {
		ok = false
		fmt.Fprintln(w, "group:  FAILED,", err, "(needs Access: Groups Write, and the group ID in "+accesssync.EnvGroupID+")")
	} else {
		fmt.Fprintf(w, "group:  %q, %d rules (%d plain email rules)\n", g.Name, len(g.Include), len(g.Emails()))
	}
	result, err := c.RevokeUser(ctx, probeEmail)
	var ae *accesssync.APIError
	switch {
	case err == nil:
		fmt.Fprintf(w, "revoke: allowed (Cloudflare answered result=%t for an address with no session)\n", result)
	case errors.As(err, &ae) && ae.Status == http.StatusForbidden:
		fmt.Fprintln(w, "revoke: REFUSED (HTTP 403). The sync will still remove people from the group, but can't end their open Cloudflare session (expected with a Groups Edit token: no warning is shown, each skip is audited). It never asks for a broader permission.")
	default:
		fmt.Fprintln(w, "revoke: unknown,", err)
	}
	if !ok {
		return 1
	}
	return 0
}

// accessSyncStatusCmd is `dashboard access-sync status`: the sync's state as one JSON line
// ({"state":…,"detail":…}), for `setup verify`. It opens the database read-only (no
// writer, no migration), makes no call to Cloudflare, and never prints the token. The token's
// expiry is known only to the running server, which shows it in Settings → Sign-in list.
func accessSyncStatusCmd(getenv func(string) string, stdout, stderr io.Writer) int {
	cfg, on, err := accessSyncSettings(getenv)
	if err != nil {
		return writeSummary(stdout, accesssync.Summary{State: "misconfigured", Detail: err.Error()})
	}
	dbPath := getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "./data/dashboard.db"
	}
	db, err := store.OpenReadOnly(dbPath)
	if err != nil {
		fmt.Fprintln(stderr, "access-sync: cannot read the database:", err)
		return 1
	}
	defer db.CloseReadOnly()
	st, err := db.Read().AccessSyncState(context.Background())
	if err != nil {
		fmt.Fprintln(stderr, "access-sync: cannot read the sync's state:", err)
		return 1
	}
	return writeSummary(stdout, accesssync.Summarize(on, st, cfg.GroupID, nil, "", time.Now()))
}

func writeSummary(w io.Writer, s accesssync.Summary) int {
	raw, _ := json.Marshal(s)
	fmt.Fprintln(w, string(raw))
	return 0
}
