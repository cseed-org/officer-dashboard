package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// MemberRecord is everything D1 holds about one member, column for column, so a removed member
// can be written back exactly as they were (including columns Person doesn't know).
type MemberRecord struct {
	Person      json.RawMessage   `json:"person"`
	Submissions []json.RawMessage `json:"submissions"`
}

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
	// Missing are the saved submissions D1 doesn't have for this person.
	Missing []json.RawMessage
	// Changed counts the submissions D1 has under the same ID with other values.
	Changed int
}

// Complete means D1 holds every saved row, value for value.
func (c Comparison) Complete() bool {
	return !c.PersonGone && !c.PersonDiffers && len(c.Missing) == 0 && c.Changed == 0
}

// SameMember means D1 holds the same registration with every saved submission. The person's own
// details may be newer.
func (c Comparison) SameMember() bool {
	return !c.PersonGone && !c.JoinDiffers && len(c.Missing) == 0 && c.Changed == 0
}

// Compare checks every saved row against what D1 holds now (nil: no such person), by ID and by
// the value of each saved column. Rows and columns only D1 has don't count.
func (r MemberRecord) Compare(now *MemberRecord) (Comparison, error) {
	if now == nil {
		return Comparison{PersonGone: true, Missing: r.Submissions}, nil
	}
	var c Comparison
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
	current, err := byID(now.Submissions)
	if err != nil {
		return c, err
	}
	for _, raw := range r.Submissions {
		id, err := submissionID(raw)
		if err != nil {
			return c, err
		}
		row, ok := current[id]
		if !ok {
			c.Missing = append(c.Missing, raw)
			continue
		}
		if same, err = Holds(row, raw); err != nil {
			return c, err
		}
		if !same {
			c.Changed++
		}
	}
	return c, nil
}

// With adds newer rows to a saved record: a newer version of a row replaces the saved one, and
// every saved row the newer ones don't include stays.
func (r MemberRecord) With(newer MemberRecord) (MemberRecord, error) {
	out := MemberRecord{Person: r.Person, Submissions: append([]json.RawMessage{}, newer.Submissions...)}
	if len(newer.Person) > 0 {
		out.Person = newer.Person
	}
	have, err := byID(newer.Submissions)
	if err != nil {
		return out, err
	}
	for _, raw := range r.Submissions {
		id, err := submissionID(raw)
		if err != nil {
			return out, err
		}
		if _, ok := have[id]; !ok {
			out.Submissions = append(out.Submissions, raw)
		}
	}
	return out, nil
}

func byID(rows []json.RawMessage) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for _, raw := range rows {
		id, err := submissionID(raw)
		if err != nil {
			return nil, err
		}
		out[id] = raw
	}
	return out, nil
}

func submissionID(raw json.RawMessage) (string, error) {
	var s struct {
		ID string `json:"submission_id"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", err
	}
	if s.ID == "" {
		return "", errors.New("a D1 submission has no ID")
	}
	return s.ID, nil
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

// ReadMember reads a member's People row and submissions from D1; nil when D1 has no such person.
func (c *Client) ReadMember(ctx context.Context, personID string) (*MemberRecord, error) {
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
	return rec, nil
}

// DeleteMember deletes a member's submissions and People row and returns the rows as they were
// when they were deleted, which can be newer than what was read before. Deleting someone already
// gone succeeds and returns nothing. After an error the rows may be partly gone, or go later:
// read them back with ReadMember, and don't take "still there" as proof unless D1 refused.
func (c *Client) DeleteMember(ctx context.Context, personID string) (MemberRecord, error) {
	var deleted MemberRecord
	results, err := c.Batch(ctx, []Statement{
		{SQL: "DELETE FROM Membership_submissions WHERE person_id=? RETURNING *", Params: []any{personID}},
		{SQL: "DELETE FROM People WHERE person_id=? RETURNING *", Params: []any{personID}},
	})
	if err != nil {
		return deleted, err
	}
	if len(results) != 2 {
		return deleted, errors.New("D1 answered only part of the batch")
	}
	deleted.Submissions = results[0].Results
	if len(results[1].Results) > 0 {
		deleted.Person = results[1].Results[0]
	}
	return deleted, nil
}

// InsertMember writes back what D1 lacks of a saved record: the People row when it is gone, and
// the missing submissions.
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
	for _, raw := range lacks.Missing {
		s, err := insertStatement("Membership_submissions", raw)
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
		raw := strings.TrimSpace(string(columns[name]))
		var text string
		var number json.Number
		switch {
		case raw == "null":
			values[i] = "NULL"
		case strings.HasPrefix(raw, `"`):
			if err := json.Unmarshal(columns[name], &text); err != nil {
				return Statement{}, err
			}
			values[i] = "?"
			params = append(params, text)
		case json.Unmarshal(columns[name], &number) == nil:
			values[i] = number.String()
		default:
			return Statement{}, fmt.Errorf("unexpected value in D1 column %q", name)
		}
	}
	return Statement{SQL: "INSERT INTO " + table + "(" + strings.Join(quoted, ",") + ") VALUES(" + strings.Join(values, ",") + ")", Params: params}, nil
}

// UndoBlocker says why a member's rows couldn't be written back as they were, "" when they could.
func (c *Client) UndoBlocker(ctx context.Context, rec MemberRecord) (string, error) {
	if _, err := insertStatements(rec, Comparison{PersonGone: true, Missing: rec.Submissions}); err != nil {
		return "their record can't be written back (" + err.Error() + ")", nil
	}
	for _, table := range []string{"People", "Membership_submissions"} {
		res, err := c.Query(ctx, "PRAGMA table_xinfo("+quoteName(table)+")")
		if err != nil {
			return "", err
		}
		if len(res[0].Results) == 0 {
			return "", errors.New("D1 returned no columns for " + table)
		}
		for _, raw := range res[0].Results {
			var column struct {
				Name   string `json:"name"`
				Hidden int    `json:"hidden"` // 0 for an ordinary column
			}
			if err := json.Unmarshal(raw, &column); err != nil {
				return "", err
			}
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

// The start of a trigger as sqlite_master stores it: one name, an optional BEFORE or AFTER, and
// the event. Nothing else may come between, because a name or a comment can contain another event.
var (
	triggerHead   = regexp.MustCompile(`(?is)^CREATE\s+TRIGGER\s+(?:"(?:[^"]|"")*"|\[[^\]]*\]|` + "`(?:[^`]|``)*`" + `|[\w$]+)\s+(?:(?:BEFORE|AFTER)\s+)?(DELETE|INSERT|UPDATE)\b(.*)$`)
	triggerWrites = regexp.MustCompile(`(?i)\b(INSERT|UPDATE|DELETE|REPLACE)\b`)
)

// harmlessTrigger: it can't change anything when Remove, Undo and Delete send their DELETE and
// INSERT. One on UPDATE never runs for those. One on INSERT may only check: if it refuses an Undo
// the copy stays, and a row it skips is noticed. Anything else, or text that can't be read for
// certain, isn't.
func harmlessTrigger(sql string) bool {
	m := triggerHead.FindStringSubmatch(sql)
	if m == nil {
		return false
	}
	switch strings.ToUpper(m[1]) {
	case "UPDATE":
		return true
	case "INSERT":
		return !triggerWrites.MatchString(m[2])
	}
	return false
}

// SideEffects names what else D1 would do by itself when a member's rows are deleted or put back,
// "" when nothing: a table of other software whose rows would be deleted or unlinked (they are in
// no saved copy), or a trigger on the two tables that isn't harmless.
func (c *Client) SideEffects(ctx context.Context) (string, error) {
	res, err := c.Query(ctx, "SELECT type, name, tbl_name, sql FROM sqlite_master WHERE type IN ('table','trigger')")
	if err != nil {
		return "", err
	}
	if len(res[0].Results) == 0 {
		return "", errors.New("D1 returned no tables")
	}
	for _, raw := range res[0].Results {
		var table struct {
			Type string  `json:"type"`
			Name string  `json:"name"`
			On   string  `json:"tbl_name"`
			SQL  *string `json:"sql"`
		}
		if err := json.Unmarshal(raw, &table); err != nil {
			return "", err
		}
		if table.Type == "trigger" {
			ours := strings.EqualFold(table.On, "People") || strings.EqualFold(table.On, "Membership_submissions")
			if ours && (table.SQL == nil || !harmlessTrigger(*table.SQL)) {
				return "the trigger “" + table.Name + "” on " + table.On, nil
			}
			continue
		}
		if table.SQL == nil || strings.EqualFold(table.Name, "Membership_submissions") || !strings.Contains(strings.ToLower(*table.SQL), "references") {
			continue
		}
		keys, err := c.Query(ctx, "PRAGMA foreign_key_list("+quoteName(table.Name)+")")
		if err != nil {
			return "", err
		}
		for _, raw := range keys[0].Results {
			var key struct {
				Table    string `json:"table"`
				OnDelete string `json:"on_delete"`
			}
			if err := json.Unmarshal(raw, &key); err != nil {
				return "", err
			}
			ours := strings.EqualFold(key.Table, "People") || strings.EqualFold(key.Table, "Membership_submissions")
			switch strings.ToUpper(key.OnDelete) {
			case "CASCADE", "SET NULL", "SET DEFAULT":
				if ours {
					return "the table “" + table.Name + "”, whose rows would change too", nil
				}
			}
		}
	}
	return "", nil
}
