package accesssync

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"officerdashboard/internal/store"
)

// Config is the sync's whole configuration. It comes from the environment only, after the
// *_FILE secrets are resolved: the token from CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE, the group
// from CLOUDFLARE_ACCESS_SYNC_GROUP_ID and the account from the existing CLOUDFLARE_ACCOUNT_ID.
type Config struct {
	Token, AccountID, GroupID string
}

const redacted = "[redacted]"

// String, GoString, Format, LogValue and MarshalJSON never show the token, so a Config
// printed, logged or encoded by mistake can't leak it (F-19).
func (c Config) String() string {
	return "accesssync.Config{AccountID:" + c.AccountID + " GroupID:" + c.GroupID + " Token:" + c.tokenShown() + "}"
}
func (c Config) GoString() string { return c.String() }

// Format covers every fmt verb (%v, %+v, %#v, %s, %q, …).
func (c Config) Format(f fmt.State, verb rune) { _, _ = io.WriteString(f, c.String()) }

// LogValue is what log/slog records.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(slog.String("account_id", c.AccountID), slog.String("group_id", c.GroupID), slog.String("token", c.tokenShown()))
}

// MarshalJSON leaves the token out.
func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"accountId": c.AccountID, "groupId": c.GroupID, "token": c.tokenShown()})
}

func (c Config) tokenShown() string {
	if c.Token == "" {
		return ""
	}
	return redacted
}

// inviteTTL matches the API's: an invite with no expiry counts as expired this long after
// it was created (F-20).
const inviteTTL = 7 * 24 * time.Hour

// The environment variables the sync reads.
const (
	EnvTokenFile = "CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE"
	EnvToken     = "CLOUDFLARE_ACCESS_SYNC_TOKEN" // set only by resolving EnvTokenFile
	EnvGroupID   = "CLOUDFLARE_ACCESS_SYNC_GROUP_ID"
	EnvAccountID = "CLOUDFLARE_ACCOUNT_ID"
)

var (
	groupIDRe   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	accountIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// ConfigFromEnv reads the sync's settings. With neither the token file nor the group ID set
// it returns ok=false and no error: the sync is off and nothing of it runs. Setting only
// some of them is an error, so startup stops instead of guessing. tokenFileSet reports
// whether CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE was set (the token itself arrives resolved).
// The account ID alone (used by analytics) never turns it on.
func ConfigFromEnv(getenv func(string) string, tokenFileSet bool) (Config, bool, error) {
	cfg := Config{
		Token:     strings.TrimSpace(getenv(EnvToken)),
		AccountID: strings.TrimSpace(getenv(EnvAccountID)),
		GroupID:   strings.TrimSpace(getenv(EnvGroupID)),
	}
	if !tokenFileSet && cfg.GroupID == "" {
		return Config{}, false, nil
	}
	missing := []string{}
	if !tokenFileSet || cfg.Token == "" {
		missing = append(missing, EnvTokenFile)
	}
	if cfg.GroupID == "" {
		missing = append(missing, EnvGroupID)
	}
	if cfg.AccountID == "" {
		missing = append(missing, EnvAccountID)
	}
	if len(missing) > 0 {
		return Config{}, false, errors.New("the Cloudflare Access sync needs " + EnvTokenFile + ", " + EnvGroupID + " and " + EnvAccountID + " together; missing: " + strings.Join(missing, ", ") + ". Set all three, or remove the others to leave it off")
	}
	if !groupIDRe.MatchString(cfg.GroupID) {
		return Config{}, false, errors.New(EnvGroupID + " must be the Access group's ID (a UUID such as 3f2c…-…), not its name")
	}
	if !accountIDRe.MatchString(cfg.AccountID) {
		return Config{}, false, errors.New(EnvAccountID + " must be the 32-character account ID")
	}
	cfg.GroupID = strings.ToLower(cfg.GroupID)
	return cfg, true, nil
}

// InviteLive reports whether a pending invite's email belongs in the group at now: before its
// expiry, or, for an old invite with none, within inviteTTL of being created.
func InviteLive(expiresAt *int64, createdAt, now int64) bool {
	if expiresAt != nil {
		return *expiresAt > now
	}
	return createdAt+inviteTTL.Milliseconds() > now
}

// InputFrom turns a database snapshot and the group into the planner's input. Wanted is
// every active account's access email and every pending, unexpired invite's, group invites included.
func InputFrom(snap *store.AccessSnapshot, groupID string, g *Group, now int64) *Input {
	in := &Input{Wanted: map[string]Person{}, Members: map[string]store.AccessMember{}, OwnerEmails: map[string]bool{},
		ActiveUsers: snap.ActiveUsers, ActiveOwners: snap.ActiveOwners, State: snap.State, GroupID: groupID, Group: g,
		RecentRemovals: snap.RecentRemovals, RecentGroupAdds: snap.RecentGroupAdds, QueuedRevocations: snap.QueuedRevocations}
	for _, p := range snap.People {
		if p.IsOwner {
			in.OwnerEmails[p.Email] = true
		}
		if !p.Active {
			continue
		}
		src := SourceAccount
		if p.FromExpiredInvite {
			src = SourceExpiredInvite
		}
		in.Wanted[p.Email] = Person{Email: p.Email, Name: p.Name, Source: src, UserID: p.UserID, Owner: p.IsOwner}
	}
	for _, i := range snap.Invites {
		if !InviteLive(i.ExpiresAt, i.CreatedAt, now) {
			continue
		}
		if _, taken := in.Wanted[i.Email]; taken {
			continue
		}
		by := ""
		if i.InvitedByName != nil {
			by = *i.InvitedByName
		}
		in.Wanted[i.Email] = Person{Email: i.Email, Name: i.Name, Source: SourceInvite, InviteID: i.InviteID, GroupID: i.GroupID, PersonID: i.PersonID, InvitedBy: i.InvitedBy, InvitedByName: by}
	}
	// An owner's email is never removed, and that covers the address an owner had before
	// changing it: a mistyped new address must not cost the owner the one that worked. It
	// stays until someone removes it in Cloudflare by hand. An address that has since gone
	// to someone who is not an owner, or to an invite, follows that person instead.
	elsewhere := map[string]bool{}
	for _, p := range snap.People {
		if !p.IsOwner {
			elsewhere[p.Email] = true
		}
	}
	for _, i := range snap.Invites {
		elsewhere[i.Email] = true
	}
	for _, email := range snap.FormerOwnerEmails {
		if !elsewhere[email] {
			in.OwnerEmails[email] = true
		}
	}
	// Records from another group mean nothing for this one: the switch-on preview starts over.
	if snap.State.GroupID == nil || *snap.State.GroupID == groupID {
		for _, m := range snap.Members {
			in.Members[m.Email] = m
		}
	}
	return in
}
