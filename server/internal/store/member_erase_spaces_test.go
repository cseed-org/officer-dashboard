package store

import "testing"

// The ingest API keeps the spaces around a Luma guest id; Delete must know the guest by it later.
func TestErasedGuestIDIgnoresSpaces(t *testing.T) {
	e := newPeopleEnv(t)
	e.member("m-ada", "Ada", "Lovell", "ada@uw.example", "")
	e.attach("ev-1", guest("ada@uw.example", "Ada Lovell", " g-1 ", 0))
	e.erase(MemberTrace{PersonID: "m-ada", Own: []string{"ada@uw.example"}, Names: []string{"Ada Lovell"}})
	for _, id := range []string{" g-1 ", "g-1"} {
		if res := e.attach("ev-2", guest("ada@home.example", "Ada Lovell", id, 0)); res.Erased != 1 {
			t.Errorf("%q came back: %+v", id, res)
		}
	}
}
