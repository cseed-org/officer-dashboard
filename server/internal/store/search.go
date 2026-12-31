package store

import (
	"context"
	"database/sql"
	"strings"
)

// SearchHit is one raw search match. Which of A–C hold what depends on Kind:
//
//	event:   Primary=name, A=starts_at ("" when tentative), B=location, C=tentative "from|to" or ""
//	request: Primary=title, A=number, B=vendor, C=status
//	user:    Primary=name, A=title, C=email
//	account: Primary=name, A=code, B=type
//	contact: Primary=name, A=org, B=role, C=names of its types
//	meeting: Primary=title, A=status, Sort=when it started (ms)
type SearchHit struct {
	Kind    string
	ID      string
	Primary string
	A, B, C string
	// Score ranks the hit: 0 primary field starts with the query, 1 primary contains it,
	// 2 another field matches.
	Score int
	// Sort orders equal scores: newer first (ms), 0 when not applicable.
	Sort int64
}

// SearchScope says what one viewer may find beyond events, contacts and submitted
// requests. Each field follows the permission that guards the same records elsewhere;
// the caller decides them.
type SearchScope struct {
	// ViewerID is the person searching; their own drafts always match.
	ViewerID string
	// AllDrafts lets other officers' draft requests match (Approve purchases, as in the
	// request list).
	AllDrafts bool
	// People adds user accounts (Edit officers or Deactivate accounts, as GET /api/admin/users).
	People bool
	// Accounts adds chart-of-accounts rows (Approve purchases, as GET /api/finance/accounts).
	Accounts bool
	// Meetings adds the meeting notes that the viewer may read. Agents get none (docs/mcp.md).
	Meetings bool
}

// Search finds matches for a plain-text query across events, contacts and requests, plus
// users and accounts when the scope allows them. Matching is case-insensitive on names,
// numbers, vendors and emails using LIKE. FTS5 was measured against it and rejected: the
// tables hold hundreds of rows, and an FTS index would add triggers and a sync step to save
// microseconds. Each kind returns at most `limit` hits; the caller merges and trims.
// Drafts are private to their requester unless scope.AllDrafts.
func (q *Queries) Search(ctx context.Context, text string, limit int, scope SearchScope) ([]SearchHit, error) {
	needle := Fold(strings.TrimSpace(text))
	if needle == "" {
		return nil, nil
	}
	contains := "%" + likeEscape(needle) + "%"
	prefix := likeEscape(needle) + "%"
	draftsOf := scope.ViewerID
	if scope.AllDrafts {
		draftsOf = ""
	}
	score := func(primary string) int {
		p := Fold(primary)
		switch {
		case strings.HasPrefix(p, needle):
			return 0
		case strings.Contains(p, needle):
			return 1
		}
		return 2
	}
	var out []SearchHit

	if err := iter(q.q.QueryContext(ctx, `SELECT id, name, coalesce(starts_at, ''), coalesce(location, ''),
		CASE WHEN starts_at IS NULL THEN coalesce(tentative_from || '|' || tentative_to, '') ELSE '' END FROM events
		WHERE `+folded("name")+` LIKE ?1 ESCAPE '\' OR `+folded("coalesce(location, '')")+` LIKE ?1 ESCAPE '\' OR `+folded("coalesce(luma_id, '')")+` LIKE ?1 ESCAPE '\'
		ORDER BY `+rankSQL("name")+`, starts_at_ms DESC, id LIMIT ?2`, contains, limit, prefix)).each(func(rows *sql.Rows) error {
		var h SearchHit
		if err := rows.Scan(&h.ID, &h.Primary, &h.A, &h.B, &h.C); err != nil {
			return err
		}
		h.Kind, h.Score = "event", score(h.Primary)
		out = append(out, h)
		return nil
	}); err != nil {
		return nil, err
	}

	if err := iter(q.q.QueryContext(ctx, `SELECT id, title, number, vendor, status, created_at FROM purchase_requests
		WHERE (`+folded("number")+` LIKE ?1 ESCAPE '\' OR `+folded("title")+` LIKE ?1 ESCAPE '\' OR `+folded("vendor")+` LIKE ?1 ESCAPE '\')
		AND (?4 = '' OR status <> 'draft' OR requester_id = ?4)
		ORDER BY `+rankSQL("number", "title")+`, created_at DESC, id DESC LIMIT ?2`, contains, limit, prefix, draftsOf)).each(func(rows *sql.Rows) error {
		var h SearchHit
		var created Ms
		if err := rows.Scan(&h.ID, &h.Primary, &h.A, &h.B, &h.C, &created); err != nil {
			return err
		}
		h.Kind, h.Sort = "request", int64(created)
		h.Score = score(h.A) // requests are found by number first
		if h.Score == 2 {
			h.Score = score(h.Primary)
		}
		out = append(out, h)
		return nil
	}); err != nil {
		return nil, err
	}

	if err := iter(q.q.QueryContext(ctx, `SELECT id,name,org,role,COALESCE((SELECT group_concat(t.name,', ' ORDER BY t.position,t.id) FROM contact_type_links l JOIN contact_types t ON t.id=l.type_id WHERE l.contact_id=contacts.id),''),updated_at FROM contacts WHERE `+folded("name")+` LIKE ?1 ESCAPE '\' OR `+folded("org")+` LIKE ?1 ESCAPE '\' OR `+folded("role")+` LIKE ?1 ESCAPE '\' OR EXISTS (SELECT 1 FROM json_each(contacts.topics) WHERE `+folded("value")+` LIKE ?1 ESCAPE '\') OR `+folded("email")+` LIKE ?1 ESCAPE '\' ORDER BY `+rankSQL("name")+`, name LIMIT ?2`, contains, limit, prefix)).each(func(rows *sql.Rows) error {
		var h SearchHit
		if err := rows.Scan(&h.ID, &h.Primary, &h.A, &h.B, &h.C, &h.Sort); err != nil {
			return err
		}
		h.Kind = "contact"
		h.Score = score(h.Primary)
		out = append(out, h)
		return nil
	}); err != nil {
		return nil, err
	}

	if scope.Meetings {
		hits, err := q.searchMeetings(ctx, scope.ViewerID, contains, prefix, limit, score)
		if err != nil {
			return nil, err
		}
		out = append(out, hits...)
	}

	if scope.People {
		if err := iter(q.q.QueryContext(ctx, `SELECT id, name, coalesce(title, ''), coalesce(email, '') FROM users
			WHERE `+folded("name")+` LIKE ?1 ESCAPE '\' OR `+folded("coalesce(email, '')")+` LIKE ?1 ESCAPE '\' OR `+folded("coalesce(title, '')")+` LIKE ?1 ESCAPE '\'
			ORDER BY `+rankSQL("name")+`, name LIMIT ?2`, contains, limit, prefix)).each(func(rows *sql.Rows) error {
			var h SearchHit
			if err := rows.Scan(&h.ID, &h.Primary, &h.A, &h.C); err != nil {
				return err
			}
			h.Kind, h.Score = "user", score(h.Primary)
			out = append(out, h)
			return nil
		}); err != nil {
			return nil, err
		}
	}

	if !scope.Accounts {
		return out, nil
	}
	err := iter(q.q.QueryContext(ctx, `SELECT id, name, code, type FROM accounts
		WHERE `+folded("name")+` LIKE ?1 ESCAPE '\' OR `+folded("code")+` LIKE ?1 ESCAPE '\'
		ORDER BY `+rankSQL("code", "name")+`, code LIMIT ?2`, contains, limit, prefix)).each(func(rows *sql.Rows) error {
		var h SearchHit
		if err := rows.Scan(&h.ID, &h.Primary, &h.A, &h.B); err != nil {
			return err
		}
		h.Kind = "account"
		h.Score = score(h.A)
		if h.Score == 2 {
			h.Score = score(h.Primary)
		}
		out = append(out, h)
		return nil
	})
	return out, err
}

// rankSQL is the SQL form of Search's Go score, so each kind's LIMIT keeps its best
// matches rather than its newest or first-named ones: 0 when a ranked column starts with
// the query (?3), 1 when it contains it (?1), 2 otherwise. Columns are tried in order,
// like the Go side (requests by number before title, accounts by code before name).
func rankSQL(cols ...string) string {
	var b strings.Builder
	b.WriteString("CASE")
	for _, c := range cols {
		f := folded("coalesce(" + c + ", '')")
		b.WriteString(" WHEN " + f + ` LIKE ?3 ESCAPE '\' THEN 0 WHEN ` + f + ` LIKE ?1 ESCAPE '\' THEN 1`)
	}
	b.WriteString(" ELSE 2 END")
	return b.String()
}
