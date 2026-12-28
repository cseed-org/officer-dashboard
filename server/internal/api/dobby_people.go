package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"officerdashboard/internal/store"
)

// Dobby and people's addresses. It may ask whether an address signs an active officer in, and gets
// a yes or no; the only addresses it is given are the named officer's own.

// dobbyCheckMax is how many addresses one check takes.
const dobbyCheckMax = 10

// dobbyOfficersCheck compares with the sign-in address only. Officers set their calendar address
// and their other email themselves, so a yes for those would let anyone vouch for any address.
// It is a POST to keep the addresses out of URLs, and so out of proxies' logs. It changes nothing.
func (c *Ctx) dobbyOfficersCheck() error {
	if err := c.dobbyRead("dobby:read", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("emails")
	if err != nil {
		return err
	}
	var emails []string
	if err := unmarshalField(fields, "emails", &emails); err != nil {
		return err
	}
	if len(emails) == 0 || len(emails) > dobbyCheckMax {
		return badRequest("Send 1 to 10 emails")
	}
	lookAlike := make([]bool, len(emails))
	for i, e := range emails {
		// Lowering turns a few other letters into ASCII ones, so into somebody else's address.
		lookAlike[i] = strings.ContainsFunc(e, func(r rune) bool { return r > unicode.MaxASCII })
		emails[i] = strings.ToLower(strings.TrimSpace(e)) // as access_email is stored
		if n := utf8.RuneCountInString(emails[i]); n == 0 || n > 254 {
			return badRequest("An email has 1 to 254 characters")
		}
	}
	if ok, wait := c.S.dobbyLimit.checks.allowN(c.Token.ID, len(emails)); !ok {
		return c.dobbyLimited(wait, "Too many addresses; try again in a minute")
	}
	active := make([]bool, len(emails))
	for i, e := range emails {
		if lookAlike[i] {
			continue
		}
		u, err := c.S.db.Read().UserByAccessEmail(c.Context(), e)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		active[i] = err == nil && u.Active
	}
	writeJSON(c.W, http.StatusOK, map[string]any{"active": active})
	return nil
}

// dobbyCalendarEmail takes dobby:write also to read: a token with only dobby:read can come from
// someone who may not see everything an officer has.
func (c *Ctx) dobbyCalendarEmail() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	return c.writeDobbyCalendarEmail()
}

func (c *Ctx) dobbyCalendarEmailPut() error {
	if err := c.dobbyRead("dobby:write", true); err != nil {
		return err
	}
	fields, err := c.dobbyBody("calendarEmail")
	if err != nil {
		return err
	}
	if fields["calendarEmail"] == nil {
		return badRequest("Send calendarEmail, or null to use the account email")
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if _, err := c.dobbyChange(dobbyWrite{scope: "dobby:write", id: c.User.ID}, body, body, (*Ctx).calendarPut); err != nil {
		return err
	}
	return c.writeDobbyCalendarEmail()
}

func (c *Ctx) writeDobbyCalendarEmail() error {
	s, err := c.calendarSettings(c.Context(), c.S.db.Read(), c.User.ID)
	if err != nil {
		return err
	}
	writeJSON(c.W, http.StatusOK, map[string]any{"accountEmail": s.AccountEmail, "calendarEmail": s.CalendarEmail, "effectiveEmail": s.EffectiveEmail})
	return nil
}

// dobbyGuests is who a meeting invites: officers and teams by name, everyone else as a number.
type dobbyGuests struct {
	Officers []dobbyRef `json:"officers"`
	Teams    []dobbyRef `json:"teams"`
	// Everyone: all active officers are invited.
	Everyone bool `json:"everyone"`
	Emails   int  `json:"emails"`
}

func dobbyGuestsView(invitees []store.OrgInvitee, people *peopleIndex) dobbyGuests {
	g := dobbyGuests{Officers: []dobbyRef{}, Teams: []dobbyRef{}}
	for _, v := range invitees {
		switch v.Kind {
		case "all":
			g.Everyone = true
		case "email":
			g.Emails++
		case "user":
			if u := people.users[v.Ref]; u != nil && u.Active {
				g.Officers = append(g.Officers, dobbyRef{u.ID, u.Name})
			} else if u != nil {
				g.Officers = append(g.Officers, dobbyRef{u.ID, store.FormerOfficer})
			}
		case "subteam":
			if t := people.subteam(v.Ref); t != nil {
				g.Teams = append(g.Teams, dobbyRef{t.ID, t.Name})
			}
		}
	}
	return g
}

// dobbyGuestChange is what addInvitees and removeInvitees ask for.
type dobbyGuestChange struct{ add, remove []store.OrgInvitee }

// takeDobbyGuests takes both lists out of a request's fields. Dobby changes officers and teams
// only: guests by email, and inviting everyone, stay as they are.
func takeDobbyGuests(fields map[string]json.RawMessage) (*dobbyGuestChange, error) {
	take := func(name string) ([]store.OrgInvitee, error) {
		raw, sent := fields[name]
		delete(fields, name)
		var list []struct{ Kind, ID string }
		if !sent {
			return nil, nil
		}
		if err := jsonUnmarshal(raw, &list); err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, badRequest(name + " is empty")
		}
		out := make([]store.OrgInvitee, len(list))
		for i, g := range list {
			if g.Kind != "user" && g.Kind != "subteam" || g.ID == "" {
				return nil, badRequest(`Name each guest in ` + name + ` as {kind: "user" or "subteam", id}`)
			}
			out[i] = store.OrgInvitee{Kind: g.Kind, Ref: g.ID}
		}
		return out, nil
	}
	add, err := take("addInvitees")
	if err != nil {
		return nil, err
	}
	remove, err := take("removeInvitees")
	if err != nil || add == nil && remove == nil {
		return nil, err
	}
	for _, v := range add {
		if slices.Contains(remove, v) {
			return nil, badRequest("The same guest is in addInvitees and removeInvitees")
		}
	}
	return &dobbyGuestChange{add, remove}, nil
}

// apply gives the meeting's new invitees. Someone to remove has to be invited by name: an officer
// who is there through a team would stay invited, and Dobby would have said otherwise.
func (g *dobbyGuestChange) apply(now []store.OrgInvitee, people *peopleIndex) ([]store.OrgInvitee, error) {
	out := append([]store.OrgInvitee{}, now...) // never nil
	for _, v := range g.remove {
		i := slices.Index(out, v)
		if i < 0 {
			return nil, badRequest("Not invited by name, so not removed: " + v.Ref)
		}
		out = slices.Delete(out, i, i+1)
	}
	for _, v := range g.add {
		u, known := people.users[v.Ref], people.subteam(v.Ref) != nil
		if v.Kind == "user" && (u == nil || !u.Active) || v.Kind == "subteam" && !known {
			return nil, badRequest("No such officer or team: " + v.Ref)
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out, nil
}
