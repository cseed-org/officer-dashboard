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
// covers what an update could set off: a trigger, a foreign key that changes rows by itself, or a
// unique rule that the order of a MergePlan wasn't made for. Text comes from the very rows that are
// looked at here. The keys and indexes are read after them, and ReadMerge after those reads the
// text again: a plan needs both to be the same.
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
	for _, t := range s.triggers {
		if !is(t.On, people) && !is(t.On, submissions) {
			continue
		}
		// structureOf has refused the ones whose event can't be read.
		if m := triggerHead.FindStringSubmatch(*t.SQL); m == nil || is(m[1], "UPDATE") {
			out.Blocked = "The membership database runs the trigger “" + t.Name + "” when a row in “" + t.On + "” is changed, which merging does." + siteOwner
			return out, nil
		}
	}
	for _, t := range s.tables {
		if !is(t.Name, people) && !is(t.Name, submissions) {
			continue
		}
		rule := t.SQL == nil || conflictClause.MatchString(*t.SQL)
		if !rule {
			if rule, err = c.unsupportedUnique(ctx, t.Name); err != nil {
				return out, err
			}
		}
		if rule {
			out.Blocked = "The table “" + t.Name + "” has a rule about unique values that merging can't follow safely." + siteOwner
			return out, nil
		}
	}
	return out, nil
}

// unsupportedUnique: only person_id and uw_email, each by itself, may have to be unique in People;
// a plan never has two records hold the same one, unless both did before. For submissions, nothing
// about whose they are may be. A table whose ID isn't unique by itself is unsupported too: the
// statements go by it.
func (c *Client) unsupportedUnique(ctx context.Context, table string) (bool, error) {
	id, keyed := submissionsTable.Key[0], false
	if strings.EqualFold(table, people) {
		id = "person_id"
	}
	list, err := c.Query(ctx, "PRAGMA index_list("+quoteName(table)+")")
	if err != nil {
		return false, err
	}
	for _, raw := range list[0].Results {
		var index struct {
			Name    string `json:"name"`
			Unique  int    `json:"unique"`
			Partial int    `json:"partial"`
		}
		if err := json.Unmarshal(raw, &index); err != nil {
			return false, err
		}
		if index.Unique == 0 {
			continue
		}
		info, err := c.Query(ctx, "PRAGMA index_xinfo("+quoteName(index.Name)+")")
		if err != nil {
			return false, err
		}
		columns := []string{}
		for _, raw := range info[0].Results {
			var column struct {
				Name *string `json:"name"` // nil: an expression, or the rowid
				Key  int     `json:"key"`  // 0: stored with the index, not part of the rule
			}
			if err := json.Unmarshal(raw, &column); err != nil {
				return false, err
			}
			if column.Key == 0 {
				continue
			}
			if column.Name == nil {
				return true, nil
			}
			columns = append(columns, strings.ToLower(*column.Name))
		}
		if index.Partial == 0 && len(columns) == 1 && columns[0] == id {
			keyed = true
		}
		if strings.EqualFold(table, people) {
			if len(columns) != 1 || columns[0] != "person_id" && columns[0] != "uw_email" {
				return true, nil
			}
		} else if index.Partial != 0 || slices.Contains(columns, "person_id") {
			return true, nil
		}
	}
	return !keyed, nil
}
