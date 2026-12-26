package cloudflare

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// conflictClause: a UNIQUE … ON CONFLICT REPLACE would delete another member without a word.
var conflictClause = regexp.MustCompile(`(?i)\bCONFLICT\b`)

// structureText is an SQL expression for D1's whole structure: every table, index, trigger and view
// as sqlite_master has it, apart from what SQLite and Cloudflare keep there for themselves. D1 lets
// any statement read that, so one that changes rows can check it in the same moment.
const structureText = "(SELECT group_concat(type||' '||name||' '||tbl_name||' '||coalesce(sql,''),';') FROM (SELECT type,name,tbl_name,sql FROM sqlite_master WHERE substr(name,1,4)<>'_cf_' AND substr(name,1,7)<>'sqlite_' ORDER BY type,name))"

// text is structureText for these rows.
func (s schema) text() string {
	lines := []string{}
	rows := slices.DeleteFunc(slices.Clone(s.all), func(o schemaObject) bool {
		return strings.HasPrefix(o.Name, "_cf_") || strings.HasPrefix(o.Name, "sqlite_")
	})
	slices.SortFunc(rows, func(a, b schemaObject) int {
		return cmp.Or(strings.Compare(a.Type, b.Type), strings.Compare(a.Name, b.Name))
	})
	for _, o := range rows {
		line := o.Type + " " + o.Name + " " + o.On + " "
		if o.SQL != nil {
			line += *o.SQL
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, ";")
}

// MergeStructure is Structure for merging two members, which also updates rows. Blocked then also
// covers what an update could set off: a trigger that does more than check or count, a foreign key that
// changes rows by itself, or a unique rule that the order of a MergePlan wasn't made for. Text comes
// from the very rows that are looked at here. The keys and indexes are read after them, and ReadMerge
// after those reads the text again: a plan needs both to be the same.
//
// Nobody may change the database's structure by hand while a merge is being planned: a key or an
// index that changes and changes back between these reads isn't noticed.
func (c *Client) MergeStructure(ctx context.Context) (Structure, error) {
	s, err := c.schema(ctx)
	if err != nil {
		return Structure{}, err
	}
	out, err := c.structureOf(ctx, s)
	out.Text = s.text()
	if err != nil || out.Blocked != "" {
		return out, err
	}
	is := strings.EqualFold
	for _, k := range s.keys {
		if (is(k.Parent, people) || is(k.Parent, submissions)) && (acts(k.OnDelete) || acts(k.OnUpdate)) {
			out.Blocked = "The membership database changes rows in the table “" + k.child + "” by itself when a member's record changes, and the dashboard can't undo that." + siteOwner
			return out, nil
		}
	}
	for _, table := range []string{people, submissions} {
		if t := s.updateTrigger(out, table); t != "" {
			out.Blocked = "The membership database runs the trigger “" + t + "” when a row in “" + table + "” is changed, which merging does, and it may do more than check or count." + siteOwner
			return out, nil
		}
	}
	for _, t := range s.tables {
		if !is(t.Name, people) && !is(t.Name, submissions) {
			continue
		}
		rule := t.SQL == nil || conflictClause.MatchString(*t.SQL)
		if !rule {
			rules, err := c.uniqueRules(ctx, t.Name)
			if err != nil {
				return out, err
			}
			if is(t.Name, people) {
				rule = !peopleRules(rules)
			} else {
				out.OneForm, rule = formRules(rules)
				rule = !rule
			}
		}
		if rule {
			out.Blocked = "The table “" + t.Name + "” has a rule about unique values that merging can't follow safely." + siteOwner
			return out, nil
		}
	}
	out.Fixed, err = c.fixedTables(ctx, s, out)
	return out, err
}

// updateTrigger is a trigger that an UPDATE of this table sets off and that may do more than check or
// count, "" when there is none.
func (s schema) updateTrigger(of Structure, table string) string {
	for _, t := range s.triggers {
		if strings.EqualFold(t.On, table) && (t.SQL == nil || !plainUpdate(*t.SQL, s.aside(of))) {
			return t.Name
		}
	}
	return ""
}

var (
	triggerRaises = regexp.MustCompile(`(?i)\bRAISE\b`)
	triggerAborts = regexp.MustCompile(`(?i)\bRAISE\s*\(\s*ABORT\b`)
)

// plainUpdate: a trigger never runs for an UPDATE, or all it does then is check or count. A check
// writes nothing, and can only abort: that takes back the whole statement, while IGNORE and FAIL could
// leave a part of it.
func plainUpdate(sql string, aside func(table string) bool) bool {
	m := triggerHead.FindStringSubmatch(sql)
	if m == nil {
		return false
	}
	if !strings.EqualFold(m[1], "UPDATE") {
		return true
	}
	if !triggerWrites.MatchString(m[2]) {
		n := len(triggerRaises.FindAllString(m[2], -1))
		return n > 0 && n == len(triggerAborts.FindAllString(m[2], -1))
	}
	targets, ok := countsOnly(m[2])
	return ok && !slices.ContainsFunc(targets, func(t string) bool { return !aside(t) })
}

// fixedTables says of the linked tables whose rows can't change their member why not. That matters only
// for a merge whose extra record has rows there.
func (c *Client) fixedTables(ctx context.Context, s schema, of Structure) (map[string]string, error) {
	out := map[string]string{}
	for _, l := range of.Linked {
		if t := s.updateTrigger(of, l.Table); t != "" {
			out[l.Table] = "whose trigger “" + t + "” may do more than check or count"
			continue
		}
		i := slices.IndexFunc(s.tables, func(t schemaObject) bool { return t.Name == l.Table })
		rules, err := c.uniqueRules(ctx, l.Table)
		if err != nil {
			return nil, err
		}
		// A partial rule can ask for the member in its condition.
		tied := func(r uniqueRule) bool {
			return r.unclear || r.partial || slices.Contains(r.columns, strings.ToLower(l.Column))
		}
		if i < 0 || s.tables[i].SQL == nil || conflictClause.MatchString(*s.tables[i].SQL) || slices.Contains(l.Key, l.Column) || slices.ContainsFunc(rules, tied) {
			out[l.Table] = "which has a rule about unique values that a merge can't follow safely"
		}
	}
	return out, nil
}

// uniqueRule is a unique index of a table, with its columns in lower case. unclear: one of them is an
// expression.
type uniqueRule struct {
	columns          []string
	partial, unclear bool
}

func (c *Client) uniqueRules(ctx context.Context, table string) ([]uniqueRule, error) {
	list, err := c.Query(ctx, "PRAGMA index_list("+quoteName(table)+")")
	if err != nil {
		return nil, err
	}
	out := []uniqueRule{}
	for _, raw := range list[0].Results {
		var index struct {
			Name    string `json:"name"`
			Unique  int    `json:"unique"`
			Partial int    `json:"partial"`
		}
		if err := json.Unmarshal(raw, &index); err != nil {
			return nil, err
		}
		if index.Unique == 0 {
			continue
		}
		info, err := c.Query(ctx, "PRAGMA index_xinfo("+quoteName(index.Name)+")")
		if err != nil {
			return nil, err
		}
		rule := uniqueRule{partial: index.Partial != 0}
		for _, raw := range info[0].Results {
			var column struct {
				Name *string `json:"name"` // nil: an expression, or the rowid
				Key  int     `json:"key"`  // 0: stored with the index, not part of the rule
			}
			if err := json.Unmarshal(raw, &column); err != nil {
				return nil, err
			}
			switch {
			case column.Key == 0:
			case column.Name == nil:
				rule.unclear = true
			default:
				rule.columns = append(rule.columns, strings.ToLower(*column.Name))
			}
		}
		out = append(out, rule)
	}
	return out, nil
}

// only: the rule is about this one column, in every row.
func (r uniqueRule) only(column string) bool {
	return !r.partial && !r.unclear && slices.Equal(r.columns, []string{column})
}

// peopleRules: only person_id and uw_email, each by itself, may have to be unique in People; a plan
// never has two records hold the same one, unless both did before. The ID has to be, as the statements
// go by it.
func peopleRules(rules []uniqueRule) bool {
	return slices.ContainsFunc(rules, func(r uniqueRule) bool { return r.only("person_id") }) &&
		!slices.ContainsFunc(rules, func(r uniqueRule) bool {
			return r.unclear || len(r.columns) != 1 || r.columns[0] != "person_id" && r.columns[0] != "uw_email"
		})
}

// formRules: a form's ID has to be unique by itself, and whose it is may be: then a member can have only
// one (see formsDeleted). ok is false for any other rule about the member.
func formRules(rules []uniqueRule) (one, ok bool) {
	for _, r := range rules {
		switch {
		case r.only("person_id"):
			one = true
		case r.unclear || r.partial || slices.Contains(r.columns, "person_id"):
			return false, false
		case r.only(submissionsTable.Key[0]):
			ok = true
		}
	}
	return one, ok
}
