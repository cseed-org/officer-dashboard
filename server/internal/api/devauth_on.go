//go:build dev

package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// DevBuild is true in binaries built with `-tags dev`.
const DevBuild = true

// Refusals (dev login off, missing or wrong key) are answered by the front-end handler, so
// they look exactly like the release build, where these routes do not exist.

// devInfo is the DevInfoResponse of src/core/contracts.ts.
type devInfo struct {
	Enabled     bool `json:"enabled"`
	KeyRequired bool `json:"keyRequired"`
	Authorized  bool `json:"authorized"`
}

func devKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// devKeyOK reports whether key unlocks dev login: always when DEV_AUTH_KEY is unset,
// otherwise only the exact key (compared in constant time). Nothing is remembered between
// requests: every sign-in carries the key.
func (s *Server) devKeyOK(key string) bool {
	want := s.cfg.DevAuthKey
	if want == "" {
		return true
	}
	return key != "" && subtle.ConstantTimeCompare([]byte(devKeyDigest(key)), []byte(devKeyDigest(want))) == 1
}

// devSameOrigin refuses a dev-login POST that another site submitted (login CSRF): a
// cross-site Sec-Fetch-Site, or an Origin naming another host. Unlike originOK it applies
// to anonymous requests, since signing in is the point.
func (c *Ctx) devSameOrigin() bool {
	if c.R.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := c.R.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, c.R.Host) || (c.S.host != "" && strings.EqualFold(u.Host, c.S.host))
}

var devConfirmPage = template.Must(template.New("dev").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex"><title>Developer sign-in</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:28rem;margin:4rem auto;padding:0 1rem}button{font:inherit;padding:.5rem 1rem}</style>
</head><body><main>
<h1>Developer sign-in</h1>
<p>Test build: continue as <strong>{{.Who}}</strong>{{if .Next}}, then open <code>{{.Next}}</code>{{end}}.</p>
<form method="post" action="/auth/dev">
{{range .Fields}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">
{{end}}<button type="submit">Continue</button>
</form>
</main></body></html>
`))

type devField struct{ Name, Value string }

// registerDev adds the developer sign-in of test builds. It needs DEV_AUTH=1 as well, and,
// with DEV_AUTH_KEY set, the key on every request.
//
//   - POST /auth/dev (form: as=leadership|director|officer|builder|mentor [user=<id>] | discord=<id>,
//     next, key) signs in. as= picks the oldest active non-owner user with that role
//     (creating a placeholder when there is none) or the given user, never an owner;
//     discord= signs in as that Discord account the way /auth/callback would, never as
//     leadership or an owner. as=owner (the owner UI's e2e tests) works only without
//     DEV_AUTH_KEY, i.e. on a loopback-only local server.
//   - GET /auth/dev?… only shows a confirmation page whose button posts that form, so a
//     shared link still works but a link or image elsewhere cannot sign anyone in.
//   - GET /auth/dev/info tells the static login page whether to show the developer panel.
//
// Without the key every variant answers exactly like the release build (no route).
func (s *Server) registerDev(_ *http.ServeMux, h func(string, handlerFunc)) {
	h("GET /auth/dev/info", func(c *Ctx) error {
		if !c.S.cfg.DevAuth {
			c.S.staticHandler().ServeHTTP(c.W, c.R)
			return nil
		}
		c.W.Header().Set("Cache-Control", "no-store")
		writeJSON(c.W, http.StatusOK, devInfo{Enabled: true, KeyRequired: c.S.cfg.DevAuthKey != "", Authorized: c.S.devKeyOK(c.R.URL.Query().Get("key"))})
		return nil
	})
	h("GET /auth/dev", func(c *Ctx) error {
		q := c.R.URL.Query()
		if !c.S.cfg.DevAuth || !c.S.devKeyOK(q.Get("key")) {
			c.S.staticHandler().ServeHTTP(c.W, c.R)
			return nil
		}
		var fields []devField
		for _, k := range []string{"as", "user", "discord", "launchpad", "next", "key"} {
			if v := q.Get(k); v != "" {
				fields = append(fields, devField{k, v})
			}
		}
		who := q.Get("as")
		if d := q.Get("discord"); d != "" {
			who = "Discord account " + d
			if q.Get("launchpad") != "" {
				who += " (accepting a Launchpad invite)"
			}
		}
		if who == "" {
			who = "?"
		}
		next := ""
		if n := auth.SafeNext(q.Get("next")); n != "/" {
			next = n
		}
		hdr := c.W.Header()
		hdr.Set("Content-Type", "text/html; charset=utf-8")
		hdr.Set("Cache-Control", "no-store")
		// (Referrer-Policy stays same-origin: no-referrer would make the form post send
		// Origin: null, which devSameOrigin rightly refuses.)
		// No script at all; the inline <style> and the same-origin form post are all it needs.
		hdr.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		return devConfirmPage.Execute(c.W, map[string]any{"Who": who, "Next": next, "Fields": fields})
	})
	h("POST /auth/dev", func(c *Ctx) error {
		c.R.Body = http.MaxBytesReader(c.W, c.R.Body, 8<<10)
		if err := c.R.ParseForm(); err != nil {
			return badRequest("Invalid form")
		}
		f := c.R.PostForm
		if !c.S.cfg.DevAuth || !c.S.devKeyOK(f.Get("key")) {
			c.S.staticHandler().ServeHTTP(c.W, c.R)
			return nil
		}
		if !c.devSameOrigin() {
			return forbidden("Cross-origin request blocked")
		}
		next := auth.SafeNext(f.Get("next"))
		ctx := c.Context()
		if t := f.Get("launchpad"); t != "" {
			// Accept a Launchpad invite as this Discord account, exactly as /auth/callback does
			// after Discord sign-in: same binding rules, same redirects (join page on refusal).
			id := f.Get("discord")
			if !discordIDRE.MatchString(id) || len(t) > 128 {
				return badRequest("launchpad needs discord=<17–20 digit ID> and the invite token")
			}
			c.S.log.Warn("[dev-auth] accepting launchpad invite", "discord", id)
			return c.portalAccept(id, auth.SHA256Hex(t))
		}
		if id := f.Get("discord"); id != "" {
			var userID, reason string
			err := c.S.db.Write(ctx, func(w *store.Queries) error {
				if u, err := w.UserByDiscordID(ctx, id); err == nil {
					// Leadership and owners keep needing real Discord sign-in.
					if u.IsOwner || auth.HasRole(u.Role, auth.RoleLeadership) {
						return forbidden("Developer sign-in by Discord ID cannot target leadership")
					}
					if !u.Active {
						reason = "inactive"
					}
					userID = u.ID
					return nil
				}
				var err error
				userID, reason, err = c.S.acceptInvite(ctx, w, id, nil, "")
				if err == nil && userID == "" && reason == "" {
					reason = "not_allowlisted"
				}
				return err
			})
			if err != nil {
				return err
			}
			if reason != "" {
				return c.loginRedirect(reason)
			}
			if err := c.newSession(ctx, userID); err != nil {
				return err
			}
			http.Redirect(c.W, c.R, c.S.landing(ctx, userID, next), http.StatusSeeOther)
			return nil
		}
		as := f.Get("as")
		if as == "owner" {
			// Owner controls need e2e coverage, but only on a developer's own machine: no
			// DEV_AUTH_KEY means checkExposure kept this server on loopback. A keyed (shared)
			// test deployment never hands out ownership.
			if c.S.cfg.DevAuthKey != "" {
				return forbidden("Developer sign-in cannot target a dashboard owner")
			}
			owners, err := c.S.db.Read().Owners(ctx)
			if err != nil {
				return err
			}
			var owner *store.User
			for i := range owners {
				if owners[i].Active {
					owner = &owners[i]
					break
				}
			}
			if owner == nil {
				return badRequest("No active owner to sign in as")
			}
			c.S.log.Warn("[dev-auth] signing in", "as", "owner", "user", owner.ID)
			if f.Get("orgsetup") == "reset" {
				// Replays organization setup (web/tests/org-setup.spec.ts): the install needs it
				// again and has no name, as a new one would. Owner sign-in is loopback-only (above).
				if err := c.S.db.Write(ctx, func(w *store.Queries) error {
					return w.Exec(ctx, `UPDATE club_settings SET org_setup_completed_at=NULL, org_setup_step='organization', org_name='' WHERE id=1`)
				}); err != nil {
					return err
				}
			}
			if err := c.newSession(ctx, owner.ID); err != nil {
				return err
			}
			// As after Discord sign-in, an install that needs setup sends its owner there.
			if required, err := orgSetupRequired(ctx, c.S.db.Read()); err == nil && required {
				next = "/org-setup"
			}
			http.Redirect(c.W, c.R, next, http.StatusSeeOther)
			return nil
		}
		if as == "builder" || as == "mentor" {
			// Launchpad portal session for a seeded (or given) active account: user=<account id>.
			accounts, err := c.S.db.Read().LaunchpadAccounts(ctx)
			if err != nil {
				return err
			}
			var pick *store.LaunchpadAccount
			for i := len(accounts) - 1; i >= 0; i-- { // oldest first
				a := &accounts[i]
				if a.Kind != as || a.Status != "active" || (f.Get("user") != "" && a.ID != f.Get("user")) {
					continue
				}
				if id, reason, err := c.S.portalAccountFor(ctx, *a.DiscordID); err == nil && reason == "" && id == a.ID {
					pick = a
					break
				}
			}
			if pick == nil {
				return badRequest("No active " + as + " account to sign in as")
			}
			c.S.log.Warn("[dev-auth] signing in", "as", as, "account", pick.ID)
			if err := c.S.createPortalSession(ctx, c.W, c.R, pick.ID); err != nil {
				return err
			}
			if next == "/" {
				next = "/launchpad"
			}
			http.Redirect(c.W, c.R, next, http.StatusSeeOther)
			return nil
		}
		if as != auth.RoleDirector && as != auth.RoleOfficer && as != auth.RoleLeadership {
			http.Error(c.W, "as must be leadership, director, officer, builder or mentor", http.StatusBadRequest)
			return nil
		}
		var userID string
		err := c.S.db.Write(ctx, func(w *store.Queries) error {
			if id := f.Get("user"); id != "" {
				u, err := w.UserByID(ctx, id)
				if err != nil || !u.Active || u.Role != as {
					return badRequest("user must be an active " + as)
				}
				if u.IsOwner {
					return forbidden("Developer sign-in cannot target a dashboard owner")
				}
				userID = u.ID
				if f.Get("onboarding") == "reset" {
					// Replays the V0.9 intro + intake for this account, as for an existing officer on the release that shipped it.
					return w.SetOnboardingVersion(ctx, userID, 0)
				}
				return nil
			}
			u, err := w.FirstActiveUserWithRole(ctx, as)
			if err == nil {
				userID = u.ID
				return nil
			}
			userID = "dev-" + as
			discord := "000000000000000002"
			if as == auth.RoleDirector {
				discord = "000000000000000001"
			}
			if as == auth.RoleLeadership {
				discord = "000000000000000003"
			}
			now := store.Ms(c.S.nowMs())
			if err := w.InsertUser(ctx, store.User{ID: userID, DiscordID: discord, Name: "Dev " + as, Role: as, Active: true, CreatedAt: now, UpdatedAt: now}); err != nil {
				return err
			}
			// Placeholders stand in for existing accounts; the onboarding specs reset one on purpose.
			return w.SetOnboardingVersion(ctx, userID, OnboardingVersion)
		})
		if err != nil {
			return err
		}
		c.S.log.Warn("[dev-auth] signing in", "as", as, "user", userID)
		if err := c.newSession(ctx, userID); err != nil {
			return err
		}
		if f.Get("onboarding") == "reset" {
			if st, err := c.S.onboardingState(ctx, c.S.db.Read(), userID); err == nil && st != nil {
				next = "/onboarding"
			}
		}
		if as == auth.RoleLeadership {
			if required, err := orgSetupRequired(ctx, c.S.db.Read()); err == nil && required {
				next = "/org-setup"
			}
		}
		http.Redirect(c.W, c.R, next, http.StatusSeeOther)
		return nil
	})
}
