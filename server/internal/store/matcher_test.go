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

// matcherCase makes up members, confirmed addresses and guests.
type matcherCase struct {
	*peopleEnv
	rnd           *rand.Rand
	emails, names []string
}

func (c *matcherCase) pick(from []string) *string { return &from[c.rnd.IntN(len(from))] }

func (c *matcherCase) member(i int) cloudflare.Person {
	p := cloudflare.Person{ID: fmt.Sprint("m-", i), FirstName: *c.pick(c.names), LastName: *c.pick(c.names), JoinDate: "2026-01-01"}
	for _, to := range []**string{&p.UWEmail, &p.CSEmail, &p.PersonalEmail} {
		if c.rnd.IntN(2) == 0 {
			*to = c.pick(c.emails)
		}
	}
	if c.rnd.IntN(2) == 0 {
		p.PreferredName = c.pick(c.names)
	}
	return p
}

func (c *matcherCase) change(ctx context.Context, q *Queries) error {
	for i := range 25 {
		if err := q.SaveMember(ctx, c.member(i)); err != nil {
			return err
		}
	}
	nul := "a\x00É@x.example"
	if err := q.SaveMember(ctx, cloudflare.Person{ID: "m-nul", FirstName: "Nul", LastName: "Byte", UWEmail: &nul, JoinDate: "2026-01-01"}); err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM member_emails`); err != nil {
		return err
	}
	if err := q.Exec(ctx, `INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(lower(?),'m-nul',1)`, "b\x00É@x.example"); err != nil {
		return err
	}
	for range 10 {
		if err := q.Exec(ctx, `INSERT INTO member_emails(email,person_id,confirmed_at) VALUES(lower(trim(?,char(9,32))),?,1) ON CONFLICT DO NOTHING`, *c.pick(c.emails), fmt.Sprint("m-", c.rnd.IntN(30))); err != nil {
			return err
		}
	}
	return nil
}

func (c *matcherCase) checkEmails(ctx context.Context, q *Queries) {
	c.t.Helper()
	all, err := q.MemberMatches(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	var asked []string
	if c.rnd.IntN(3) == 0 { // the whole list is read for these, so not in every round
		asked = append(asked, []string{"a\x00é@x.example", "b\x00é@x.example"}[c.rnd.IntN(2)])
		if all[asked[0]].PersonID != "m-nul" {
			c.t.Fatalf("the whole list has %v for %q", all[asked[0]], asked[0])
		}
	}
	for range c.rnd.IntN(12) {
		asked = append(asked, strings.ToLower(strings.TrimSpace(*c.pick(c.emails))))
	}
	some, err := q.MemberMatchesOf(ctx, asked)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, email := range asked {
		got, ok := some[Fold(email)]
		if want, has := all[Fold(email)]; got != want || ok != has {
			c.t.Fatalf("%q is %v (%v), want %v (%v)", email, got, ok, want, has)
		}
	}
}

// checkNames compares the full names, which leave out the first name a member goes by.
func (c *matcherCase) checkNames(ctx context.Context, q *Queries) {
	c.t.Helper()
	full, err := q.fullNames(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	own := map[string][]string{}
	for _, r := range c.rows(`SELECT person_id, first_name, last_name FROM members_mirror`) {
		f := strings.SplitN(r, "|", 3)
		if key := MatchKey(f[1] + " " + f[2]); MatchKey(f[1]) != "" && MatchKey(f[2]) != "" {
			own[key] = append(own[key], f[0])
		}
	}
	if len(full) != len(own) {
		c.t.Fatalf("%d names, want %d", len(full), len(own))
	}
	for key, ids := range own {
		if got := full[key]; got.n != len(ids) || got.n == 1 && got.id != ids[0] {
			c.t.Fatalf("%q is %+v, want %v", key, got, ids)
		}
	}
}

func (c *matcherCase) checkSomebodyElse(ctx context.Context, q *Queries) {
	c.t.Helper()
	called, err := q.memberNames(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	for range 40 {
		name, person := *c.pick(c.names)+" "+*c.pick(c.names), fmt.Sprint("m-", c.rnd.IntN(27))
		got, err := q.somebodyElse(ctx, &name, person)
		if want := MatchKey(name) != "" && !slices.Contains(called[MatchKey(name)], person); err != nil || got != want {
			c.t.Fatalf("%q for %s: %v, %v; want %v", name, person, got, err, want)
		}
	}
}

// The matcher reads less than the whole member list, and must say the same as the whole list does:
// for addresses that several members have, in any of the three columns, confirmed ones, ones that
// SQLite and Go fold differently, and ones with a NUL before such a letter.
func TestMatcherSaysWhatTheWholeListSays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := &matcherCase{peopleEnv: newPeopleEnv(t), rnd: rand.New(rand.NewPCG(2, 2)),
		emails: []string{"", " ", "É@x.example", "é@x.example", "K@x.example", "k@x.example", "\u212a@x.example", "İ@x.example"},
		names:  []string{"Ada", "ada", "Zoë", "", "-", "O'Neil", "Mary Ann", "Mary"}}
	for i := range 25 {
		c.emails = append(c.emails, fmt.Sprintf("p%d@x.example", i), fmt.Sprintf(" P%d@X.example\t", i))
	}
	for range 30 {
		c.write(func(q *Queries) error { return c.change(ctx, q) })
		c.checkEmails(ctx, c.db.Read())
		c.checkNames(ctx, c.db.Read())
		c.checkSomebodyElse(ctx, c.db.Read())
	}
}
