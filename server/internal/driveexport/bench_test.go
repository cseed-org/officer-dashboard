package driveexport_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"officerdashboard/internal/driveexport"
	"officerdashboard/internal/files"
	"officerdashboard/internal/files/drivefake"
	"officerdashboard/internal/store"
)

// BenchmarkExportUnchanged is an hourly pass that finds nothing to upload. The events
// are the club's own ESTIMATE (hundreds) and ten times the low end; one design request and two
// purchases each are assumptions.
func BenchmarkExportUnchanged(b *testing.B) {
	ctx := context.Background()
	for _, size := range []struct {
		name   string
		events int
	}{{"low", 200}, {"high", 500}, {"growth", 2000}} {
		b.Run(size.name, func(b *testing.B) {
			db, err := store.Open(filepath.Join(b.TempDir(), "export.db"))
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			fake := drivefake.New()
			if err := db.Write(ctx, func(q *store.Queries) error { return exportClub(ctx, q, size.events) }); err != nil {
				b.Fatal(err)
			}
			d := files.NewDriveWithTokens(tokens{}, fake.RootID, fake).WithClock(nil, func(context.Context, time.Duration) error { return nil })
			s := &driveexport.Service{DB: db, Drive: fixedDrive(d)}
			if err := s.Run(ctx); err != nil {
				b.Fatal(err)
			}
			sent := fake.Count("POST", "/upload/")
			b.ReportAllocs()
			for b.Loop() {
				if err := s.Run(ctx); err != nil {
					b.Fatal(err)
				}
			}
			if fake.Count("POST", "/upload/") != sent {
				b.Fatal("an unchanged pass uploaded")
			}
		})
	}
}

func exportClub(ctx context.Context, q *store.Queries, events int) error {
	for _, sql := range []string{
		`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES('host','synthetic','Host Name','officer',0,1)`,
		`INSERT INTO accounts(id,code,name,type,normal_balance) VALUES('expense','5000','Event costs','expense','debit')`,
		`INSERT INTO funds(id,code,name,kind,restriction) VALUES('fund','gen','General','general','without_donor')`,
	} {
		if err := q.Exec(ctx, sql); err != nil {
			return err
		}
	}
	for i := range events {
		id := fmt.Sprintf("ev%04d", i)
		about := fmt.Sprintf("Event %d: %0300d", i, i)
		if err := q.InsertEvent(ctx, store.Event{ID: id, Name: fmt.Sprint("Event ", i), StartsAt: "2026-12-01T20:00:00Z", Status: "published", HostUserID: ptr("host"), Description: &about}); err != nil {
			return err
		}
		if err := q.InsertDesignRequest(ctx, store.DesignRequest{ID: "design-" + id, Title: "Poster", Type: "poster", Urgency: "normal", Stage: "new", RequesterID: "host", EventID: &id, Brief: "A poster", Formats: "[]", Refs: "[]"}); err != nil {
			return err
		}
		for n := range 2 {
			if err := q.Exec(ctx, `INSERT INTO purchase_requests(id,number,requester_id,type,title,vendor,unit_cost_cents,total_cents,expense_account_id,fund_id,event_id,justification,status) VALUES(?1,?1,'host','club_purchase','Snacks','Shop',1200,1200,'expense','fund',?2,'For the event','submitted')`, fmt.Sprintf("r%d-%d", i, n), id); err != nil {
				return err
			}
		}
	}
	return nil
}
