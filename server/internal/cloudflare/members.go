package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// MemberRecord is everything D1 holds about one member, column for column, so a removed member
// can be written back exactly as they were (including columns Person doesn't know).
type MemberRecord struct {
	Person      json.RawMessage   `json:"person"`
	Submissions []json.RawMessage `json:"submissions"`
	// Linked are their rows in other tables with a foreign key to People (see Structure).
	Linked []LinkedRows `json:"linked,omitempty"`
	// Self are the People columns that name another member's record, as D1 had them.
	Self []string `json:"self,omitempty"`
}

// LinkedTable is another table whose rows belong to one member.
type LinkedTable struct {
	Table string `json:"table"`
	// Column holds the member's person_id; Key is the primary key.
	Column string   `json:"column"`
	Key    []string `json:"key"`
}

// LinkedRows are a member's rows in one of those tables.
type LinkedRows struct {
	LinkedTable
	Rows []json.RawMessage `json:"rows"`
}

// Tables are the linked tables this record has rows of.
func (r MemberRecord) Tables() []LinkedTable {
	out := []LinkedTable{}
	for _, l := range r.Linked {
		out = append(out, l.LinkedTable)
	}
	return out
}

func (r MemberRecord) linkedIn(table string) []json.RawMessage {
	for _, l := range r.Linked {
		if strings.EqualFold(l.Table, table) {
			return l.Rows
		}
	}
	return nil
}

// PointsAt is the Self column in which this record names that member, "" when none does.
func (r MemberRecord) PointsAt(personID string) (string, error) {
	if len(r.Self) == 0 {
		return "", nil
	}
	columns, err := columnsOf(r.Person)
	if err != nil {
		return "", err
	}
	for _, name := range r.Self {
		if columns[name] == personID {
			return name, nil
		}
	}
	return "", nil
}

// SavedRow is one row of a saved record: table and key say which it is.
type SavedRow struct {
	LinkedTable
	Row json.RawMessage
}

var submissionsTable = LinkedTable{Table: "Membership_submissions", Column: "person_id", Key: []string{"submission_id"}}

// Member decodes the People row.
func (r MemberRecord) Member() (Person, error) {
	var p Person
	err := json.Unmarshal(r.Person, &p)
	return p, err
}

// Emails are a person's emails as they were typed, without blanks.
func (p Person) Emails() []string {
	out := []string{}
	for _, e := range []*string{p.UWEmail, p.CSEmail, p.PersonalEmail} {
		if e != nil && strings.TrimSpace(*e) != "" {
			out = append(out, strings.TrimSpace(*e))
		}
	}
	return out
}

// Comparison is what D1 lacks of a saved record.
type Comparison struct {
	// PersonGone: D1 has no such person. PersonDiffers: it has the ID with other values.
	// JoinDiffers: one of those is the join date, so it is another registration.
	PersonGone, PersonDiffers, JoinDiffers bool
	// Missing are the saved submissions and linked rows D1 doesn't have for this person.
	Missing []SavedRow
	// Changed counts the submissions D1 has under the same ID with other values, LinkedChanged the
	// linked rows.
	Changed, LinkedChanged int
}

// Complete means D1 holds every saved row, value for value.
func (c Comparison) Complete() bool {
	return !c.PersonGone && !c.PersonDiffers && len(c.Missing) == 0 && c.Changed == 0 && c.LinkedChanged == 0
}

// SameMember means D1 holds the same registration with every saved submission and linked row. The
// person's own details, and what is in a linked row, may be newer.
func (c Comparison) SameMember() bool {
	return !c.PersonGone && !c.JoinDiffers && len(c.Missing) == 0 && c.Changed == 0
}

// Compare checks every saved row against what D1 holds now (nil: no such person), by key and by
// the value of each saved column. Rows and columns only D1 has don't count.
func (r MemberRecord) Compare(now *MemberRecord) (Comparison, error) {
	var c Comparison
	if now == nil {
		c.PersonGone, now = true, &MemberRecord{}
	} else {
		same, err := Holds(now.Person, r.Person)
		if err != nil {
			return c, err
		}
		c.PersonDiffers = !same
		saved, err := r.Member()
		if err != nil {
			return c, err
		}
		live, err := now.Member()
		if err != nil {
			return c, err
		}
		c.JoinDiffers = saved.JoinDate != live.JoinDate
	}
	var err error
	if c.Changed, err = c.compareRows(submissionsTable, r.Submissions, now.Submissions); err != nil {
		return c, err
	}
	for _, l := range r.Linked {
		changed, err := c.compareRows(l.LinkedTable, l.Rows, now.linkedIn(l.Table))
		if err != nil {
			return c, err
		}
		c.LinkedChanged += changed
	}
	return c, nil
}

// compareRows adds the saved rows D1 lacks to Missing and counts the ones it has with other values.
func (c *Comparison) compareRows(t LinkedTable, saved, now []json.RawMessage) (changed int, err error) {
	current, err := byKey(t, now)
	if err != nil {
		return 0, err
	}
	for _, raw := range saved {
		key, err := keyOf(t, raw)
		if err != nil {
			return 0, err
		}
		row, ok := current[key]
		if !ok {
			c.Missing = append(c.Missing, SavedRow{t, raw})
			continue
		}
		same, err := Holds(row, raw)
		if err != nil {
			return 0, err
		}
		if !same {
			changed++
		}
	}
	return changed, nil
}

// With adds newer rows to a saved record: a newer version of a row replaces the saved one, and
// every saved row the newer ones don't include stays.
func (r MemberRecord) With(newer MemberRecord) (MemberRecord, error) {
	out := MemberRecord{Person: r.Person, Self: r.Self}
	if len(newer.Person) > 0 {
		out.Person = newer.Person
	}
	if newer.Self != nil {
		out.Self = newer.Self
	}
	var err error
	if out.Submissions, err = withRows(submissionsTable, newer.Submissions, r.Submissions); err != nil {
		return out, err
	}
	for _, l := range newer.Linked {
		if l.Rows, err = withRows(l.LinkedTable, l.Rows, r.linkedIn(l.Table)); err != nil {
			return out, err
		}
		out.Linked = append(out.Linked, l)
	}
	for _, l := range r.Linked {
		if out.linkedIn(l.Table) == nil {
			out.Linked = append(out.Linked, l)
		}
	}
	return out, nil
}

// withRows are the newer rows and every saved one they don't include.
func withRows(t LinkedTable, newer, saved []json.RawMessage) ([]json.RawMessage, error) {
	out := append([]json.RawMessage{}, newer...)
	have, err := byKey(t, newer)
	if err != nil {
		return out, err
	}
	for _, raw := range saved {
		key, err := keyOf(t, raw)
		if err != nil {
			return out, err
		}
		if _, ok := have[key]; !ok {
			out = append(out, raw)
		}
	}
	return out, nil
}

func byKey(t LinkedTable, rows []json.RawMessage) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for _, raw := range rows {
		key, err := keyOf(t, raw)
		if err != nil {
			return nil, err
		}
		out[key] = raw
	}
	return out, nil
}

// keyOf is a row's primary key as text. SQLite lets a key be empty, and then two rows can't be
// told apart, so that is an error.
func keyOf(t LinkedTable, raw json.RawMessage) (string, error) {
	columns, err := columnsOf(raw)
	if err != nil {
		return "", err
	}
	key := []any{}
	for _, name := range t.Key {
		if columns[name] == nil || columns[name] == "" {
			return "", errors.New("a row in the table " + t.Table + " has no ID")
		}
		key = append(key, columns[name])
	}
	text, err := json.Marshal(key)
	return string(text), err
}

func columnsOf(row json.RawMessage) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(row))
	d.UseNumber() // large integers must not be compared as floats
	var out map[string]any
	err := d.Decode(&out)
	return out, err
}

// Holds reports whether a row has every value of a saved row, apart from some columns.
func Holds(row, saved json.RawMessage, apart ...string) (bool, error) {
	have, err := columnsOf(row)
	if err != nil {
		return false, err
	}
	want, err := columnsOf(saved)
	if err != nil {
		return false, err
	}
	for name, v := range want {
		if !slices.Contains(apart, name) && !reflect.DeepEqual(have[name], v) {
			return false, nil
		}
	}
	return true, nil
}

// ReadMember reads a member's People row, submissions and rows in these linked tables from D1; nil
// when D1 has no such person.
func (c *Client) ReadMember(ctx context.Context, personID string, linked ...LinkedTable) (*MemberRecord, error) {
	people, err := c.Query(ctx, "SELECT * FROM People WHERE person_id=?", personID)
	if err != nil {
		return nil, err
	}
	if len(people[0].Results) == 0 {
		return nil, nil
	}
	submissions, err := c.Query(ctx, "SELECT * FROM Membership_submissions WHERE person_id=? ORDER BY submission_id", personID)
	if err != nil {
		return nil, err
	}
	rec := &MemberRecord{Person: people[0].Results[0], Submissions: submissions[0].Results}
	if p, err := rec.Member(); err != nil || p.ID != personID {
		return nil, errors.New("D1 returned a mismatched member")
	}
	rec.Linked, err = c.ReadLinked(ctx, personID, linked)
	return rec, err
}

// ReadLinked reads a member's rows in the linked tables, leaving out the tables without any.
func (c *Client) ReadLinked(ctx context.Context, personID string, linked []LinkedTable) ([]LinkedRows, error) {
	var out []LinkedRows
	for _, t := range linked {
		res, err := c.Query(ctx, "SELECT * FROM "+quoteName(t.Table)+" WHERE "+quoteName(t.Column)+"=?", personID)
		if err != nil {
			return nil, err
		}
		if len(res[0].Results) > 0 {
			out = append(out, LinkedRows{t, res[0].Results})
		}
	}
	return out, nil
}

// DeleteMember deletes a member's rows in the linked tables, their submissions and their People
// row, in that order because D1 enforces foreign keys. It returns the rows as they were
// when they were deleted, which can be newer than what was read before. Deleting someone already
// gone succeeds and returns nothing. After an error the rows may be partly gone, or go later:
// read them back with ReadMember, and don't take "still there" as proof unless D1 refused.
func (c *Client) DeleteMember(ctx context.Context, personID string, linked ...LinkedTable) (MemberRecord, error) {
	var deleted MemberRecord
	statements := []Statement{}
	for _, t := range linked {
		statements = append(statements, Statement{SQL: "DELETE FROM " + quoteName(t.Table) + " WHERE " + quoteName(t.Column) + "=? RETURNING *", Params: []any{personID}})
	}
	results, err := c.Batch(ctx, append(statements,
		Statement{SQL: "DELETE FROM Membership_submissions WHERE person_id=? RETURNING *", Params: []any{personID}},
		Statement{SQL: "DELETE FROM People WHERE person_id=? RETURNING *", Params: []any{personID}},
	))
	if err != nil {
		return deleted, err
	}
	n := len(linked)
	if len(results) != n+2 {
		return deleted, errors.New("D1 answered only part of the batch")
	}
	for i, t := range linked {
		if len(results[i].Results) > 0 {
			deleted.Linked = append(deleted.Linked, LinkedRows{t, results[i].Results})
		}
	}
	deleted.Submissions = results[n].Results
	if len(results[n+1].Results) > 0 {
		deleted.Person = results[n+1].Results[0]
	}
	return deleted, nil
}

// InsertMember writes back what D1 lacks of a saved record: the People row when it is gone, then
// the missing submissions and linked rows.
func (c *Client) InsertMember(ctx context.Context, rec MemberRecord, lacks Comparison) error {
	statements, err := insertStatements(rec, lacks)
	if err != nil || len(statements) == 0 {
		return err
	}
	_, err = c.Batch(ctx, statements)
	return err
}

func insertStatements(rec MemberRecord, lacks Comparison) ([]Statement, error) {
	out := []Statement{}
	if lacks.PersonGone {
		s, err := insertStatement("People", rec.Person)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	for _, m := range lacks.Missing {
		table := m.Table
		if table != submissionsTable.Table {
			table = quoteName(table)
		}
		s, err := insertStatement(table, m.Row)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func quoteName(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// insertStatement turns a row as D1 returned it into an INSERT. The API documents params as
// strings, so only text is bound; NULL and numbers are written into the statement.
func insertStatement(table string, row json.RawMessage) (Statement, error) {
	var columns map[string]json.RawMessage
	if err := json.Unmarshal(row, &columns); err != nil {
		return Statement{}, err
	}
	names := make([]string, 0, len(columns))
	for name := range columns {
		names = append(names, name)
	}
	if len(names) == 0 {
		return Statement{}, errors.New("empty D1 row")
	}
	sort.Strings(names)
	quoted, values, params := make([]string, len(names)), make([]string, len(names)), []any{}
	for i, name := range names {
		quoted[i] = quoteName(name)
		value, bound, err := sqlValue(name, columns[name])
		if err != nil {
			return Statement{}, err
		}
		values[i], params = value, append(params, bound...)
	}
	return Statement{SQL: "INSERT INTO " + table + "(" + strings.Join(quoted, ",") + ") VALUES(" + strings.Join(values, ",") + ")", Params: params}, nil
}

// sqlValue is how a value of a D1 row is written in a statement, with its bound parameter if any.
func sqlValue(column string, value json.RawMessage) (string, []any, error) {
	raw := strings.TrimSpace(string(value))
	var text string
	var number json.Number
	switch {
	case raw == "null":
		return "NULL", nil, nil
	case strings.HasPrefix(raw, `"`):
		err := json.Unmarshal(value, &text)
		return "?", []any{text}, err
	case json.Unmarshal(value, &number) == nil:
		return number.String(), nil, nil
	}
	return "", nil, fmt.Errorf("unexpected value in D1 column %q", column)
}

// column is one column of a table, as PRAGMA table_xinfo gives it.
type column struct {
	Name   string `json:"name"`
	Key    int    `json:"pk"`     // its place in the primary key, from 1
	Hidden int    `json:"hidden"` // 0 for an ordinary column
}

func (c *Client) columns(ctx context.Context, table string) ([]column, error) {
	res, err := c.Query(ctx, "PRAGMA table_xinfo("+quoteName(table)+")")
	if err != nil {
		return nil, err
	}
	if len(res[0].Results) == 0 {
		return nil, errors.New("D1 returned no columns for " + table)
	}
	out := make([]column, len(res[0].Results))
	for i, raw := range res[0].Results {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UndoBlocker says why a member's rows couldn't be written back as they were, "" when they could.
func (c *Client) UndoBlocker(ctx context.Context, rec MemberRecord) (string, error) {
	lacks, err := rec.Compare(nil)
	if err == nil {
		_, err = insertStatements(rec, lacks)
	}
	if err != nil {
		return "their record can't be written back (" + err.Error() + ")", nil
	}
	tables := []string{"People", "Membership_submissions"}
	for _, t := range rec.Tables() {
		tables = append(tables, t.Table)
	}
	for _, table := range tables {
		columns, err := c.columns(ctx, table)
		if err != nil {
			return "", err
		}
		for _, column := range columns {
			if column.Hidden != 0 {
				return fmt.Sprintf("%s.%s is a computed column, which can't be written back", table, column.Name), nil
			}
		}
	}
	return "", nil
}

// PeopleWithEmails lists the people, other than one, who have any of these emails in D1 now.
func (c *Client) PeopleWithEmails(ctx context.Context, exceptID string, emails []string) ([]Person, error) {
	out := []Person{}
	const most = 50 // D1 takes 100 parameters
	for len(emails) > 0 {
		some := emails[:min(len(emails), most)]
		emails = emails[len(some):]
		params, marks := []any{exceptID}, []string{}
		for i, e := range some {
			params, marks = append(params, strings.ToLower(strings.TrimSpace(e))), append(marks, fmt.Sprintf("?%d", i+2))
		}
		in := " IN (" + strings.Join(marks, ",") + ")"
		res, err := c.Query(ctx, "SELECT * FROM People WHERE person_id<>?1 AND (lower(trim(uw_email))"+in+" OR lower(trim(cs_email))"+in+" OR lower(trim(personal_email))"+in+")", params...)
		if err != nil {
			return nil, err
		}
		for _, raw := range res[0].Results {
			var p Person
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			out = append(out, p)
		}
	}
	return out, nil
}

// Claim is another member that a saved row's key belongs to in D1 now.
type Claim struct {
	Table string
	// Owner is nil when the row names nobody D1 knows.
	Owner *Person
}

// Claimed finds the first of these linked rows whose key D1 has under another member, nil when
// none is: D1 would refuse to write that row back.
func (c *Client) Claimed(ctx context.Context, personID string, rows []SavedRow) (*Claim, error) {
	const most = 50 // statements in one request
	rows = slices.DeleteFunc(slices.Clone(rows), func(r SavedRow) bool { return r.Table == submissionsTable.Table })
	for len(rows) > 0 {
		some := rows[:min(len(rows), most)]
		rows = rows[len(some):]
		statements := []Statement{}
		for _, r := range some {
			var columns map[string]json.RawMessage
			if err := json.Unmarshal(r.Row, &columns); err != nil {
				return nil, err
			}
			where, params := []string{}, []any{}
			for _, name := range r.Key {
				value, bound, err := sqlValue(name, columns[name])
				if err != nil {
					return nil, err
				}
				where, params = append(where, quoteName(name)+"="+value), append(params, bound...)
			}
			statements = append(statements, Statement{SQL: "SELECT " + quoteName(r.Column) + " AS owner FROM " + quoteName(r.Table) + " WHERE " + strings.Join(where, " AND "), Params: params})
		}
		results, err := c.Batch(ctx, statements)
		if err != nil {
			return nil, err
		}
		if len(results) != len(some) {
			return nil, errors.New("D1 answered only part of the batch")
		}
		for i, res := range results {
			for _, raw := range res.Results {
				var row struct {
					Owner *string `json:"owner"`
				}
				if err := json.Unmarshal(raw, &row); err != nil {
					return nil, err
				}
				if row.Owner != nil && *row.Owner == personID {
					continue
				}
				claim := &Claim{Table: some[i].Table}
				if row.Owner != nil {
					claim.Owner, err = c.person(ctx, *row.Owner)
				}
				return claim, err
			}
		}
	}
	return nil, nil
}

// person reads one People row; nil when D1 has no such person.
func (c *Client) person(ctx context.Context, personID string) (*Person, error) {
	res, err := c.Query(ctx, "SELECT * FROM People WHERE person_id=?", personID)
	if err != nil || len(res[0].Results) == 0 {
		return nil, err
	}
	var p Person
	err = json.Unmarshal(res[0].Results[0], &p)
	return &p, err
}

// GoneParent finds a member this record names in one of its Self columns whom D1 no longer has, ""
// when there is none: D1 would refuse to write the record back.
func (c *Client) GoneParent(ctx context.Context, rec MemberRecord) (column, personID string, err error) {
	columns, err := columnsOf(rec.Person)
	if err != nil {
		return "", "", err
	}
	for _, name := range rec.Self {
		id, _ := columns[name].(string)
		if id == "" || id == columns["person_id"] {
			continue
		}
		p, err := c.person(ctx, id)
		if err != nil || p == nil {
			return name, id, err
		}
	}
	return "", "", nil
}

// PointingAt lists the other members whose record names this one in a Self column, with the first
// such column. D1 refuses to delete a member while there are any.
func (c *Client) PointingAt(ctx context.Context, personID string, self []string) (string, []Person, error) {
	for _, name := range self {
		res, err := c.Query(ctx, "SELECT * FROM People WHERE "+quoteName(name)+"=?1 AND person_id<>?1 ORDER BY person_id", personID)
		if err != nil {
			return "", nil, err
		}
		out := make([]Person, len(res[0].Results))
		for i, raw := range res[0].Results {
			if err := json.Unmarshal(raw, &out[i]); err != nil {
				return "", nil, err
			}
		}
		if len(out) > 0 {
			return name, out, nil
		}
	}
	return "", nil, nil
}
