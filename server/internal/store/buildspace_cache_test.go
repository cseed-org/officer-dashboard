package store

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func cachedStatementCount(d *DB) int {
	d.cache.mu.Lock()
	defer d.cache.mu.Unlock()
	return len(d.cache.stmts)
}

// Roster-derived scopes must have fixed SQL text: the cache is keyed by that text and
// retains every distinct statement until the database closes.
func TestBuildspaceStatementCacheConstantAcrossRosterGrowth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, err := OpenReady(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Write(ctx, func(q *Queries) error {
		return q.SaveLaunchpadCohort(ctx, LaunchpadCohort{ID: "c1", Name: "C", StartsOn: "2026-09-01", Status: "active", CreatedAt: 1, UpdatedAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	var initial int
	for i := 0; i < 30; i++ {
		if err := d.Write(ctx, func(q *Queries) error {
			pid := fmt.Sprintf("p%02d", i)
			if err := q.SaveBuildspaceProject(ctx, BuildspaceProject{ID: pid, Name: pid, Track: "Software", Stage: "Building", Links: []string{}, MentorIDs: []string{}, CohortID: "c1", UpdatedAt: 1}); err != nil {
				return err
			}
			return q.SaveBuildspacePerson(ctx, BuildspacePerson{ID: fmt.Sprintf("b%02d", i), Name: "B", ProjectID: pid, JoinedOn: "2026-09-01", CohortID: "c1"})
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Read().BuildspaceCohortPage(ctx, "c1", BuildspaceActivityPage{WeekStart: "2026-11-16", WeekDue: "2026-11-22", FilterArchived: true}); err != nil {
			t.Fatal(err)
		}
		size := cachedStatementCount(d)
		if i == 0 {
			initial = size
		} else if size != initial {
			t.Fatalf("statement cache grew from %d to %d at roster step %d", initial, size, i+1)
		}
	}
}

// The delivered-page limit is a bound argument too, so alternate page sizes share one
// statement for each cursor shape instead of adding another permanent cache entry.
func TestDesignDeliveredStatementCacheConstantAcrossPageSizes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, err := OpenReady(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	initial := -1
	for i, limit := range []int{1, 2, 3, 4, 5, 6} {
		if _, _, err := d.Read().DesignDeliveredPage(ctx, false, 0, "", limit); err != nil {
			t.Fatal(err)
		}
		size := cachedStatementCount(d)
		if i == 0 {
			initial = size
		} else if size != initial {
			t.Fatalf("statement cache grew from %d to %d at page size %d", initial, size, limit)
		}
	}
}

func TestActivityIDScopeQueryPlansUseIndexes(t *testing.T) {
	t.Parallel()
	x := newTDB(t)
	for _, tc := range []struct {
		column string
		index  string
	}{
		{"project_id", "buildspace_launchpad_activity_project"},
		{"person_id", "buildspace_launchpad_activity_person"},
	} {
		scope, args := activityIDScope(tc.column, []string{"one", "two"})
		query := `SELECT a.id FROM buildspace_launchpad_activity a WHERE 1=1` + scope
		plan := explain(t, x.db, query, args...)
		if !strings.Contains(plan, "SEARCH a USING INDEX "+tc.index+" ("+tc.column+"=?)") {
			t.Errorf("%s scope did not use %s: %s", tc.column, tc.index, plan)
		}
	}
}

// Live entries, history and finished check-ins come from three queries: the page is in one order
// all the same, newest first, then by creation time and ID.
func TestActivityPageOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, err := OpenReady(filepath.Join(t.TempDir(), "order.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var want []string
	if err := d.Write(ctx, func(q *Queries) error {
		if err := q.SaveLaunchpadCohort(ctx, LaunchpadCohort{ID: "c1", Name: "C", StartsOn: "2026-09-01", Status: "active", CreatedAt: 1, UpdatedAt: 1}); err != nil {
			return err
		}
		if err := q.SaveBuildspaceProject(ctx, BuildspaceProject{ID: "p", Name: "P", Track: "Software", Stage: "Building", Links: []string{}, MentorIDs: []string{}, CohortID: "c1", UpdatedAt: 1}); err != nil {
			return err
		}
		if err := q.SaveBuildspacePerson(ctx, BuildspacePerson{ID: "b", Name: "B", ProjectID: "p", JoinedOn: "2026-09-01", CohortID: "c1"}); err != nil {
			return err
		}
		for _, date := range []string{"2026-11-30", "2026-11-18", "2026-11-17", "2026-10-02", "2026-10-01"} {
			for _, at := range []int64{10, 9} {
				for _, id := range []string{"B", "a", "b"} { // on one date, open requests are live and the rest history
					id = fmt.Sprintf("%s-%s-%d", id, date, at)
					want = append(want, id)
				}
			}
		}
		for i := range want { // written in another order
			id := want[(i*7+3)%len(want)]
			a := BuildspaceActivity{ID: id, ProjectID: "p", Kind: "absence", Date: id[2:12], Body: "x", Status: "on-track", Source: "manual", Visibility: "team", CreatedAt: 9}
			if strings.HasSuffix(id, "-10") {
				a.CreatedAt = 10
			}
			switch id[0] {
			case 'a':
				a.Kind, a.Status = "request", "open"
			case 'b':
				person := "b"
				a.Kind, a.PersonID = "weekly", &person
			}
			if err := q.InsertBuildspaceActivity(ctx, a); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b, err := d.Read().BuildspaceCohortPage(ctx, "c1", BuildspaceActivityPage{WeekStart: "2026-11-16", WeekDue: "2026-11-22", Today: "2026-11-18", Visibility: []string{"team"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range b.Activity {
		got = append(got, a.ID)
	}
	if !slices.Equal(got, want) || !b.WeeklyDone["b"] {
		t.Errorf("order\n got %v\nwant %v", got, want)
	}
}
