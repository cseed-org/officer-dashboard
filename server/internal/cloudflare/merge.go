package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Merging two member records in D1, and undoing it.
//
// The HTTP API doesn't promise that a batch is all or nothing, or that a request nobody heard back
// from is dead. So a merge is a plan: the list of states D1 passes through, saved before anything
// is sent. Two neighbouring states differ in one thing, one statement goes from each to the next,
// and it changes no row unless D1 holds exactly the state before it. Whatever stopped, reading D1
// says which state it is in (At), and the plan can be finished or taken back from there.

// MergePlan is the way from the first of its states to the last. It holds private data.
type MergePlan struct {
	KeptID  string `json:"keptId"`
	ExtraID string `json:"extraId"`
	// Submissions are all the submissions of both members, as D1 had them.
	Submissions []json.RawMessage `json:"submissions"`
	// Own are the IDs of the kept member's own ones from before the merge.
	Own []string `json:"own"`
	// Linked and Self are where another row could name the extra member (see Structure).
	Linked []LinkedTable `json:"linked,omitempty"`
	Self   []string      `json:"self,omitempty"`
	// Structure is D1's own when this was planned (structureText). No statement runs under another.
	Structure string `json:"structure"`
	// Held are the others who had one of the plan's UW addresses already, for each address.
	Held   []HeldAddress `json:"held,omitempty"`
	States []MergeState  `json:"states"`
}

// HeldAddress is a UW address, folded, and the members who had it when a merge was planned.
type HeldAddress struct {
	Address string   `json:"address"`
	By      []string `json:"by"`
}

var (
	// ErrNotTheOriginal: a record or form may be another one that has the same ID.
	ErrNotTheOriginal = errors.New("D1 may hold another record or form under the same ID")
	// ErrStructureChanged: D1's tables changed in a way a plan can't follow.
	ErrStructureChanged = errors.New("D1's structure changed")
)

// MergeState is what D1 holds of the two members at one point.
type MergeState struct {
	Kept json.RawMessage `json:"kept"`
	// Extra is nil while D1 has no such record.
	Extra json.RawMessage `json:"extra,omitempty"`
	// ExtraOwns are the IDs of the extra member's submissions; the others are the kept one's.
	ExtraOwns []string `json:"extraOwns"`
}

// MergeView is what D1 holds of the two members now.
type MergeView struct {
	Kept, Extra json.RawMessage // nil: no such record
	Submissions []json.RawMessage
	// Clock is D1's own, in seconds.
	Clock int64
	// Structure is structureText now.
	Structure string
}

// First and Last are the two ends of a plan.
func (p MergePlan) First() MergeState { return p.States[0] }
func (p MergePlan) Last() MergeState  { return p.States[len(p.States)-1] }

// ReadMerge reads both members, their submissions and D1's clock and structure. It fails with
// ErrUnreadable when asking again won't help.
func (c *Client) ReadMerge(ctx context.Context, keptID, extraID string) (MergeView, error) {
	var out MergeView
	ids := []any{keptID, extraID}
	res, err := c.Batch(ctx, []Statement{
		{SQL: "SELECT unixepoch('now') AS clock, " + structureText + " AS structure", Params: []any{}},
		{SQL: "SELECT * FROM People WHERE person_id IN (?,?)", Params: ids},
		{SQL: "SELECT * FROM Membership_submissions WHERE person_id IN (?,?) ORDER BY submission_id", Params: ids},
	})
	if err != nil {
		return out, err
	}
	if len(res) != 3 || len(res[0].Results) != 1 {
		return out, ErrUnreadable
	}
	var now struct {
		Clock     int64  `json:"clock"`
		Structure string `json:"structure"`
	}
	if err := json.Unmarshal(res[0].Results[0], &now); err != nil {
		return out, ErrUnreadable
	}
	out.Clock, out.Structure, out.Submissions = now.Clock, now.Structure, res[2].Results
	for _, raw := range res[1].Results {
		var p struct {
			ID string `json:"person_id"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return out, ErrUnreadable
		}
		switch p.ID {
		case keptID:
			out.Kept = raw
		case extraID:
			out.Extra = raw
		default:
			return out, ErrUnreadable
		}
	}
	return out, nil
}

// PlanMerge plans the merge of what D1 holds. changes are the chosen values (text or nil) by
// column; everything else of the kept record stays, except that having been an officer counts from
// either record, and that it no longer names the extra one.
func PlanMerge(keptID, extraID string, now MergeView, s Structure, changes map[string]any) (MergePlan, error) {
	p := MergePlan{KeptID: keptID, ExtraID: extraID, Submissions: now.Submissions, Linked: s.Linked, Self: s.Self, Structure: now.Structure}
	if now.Structure != s.Text {
		return p, ErrStructureChanged
	}
	owned, err := submissionsOf(now.Submissions, extraID)
	if err != nil {
		return p, err
	}
	if p.Own, err = submissionsOf(now.Submissions, keptID); err != nil {
		return p, err
	}
	kept, err := rawColumns(now.Kept)
	if err != nil {
		return p, err
	}
	extra, err := rawColumns(now.Extra)
	if err != nil {
		return p, err
	}
	state := MergeState{Kept: now.Kept, Extra: now.Extra, ExtraOwns: owned}
	p.States = append(p.States, state)
	if len(owned) > 0 {
		state.ExtraOwns = []string{}
		p.States = append(p.States, state)
	}
	// D1 enforces foreign keys, so the mark goes before the record it names.
	marked := false
	for _, name := range s.Self {
		if textIs(kept[name], extraID) {
			kept[name], marked = json.RawMessage("null"), true
		}
	}
	if marked {
		if state.Kept, err = json.Marshal(kept); err != nil {
			return p, err
		}
		p.States = append(p.States, state)
	}
	state.Extra = nil
	p.States = append(p.States, state)
	const officer = "has_been_cseed_officer"
	if strings.TrimSpace(string(extra[officer])) == "1" {
		kept[officer] = extra[officer]
	}
	for name, value := range changes {
		if _, ok := kept[name]; !ok {
			return p, fmt.Errorf("D1 has no column %q", name)
		}
		if kept[name], err = json.Marshal(value); err != nil {
			return p, err
		}
	}
	return p, p.end(state, kept)
}

// end adds the state with these values for the kept record, unless it has them already.
func (p *MergePlan) end(state MergeState, kept map[string]json.RawMessage) error {
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if same, err := Holds(state.Kept, raw); err != nil || same {
		return err
	}
	state.Kept = raw
	p.States = append(p.States, state)
	return nil
}

// PlanUndo plans the way back from what D1 holds now. It puts back only what the merge changed:
// the kept member's other details, and the forms they sent since, stay. conflicts are the columns
// that the merge changed and somebody has edited since; there is no plan then. The errors are
// ErrNotTheOriginal and ErrStructureChanged, or that a row can't be read.
func (p MergePlan) PlanUndo(now MergeView, s Structure) (undo MergePlan, conflicts []string, err error) {
	undo = MergePlan{KeptID: p.KeptID, ExtraID: p.ExtraID, Submissions: now.Submissions, Own: p.Own, Linked: s.Linked, Self: s.Self, Structure: now.Structure}
	if now.Structure != s.Text {
		return undo, nil, ErrStructureChanged
	}
	if err := p.stillMerged(now); err != nil {
		return undo, nil, err
	}
	extra, err := fitted(p.First().Extra, now.Kept)
	if err != nil {
		return undo, nil, err
	}
	was, err := rawColumns(p.First().Kept)
	if err != nil {
		return undo, nil, err
	}
	target, err := rawColumns(now.Kept)
	if err != nil {
		return undo, nil, err
	}
	changed, err := p.changed()
	if err != nil {
		return undo, nil, err
	}
	merged, err := columnsOf(p.Last().Kept)
	if err != nil {
		return undo, nil, err
	}
	before, err := columnsOf(p.First().Kept)
	if err != nil {
		return undo, nil, err
	}
	live, err := columnsOf(now.Kept)
	if err != nil {
		return undo, nil, err
	}
	marks := []string{}
	for _, name := range changed {
		switch {
		case reflect.DeepEqual(live[name], before[name]): // somebody has put it back already
		case !reflect.DeepEqual(live[name], merged[name]):
			conflicts = append(conflicts, name)
		case textIs(was[name], p.ExtraID) && slices.Contains(p.Self, name):
			marks = append(marks, name)
		default:
			target[name] = was[name]
		}
	}
	if len(conflicts) > 0 {
		return undo, conflicts, nil
	}
	state := MergeState{Kept: now.Kept, ExtraOwns: []string{}}
	undo.States = append(undo.States, state)
	if err := undo.end(state, target); err != nil {
		return undo, nil, err
	}
	state = undo.Last()
	state.Extra = extra
	undo.States = append(undo.States, state)
	if len(marks) > 0 {
		for _, name := range marks {
			target[name] = was[name]
		}
		if err := undo.end(state, target); err != nil {
			return undo, nil, err
		}
		state = undo.Last()
	}
	if back := p.First().ExtraOwns; len(back) > 0 {
		state.ExtraOwns = back
		undo.States = append(undo.States, state)
	}
	return undo, nil, nil
}

// stillMerged: the kept record is the registration that the merge left, and every form that has to
// go back is the one that came. Else it is an ErrNotTheOriginal.
func (p MergePlan) stillMerged(now MergeView) error {
	live, err := byKey(submissionsTable, now.Submissions)
	if err != nil {
		return err
	}
	forms, err := p.forms(live, p.Last())
	if err != nil {
		return err
	}
	if !forms.returning {
		return ErrNotTheOriginal
	}
	if ok, err := isKept(now.Kept, p.Last().Kept, forms.own); err != nil || ok {
		return err
	}
	return p.notTheOriginal(now, forms.own)
}

// fitted is a saved row with the columns that its table has now, as another row of it shows them:
// a newer column is empty.
func fitted(saved, like json.RawMessage) (json.RawMessage, error) {
	row, err := rawColumns(saved)
	if err != nil {
		return nil, err
	}
	columns, err := rawColumns(like)
	if err != nil {
		return nil, err
	}
	for name := range row {
		if _, ok := columns[name]; !ok {
			return nil, ErrStructureChanged
		}
	}
	for name := range columns {
		if _, ok := row[name]; !ok {
			row[name] = json.RawMessage("null")
		}
	}
	return json.Marshal(row)
}

// changed are the columns of the kept record that differ between any two states.
func (p MergePlan) changed() ([]string, error) {
	first, err := columnsOf(p.First().Kept)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, s := range p.States[1:] {
		now, err := columnsOf(s.Kept)
		if err != nil {
			return nil, err
		}
		for name, value := range now {
			if !reflect.DeepEqual(value, first[name]) {
				out[name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(out)), nil
}

// UWAddresses are the UW addresses either member has in any state, as PeopleWithEmails folds them.
func (p MergePlan) UWAddresses() ([]string, error) {
	out := []string{}
	for _, s := range p.States {
		for _, raw := range []json.RawMessage{s.Kept, s.Extra} {
			if raw == nil {
				continue
			}
			var person Person
			if err := json.Unmarshal(raw, &person); err != nil {
				return nil, err
			}
			if person.UWEmail == nil {
				continue
			}
			if v := strings.ToLower(strings.TrimSpace(*person.UWEmail)); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out, nil
}

// At finds the state D1 is in, -1 when it is none of them for certain. In a state between the ends
// D1 has to hold exactly the saved rows, or the next statement wouldn't run. At the ends nothing
// more is sent, so there may be new forms.
func (p MergePlan) At(now MergeView) (int, error) {
	live, err := byKey(submissionsTable, now.Submissions)
	if err != nil {
		return -1, err
	}
	changed, err := p.changed()
	if err != nil {
		return -1, err
	}
	for i, s := range p.States {
		end := i == 0 || i == len(p.States)-1
		if !end && len(live) != len(p.Submissions) {
			continue
		}
		if ok, err := p.holds(now, live, s, end, changed); err != nil || ok {
			return i, err
		}
	}
	return -1, nil
}

// holds: D1 has every saved form with its owner in this state, and exactly the state's rows.
// While both records are there, an end is where their saved copy is dropped, so nothing less will
// do. At the other end the copy stays, and the kept member's other details may be newer.
func (p MergePlan) holds(now MergeView, live map[string]json.RawMessage, s MergeState, end bool, changed []string) (bool, error) {
	if now.Kept == nil || (now.Extra == nil) != (s.Extra == nil) {
		return false, nil
	}
	forms, err := p.forms(live, s)
	if err != nil || !forms.all {
		return false, err
	}
	if s.Extra != nil {
		if ok, err := sameRow(now.Extra, s.Extra); err != nil || !ok {
			return false, err
		}
	}
	if s.Extra != nil || !end {
		return sameRow(now.Kept, s.Kept)
	}
	if ok, err := sameColumns(now.Kept, s.Kept, changed); err != nil || !ok {
		return false, err
	}
	return isKept(now.Kept, s.Kept, forms.own)
}

// isKept: a row is the saved registration, and not another one under its ID. The name and the join
// date don't prove that by themselves. own says that a form the kept member had before the merge is
// still theirs; without one, the row needs every saved value. A form that came from the extra
// record says nothing about the kept one.
func isKept(row, saved json.RawMessage, own bool) (bool, error) {
	if !own {
		return Holds(row, saved)
	}
	return sameColumns(row, saved, whoColumns)
}

// whoColumns say who a record is about.
var whoColumns = []string{"first_name", "last_name", "join_date"}

// formCheck says which saved forms D1 has with the same contents and the owner they should have:
// all of them, all that go back to the extra member, and any of the kept member's own.
type formCheck struct{ all, returning, own bool }

func (p MergePlan) forms(live map[string]json.RawMessage, s MergeState) (formCheck, error) {
	out := formCheck{all: true, returning: true}
	for _, saved := range p.Submissions {
		key, err := keyOf(submissionsTable, saved)
		if err != nil {
			return out, err
		}
		var was, is Submission
		if err := json.Unmarshal(saved, &was); err != nil {
			return out, err
		}
		owner := p.KeptID
		if slices.Contains(s.ExtraOwns, was.ID) {
			owner = p.ExtraID
		}
		same := false
		if row, ok := live[key]; ok {
			if err := json.Unmarshal(row, &is); err != nil {
				return out, err
			}
			if same, err = sameRow(row, saved, submissionsTable.Column); err != nil {
				return out, err
			}
		}
		switch {
		case same && is.PersonID == owner:
			out.own = out.own || slices.Contains(p.Own, was.ID)
		case slices.Contains(p.First().ExtraOwns, was.ID):
			out.all, out.returning = false, false
		default:
			out.all = false
		}
	}
	return out, nil
}

// sameRow: two rows have the same columns with the same values, apart from some. Holds takes a
// missing column for NULL.
func sameRow(a, b json.RawMessage, apart ...string) (bool, error) {
	x, err := columnsOf(a)
	if err != nil {
		return false, err
	}
	y, err := columnsOf(b)
	for _, name := range apart {
		delete(x, name)
		delete(y, name)
	}
	return reflect.DeepEqual(x, y), err
}

func sameColumns(a, b json.RawMessage, names []string) (bool, error) {
	x, err := columnsOf(a)
	if err != nil {
		return false, err
	}
	y, err := columnsOf(b)
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(names, func(n string) bool { return !reflect.DeepEqual(x[n], y[n]) }), nil
}

// submissionsOf are the IDs of a member's submissions among these.
func submissionsOf(rows []json.RawMessage, personID string) ([]string, error) {
	out := []string{}
	for _, raw := range rows {
		if _, err := keyOf(submissionsTable, raw); err != nil {
			return nil, err
		}
		var s Submission
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		if s.PersonID == personID {
			out = append(out, s.ID)
		}
	}
	return out, nil
}

func rawColumns(row json.RawMessage) (map[string]json.RawMessage, error) {
	var out map[string]json.RawMessage
	err := json.Unmarshal(row, &out)
	return out, err
}

func textIs(value json.RawMessage, want string) bool {
	var s *string
	return json.Unmarshal(value, &s) == nil && s != nil && *s == want
}

// Statements go from one state to another, in either direction, one per step. They stop matching
// when D1's clock reaches expires.
func (p MergePlan) Statements(from, to int, expires int64) ([]Statement, error) {
	out := []Statement{}
	step := 1
	if to < from {
		step = -1
	}
	for i := from; i != to; i += step {
		s, err := p.step(p.States[i], p.States[i+step], step > 0, expires)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// step is the statement from one state to its neighbour. It changes no row unless D1 holds exactly
// the state it starts from.
func (p MergePlan) step(from, to MergeState, forward bool, expires int64) (Statement, error) {
	b := &binder{}
	guard, err := p.guard(b, from, forward || givesAddress(from, to), expires)
	if err != nil {
		return Statement{}, err
	}
	kept, extra := b.text(p.KeptID), b.text(p.ExtraID)
	if len(from.ExtraOwns) != len(to.ExtraOwns) {
		more, fewer, owner, previous := from.ExtraOwns, to.ExtraOwns, kept, extra
		if len(to.ExtraOwns) > len(from.ExtraOwns) {
			more, fewer, owner, previous = to.ExtraOwns, from.ExtraOwns, extra, kept
		}
		moved, err := b.json(slices.DeleteFunc(slices.Clone(more), func(id string) bool { return slices.Contains(fewer, id) }))
		return b.statement("UPDATE Membership_submissions SET person_id=" + owner + " WHERE person_id=" + previous + " AND submission_id IN (SELECT value FROM json_each(" + moved + ")) AND " + all(guard)), err
	}
	if from.Extra != nil && to.Extra == nil {
		for _, t := range p.Linked {
			guard = append(guard, "NOT EXISTS (SELECT 1 FROM "+quoteName(t.Table)+" WHERE "+quoteName(t.Column)+"="+extra+")")
		}
		for _, name := range p.Self {
			guard = append(guard, "NOT EXISTS (SELECT 1 FROM People WHERE "+quoteName(name)+"="+extra+" AND person_id<>"+extra+")")
		}
		return b.statement("DELETE FROM People WHERE person_id=" + extra + " AND " + all(guard)), nil
	}
	if from.Extra == nil && to.Extra != nil {
		names, err := columnNames(to.Extra)
		if err != nil {
			return Statement{}, err
		}
		row, quoted, values := b.text(string(to.Extra)), []string{}, []string{}
		for _, name := range names {
			quoted, values = append(quoted, quoteName(name)), append(values, field(row, name))
		}
		return b.statement("INSERT INTO People(" + strings.Join(quoted, ",") + ") SELECT " + strings.Join(values, ",") + " WHERE " + all(guard)), nil
	}
	names, err := columnNames(to.Kept)
	if err != nil {
		return Statement{}, err
	}
	row, set := b.text(string(to.Kept)), []string{}
	for _, name := range names {
		if same, err := sameColumns(from.Kept, to.Kept, []string{name}); err != nil {
			return Statement{}, err
		} else if !same {
			set = append(set, quoteName(name)+"="+field(row, name))
		}
	}
	if len(set) == 0 {
		return Statement{}, errors.New("a step of a member merge changes nothing")
	}
	return b.statement("UPDATE People SET " + strings.Join(set, ",") + " WHERE person_id=" + kept + " AND " + all(guard)), nil
}

// givesAddress: the step gives a member a UW address, by a new row or a new value.
func givesAddress(from, to MergeState) bool {
	gives := func(from, to json.RawMessage) bool {
		is := uwAddress(to)
		return is != "" && is != uwAddress(from)
	}
	return gives(from.Kept, to.Kept) || gives(from.Extra, to.Extra)
}

// uwAddress is a row's UW address, as PeopleWithEmails folds it; "" for none.
func uwAddress(row json.RawMessage) string {
	var person Person
	if row == nil || json.Unmarshal(row, &person) != nil || person.UWEmail == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*person.UWEmail))
}

// guard are the conditions that D1 holds this state, and nothing else of the two members, under
// the structure the plan was made for. addresses: nobody new may have one of their UW addresses
// either, because that is a later registration. Every step forward asks for that, and one that is
// taken back when it gives an address.
func (p MergePlan) guard(b *binder, s MergeState, addresses bool, expires int64) ([]string, error) {
	kept, extra := b.text(p.KeptID), b.text(p.ExtraID)
	out := []string{fmt.Sprintf("unixepoch('now')<%d", expires), structureText + "=" + b.text(p.Structure)}
	is, err := rowIs(b, kept, s.Kept)
	if err != nil {
		return nil, err
	}
	out = append(out, is)
	if s.Extra == nil {
		out = append(out, "NOT EXISTS (SELECT 1 FROM People WHERE person_id="+extra+")")
	} else {
		if is, err = rowIs(b, extra, s.Extra); err != nil {
			return nil, err
		}
		out = append(out, is)
	}
	out = append(out, fmt.Sprintf("(SELECT count(*) FROM Membership_submissions WHERE person_id IN (%s,%s))=%d", kept, extra, len(p.Submissions)))
	if len(p.Submissions) > 0 {
		names, err := columnNames(p.Submissions[0])
		if err != nil {
			return nil, err
		}
		rows, err := b.json(p.Submissions)
		if err != nil {
			return nil, err
		}
		theirs, err := b.json(s.ExtraOwns)
		if err != nil {
			return nil, err
		}
		same := []string{"s.person_id=CASE WHEN s.submission_id IN (SELECT value FROM json_each(" + theirs + ")) THEN " + extra + " ELSE " + kept + " END"}
		for _, name := range names {
			if name != submissionsTable.Column {
				same = append(same, "s."+quoteName(name)+" IS "+field("j.value", name)+" COLLATE BINARY")
			}
		}
		out = append(out, fmt.Sprintf("(SELECT count(*) FROM Membership_submissions s JOIN json_each(%s) j ON s.submission_id=json_extract(j.value,'$.submission_id') WHERE %s)=%d", rows, all(same), len(p.Submissions)))
	}
	if !addresses {
		return out, nil
	}
	held, err := p.held()
	if err != nil || len(held) == 0 {
		return out, err
	}
	list, err := b.json(held)
	return append(out, "NOT EXISTS (SELECT 1 FROM People h JOIN json_each("+list+") a ON lower(trim(h.uw_email))=json_extract(a.value,'$.address') WHERE h.person_id NOT IN ("+kept+","+extra+") AND h.person_id NOT IN (SELECT value FROM json_each(a.value,'$.by')))"), err
}

// held has an entry for each of the plan's UW addresses.
func (p MergePlan) held() ([]HeldAddress, error) {
	addresses, err := p.UWAddresses()
	out := []HeldAddress{}
	for _, address := range addresses {
		h := HeldAddress{Address: address, By: []string{}}
		if i := slices.IndexFunc(p.Held, func(o HeldAddress) bool { return o.Address == address }); i >= 0 {
			h.By = append(h.By, p.Held[i].By...)
		}
		out = append(out, h)
	}
	return out, err
}

// rowIs: this member's row has every value of a saved one.
func rowIs(b *binder, id string, row json.RawMessage) (string, error) {
	names, err := columnNames(row)
	if err != nil {
		return "", err
	}
	saved, same := b.text(string(row)), []string{"p.person_id=" + id}
	for _, name := range names {
		same = append(same, "p."+quoteName(name)+" IS "+field(saved, name)+" COLLATE BINARY")
	}
	return "EXISTS (SELECT 1 FROM People p WHERE " + all(same) + ")", nil
}

// plainColumn: a name that needs no escaping in a JSON path inside an SQL text.
var plainColumn = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_ -]*$`)

// columnNames are a row's columns in order. It refuses a row that can't be compared or written back.
func columnNames(row json.RawMessage) ([]string, error) {
	columns, err := rawColumns(row)
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(columns))
	if len(names) == 0 {
		return nil, errors.New("empty D1 row")
	}
	for _, name := range names {
		if !plainColumn.MatchString(name) {
			return nil, fmt.Errorf("unexpected D1 column name %q", name)
		}
		if _, _, err := sqlValue(name, columns[name]); err != nil {
			return nil, err
		}
	}
	return names, nil
}

// field is a column of a row that is bound as JSON.
func field(row, column string) string { return `json_extract(` + row + `,'$."` + column + `"')` }

// all joins conditions with AND as a balanced tree: D1 allows an expression 100 levels, and a plain
// chain has one for each condition.
func all(conditions []string) string {
	if len(conditions) == 1 {
		return conditions[0]
	}
	half := len(conditions) / 2
	return "(" + all(conditions[:half]) + " AND " + all(conditions[half:]) + ")"
}

// binder numbers a statement's parameters, each value once.
type binder struct{ params []any }

func (b *binder) text(value string) string {
	i := slices.Index(b.params, any(value))
	if i < 0 {
		i, b.params = len(b.params), append(b.params, value)
	}
	return fmt.Sprintf("?%d", i+1)
}

func (b *binder) json(value any) (string, error) {
	raw, err := json.Marshal(value)
	return b.text(string(raw)), err
}

func (b *binder) statement(sql string) Statement { return Statement{SQL: sql, Params: b.params} }

// What D1 takes: developers.cloudflare.com/d1/platform/limits. A request has no limit of its own
// there; Cloudflare takes 100 MB in any.
const (
	mostSQL     = 100_000
	mostValue   = 2_000_000
	mostParams  = 100
	mostRequest = 50_000_000
)

// fits: every statement of the plan can be written, there and back, and D1 would take it.
func (p MergePlan) fits() bool {
	end := len(p.States) - 1
	for _, way := range [][2]int{{0, end}, {end, 0}} {
		statements, err := p.Statements(way[0], way[1], 1<<40)
		if err != nil {
			return false
		}
		if !takes(statements) {
			return false
		}
	}
	return true
}

// takes: each statement is within D1's limits, and so is the request that Batch makes of them.
func takes(statements []Statement) bool {
	for _, s := range statements {
		if len(s.SQL) > mostSQL || len(s.Params) > mostParams {
			return false
		}
		if slices.ContainsFunc(s.Params, func(v any) bool { text, _ := v.(string); return len(text) > mostValue }) {
			return false
		}
	}
	raw, err := json.Marshal(batchBody(statements))
	return err == nil && len(raw) <= mostRequest
}

// Feasible: "" when D1 would take every statement of the plan, there and back, and the extra member's
// rows can be written back as they were. Else it says why not, without any of their data.
func (c *Client) Feasible(ctx context.Context, p MergePlan) (string, error) {
	if !p.fits() {
		return "a statement would be larger than D1 takes", nil
	}
	extra := p.First().Extra
	if extra == nil {
		extra = p.Last().Extra
	}
	return c.UndoBlocker(ctx, MemberRecord{Person: extra, Submissions: p.Submissions})
}
