package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"officerdashboard/internal/accounting"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/cfsync"
	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

func (c *Ctx) memberFilter() (store.MemberFilter, error) {
	f := store.MemberFilter{}
	err := c.query(func(r *validate.Reader) {
		f.Search = r.Str("q", validate.S{Trim: true, Max: 200}).V
		f.Campus = r.Str("campus", validate.S{Max: 100}).V
		f.GradYear = r.Str("gradYear", validate.S{Max: 20}).V
		f.Officer = r.Str("officer", validate.S{Enum: []string{"yes", "no"}}).V
		f.Removed = r.Str("removed", validate.S{Enum: []string{"yes"}}).V == "yes"
		f.MembersOnly = r.Str("rows", validate.S{Enum: []string{"members"}}).V != ""
		f.Limit = int(r.Int("limit", validate.I{Min: validate.Lo(1), Max: validate.Lo(200), HasDef: true, Def: 50}).V)
		f.Offset = int(r.Int("offset", validate.I{Min: validate.Lo(0), Max: validate.Lo(1000000), HasDef: true, Def: 0}).V)
	})
	return f, err
}
func (c *Ctx) membersList() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	f, err := c.memberFilter()
	if err != nil {
		return err
	}
	if f.Removed {
		if err := c.canSeeRemoved(); err != nil {
			return err
		}
	}
	tx, err := c.S.db.R.BeginTx(c.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := store.On(tx)
	officers, err := c.withCurrentOfficers(c.Context(), q, &f)
	if err != nil {
		return err
	}
	// The directory is the officer-only rows (no member row shares their email) followed by the
	// mirror rows, paged together: offset and total count both. Display only.
	extras := officerOnlyRows(officers, f)
	if f.Removed || f.MembersOnly {
		extras = []MemberOfficerDTO{}
	}
	e := len(extras)
	page := []MemberOfficerDTO{}
	if f.Offset < e {
		page = extras[f.Offset:min(e, f.Offset+f.Limit)]
	}
	mf := f
	mf.Offset = max(0, f.Offset-e)
	mf.Limit = f.Limit - len(page)
	items := []cloudflare.Person{}
	var total int
	removals, past := []MemberRemovalDTO{}, []PastRemovalDTO{}
	if f.Removed {
		if items, removals, total, err = c.removedMembersPage(c.Context(), q, f); err != nil {
			return err
		}
		if past, err = c.pastRemovals(c.Context(), q, f); err != nil {
			return err
		}
	} else if mf.Limit > 0 {
		if items, total, err = q.Members(c.Context(), mf); err != nil {
			return err
		}
	} else {
		mf.Limit = 1
		if _, total, err = q.Members(c.Context(), mf); err != nil {
			return err
		}
	}
	facets, err := q.MemberFacets(c.Context())
	if err != nil {
		return err
	}
	alums, err := c.potentialAlums(c.Context(), q)
	if err != nil {
		return err
	}
	unfinished, err := c.unfinishedRemovals(c.Context(), q)
	if err != nil {
		return err
	}
	stuck, err := c.stuckMerges(c.Context(), q)
	if err != nil {
		return err
	}
	last, msg, err := q.SyncStatus(c.Context(), "members")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	for i := range items {
		items[i].Demographics = nil
	}
	// Paging past the first page is how a bulk copy of the member list happens; leave a trace.
	if f.Offset > 0 {
		if err := c.S.db.Write(c.Context(), func(w *store.Queries) error {
			return c.audit(c.Context(), w, "members.paged", "members", "", nil, map[string]any{"offset": f.Offset, "limit": f.Limit, "returned": len(items) + len(page), "filters": auditFilters(f)})
		}); err != nil {
			return err
		}
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, 200, map[string]any{"items": items, "total": total + e, "limit": f.Limit, "offset": f.Offset, "connected": c.S.cfg.Cloudflare.Client.D1Connected(), "lastSync": last, "syncError": msg, "facets": facets, "officers": officers, "officerRows": page, "removals": removals, "pastRemovals": past, "unfinishedRemovals": unfinished, "stuckMerges": stuck, "potentialAlums": alums})
	return nil
}

// auditFilters is what the audit log keeps of a member search. The text itself stays out: it is
// usually someone's name or email, and Delete can't blank an entry about the whole directory.
func auditFilters(f store.MemberFilter) map[string]any {
	return map[string]any{"searched": f.Search != "", "campus": f.Campus, "gradYear": f.GradYear, "officer": f.Officer, "removed": f.Removed}
}

// MemberOfficerDTO is an active officer shown in the Members list. MemberID is the member they are
// (store.MatchOfficer); that row gets the badge instead of a second line, and several officers may
// have the same one. Display only: nothing is written to member records.
type MemberOfficerDTO struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Title *string `json:"title"`
	// Subteams are the names of the officer's teams.
	Subteams []string `json:"subteams"`
	Email    string   `json:"email"`
	MemberID *string  `json:"memberId"`
	IsOwner  bool     `json:"isOwner"`
	// find is what a search looks in: the name, the email shown, and those the viewer sees in Officers.
	find string
}

// officerOnlyRows are active officers with no member row, narrowed by the same filters the
// member rows get (member-only fields such as campus or grad year exclude them).
func officerOnlyRows(all []MemberOfficerDTO, f store.MemberFilter) []MemberOfficerDTO {
	out := []MemberOfficerDTO{}
	if f.Campus != "" || f.GradYear != "" || f.Officer == "no" {
		return out
	}
	for _, o := range all {
		if o.MemberID != nil {
			continue
		}
		if f.Search != "" && !o.found(f.Search) {
			continue
		}
		out = append(out, o)
	}
	return out
}

func (o MemberOfficerDTO) found(search string) bool {
	return strings.Contains(o.find, store.Fold(search))
}

// withCurrentOfficers lists the active officers and adds the member rows they match to
// f.CurrentOfficerIDs, so the officer=yes|no filter means the same in the list and export. Those a
// search finds by the officer's own name or email go in f.FoundOfficerIDs.
func (c *Ctx) withCurrentOfficers(ctx context.Context, q *store.Queries, f *store.MemberFilter) ([]MemberOfficerDTO, error) {
	officers, err := c.memberOfficers(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, o := range officers {
		if o.MemberID != nil {
			f.CurrentOfficerIDs = append(f.CurrentOfficerIDs, *o.MemberID)
			if f.Search != "" && o.found(f.Search) {
				f.FoundOfficerIDs = append(f.FoundOfficerIDs, *o.MemberID)
			}
		}
	}
	return officers, nil
}

func (c *Ctx) memberOfficers(ctx context.Context, q *store.Queries) ([]MemberOfficerDTO, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	profiles, err := q.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	people, err := loadPeople(ctx, q)
	if err != nil {
		return nil, err
	}
	matches, err := c.officerMatches(ctx, q, users)
	if err != nil {
		return nil, err
	}
	out := []MemberOfficerDTO{}
	for i := range users {
		u := &users[i]
		if !u.Active {
			continue
		}
		o := MemberOfficerDTO{ID: u.ID, Name: u.Name, Title: u.Title, IsOwner: u.IsOwner, Subteams: []string{}}
		emails := []string{}
		if p, ok := profiles[u.ID]; ok {
			for _, t := range people.teams(p.SubteamIDs) {
				o.Subteams = append(o.Subteams, t.Name)
			}
			emails = append(emails, deref(u.SchoolEmail), deref(u.PersonalEmail))
			if p.Title != nil && o.Title == nil {
				o.Title = p.Title
			}
		}
		emails = append(emails, deref(u.Email))
		for _, e := range emails {
			if e = strings.TrimSpace(e); e == "" {
				continue
			}
			if o.Email == "" {
				o.Email = e
			}
		}
		o.find = o.Name + " " + o.Email
		if _, ok := profiles[u.ID]; ok || c.has(auth.EditOfficers) { // as officerDTO
			o.find += " " + deref(u.SchoolEmail) + " " + deref(u.PersonalEmail)
		}
		o.find = store.Fold(o.find)
		if m := matches[u.ID]; m.MemberID != "" {
			o.MemberID = &m.MemberID
		}
		out = append(out, o)
	}
	return out, nil
}
func (c *Ctx) memberDetail() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	q := c.S.db.Read()
	t, err := c.S.loadMemberTarget(c.Context(), q, c.R.PathValue("id"))
	if err != nil {
		return err
	}
	if t.status != nil && c.canSeeRemoved() != nil {
		// Everyone else sees only the directory: nothing once a removal is confirmed.
		t.status = nil
		if t.person, err = q.Member(c.Context(), t.person.ID); err != nil {
			return err
		}
	}
	removal, alum, accounts, err := c.memberAdminDetail(c.Context(), q, t)
	if err != nil {
		return err
	}
	linked, err := c.onlyLinked(c.Context(), q, t.person.ID, accounts)
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	t.person.Demographics = nil
	writeJSON(c.W, 200, map[string]any{"member": t.person, "removal": removal, "potentialAlum": alum, "accounts": accounts, "linkedAccounts": linked})
	return nil
}
func (c *Ctx) cloudflareSync() error {
	u, err := c.can(auth.EditOfficers)
	if err != nil {
		return err
	}
	if err = c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.EditOfficers); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "cloudflare.sync_requested", "cloudflare", "", nil, nil)
	}); err != nil {
		return err
	}
	syncCtx, cancel := context.WithTimeout(c.Context(), 45*time.Second)
	defer cancel()
	err = c.S.cfg.Cloudflare.Run(syncCtx, &u.ID)
	if errors.Is(err, cfsync.ErrBusy) {
		return fail(409, "conflict", "A sync or member update is already running")
	}
	if err != nil {
		return fail(502, "internal", "Some Cloudflare sources could not sync. Previous data is retained; check each widget for status.")
	}
	writeJSON(c.W, 200, map[string]any{"ok": true, "connected": c.S.cfg.Cloudflare.Client.D1Connected()})
	return nil
}

// editedMajor is what an edit of the major saves. The stored text sent back as it was is no edit.
func editedMajor(r *validate.Reader, typed string, stored *string) string {
	if typed == strings.TrimSpace(deref(stored)) {
		return typed
	}
	tidy := strings.Join(cloudflare.Majors(typed), ", ")
	if utf8.RuneCountInString(tidy) > 254 {
		r.Issues.Add("major", "Too long: at most 254 characters, with a comma and a space between majors")
	}
	return tidy
}

func (c *Ctx) memberUpdate() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	svc := c.S.cfg.Cloudflare
	if !svc.Client.D1Connected() {
		return fail(503, "internal", "Cloudflare D1 is not connected")
	}
	if !svc.Lock() {
		return fail(409, "conflict", "A sync or member update is already running")
	}
	defer svc.Unlock()
	id := c.R.PathValue("id")
	if err := c.mergeSettled(id); err != nil {
		return err
	}
	before, err := c.S.db.Read().Member(c.Context(), id)
	if err != nil {
		return err
	}
	before.Demographics = nil
	columns := []string{}
	params := []any{}
	changes := map[string]any{}
	note := ""
	err = c.jsonBody(func(r *validate.Reader) {
		note = r.Str("auditNote", validate.S{Req: true, Trim: true, Min: 1, Max: 2000}).V
		for _, key := range []string{"first_name", "last_name", "preferred_name", "uw_email", "cs_email", "personal_email", "major", "grad_year", "campus", "pronouns"} {
			required := key == "first_name" || key == "last_name"
			f := r.Str(key, validate.S{Trim: true, Max: 254, Null: !required})
			if !f.Set {
				continue
			}
			if required && (f.Null || f.V == "") {
				r.Issues.Add(key, "Name is required")
				continue
			}
			if key == "major" {
				f.V = editedMajor(r, f.V, before.Major)
			}
			var value any = f.V
			if !required && (f.Null || f.V == "") {
				value = nil
			}
			if strings.HasSuffix(key, "email") && value != nil {
				a, e := mail.ParseAddress(f.V)
				if e != nil || a.Address != f.V {
					r.Issues.Add(key, "Enter a valid email address")
				} else {
					domain := ""
					if key == "uw_email" {
						domain = "@uw.edu"
					}
					if key == "cs_email" {
						domain = "@cs.washington.edu"
					}
					if domain != "" && !strings.HasSuffix(strings.ToLower(f.V), domain) {
						r.Issues.Add(key, "Email must end in "+domain)
					}
				}
			}
			if value == nil {
				columns = append(columns, key+"=NULL")
			} else {
				columns = append(columns, key+"=?")
				params = append(params, value)
			}
			changes[key] = value
		}
		for _, key := range []string{"join_date", "has_been_cseed_officer", "person_id", "agreed_to_membership_agreement", "demographics"} {
			if r.Str(key, validate.S{Null: true}).Set {
				r.Issues.Add(key, "This field is read-only")
			}
		}
		if len(columns) == 0 {
			r.Issues.AddForm("Change at least one editable field")
		}
	})
	if err != nil {
		return err
	}
	// Recheck active role and commit intent before making the external mutation.
	operation := auth.UUID()
	err = c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.EditOfficers); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "member.update_requested", "member", id, before, map[string]any{"operation": operation, "auditNote": note, "changes": changes})
	})
	if err != nil {
		return err
	}
	params = append(params, id)
	result, remoteErr := svc.Client.Query(c.Context(), "UPDATE People SET "+strings.Join(columns, ",")+" WHERE person_id=? RETURNING *", params...)
	var after cloudflare.Person
	if remoteErr == nil {
		if len(result[0].Results) != 1 {
			remoteErr = errors.New("D1 member no longer exists")
		} else {
			remoteErr = json.Unmarshal(result[0].Results[0], &after)
		}
	}
	action := "member.updated"
	if remoteErr != nil {
		action = "member.update_unconfirmed"
		if errors.Is(remoteErr, cloudflare.ErrRejected) {
			action = "member.update_failed"
		}
	}
	var auditMember any
	if remoteErr == nil {
		auditPerson := after
		auditPerson.Demographics = nil
		auditMember = auditPerson
	}
	// Finish the audit even if the caller disconnected after D1 committed.
	ctx := c.R.Context()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var change memberChange
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		if remoteErr == nil {
			if e := q.SaveMember(ctx, after); e != nil {
				return e
			}
			if e := q.UpdateKeptMember(ctx, id, result[0].Results[0], slices.Collect(maps.Keys(changes))); e != nil {
				return e
			}
			var e error
			if change, e = c.memberChanged(ctx, q, before, after); e != nil {
				return e
			}
		}
		return c.audit(ctx, q, action, "member", id, before, map[string]any{"operation": operation, "auditNote": note, "changes": changes, "member": auditMember})
	})
	if err != nil {
		return fail(502, "internal", "D1 may have saved the change. Sync before retrying; the audit intent was recorded.")
	}
	if errors.Is(remoteErr, cloudflare.ErrRejected) {
		return fail(502, "internal", "Cloudflare D1 rejected the update. Nothing was saved; check the values and D1 edit permission.")
	}
	if remoteErr != nil {
		return fail(502, "internal", "D1 did not confirm the update. Your edits are kept. Sync before retrying.")
	}
	after.Demographics = nil
	writeJSON(c.W, 200, map[string]any{"member": after, "eventsMoved": change.moved, "eventsKept": change.kept, "emailsShared": change.shared})
	return nil
}

func (c *Ctx) membersExport() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	f, err := c.memberFilter()
	if err != nil {
		return err
	}
	if f.Removed {
		return badRequest("Removed members are not exported")
	}
	// One read transaction gives a consistent export while daily sync replaces the mirror.
	tx, err := c.S.db.R.BeginTx(c.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := store.On(tx)
	// The same officer filter as the directory (an active officer's mirrored member row
	// counts as an officer); the CSV still holds only real member rows.
	if _, err := c.withCurrentOfficers(c.Context(), q, &f); err != nil {
		return err
	}
	if c.R.URL.Query().Get("limit") == "" {
		f.Limit = -1 // the whole list, not the directory's default page
	}
	items, _, err := q.Members(c.Context(), f)
	if err != nil {
		return err
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	discord, err := q.MemberDiscord(c.Context(), ids...)
	if err != nil {
		return err
	}
	if err = c.S.db.Write(c.Context(), func(q *store.Queries) error {
		return c.audit(c.Context(), q, "members.exported", "members", "", nil, map[string]any{"count": len(items), "filters": auditFilters(f)})
	}); err != nil {
		return err
	}
	rows := [][]string{{"Person ID", "First name", "Last name", "Preferred name", "UW email", "CS email", "Personal email", "Major", "Graduation year", "Campus", "Join date", "Has been officer", "Discord username", "Discord ID"}}
	for _, p := range items {
		row := []string{p.ID, p.FirstName, p.LastName, deref(p.PreferredName), deref(p.UWEmail), deref(p.CSEmail), deref(p.PersonalEmail), deref(p.Major), deref(p.GradYear), deref(p.Campus), p.JoinDate, fmt.Sprint(p.HasBeenOfficer == 1)}
		names, numbers := []string{}, []string{}
		for _, a := range discord[p.ID] {
			names, numbers = append(names, a.Username), append(numbers, a.ID)
		}
		row = append(row, strings.Join(names, ", "), strings.Join(numbers, ", "))
		for i := range row {
			row[i] = accounting.CSVCell(row[i]) // neutralizes spreadsheet formulas
		}
		if id := &row[len(row)-1]; *id != "" {
			*id = "'" + *id // text: a spreadsheet rounds a number this long
		}
		rows = append(rows, row)
	}
	var body bytes.Buffer
	w := csv.NewWriter(&body)
	w.UseCRLF = true
	if err = w.WriteAll(rows); err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", "text/csv; charset=utf-8")
	c.W.Header().Set("Content-Disposition", `attachment; filename="cseed-members.csv"`)
	c.W.Header().Set("Cache-Control", "no-store")
	c.W.WriteHeader(http.StatusOK)
	_, _ = c.W.Write(body.Bytes())
	return nil
}
func (c *Ctx) cloudflareWidgets() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	out := []map[string]any{}
	for _, kind := range []string{"web-analytics", "traffic-security", "performance", "workers-d1", "member-signups"} {
		source := kind
		connected := c.S.cfg.Cloudflare.Client.AnalyticsConnectedFor(kind)
		if kind == "member-signups" {
			source = "members"
			connected = c.S.cfg.Cloudflare.Client.D1Connected()
		}
		last, msg, err := c.S.db.Read().SyncStatus(c.Context(), source)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		var data any
		if connected && last != nil {
			if kind == "member-signups" {
				q := c.S.db.Read()
				counts, e := q.MemberSignupCounts(c.Context(), time.UnixMilli(*last).In(c.S.clubLocation(c.Context(), q)))
				if e != nil {
					return e
				}
				data = counts
			} else {
				raw, e := c.S.db.Read().Snapshot(c.Context(), kind)
				if e != nil && !errors.Is(e, store.ErrNotFound) {
					return e
				}
				if e == nil {
					data = raw
				}
			}
		}
		out = append(out, map[string]any{"id": kind, "connected": connected, "lastSync": last, "error": msg, "data": data})
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, http.StatusOK, map[string]any{"widgets": out})
	return nil
}
