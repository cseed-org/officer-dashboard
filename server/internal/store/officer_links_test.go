package store

import (
	"fmt"
	"testing"
)

// linkState is an account's link and who the rule says the account is.
func (e *peopleEnv) linkState(user string) string {
	e.t.Helper()
	l, err := e.db.Read().OfficerLink(e.ctx, user)
	if err != nil {
		e.t.Fatal(err)
	}
	link := "no link"
	if l != nil {
		if link = "active " + l.MemberID; l.Paused != nil {
			link = *l.Paused + " " + l.MemberID
		}
	}
	var who string
	if err := e.db.R.QueryRow(`SELECT coalesce((SELECT coalesce(person_id,'conflict') FROM officer_member WHERE user_id=?),'nobody')`, user).Scan(&who); err != nil {
		e.t.Fatal(err)
	}
	return link + ", is " + who
}

func (e *peopleEnv) wantLink(when, want string) {
	e.t.Helper()
	if got := e.linkState("u-1"); got != want {
		e.t.Errorf("%s: %q, want %q", when, got, want)
	}
}

// linkEnv has m-1 and m-2, and u-1, whose address nobody has, linked to m-1.
func linkEnv(t *testing.T) *peopleEnv {
	e := newPeopleEnv(t)
	e.memberCS("m-1", "First", "Sample", "one@uw.example", "", "", "2025-01-01")
	e.memberCS("m-2", "Second", "Sample", "two@uw.example", "", "", "2025-01-01")
	e.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,school_email) VALUES('u-1','300000000000000001','Officer','officer',0,1,'desk@uw.example')`)
	e.link("m-1")
	e.wantLink("linked", "active m-1, is m-1")
	return e
}

func (e *peopleEnv) link(member string) {
	e.t.Helper()
	e.write(func(q *Queries) error {
		_, err := q.SaveOfficerLink(e.ctx, "u-1", member, nil, 1)
		return err
	})
}

func (e *peopleEnv) change(query string, args ...any) {
	e.t.Helper()
	e.write(func(q *Queries) error { return q.Exec(e.ctx, query, args...) })
}

func TestALinkPausesAndStaysPaused(t *testing.T) {
	t.Parallel()
	account := `UPDATE users SET school_email=? WHERE id='u-1'`
	joined := `UPDATE members_mirror SET join_date=? WHERE person_id='m-1'`
	type step struct {
		query, arg, want string
	}
	for what, steps := range map[string][]step{
		"the officer's email becomes the member's": {
			{account, "one@uw.example", "active m-1, is m-1"},
			{account, "desk@uw.example", "active m-1, is m-1"},
		},
		"the officer's email becomes another member's": {
			{account, "two@uw.example", "emails m-1, is conflict"},
			{account, "desk@uw.example", "emails m-1, is nobody"},
			{account, "one@uw.example", "emails m-1, is m-1"},
		},
		"another member gets the officer's email": {
			{`UPDATE members_mirror SET uw_email=? WHERE person_id='m-2'`, "desk@uw.example", "emails m-1, is conflict"},
			{`UPDATE members_mirror SET uw_email=? WHERE person_id='m-2'`, "two@uw.example", "emails m-1, is nobody"},
		},
		"the email is confirmed for another member": {
			{`INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(?,'m-2',1)`, "desk@uw.example", "emails m-1, is conflict"},
			{`DELETE FROM member_emails WHERE email=?`, "desk@uw.example", "emails m-1, is nobody"},
		},
		"the ID is registered again": {
			{joined, "2026-01-01", "registered_again m-1, is nobody"},
			{joined, "2025-01-01", "registered_again m-1, is nobody"},
			{account, "one@uw.example", "registered_again m-1, is m-1"},
		},
		"a newer registration, then another member's email": {
			{joined, "2026-01-01", "registered_again m-1, is nobody"},
			{account, "two@uw.example", "registered_again m-1, is m-2"},
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := linkEnv(t)
			for i, s := range steps {
				e.change(s.query, s.arg)
				e.wantLink(fmt.Sprint("step ", i+1), s.want)
			}
		})
	}
}

// Only the Undo of the removal brings a link back, and only to the same registration.
func TestALinkOfAMemberWhoLeft(t *testing.T) {
	t.Parallel()
	back := func(e *peopleEnv, joined string, undo, newer bool) {
		e.write(func(q *Queries) error {
			if err := q.Exec(e.ctx, `INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES('m-1','First','Sample','one@uw.example',?,0,'{}')`, joined); err != nil || !undo {
				return err
			}
			return q.ResumeOfficerLinks(e.ctx, "m-1", newer)
		})
	}
	const moved, kept = `UPDATE users SET school_email='%s' WHERE id='u-1'`, "desk@uw.example"
	to := func(emails ...string) (out []string) {
		for _, m := range emails {
			out = append(out, fmt.Sprintf(moved, m))
		}
		return out
	}
	for what, c := range map[string]struct {
		meanwhile   []string
		joined      string
		undo, newer bool
		away, want  string
	}{
		"undone":                                  {nil, "2025-01-01", true, false, "removed m-1, is nobody", "active m-1, is m-1"},
		"back without an Undo":                    {nil, "2025-01-01", false, false, "removed m-1, is nobody", "returned m-1, is nobody"},
		"undone, but registered again":            {nil, "2026-01-01", true, false, "removed m-1, is nobody", "registered_again m-1, is nobody"},
		"undone, keeping a newer registration":    {nil, "2025-01-01", true, true, "removed m-1, is nobody", "registered_again m-1, is nobody"},
		"undone, but the email is another's":      {to("two@uw.example"), "2025-01-01", true, false, "emails m-1, is m-2", "emails m-1, is conflict"},
		"undone, but the email is a new one":      {to("new@uw.example"), "2025-01-01", true, false, "emails m-1, is nobody", "emails m-1, is nobody"},
		"undone, the email changed and back":      {to("new@uw.example", kept), "2025-01-01", true, false, "emails m-1, is nobody", "emails m-1, is nobody"},
		"undone, the email was another's":         {to("two@uw.example", kept), "2025-01-01", true, false, "emails m-1, is nobody", "emails m-1, is nobody"},
		"undone, the email was saved unchanged":   {to(kept), "2025-01-01", true, false, "removed m-1, is nobody", "active m-1, is m-1"},
		"undone, another had the email meanwhile": {[]string{`UPDATE members_mirror SET uw_email='desk@uw.example' WHERE person_id='m-2'`, `UPDATE members_mirror SET uw_email='two@uw.example' WHERE person_id='m-2'`}, "2025-01-01", true, false, "emails m-1, is nobody", "emails m-1, is nobody"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := linkEnv(t)
			e.write(func(q *Queries) error { return q.DeleteMember(e.ctx, "m-1") })
			e.wantLink("removed", "removed m-1, is nobody")
			for _, m := range c.meanwhile {
				e.change(m)
			}
			e.wantLink("meanwhile", c.away)
			back(e, c.joined, c.undo, c.newer)
			e.wantLink("back", c.want)
		})
	}
	t.Run("paused for the emails before", func(t *testing.T) {
		t.Parallel()
		e := linkEnv(t)
		e.change(`UPDATE users SET school_email='two@uw.example' WHERE id='u-1'`)
		e.change(`UPDATE users SET school_email='desk@uw.example' WHERE id='u-1'`)
		e.write(func(q *Queries) error { return q.DeleteMember(e.ctx, "m-1") })
		back(e, "2025-01-01", true, false)
		e.wantLink("undone", "emails m-1, is nobody")
	})
}

func TestAStaleRevisionDoesNotUnlink(t *testing.T) {
	t.Parallel()
	e := linkEnv(t)
	first, err := e.db.Read().OfficerLink(e.ctx, "u-1")
	if err != nil {
		t.Fatal(err)
	}
	unlink := func(revision string) error {
		return e.db.Write(e.ctx, func(q *Queries) error { return q.DeleteOfficerLink(e.ctx, "u-1", revision) })
	}
	if err := unlink(first.Revision); err != nil {
		t.Fatal(err)
	}
	e.wantLink("unlinked", "no link, is nobody")
	e.link("m-1") // the same link again is another link
	if err := unlink(first.Revision); err != ErrOutdated {
		t.Errorf("unlinking with an old revision: %v", err)
	}
	e.change(`UPDATE users SET school_email='two@uw.example' WHERE id='u-1'`)
	e.link("m-2") // in its place, and no longer paused
	e.wantLink("linked again", "active m-2, is m-2")
	e.write(func(q *Queries) error { return q.ForgetMemberMarks(e.ctx, "m-2") })
	e.wantLink("the member is deleted", "no link, is m-2")
}

// A link to a registration that a newer one replaced has no say, also when it was paused for the
// emails before.
func TestAReplacedRegistrationHasNoSayOverTheEmails(t *testing.T) {
	t.Parallel()
	for what, first := range map[string]string{"the email changed before the removal": "before", "the email changed while the member was away": "after"} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := linkEnv(t)
			change := func() { e.change(`UPDATE users SET school_email='two@uw.example' WHERE id='u-1'`) }
			if first == "before" {
				change()
			}
			e.write(func(q *Queries) error { return q.DeleteMember(e.ctx, "m-1") })
			if first == "after" {
				change()
			}
			e.wantLink("away", "emails m-1, is m-2")
			e.write(func(q *Queries) error {
				if err := q.Exec(e.ctx, `INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES('m-1','Newer','Person','newer@uw.example','2025-01-01',0,'{}')`); err != nil {
					return err
				}
				return q.ResumeOfficerLinks(e.ctx, "m-1", true)
			})
			e.wantLink("a newer registration stayed", "registered_again m-1, is m-2")
		})
	}
}

// The note that links have to be looked at can be missing. Then they are looked at, and no write
// that has nothing to do with them fails.
func TestAMissingCheckRowCountsAsDue(t *testing.T) {
	t.Parallel()
	e := linkEnv(t)
	lose := func() {
		t.Helper()
		if _, err := e.db.W.Exec(`DELETE FROM officer_links_check`); err != nil {
			t.Fatal(err)
		}
	}
	lose()
	e.change(`UPDATE users SET name='Renamed' WHERE id='u-1'`)
	e.wantLink("an unrelated write", "active m-1, is m-1")
	e.want("the row is back", []string{"0"}, `SELECT due FROM officer_links_check`)
	lose()
	e.change(`UPDATE users SET school_email='two@uw.example' WHERE id='u-1'`)
	e.wantLink("a write that matters", "emails m-1, is conflict")
}
