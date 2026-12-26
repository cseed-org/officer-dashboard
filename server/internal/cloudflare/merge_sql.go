package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
)

// How the statements of a MergePlan are written, and what D1 takes.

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
	return c.UndoBlocker(ctx, MemberRecord{Person: extra, Submissions: p.Submissions, Linked: p.Rows})
}
