package api

import "testing"

// A calendar email that is another active officer's address is refused: their invitations
// would share one guest, and one of the two would lose their answer.
func TestCalendarEmailOfAnotherOfficerIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	who := e.as("user-priya")
	put := func(v any) reply {
		return e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": v}, who)
	}
	account := userEmail(t, e, "user-director")
	e.exec(`UPDATE users SET calendar_email='d.cal@example.org' WHERE id='user-director'`)
	expectStatus(t, "another account email", put(account), 409)
	expectStatus(t, "another calendar email", put("D.Cal@Example.org"), 409)
	expectStatus(t, "the address of a CSEED calendar officer", put("user-director@officer-calendar.invalid"), 400)
	if r := e.mustOK(e.get("/api/me/calendar", who)); r.at("calendarEmail") != nil || e.auditCount("calendar.email_changed", "user-priya") != 0 {
		t.Fatal("a refused address was stored:", string(r.Raw))
	}
	e.mustOK(put("p.cal@example.org"))
	// An address already shared before this rule keeps working until it is changed, and can
	// always be cleared.
	e.exec(`UPDATE users SET calendar_email='d.cal@example.org' WHERE id='user-priya'`)
	e.mustOK(put("d.cal@example.org"))
	e.mustOK(put(nil))
	// Someone who left doesn't hold an address.
	e.exec(`UPDATE users SET active=0 WHERE id='user-director'`)
	e.mustOK(put("d.cal@example.org"))
}
