package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"officerdashboard/internal/lumasync/free"
	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/managed"
)

// lumaCheckCmd checks the Luma integration against Luma itself, read-only: the Plus key
// (GET /v1/api-keys/get-self), optionally one Plus event and its guest count, and
// optionally one public event page as Luma Free reads it. Nothing is created or changed.
func lumaCheckCmd(args []string, getenv func(string) string, stdout, stderr io.Writer, base string) int {
	fs := flag.NewFlagSet("luma-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	live := fs.Bool("live", false, "call Luma's real API and pages (required)")
	event := fs.String("event", "", "also read this Plus event (evt-...) and count its guests")
	page := fs.String("page", "", "also read this public event page (https://lu.ma/...) as Luma Free does")
	timeout := fs.Duration("timeout", 20*time.Second, "timeout of the whole check")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: dashboard luma-check --live [-event evt-...] [-page https://lu.ma/...]")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "The Plus key comes from Settings (MANAGED_SECRETS_DIR), else LUMA_API_KEY_FILE or LUMA_API_KEY.")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !*live {
		fmt.Fprintln(stderr, "luma-check calls Luma's real API: pass --live to run it")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	failed := false
	if *page != "" {
		p, err := (&free.Reader{}).Read(ctx, *page)
		if err != nil {
			fmt.Fprintf(stdout, "FAIL public page: %v\n", err)
			failed = true
		} else {
			fmt.Fprintf(stdout, "ok   public page %s: registration %q, registered %s, capacity %s\n", p.EventID, p.Registration, num(p.Registered), num(p.Capacity))
		}
	}
	key := lumaKey(getenv)
	if key == "" {
		if *page == "" || *event != "" {
			fmt.Fprintln(stdout, "FAIL no Luma API key: save one in Settings or set LUMA_API_KEY_FILE")
			return 1
		}
		return exitCode(failed)
	}
	c := &plus.Client{Base: base, Key: key}
	self, err := c.KeySelf(ctx)
	if err != nil {
		fmt.Fprintf(stdout, "FAIL key: %v\n", err)
		return 1
	}
	cal := "(no calendar)"
	if self.Calendar != nil {
		cal = self.Calendar.Name
	}
	fmt.Fprintf(stdout, "ok   key reaches the calendar %s\n", cal)
	if *event != "" {
		ev, err := c.GetEvent(ctx, *event)
		if err != nil {
			fmt.Fprintf(stdout, "FAIL event %s: %v\n", *event, err)
			return 1
		}
		guests, err := c.Guests(ctx, *event)
		if err != nil {
			fmt.Fprintf(stdout, "FAIL guests of %s: %v\n", *event, err)
			return 1
		}
		fmt.Fprintf(stdout, "ok   event %q (%s): %d guests\n", ev.Name, ev.URL, len(guests))
	}
	return exitCode(failed)
}

func exitCode(failed bool) int {
	if failed {
		return 1
	}
	return 0
}

func num(n *int) string {
	if n == nil {
		return "unknown"
	}
	return fmt.Sprint(*n)
}

func lumaKey(getenv func(string) string) string {
	if dir := strings.TrimSpace(getenv(managed.EnvDir)); dir != "" {
		if v, _, ok, _ := (managed.Dir{Path: dir}).Read(managed.LumaAPIKey); ok {
			return strings.TrimSpace(v)
		}
	}
	if f := strings.TrimSpace(getenv("LUMA_API_KEY_FILE")); f != "" {
		if raw, err := os.ReadFile(f); err == nil {
			return strings.TrimSpace(string(raw))
		}
	}
	return strings.TrimSpace(getenv("LUMA_API_KEY"))
}
