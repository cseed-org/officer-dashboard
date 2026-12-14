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
