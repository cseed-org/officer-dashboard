package driveexport_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"officerdashboard/internal/driveexport"
	"officerdashboard/internal/store"
)

// Each event has its own design requests, the last changed first, and its own expenses by status.
func TestExportKeepsEventsApart(t *testing.T) {
	db, d, fake := fixture(t)
	ctx := context.Background()
	if err := db.Write(ctx, func(q *store.Queries) error {
		for _, e := range []store.Event{{ID: "ev2", Name: "Demo", StartsAt: "2026-12-02T20:00:00Z", Status: "published"}, {ID: "ev3", Name: "Nothing", StartsAt: "2026-12-03T20:00:00Z", Status: "published"}} {
			if err := q.InsertEvent(ctx, e); err != nil {
				return err
			}
		}
		for _, sql := range []string{
			`INSERT INTO users(id,discord_id,name,role,is_owner,active) VALUES('host','synthetic','Host Name','officer',0,1)`,
			`INSERT INTO accounts(id,code,name,type,normal_balance) VALUES('expense','5000','Event costs','expense','debit')`,
			`INSERT INTO funds(id,code,name,kind,restriction) VALUES('fund','gen','General','general','without_donor')`,
		} {
			if err := q.Exec(ctx, sql); err != nil {
				return err
			}
		}
		for i, x := range []struct {
			event   *string
			changed int64
		}{{ptr("ev1"), 5}, {ptr("ev2"), 9}, {ptr("ev1"), 7}, {nil, 8}, {ptr("ev1"), 5}} {
			id := string(rune('a' + i))
			if err := q.InsertDesignRequest(ctx, store.DesignRequest{ID: id, Title: "Poster " + id, Type: "poster", Urgency: "normal", Stage: "new", RequesterID: "host", EventID: x.event, Formats: "[]", Brief: "A poster", Refs: "[]", UpdatedAt: x.changed}); err != nil {
				return err
			}
		}
		for i, x := range []struct {
			event, status any
			cents         int64
			actual        any
		}{{"ev1", "submitted", 100, nil}, {"ev1", "draft", 20, nil}, {"ev2", "submitted", 3000, 2900}, {"ev1", "submitted", 40, 0}, {nil, "submitted", 7, 7}, {"ev1", "closed", 5, 6}, {"ev1", "closed", 7, 8}} {
			if err := q.Exec(ctx, `INSERT INTO purchase_requests(id,number,requester_id,type,title,vendor,unit_cost_cents,total_cents,actual_total_cents,expense_account_id,fund_id,event_id,justification,status) VALUES(?1,?1,'host','club_purchase','Snacks','Shop',?2,?2,?3,'expense','fund',?4,'For the event',?5)`, i, x.cents, x.actual, x.event, x.status); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := (&driveexport.Service{DB: db, Drive: fixedDrive(d)}).Run(ctx); err != nil {
		t.Fatal(err)
	}
	for folder, want := range map[string][2]string{
		"2026-12-01 Winter Mixer [ev1]": {`- Poster c (c): poster; new; due ; folder Design/c
- Poster a (a): poster; new; due ; folder Design/a
- Poster e (e): poster; new; due ; folder Design/e

## Expenses
- closed: 2 requests, estimated 12 cents; actual 14 cents (2 of 2 requests)
- draft: 1 requests, estimated 20 cents; actual not recorded
- submitted: 2 requests, estimated 140 cents; actual 0 cents (1 of 2 requests)
`, `"closed":{"count":2,"estimated_total_cents":12,"actual_total_cents":14,"actual_count":2},"draft":{"count":1,"estimated_total_cents":20,"actual_total_cents":null,"actual_count":0},"submitted":{"count":2,"estimated_total_cents":140,"actual_total_cents":0,"actual_count":1}`},
		"2026-12-02 Demo [ev2]": {`- Poster b (b): poster; new; due ; folder Design/b

## Expenses
- submitted: 1 requests, estimated 3000 cents; actual 2900 cents (1 of 1 requests)
`, `"submitted":{"count":1,"estimated_total_cents":3000,"actual_total_cents":2900,"actual_count":1}`},
		"2026-12-03 Nothing [ev3]": {"\n## Expenses\n", `"design_requests":[],"expenses":{`},
	} {
		text := string(fake.Path("Events", folder, "summary.md").Body)
		_, after, _ := strings.Cut(text, "## Design requests\n")
		if got, _, _ := strings.Cut(after, "\nSchema:"); got != want[0] {
			t.Errorf("%s:\n got %s\nwant %s", folder, got, want[0])
		}
		raw := regexp.MustCompile(`\n *|(": )`).ReplaceAllStringFunc(string(fake.Path("Events", folder, "event.json").Body), func(s string) string {
			if s == `": ` {
				return `":`
			}
			return ""
		})
		if !strings.Contains(raw, want[1]) {
			t.Errorf("%s: event.json lacks %s: %s", folder, want[1], raw)
		}
	}
}
