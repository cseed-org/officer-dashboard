package luma

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// ErrEventURL explains what a pasted Luma link must look like.
var ErrEventURL = errors.New("Use the HTTPS link to a Luma event page, like https://lu.ma/your-event")

var (
	// A public event slug (lu.ma/founder-stories, lu.ma/abc123xy) or an event id page
	// (lu.ma/event/evt-…). Luma slugs are letters, digits and hyphens.
	slugRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{1,99}$`)
	eventIDRe = regexp.MustCompile(`^evt-[A-Za-z0-9]{4,64}$`)
	// First path segments that are Luma's own pages, not events.
	reservedSlugs = map[string]bool{
		"create": true, "discover": true, "calendar": true, "calendars": true, "home": true, "signin": true, "signup": true,
		"login": true, "logout": true, "settings": true, "explore": true, "user": true, "u": true, "event": true, "events": true,
		"pricing": true, "help": true, "about": true, "terms": true, "privacy": true, "map": true, "search": true, "dashboard": true,
		"check-in": true, "checkin": true, "manage": true, "embed": true, "api": true, "ios": true, "android": true, "download": true,
		"careers": true, "blog": true, "changelog": true, "features": true, "community": true, "library": true, "pay": true,
	}
)

// canonicalHost is the host every stored Luma link uses: lu.ma, www.lu.ma, luma.com and
// www.luma.com serve the same event pages, so one spelling keeps the one-event-per-page
// check honest.
const canonicalHost = "lu.ma"

// IsHost reports whether host serves Luma's event pages.
func IsHost(host string) bool {
	switch strings.ToLower(host) {
	case "lu.ma", "www.lu.ma", "luma.com", "www.luma.com":
		return true
	}
	return false
}

// NormalizeEventURL checks that s is an HTTPS lu.ma or luma.com event page and returns it
// on the canonical host without query, fragment or trailing slash. It accepts /<slug> and
// /event/evt-<id>. Slug case is kept; uniqueness is compared case-insensitively.
func NormalizeEventURL(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Opaque != "" {
		return "", ErrEventURL
	}
	if !IsHost(u.Hostname()) {
		return "", ErrEventURL
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	switch {
	case len(parts) == 1 && slugRe.MatchString(parts[0]) && !reservedSlugs[strings.ToLower(parts[0])]:
	case len(parts) == 2 && parts[0] == "event" && eventIDRe.MatchString(parts[1]):
	default:
		return "", ErrEventURL
	}
	return "https://" + canonicalHost + "/" + strings.Join(parts, "/"), nil
}
