package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Structure is what the tables and triggers in D1 mean for deleting a member and putting them
// back. It is read before every removal, because other software owns that database.
type Structure struct {
	// Linked are the other tables with a plain foreign key to People. A member's rows there are
	// deleted with them, and come back with them.
	Linked []LinkedTable
	// Self are the People columns with a foreign key to People.
	Self []string
	// Blocked says what stands in the way of every removal and what to do about it, for the
	// officer who asked; "" when nothing does.
	Blocked string
	// The rest is only for merging, and only MergeStructure fills it.

	// Text is structureText for the same rows of sqlite_master that the rest was read from.
	Text string
	// OneForm: a member can have only one submission.
	OneForm bool
	// Fixed says for a linked table why its rows can't be given to another member, if they can't.
	Fixed map[string]string
}

// foreignKey is one row of PRAGMA foreign_key_list, with the table that has it.
type foreignKey struct {
	child    string
	ID       int     `json:"id"`
	Seq      int     `json:"seq"`
	Parent   string  `json:"table"`
	From     string  `json:"from"`
	To       *string `json:"to"` // nil: the parent's primary key
	OnUpdate string  `json:"on_update"`
	OnDelete string  `json:"on_delete"`
}

// acts: D1 changes or deletes the child's rows by itself.
func acts(action string) bool {
	switch strings.ToUpper(action) {
	case "NO ACTION", "RESTRICT":
		return false
	}
	return true
}

const siteOwner = " Whoever runs the membership site has to change that first."

// schemaObject is a table or a trigger, as sqlite_master lists it.
type schemaObject struct {
	Type string  `json:"type"`
	Name string  `json:"name"`
	On   string  `json:"tbl_name"`
	SQL  *string `json:"sql"`
}

// schema is what sqlite_master and PRAGMA foreign_key_list say.
type schema struct {
	all, tables, triggers []schemaObject
	keys                  []foreignKey
}

func (c *Client) schema(ctx context.Context) (schema, error) {
	var out schema
	res, err := c.Query(ctx, "SELECT type, name, tbl_name, sql FROM sqlite_master")
	if err != nil {
		return out, err
	}
	for _, raw := range res[0].Results {
		var o schemaObject
		if err := json.Unmarshal(raw, &o); err != nil {
			return out, err
		}
		out.all = append(out.all, o)
		if o.Type == "trigger" {
			out.triggers = append(out.triggers, o)
		}
		if o.Type != "table" {
			continue
		}
		out.tables = append(out.tables, o)
		if o.SQL == nil || !strings.Contains(strings.ToLower(*o.SQL), "references") {
			continue
		}
		list, err := c.Query(ctx, "PRAGMA foreign_key_list("+quoteName(o.Name)+")")
		if err != nil {
			return out, err
		}
		for _, raw := range list[0].Results {
			k := foreignKey{child: o.Name}
			if err := json.Unmarshal(raw, &k); err != nil {
				return out, err
			}
			out.keys = append(out.keys, k)
		}
	}
	if len(out.tables) == 0 {
		return out, errors.New("D1 returned no tables")
	}
	return out, nil
}

const people, submissions = "People", "Membership_submissions"

// Structure reads the tables, foreign keys and triggers. It never guesses: whatever the dashboard
// can't undo, or can't read for certain, is in Blocked.
func (c *Client) Structure(ctx context.Context) (Structure, error) {
	s, err := c.schema(ctx)
	if err != nil {
		return Structure{}, err
	}
	return c.structureOf(ctx, s)
}

func (c *Client) structureOf(ctx context.Context, s schema) (Structure, error) {
	var out Structure
	triggers, keys, is := s.triggers, s.keys, strings.EqualFold
	for _, k := range keys {
		// Submissions go by person_id, whatever that key's action: their rows are deleted first.
		if !is(k.Parent, people) || is(k.child, submissions) && is(k.From, "person_id") {
			continue
		}
		if acts(k.OnDelete) {
			out.Blocked = "Deleting them would also change rows in the table “" + k.child + "” (ON DELETE " + strings.ToUpper(k.OnDelete) + "), and Undo couldn't put those back." + siteOwner
			return out, nil
		}
		if is(k.child, submissions) {
			continue // another plain key there: D1 itself refuses while a row uses it
		}
		composite := slices.ContainsFunc(keys, func(o foreignKey) bool { return o.child == k.child && o.ID == k.ID && o.Seq != k.Seq })
		if composite || k.To != nil && !is(*k.To, "person_id") {
			out.Blocked = "The table “" + k.child + "” points at members by something other than their ID, so the dashboard can't tell which rows are theirs." + siteOwner
			return out, nil
		}
		if is(k.child, people) {
			out.Self = append(out.Self, k.From)
			continue
		}
		if slices.ContainsFunc(out.Linked, func(t LinkedTable) bool { return t.Table == k.child }) {
			out.Blocked = "The table “" + k.child + "” points at members in more than one column, so the dashboard can't tell whose rows they are." + siteOwner
			return out, nil
		}
		t := LinkedTable{Table: k.child, Column: k.From}
		columns, err := c.columns(ctx, k.child)
		if err != nil {
			return out, err
		}
		inKey := slices.DeleteFunc(columns, func(c column) bool { return c.Key == 0 })
		slices.SortFunc(inKey, func(a, b column) int { return a.Key - b.Key })
		for _, column := range inKey {
			t.Key = append(t.Key, column.Name)
		}
		if len(t.Key) == 0 {
			out.Blocked = "The table “" + k.child + "” has no primary key, so the dashboard can't check that Undo puts their rows there back." + siteOwner
			return out, nil
		}
		out.Linked = append(out.Linked, t)
	}
	for _, k := range keys {
		if out.touched(k.Parent) && !is(k.Parent, people) {
			out.Blocked = "The table “" + k.child + "” refers to rows in “" + k.Parent + "”, which have to be deleted with the member." + siteOwner
			return out, nil
		}
	}
	aside := s.aside(out)
	for _, t := range triggers {
		if out.touched(t.On) && (t.SQL == nil || !harmlessTrigger(*t.SQL, aside)) {
			out.Blocked = "The membership database runs the trigger “" + t.Name + "” on “" + t.On + "” by itself, and the dashboard can't be sure that Undo could reverse what it does. Whoever runs the membership site has to look at it first: one that only checks a new record, or only counts up in a table of its own, is fine."
			return out, nil
		}
	}
	return out, nil
}

// touched: Remove deletes rows of this table, and Undo writes them. A merge changes some.
func (s Structure) touched(table string) bool {
	return strings.EqualFold(table, people) || strings.EqualFold(table, submissions) ||
		slices.ContainsFunc(s.Linked, func(t LinkedTable) bool { return strings.EqualFold(t.Table, table) })
}

// aside says of a table that an UPDATE of it changes nothing else and no member's rows.
func (s schema) aside(of Structure) func(table string) bool {
	is := strings.EqualFold
	return func(table string) bool {
		// Only an ordinary table: a virtual one runs code of its own.
		ordinary := slices.ContainsFunc(s.tables, func(o schemaObject) bool {
			return is(o.Name, table) && o.SQL != nil && ordinaryTable.MatchString(*o.SQL)
		})
		return ordinary && !of.touched(table) &&
			!slices.ContainsFunc(s.triggers, func(t schemaObject) bool { return is(t.On, table) }) &&
			!slices.ContainsFunc(s.keys, func(k foreignKey) bool { return is(k.Parent, table) && acts(k.OnUpdate) })
	}
}

// The start of a trigger as sqlite_master stores it: one name, an optional BEFORE or AFTER, and
// the event. Nothing else may come between, because a name or a comment can contain another event.
var (
	ordinaryTable = regexp.MustCompile(`(?i)^CREATE\s+TABLE\b`)
	triggerHead   = regexp.MustCompile(`(?is)^CREATE\s+TRIGGER\s+(?:"(?:[^"]|"")*"|\[[^\]]*\]|` + "`(?:[^`]|``)*`" + `|[\w$]+)\s+(?:(?:BEFORE|AFTER)\s+)?(DELETE|INSERT|UPDATE)\b(.*)$`)
	triggerWrites = regexp.MustCompile(`(?i)\b(INSERT|UPDATE|DELETE|REPLACE)\b`)
)

// harmlessTrigger: what it does when Remove, Undo and Delete send their DELETE and INSERT needs no
// undoing and keeps nothing of the member. One on UPDATE never runs for those. One on INSERT may
// only check: if it refuses an Undo the copy stays, and a row it skips is noticed. One on INSERT or
// DELETE may also only count, in tables that are aside. MergeStructure looks at those on UPDATE. Anything else, or text that can't be read
// for certain, isn't harmless.
func harmlessTrigger(sql string, aside func(table string) bool) bool {
	m := triggerHead.FindStringSubmatch(sql)
	if m == nil {
		return false
	}
	event := strings.ToUpper(m[1])
	if event == "UPDATE" || event == "INSERT" && !triggerWrites.MatchString(m[2]) {
		return true
	}
	targets, ok := countsOnly(m[2])
	return ok && !slices.ContainsFunc(targets, func(t string) bool { return !aside(t) })
}

// sqlToken: a word, a quoted name, a whole number, a text, or one of the few signs countsOnly knows.
var sqlToken = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_$]*|"(?:[^"]|"")*"|\[[^\]]*\]|` + "`(?:[^`]|``)*`" + `|[0-9]+|'(?:[^']|'')*'|[;,=+-])`)

// countsOnly reads a trigger from its event on, and says which tables it updates when that is all
// it does: plain UPDATEs whose values and conditions are the table's own columns, numbers and
// texts. There is no way in this grammar to write OLD, NEW, another table, a subquery, a function
// or a comment, so it can't copy or look at the member's data. A WHEN could, so it isn't read.
func countsOnly(text string) (targets []string, ok bool) {
	tokens := []string{}
	for rest := strings.TrimSpace(text); rest != ""; rest = strings.TrimLeft(rest, " \t\r\n") {
		t := sqlToken.FindString(rest)
		if t == "" || strings.HasPrefix(rest, "--") {
			return nil, false
		}
		// 12abc is not a number and a name.
		if next := rest[len(t):]; t[0] >= '0' && t[0] <= '9' && next != "" && sqlToken.MatchString(next) && !strings.ContainsAny(next[:1], ";,=+-") {
			return nil, false
		}
		tokens, rest = append(tokens, t), rest[len(t):]
	}
	next := func() string {
		if len(tokens) == 0 {
			return ""
		}
		t := tokens[0]
		tokens = tokens[1:]
		return t
	}
	word := func(want string) bool {
		if len(tokens) == 0 || !strings.EqualFold(tokens[0], want) {
			return false
		}
		next()
		return true
	}
	name := func() (string, bool) {
		t := next()
		if t == "" {
			return "", false
		}
		switch t[0] {
		case '"', '`':
			t = strings.ReplaceAll(t[1:len(t)-1], t[:1]+t[:1], t[:1])
		case '[':
			t = t[1 : len(t)-1]
		default:
			if t[0] < 'A' { // a number, a text or a sign
				return "", false
			}
		}
		return t, t != "" && !strings.EqualFold(t, "OLD") && !strings.EqualFold(t, "NEW")
	}
	// values reads values with one of these signs between each two.
	values := func(signs ...string) bool {
		for {
			if len(tokens) == 0 {
				return false
			}
			if c := tokens[0][0]; c == '\'' || c >= '0' && c <= '9' {
				next()
			} else if _, ok := name(); !ok {
				return false
			}
			if !slices.ContainsFunc(signs, word) {
				return true
			}
		}
	}
	if word("OF") { // the columns of an UPDATE
		for more := true; more; more = word(",") {
			if _, ok := name(); !ok {
				return nil, false
			}
		}
	}
	if !word("ON") {
		return nil, false
	}
	if _, ok := name(); !ok {
		return nil, false
	}
	if word("FOR") && !(word("EACH") && word("ROW")) {
		return nil, false
	}
	if !word("BEGIN") {
		return nil, false
	}
	for !word("END") {
		if !word("UPDATE") {
			return nil, false
		}
		target, ok := name()
		if !ok || !word("SET") {
			return nil, false
		}
		for {
			if _, ok := name(); !ok || !word("=") || !values("+", "-") {
				return nil, false
			}
			if !word(",") {
				break
			}
		}
		if word("WHERE") && !values("+", "-", "=", "AND") {
			return nil, false
		}
		if !word(";") {
			return nil, false
		}
		targets = append(targets, target)
	}
	return targets, len(tokens) == 0 && len(targets) > 0
}
