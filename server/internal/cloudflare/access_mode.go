package cloudflare

import (
	"fmt"
	"strings"
)

// AccessModeEnv names the setting that says what the dashboard does with the Cloudflare
// Access assertion once CLOUDFLARE_ACCESS_TEAM_DOMAIN, CLOUDFLARE_ACCESS_AUD and
// CLOUDFLARE_ACCESS_SERVICE_AUD are all set.
const AccessModeEnv = "CLOUDFLARE_ACCESS_MODE"

// AccessMode is one value of CLOUDFLARE_ACCESS_MODE.
type AccessMode string

const (
	// AccessEnforce refuses (401) a request without a valid assertion. It is the mode when
	// the setting is unset or empty, as it was before the setting existed.
	AccessEnforce AccessMode = "enforce"
	// AccessReport checks every assertion and logs each refusal as enforce would, but lets
	// the request through: for turning verification on without risking an outage.
	AccessReport AccessMode = "report"
	// AccessOff ignores the three settings even when they are set.
	AccessOff AccessMode = "off"
)

// ParseAccessMode reads CLOUDFLARE_ACCESS_MODE: enforce, report or off, in any case and
// with surrounding blanks; empty is enforce. Anything else is an error, so a typo stops
// the dashboard instead of quietly choosing a mode.
func ParseAccessMode(raw string) (AccessMode, error) {
	switch m := AccessMode(strings.ToLower(strings.TrimSpace(raw))); m {
	case "":
		return AccessEnforce, nil
	case AccessEnforce, AccessReport, AccessOff:
		return m, nil
	}
	return "", fmt.Errorf("%s must be enforce, report or off (unset means enforce), not %q", AccessModeEnv, raw)
}
