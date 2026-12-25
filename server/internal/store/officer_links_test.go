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
	back := func(e *peopleEnv, joined string, undo bool) {
		e.write(func(q *Queries) error {
			if err := q.Exec(e.ctx, `INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES('m-1','First','Sample','one@uw.example',?,0,'{}')`, joined); err != nil || !undo {
				return err
			}
			return q.ResumeOfficerLinks(e.ctx, "m-1")
		})
	}
	for what, c := range map[string]struct {
		meanwhile, joined string
		undo              bool
		want              string
	}{
		"undone":                             {"", "2025-01-01", true, "active m-1, is m-1"},
		"back without an Undo":               {"", "2025-01-01", false, "returned m-1, is nobody"},
		"undone, but registered again":       {"", "2026-01-01", true, "registered_again m-1, is nobody"},
		"undone, but the email is another's": {`UPDATE users SET school_email='two@uw.example' WHERE id='u-1'`, "2025-01-01", true, "emails m-1, is conflict"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := linkEnv(t)
			e.write(func(q *Queries) error { return q.DeleteMember(e.ctx, "m-1") })
			e.wantLink("removed", "removed m-1, is nobody")
			if c.meanwhile != "" {
				e.change(c.meanwhile)
				e.wantLink("meanwhile", "removed m-1, is m-2")
			}
			back(e, c.joined, c.undo)
			e.wantLink("back", c.want)
		})
	}
	t.Run("paused for the emails before", func(t *testing.T) {
		t.Parallel()
		e := linkEnv(t)
		e.change(`UPDATE users SET school_email='two@uw.example' WHERE id='u-1'`)
		e.change(`UPDATE users SET school_email='desk@uw.example' WHERE id='u-1'`)
		e.write(func(q *Queries) error { return q.DeleteMember(e.ctx, "m-1") })
		back(e, "2025-01-01", true)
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
