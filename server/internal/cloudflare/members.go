package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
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

// DeleteMember deletes a member's submissions and People row. Deleting someone already gone
// succeeds. After an error the rows may be partly gone: read them back with ReadMember.
func (c *Client) DeleteMember(ctx context.Context, personID string) error {
	_, err := c.Batch(ctx, []Statement{
		{SQL: "DELETE FROM Membership_submissions WHERE person_id=?", Params: []any{personID}},
		{SQL: "DELETE FROM People WHERE person_id=?", Params: []any{personID}},
	})
	return err
}

// InsertMember writes a member's record back.
func (c *Client) InsertMember(ctx context.Context, rec MemberRecord) error {
	person, err := insertStatement("INSERT INTO People", rec.Person)
	if err != nil {
		return err
	}
	statements, err := submissionStatements(rec.Submissions)
	if err != nil {
		return err
	}
	_, err = c.Batch(ctx, append([]Statement{person}, statements...))
	return err
}

// InsertSubmissions writes back the submissions D1 no longer has and leaves the others alone.
func (c *Client) InsertSubmissions(ctx context.Context, submissions []json.RawMessage) error {
	statements, err := submissionStatements(submissions)
	if err != nil || len(statements) == 0 {
		return err
	}
	_, err = c.Batch(ctx, statements)
	return err
}

func submissionStatements(submissions []json.RawMessage) ([]Statement, error) {
	out := []Statement{}
	for _, raw := range submissions {
		s, err := insertStatement("INSERT OR IGNORE INTO Membership_submissions", raw)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

var columnName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// insertStatement turns a row as D1 returned it into an INSERT. The API documents params as
// strings, so only text is bound; NULL and numbers are written into the statement.
func insertStatement(into string, row json.RawMessage) (Statement, error) {
	var columns map[string]json.RawMessage
	if err := json.Unmarshal(row, &columns); err != nil {
		return Statement{}, err
	}
	names := make([]string, 0, len(columns))
	for name := range columns {
		if !columnName.MatchString(name) {
			return Statement{}, fmt.Errorf("unexpected D1 column %q", name)
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return Statement{}, errors.New("empty D1 row")
	}
	sort.Strings(names)
	values, params := make([]string, len(names)), []any{}
	for i, name := range names {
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
	return Statement{SQL: into + "(" + strings.Join(names, ",") + ") VALUES(" + strings.Join(values, ",") + ")", Params: params}, nil
}
