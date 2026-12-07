package verify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"officerdashboard/internal/mcpcheck"
)

// HTTPClient is the client verify sends its requests with (an alias, so the setup command
// can hold one without importing net/http itself; see TestOnlyCfapiTalksHTTP).
type HTTPClient = http.Client

// Client returns hc (or a client with a 15 s timeout) that never follows a redirect: an
// Access sign-in redirect is an answer to report, and a request must never be carried to
// another host.
func Client(hc *http.Client) *http.Client {
	c := &http.Client{Timeout: 15 * time.Second}
	if hc != nil {
		cp := *hc
		c = &cp
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// answer is what one probe got back.
type answer struct {
	status    int
	location  string
	body      []byte
	json      map[string]any
	ray       string
	mitigated string // Cloudflare's cf-mitigated header (a challenge)
	access    bool   // Cloudflare included an Access domain or audience header
	host      string // the host the request went to
}

func get(ctx context.Context, hc *http.Client, rawURL string, header map[string]string) (*answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL is known to the caller; keep only the reason
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	a := &answer{status: resp.StatusCode, location: resp.Header.Get("Location"), body: body, ray: resp.Header.Get("Cf-Ray"),
		mitigated: resp.Header.Get("Cf-Mitigated"),
		access:    resp.Header.Get("Cf-Access-Domain") != "" || resp.Header.Get("Cf-Access-Aud") != "",
		host:      req.URL.Hostname()}
	var m map[string]any
	if json.Unmarshal(body, &m) == nil {
		a.json = m
	}
	return a, nil
}

// challenged reports whether a is a Cloudflare challenge or firewall page (Bot Fight Mode,
// a managed challenge, a WAF block), which is not Access and proves nothing about it.
func (a *answer) challenged() bool {
	if a.mitigated != "" {
		return true
	}
	body := string(a.body)
	for _, mark := range []string{"cf-chl", "challenge-platform", "Attention Required", "you have been blocked"} {
		if strings.Contains(body, mark) {
			return true
		}
	}
	return false
}

// accessStopped reports whether a is Cloudflare Access refusing a request: a redirect to
// a team's Access sign-in (a host under cloudflareaccess.com, or this host's own
// /cdn-cgi/access/ path), or a 401 or 403 with an Access header or a non-JSON body.
// Cloudflare challenges and firewall pages do not count as Access denials.
func (a *answer) accessStopped() bool {
	switch a.status {
	case http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect:
		u, err := url.Parse(a.location)
		if err != nil {
			return false
		}
		host := strings.ToLower(u.Hostname())
		return strings.HasSuffix(host, ".cloudflareaccess.com") || ((host == "" || host == strings.ToLower(a.host)) && strings.HasPrefix(u.Path, "/cdn-cgi/access/"))
	case http.StatusUnauthorized, http.StatusForbidden:
		return !a.challenged() && (a.access || !json.Valid(a.body))
	}
	return false
}

// challengeCheck is the check for a Cloudflare challenge where Access was expected.
func challengeCheck(c Check, a *answer) Check {
	c.Status = Problem
	c.Found = "Cloudflare answered with a challenge or firewall page (" + a.String() + "), not Access's sign-in, so it is not known whether Access is in front"
	c.Do = []string{"check Bot Fight Mode and the security rules for this hostname (docs/deploy/cloudflare.md step 6); `scripts/setup preview` compares them with the docs"}
	return c
}

func (a *answer) String() string {
	s := fmt.Sprintf("HTTP %d", a.status)
	if a.location != "" {
		if u, err := url.Parse(a.location); err == nil {
			s += " to " + u.Scheme + "://" + u.Host + u.Path // no query: it may carry a nonce
		}
	}
	return s
}

// Dashboard checks the dashboard through its public hostname: an unauthenticated request
// to the site is stopped by Access, then everything mcpcheck.Run checks (the open agent
// paths, the 401 on /mcp without a token, the consent page behind Access, and the
// service-token path). servicesID and servicesSecret are the Access service token for the
// services application, or empty.
func Dashboard(ctx context.Context, hc *http.Client, appURL, servicesID, servicesSecret string) []Check {
	hc = Client(hc)
	base, err := mcpcheck.Base(appURL)
	if err != nil {
		return []Check{{Section: SectionDashboard, Name: "public hostname", Status: Problem, Found: "APP_URL is not a usable URL",
			Expected: "APP_URL in .env is https://<dashboard hostname>", Do: []string{"set APP_URL with `scripts/setup host --app-url https://<hostname> --yes`"}}}
	}
	var out []Check
	a, err := get(ctx, hc, base+"/", nil)
	site := Check{Section: SectionDashboard, Name: "the site without signing in", Expected: "Cloudflare Access stops the request (its sign-in page), so it never reaches the dashboard"}
	switch {
	case err != nil:
		site.Status, site.Found = Problem, fmt.Sprintf("%s does not answer (%v)", base, err)
		site.Expected = "the dashboard answers through its public hostname, behind Cloudflare Access"
		site.Do = []string{"check that the stack runs (the Services lines above) and that cloudflared is connected: " +
			"`docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 cloudflared` in the deploy directory",
			"check the DNS record and the tunnel's public hostname in Cloudflare (docs/deploy/cloudflare.md step 1)"}
		// Nothing else can be checked through a hostname that does not answer.
		return append(out, site)
	case a.challenged():
		site = challengeCheck(site, a)
	case a.accessStopped():
		site.Status, site.Found = OK, "Access stops it ("+a.String()+")"
	case a.status >= 500:
		site.Status, site.Found = Problem, "Cloudflare or the dashboard answered "+a.String()+": the tunnel or the dashboard is down"
		site.Expected = "the dashboard answers through its public hostname, behind Cloudflare Access"
		site.Do = []string{"check the Services lines above and cloudflared's log: " +
			"`docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 cloudflared` in the deploy directory"}
	default:
		site.Status, site.Found = Problem, "the request got "+a.String()+" without any sign-in: Access did not stop it"
		site.Do = []string{"put the whole host behind the Access application `Officer Dashboard` with an empty path (docs/deploy/cloudflare.md step 3); " +
			"`scripts/setup preview` shows what is missing or different"}
	}
	out = append(out, site)
	results, err := mcpcheck.Run(ctx, mcpcheck.Options{URL: base, Client: hc, AccessClientID: servicesID, AccessClientSecret: servicesSecret})
	if err != nil {
		return append(out, Check{Section: SectionDashboard, Name: "agent and service paths", Status: Unchecked, Found: err.Error(),
			Expected: "mcp-check runs against APP_URL", Do: []string{"run it by hand: docs/deploy/cloudflare.md step 10"}})
	}
	for _, r := range results {
		c := Check{Section: SectionDashboard, Name: r.Name, Found: r.Detail,
			Expected: "what docs/deploy/cloudflare.md step 10 (mcp-check) expects"}
		switch {
		case r.Status == mcpcheck.Pass || r.Status == mcpcheck.Info:
			c.Status = OK
		case strings.HasPrefix(r.Detail, "429"):
			// The dashboard limits sign-in and upload attempts per address; a few runs in a
			// minute use them up. That says nothing about the install (review F-2 of #134).
			c.Status = Unchecked
			c.Do = []string{"wait a minute and run `scripts/setup verify` again: the dashboard limits sign-in and upload attempts per address"}
		default:
			c.Status = Problem
			hint := r.Hint
			if hint == "" {
				hint = "see docs/deploy/cloudflare.md step 10, which names the step to fix for each mcp-check line"
			}
			c.Do = []string{hint}
		}
		out = append(out, c)
	}
	return out
}

// Backup is what BackupStore needs: the sink origin and the three credentials the backup
// service sends. Bearer is sent only to SinkURL's host, and only with the Access headers.
type Backup struct {
	SinkURL                    string
	AccessID, AccessSecret     string
	Bearer                     string
	MinRevision, ImageRevision int       // the oldest Worker supporting retention and notification settings, and the one this image carries
	Now                        time.Time // for the age of the last backup
	MaxAge                     time.Duration
}

// sinkOrigin is u's https origin, or an error that says why it is not one.
func sinkOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return "", errors.New("BACKUP_SINK_URL is not an https://<backup hostname> origin")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

// BackupStore checks the backup Worker the way the docs describe (fresh-install.md step
// 4.7): without Access credentials the request is stopped at Access; with them but no
// bearer the Worker answers 401; with both it reports its revision and lists the
// snapshots, the newest of which says when the last backup succeeded.
func BackupStore(ctx context.Context, hc *http.Client, b Backup) []Check {
	hc = Client(hc)
	origin, err := sinkOrigin(b.SinkURL)
	if err != nil {
		return []Check{{Section: SectionBackups, Name: "backup store", Status: Problem, Found: err.Error(),
			Expected: "BACKUP_SINK_URL in backup.env is https://<backup hostname>",
			Do:       []string{"run `scripts/setup apply`, which writes it once the backup Worker's custom domain reads back, or set it by hand (docs/deploy/fresh-install.md step 4)"}}}
	}
	access := map[string]string{"CF-Access-Client-Id": b.AccessID, "CF-Access-Client-Secret": b.AccessSecret}
	var out []Check

	// 1. No credentials: Access must stop it.
	gate := Check{Section: SectionBackups, Name: "backup store without Access credentials", Expected: "Cloudflare Access stops the request before the Worker"}
	a, err := get(ctx, hc, origin+"/usage", nil)
	switch {
	case err != nil:
		gate.Status, gate.Found = Problem, fmt.Sprintf("%s does not answer (%v)", origin, err)
		gate.Expected = "the backup Worker answers on its custom domain, behind Access"
		gate.Do = []string{"`scripts/setup preview` shows whether the Worker, its custom domain and the backup Access application exist",
			"check the custom domain in Cloudflare: Workers & Pages → the backup Worker → Settings → Domains & Routes"}
		return append(out, gate)
	case a.challenged():
		gate = challengeCheck(gate, a)
	case a.accessStopped():
		gate.Status, gate.Found = OK, "Access stops it ("+a.String()+")"
	default:
		gate.Status, gate.Found = Problem, "the request reached the Worker ("+a.String()+") with no Access credentials"
		gate.Do = []string{"put the backup hostname behind its own Access application with a Service Auth policy for the backup service token " +
			"(`scripts/setup preview` names what is missing; docs/deploy/fresh-install.md step 4)"}
	}
	out = append(out, gate)

	if b.AccessID == "" || b.AccessSecret == "" {
		return append(out, Check{Section: SectionBackups, Name: "backup store with Access credentials", Status: Unchecked,
			Found:    "secrets/backup/access-client-id or access-client-secret is missing or empty",
			Expected: "the backup Access service token in secrets/backup/",
			Do:       []string{"run `scripts/setup apply`, which creates the token and writes both files, or write them by hand (docs/deploy/fresh-install.md step 4)"}})
	}
	// 2. Access credentials, no bearer: the Worker's own 401.
	nb := Check{Section: SectionBackups, Name: "backup store without the bearer", Expected: `Access lets the backup token through and the Worker answers 401 {"error":"unauthorized"}`}
	a, err = get(ctx, hc, origin+"/usage", access)
	switch {
	case err != nil:
		nb.Status, nb.Found, nb.Do = Unchecked, fmt.Sprintf("no answer (%v)", err), []string{"run `scripts/setup verify` again in a minute"}
	case a.status == http.StatusUnauthorized && a.json != nil && a.json["error"] == "unauthorized":
		nb.Status, nb.Found = OK, `the Worker's 401 {"error":"unauthorized"}`
	case a.accessStopped():
		nb.Status, nb.Found = Problem, "Access refused the backup service token ("+a.String()+")"
		nb.Do = []string{"check the token in Cloudflare (Zero Trust → Access controls → Service credentials → Service Tokens): it may have expired, or the backup " +
			"application's policy may name another token. `scripts/setup preview` compares them with what setup expects"}
	case a.status >= 200 && a.status < 300:
		nb.Status, nb.Found = Problem, "the Worker answered "+a.String()+" without the bearer"
		nb.Expected = "the Worker refuses every request without its bearer secret"
		nb.Do = []string{"the Worker has no BACKUP_BEARER_SECRET, or an old build: compare it with server/deploy/backup-sink. `scripts/setup preview` reports the Worker's state"}
	default:
		nb.Status, nb.Found = Problem, a.String()+", which is neither Access nor the Worker's 401"
		nb.Do = []string{"`scripts/setup preview` reports the Worker and its custom domain"}
	}
	out = append(out, nb)

	if b.Bearer == "" {
		return append(out, Check{Section: SectionBackups, Name: "backup store with the bearer", Status: Unchecked,
			Found: "secrets/backup/bearer is missing or empty", Expected: "the bearer the Worker holds as BACKUP_BEARER_SECRET",
			Do: []string{"run `scripts/setup host --yes`, which makes it, then `scripts/setup apply`, which uploads it with the Worker"}})
	}
	both := map[string]string{"Authorization": "Bearer " + b.Bearer}
	for k, v := range access {
		both[k] = v
	}
	// 3. The Worker's revision.
	rev := Check{Section: SectionBackups, Name: "backup Worker revision",
		Expected: fmt.Sprintf("revision %d or later for backup retention and notification settings; this image carries revision %d", b.MinRevision, b.ImageRevision)}
	a, err = get(ctx, hc, origin+"/version", both)
	switch {
	case err != nil:
		rev.Status, rev.Found, rev.Do = Unchecked, fmt.Sprintf("no answer (%v)", err), []string{"run `scripts/setup verify` again in a minute"}
	case a.status == http.StatusNotFound:
		rev = revision(rev, 1, b, "no GET /version, so revision 1 (deployed before it existed)")
	case a.status == http.StatusOK && a.json != nil:
		n, ok := a.json["revision"].(float64)
		if !ok {
			rev.Status, rev.Found, rev.Do = Problem, "GET /version gave no revision", []string{"redeploy the Worker from server/deploy/backup-sink (docs/deploy/fresh-install.md step 4.6)"}
			break
		}
		rev = revision(rev, int(n), b, fmt.Sprintf("revision %d", int(n)))
	case a.status == http.StatusUnauthorized && a.json != nil:
		rev.Status, rev.Found = Problem, "the Worker refuses the bearer in secrets/backup/bearer (401)"
		rev.Expected = "the Worker's BACKUP_BEARER_SECRET is the value in secrets/backup/bearer"
		rev.Do = []string{"check that BACKUP_SINK_URL in backup.env is this install's own backup hostname (the one `scripts/setup apply` printed; `scripts/setup preview` lists it), " +
			"not another install's, and whether secrets/backup/bearer changed recently (`ls -l secrets/backup/bearer`, for example after `--rotate backup-bearer`)",
			"if both are right, give the Worker the host's bearer: `npx wrangler secret put BACKUP_BEARER_SECRET` in server/deploy/backup-sink with the value of " +
				"secrets/backup/bearer. This replaces the Worker's secret: any other backup service still sending the old one is refused from then on"}
		out = append(out, rev)
		return out
	default:
		rev.Status, rev.Found, rev.Do = Problem, a.String(), []string{"`scripts/setup preview` reports the Worker's state"}
	}
	out = append(out, rev)

	// 4. The last backup.
	last := Check{Section: SectionBackups, Name: "last backup", Expected: fmt.Sprintf("a committed dashboard snapshot no more than %s old", b.MaxAge)}
	if b.MaxAge == 0 {
		last.Expected = "a committed dashboard snapshot within the configured schedule"
	}
	var snaps []struct {
		Kind      string `json:"kind"`
		CreatedAt string `json:"created_at"`
	}
	a, err = get(ctx, hc, origin+"/snapshots", both)
	switch {
	case err != nil:
		last.Status, last.Found, last.Do = Unchecked, fmt.Sprintf("no answer (%v)", err), []string{"run `scripts/setup verify` again in a minute"}
	case a.status != http.StatusOK || json.Unmarshal(a.body, &snaps) != nil:
		last.Status, last.Found, last.Do = Unchecked, "GET /snapshots gave "+a.String()+", not a list", []string{"`scripts/setup preview` reports the Worker's state"}
	default:
		last = lastBackup(last, snaps, b)
	}
	return append(out, last)
}

func revision(c Check, n int, b Backup, found string) Check {
	c.Found = found
	if n < b.MinRevision {
		c.Status = Problem
		c.Do = []string{fmt.Sprintf("redeploy the Worker from this image's server/deploy/backup-sink (docs/deploy/fresh-install.md step 4.6) to enable revision %d features. Backup uploads can continue with the older Worker", b.MinRevision)}
		return c
	}
	if n < b.ImageRevision {
		c.Status = Problem
		c.Do = []string{"deploy the backup Worker from this release to enable its current features"}
		return c
	}
	c.Status = OK
	return c
}

func lastBackup(c Check, snaps []struct {
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at"`
}, b Backup) Check {
	for _, s := range snaps {
		if s.Kind == "d1-weekly" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, s.CreatedAt)
		if err != nil {
			c.Status, c.Found, c.Do = Unchecked, "the newest snapshot's date cannot be read", []string{"list them by hand: GET /snapshots with the backup credentials"}
			return c
		}
		age := b.Now.Sub(t)
		c.Found = fmt.Sprintf("%s (%s ago)", t.UTC().Format("2006-01-02 15:04 UTC"), age.Round(time.Minute))
		if b.MaxAge == 0 {
			c.Status = Unchecked
			c.Found += "; the running backup service did not report its schedule"
			c.Do = []string{"check that the backup service is running this release, then run `scripts/setup verify` again"}
			return c
		}
		if age > b.MaxAge {
			c.Status = Problem
			c.Do = []string{"read the backup service's log: `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 backup` " +
				"in the deploy directory. It names the cause (most often BACKUP_AGE_RECIPIENT unset, or a refused credential)"}
			return c
		}
		c.Status = OK
		return c
	}
	c.Status, c.Found = Problem, "no backup has succeeded yet"
	c.Do = []string{"start the stack, or recreate the backup service so it reads backup.env: " +
		"`docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate backup` in the deploy directory; it backs up at once",
		"if it is running, read its log (`… logs --tail 50 backup`): it names the cause"}
	return c
}

// AccessSignIn reads which Access team and application Cloudflare sends a signed-out
// visitor of the dashboard to. Access answers such a request with a redirect to
// https://<team>.cloudflareaccess.com/cdn-cgi/access/login/<host>?kid=<AUD>, where kid is
// the application's audience tag (Cloudflare's own generateLoginURL builds it that way),
// so it names the application whose assertions the dashboard will receive on "/". ok is
// false when the answer is not such a redirect (no Access in front, a challenge page, an
// unexpected shape): then nothing is known and nothing should be concluded.
func AccessSignIn(ctx context.Context, hc *http.Client, appURL string) (team, aud string, ok bool, err error) {
	base, err := mcpcheck.Base(appURL)
	if err != nil {
		return "", "", false, err
	}
	a, err := get(ctx, Client(hc), base+"/", nil)
	if err != nil {
		return "", "", false, err
	}
	if a.status != http.StatusFound && a.status != http.StatusSeeOther && a.status != http.StatusTemporaryRedirect {
		return "", "", false, nil
	}
	u, err := url.Parse(a.location)
	if err != nil || !strings.HasPrefix(u.Path, "/cdn-cgi/access/login/") {
		return "", "", false, nil
	}
	team = strings.ToLower(u.Hostname())
	aud = strings.ToLower(u.Query().Get("kid"))
	if !strings.HasSuffix(team, ".cloudflareaccess.com") || !audienceTag(aud) {
		return "", "", false, nil
	}
	return team, aud, true, nil
}

// audienceTag reports whether s has the shape of an Access application audience tag.
func audienceTag(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
