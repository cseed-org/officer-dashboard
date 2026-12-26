package cloudflare

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
)

// otherColumns are those in which two rows differ.
func otherColumns(row, saved json.RawMessage) ([]string, error) {
	is, err1 := columnsOf(row)
	was, err2 := columnsOf(saved)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	all := maps.Clone(is)
	maps.Copy(all, was)
	return slices.DeleteFunc(slices.Sorted(maps.Keys(all)), func(name string) bool {
		a, has := is[name]
		b, had := was[name]
		return has == had && reflect.DeepEqual(a, b)
	}), nil
}

// EditedError is an ErrNotTheOriginal that only an edit of the kept record explains: every form that
// has to go back is there. Columns are those that aren't as the merge left them.
type EditedError struct{ Columns []string }

func (e *EditedError) Error() string { return ErrNotTheOriginal.Error() }
func (e *EditedError) Unwrap() error { return ErrNotTheOriginal }

// notTheOriginal says why the kept record can't be shown to be the one that the merge left.
func (p MergePlan) notTheOriginal(now MergeView, own bool) error {
	columns, err1 := otherColumns(now.Kept, p.Last().Kept)
	edited, err2 := otherColumns(now.Kept, p.First().Kept)
	changed, err3 := p.changed()
	if err := errors.Join(err1, err2, err3); err != nil {
		return err
	}
	if own { // then other details may differ, but not one that the merge changed: see PlanUndo
		columns = slices.DeleteFunc(columns, func(name string) bool {
			return !slices.Contains(whoColumns, name) && (!slices.Contains(changed, name) || !slices.Contains(edited, name))
		})
	}
	// Another join date can be another person who has the ID now.
	if len(columns) == 0 || slices.Contains(columns, "join_date") {
		return ErrNotTheOriginal
	}
	return &EditedError{columns}
}

// BackGivesAddress: going back from this state gives a member a UW address again, which it can't while
// somebody new has it.
func (p MergePlan) BackGivesAddress(at int) bool {
	for ; at > 0; at-- {
		if givesAddress(p.States[at], p.States[at-1]) {
			return true
		}
	}
	return false
}

// FormsFit: the forms of both leave room for more until the undo is over. Every statement carries all of
// them as one value.
func (p MergePlan) FormsFit() bool {
	raw, err := json.Marshal(p.Submissions)
	return err == nil && len(raw) <= mostValue/2
}
