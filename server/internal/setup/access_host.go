package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/setup/cfprovision"
	"officerdashboard/internal/setup/hostfiles"
	"officerdashboard/internal/setup/plan"
)

// What an apply writes into dashboard.env for Cloudflare Access, once Cloudflare reads
// back as planned. Two sets of settings, each written whole or not at all, because the
// dashboard refuses to start on a partial set of either:
//
//   - Access verification (api.NewAccessVerifier): the team domain and the audience tags
//     of the site and services applications. With them the dashboard verifies the signed
//     assertion Cloudflare Access adds to each request, which is also how it learns the
//     email a person signed in with. A run that turns verification on also writes
//     CLOUDFLARE_ACCESS_MODE=report unless the mode is already set (accessVerificationKVs).
//   - The sign-in sync (accesssync.ConfigFromEnv): the token file, the sign-in group's ID
//     and the account ID.
//
// Every value is under the adopt rule: a key that already holds another value is reported
// and kept, and then nothing of that set is written.

// The three keys of each set, in the order they are written.
const (
	envAccessTeam    = "CLOUDFLARE_ACCESS_TEAM_DOMAIN"
	envAccessAUD     = "CLOUDFLARE_ACCESS_AUD"
	envAccessSvcAUD  = "CLOUDFLARE_ACCESS_SERVICE_AUD"
	envSyncGroup     = "CLOUDFLARE_ACCESS_SYNC_GROUP_ID"
	envSyncAccount   = "CLOUDFLARE_ACCOUNT_ID"
	envAnalyticsFile = "CLOUDFLARE_API_TOKEN_FILE"
)

// The shape accesssync.ConfigFromEnv requires.
var accountIDShape = regexp.MustCompile(`^[0-9a-f]{32}$`)

// syncTokenPermission is the one permission the sync's token needs, as the token form names it.
const syncTokenPermission = "Account → Access: Groups → Edit"

const syncTokenHowTo = "Create it in the Cloudflare dashboard (My Profile → API Tokens → Create Token → Create Custom Token) with only " + syncTokenPermission +
	" on your account, put it in a file of its own, and run `scripts/setup apply --access-sync-token-file <file>` (docs/deploy/cloudflare.md step 11)"

// readSyncToken reads the token given with --access-sync-token-file and refuses one the
// dashboard would refuse, or that is the setup token itself. It never prints the value.
func readSyncToken(deps Deps, path, setupToken string) (string, error) {
	raw, err := deps.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("cannot read --access-sync-token-file: %v", unwrapPath(err))
	}
	tok, err := checkToken(string(raw))
	if err != nil {
		return "", fmt.Errorf("--access-sync-token-file: %v", err)
	}
	if tok == setupToken {
		return "", errors.New("--access-sync-token-file holds the setup token itself. The dashboard's sync needs a token of its own, with only " + syncTokenPermission +
			": the setup token can change the whole install and is deleted when setup is done. Nothing was changed")
	}
	return tok, nil
}

// sameAsAnalyticsToken reports whether tok is the dashboard's analytics token (the file
// CLOUDFLARE_API_TOKEN_FILE names, or CLOUDFLARE_API_TOKEN itself), which the dashboard
// refuses to share with the sync.
func sameAsAnalyticsToken(dir, tok string) bool {
	if v := strings.TrimSpace(realValue(dir, "dashboard.env", "CLOUDFLARE_API_TOKEN")); v != "" && v == tok {
		return true
	}
	rel, ok := hostfiles.HostPath("dashboard.env", realValue(dir, "dashboard.env", envAnalyticsFile))
	if !ok {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(dir, rel))
	return err == nil && strings.TrimSpace(string(raw)) == tok
}

// accessRefusalWatch is the command, run in server/deploy, that lists the refusals report
// mode logged in the last day. It matches only the refusal line (api.logRefusal), not the
// startup, tolerance or sign-in sync lines that also mention Access.
const accessRefusalWatch = "`docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --since 24h dashboard | grep 'Cloudflare Access assertion refused'`"

// accessVerificationKVs is what an apply writes for Access verification: the three settings
// and, when this run is the one turning verification on (any of the three is unset, so a
// write here enables it) and CLOUDFLARE_ACCESS_MODE is not set, CLOUDFLARE_ACCESS_MODE=report.
// So a first enablement, and the write-back of settings someone commented out, starts in
// report mode and never refuses a request. A mode that is set (off, report or enforce, or
// even a value the dashboard refuses) is never part of the write, so it is kept as it is
// and cannot hold back the three settings. Settings that are all set already are an
// install that may be enforcing; adding report there would quietly turn enforcement off.
func accessVerificationKVs(dir string, ids cfprovision.AccessIDs) (kvs []hostfiles.KV, report bool) {
	kvs = []hostfiles.KV{{Key: envAccessTeam, Value: ids.TeamDomain}, {Key: envAccessAUD, Value: ids.SiteAUD}, {Key: envAccessSvcAUD, Value: ids.ServicesAUD}}
	get := func(key string) string { return realValue(dir, "dashboard.env", key) }
	if get(cloudflare.AccessModeEnv) == "" && (get(envAccessTeam) == "" || get(envAccessAUD) == "" || get(envAccessSvcAUD) == "") {
		kvs = append(kvs, hostfiles.KV{Key: cloudflare.AccessModeEnv, Value: string(cloudflare.AccessReport)})
		report = true
	}
	return kvs, report
}

// usableApp reports whether a plan line shows an application that is there as the docs
// describe it, or differs only in a setting that does not decide who reaches the hostname.
func usableApp(a plan.Action) bool {
	return a.ExistingID != "" && (a.Kind == plan.OK || (a.Kind == plan.Drift && !a.Reach))
}

// writeTogether plans kvs for dashboard.env and writes them only when none conflicts, so a
// set is never left partial by this run. It prints the plan lines and returns whether
// every key now holds the wanted value, and whether this run wrote any.
func writeTogether(w io.Writer, dir string, owner hostfiles.Owner, kvs []hostfiles.KV) (complete, wrote bool, err error) {
	if !exists(filepath.Join(dir, "dashboard.env")) {
		return false, false, errors.New("dashboard.env is missing; run `scripts/setup host --yes` first")
	}
	pl := hostfiles.NewPlanner(dir, owner)
	pl.Env("dashboard.env", "dashboard.env.example", kvs)
	p, err := pl.Plan()
	if err != nil {
		return false, false, err
	}
	conflicts := p.Count(hostfiles.Conflict)
	if conflicts == 0 && p.Changes() > 0 {
		if err := p.Apply(); err != nil {
			return false, false, err
		}
		wrote = true
	}
	for _, a := range p.Actions {
		kind := string(a.Kind)
		if conflicts > 0 && a.Kind == hostfiles.Update {
			kind = "not written"
		}
		fmt.Fprintf(w, "  %-11s  %s %s  %s\n", kind, a.Path, a.Key, a.Detail)
	}
	return conflicts == 0, wrote, nil
}

// accessHostValues writes the Access verification settings and, when its token is on the
// host, the sign-in sync's settings, and installs a token given with
// --access-sync-token-file. It returns a non-zero exit code only when a write failed;
// what is merely missing is printed and left for the next run.
func accessHostValues(ctx context.Context, deps Deps, dir string, owner hostfiles.Owner, final []plan.Action, ids cfprovision.AccessIDs, syncToken, setupToken string) int {
	out := deps.Stdout
	by := map[string]plan.Action{}
	for _, a := range final {
		by[a.ID] = a
	}
	failed := func(what string, err error) int {
		fmt.Fprintf(deps.Stderr, "setup: Cloudflare is set up, but %s failed: %v\n", what, err)
		return 1
	}

	// 1. Access verification.
	fmt.Fprintln(out, "\nAccess verification in dashboard.env (the dashboard checks Cloudflare's signed assertion on each request; an existing value is kept, never replaced):")
	switch {
	case !usableApp(by["access.app."+plan.AppSite]) || !usableApp(by["access.app."+plan.AppServices]):
		fmt.Fprintln(out, "  not written: the Officer Dashboard application and its services application must both be in place first (their lines above say what is missing). All three settings are written together or not at all.")
	case !cloudflare.ValidAccessTeamDomain(ids.TeamDomain) || ids.SiteAUD == "" || ids.ServicesAUD == "" || ids.SiteAUD == ids.ServicesAUD:
		fmt.Fprintln(out, "  not written: Cloudflare did not return a team domain and two different application audience tags. Copy them by hand (docs/deploy/cloudflare.md step 5, \"origin assertion verification\"); set all three or none.")
	default:
		if _, err := cloudflare.FetchAccessSigningKeys(ctx, ids.TeamDomain, deps.HTTPClient); err != nil {
			fmt.Fprintf(out, "  Access verification settings left untouched: %v. Restore signing key access and run setup again before restarting with verification enabled.\n", err)
			break
		}
		kvs, firstReport := accessVerificationKVs(dir, ids)
		done, wrote, err := writeTogether(out, dir, owner, kvs)
		if err != nil {
			return failed("writing the Access verification settings to dashboard.env", err)
		}
		if wrote {
			fmt.Fprintln(out, "  Access signing keys loaded and both audiences read back from Cloudflare. Run setup verify before restarting. After restarting, test a browser sign-in and a service call.")
		}
		switch mode := realValue(dir, "dashboard.env", cloudflare.AccessModeEnv); {
		case wrote && firstReport:
			fmt.Fprintln(out, "  "+cloudflare.AccessModeEnv+"=report: the dashboard checks every assertion and logs each refusal, but refuses nothing yet. "+
				"After restarting, watch the refusals for a day of normal use (in server/deploy: "+accessRefusalWatch+"); once a full day shows none, set "+
				cloudflare.AccessModeEnv+"=enforce and recreate the dashboard (docs/deploy/updating.md, \"Re-enable Access verification\").")
		case mode != "":
			if _, err := cloudflare.ParseAccessMode(mode); err != nil {
				fmt.Fprintf(out, "  %-11s  dashboard.env %s  is %q, which the dashboard does not accept: it will refuse to start. Set it to report, enforce or off by hand; setup never changes it\n",
					"problem", cloudflare.AccessModeEnv, mode)
				break
			}
			fmt.Fprintf(out, "  %s=%s is kept as it is; setup never changes it.\n", cloudflare.AccessModeEnv, mode)
		case done:
			fmt.Fprintln(out, "  "+cloudflare.AccessModeEnv+" is not set, so the dashboard enforces: a request without a valid assertion is refused.")
		}
		if !done {
			fmt.Fprintln(out, "  Nothing of it was written: a setting above already holds another value, and the three must agree. If the value there is stale (the application was made again), "+
				"replace all three by hand with the ones shown, or remove them to leave verification off; a partial or wrong set stops the dashboard.")
		}
	}

	// 2. The sign-in sync: its token file first, then the three settings.
	spec := hostfiles.AccessSyncToken
	path := filepath.Join(dir, spec.Path)
	fmt.Fprintln(out, "\nSign-in email sync (the dashboard adds each officer's sign-in email to its own Access group; the hand-typed Officers group is never touched):")
	if syncToken != "" {
		switch cur, err := os.ReadFile(path); {
		case err == nil && strings.TrimSpace(string(cur)) == syncToken:
		case err == nil:
			fmt.Fprintf(out, "  %-11s  %s  already holds another token; setup never replaces a secret. To use the new one, move that file aside and run setup again\n", "conflict", spec.Path)
		case !errors.Is(err, fs.ErrNotExist):
			return failed("reading "+spec.Path, unwrapPath(err))
		default:
			if _, err := hostfiles.WriteSecret(path, []byte(syncToken), spec.Owner, owner, false); err != nil {
				return failed("writing "+spec.Path, err)
			}
			fmt.Fprintf(out, "  %-11s  %s  mode %04o, owner %d:%d\n", "create", spec.Path, hostfiles.SecretMode, spec.Owner.UID, spec.Owner.GID)
		}
	}
	held, err := os.ReadFile(path)
	holds := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return failed("reading "+spec.Path, unwrapPath(err))
	}
	if holds {
		pl := hostfiles.NewPlanner(dir, owner)
		pl.Secret(hostfiles.Secret{Path: spec.Path, Owner: spec.Owner, Optional: true})
		p, err := pl.Plan()
		if err != nil {
			return failed("checking "+spec.Path, err)
		}
		if p.Count(hostfiles.Conflict) > 0 {
			for _, a := range p.Actions {
				fmt.Fprintf(out, "  %-11s  %s  %s\n", a.Kind, a.Path, a.Detail)
			}
			fmt.Fprintf(out, "  The sync's settings were not written: fix the file first (chown %d:%d %s && chmod 0400 %s), then run setup again.\n", spec.Owner.UID, spec.Owner.GID, spec.Path, spec.Path)
			return 0
		}
	}
	tok := strings.TrimSpace(string(held))
	group, include := by["access.group."+plan.GroupSignIn], by[plan.SignInPolicyID]
	switch {
	case group.Kind != plan.OK || ids.SignInGroupID == "":
		fmt.Fprintln(out, "  not written: the sign-in group is not in place yet (its Access group line above says why). The token file, the group ID and the account ID are written together or not at all.")
	case include.Kind != plan.OK:
		fmt.Fprintln(out, "  not written: the Officer Dashboard application's allow policy does not include the sign-in group yet (the Sign-in group in the policy line above says what to do). "+
			"Until it does, an email in that group gets no sign-in code, so the sync stays off.")
	case !uuidShape.MatchString(ids.SignInGroupID) || !accountIDShape.MatchString(ids.AccountID):
		fmt.Fprintln(out, "  not written: Cloudflare returned a group or account ID in a shape the dashboard does not accept; set the three settings by hand (docs/deploy/cloudflare.md step 11).")
	case !holds:
		fmt.Fprintf(out, "  %-11s  %s  the sync's own Cloudflare API token. %s. Nothing of the sync was written, so it stays off: new officers get a sign-in code only once they are in the Officers group by hand.\n", "missing", spec.Path, syncTokenHowTo)
	case tok == setupToken:
		fmt.Fprintf(out, "  %-11s  %s  holds the setup token itself; the sync needs its own, with only %s. Replace the file's content with that token; nothing of the sync was written.\n", "conflict", spec.Path, syncTokenPermission)
	case sameAsAnalyticsToken(dir, tok):
		fmt.Fprintf(out, "  %-11s  %s  holds the same token as %s; the dashboard refuses to start that way. The sync needs its own token, with only %s. Nothing of the sync was written.\n", "conflict", spec.Path, envAnalyticsFile, syncTokenPermission)
	default:
		done, wrote, err := writeTogether(out, dir, owner, []hostfiles.KV{{Key: spec.EnvKey, Value: spec.EnvValue}, {Key: envSyncGroup, Value: strings.ToLower(ids.SignInGroupID)}, {Key: envSyncAccount, Value: ids.AccountID}})
		if err != nil {
			return failed("writing the sign-in sync's settings to dashboard.env", err)
		}
		if !done {
			fmt.Fprintln(out, "  Nothing of it was written: a setting above already holds another value (a sync set up by hand, for example, which writes another group). "+
				"Setup leaves it. To move to the group above, replace the three by hand; the dashboard then asks someone with Approve sign-in changes to approve the first pass again.")
		} else if wrote {
			fmt.Fprintln(out, "  New: restart the dashboard to load them. The first pass is a preview: someone with Approve sign-in changes approves it in the dashboard (Officers page, Cloudflare access) before any email is added.")
		}
	}
	return 0
}
