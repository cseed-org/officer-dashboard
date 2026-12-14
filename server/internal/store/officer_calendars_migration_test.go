package store

import (
	"context"
	"testing"
)

func TestOfficerCalendarModeUpgrade(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0053")
	must(`INSERT INTO users(id,discord_id,name,email,role,is_owner,active) VALUES('mode-user','100000000000000090','Officer','officer@example.org','officer',0,1)`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := db.QueryRow(`SELECT calendar_mode FROM users WHERE id='mode-user'`).Scan(&mode); err != nil || mode != "invites" {
		t.Fatal(mode, err)
	}
	if _, err := db.Exec(`UPDATE users SET calendar_mode='unsupported' WHERE id='mode-user'`); err == nil {
		t.Fatal("mode constraint accepted an unsupported value")
	}
	must(`UPDATE users SET calendar_mode='calendar' WHERE id='mode-user'`)
	must(`INSERT INTO officer_calendars(user_id,google_calendar_id,state) VALUES('mode-user','secondary@group.calendar.google.com','ready')`)
	var state string
	if err := db.QueryRow(`SELECT state FROM officer_calendars WHERE user_id='mode-user'`).Scan(&state); err != nil || state != "ready" {
		t.Fatal(state, err)
	}
}
