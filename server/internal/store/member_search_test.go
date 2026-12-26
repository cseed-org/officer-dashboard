package store

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// A search finds what comparing every folded name and address in Go finds, in the same order, and
// counts it all on any page, the ones past the end included.
func TestMemberSearchFindsWhatFoldingFinds(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/search.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	ctx, r := context.Background(), rand.New(rand.NewPCG(5, 5))
	words := []string{"Ann", "RENÉE", "renée", "Kay", "\u212aay", "İpek", "ipek", "O'Neil", "100%", "a_b", "Σίσυφος", "σίσυφοσ", "李", "Lee ", "lee", "", "\u00a0", "ß", "ẞ", "Ann Lee"}
	pick := func() string { return words[r.IntN(len(words))] }
	people := searchPeople(t, db, r, pick)
	slices.SortFunc(people, func(a, b cloudflare.Person) int {
		return cmp.Or(cmp.Compare(b.JoinDate, a.JoinDate), cmp.Compare(a.ID, b.ID))
	})
	found := 0
	for range 600 {
		needle := []rune(cmp.Or(pick(), "e") + []string{"", " " + pick()}[r.IntN(2)])
		from := r.IntN(len(needle))
		f := MemberFilter{Search: string(needle[from : from+1+r.IntN(len(needle)-from)]), Limit: []int{-1, 1, 5, 25}[r.IntN(4)], Offset: []int{0, 0, 3, 500}[r.IntN(4)]}
		for range r.IntN(3) {
			f.FoundOfficerIDs = append(f.FoundOfficerIDs, people[r.IntN(len(people))].ID)
			f.CurrentOfficerIDs = append(f.CurrentOfficerIDs, people[r.IntN(len(people))].ID)
		}
		if r.IntN(3) == 0 {
			f.Campus = "Ann"
		}
		if r.IntN(3) == 0 {
			f.GradYear = "lee"
		}
		f.Officer = []string{"", "yes", "no"}[r.IntN(3)]
		want := []cloudflare.Person{}
		for _, p := range people {
			if searchedByHand(f, p) {
				want = append(want, p)
			}
		}
		total := len(want)
		found += total
		want = want[min(f.Offset, total):]
		if f.Limit >= 0 {
			want = want[:min(f.Limit, len(want))]
		}
		got, n, err := db.Read().Members(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		if n != total || !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v\n got %d of %d: %v\nwant %d of %d: %v", f, len(got), n, got, len(want), total, want)
		}
	}
	if found == 0 {
		t.Error("the data tests nothing")
	}
}

// searchPeople saves members whose names and addresses are made of a few words.
func searchPeople(t *testing.T, db *DB, r *rand.Rand, pick func() string) []cloudflare.Person {
	t.Helper()
	ctx := context.Background()
	people := []cloudflare.Person{}
	if err := db.Write(ctx, func(w *Queries) error {
		for i := range 150 {
			p := cloudflare.Person{ID: fmt.Sprintf("m-%03d", r.IntN(1000)*1000+i), FirstName: pick(), LastName: pick(), JoinDate: fmt.Sprintf("2025-01-%02d", 1+r.IntN(5)), HasBeenOfficer: r.IntN(2)}
			for _, f := range []**string{&p.UWEmail, &p.CSEmail, &p.PersonalEmail, &p.PreferredName, &p.Campus, &p.GradYear} {
				if r.IntN(3) > 0 {
					v := pick()
					*f = &v
				}
			}
			people = append(people, p)
			if err := w.SaveMember(ctx, p); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return people
}

// searchedByHand says whether a filter leaves a member.
func searchedByHand(f MemberFilter, p cloudflare.Person) bool {
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	all := strings.Join([]string{p.FirstName, p.LastName, text(p.UWEmail), text(p.CSEmail), text(p.PersonalEmail), text(p.PreferredName)}, " ")
	officer := p.HasBeenOfficer == 1 || slices.Contains(f.CurrentOfficerIDs, p.ID)
	return (strings.Contains(Fold(all), Fold(f.Search)) || slices.Contains(f.FoundOfficerIDs, p.ID)) &&
		(f.Campus == "" || text(p.Campus) == f.Campus) && (f.GradYear == "" || text(p.GradYear) == f.GradYear) && (f.Officer == "" || officer == (f.Officer == "yes"))
}

// SQLite's lower() may stand in for fold() only where they agree.
func TestFoldedIsFold(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/fold.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for _, s := range []string{"", "ASCII Only 123 [\\]^_`{|}~\t\n", "Renée", "RENÉE", "\u212aay", "İpek", "ΣΊΣΥΦΟΣ", "李 LEE", "ẞ", "\u00a0A"} {
		var got, want string
		if err := db.R.QueryRow(`SELECT `+folded("t")+`, fold(t) FROM (SELECT ?1 AS t)`, s).Scan(&got, &want); err != nil || got != want || got != Fold(s) {
			t.Errorf("%q: got %q, want %q, %v", s, got, want, err)
		}
	}
	var none *string
	if err := db.R.QueryRow(`SELECT ` + folded("t") + ` FROM (SELECT NULL AS t)`).Scan(&none); err == nil && none != nil {
		t.Errorf("NULL gives %q", *none)
	}
}

// A record that isn't a member's stops a search with an error, only on the page that has it.
func TestMemberSearchReportsABadRecord(t *testing.T) {
	t.Parallel()
	db, err := OpenReady(t.TempDir() + "/search.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	ctx := context.Background()
	for id, raw := range map[string]string{"m-1": `{"person_id":"m-1","first_name":"Ann"}`, "m-2": `{"person_id":7}`} {
		if _, err := db.W.Exec(`INSERT INTO members_mirror(person_id,first_name,last_name,join_date,has_been_officer,record_json) VALUES(?,'Ann','Lee','2025-01-01',0,?)`, id, raw); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := db.Read().Members(ctx, MemberFilter{Search: "ann", Limit: 5}); err == nil || !strings.Contains(err.Error(), "person_id") {
		t.Errorf("got %v, want an error about person_id", err)
	}
	if got, n, err := db.Read().Members(ctx, MemberFilter{Search: "ann", Limit: 1}); err != nil || n != 2 || len(got) != 1 {
		t.Errorf("first page %v, %d, %v", got, n, err)
	}
	if got, n, err := db.Read().Members(ctx, MemberFilter{Search: "nobody", Limit: 5}); err != nil || n != 0 || got == nil || len(got) != 0 {
		t.Errorf("nobody %v, %d, %v", got, n, err)
	}
}
