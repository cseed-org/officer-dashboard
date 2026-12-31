package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestContactSpeakingHistoryMigration(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0011")
	must(`INSERT INTO users(id,discord_id,name,role) VALUES('host','123','Host','leadership')`)
	must(`INSERT INTO events(id,name,starts_at,host_user_id) VALUES('past','Past',strftime('%Y-%m-%dT%H:%M:%SZ','now','-1 day'),'host'),('future','Future',strftime('%Y-%m-%dT%H:%M:%SZ','now','+1 day'),'host')`)
	for _, id := range []string{"past", "future", "none", "both"} {
		must(`INSERT INTO contacts(id,name,type,created_at,updated_at) VALUES(?,?,'speaker',0,0)`, id, id)
	}
	must(`INSERT INTO contact_events VALUES('past','past'),('future','future'),('both','past'),('both','future')`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"past", "future", "none", "both"} {
		var spoken bool
		if err := db.QueryRow(`SELECT has_spoken_for_us FROM contacts WHERE id=?`, id).Scan(&spoken); err != nil {
			t.Fatal(err)
		}
		if spoken != (id == "past" || id == "both") {
			t.Fatalf("%s spoken=%v", id, spoken)
		}
	}
	must(`UPDATE contacts SET has_spoken_for_us=0 WHERE id='past'`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var spoken bool
	if err := db.QueryRow(`SELECT has_spoken_for_us FROM contacts WHERE id='past'`).Scan(&spoken); err != nil || spoken {
		t.Fatalf("migration overwrote manual edit: %v %v", spoken, err)
	}
	if _, err := db.Exec(`UPDATE contacts SET has_spoken_for_us=2`); err == nil {
		t.Fatal("boolean constraint missing")
	}
}

// Every old combination of type and club support becomes links, and what refers to a contact stays.
func TestContactTypesMigration(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0078")
	must(`INSERT INTO users(id,discord_id,name) VALUES('host','123','Host')`)
	must(`INSERT INTO events(id,name,starts_at,host_user_id) VALUES('ev','Event','2026-10-01T18:00:00Z','host')`)
	want := map[string]string{}
	for _, kind := range []string{"speaker", "mentor", "both"} {
		for support, suffix := range []string{"", ",club_support"} {
			id := kind + suffix
			must(`INSERT INTO contacts(id,name,org,type,topics,notes,created_at,updated_at,has_spoken_for_us,club_support) VALUES(?,?,'Org',?,'["AI"]','Note',5,6,1,?)`, id, id, kind, support)
			must(`INSERT INTO contact_events VALUES(?,'ev')`, id)
			must(`INSERT INTO contact_outreach(id,contact_id,officer_id,date,channel,outcome,created_at) VALUES(?,?,'host','2026-10-01','email','interested',1)`, id, id)
			must(`INSERT INTO buildspace_launchpad_mentor_settings(contact_id,available,max_projects,updated_at) VALUES(?,1,2,1)`, id)
			must(`INSERT INTO buildspace_launchpad_accounts(id,kind,email,status,contact_id,created_at,updated_at) VALUES(?,'mentor',?,'invited',?,1,1)`, id, id+"@x.org", id)
			want[id] = strings.Replace(kind, "both", "speaker,mentor", 1) + suffix
		}
	}
	ctx := context.Background()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	q := &Queries{q: db}
	contacts, err := q.Contacts(ctx)
	if err != nil || len(contacts) != len(want) {
		t.Fatalf("%d contacts, %v", len(contacts), err)
	}
	for _, c := range contacts {
		if got := strings.Join(c.Types, ","); got != want[c.ID] {
			t.Errorf("%s: types %q, want %q", c.ID, got, want[c.ID])
		}
		if c.Name != c.ID || c.Org != "Org" || c.Notes != "Note" || c.CreatedAt != 5 || c.UpdatedAt != 6 || !c.HasSpokenForUs || len(c.Topics) != 1 || len(c.Events) != 1 || len(c.Outreach) != 1 {
			t.Errorf("%s lost something: %+v", c.ID, c)
		}
	}
	for _, table := range []string{"buildspace_launchpad_mentor_settings", "buildspace_launchpad_accounts"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table + ` JOIN contacts ON contacts.id=contact_id`).Scan(&n); err != nil || n != len(want) {
			t.Errorf("%s: %d rows %v", table, n, err)
		}
	}
	types, err := q.ContactTypes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, v := range types {
		got = append(got, fmt.Sprintf("%s/%s/%s/%v/%d", v.ID, v.Name, v.Hue, v.Builtin, v.Contacts))
	}
	if s := strings.Join(got, " "); s != "speaker/Speaker/blue/true/4 mentor/Mentor/teal/true/4 club_support/Club Support/amber/true/3" {
		t.Errorf("types: %s", s)
	}
	for _, column := range []string{"type", "club_support"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('contacts') WHERE name=?`, column).Scan(&n); err != nil || n != 0 {
			t.Errorf("contacts.%s is still there (%v)", column, err)
		}
	}
	// A later start changes nothing.
	must(`UPDATE contact_types SET name='Coach' WHERE id='mentor'`)
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM contact_types WHERE id='mentor'`).Scan(&name); err != nil || name != "Coach" {
		t.Errorf("mentor is named %q (%v)", name, err)
	}
}
