package accesssync

import (
	"testing"

	"officerdashboard/internal/store"
)

// TestGuardMutantsAreCaught is the mutation step (plan §12), run by every `go test` in CI:
// each guard in turn is replaced by a version that always allows, and that guard's scenario
// must then fail. A guard whose removal no test notices fails this test.
func TestGuardMutantsAreCaught(t *testing.T) {
	type mutant struct {
		name  string
		apply func() (restore func())
	}
	swap := func(p any, v any) func() {
		switch p := p.(type) {
		case *func(store.AccessMember, bool) bool:
			old := *p
			*p = v.(func(store.AccessMember, bool) bool)
			return func() { *p = old }
		case *func(*Input, string) bool:
			old := *p
			*p = v.(func(*Input, string) bool)
			return func() { *p = old }
		case *func(*Input, *Plan, int) *Hold:
			old := *p
			*p = v.(func(*Input, *Plan, int) *Hold)
			return func() { *p = old }
		case *func(*Input, *Plan) *Hold:
			old := *p
			*p = v.(func(*Input, *Plan) *Hold)
			return func() { *p = old }
		case *func(*Group, *Group, []string, []string) error:
			old := *p
			*p = v.(func(*Group, *Group, []string, []string) error)
			return func() { *p = old }
		case *func(store.AccessSyncState) bool:
			old := *p
			*p = v.(func(store.AccessSyncState) bool)
			return func() { *p = old }
		}
		panic("unknown guard type")
	}
	noHold := func(*Input, *Plan) *Hold { return nil }
	mutants := []mutant{
		{"G1", func() func() { return swap(&g1Ours, func(store.AccessMember, bool) bool { return true }) }},
		{"G2", func() func() { return swap(&g2Owner, func(*Input, string) bool { return false }) }},
		{"G3", func() func() { return swap(&g3Size, func(*Input, *Plan, int) *Hold { return nil }) }},
		{"G4", func() func() { return swap(&g4Empty, noHold) }},
		{"G5", func() func() { return swap(&g5Drift, noHold) }},
		{"G6", func() func() { return swap(&g6RemovedByHand, func(store.AccessMember, bool) bool { return false }) }},
		{"G7", func() func() { return swap(&g7Preview, noHold) }},
		{"limit", func() func() { return swap(&gLimit, noHold) }},
		{"group", func() func() { return swap(&gWrongGroup, noHold) }},
		{"G8", func() func() {
			return swap(&verifyWrite, func(*Group, *Group, []string, []string) error { return nil })
		}},
		{"G9", func() func() { return swap(&pausedCheck, func(store.AccessSyncState) bool { return false }) }},
	}
	for _, m := range mutants {
		t.Run(m.name, func(t *testing.T) {
			restore := m.apply()
			defer restore()
			var err error
			if run, ok := scenarios[m.name]; ok {
				err = run()
			} else {
				err = serviceScenarios[m.name](t)
			}
			if err == nil {
				t.Fatalf("with %s replaced by an always-allow version, its scenario still passed: the guard is untested", m.name)
			}
			t.Logf("mutant %s killed: %v", m.name, err)
		})
	}
}
