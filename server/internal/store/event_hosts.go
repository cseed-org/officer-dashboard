package store

import (
	"context"
	"encoding/json"
)

// EventHosts are an event's host teams and host officers, in the order they were picked.
// The lead (events.host_user_id) is one of the officers.
type EventHosts struct {
	Teams    []string
	Officers []string
}

// EventHostsFor returns the hosts of each event id ("" for every event).
func (q *Queries) EventHostsFor(ctx context.Context, ids []string) (map[string]*EventHosts, error) {
	out := map[string]*EventHosts{}
	get := func(id string) *EventHosts {
		h := out[id]
		if h == nil {
			h = &EventHosts{}
			out[id] = h
		}
		return h
	}
	raw, _ := json.Marshal(ids)
	for _, t := range []struct {
		sql string
		add func(h *EventHosts, v string)
	}{
		{`SELECT event_id, subteam_id FROM event_host_teams WHERE event_id IN (SELECT value FROM json_each(?)) ORDER BY event_id, position, subteam_id`,
			func(h *EventHosts, v string) { h.Teams = append(h.Teams, v) }},
		{`SELECT event_id, user_id FROM event_host_officers WHERE event_id IN (SELECT value FROM json_each(?)) ORDER BY event_id, position, user_id`,
			func(h *EventHosts, v string) { h.Officers = append(h.Officers, v) }},
	} {
		rows, err := q.q.QueryContext(ctx, t.sql, string(raw))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, v string
			if err := rows.Scan(&id, &v); err != nil {
				rows.Close()
				return nil, err
			}
			t.add(get(id), v)
		}
		if err := closeRows(rows); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SetEventHostTeams replaces an event's host teams, keeping their order.
func (q *Queries) SetEventHostTeams(ctx context.Context, eventID string, teams []string) error {
	return q.replaceHosts(ctx, `DELETE FROM event_host_teams WHERE event_id = ?`,
		`INSERT OR IGNORE INTO event_host_teams(event_id, subteam_id, position) VALUES (?,?,?)`, eventID, teams)
}

// SetEventHostOfficers replaces an event's host officers, keeping their order.
func (q *Queries) SetEventHostOfficers(ctx context.Context, eventID string, users []string) error {
	return q.replaceHosts(ctx, `DELETE FROM event_host_officers WHERE event_id = ?`,
		`INSERT OR IGNORE INTO event_host_officers(event_id, user_id, position) VALUES (?,?,?)`, eventID, users)
}

func (q *Queries) replaceHosts(ctx context.Context, del, ins, eventID string, ids []string) error {
	if _, err := q.q.ExecContext(ctx, del, eventID); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := q.q.ExecContext(ctx, ins, eventID, id, i); err != nil {
			return err
		}
	}
	return nil
}

// OfficerTeams maps each officer to their team ids.
func (q *Queries) OfficerTeams(ctx context.Context) (map[string][]string, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT user_id, subteam_id FROM officer_subteams ORDER BY user_id, subteam_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var u, t string
		if err := rows.Scan(&u, &t); err != nil {
			return nil, err
		}
		out[u] = append(out[u], t)
	}
	return out, rows.Err()
}
