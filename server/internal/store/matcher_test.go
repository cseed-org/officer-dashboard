package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode"

	"officerdashboard/internal/cloudflare"
)

// slowMatchKey is the rule of MatchKey for any text, without the short way for ASCII.
func slowMatchKey(s string) string {
	var b strings.Builder
	space := false
	for _, r := range Fold(s) {
		switch {
		case r == '\'' || r == '’' || r == '‘' || r == '`' || unicode.Is(unicode.Mn, r):
			continue
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		if p, ok := plainLetters[r]; ok {
			b.WriteString(p)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestMatchKeyHasOneRuleForAllText(t *testing.T) {
	t.Parallel()
	check := func(s string) {
		t.Helper()
		if got, want := MatchKey(s), slowMatchKey(s); got != want || hasName(s) != (want != "") {
			t.Fatalf("%q: %q, name %v; want %q", s, got, hasName(s), want)
		}
	}
	for r := range rune(unicode.MaxRune + 1) {
		check(string(r))
		if r < 0x250 {
			check("A" + string(r) + "b")
		}
	}
	rnd, letters := rand.New(rand.NewPCG(1, 1)), []rune(" aZ09'`’-_.\t\n@éßİK\u0301")
	for range 20000 {
		s := make([]rune, rnd.IntN(12))
		for i := range s {
			s[i] = letters[rnd.IntN(len(letters))]
		}
		check(string(s))
	}
	check("bad \xff bytes")
}

// The matcher reads less than the whole member list, and must say the same as the whole list does:
// for addresses that several members have, in any of the three columns, confirmed ones, and ones that
// SQLite and Go fold differently.
func TestMatcherSaysWhatTheWholeListSays(t *testing.T) {
	t.Parallel()
	e, ctx := newPeopleEnv(t), context.Background()
	rnd := rand.New(rand.NewPCG(2, 2))
	emails := []string{"", " ", "É@x.example", "é@x.example", "K@x.example", "k@x.example", "\u212a@x.example", "İ@x.example"}
	for i := range 25 {
		emails = append(emails, fmt.Sprintf("p%d@x.example", i), fmt.Sprintf(" P%d@X.example\t", i))
	}
	names := []string{"Ada", "ada", "Zoë", "", "-", "O'Neil", "Mary Ann", "Mary"}
	pick := func(from []string) *string { return &from[rnd.IntN(len(from))] }
	for round := range 30 {
		e.write(func(q *Queries) error {
			for i := range 25 {
				p := cloudflare.Person{ID: fmt.Sprint("m-", i), FirstName: *pick(names), LastName: *pick(names), JoinDate: "2026-01-01"}
				for _, to := range []**string{&p.UWEmail, &p.CSEmail, &p.PersonalEmail} {
					if rnd.IntN(2) == 0 {
						*to = pick(emails)
					}
				}
				if rnd.IntN(2) == 0 {
					p.PreferredName = pick(names)
				}
				if err := q.SaveMember(ctx, p); err != nil {
					return err
				}
			}
			if err := q.Exec(ctx, `DELETE FROM member_emails`); err != nil {
				return err
			}
			for range 10 {
				if err := q.Exec(ctx, `INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(lower(trim(?,char(9,32))),?,1) ON CONFLICT DO NOTHING`, *pick(emails), fmt.Sprint("m-", rnd.IntN(30))); err != nil {
					return err
				}
			}
			return nil
		})
		q := e.db.Read()
		all, err := q.MemberMatches(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var asked []string
		for range rnd.IntN(12) {
			asked = append(asked, strings.ToLower(strings.TrimSpace(*pick(emails))))
		}
		some, err := q.MemberMatchesOf(ctx, asked)
		if err != nil {
			t.Fatal(err)
		}
		for _, email := range asked {
			got, ok := some[Fold(email)]
			if want, has := all[Fold(email)]; got != want || ok != has {
				t.Fatalf("round %d: %q is %v (%v), want %v (%v)", round, email, got, ok, want, has)
			}
		}
		full, err := q.fullNames(ctx)
		if err != nil {
			t.Fatal(err)
		}
		called, err := q.memberNames(ctx)
		if err != nil {
			t.Fatal(err)
		}
		own := map[string][]string{} // without the first name they go by
		for _, r := range e.rows(`SELECT person_id, first_name, last_name FROM members_mirror`) {
			f := strings.SplitN(r, "|", 3)
			if key := MatchKey(f[1] + " " + f[2]); MatchKey(f[1]) != "" && MatchKey(f[2]) != "" {
				own[key] = append(own[key], f[0])
			}
		}
		if len(full) != len(own) {
			t.Fatalf("round %d: %d names, want %d", round, len(full), len(own))
		}
		for key, ids := range own {
			if got := full[key]; got.n != len(ids) || got.n == 1 && got.id != ids[0] {
				t.Fatalf("round %d: %q is %+v, want %v", round, key, got, ids)
			}
		}
		for range 40 {
			name, person := *pick(names)+" "+*pick(names), fmt.Sprint("m-", rnd.IntN(27))
			got, err := q.somebodyElse(ctx, &name, person)
			if want := MatchKey(name) != "" && !slices.Contains(called[MatchKey(name)], person); err != nil || got != want {
				t.Fatalf("round %d: %q for %s: %v, %v; want %v", round, name, person, got, err, want)
			}
		}
	}
}
