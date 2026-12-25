package store

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/cloudflare"
)

type duplicatesLab struct {
	t  *testing.T
	db *DB
}

func newDuplicatesLab(t *testing.T) *duplicatesLab {
	return &duplicatesLab{t, openMemberAdminDB(t)}
}

func (l *duplicatesLab) write(fn func(q *Queries) error) {
	l.t.Helper()
	if err := l.db.Write(context.Background(), fn); err != nil {
		l.t.Fatal(err)
	}
}

// member saves "First Last" or "First (Called) Last" with a UW, a CS and a personal address. The
// ID's last character is the day they joined.
func (l *duplicatesLab) member(id, name string, emails ...string) {
	l.t.Helper()
	p := cloudflare.Person{ID: id, JoinDate: "2026-01-0" + id[len(id)-1:]}
	if first, rest, ok := strings.Cut(name, " ("); ok {
		called, last, _ := strings.Cut(rest, ") ")
		p.FirstName, p.LastName, p.PreferredName = first, last, &called
	} else {
		p.FirstName, p.LastName, _ = strings.Cut(name, " ")
	}
	for i, at := range []**string{&p.UWEmail, &p.CSEmail, &p.PersonalEmail} {
		if i < len(emails) {
			*at = &emails[i]
		}
	}
	l.write(func(q *Queries) error { return q.SaveMember(context.Background(), p) })
}

func (l *duplicatesLab) list() (pairs []*DuplicatePair, crowded []CrowdedGroup) {
	l.t.Helper()
	pairs, crowded, err := l.db.Read().DuplicateMembers(context.Background())
	if err != nil {
		l.t.Fatal(err)
	}
	return pairs, crowded
}

func (l *duplicatesLab) want(when string, want ...string) {
	l.t.Helper()
	got := []string{}
	pairs, _ := l.list()
	for _, p := range pairs {
		got = append(got, p.Reason+" "+p.A.ID+" "+p.B.ID)
	}
	if !slices.Equal(got, append([]string{}, want...)) {
		l.t.Errorf("%s: %q, want %q", when, got, want)
	}
}

func TestDuplicateEvidence(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		a, b []string // a name and up to three addresses
		want string
	}{
		"one UW address, another case and spaces": {[]string{"Ann Bo", "Ann@uw.edu"}, []string{"Cy Dee", " ann@UW.edu\t"}, DuplicateUWEmail},
		"one NetID, two UW domains":               {[]string{"Ann Bo", "ann@uw.edu"}, []string{"Cy Dee", "ann@u.washington.edu"}, DuplicateUWEmail},
		"the third UW domain":                     {[]string{"Ann Bo", "ann@washington.edu"}, []string{"Cy Dee", "ann@u.washington.edu"}, DuplicateUWEmail},
		"a NetID in another field":                {[]string{"Ann Bo", "ann@uw.edu"}, []string{"Cy Dee", "cy@uw.edu", "", "ann@washington.edu"}, DuplicateUWEmail},
		"another domain in both UW fields":        {[]string{"Ann Bo", "ann@uw.example"}, []string{"Cy Dee", "ANN@uw.example"}, DuplicateUWEmail},
		"another NetID":                           {[]string{"Ann Bo", "ann@uw.edu"}, []string{"Cy Dee", "ann2@uw.edu"}, ""},
		"CS isn't a NetID address":                {[]string{"Ann Bo", "ann@uw.edu"}, []string{"Cy Dee", "", "ann@cs.washington.edu"}, ""},
		"one CS address":                          {[]string{"Ann Bo", "", "ann@cs.example"}, []string{"Cy Dee", "", "ann@cs.example"}, DuplicateEmail},
		"across two fields":                       {[]string{"Ann Bo", "", "ann@cs.example"}, []string{"Cy Dee", "", "", "Ann@cs.example "}, DuplicateEmail},
		"a UW field and a personal one":           {[]string{"Ann Bo", "ann@uw.example"}, []string{"Cy Dee", "", "", "ann@uw.example"}, DuplicateEmail},
		"the strongest reason wins":               {[]string{"Ann Bo", "ann@uw.edu", "x@cs.example"}, []string{"Ann Bo", "ann@uw.edu", "x@cs.example"}, DuplicateUWEmail},
		"blank addresses":                         {[]string{"Ann Bo", "", " ", "\t"}, []string{"Cy Dee", "", " ", "\t"}, ""},
		"what isn't an address":                   {[]string{"Ann Bo", "@", "none", "ann@"}, []string{"Cy Dee", "@", "none", "ann@"}, ""},
		"one name, accents and punctuation":       {[]string{"Zoë O'Neil-Ray"}, []string{"zoe ONeil Ray"}, DuplicateName},
		"a name one of them goes by":              {[]string{"Theodora (Theo) Fake"}, []string{"Theo Fake"}, DuplicatePreferred},
		"a name both go by":                       {[]string{"Theodora (Theo) Fake"}, []string{"Theodore (Theo) Fake"}, DuplicatePreferred},
		"one full name beats a preferred one":     {[]string{"Theo (Ted) Fake"}, []string{"Theo (Ted) Fake"}, DuplicateName},
		"only the last name":                      {[]string{"Ann Bo"}, []string{"Cy Bo"}, ""},
		"names that reduce to nothing":            {[]string{"- ."}, []string{"- ."}, ""},
		"a first name that reduces to nothing":    {[]string{"- Bo"}, []string{"- Bo"}, ""},
		"no last name":                            {[]string{"Ann "}, []string{"Ann "}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newDuplicatesLab(t)
			l.member("m-1", c.a[0], c.a[1:]...)
			l.member("m-2", c.b[0], c.b[1:]...)
			if c.want == "" {
				l.want("the list")
			} else {
				l.want("the list", c.want+" m-1 m-2")
			}
		})
	}
}

func TestDuplicatesOrderAndLifecycle(t *testing.T) {
	t.Parallel()
	l := newDuplicatesLab(t)
	l.member("a-9", "Pat Young", "", "", "pat@mail.example")
	l.member("b-1", "Patrick Young", "", "", "PAT@mail.example")
	l.member("c-3", "Ann Bo", "ann@uw.edu")
	l.member("d-2", "Anna Bo", "ann@washington.edu")
	l.member("e-4", "Mo Reed", "mo@uw.edu")
	l.member("f-5", "Mo Reed", "mo.r@uw.edu")
	l.member("g-6", "Abe Reed", "abe@uw.edu")
	l.member("h-7", "Abe Reed", "abe.r@uw.edu")
	all := []string{"uw_email d-2 c-3", "email b-1 a-9", "name g-6 h-7", "name e-4 f-5"}
	l.want("the strongest first, then by name, and in a pair who joined first", all...)

	// Only a removal that is over and forgotten leaves the record in the list.
	for state, want := range map[string][]string{MemberRemoving: all[:3], MemberRemoved: all[:3], MemberRestored: all[:3], MemberExpired: all} {
		snapshot := `{"person":{},"submissions":[]}`
		if state == MemberExpired {
			snapshot = "{}"
		}
		l.write(func(q *Queries) error {
			return q.SaveMemberStatus(context.Background(), MemberStatus{PersonID: "f-5", State: state, RemovedAt: 1, UndoUntil: 2, Snapshot: snapshot})
		})
		l.want(state, want...)
	}
}

func TestDuplicatesOfCommonNames(t *testing.T) {
	t.Parallel()
	l := newDuplicatesLab(t)
	for i := range duplicateGroupMax {
		l.member(fmt.Sprintf("m-%d", i), "Sam Lee")
	}
	pairs, crowded := l.list()
	if len(pairs) != 45 || len(crowded) != 0 {
		t.Fatalf("ten records: %d pairs, crowded %v", len(pairs), crowded)
	}
	l.member("n-1", "Sam LEE", "sam@uw.edu")
	l.member("n-2", "Samuel (Sam) Lee", "sam@washington.edu")
	pairs, crowded = l.list()
	if len(pairs) != 1 || pairs[0].Reason != DuplicateUWEmail {
		t.Fatalf("a common name hides only the pairs that rest on it: %v", pairs)
	}
	if want := []CrowdedGroup{{DuplicateName, "Sam Lee", 11}, {DuplicatePreferred, "Sam Lee", 12}}; !slices.Equal(crowded, want) {
		t.Fatalf("crowded %v, want %v", crowded, want)
	}
}

func TestDismissedDuplicates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := newDuplicatesLab(t)
	dismiss := func() {
		t.Helper()
		pairs, _ := l.list()
		l.write(func(q *Queries) error {
			_, err := q.DismissDuplicate(ctx, pairs[0], nil, 5)
			return err
		})
	}
	l.member("m-1", "Theodora (Theo) Fake")
	l.member("m-2", "Theo Fake")
	dismiss()
	l.want("answered")
	l.member("m-1", "Theo Fake")
	l.want("a stronger reason", "name m-1 m-2")
	dismiss()
	l.want("answered again")
	l.member("m-1", "Theodora (Theo) Fake")
	l.want("a weaker reason")
	l.member("m-1", "Theo Fake", "", "", "theo@mail.example")
	l.member("m-2", "Theo Fake", "", "", "theo@mail.example")
	l.want("an address", "email m-1 m-2")
	dismiss()
	l.member("m-1", "Theo Fake", "", "", "new@mail.example")
	l.member("m-2", "Theo Fake", "", "", "new@mail.example")
	l.want("another address, the same kind of reason")
	l.member("m-1", "Theo Fake", "theo@uw.edu")
	l.member("m-2", "Theo Fake", "theo@washington.edu")
	l.want("a UW address", "uw_email m-1 m-2")
	dismiss()
	l.want("nothing is stronger")

	// Deleting one of them erases the answers that name them, of both kinds, and no others.
	l.write(func(q *Queries) error {
		return q.Exec(ctx, `INSERT INTO duplicate_dismissals(id,pair,a_id,b_id,reason,decided_at) VALUES('x1','officer_member','user-x','m-1','name',1),('x2','officer_member','m-1','m-2','name',1),('x3','members','m-2','m-3','name',1)`)
	})
	l.want("an officer's pair with the same IDs is another pair")
	l.write(func(q *Queries) error { return q.ForgetMemberMarks(ctx, "m-1") })
	left, err := l.db.Read().texts(ctx, `SELECT pair||' '||a_id||' '||b_id FROM duplicate_dismissals ORDER BY 1`)
	if want := []string{"members m-2 m-3", "officer_member m-1 m-2"}; err != nil || !slices.Equal(left, want) {
		t.Fatalf("left %q (%v), want %q", left, err, want)
	}
}

// An answer looks at two records only, and must agree with the whole list about them.
func TestWaitingDuplicateAgreesWithTheList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for seed := range int64(6) {
		l := newDuplicatesLab(t)
		rng := rand.New(rand.NewSource(seed))
		pick := func(of ...string) string { return of[rng.Intn(len(of))] }
		const members = 45
		for i := range members {
			l.member(fmt.Sprintf("m-%02d-%d", i, rng.Intn(9)+1),
				pick("Ann", "Zoë", "Theodora (Theo)", "Theo", "-")+" "+pick("Bo", "Cy", "Dee", "O'Neil", "ONeil", "."),
				pick("", "", "", "a@uw.edu", "A@washington.edu", "b@uw.example", "c@uw.edu", fmt.Sprintf("own%d@uw.edu", i)),
				pick("", "", "", "b@uw.example", "d@cs.example", "a@u.washington.edu"), pick("", "", "", "", "d@cs.example", "e@mail.example"))
		}
		ids, err := l.db.Read().texts(ctx, `SELECT person_id FROM members_mirror ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		l.write(func(q *Queries) error {
			for i := range 30 {
				a, b := ids[rng.Intn(members/2)], ids[members/2+rng.Intn(members/2)]
				if err := q.Exec(ctx, `INSERT INTO duplicate_dismissals(id,pair,a_id,b_id,reason,decided_at) VALUES(?,'members',?,?,?,1) ON CONFLICT DO NOTHING`, fmt.Sprint(i), a, b, pick(duplicateReasons[:]...)); err != nil {
					return err
				}
			}
			return q.SaveMemberStatus(ctx, MemberStatus{PersonID: ids[3], State: MemberRemoving, RemovedAt: 1, UndoUntil: 2, Snapshot: "{}"})
		})
		pairs, crowded := l.list()
		want := map[[2]string]string{}
		for _, p := range pairs {
			want[[2]string{min(p.A.ID, p.B.ID), max(p.A.ID, p.B.ID)}] = p.Reason + p.A.ID + p.Shared
		}
		for i, a := range ids {
			for _, b := range ids[i:] {
				p, err := l.db.Read().WaitingDuplicate(ctx, b, a)
				if err != nil {
					t.Fatal(err)
				}
				got := ""
				if p != nil {
					got = p.Reason + p.A.ID + p.Shared
				}
				if got != want[[2]string{a, b}] {
					t.Errorf("seed %d, %s and %s: %q, the list has %q", seed, a, b, got, want[[2]string{a, b}])
				}
			}
		}
		if len(pairs) == 0 || len(crowded) == 0 {
			t.Errorf("seed %d made %d pairs and %d crowded groups", seed, len(pairs), len(crowded))
		}
	}
}
