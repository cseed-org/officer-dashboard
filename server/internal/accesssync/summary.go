package accesssync

import (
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

// Summary is the sync's state for people who are not on the Officers page. It holds no
// email, token or path. Where says where someone with Approve sign-in changes acts on it.
type Summary struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// Where is where someone with Approve sign-in changes sees and acts on the sync.
const Where = "the Officers page, Cloudflare access card"

// failingAfter matches the Officers page: a failure counts once it has lasted this long.
const failingAfter = 15 * time.Minute

// Summarize turns what the dashboard already knows into one state: whether the sync is
// configured, its saved state, and (from a running server) its last token check. It makes
// no call to Cloudflare. token and tokenErr are nil and "" when no check is known.
func Summarize(configured bool, st store.AccessSyncState, groupID string, token *TokenInfo, tokenErr string, now time.Time) Summary {
	if !configured {
		return Summary{SummaryOff, "Not set up. The dashboard is not managing the Cloudflare sign-in list, so a new person gets no one-time code until someone adds their sign-in email to the Officers group in Cloudflare by hand."}
	}
	reason := func(p *string) string {
		if p != nil && *p != "" {
			return " (" + *p + ")"
		}
		return ""
	}
	switch {
	case st.Paused:
		return Summary{SummaryPaused, "Paused" + reason(st.PausedReason) + ". Changes to officers are saved and wait. Someone with Approve sign-in changes resumes it on " + Where + "."}
	case st.GroupID == nil || *st.GroupID != groupID:
		return Summary{SummaryNotStarted, "Configured, waiting for someone with Approve sign-in changes to start it on " + Where + "."}
	case st.HeldPlan != nil:
		return Summary{SummaryHeld, "A change is held for someone with Approve sign-in changes to approve" + reason(st.HeldReason) + " on " + Where + "."}
	case st.FailingSince != nil && now.Sub(time.UnixMilli(*st.FailingSince)) >= failingAfter:
		return Summary{SummaryFailing, "Cloudflare has been failing since " + time.UnixMilli(*st.FailingSince).UTC().Format("2006-01-02 15:04 UTC") + reason(st.LastError) +
			". Changes are saved and retried; " + Where + " shows what fails."}
	case st.DriftAt != nil:
		return Summary{SummaryDrift, "Someone changed the dashboard's Access group in Cloudflare by hand. " + Where + " shows what changed."}
	case tokenErr != "":
		return Summary{SummaryToken, "Cloudflare refuses the sync's token. " + Where + " says how to replace it."}
	case token != nil && token.ExpiresOn != nil && token.ExpiresOn.Sub(now) < 30*24*time.Hour:
		return Summary{SummaryToken, "Its token expires on " + token.ExpiresOn.UTC().Format("2006-01-02") + ". Make a new one before then (docs/deploy/cloudflare.md)."}
	}
	last := "no pass has succeeded yet"
	if st.LastSuccessAt != nil {
		last = "last success " + time.UnixMilli(*st.LastSuccessAt).UTC().Format("2006-01-02 15:04 UTC")
	}
	return Summary{SummaryRunning, "Running: " + last + "."}
}
