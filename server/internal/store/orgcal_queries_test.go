package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Listing the calendar takes the same few queries for any number of events.
func TestOrgEventQueriesDoNotGrowWithTheCalendar(t *testing.T) {
	x := newTDB(t)
	ctx := context.Background()
	x.must(`UPDATE users SET email='officer@example.org' WHERE id='u1'`)
	rec := &recordingQ{Q: x.db}
	q := On(rec)
	add := func(id, start, end string, change func(*OrgEvent)) {
		t.Helper()
		e := OrgEvent{ID: id, CalendarKey: "internal", Title: id, StartsAt: &start, EndsAt: &end, SourceKind: "manual",
			Invitees:       []OrgInvitee{{Kind: "email", Ref: id + "@example.org"}, {Kind: "user", Ref: "u1"}},
			AttendeeStatus: map[string]string{"officer@example.org": "accepted"}}
		if change != nil {
			change(&e)
		}
		if err := q.SaveOrgEvent(ctx, e, false); err != nil {
			t.Fatal(err)
		}
	}
	read := func(from, to string) (events []OrgEvent, ids []string, queries int) {
		t.Helper()
		rec.statements = nil
		events, err := q.OrgEventsNear(ctx, from, to)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			ids = append(ids, e.ID)
		}
		people, err := q.OrgInviteePeopleOf(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		queries = len(rec.statements)
		for _, e := range events {
			one, err := q.OrgEvent(ctx, e.ID)
			if err != nil || !reflect.DeepEqual(*one, e) {
				t.Errorf("%s: listed %+v, alone %+v (%v)", e.ID, e, one, err)
			}
			alone, err := q.OrgInviteePeople(ctx, e.ID)
			if err != nil || len(alone) != 2 || !reflect.DeepEqual(alone, people[e.ID]) {
				t.Errorf("%s: people %+v, alone %+v (%v)", e.ID, people[e.ID], alone, err)
			}
		}
		return events, ids, queries
	}
	add("a", "2026-11-24T10:00:00-08:00", "2026-11-24T11:00:00-08:00", nil)
	_, _, few := read("2026-11-01", "2026-12-01")
	for i := range 20 {
		add(fmt.Sprintf("b%02d", i), "2026-11-25T10:00:00-08:00", "2026-11-25T11:00:00-08:00", nil)
	}
	events, _, many := read("2026-11-01", "2026-12-01")
	if len(events) != 21 || many != few {
		t.Errorf("%d events took %d queries, one took %d", len(events), many, few)
	}

	rule := "RRULE:FREQ=WEEKLY"
	add("series", "2020-01-01T10:00:00Z", "2020-01-01T11:00:00Z", func(e *OrgEvent) { e.RRule = &rule })
	add("long", "2027-01-01", "2027-06-01", func(e *OrgEvent) { e.AllDay = true })
	add("range", "", "", func(e *OrgEvent) {
		from, to := "2027-02-20", "2027-03-01"
		e.StartsAt, e.EndsAt, e.TentativeFrom, e.TentativeTo = nil, nil, &from, &to
	})
	add("ahead", "2027-03-02T13:00:00+14:00", "2027-03-02T14:00:00+14:00", nil)  // still March 1 in Pacific time
	add("behind", "2027-02-28T23:00:00-11:00", "2027-02-28T23:30:00-11:00", nil) // already March 1
	add("later", "2027-03-20T10:00:00Z", "2027-03-20T11:00:00Z", nil)
	add("deleted", "2027-03-01T10:00:00Z", "2027-03-01T11:00:00Z", func(e *OrgEvent) { now := int64(1); e.DeletedAt = &now })
	if _, ids, _ := read("2027-03-01", "2027-03-02"); !reflect.DeepEqual(ids, []string{"series", "long", "range", "behind", "ahead"}) {
		t.Error("near March 1:", ids)
	}
	if all, err := q.OrgEvents(ctx); err != nil || len(all) != 27 {
		t.Error("all live events:", len(all), err)
	}
	if _, err := q.OrgEvent(ctx, "none"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}

func TestProgramReadsTakeTwoQueries(t *testing.T) {
	x := newTDB(t)
	ctx := context.Background()
	rec := &recordingQ{Q: x.db}
	q := On(rec)
	x.must(`INSERT INTO program_tracks(id,key,name,hue) SELECT 'tr','tr','Track','teal'`)
	for i := range 5 {
		if err := q.SaveProgram(ctx, Program{ID: fmt.Sprint("p", i), TrackID: "tr", Name: "Lab", Weekday: 2, StartTime: "10:00", DurationMin: 60, StartsOn: "2026-11-17", EndsOn: "2026-12-15"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range [][2]string{{"p1", "2026-12-01"}, {"p3", "2026-12-08"}, {"p3", "2026-11-24"}} {
		if err := q.SaveProgramException(ctx, ProgramException{ProgramID: v[0], OnDate: v[1], Kind: "skip"}); err != nil {
			t.Fatal(err)
		}
	}
	rec.statements = nil
	p, err := q.Program(ctx, "p3")
	if err != nil || p.ID != "p3" || len(p.Exceptions) != 2 || p.Exceptions[0].OnDate != "2026-11-24" || len(rec.statements) != 2 {
		t.Error(p, err, len(rec.statements), "queries")
	}
	rec.statements = nil
	all, err := q.Programs(ctx)
	if err != nil || len(all) != 5 || len(rec.statements) != 2 {
		t.Error(len(all), "programs", err, len(rec.statements), "queries")
	}
	for _, v := range all {
		if one, err := q.Program(ctx, v.ID); err != nil || !reflect.DeepEqual(*one, v) {
			t.Errorf("%s: listed %+v, alone %+v (%v)", v.ID, v, one, err)
		}
	}
	if _, err := q.Program(ctx, "none"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}

func TestOfficerCalendarReadsOnlyThatOfficer(t *testing.T) {
	x := newTDB(t)
	ctx := context.Background()
	rec := &recordingQ{Q: x.db}
	q := On(rec)
	if c, err := q.OfficerCalendar(ctx, "u1"); err != nil || c.UserID != "u1" || len(rec.statements) != 1 {
		t.Fatal(c, err, len(rec.statements), "queries")
	}
	if plan := explain(t, x.db, rec.statements[0], rec.arguments[0]...); strings.Contains(plan, "SCAN u") {
		t.Error("reads every officer:", plan)
	}
	if _, err := q.OfficerCalendar(ctx, "none"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}
