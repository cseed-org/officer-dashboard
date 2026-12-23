package accesssync

import (
	"strings"
	"time"

	"officerdashboard/internal/store"
)

// The sync's overall state in one word, for the setup page's step and `setup verify`.
const (
	SummaryOff        = "off"         // not configured on this server: Cloudflare is managed by hand
	SummaryNotStarted = "not_started" // configured, waiting for someone with Approve sign-in changes to start it
	SummaryPaused     = "paused"      // someone with Approve sign-in changes, or a surprise, paused it
	SummaryHeld       = "held"        // a change waits for someone with Approve sign-in changes to approve it
	SummaryFailing    = "failing"     // Cloudflare has refused or failed for 15 minutes or more
	SummaryDrift      = "drift"       // the group was changed in Cloudflare by hand
	SummaryToken      = "token"       // its token is refused, or expires within 30 days
	SummaryRunning    = "running"     // nothing needs anyone
)

// Summary is the sync's state for the install steps and `setup verify`. It holds no
// email, token or path. Where says where someone with Approve sign-in changes acts on it.
type Summary struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// Where is where someone with Approve sign-in changes sees and acts on the sync.
const Where = "Settings → Sign-in list"

// failingAfter matches the Sign-in list panel: a failure counts once it has lasted this long.
const failingAfter = 15 * time.Minute

// Summarize turns what the dashboard already knows into one state: whether the sync is
// configured, its saved state, and (from a running server) its last token check. It makes
// no call to Cloudflare. token and tokenErr are nil and "" when no check is known.
func Summarize(configured bool, st store.AccessSyncState, groupID string, token *TokenInfo, tokenErr string, now time.Time) Summary {
	if !configured {
		return Summary{SummaryOff, "Not set up. Add new people to the Officers group in Cloudflare by hand, or they get no one-time code."}
	}
	reason := func(p *string) string {
		if p != nil && *p != "" {
			return " (" + *p + ")"
		}
		return ""
	}
	switch {
	case st.Paused:
		return Summary{SummaryPaused, "Paused" + reason(st.PausedReason) + ". Changes wait until someone with Approve sign-in changes resumes it in " + Where + "."}
	case st.GroupID == nil || *st.GroupID != groupID:
		return Summary{SummaryNotStarted, "Configured, waiting for someone with Approve sign-in changes to start it in " + Where + "."}
	case st.HeldPlan != nil:
		return Summary{SummaryHeld, "A change is held for someone with Approve sign-in changes to approve" + reason(st.HeldReason) + " in " + Where + "."}
	case st.FailingSince != nil && now.Sub(time.UnixMilli(*st.FailingSince)) >= failingAfter:
		return Summary{SummaryFailing, "Failing since " + time.UnixMilli(*st.FailingSince).UTC().Format("2006-01-02 15:04 UTC") + reason(st.LastError) +
			". Changes are saved and retried; " + Where + " shows what fails."}
	case st.DriftAt != nil:
		return Summary{SummaryDrift, "Someone changed the dashboard's Access group in Cloudflare by hand. Someone with Approve sign-in changes checks the group in Cloudflare, then says so in " + Where + "."}
	case strings.Contains(tokenErr, "HTTP 401") || strings.Contains(tokenErr, "HTTP 403") || token != nil && token.Status != "active":
		return Summary{SummaryToken, "Cloudflare refuses the sync's token. Roll it in Cloudflare and put the new value on the server (docs/deploy/cloudflare.md, \"Pause, roll the token, turn it off\")."}
	case token != nil && token.ExpiresOn != nil && token.ExpiresOn.Sub(now) < 30*24*time.Hour:
		return Summary{SummaryToken, "Its token expires on " + token.ExpiresOn.UTC().Format("2006-01-02") + ". Make a new one before then (docs/deploy/cloudflare.md)."}
	}
	last := "no pass has succeeded yet"
	if st.LastSuccessAt != nil {
		last = "last success " + time.UnixMilli(*st.LastSuccessAt).UTC().Format("2006-01-02 15:04 UTC")
	}
	if tokenErr != "" {
		last += "; it could not check its token and tries again"
	}
	return Summary{SummaryRunning, "Running: " + last + "."}
}
