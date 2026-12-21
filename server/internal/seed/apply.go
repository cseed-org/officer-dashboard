package seed

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"officerdashboard/internal/accounting"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/fiscal"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
)

// now is the fixed clock that keeps the seed deterministic: 2026-10-30T12:00:00Z.
var now = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC).UnixMilli()

// SeedClock is the instant the seed treats as "now" (rows are stamped with it).
func SeedClock() time.Time { return time.UnixMilli(now).UTC() }

func ms(iso string) int64 {
	if len(iso) == 10 {
		iso += "T12:00:00-07:00"
	}
	t, err := luma.ParseInstant(iso)
	if err != nil {
		panic(fmt.Sprintf("seed: bad date %q", iso))
	}
	return t.UnixMilli()
}

// mulberry32 is the small deterministic PRNG the TypeScript seed used for guest lists.
func mulberry32(seed uint32) func() float64 {
	return func() float64 {
		seed += 0x6d2b79f5
		t := (seed ^ (seed >> 15)) * (1 | seed)
		t = (t + (t^(t>>7))*(61|t)) ^ t
		return float64(t^(t>>14)) / 4294967296
	}
}

var (
	firstNames = []string{"alex", "bailey", "casey", "devon", "emery", "finley", "gray", "harper", "indy", "jules", "kai", "logan", "morgan", "noor", "oakley", "parker", "quinn", "riley", "sage", "taylor"}
	lastNames  = []string{"kim", "nguyen", "patel", "garcia", "smith", "okafor", "muller", "tanaka", "silva", "cohen", "haddad", "ivanov"}
)

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

// insert adds a row unless one with this id exists. Not INSERT OR IGNORE: the integrity
// triggers (rightly) refuse any insert that collides with a posted entry, closed period or
// audit row, and a plain guarded insert never reaches them.
func insert(ctx context.Context, w *store.Queries, table, cols string, vals ...any) error {
	n := strings.Count(cols, ",") + 1
	marks := strings.TrimSuffix(strings.Repeat("?,", n), ",")
	args := append(append([]any{}, vals...), vals[0])
	return w.Exec(ctx, fmt.Sprintf("INSERT INTO %s (%s) SELECT %s WHERE NOT EXISTS (SELECT 1 FROM %s WHERE id = ?)", table, cols, marks, table), args...)
}

// Apply loads the sample data. It is idempotent: running it twice changes nothing.
func Apply(ctx context.Context, db *store.DB) error {
	return db.Write(ctx, func(w *store.Queries) error { return apply(ctx, w) })
}

func apply(ctx context.Context, w *store.Queries) error {
	for _, u := range Users {
		if err := insert(ctx, w, "users", "id, discord_id, name, role, title, email, active, created_at, updated_at",
			u.ID, u.DiscordID, u.Name, u.Role, u.Title, u.Email, 1, now, now); err != nil {
			return err
		}
	}
	// Demo and e2e accounts are past the first-login flow; a real deployment's accounts are not.
	for _, u := range Users {
		if err := w.Exec(ctx, `UPDATE users SET onboarding_version=? WHERE id=?`, store.OnboardingVersion, u.ID); err != nil {
			return err
		}
	}
	if err := w.Exec(ctx, `UPDATE users SET is_owner=1 WHERE id='user-leadership' AND NOT EXISTS(SELECT 1 FROM users WHERE is_owner=1)`); err != nil {
		return err
	}
	// The sample club has chosen No Luma; a new install with no choice runs Luma Free.
	if err := w.Exec(ctx, `UPDATE luma_settings SET updated_at=? WHERE id=1 AND updated_at IS NULL`, now); err != nil {
		return err
	}
	// The sample organization has a Design team and a separate Coordination team for
	// delegated permissions. New installs have no preset teams.
	for _, team := range []struct{ id, name string }{
		{"team-operations", "Operations"}, {"team-events", "Events"}, {"team-build", "Build"},
		{"team-design", "Design"}, {"team-coordination", "Coordination"},
	} {
		if err := insert(ctx, w, "subteams", "id,name", team.id, team.name); err != nil {
			return err
		}
	}
	if err := w.SetTeamPermission(ctx, "team-design", auth.HandlesDesign, true); err != nil {
		return err
	}
	for _, permission := range []auth.Permission{
		auth.InviteOfficers, auth.EditOfficers, auth.DeactivateAccounts, auth.OrganizationSettings,
		auth.ApprovePurchases, auth.ManageLaunchpad, auth.AuditLogAndTokens, auth.ApproveSignInChanges,
	} {
		if err := w.SetTeamPermission(ctx, "team-coordination", permission, true); err != nil {
			return err
		}
	}
	// The sample organization is already set up; only a real new install goes through setup.
	if err := w.Exec(ctx, `UPDATE club_settings SET org_name='CSEED' WHERE id=1 AND org_name=''`); err != nil {
		return err
	}
	if err := w.Exec(ctx, `UPDATE club_settings SET org_setup_completed_at=? WHERE id=1 AND org_setup_completed_at IS NULL`, now); err != nil {
		return err
	}
	if err := w.Exec(ctx, `UPDATE club_settings SET org_setup_step='done' WHERE id=1`); err != nil {
		return err
	}
	for i, u := range Users {
		teams := []string{"team-operations"}
		switch u.ID {
		case "user-director":
			teams = append(teams, "team-coordination")
		case "user-priya":
			teams = []string{"team-events"}
		case "user-ava":
			// One sample officer is on two teams.
			teams = []string{"team-build", "team-events"}
		case "user-riley":
			teams = []string{"team-design"}
		}
		if _, err := w.ProfileByUser(ctx, u.ID); err == nil {
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := w.Exec(ctx, `INSERT INTO officer_profiles(user_id,phone,birthday,title,start_term) VALUES(?,?,?,?,?)`, u.ID, fmt.Sprintf("+120655501%02d", i), "01-15", u.Title, "Fall 2026"); err != nil {
			return err
		}
		// The sample people have a personal email and no school email, so none of them has a
		// sign-in email. People with Approve sign-in changes see who still needs one.
		if strings.Contains(u.Email, "@") {
			if err := w.Exec(ctx, `UPDATE users SET personal_email=lower(trim(?)) WHERE id=? AND personal_email IS NULL`, u.Email, u.ID); err != nil {
				return err
			}
		}
		if err := w.SetUserSubteams(ctx, u.ID, teams); err != nil {
			return err
		}
	}
	for _, a := range Accounts {
		if err := insert(ctx, w, "accounts", "id, code, name, type, normal_balance, restriction, form990_part, form990_line, form990_label, budgetable, active, description, created_at",
			AccountID(a.Code), a.Code, a.Name, a.Type, a.Normal, nullable(a.Restriction), nullable(a.Part), nullable(a.Line), nullable(a.Label), b2i(a.Budgetable), 1, nullable(a.Description), now); err != nil {
			return err
		}
	}
	for _, d := range Donors {
		if err := insert(ctx, w, "donors", "id, name, type, email, created_at", d.ID, d.Name, d.Type, nullable(d.Email), now); err != nil {
			return err
		}
	}
	for _, f := range Funds {
		if err := insert(ctx, w, "funds", "id, code, name, kind, restriction, purpose, donor_id, start_date, end_date, amount_awarded_cents, active, created_at",
			f.ID, f.Code, f.Name, f.Kind, f.Restriction, nullable(f.Purpose), nullable(f.DonorID), nullable(f.Start), nullable(f.End), nullInt(f.AwardedCents), 1, now); err != nil {
			return err
		}
	}
	for ei, e := range Events {
		if err := insert(ctx, w, "events", "id, luma_id, name, starts_at, ends_at, location, url, host_user_id, host_subteam_id, created_at, updated_at, starts_at_ms",
			e.ID, e.LumaID, e.Name, e.StartsAt, e.EndsAt, e.Location, "https://lu.ma/"+e.LumaID, e.Host, "team-events", now, now, ms(e.StartsAt)); err != nil {
			return err
		}
		// Every event needs a host team (D-48).
		if err := w.Exec(ctx, `INSERT INTO event_host_teams(event_id, subteam_id, position) SELECT ?, 'team-events', 0 WHERE NOT EXISTS (SELECT 1 FROM event_host_teams WHERE event_id = ?)`, e.ID, e.ID); err != nil {
			return err
		}
		if err := w.Exec(ctx, `INSERT INTO event_host_officers(event_id, user_id, position) SELECT ?, ?, 0 WHERE NOT EXISTS (SELECT 1 FROM event_host_officers WHERE event_id = ?)`, e.ID, e.Host, e.ID); err != nil {
			return err
		}
		rand := mulberry32(uint32(ei + 1))
		start := ms(e.StartsAt)
		checkedIn := int(math.Round(float64(e.Registered) * e.CheckInPct))
		reflected := int(math.Round(float64(checkedIn) * e.ReflectionPct))
		for g := 0; g < e.Registered; g++ {
			first := firstNames[g%len(firstNames)]
			last := lastNames[(g/len(firstNames)+ei)%len(lastNames)]
			email := fmt.Sprintf("%s.%s%d@example.edu", first, last, g)
			registeredAt := start - int64(math.Floor(rand()*14*86_400_000)) - 3_600_000
			isIn := g < checkedIn
			var checkedAt any
			if isIn {
				checkedAt = start + int64(math.Floor(rand()*45*60_000))
			}
			// The seed has no members, so every guest is an attendee (migration 0058).
			if err := w.Exec(ctx, `INSERT INTO attendees(id, email, name, first_seen_at, created_at) VALUES(?,?,?,?,?)
				ON CONFLICT(email) DO UPDATE SET first_seen_at = min(first_seen_at, excluded.first_seen_at)`,
				"attendee-"+email, email, title(first)+" "+title(last), registeredAt, now); err != nil {
				return err
			}
			if err := insert(ctx, w, "event_guests", "id, event_id, email, name, luma_guest_id, approval_status, registered_at, checked_in_at, created_at, attendee_id, source",
				fmt.Sprintf("%s-g%d", e.ID, g), e.ID, email, title(first)+" "+title(last), fmt.Sprintf("gst-%s-%d", e.LumaID, g), "approved", registeredAt, checkedAt, now, "attendee-"+email, store.SourceCSV); err != nil {
				return err
			}
			if isIn && g < reflected {
				submitted := start + 86_400_000 + int64(math.Floor(rand()*3*86_400_000))
				rating := 3 + int64(math.Floor(rand()*3))
				if err := insert(ctx, w, "reflections", "id, event_id, email, submitted_at, rating, created_at",
					fmt.Sprintf("%s-r%d", e.ID, g), e.ID, email, submitted, rating, now); err != nil {
					return err
				}
			}
		}
	}
	for _, r := range Requests {
		total := r.Quantity*r.UnitCostCents + r.TaxShipCents
		var submitted, decided any
		created := now
		if r.SubmittedAt != "" {
			submitted = ms(r.SubmittedAt)
			created = ms(r.SubmittedAt) - 3_600_000
		}
		if r.DecidedAt != "" {
			decided = ms(r.DecidedAt)
		}
		if err := insert(ctx, w, "purchase_requests", "id, number, requester_id, type, title, vendor, item_url, quantity, unit_cost_cents, tax_ship_cents, total_cents, expense_account_id, fund_id, event_id, functional_class, justification, needed_by, status, submitted_at, decided_at, created_at, updated_at",
			r.ID, r.Number, r.Requester, r.Type, r.Title, r.Vendor, nullable(r.ItemURL), r.Quantity, r.UnitCostCents, r.TaxShipCents, total, AccountID(r.Account), r.Fund, nullable(r.Event), r.FunctionalClass, r.Justification, nullable(RequestNeededBy[r.ID]), r.Status, submitted, decided, created, now); err != nil {
			return err
		}
		if r.Decision != nil && r.DecidedAt != "" {
			if err := insert(ctx, w, "approvals", "id, request_id, director_id, decision, comment, created_at",
				r.ID+"-decision", r.ID, "user-director", r.Decision.Decision, r.Decision.Comment, ms(r.DecidedAt)); err != nil {
				return err
			}
		}
		if r.Type == "club_purchase" && (r.Status == "approved" || r.Status == "fulfilling" || r.Status == "fulfilled") {
			status, attempts := "queued", 0
			if r.Status == "fulfilled" {
				status, attempts = "done", 1
			}
			if err := insert(ctx, w, "fulfillment_jobs", "id, request_id, status, attempts, created_at, updated_at",
				r.ID+"-job", r.ID, status, attempts, now, now); err != nil {
				return err
			}
		}
	}
	for _, b := range Budgets {
		fund := "all"
		if b.Fund != "" {
			fund = b.Fund
		}
		if err := insert(ctx, w, "budgets", "id, fiscal_year, account_id, fund_id, amount_cents, notes, created_at, updated_at",
			fmt.Sprintf("budget-%d-%s-%s", FiscalYear, b.Account, fund), FiscalYear, AccountID(b.Account), nullable(b.Fund), b.AmountCents, b.Notes, now, now); err != nil {
			return err
		}
	}
	// Journal: draft → lines (only while draft) → post (only while draft).
	for _, e := range Journal {
		if err := insert(ctx, w, "journal_entries", "id, entry_date, memo, status, source, purchase_request_id, created_by, created_at",
			e.ID, e.Date, e.Memo, "draft", e.Source, nullable(e.Request), "user-director", now); err != nil {
			return err
		}
		for i, l := range e.Lines {
			id := fmt.Sprintf("%s-%d", e.ID, i+1)
			if err := w.Exec(ctx, `INSERT INTO journal_lines (id, entry_id, line_no, account_id, fund_id, functional_class, debit_cents, credit_cents, memo)
				SELECT ?, ?, ?, ?, ?, ?, ?, ?, NULL
				WHERE (SELECT status FROM journal_entries WHERE id = ?) = 'draft' AND NOT EXISTS (SELECT 1 FROM journal_lines WHERE id = ?)`,
				id, e.ID, i+1, AccountID(l.Account), l.Fund, nullable(l.FC), l.Debit, l.Credit, e.ID, id); err != nil {
				return err
			}
		}
		if err := w.Exec(ctx, `UPDATE journal_entries SET status = 'posted', posted_at = ?, posted_by = 'user-director' WHERE id = ? AND status = 'draft'`, now, e.ID); err != nil {
			return err
		}
	}
	for _, c := range Contributions {
		ob := accounting.ContributionObligations(c.AmountCents, c.QuidProQuo)
		if err := insert(ctx, w, "contributions", "id, donor_id, fund_id, received_date, kind, amount_cents, quid_pro_quo_cents, acknowledgment_required, journal_entry_id, created_at",
			c.ID, c.Donor, c.Fund, c.Date, c.Kind, c.AmountCents, c.QuidProQuo, b2i(ob.AcknowledgmentRequired), c.Entry, now); err != nil {
			return err
		}
	}
	// Monthly fiscal periods; July–September closed. Inserted after the journal so the
	// sample July–September entries could still post.
	for i, p := range fiscal.MonthlyPeriods(FiscalYear, fiscal.DefaultStartMonth) {
		status := "open"
		var closedAt, closedBy any
		if i < 3 {
			status, closedAt, closedBy = "closed", now, "user-director"
		}
		if err := insert(ctx, w, "fiscal_periods", "id, fiscal_year, name, start_date, end_date, status, closed_at, closed_by, created_at",
			"period-"+p.StartDate[:7], FiscalYear, p.Name, p.StartDate, p.EndDate, status, closedAt, closedBy, now); err != nil {
			return err
		}
	}
	for i, d := range DesignRequests {
		at := now + int64(i)*60_000
		if err := insert(ctx, w, "design_requests", "id, title, type, formats, due_date, urgency, brief, refs, event_id, program, stage, requester_id, assignee_id, created_at, updated_at",
			d.ID, d.Title, d.Type, d.Formats, nullable(d.Due), d.Urgency, d.Brief, "", nullable(d.Event), nullable(d.Program), d.Stage, d.Requester, nullable(d.Assignee), at, at); err != nil {
			return err
		}
	}
	if err := insert(ctx, w, "design_request_comments", "id, request_id, author_id, body, created_at",
		"design-comment-1", "design-kickoff-recap", "user-riley", "Draft is up. Ready for your review.", now+300_000); err != nil {
		return err
	}
	return seedBuildspace(ctx, w)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// HasRealData reports whether the database holds rows the seed did not create: a user or a
// journal entry whose id isn't one of the fixtures. Seeding such a database (a live one)
// would post immutable sample entries and close real fiscal months for good.
func HasRealData(ctx context.Context, db *store.DB) (bool, error) {
	check := func(table string, ids []string) (bool, error) {
		args := make([]any, len(ids))
		marks := make([]string, len(ids))
		for i, id := range ids {
			args[i], marks[i] = id, "?"
		}
		var n int
		err := db.R.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE id NOT IN (`+strings.Join(marks, ",")+`)`, args...).Scan(&n)
		return n > 0, err
	}
	users := make([]string, len(Users))
	for i, u := range Users {
		users[i] = u.ID
	}
	if real, err := check("users", users); err != nil || real {
		return real, err
	}
	entries := make([]string, len(Journal))
	for i, e := range Journal {
		entries[i] = e.ID
	}
	return check("journal_entries", entries)
}
