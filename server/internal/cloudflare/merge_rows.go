package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// The steps of a MergePlan about the extra member's sign-up form when only one can stay, and about
// their rows in the tables that are linked to People.

// formsDeleted are the extra member's forms that a merge deletes instead of moving. Where a member can
// have only one, and both have one, that of the record that stays stays (decided on 2026-12-25). The
// other is in the plan, and the undo writes it back. This is the only place that chooses.
func formsDeleted(s Structure, own, extra []string) []string {
	if s.OneForm && len(own) > 0 {
		return extra
	}
	return nil
}

// formsBack are the saved forms that the undo writes back, with the columns that the table has now.
func (p MergePlan) formsBack(now MergeView) ([]json.RawMessage, error) {
	out := []json.RawMessage{}
	for _, raw := range p.Submissions {
		var s Submission
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		if !slices.Contains(p.Last().Gone, s.ID) {
			continue
		}
		if now.Structure != p.Structure {
			if len(now.Submissions) == 0 {
				return nil, ErrStructureChanged
			}
			var err error
			if raw, err = fitted(raw, now.Submissions[0]); err != nil {
				return nil, err
			}
		}
		out = append(out, raw)
	}
	return out, nil
}

// FormsAfter are the saved forms that D1 has at the end of the plan.
func (p MergePlan) FormsAfter() []json.RawMessage {
	return slices.DeleteFunc(slices.Clone(p.Submissions), func(raw json.RawMessage) bool {
		var s Submission
		return json.Unmarshal(raw, &s) == nil && slices.Contains(p.Last().Gone, s.ID)
	})
}

// LinkedCount is how many linked rows the plan moves.
func (p MergePlan) LinkedCount() (n int) {
	for _, l := range p.Rows {
		n += len(l.Rows)
	}
	return n
}

// FormIDsUsed says whether D1 has any form, whoever's, under the ID of one that the undo writes back.
func (c *Client) FormIDsUsed(ctx context.Context, p MergePlan) (bool, error) {
	if len(p.Last().Gone) == 0 {
		return false, nil
	}
	ids, err := json.Marshal(p.Last().Gone)
	if err != nil {
		return false, err
	}
	res, err := c.Query(ctx, "SELECT submission_id FROM Membership_submissions WHERE submission_id IN (SELECT value FROM json_each(?)) LIMIT 1", string(ids))
	return err == nil && len(res[0].Results) > 0, err
}

// rowsOf are one member's rows among these, leaving out the tables without any.
func rowsOf(linked []LinkedRows, personID string) ([]LinkedRows, error) {
	var out []LinkedRows
	for _, l := range linked {
		theirs := LinkedRows{LinkedTable: l.LinkedTable}
		for _, raw := range l.Rows {
			columns, err := columnsOf(raw)
			if err != nil {
				return nil, err
			}
			if columns[l.Column] == personID {
				theirs.Rows = append(theirs.Rows, raw)
			}
		}
		if len(theirs.Rows) > 0 {
			out = append(out, theirs)
		}
	}
	return out, nil
}

// rowsBack are the rows that the undo gives back, if their tables are still what they were.
func (p MergePlan) rowsBack(s Structure) ([]LinkedRows, error) {
	for _, l := range p.Rows {
		if !slices.ContainsFunc(s.Linked, func(t LinkedTable) bool { return reflect.DeepEqual(t, l.LinkedTable) }) {
			return nil, ErrStructureChanged
		}
	}
	return p.Rows, nil
}

// rowsAt: every saved linked row is there as it was, and belongs to who has it in this state. Other rows
// of the two don't matter here: the statement that deletes the extra record doesn't run while one is left.
func (p MergePlan) rowsAt(now MergeView, s MergeState) (bool, error) {
	for _, l := range p.Rows {
		live, err := byKey(l.LinkedTable, MemberRecord{Linked: now.Linked}.linkedIn(l.Table))
		if err != nil {
			return false, err
		}
		for _, saved := range l.Rows {
			key, err := keyOf(l.LinkedTable, saved)
			if err != nil {
				return false, err
			}
			row, ok := live[key]
			if !ok {
				return false, nil
			}
			if same, err := sameRow(row, saved, l.Column); err != nil || !same {
				return false, err
			}
			columns, err := columnsOf(row)
			if err != nil || columns[l.Column] != p.ownerOf(l, s) {
				return false, err
			}
		}
	}
	return true, nil
}

func (p MergePlan) ownerOf(l LinkedRows, s MergeState) string {
	if slices.Contains(s.Moved, l.Table) {
		return p.KeptID
	}
	return p.ExtraID
}

// rowsGuard are the conditions of a statement for the same.
func (p MergePlan) rowsGuard(b *binder, s MergeState) ([]string, error) {
	out := []string{}
	for _, l := range p.Rows {
		var names []string
		for _, raw := range l.Rows {
			var err error
			if names, err = columnNames(raw); err != nil {
				return nil, err
			}
		}
		rows, err := b.json(l.Rows)
		if err != nil {
			return nil, err
		}
		same := []string{"r." + quoteName(l.Column) + "=" + b.text(p.ownerOf(l, s))}
		for _, name := range names {
			if name != l.Column {
				same = append(same, "r."+quoteName(name)+" IS "+field("j.value", name)+" COLLATE BINARY")
			}
		}
		out = append(out, fmt.Sprintf("(SELECT count(*) FROM %s r JOIN json_each(%s) j ON %s WHERE %s)=%d", quoteName(l.Table), rows, l.sameKey("r"), all(same), len(l.Rows)))
	}
	return out, nil
}

// sameKey: a row of the table, by this name, has the primary key of the saved row j.
func (t LinkedTable) sameKey(row string) string {
	same := []string{}
	for _, name := range t.Key {
		same = append(same, row+"."+quoteName(name)+"="+field("j.value", name))
	}
	return all(same)
}

// moveRows gives the saved rows of the one table in which two states differ to the other member.
func (p MergePlan) moveRows(b *binder, from, to MergeState, guard []string) (Statement, error) {
	i := slices.IndexFunc(p.Rows, func(l LinkedRows) bool {
		return slices.Contains(from.Moved, l.Table) != slices.Contains(to.Moved, l.Table)
	})
	if i < 0 {
		return Statement{}, errors.New("a step of a member merge moves rows it doesn't have")
	}
	l := p.Rows[i]
	rows, err := b.json(l.Rows)
	table, column := quoteName(l.Table), quoteName(l.Column)
	return b.statement("UPDATE " + table + " SET " + column + "=" + b.text(p.ownerOf(l, to)) + " WHERE " + column + "=" + b.text(p.ownerOf(l, from)) +
		" AND EXISTS (SELECT 1 FROM json_each(" + rows + ") j WHERE " + l.sameKey(table) + ") AND " + all(guard)), err
}

// dropForms deletes the forms that don't stay, or writes them back.
func (p MergePlan) dropForms(b *binder, from, to MergeState, guard []string) (Statement, error) {
	gone := slices.Concat(from.Gone, to.Gone) // one of them is empty
	ids, err := b.json(gone)
	if err != nil {
		return Statement{}, err
	}
	extra, list := b.text(p.ExtraID), "(SELECT value FROM json_each("+ids+"))"
	if len(to.Gone) > 0 {
		return b.statement("DELETE FROM Membership_submissions WHERE person_id=" + extra + " AND submission_id IN " + list + " AND " + all(guard)), nil
	}
	rows, err := b.json(p.Submissions)
	if err != nil {
		return Statement{}, err
	}
	names, err := columnNames(p.Submissions[0])
	if err != nil {
		return Statement{}, err
	}
	quoted, values := []string{}, []string{}
	for _, name := range names {
		value := field("j.value", name)
		if name == submissionsTable.Column {
			value = extra
		}
		quoted, values = append(quoted, quoteName(name)), append(values, value)
	}
	guard = append(guard, "NOT EXISTS (SELECT 1 FROM Membership_submissions WHERE submission_id IN "+list+")")
	return b.statement("INSERT INTO Membership_submissions(" + strings.Join(quoted, ",") + ") SELECT " + strings.Join(values, ",") +
		" FROM json_each(" + rows + ") j WHERE " + field("j.value", "submission_id") + " IN " + list + " AND " + all(guard)), nil
}

// ReadPlan is ReadMerge with the linked rows that the plan is about. When a table of theirs is gone, it
// still tells that the structure changed.
func (c *Client) ReadPlan(ctx context.Context, p MergePlan) (MergeView, error) {
	tables := MemberRecord{Linked: p.Rows}.Tables()
	now, err := c.ReadMerge(ctx, p.KeptID, p.ExtraID, tables...)
	if len(tables) > 0 && errors.Is(err, ErrRejected) {
		if without, err := c.ReadMerge(ctx, p.KeptID, p.ExtraID); err == nil && without.Structure != p.Structure {
			return without, nil
		}
	}
	return now, err
}
