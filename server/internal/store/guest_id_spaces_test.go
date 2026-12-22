package store

import "testing"

// An earlier release stored a Luma guest id with the spaces it was sent with, also when it erased the guest.
func TestErasedGuestIDIgnoresSpaces(t *testing.T) {
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "")
	e.attach("ev-1", guest("ada@uw.example", "Ada Lovell", " g-1 ", 0))
	e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example"}, Names: []string{"Ada Lovell"}})
	e.exec(`INSERT INTO erased_guests(luma_guest_id) VALUES(' g-2 ')`)
	for _, id := range []string{" g-1 ", "g-1", "g-2"} {
		if res := e.attach("ev-2", guest("ada@home.example", "Ada Lovell", id, 0)); res.Erased != 1 {
			t.Errorf("%q came back: %+v", id, res)
		}
	}
}

// The same guest, whose row has the id as an earlier release stored it.
func TestStoredGuestIDWithSpacesStillMatches(t *testing.T) {
	const rows = `SELECT email, luma_guest_id, approval_status FROM event_guests ORDER BY email`
	stored := func(t *testing.T) *peopleEnv {
		e := newPeopleEnv(t)
		e.attach("ev-1", guest("bo@mail.example", "Bo", "g-1", 0))
		e.exec(`UPDATE event_guests SET luma_guest_id = ' g-1 '`)
		return e
	}
	t.Run("new email", func(t *testing.T) {
		e := stored(t)
		e.attach("ev-1", guest("bo@home.example", "Bo", "g-1", 0))
		e.want("one row", []string{"bo@home.example|g-1|approved"}, rows)
	})
	t.Run("declined", func(t *testing.T) {
		e := stored(t)
		g, declined := guest("bo@mail.example", "Bo", "g-1", 0), "declined"
		g.ApprovalStatus = &declined
		e.attach("ev-1", g)
		e.want("the answer", []string{"bo@mail.example|g-1|declined"}, rows)
	})
	t.Run("another row has the trimmed id", func(t *testing.T) {
		e := stored(t)
		e.exec(`INSERT INTO event_guests(id, event_id, email, luma_guest_id, approval_status, match, created_at) VALUES('twin', 'ev-1', 'bo@home.example', 'g-1', 'approved', 'none', 2000)`)
		e.attach("ev-1", guest("bo@mail.example", "Bo", "g-1", 0))
		e.want("joined", []string{"bo@mail.example|g-1|approved"}, rows)
	})
}
