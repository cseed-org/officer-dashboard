package cloudflare

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// conflictClause: a UNIQUE … ON CONFLICT REPLACE would delete another member without a word.
var conflictClause = regexp.MustCompile(`(?i)\bCONFLICT\b`)

// MergeStructure is Structure for merging two members, which also updates rows. Blocked then also
// covers what an update could set off: a trigger, a foreign key that changes rows by itself, or a
// unique rule that the order of a MergePlan wasn't made for.
func (c *Client) MergeStructure(ctx context.Context) (Structure, error) {
	s, err := c.schema(ctx)
	if err != nil {
		return Structure{}, err
	}
	out, err := c.structureOf(ctx, s)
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
// about whose they are may be.
func (c *Client) unsupportedUnique(ctx context.Context, table string) (bool, error) {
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
		if strings.EqualFold(table, people) {
			if len(columns) != 1 || columns[0] != "person_id" && columns[0] != "uw_email" {
				return true, nil
			}
		} else if index.Partial != 0 || slices.Contains(columns, "person_id") {
			return true, nil
		}
	}
	return false, nil
}
