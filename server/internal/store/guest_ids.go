package store

import "strings"

// load indexes an event's stored rows. An earlier release kept the spaces around a Luma guest
// id: it matches trimmed and the next save stores it so, unless another row has that id, as
// two rows can't.
func (x *guestIndex) load(stored []*guestRow) {
	for _, g := range stored {
		x.put(g)
	}
	for _, g := range stored {
		for _, r := range g.all() {
			if id := strings.TrimSpace(deref(r.GuestID)); id != "" && x.guest[id] == nil {
				delete(x.guest, *r.GuestID)
				r.GuestID, x.guest[id] = &id, g
			}
		}
	}
}
