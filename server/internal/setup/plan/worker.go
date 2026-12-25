package plan

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// internalTable reports whether a D1 table is SQLite's or Cloudflare's own, not the
// database's content: sqlite_sequence and friends, and D1's _cf_ tables.
func internalTable(name string) bool {
	return strings.HasPrefix(name, "sqlite_") || strings.HasPrefix(name, "_cf_")
}

// wranglerMigrations is the table Wrangler records applied migrations in
// (DEFAULT_MIGRATION_TABLE in packages/wrangler/src/d1/constants.ts, wrangler 4.168.0).
const wranglerMigrations = "d1_migrations"

// diffMigrations decides the backup database's schema line. Setup applies the Worker's
// migrations only to a database with no tables (the D1 list's num_tables is "Deprecated
// … no longer accurate and should not be relied upon", so only a query decides); a
// database that has tables is never altered.
func diffMigrations(d Desired, o Observed) Action { //nolint:gocognit // moved as it was from plan.go
	mig := &check{a: Action{ID: "d1.migrations", Resource: "D1 migrations", Name: d.D1Database}}
	t := o.D1Tables
	switch {
	case o.D1.Unknown != "":
		mig.unknownf("D1 database could not be read")
	case !o.D1.Found:
		mig.create = true
	case t.Unknown != "":
		mig.unknownf("%s", t.Unknown)
		mig.todof("check that the setup token has D1 Edit, then run setup again.")
		mig.todof("%s", keepDatabaseStep(d, o))
	case !t.Read:
		mig.unknownf("listing its tables needs a D1 query (a POST), which a dry run does not send; an apply lists them first and applies the Worker's migrations only if the database has no tables")
		mig.todof("nothing now: `scripts/setup apply` lists the tables in its preview, shows its plan and changes nothing until you confirm.")
		mig.info = true
	default:
		var have []string
		for _, n := range t.Names {
			if !internalTable(n) {
				have = append(have, n)
			}
		}
		sort.Strings(have)
		// SQLite's and D1's own triggers are not content either (review H-2 of #129).
		var triggers []string
		for _, n := range t.Triggers {
			if !internalTable(n) {
				triggers = append(triggers, n)
			}
		}
		if len(have) == 0 && len(triggers) == 0 {
			mig.create = true
			mig.notef("the database has no tables; setup applies the Worker's migrations and records them in %s as Wrangler does", wranglerMigrations)
			break
		}
		missing := func(want, got []string) []string {
			var out []string
			for _, w := range want {
				if !slices.Contains(got, w) {
					out = append(out, w)
				}
			}
			return out
		}
		// A migration applied only in part (a batch that stopped between statements) leaves
		// some of these out; only all of them is ok.
		var gaps []string
		missingTables := missing(d.D1Tables, have)
		if len(missingTables) > 0 {
			gaps = append(gaps, "tables "+list(missingTables))
		}
		if m := missing(d.D1Triggers, triggers); len(m) > 0 {
			gaps = append(gaps, "triggers "+list(m))
		}
		// A table or trigger of the right name but another shape (columns, types, keys,
		// checks) is not the Worker's either.
		var shapes, undefined []string
		for _, set := range []struct {
			kind  string
			names []string
			want  map[string]string
		}{{"table", have, d.D1TableDefs}, {"trigger", triggers, d.D1TriggerDefs}} {
			for _, name := range set.names {
				want, ok := set.want[name]
				got, has := t.Definitions[name]
				switch {
				case !ok:
				case !has || got == "":
					// D1 sent the row without its CREATE statement: not known, not wrong.
					undefined = append(undefined, set.kind+" "+name)
				case got != want:
					shapes = append(shapes, fmt.Sprintf("%s %s is defined as %q; the Worker's migration defines it as %q", set.kind, name, got, want))
				}
			}
		}
		if len(shapes) > 0 {
			gaps = append(gaps, "the Worker's shape ("+strings.Join(shapes, "; ")+")")
		}
		var extra []string
		for _, n := range have {
			if _, ok := d.D1TableDefs[n]; !ok && n != wranglerMigrations {
				extra = append(extra, n)
			}
		}
		if len(extra) > 0 {
			mig.notef("it also has tables the Worker does not use (%s); setup leaves them as they are", list(extra))
		}
		recorded := slices.Contains(have, wranglerMigrations)
		unreadRecord := false
		var pending []string
		switch {
		case !recorded:
		case t.AppliedUnknown != "":
			mig.unknownf("%s", t.AppliedUnknown)
			unreadRecord = true
		default:
			if pending = missing(d.D1Migrations, t.Applied); len(pending) > 0 {
				gaps = append(gaps, wranglerMigrations+" rows "+list(pending))
			}
		}
		if len(undefined) > 0 {
			mig.unknownf("D1 did not return the definition of %s, so setup cannot check their shape. Setup never alters a database that already has tables, so it cannot lose data",
				strings.Join(undefined, ", "))
		}
		if unreadRecord { // a record has no definition (review H-4 of #129)
			mig.unknownf("setup could not read Wrangler's %s record, so it cannot tell which migrations ran. Setup never alters a database that already has tables, so it cannot lose data",
				wranglerMigrations)
		}
		if len(gaps) > 0 {
			mig.driftf("found tables %s; expected the Worker's schema, but it lacks %s. Setup never alters a database that already has tables, so it cannot lose data",
				list(have), strings.Join(gaps, " and "))
		}
		if len(gaps) == 2 && len(undefined) == 0 && olderRevision(d, missingTables, pending) {
			mig.todof("apply the pending migrations (%s) with `npx wrangler d1 migrations apply %s --remote` (%s)", list(pending), d.D1Database, wranglerHere(o))
			break
		}
		if len(gaps) > 0 || len(undefined) > 0 || unreadRecord {
			mig.todof("%s", keepDatabaseStep(d, o))
			if len(shapes) > 0 {
				mig.todof("%s", rebuildStep(d, o))
			} else if len(gaps) > 0 {
				mig.todof("%s", finishMigrationStep(d, o, recorded, pending))
			}
			mig.todof("%s", deleteDatabaseStep(d, o))
			mig.todof("%s", separateInstall)
			break
		}
		if !recorded {
			mig.notef("no %s table: the tables were made without Wrangler's record, so `wrangler d1 migrations apply` would try them again and fail", wranglerMigrations)
		}
	}
	return mig.done()
}

// olderRevision reports whether a database is an older Worker revision's, intact: the
// pending migrations are the last ones, and the missing tables are exactly theirs.
// Wrangler can then apply them, and they only add tables.
func olderRevision(d Desired, missingTables, pending []string) bool {
	if len(pending) == 0 || len(pending) > len(d.D1Migrations) || !slices.Equal(pending, d.D1Migrations[len(d.D1Migrations)-len(pending):]) {
		return false
	}
	var theirs []string
	for _, m := range pending {
		theirs = append(theirs, d.D1MigrationTables[m]...)
	}
	slices.Sort(theirs)
	got := slices.Clone(missingTables)
	slices.Sort(got)
	return slices.Equal(theirs, got)
}

// The ways forward for a backup database setup will not touch, safest first. Each Wrangler
// command says where to run it: in server/deploy/backup-sink, Wrangler uses the
// database_id in its wrangler.toml, which ships as a placeholder.

// wranglerHere says where a `wrangler d1` command for the backup database runs.
func wranglerHere(o Observed) string {
	return fmt.Sprintf("in server/deploy/backup-sink, after setting database_id in its wrangler.toml to %s and running npm ci", orNone(o.D1.ID))
}

// d1Command is a `wrangler d1 execute` command line for the backup database.
func d1Command(d Desired, sql string) string {
	return fmt.Sprintf("`npx wrangler d1 execute %s --remote --command \"%s\"`", d.D1Database, sql)
}

// keepDatabaseStep leaves the database alone: if its tables are the Worker's after all,
// the admin deploys the Worker, and setup adopts it (the custom domain needs only the
// Worker and the backup app, not this line).
func keepDatabaseStep(d Desired, o Observed) string {
	return fmt.Sprintf("if the tables are the Worker's, leave the database as it is: compare the output of %s (%s) with server/deploy/backup-sink/migrations; "+
		"if they match, deploy the Worker yourself (docs/deploy/fresh-install.md step 4, items 5 and 6) and run setup again: it adopts the Worker and continues.",
		d1Command(d, "SELECT name, sql FROM sqlite_master"), wranglerHere(o))
}

// finishMigrationStep adds only what is missing; it removes nothing.
func finishMigrationStep(d Desired, o Observed, recorded bool, pending []string) string {
	var record []string
	if !recorded {
		record = append(record, d1Command(d, "CREATE TABLE d1_migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE, applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)"))
		pending = d.D1Migrations
	}
	for _, name := range pending {
		record = append(record, d1Command(d, fmt.Sprintf("INSERT INTO d1_migrations (name) VALUES ('%s')", name)))
	}
	step := fmt.Sprintf("to finish it in place, run only the CREATE statements in server/deploy/backup-sink/migrations that the line says are missing, each with %s (%s)",
		d1Command(d, "<the statement>"), wranglerHere(o))
	if len(record) > 0 {
		step += ", then record the migrations with " + strings.Join(record, " and then ")
	}
	return step + ". This only adds; it removes nothing."
}

// rebuildStep: a table of another shape cannot be fixed in place.
func rebuildStep(d Desired, o Observed) string {
	return fmt.Sprintf("a table of another shape can only be rebuilt, which means exporting its data first: `npx wrangler d1 export %s --remote --output %s-export.sql` (%s), "+
		"then replacing the table with the one in its migration and loading back what still fits. Setup never does this.", d.D1Database, d.D1Database, wranglerHere(o))
}

// deleteDatabaseStep is destructive, so it is never first, and it says what it costs.
func deleteDatabaseStep(d Desired, o Observed) string {
	return fmt.Sprintf("only if the database holds no backups: check with %s (%s; an error that snapshots does not exist also means none). "+
		"Deleting a database is permanent: every backup in it is lost, and a Worker bound to it stops working until it is bound to a new one. "+
		"If the count is 0, delete it (Workers & Pages → D1 → %s → Settings → Delete) and run setup again, which creates it afresh.",
		d1Command(d, "SELECT count(*) FROM snapshots"), wranglerHere(o), d.D1Database)
}

// separateInstall is offered last, and says what it does not do.
const separateInstall = "start a separate install with --name-prefix and its own APP_URL and backup hostname: it makes a fresh database and Worker beside these, and does not fix this install's backups."

func sameSet(a, b []string) bool {
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	return slices.Equal(x, y)
}

// workerFix is the way forward for an existing Worker that differs from what setup would
// upload: setup itself never uploads over it. elsewhere is the database it is bound to
// instead of the expected one, which holds the backups it has taken. The redeploy comes
// first; deleting is last, with what it costs.
func workerFix(d Desired, o Observed, elsewhere string) []string {
	bind := o.D1.ID
	var steps []string
	if elsewhere != "" {
		bind = elsewhere
		steps = append(steps, fmt.Sprintf("your existing backups are in D1 database %s; keep that binding unless you mean to start the backups over: "+
			"the backup service restores only from the database the Worker is bound to. Kept, this line stays drift and is safe to leave", elsewhere))
	}
	steps = append(steps, fmt.Sprintf("setup never changes an existing Worker, because an upload replaces its whole script, bindings and secrets. "+
		"Redeploy it with Wrangler: %s. That replaces its script and settings and keeps its secret", deployHere(bind, "")))
	lost := "The database and its backups are not touched"
	if elsewhere != "" {
		lost = fmt.Sprintf("The new Worker is bound to %s, so restore no longer sees the backups in %s", d.D1Database, elsewhere)
	}
	steps = append(steps, fmt.Sprintf("delete it only if you mean to replace it. Deleting a Worker is permanent: it detaches the custom domain %s, "+
		"and backups fail until setup runs again and uploads a new one with the bearer in secrets/backup/bearer. %s. "+
		"To delete it: Workers & Pages → %s → Settings → Delete, then run setup again", d.Worker.Hostname, lost, d.Worker.Script))
	return append(steps, separateInstall)
}

// deployHere is the Wrangler deploy of this release's Worker, with where to run it and
// what to set first: wrangler.toml's database_id ships as a placeholder, and is set to the
// database the Worker is bound to, so the backups it holds stay in view.
func deployHere(dbID, extra string) string {
	return fmt.Sprintf("in this release's server/deploy/backup-sink, set database_id in wrangler.toml to %s, run npm ci, then npx wrangler deploy%s "+
		"(docs/deploy/fresh-install.md step 4, item 6)", orNone(dbID), extra)
}

// upgradeStep is how an admin moves an existing Worker to this image's revision.
func upgradeStep(rev int, dbID string) string {
	return fmt.Sprintf("setup never uploads over an existing Worker, because an upload replaces its whole script, bindings and secrets. "+
		"To upgrade it, redeploy it with Wrangler: %s, so setup can read the revision", deployHere(dbID, fmt.Sprintf(" --var %s:%d", WorkerRevisionBinding, rev)))
}

// diffWorkerVersion compares the revision setup labelled the Worker with when it uploaded
// it with the one this image carries.
func diffWorkerVersion(d Desired, w Worker) Action {
	c := &check{a: Action{ID: "worker.version", Resource: "Worker version", Name: fmt.Sprintf("revision %d", d.Worker.Revision)}}
	switch {
	case w.Unknown != "":
		c.unknownf("Worker could not be read")
	case !w.Found:
		c.create = true
	case w.BindingUnknown != "":
		c.unknownf("%s", w.BindingUnknown)
	case w.Revision == "":
		c.unknownf("Cloudflare shows no %s binding on it (it was deployed with Wrangler, or before this version of setup), so its revision is not known here", WorkerRevisionBinding)
		c.info = true
		c.todof("nothing, unless you want setup to see the revision: backups keep working, and the backup service alerts if the Worker is ever too old for it. "+
			"To label it, redeploy it with Wrangler: %s.", deployHere(w.D1BindingID, fmt.Sprintf(" --var %s:%d", WorkerRevisionBinding, d.Worker.Revision)))
	default:
		n, err := strconv.Atoi(w.Revision)
		switch {
		case err != nil:
			c.driftf("its %s binding is %q, which is not a revision", WorkerRevisionBinding, w.Revision)
		case n < d.Worker.Revision:
			c.driftf("it runs revision %d; this image carries revision %d. %s", n, d.Worker.Revision, upgradeStep(d.Worker.Revision, w.D1BindingID))
		case n > d.Worker.Revision:
			c.driftf("it runs revision %d, newer than this image's revision %d: update the image (scripts/update) rather than the Worker", n, d.Worker.Revision)
		}
	}
	return c.done()
}

// diffWorkerSubdomain checks fresh-install.md §4.6: "Keep `workers_dev` and `preview_urls`
// disabled." On a Worker setup uploaded (it carries setup's upload marker, which no
// upgrade step sets), switches still on mean an interrupted run, so turning them off
// completes setup's own create. On any other Worker they are drift.
func diffWorkerSubdomain(w Worker) Action {
	c := &check{a: Action{ID: "worker.subdomain", Resource: "workers.dev and preview URLs", Name: "off"}}
	switch {
	case w.Unknown != "":
		c.unknownf("Worker could not be read")
	case !w.Found:
		c.create = true
	case w.SubdomainUnknown != "":
		c.unknownf("%s", w.SubdomainUnknown)
	default: // a missing boolean is false
		dev := w.WorkersDev != nil && *w.WorkersDev
		prev := w.PreviewURLs != nil && *w.PreviewURLs
		switch {
		case !dev && !prev:
		case w.SetupUpload:
			c.create = true
			c.notef("on (workers.dev %v, preview URLs %v), and setup uploaded this Worker: an interrupted run left them on, so setup turns them off", dev, prev)
		default:
			if dev {
				c.driftf("the workers.dev URL is on; docs ask for workers_dev disabled")
			}
			if prev {
				c.driftf("preview URLs are on; docs ask for preview_urls disabled")
			}
			c.todof("%s", "setup changes switches only on a Worker it uploaded itself. Turn them off in the dashboard: Workers & Pages → the Worker → Settings → "+
				"Domains & Routes → workers.dev → Disable, and Preview URLs → Disable; or redeploy it with Wrangler (its wrangler.toml keeps both off): "+
				deployHere(w.D1BindingID, "")+".")
		}
	}
	return c.done()
}
