package store

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// jobSizes are the club the background jobs are measured on. The members are the club's own ESTIMATE
// (2,000 to 10,000) and ten times the low end; the attendees and guests an event are assumptions.
var jobSizes = []struct {
	name                       string
	members, attendees, guests int
}{{"low", 2000, 3000, 100}, {"high", 10000, 15000, 200}, {"growth", 20000, 30000, 400}}

// jobMembers makes up members and one sign-up form each, the same ones on every run.
func jobMembers(n int) ([]cloudflare.Person, []cloudflare.Submission) {
	rnd := rand.New(rand.NewPCG(1, 2))
	majors, campuses := []string{"Computer Science", "Informatics", "Design", "Business"}, []string{"Seattle", "Bothell", "Tacoma"}
	people, forms := make([]cloudflare.Person, n), make([]cloudflare.Submission, n)
	for i := range people {
		id := fmt.Sprintf("m-%06d", i)
		uw, personal := fmt.Sprintf("net%d@uw.edu", i), fmt.Sprintf("someone%d@mail.example", i)
		major, campus, year := majors[rnd.IntN(4)], campuses[rnd.IntN(3)], fmt.Sprint(2025+rnd.IntN(5))
		about := fmt.Sprintf(`{"why":"%0200d","from":%d}`, i, rnd.IntN(1000))
		people[i] = cloudflare.Person{ID: id, FirstName: fmt.Sprintf("Fïrst%d", i), LastName: fmt.Sprintf("O'Last-%d", rnd.IntN(n)), UWEmail: &uw, PersonalEmail: &personal,
			Major: &major, Campus: &campus, GradYear: &year, Demographics: &about, JoinDate: fmt.Sprintf("202%d-0%d-1%d", rnd.IntN(6), 1+rnd.IntN(9), rnd.IntN(10)), Agreement: 1}
		forms[i] = cloudflare.Submission{ID: "s-" + id, PersonID: id, Payload: fmt.Sprintf(`{"first_name":%q,"why":"%0300d"}`, people[i].FirstName, i), ReceivedAt: "2026-01-02T03:04:05Z"}
	}
	return people, forms
}

func jobClub(b *testing.B, members int) (*DB, []cloudflare.Person, []cloudflare.Submission) {
	b.Helper()
	db, err := OpenReady(b.TempDir() + "/club.db")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(db.Close)
	people, forms := jobMembers(members)
	jobWrite(b, db, func(q *Queries) error { return q.ReplaceMembers(context.Background(), people, forms, 1) })
	return db, people, forms
}

func jobWrite(b *testing.B, db *DB, fn func(q *Queries) error) {
	b.Helper()
	if err := db.Write(context.Background(), fn); err != nil {
		b.Fatal(err)
	}
}

// BenchmarkReplaceMembers is the member part of a Cloudflare sync, commit included: "unchanged" is
// the usual day, "changed" has another major on 1 member in 100, "all" on everyone, and "first"
// fills an empty directory (rolled back).
func BenchmarkReplaceMembers(b *testing.B) {
	ctx := context.Background()
	for _, size := range jobSizes {
		db, people, forms := jobClub(b, size.members)
		for _, c := range []struct {
			name  string
			every int
		}{{"unchanged", 0}, {"changed", 100}, {"all", 1}} {
			b.Run(size.name+"/"+c.name, func(b *testing.B) {
				b.ReportAllocs()
				turn := 0
				for b.Loop() {
					turn++
					major := fmt.Sprint("Major ", turn)
					for i := 0; c.every > 0 && i < len(people); i += c.every {
						people[i].Major = &major
					}
					jobWrite(b, db, func(q *Queries) error { return q.ReplaceMembers(ctx, people, forms, 2) })
				}
			})
		}
		b.Run(size.name+"/first", func(b *testing.B) {
			empty, err := OpenReady(b.TempDir() + "/empty.db")
			if err != nil {
				b.Fatal(err)
			}
			defer empty.Close()
			b.ReportAllocs()
			for b.Loop() {
				if err := empty.Write(ctx, func(q *Queries) error {
					return errors.Join(q.ReplaceMembers(ctx, people, forms, 2), errRollBack)
				}); !errors.Is(err, errRollBack) {
					b.Fatal(err)
				}
			}
		})
	}
}

// jobGuests are an event's guests: 2 in 5 are members, 1 in 50 only has a member's name, and the
// others are attendees.
func jobGuests(people []cloudflare.Person, attendees, n int) []GuestIn {
	rnd := rand.New(rand.NewPCG(3, 4))
	out := make([]GuestIn, n)
	who, others := rnd.Perm(len(people)), rnd.Perm(attendees)
	for i := range out {
		p := people[who[i]]
		g := guest(fmt.Sprintf("a%d@guest.example", others[i]), fmt.Sprintf("Guest Number%d", others[i]), fmt.Sprintf("gst-%06d", i), int64(i%10/3)*1000)
		switch {
		case i%5 < 2:
			name := p.FirstName + " " + p.LastName
			g.Email, g.Name = *p.UWEmail, &name
		case i%50 == 4:
			name := p.FirstName + " " + p.LastName
			g.Name = &name
		}
		at := int64(500 + i)
		g.RegisteredAt = &at
		out[i] = g
	}
	return out
}

// jobAttendees adds the people who came to earlier events.
func jobAttendees(b *testing.B, db *DB, n int) {
	b.Helper()
	ctx := context.Background()
	jobWrite(b, db, func(q *Queries) error {
		for i := range n {
			if i%100 == 0 {
				if err := q.InsertEvent(ctx, Event{ID: fmt.Sprint("old-", i/100), Name: fmt.Sprint("Old ", i/100), StartsAt: "2026-01-01T00:00:00.000Z", Status: "completed", DesignNeed: "unknown"}); err != nil {
					return err
				}
			}
			id, email := fmt.Sprint("a", i), fmt.Sprintf("a%d@guest.example", i)
			if err := q.Exec(ctx, `INSERT INTO attendees(id,email,name,first_seen_at,created_at) VALUES(?,?,?,1,1)`, id, email, fmt.Sprint("Guest Number", i)); err != nil {
				return err
			}
			if err := q.Exec(ctx, `INSERT INTO event_guests(id,event_id,email,attendee_id,approval_status,created_at,source) VALUES(?,?,?,?,'approved',1,'csv')`, "g"+id, fmt.Sprint("old-", i/100), email, id); err != nil {
				return err
			}
		}
		return q.InsertEvent(ctx, Event{ID: "ev", Name: "Demo", StartsAt: "2026-12-01T00:00:00.000Z", Status: "published", DesignNeed: "unknown"})
	})
}

// BenchmarkAttachGuests is one event's guest list: "again" when the event has it already, "first"
// when it has nobody (rolled back). "matcher" is the part that reads the member list.
func BenchmarkAttachGuests(b *testing.B) {
	ctx := context.Background()
	for _, size := range jobSizes {
		db, people, _ := jobClub(b, size.members)
		jobAttendees(b, db, size.attendees)
		guests := jobGuests(people, size.attendees, size.guests)
		attach := func(q *Queries) error {
			_, err := q.AttachGuests(ctx, "ev", guests, GuestSource{Kind: SourceAPI}, 2000)
			return err
		}
		b.Run(size.name+"/matcher", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := db.Read().newMatcher(ctx, nil, 2000); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(size.name+"/first", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := db.Write(ctx, func(q *Queries) error { return errors.Join(attach(q), errRollBack) }); !errors.Is(err, errRollBack) {
					b.Fatal(err)
				}
			}
		})
		jobWrite(b, db, attach)
		b.Run(size.name+"/again", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				jobWrite(b, db, attach)
			}
		})
		b.Run(size.name+"/merge", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				jobWrite(b, db, func(q *Queries) error {
					_, err := q.MergeAttendees(ctx, AuditEntry{CreatedAt: 2000})
					return err
				})
			}
		})
	}
}
