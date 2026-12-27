package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

func (e *testEnv) count(q string, args ...any) int64 {
	e.t.Helper()
	return e.scalar(q, args...).(int64)
}

func guest(kind, id string) map[string]any { return map[string]any{"kind": kind, "id": id} }

func TestDobbyChecksSignInAddresses(t *testing.T) {
	t.Parallel()
	var logs syncBuffer
	e := newEnv(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(&logs, nil)) })
	e.srv.dobbyLimit = newDobbyLimits(-1, -1, -1, dobbyChecksPerMinute, e.cfg.Now)
	t.Cleanup(e.srv.WaitBackground)
	_, token := e.dobbyToken("dobby:read")
	e.exec(`UPDATE users SET school_email = 'priya.school@example.org', access_email = 'priya.school@example.org', personal_email = 'priya.own@example.org', calendar_email = 'outside@example.org', email = 'priya.account@example.org' WHERE id = 'user-priya'`)
	e.exec(`UPDATE users SET school_email = 'marcus@example.org', personal_email = 'marcus.signs.in@example.org', access_use_personal = 1, access_email = 'marcus.signs.in@example.org' WHERE id = 'user-marcus'`)
	e.exec(`UPDATE users SET school_email = 'riley@example.org', access_email = 'riley@example.org', active = 0 WHERE id = 'user-riley'`)
	check := func(body any) reply { return e.post(dobbyBase+"/officers/check", body, dobby(token, discordPriya, "")) }

	// Someone who waits in a group invite is no officer yet.
	e.exec(`INSERT INTO invite_groups(id, created_by, token_hash, sealed_token, expires_at, created_at) VALUES('group-1', 'user-priya', 'hash', 'sealed', ?, ?)`, e.clock.UnixMilli()+864e5, e.clock.UnixMilli())
	e.exec(`INSERT INTO invite_group_people(id, group_id, name, email, created_at) VALUES('person-1', 'group-1', 'Alex Example', 'waiting@example.org', ?)`, e.clock.UnixMilli())
	e.exec(`UPDATE users SET school_email = 'kim@example.org', access_email = 'kim@example.org' WHERE id = 'user-ava'`)
	if n := e.count(`SELECT count(*) FROM users WHERE id = 'user-ava' AND active = 1`); n != 1 {
		t.Fatal("no active officer for the look-alike address")
	}
	lookAlikes := e.mustOK(check(map[string]any{"emails": []string{"kim@example.org", "\u212aim@example.org", "waiting@example.org"}}))
	if got := strings.TrimSpace(string(lookAlikes.Raw)); got != `{"active":[true,false,false]}` {
		t.Errorf("a look-alike and someone invited: %s", got)
	}
	e.clock = e.clock.Add(time.Minute)

	const kept = `SELECT (SELECT count(*) FROM audit_log) + (SELECT count(*) FROM dobby_requests)`
	before := e.count(kept)
	r := e.mustOK(check(map[string]any{"emails": []string{
		"priya.school@example.org", "outside@example.org", "priya.own@example.org", "priya.account@example.org", " Marcus.Signs.In@Example.org ",
		"marcus@example.org", "riley@example.org", "nobody@example.org", "not an address", "priya.school@example.org"}}))
	if got, want := strings.TrimSpace(string(r.Raw)), `{"active":[true,false,false,false,true,false,false,false,false,true]}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if n := e.count(kept); n != before {
		t.Errorf("a check is kept: %d rows, %d before", n, before)
	}
	// An officer who makes an outside address their own calendar address can't vouch for it that way.
	_, writer := e.dobbyToken("dobby:write")
	e.mustOK(e.do("PUT", dobbyBase+"/calendar-email", map[string]any{"calendarEmail": "friend@example.com"}, dobby(writer, discordPriya, "people-key-1")))
	if r := e.mustOK(check(map[string]any{"emails": []string{"friend@example.com"}})); r.at("active", 0) != false {
		t.Errorf("their own calendar address counts: %s", r.Raw)
	}

	e.clock = e.clock.Add(time.Minute)
	eleven := strings.Split(strings.Repeat("a@example.org ", 11), " ")[:11]
	for name, body := range map[string]any{"none": map[string]any{"emails": []string{}}, "no field": map[string]any{}, "too many": map[string]any{"emails": eleven},
		"empty": map[string]any{"emails": []string{" "}}, "long": map[string]any{"emails": []string{strings.Repeat("a", 255)}}, "a number": map[string]any{"emails": []int{1}},
		"null": map[string]any{"emails": []any{nil}}, "a string": map[string]any{"emails": "a@example.org"}, "more fields": map[string]any{"emails": eleven[:1], "all": true}, "no body": nil} {
		expectStatus(t, name, check(body), 400)
	}
	// Addresses are counted, not calls, and the refused ones above were not.
	for range dobbyChecksPerMinute / dobbyCheckMax {
		e.mustOK(check(map[string]any{"emails": eleven[:dobbyCheckMax]}))
	}
	if r := check(map[string]any{"emails": eleven[:1]}); r.Status != 429 || r.str("error", "code") != "rate_limited" || r.Header.Get("Retry-After") == "" {
		t.Errorf("over the limit: %d %s", r.Status, r.Raw)
	}
	e.mustOK(e.get(dobbyBase+"/programs", dobby(token, "", ""))) // other reads go on

	if strings.Contains(logs.String(), "example.org") || strings.Contains(logs.String(), "example.com") {
		t.Errorf("the log has an address: %s", logs.String())
	}
}

func TestDobbyCalendarEmailIsTheOfficersOwn(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	tokenID, token := e.dobbyToken(dobbyScopes...)
	e.exec(`UPDATE users SET email = 'priya@example.org' WHERE id = 'user-priya'`)
	e.exec(`UPDATE users SET email = 'marcus@example.org', calendar_email = 'marcus.calendar@example.org' WHERE id = 'user-marcus'`)
	const path = dobbyBase + "/calendar-email"
	put := func(key string, body any) reply { return e.do("PUT", path, body, dobby(token, discordPriya, key)) }
	want := func(what string, r reply, calendar any, effective string) {
		t.Helper()
		e.mustOK(r)
		wantKeys(t, what, any(r.Body), "accountEmail calendarEmail effectiveEmail")
		if r.at("accountEmail") != "priya@example.org" || r.at("calendarEmail") != calendar || r.at("effectiveEmail") != effective {
			t.Errorf("%s: %s", what, r.Raw)
		}
	}
	want("at first", e.get(path, dobby(token, discordPriya, "")), nil, "priya@example.org")
	set := map[string]any{"calendarEmail": " Priya.Calendar@Example.org "}
	want("set", put("calendar-key-1", set), "priya.calendar@example.org", "priya.calendar@example.org")
	want("read", e.get(path, dobby(token, discordPriya, "")), "priya.calendar@example.org", "priya.calendar@example.org")
	want("cleared", put("calendar-key-2", map[string]any{"calendarEmail": nil}), nil, "priya@example.org")
	want("the first one again changes nothing", put("calendar-key-1", set), nil, "priya@example.org")
	expectStatus(t, "its key for another address", put("calendar-key-1", map[string]any{"calendarEmail": "x@example.org"}), 409)
	if got := e.scalar(`SELECT group_concat(DISTINCT actor_user_id || ' ' || actor_token_id || ' ' || entity_id) FROM audit_log WHERE action = 'calendar.email_changed'`); got != "user-priya "+tokenID+" user-priya" {
		t.Errorf("audited as %v", got)
	}
	// The site's own rules.
	site := e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": "marcus.calendar@example.org"}, e.officer())
	if r := put("calendar-key-3", map[string]any{"calendarEmail": "marcus.calendar@example.org"}); r.Status != 409 || string(r.Raw) != string(site.Raw) {
		t.Errorf("another officer's address: %d %s, on the site %s", r.Status, r.Raw, site.Raw)
	}
	for name, body := range map[string]any{"no address": map[string]any{"calendarEmail": "priya"}, "nothing": map[string]any{}, "the mode": map[string]any{"mode": "calendar"},
		"both": map[string]any{"calendarEmail": nil, "mode": "invites"}, "somebody else": map[string]any{"calendarEmail": nil, "userId": "user-marcus"}, "no body": nil} {
		expectStatus(t, name, put("calendar-key-3", body), 400)
	}
	expectStatus(t, "without a key", put("", set), 400)
	if got := e.scalar(`SELECT calendar_email FROM users WHERE id = 'user-marcus'`); got != "marcus.calendar@example.org" {
		t.Errorf("Marcus's address is now %v", got)
	}
}

func TestDobbyChangesSingleGuests(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyToken(dobbyScopes...)
	e.exec(`INSERT INTO subteams(id, name) VALUES('team-guests', 'Guests team')`)
	made := e.mustOK(e.post("/api/orgcal/events", map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "sendInvites": true,
		"invitees": []any{map[string]any{"kind": "email", "ref": "speaker@example.com"}, map[string]any{"kind": "user", "ref": "user-marcus"}, map[string]any{"kind": "email", "ref": "guest@example.com"}}}, e.officer()))
	id, at := made.str("event", "id"), isoMs(made.num("event", "updatedAt"))
	patch := func(key string, body map[string]any) reply {
		e.clock = e.clock.Add(time.Second)
		if body["expectedUpdatedAt"] == nil {
			body = with(body, "expectedUpdatedAt", at)
		}
		return e.do("PATCH", dobbyBase+"/meetings/"+id, body, dobby(token, discordPriya, key))
	}
	guests := func(r reply, want string) {
		t.Helper()
		e.mustOK(r)
		at = r.str("meeting", "updatedAt")
		wantKeys(t, "guests", r.at("meeting", "guests"), "officers teams everyone emails")
		raw, _ := json.Marshal(r.at("meeting", "guests"))
		if string(raw) != want || strings.Contains(string(r.Raw), "example.com") {
			t.Errorf("got %s, want %s", r.Raw, want)
		}
	}
	marcus, priya := e.scalar(`SELECT name FROM users WHERE id = 'user-marcus'`), e.scalar(`SELECT name FROM users WHERE id = 'user-priya'`)
	const both = `{"emails":2,"everyone":false,"officers":[{"id":"user-%s","name":"%s"}],"teams":[%s]}`

	first := map[string]any{"addInvitees": []any{guest("user", "user-priya"), guest("subteam", "team-guests")}, "removeInvitees": []any{guest("user", "user-marcus")}, "sendInvites": true, "title": "Planning 2", "expectedUpdatedAt": at}
	want := fmt.Sprintf(both, "priya", priya, `{"id":"team-guests","name":"Guests team"}`)
	guests(patch("guests-key-1", first), want)
	guests(patch("guests-key-1", first), want) // repeated, though who it removes is gone
	if got := e.scalar(`SELECT title || send_invites FROM org_cal_events WHERE id = ?`, id); got != "Planning 21" {
		t.Errorf("saved as %v", got)
	}
	if n := e.count(`SELECT count(*) FROM org_cal_invitees WHERE event_id = ? AND kind = 'email'`, id); n != 2 {
		t.Errorf("%d guests by email are left", n)
	}
	expectStatus(t, "stale", patch("guests-key-2", with(first, "title", "x")), 409)
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-riley'`)
	for name, body := range map[string]map[string]any{
		"not invited":      {"removeInvitees": []any{guest("user", "user-marcus")}},
		"an email":         {"addInvitees": []any{guest("email", "new@example.com")}},
		"out by email":     {"removeInvitees": []any{guest("email", "guest@example.com")}},
		"everyone":         {"addInvitees": []any{guest("all", "")}},
		"a stranger":       {"addInvitees": []any{guest("user", "nobody")}},
		"a former officer": {"addInvitees": []any{guest("user", "user-riley")}},
		"no such team":     {"addInvitees": []any{guest("subteam", "user-marcus")}},
		"in and out":       {"addInvitees": []any{guest("user", "user-priya")}, "removeInvitees": []any{guest("user", "user-priya")}},
		"ref for id":       {"addInvitees": []any{map[string]any{"kind": "user", "ref": "user-marcus"}}},
		"nobody":           {"addInvitees": []any{}},
		"the whole list":   {"invitees": []any{}},
	} {
		expectStatus(t, name, patch("guests-key-3", with(body, "sendInvites", true)), 400)
	}
	add := map[string]any{"addInvitees": []any{guest("user", "user-marcus")}}
	expectStatus(t, "are they emailed?", patch("guests-key-3", add), 400)
	guests(patch("guests-key-3", map[string]any{"title": "Planning 3", "sendInvites": true}), want)

	// The same request several times at once adds the guest once, and every answer is the meeting.
	add = map[string]any{"addInvitees": []any{guest("user", "user-marcus"), guest("user", "user-priya")}, "removeInvitees": []any{guest("subteam", "team-guests")}, "sendInvites": false, "expectedUpdatedAt": at}
	e.clock = e.clock.Add(time.Second)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if r := e.do("PATCH", dobbyBase+"/meetings/"+id, add, dobby(token, discordPriya, "guests-key-4")); r.Status != 200 || len(r.list("meeting", "guests", "officers")) != 2 {
				t.Errorf("at once: %d %s", r.Status, r.Raw)
			}
		})
	}
	wg.Wait()
	if n := e.count(`SELECT count(*) FROM org_cal_invitees WHERE event_id = ?`, id); n != 4 {
		t.Errorf("%d guests, want 4", n)
	}
	// The calendar says the same, and a former officer has no name there.
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-marcus'`)
	r := e.mustOK(e.get(dobbyBase+"/calendar?from=2026-11-24&to=2026-11-25", dobby(token, "", "")))
	if !strings.Contains(string(r.Raw), "A former officer") || strings.Contains(string(r.Raw), marcus.(string)) || strings.Contains(string(r.Raw), "@") {
		t.Errorf("the calendar: %s", r.Raw)
	}
}

// Dobby's doctor asks this to learn whether its token may write.
func TestDobbyMeetingWithoutAnythingMakesNothing(t *testing.T) {
	t.Parallel()
	e := newDobbyEnv(t)
	_, token := e.dobbyToken("dobby:write")
	_, reader := e.dobbyToken("dobby:read")
	const rows = `SELECT (SELECT count(*) FROM org_cal_events) + (SELECT count(*) FROM audit_log) + (SELECT count(*) FROM dobby_requests)`
	before := e.count(rows)
	expectStatus(t, "no body, no key", e.do("POST", dobbyBase+"/meetings", nil, dobby(token, discordPriya, "")), 400)
	expectStatus(t, "a token that may not", e.do("POST", dobbyBase+"/meetings", nil, dobby(reader, discordPriya, "")), 403)
	if n := e.count(rows); n != before {
		t.Errorf("%d rows, %d before", n, before)
	}
}
