package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
)

// BenchmarkOfficerCopiesUnchanged is the part of the calendar pass, run every minute, that looks for
// copies to update when there are none. There is a meeting for each event of the club's own
// ESTIMATE (hundreds) and ten times the low end; a quarter of them still to come, and 10 officers with
// a CSEED calendar invited to each, are assumptions.
func BenchmarkOfficerCopiesUnchanged(b *testing.B) {
	ctx := context.Background()
	for _, size := range []struct {
		name     string
		meetings int
	}{{"low", 200}, {"high", 500}, {"growth", 2000}} {
		b.Run(size.name, func(b *testing.B) {
			e, _ := orgGoogleEnv(b, personalOn)
			for i := range 10 {
				id := fmt.Sprint("bench-", i)
				e.exec(`INSERT INTO users(id,discord_id,name,role,is_owner,active,email,calendar_mode) VALUES(?1,?1,?1,'officer',0,1,?1||'@example.org','calendar')`, id)
				e.exec(`INSERT INTO officer_calendars(user_id,google_calendar_id,name,state) VALUES(?1,?1||'@group.calendar.google.com',?1,'ready')`, id)
			}
			if err := e.db.Write(ctx, func(q *store.Queries) error {
				for i := range size.meetings {
					at := e.clock.AddDate(0, 0, i%4*30-85)
					id := fmt.Sprintf("bench-%04d", i)
					if err := q.Exec(ctx, `INSERT INTO org_cal_events(id,calendar_key,title,description,starts_at,ends_at,send_invites,created_at,updated_at) VALUES(?,'internal',?,'Agenda',?,?,1,1,1)`, id, "Meeting "+id, at.Format(time.RFC3339), at.Add(time.Hour).Format(time.RFC3339)); err != nil {
						return err
					}
					for n := range 10 {
						if err := q.Exec(ctx, `INSERT INTO org_cal_invitees(event_id,kind,ref) VALUES(?,'user',?)`, id, fmt.Sprint("bench-", n)); err != nil {
							return err
						}
					}
				}
				return nil
			}); err != nil {
				b.Fatal(err)
			}
			was := copyWritesPerPass
			copyWritesPerPass = 1 << 20
			defer func() { copyWritesPerPass = was }()
			client := orgcal.Client{OAuth: e.srv.googleAt(e.srv.cfg.AppURL, orgGoogleCallback)}
			sync := func() {
				if err := e.srv.syncOfficerCopies(ctx, client, "access"); err != nil {
					b.Fatal(err)
				}
			}
			sync()
			if n := e.scalar(`SELECT count(*) FROM org_cal_copies`); n != int64(size.meetings/4*10) {
				b.Fatal("copies: ", n)
			}
			b.ReportAllocs()
			for b.Loop() {
				sync()
			}
		})
	}
}
