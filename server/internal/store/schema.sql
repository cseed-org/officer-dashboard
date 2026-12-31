-- Generated from the migrations, for reading; nothing runs it. From server/:
-- go test ./internal/store -run TestSchemaSnapshot -update

CREATE TABLE access_sync_members (
 email TEXT PRIMARY KEY CHECK(email = lower(trim(email)) AND instr(email, '@') > 1),
 state TEXT NOT NULL CHECK(state IN ('adding','added','removing','missing')),
 added_at INTEGER,
 changed_at INTEGER NOT NULL,
 note TEXT
, source TEXT CHECK(source IS NULL OR source IN ('account','invite')), taken_over_at INTEGER, taken_over_by TEXT, invite_group_id TEXT, invite_person_id TEXT, group_approved INTEGER NOT NULL DEFAULT 0 CHECK(group_approved IN (0,1)));

CREATE TABLE access_sync_revocations (
 email TEXT PRIMARY KEY CHECK(email = lower(trim(email)) AND instr(email, '@') > 1),
 queued_at INTEGER NOT NULL,
 attempts INTEGER NOT NULL DEFAULT 0,
 next_attempt_at INTEGER NOT NULL DEFAULT 0,
 last_error TEXT
, invite_group_id TEXT, invite_person_id TEXT);

CREATE TABLE access_sync_state (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 generation INTEGER NOT NULL DEFAULT 0,
 paused INTEGER NOT NULL DEFAULT 0 CHECK(paused IN (0,1)),
 group_id TEXT,
 group_name TEXT,
 group_updated_at TEXT,
 last_success_at INTEGER,
 last_error TEXT,
 failures INTEGER NOT NULL DEFAULT 0,
 held_plan TEXT CHECK(held_plan IS NULL OR json_valid(held_plan)),
 held_reason TEXT
, group_fingerprint TEXT, pending_fingerprint TEXT, drift_at INTEGER, paused_reason TEXT, failing_since INTEGER, approved_fingerprint TEXT, held_at INTEGER, revoke_refused_at INTEGER);

CREATE TABLE `accounts` (
	`id` text PRIMARY KEY NOT NULL,
	`code` text NOT NULL,
	`name` text NOT NULL,
	`type` text NOT NULL,
	`normal_balance` text NOT NULL,
	`restriction` text,
	`form990_part` text,
	`form990_line` text,
	`form990_label` text,
	`parent_id` text,
	`budgetable` integer DEFAULT false NOT NULL,
	`active` integer DEFAULT true NOT NULL,
	`description` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`parent_id`) REFERENCES `accounts`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "accounts_type_check" CHECK("accounts"."type" IN ('asset', 'liability', 'net_asset', 'revenue', 'expense')),
	CONSTRAINT "accounts_normal_balance_check" CHECK("accounts"."normal_balance" IN ('debit', 'credit')),
	CONSTRAINT "accounts_restriction_check" CHECK("accounts"."restriction" IS NULL OR "accounts"."restriction" IN ('without_donor', 'with_donor')),
	CONSTRAINT "accounts_form990_part_check" CHECK("accounts"."form990_part" IS NULL OR "accounts"."form990_part" IN ('VIII', 'IX', 'X')),
	CONSTRAINT "accounts_form990_line_pair" CHECK(("accounts"."form990_part" IS NULL) = ("accounts"."form990_line" IS NULL))
);

CREATE UNIQUE INDEX `accounts_code_unique` ON `accounts` (`code`);

CREATE TABLE `approvals` (
	`id` text PRIMARY KEY NOT NULL,
	`request_id` text NOT NULL,
	`director_id` text NOT NULL,
	`decision` text NOT NULL,
	`comment` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`request_id`) REFERENCES `purchase_requests`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`director_id`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "approvals_decision_check" CHECK("approvals"."decision" IN ('approved', 'denied'))
);

CREATE INDEX `approvals_request_idx` ON `approvals` (`request_id`);

CREATE UNIQUE INDEX request_one_approval ON approvals(request_id) WHERE decision = 'approved';

CREATE TABLE `attachments` (
	`id` text PRIMARY KEY NOT NULL,
	`request_id` text,
	`journal_entry_id` text,
	`kind` text NOT NULL,
	`filename` text NOT NULL,
	`mime_type` text NOT NULL,
	`size_bytes` integer NOT NULL,
	`storage` text NOT NULL,
	`storage_key` text NOT NULL,
	`web_view_link` text,
	`uploaded_by` text NOT NULL,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`request_id`) REFERENCES `purchase_requests`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`journal_entry_id`) REFERENCES `journal_entries`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`uploaded_by`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "attachments_kind_check" CHECK("attachments"."kind" IN ('receipt', 'invoice', 'quote', 'other')),
	CONSTRAINT "attachments_storage_check" CHECK("attachments"."storage" IN ('drive', 'local')),
	CONSTRAINT "attachments_size_nonneg" CHECK("attachments"."size_bytes" >= 0),
	CONSTRAINT "attachments_size_int" CHECK(typeof("attachments"."size_bytes") = 'integer'),
	CONSTRAINT "attachments_owner" CHECK("attachments"."request_id" IS NOT NULL OR "attachments"."journal_entry_id" IS NOT NULL)
);

CREATE INDEX `attachments_request_idx` ON `attachments` (`request_id`);

CREATE TABLE attendees (
 id TEXT PRIMARY KEY,
 email TEXT NOT NULL UNIQUE CHECK(email = lower(email)),
 name TEXT,
 first_seen_at INTEGER NOT NULL,
 created_at INTEGER NOT NULL
);

CREATE TABLE `audit_log` (
	`id` text PRIMARY KEY NOT NULL,
	`actor_user_id` text,
	`actor_token_id` text,
	`action` text NOT NULL,
	`entity_type` text NOT NULL,
	`entity_id` text,
	`before_json` text,
	`after_json` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL, `actor_agent_id` text REFERENCES `oauth_grants`(`id`),
	FOREIGN KEY (`actor_user_id`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`actor_token_id`) REFERENCES `service_tokens`(`id`) ON UPDATE no action ON DELETE no action
);

CREATE INDEX audit_created_id_idx ON audit_log(created_at, id);

CREATE INDEX `audit_entity_idx` ON `audit_log` (`entity_type`,`entity_id`);

CREATE INDEX audit_type_created_idx ON audit_log(entity_type, created_at, id);

CREATE TRIGGER `audit_log_no_delete`
BEFORE DELETE ON `audit_log`
BEGIN
  SELECT RAISE(ABORT, 'audit_log is append-only');
END;

CREATE TRIGGER `audit_log_no_replace`
BEFORE INSERT ON `audit_log`
WHEN EXISTS (SELECT 1 FROM audit_log WHERE id = NEW.id)
BEGIN
  SELECT RAISE(ABORT, 'audit_log is append-only; id already exists');
END;

CREATE TRIGGER audit_log_no_update
BEFORE UPDATE ON audit_log
WHEN NOT (
  OLD.action <> 'member.deleted'
  AND NEW.before_json IS NULL AND NEW.after_json IS NULL
  AND NEW.rowid IS OLD.rowid AND NEW.id IS OLD.id
  AND NEW.actor_user_id IS OLD.actor_user_id AND NEW.actor_token_id IS OLD.actor_token_id AND NEW.actor_agent_id IS OLD.actor_agent_id
  AND NEW.action IS OLD.action AND NEW.entity_type IS OLD.entity_type AND NEW.entity_id IS OLD.entity_id
  AND NEW.created_at IS OLD.created_at
  AND (
    OLD.entity_type = 'member' AND EXISTS (SELECT 1 FROM audit_log d WHERE d.entity_type = 'member' AND d.entity_id = OLD.entity_id AND d.action = 'member.deleted')
    OR OLD.action IN ('attendee.merged','attendance.moved','member_email.removed','match_review.confirmed','match_review.rejected','member.duplicate_dismissed','member.duplicate_dismissal_undone',
      'member.merge_requested','member.merged','member.merge_failed','member.merge_unconfirmed','member.merge_unfinished',
      'member.merge_undo_requested','member.merge_undone','member.merge_undo_failed','member.merge_undo_unconfirmed')
     AND EXISTS (SELECT 1 FROM audit_log d, json_each(d.after_json, '$.alsoBlanked') j WHERE d.entity_type = 'member' AND d.action = 'member.deleted' AND j.value = OLD.id)
  )
)
BEGIN
  SELECT RAISE(ABORT, 'audit_log is append-only');
END;

CREATE TABLE backup_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    d1_schedule TEXT NOT NULL CHECK (d1_schedule IN ('hourly', '6h', 'daily')),
    d1_utc_hour INTEGER NOT NULL CHECK (typeof(d1_utc_hour) = 'integer' AND d1_utc_hour BETWEEN 0 AND 23),
    drive_schedule TEXT NOT NULL CHECK (drive_schedule IN ('off', 'weekly', 'monthly'))
);

CREATE TABLE bot_status (
 bot TEXT PRIMARY KEY NOT NULL CHECK (bot IN ('dobby', 'public')),
 token_id TEXT NOT NULL REFERENCES service_tokens(id),
 version TEXT NOT NULL,
 started_at INTEGER NOT NULL,
 practice_mode INTEGER CHECK (practice_mode IN (0, 1)),
 checks_json TEXT NOT NULL CHECK (json_valid(checks_json)),
 last_seen_at INTEGER NOT NULL,
 alerted_at INTEGER
);

CREATE TABLE `budgets` (
	`id` text PRIMARY KEY NOT NULL,
	`fiscal_year` integer NOT NULL,
	`account_id` text NOT NULL,
	`fund_id` text,
	`amount_cents` integer NOT NULL,
	`notes` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	`updated_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`account_id`) REFERENCES `accounts`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`fund_id`) REFERENCES `funds`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "budgets_amount_nonneg" CHECK("budgets"."amount_cents" >= 0),
	CONSTRAINT "budgets_amount_int" CHECK(typeof("budgets"."amount_cents") = 'integer')
);

CREATE UNIQUE INDEX `budgets_fy_account_fund_uq`
  ON `budgets` (`fiscal_year`, `account_id`, coalesce(`fund_id`, ''));

CREATE INDEX `budgets_fy_idx` ON `budgets` (`fiscal_year`);

CREATE TABLE buildspace_launchpad_accounts (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('builder','mentor')),
 email TEXT NOT NULL CHECK(email = lower(trim(email)) AND email LIKE '%_@_%'),
 name TEXT NOT NULL DEFAULT '',
 cohort_id TEXT REFERENCES buildspace_launchpad_cohorts(id),
 person_id TEXT UNIQUE REFERENCES buildspace_launchpad_people(id) ON DELETE SET NULL,
 contact_id TEXT UNIQUE REFERENCES contacts(id) ON DELETE CASCADE,
 discord_id TEXT UNIQUE,
 status TEXT NOT NULL CHECK(status IN ('invited','active','disabled')),
 invite_token_hash TEXT UNIQUE,
 invite_expires_at INTEGER,
 invite_sent_at INTEGER,
 invite_error TEXT,
 invited_by TEXT REFERENCES users(id),
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 accepted_at INTEGER,
 onboarded_at INTEGER,
 last_login_at INTEGER,
 CHECK((kind='builder' AND cohort_id IS NOT NULL AND contact_id IS NULL)
    OR (kind='mentor' AND contact_id IS NOT NULL AND cohort_id IS NULL AND person_id IS NULL)),
 CHECK(status='invited' OR discord_id IS NOT NULL OR status='disabled')
);

CREATE UNIQUE INDEX buildspace_launchpad_accounts_builder_email ON buildspace_launchpad_accounts(cohort_id,email) WHERE kind='builder';

CREATE INDEX buildspace_launchpad_accounts_cohort ON buildspace_launchpad_accounts(cohort_id,status);

CREATE TABLE "buildspace_launchpad_activity" (
 id TEXT PRIMARY KEY,
 project_id TEXT NOT NULL REFERENCES "buildspace_launchpad_projects"(id),
 person_id TEXT REFERENCES "buildspace_launchpad_people"(id),
 mentor_id TEXT REFERENCES contacts(id),
 kind TEXT NOT NULL CHECK(kind IN ('weekly','mentor','request','purchase','absence')),
 date TEXT NOT NULL,
 body TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('open','resolved','on-track','needs-help')),
 purchase_id TEXT REFERENCES purchase_requests(id),
 source TEXT NOT NULL CHECK(source IN ('manual','discord')),
 external_id TEXT UNIQUE,
 created_at INTEGER NOT NULL, visibility TEXT NOT NULL DEFAULT 'officers' CHECK(visibility IN ('team','mentors','officers')), author_account_id TEXT REFERENCES buildspace_launchpad_accounts(id) ON DELETE SET NULL,
 CHECK(kind != 'weekly' OR person_id IS NOT NULL),
 CHECK(kind != 'mentor' OR mentor_id IS NOT NULL)
);

CREATE INDEX buildspace_activity_purchase_idx ON buildspace_launchpad_activity(purchase_id);

CREATE INDEX buildspace_launchpad_activity_calendar ON buildspace_launchpad_activity(kind,date);

CREATE INDEX buildspace_launchpad_activity_person ON buildspace_launchpad_activity(person_id,date);

CREATE INDEX buildspace_launchpad_activity_project ON buildspace_launchpad_activity(project_id,date);

CREATE TABLE buildspace_launchpad_cohorts (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL UNIQUE CHECK(length(trim(name)) > 0),
 starts_on TEXT NOT NULL CHECK(starts_on GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]-[0-3][0-9]'),
 ends_on TEXT CHECK(ends_on IS NULL OR (ends_on GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]-[0-3][0-9]' AND ends_on >= starts_on)),
 status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','archived')),
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL
);

CREATE TABLE buildspace_launchpad_mentor_settings (
 contact_id TEXT PRIMARY KEY REFERENCES contacts(id) ON DELETE CASCADE,
 available INTEGER NOT NULL DEFAULT 1 CHECK(available IN (0,1)),
 max_projects INTEGER CHECK(max_projects IS NULL OR max_projects BETWEEN 1 AND 50),
 updated_at INTEGER NOT NULL
);

CREATE TABLE "buildspace_launchpad_mentors" (
 project_id TEXT NOT NULL REFERENCES "buildspace_launchpad_projects"(id) ON DELETE CASCADE,
 contact_id TEXT NOT NULL REFERENCES contacts(id),
 PRIMARY KEY(project_id,contact_id)
);

CREATE TABLE "buildspace_launchpad_people" (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 member_id TEXT REFERENCES members_mirror(person_id) ON DELETE SET NULL,
 discord_id TEXT UNIQUE,
 project_id TEXT NOT NULL REFERENCES "buildspace_launchpad_projects"(id),
 joined_on TEXT NOT NULL
, cohort_id TEXT REFERENCES buildspace_launchpad_cohorts(id), archived_at INTEGER, designation TEXT NOT NULL DEFAULT '', pronouns TEXT NOT NULL DEFAULT '', bio TEXT NOT NULL DEFAULT '', email TEXT);

CREATE INDEX buildspace_launchpad_people_cohort ON buildspace_launchpad_people(cohort_id,archived_at);

CREATE TRIGGER buildspace_launchpad_people_cohort_insert BEFORE INSERT ON buildspace_launchpad_people
WHEN NEW.cohort_id IS NULL OR NEW.cohort_id IS NOT (SELECT cohort_id FROM buildspace_launchpad_projects WHERE id=NEW.project_id)
BEGIN SELECT RAISE(ABORT, 'builder cohort must match project'); END;

CREATE TRIGGER buildspace_launchpad_people_cohort_update BEFORE UPDATE OF cohort_id, project_id ON buildspace_launchpad_people
WHEN NEW.cohort_id IS NULL OR NEW.cohort_id IS NOT (SELECT cohort_id FROM buildspace_launchpad_projects WHERE id=NEW.project_id)
BEGIN SELECT RAISE(ABORT, 'builder cohort must match project'); END;

CREATE TABLE "buildspace_launchpad_projects" (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 track TEXT NOT NULL CHECK(track IN ('Software','Hardware','Creative','Extended Virtual Reality (XR)')),
 stage TEXT NOT NULL CHECK(stage IN ('Ideating','Building','Demo-ready','Shipped','At risk')),
 links TEXT NOT NULL DEFAULT '[]',
 updated_at INTEGER NOT NULL
, cohort_id TEXT REFERENCES buildspace_launchpad_cohorts(id), archived_at INTEGER);

CREATE INDEX buildspace_launchpad_projects_cohort ON buildspace_launchpad_projects(cohort_id,archived_at);

CREATE TRIGGER buildspace_launchpad_projects_cohort_fixed BEFORE UPDATE OF cohort_id ON buildspace_launchpad_projects
WHEN NEW.cohort_id IS NOT OLD.cohort_id BEGIN SELECT RAISE(ABORT, 'project cohort is fixed'); END;

CREATE TRIGGER buildspace_launchpad_projects_cohort_required BEFORE INSERT ON buildspace_launchpad_projects
WHEN NEW.cohort_id IS NULL BEGIN SELECT RAISE(ABORT, 'project cohort required'); END;

CREATE TABLE buildspace_launchpad_sessions (
 id TEXT PRIMARY KEY,
 account_id TEXT NOT NULL REFERENCES buildspace_launchpad_accounts(id) ON DELETE CASCADE,
 expires_at INTEGER NOT NULL,
 created_at INTEGER NOT NULL,
 user_agent TEXT
);

CREATE INDEX buildspace_launchpad_sessions_account ON buildspace_launchpad_sessions(account_id);

CREATE TABLE "buildspace_launchpad_week_rules" (
 effective_from TEXT PRIMARY KEY,
 due_weekday INTEGER NOT NULL CHECK(due_weekday BETWEEN 0 AND 6),
 due_time TEXT CHECK(due_time IS NULL OR (length(due_time)=5 AND due_time GLOB '[0-2][0-9]:[0-5][0-9]' AND due_time<='23:59')),
 updated_at INTEGER NOT NULL,
 updated_by TEXT
);

CREATE TABLE "calendar_deliveries" (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 destination TEXT NOT NULL,
 mode TEXT NOT NULL CHECK(mode IN ('ics','google')),
 recipient TEXT,
 google_event_id TEXT,
 sequence INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL CHECK(status IN ('sent','failed','pending')),
 attempt_sequence INTEGER,
 attempt_hash TEXT,
 cancelled INTEGER NOT NULL DEFAULT 0 CHECK(cancelled IN (0,1)),
 error TEXT,
 content_hash TEXT,
 updated_at INTEGER NOT NULL,
 PRIMARY KEY(event_id, user_id, destination),
 CHECK(status <> 'pending' OR attempt_sequence IS NOT NULL),
 CHECK((attempt_sequence IS NULL) = (attempt_hash IS NULL))
);

CREATE TABLE calendar_emails (
 id TEXT PRIMARY KEY NOT NULL,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 email TEXT NOT NULL COLLATE NOCASE CHECK(length(trim(email)) > 0 AND email = lower(trim(email)) COLLATE BINARY),
 active INTEGER NOT NULL DEFAULT 0 CHECK(active IN (0,1)),
 UNIQUE(user_id,email)
);

CREATE UNIQUE INDEX calendar_emails_one_active ON calendar_emails(user_id) WHERE active = 1;

CREATE TRIGGER calendar_emails_limit_insert BEFORE INSERT ON calendar_emails
WHEN (SELECT count(*) FROM calendar_emails WHERE user_id = NEW.user_id) >= 5
BEGIN SELECT RAISE(ABORT, 'at most 5 calendar emails per user'); END;

CREATE TRIGGER calendar_emails_limit_update BEFORE UPDATE OF user_id ON calendar_emails
WHEN NEW.user_id <> OLD.user_id AND (SELECT count(*) FROM calendar_emails WHERE user_id = NEW.user_id) >= 5
BEGIN SELECT RAISE(ABORT, 'at most 5 calendar emails per user'); END;

CREATE TABLE calendar_outbox (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 kind TEXT NOT NULL CHECK(kind IN ('sync','cancel','backfill')),
 event_id TEXT,
 user_id TEXT,
 snapshot TEXT CHECK(snapshot IS NULL OR json_valid(snapshot)),
 priors TEXT CHECK(priors IS NULL OR json_valid(priors)),
 attempts INTEGER NOT NULL DEFAULT 0,
 last_error TEXT,
 next_attempt_at INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL,
 CHECK((kind = 'backfill') = (user_id IS NOT NULL AND event_id IS NULL)),
 CHECK((kind = 'cancel') = (snapshot IS NOT NULL))
);

CREATE TABLE calendar_widget_settings (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 settings TEXT NOT NULL,
 updated_at INTEGER NOT NULL
);

CREATE TABLE cloudflare_snapshots (
 kind TEXT NOT NULL,
 day TEXT NOT NULL,
 data_json TEXT NOT NULL CHECK(json_valid(data_json)),
 synced_at INTEGER NOT NULL,
 PRIMARY KEY(kind,day)
);

CREATE TABLE cloudflare_sync_state (
 kind TEXT PRIMARY KEY,
 last_success INTEGER,
 last_error TEXT
);

CREATE TABLE club_link_icons (
 link TEXT PRIMARY KEY NOT NULL CHECK(link IN ('website','notion','drive')),
 icon TEXT NOT NULL CHECK(length(icon) BETWEEN 1 AND 40),
 mime_type TEXT CHECK(mime_type IN ('image/png','image/svg+xml')),
 bytes BLOB CHECK(length(bytes) BETWEEN 1 AND 524288),
 updated_at INTEGER NOT NULL,
 CHECK((icon = 'upload') = (bytes IS NOT NULL) AND (icon = 'upload') = (mime_type IS NOT NULL))
);

CREATE TABLE club_settings (
 id INTEGER PRIMARY KEY CHECK(id=1),
 club_timezone TEXT NOT NULL DEFAULT 'America/Los_Angeles',
 location TEXT NOT NULL DEFAULT 'University of Washington, Seattle'
, website_url TEXT NOT NULL DEFAULT '', notion_url TEXT NOT NULL DEFAULT '', drive_url TEXT NOT NULL DEFAULT '', org_name TEXT NOT NULL DEFAULT '', org_setup_completed_at INTEGER, org_setup_step TEXT NOT NULL DEFAULT 'organization'
  CHECK(org_setup_step IN ('organization','teams','connections','review','invite','done')));

CREATE TABLE contact_events (
 contact_id TEXT NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 PRIMARY KEY(contact_id,event_id)
);

CREATE TABLE contact_outreach (
 id TEXT PRIMARY KEY NOT NULL,
 contact_id TEXT NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
 officer_id TEXT NOT NULL REFERENCES users(id),
 date TEXT NOT NULL, channel TEXT NOT NULL CHECK(channel IN ('email','linkedin','discord','phone','in_person')),
 outcome TEXT NOT NULL CHECK(outcome IN ('awaiting_reply','interested','confirmed','declined','follow_up')),
 note TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL
);

CREATE INDEX contact_outreach_latest ON contact_outreach(contact_id,date DESC,created_at DESC,id DESC);

CREATE TABLE contact_type_links (
 contact_id TEXT NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
 type_id TEXT NOT NULL REFERENCES contact_types(id) ON DELETE CASCADE,
 PRIMARY KEY(contact_id,type_id)
) WITHOUT ROWID;

CREATE INDEX contact_type_links_type ON contact_type_links(type_id);

CREATE TABLE contact_types (
 id TEXT PRIMARY KEY NOT NULL,
 name TEXT NOT NULL CHECK(length(trim(name)) BETWEEN 1 AND 40),
 hue TEXT NOT NULL,
 builtin INTEGER NOT NULL DEFAULT 0 CHECK(builtin IN (0,1)),
 position INTEGER NOT NULL,
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);

CREATE UNIQUE INDEX contact_types_name ON contact_types(name COLLATE NOCASE);

CREATE TABLE contacts (
 id TEXT PRIMARY KEY NOT NULL,
 name TEXT NOT NULL CHECK(length(trim(name)) > 0),
 org TEXT NOT NULL DEFAULT '', role TEXT NOT NULL DEFAULT '',
 topics TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(topics) AND json_type(topics) = 'array'),
 email TEXT NOT NULL DEFAULT '', linkedin TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '',
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
, has_spoken_for_us INTEGER NOT NULL DEFAULT 0 CHECK(has_spoken_for_us IN (0,1)));

CREATE TABLE `contributions` (
	`id` text PRIMARY KEY NOT NULL,
	`donor_id` text NOT NULL,
	`fund_id` text NOT NULL,
	`received_date` text NOT NULL,
	`kind` text NOT NULL,
	`amount_cents` integer NOT NULL,
	`in_kind_description` text,
	`quid_pro_quo_cents` integer DEFAULT 0 NOT NULL,
	`goods_services_description` text,
	`acknowledgment_required` integer DEFAULT false NOT NULL,
	`acknowledged_at` integer,
	`journal_entry_id` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`donor_id`) REFERENCES `donors`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`fund_id`) REFERENCES `funds`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`journal_entry_id`) REFERENCES `journal_entries`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "contributions_kind_check" CHECK("contributions"."kind" IN ('cash', 'check', 'online', 'in_kind', 'stock', 'other')),
	CONSTRAINT "contributions_amount_pos" CHECK("contributions"."amount_cents" > 0),
	CONSTRAINT "contributions_amount_int" CHECK(typeof("contributions"."amount_cents") = 'integer'),
	CONSTRAINT "contributions_qpq_int" CHECK(typeof("contributions"."quid_pro_quo_cents") = 'integer'),
	CONSTRAINT "contributions_qpq_range" CHECK("contributions"."quid_pro_quo_cents" >= 0 AND "contributions"."quid_pro_quo_cents" <= "contributions"."amount_cents"),
	CONSTRAINT "contributions_in_kind_desc" CHECK("contributions"."kind" <> 'in_kind' OR "contributions"."in_kind_description" IS NOT NULL)
);

CREATE INDEX `contributions_donor_idx` ON `contributions` (`donor_id`);

CREATE INDEX contributions_journal_entry_idx ON contributions(journal_entry_id);

CREATE TABLE design_request_comments (
 id TEXT PRIMARY KEY NOT NULL,
 request_id TEXT NOT NULL REFERENCES design_requests(id) ON DELETE CASCADE,
 author_id TEXT NOT NULL REFERENCES users(id),
 body TEXT NOT NULL CHECK(length(trim(body)) BETWEEN 1 AND 4000),
 created_at INTEGER NOT NULL
);

CREATE INDEX design_request_comments_request_idx ON design_request_comments(request_id, created_at);

CREATE TABLE design_request_files (
 id TEXT PRIMARY KEY NOT NULL,
 request_id TEXT NOT NULL REFERENCES design_requests(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('reference','review','delivered')),
 filename TEXT NOT NULL CHECK(length(filename) BETWEEN 1 AND 255),
 mime_type TEXT NOT NULL,
 size_bytes INTEGER NOT NULL CHECK(size_bytes >= 0),
 storage TEXT NOT NULL CHECK(storage IN ('drive','local')),
 storage_key TEXT NOT NULL,
 web_view_link TEXT,
 uploaded_by TEXT NOT NULL REFERENCES users(id),
 created_at INTEGER NOT NULL
);

CREATE INDEX design_request_files_request_idx ON design_request_files(request_id, created_at);

CREATE TABLE "design_requests" (
 id TEXT PRIMARY KEY NOT NULL,
 title TEXT NOT NULL CHECK(length(trim(title)) BETWEEN 1 AND 200),
 type TEXT NOT NULL CHECK(type IN ('poster','social','slides','merch','video','other')),
 formats TEXT NOT NULL DEFAULT '' CHECK(length(formats) <= 500),
 due_date TEXT CHECK(due_date IS NULL OR due_date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
 urgency TEXT NOT NULL DEFAULT 'normal' CHECK(urgency IN ('normal','high')),
 brief TEXT NOT NULL CHECK(length(trim(brief)) BETWEEN 1 AND 4000),
 refs TEXT NOT NULL DEFAULT '' CHECK(length(refs) <= 4000),
 event_id TEXT REFERENCES events(id) ON DELETE SET NULL,
 program TEXT CHECK(program IS NULL OR length(trim(program)) BETWEEN 1 AND 200),
 stage TEXT NOT NULL DEFAULT 'new' CHECK(stage IN ('new','accepted','in-progress','in-review','delivered')),
 requester_id TEXT NOT NULL REFERENCES users(id),
 assignee_id TEXT REFERENCES users(id),
 approved_by TEXT REFERENCES users(id),
 approved_at INTEGER,
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 -- Stage and assignment rights are enforced transactionally by the API.
 -- Approval metadata always records the actual requester; leadership overrides leave it empty.
 CHECK((approved_at IS NULL AND approved_by IS NULL) OR (approved_at IS NOT NULL AND approved_by IS NOT NULL AND approved_by = requester_id))
);

CREATE INDEX design_calendar_due_idx ON design_requests(due_date);

CREATE INDEX design_event_idx ON design_requests(event_id);

CREATE INDEX design_requests_event_idx ON design_requests(event_id);

CREATE INDEX design_requests_stage_idx ON design_requests(stage, updated_at);

CREATE INDEX design_stage_updated_idx ON design_requests(stage,updated_at DESC,id);

CREATE TABLE discord_bot_report (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 report TEXT NOT NULL CHECK(json_valid(report)),
 reported_at INTEGER NOT NULL
);

CREATE TABLE discord_bot_settings (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 revision INTEGER NOT NULL CHECK(revision > 0),
 settings TEXT NOT NULL CHECK(json_valid(settings)),
 updated_at INTEGER NOT NULL,
 updated_by TEXT REFERENCES users(id)
);

CREATE TABLE discord_message_settings (
    message_id TEXT PRIMARY KEY,
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1))
);

CREATE TABLE dobby_requests (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 key TEXT NOT NULL,
 fingerprint TEXT NOT NULL,
 result_id TEXT NOT NULL,
 created_at INTEGER NOT NULL,
 PRIMARY KEY (user_id, key)
) WITHOUT ROWID;

CREATE INDEX dobby_requests_created ON dobby_requests(created_at);

CREATE TABLE `donors` (
	`id` text PRIMARY KEY NOT NULL,
	`name` text NOT NULL,
	`type` text NOT NULL,
	`email` text,
	`address` text,
	`notes` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	CONSTRAINT "donors_type_check" CHECK("donors"."type" IN ('individual', 'organization', 'foundation', 'government', 'corporate'))
);

CREATE TABLE drive_export_state (
    path TEXT PRIMARY KEY,
    drive_file_id TEXT,
    sha256 TEXT NOT NULL,
    exported_at INTEGER NOT NULL
);

CREATE TABLE drive_google_account (
 id INTEGER PRIMARY KEY CHECK(id=1),
 subject TEXT NOT NULL DEFAULT '', email TEXT NOT NULL DEFAULT '',
 sealed_refresh TEXT NOT NULL DEFAULT '', sealed_access TEXT NOT NULL DEFAULT '', expires_at INTEGER NOT NULL DEFAULT 0,
 connected_by TEXT REFERENCES users(id) ON DELETE SET NULL, connected_at INTEGER NOT NULL DEFAULT 0,
 revoked_at INTEGER,
 root_folder_id TEXT NOT NULL DEFAULT ''
, oauth_client_id TEXT);

CREATE TABLE duplicate_dismissals (
 id TEXT PRIMARY KEY,
 pair TEXT NOT NULL CHECK(pair IN ('members','officer_member')),
 a_id TEXT NOT NULL,
 b_id TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN ('uw_email','email','name','preferred_name')),
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER NOT NULL,
 UNIQUE(pair, a_id, b_id, reason),
 CHECK(pair <> 'members' OR a_id < b_id)
);

CREATE TABLE erased_guests (luma_guest_id TEXT PRIMARY KEY) WITHOUT ROWID;

CREATE TABLE erased_hosts (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 host_id TEXT NOT NULL,
 PRIMARY KEY(event_id, host_id)
) WITHOUT ROWID;

CREATE TABLE event_calendar_history (
 event_id TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
 snapshot TEXT NOT NULL CHECK(json_valid(snapshot))
);

CREATE TABLE event_covers (
 event_id TEXT PRIMARY KEY NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 mime_type TEXT NOT NULL CHECK(mime_type IN ('image/png','image/jpeg','image/webp')),
 bytes BLOB NOT NULL CHECK(length(bytes) BETWEEN 1 AND 5242880),
 filename TEXT NOT NULL,
 updated_at INTEGER NOT NULL
);

CREATE TABLE event_guest_addresses (
 guest_row_id TEXT NOT NULL REFERENCES event_guests(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 email TEXT NOT NULL CHECK(email = lower(email)),
 former INTEGER NOT NULL DEFAULT 0 CHECK(former IN (0,1)),
 name TEXT,
 luma_guest_id TEXT,
 approval_status TEXT,
 registered_at INTEGER,
 checked_in_at INTEGER,
 PRIMARY KEY(guest_row_id, email)
) WITHOUT ROWID;

CREATE INDEX event_guest_addresses_email ON event_guest_addresses(event_id, email);

CREATE TABLE `event_guests` (
	`id` text PRIMARY KEY NOT NULL,
	`event_id` text NOT NULL,
	`email` text NOT NULL,
	`name` text,
	`luma_guest_id` text,
	`approval_status` text,
	`registered_at` integer,
	`checked_in_at` integer,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL, member_id TEXT, attendee_id TEXT REFERENCES attendees(id) CHECK(member_id IS NULL OR attendee_id IS NULL), match TEXT NOT NULL DEFAULT 'none' CHECK(match IN ('email','alias','name_pending','none')), batch_id TEXT REFERENCES import_batches(id) ON DELETE SET NULL, source TEXT CHECK(source IN ('csv','api','ingest')),
	FOREIGN KEY (`event_id`) REFERENCES `events`(`id`) ON UPDATE no action ON DELETE cascade,
	CONSTRAINT "event_guests_email_lower" CHECK("event_guests"."email" = lower("event_guests"."email"))
);

CREATE INDEX event_guests_attendee ON event_guests(attendee_id) WHERE attendee_id IS NOT NULL;

CREATE UNIQUE INDEX `event_guests_event_email_uq` ON `event_guests` (`event_id`,`email`);

CREATE UNIQUE INDEX event_guests_event_luma_guest_uq ON event_guests(event_id, luma_guest_id) WHERE luma_guest_id IS NOT NULL;

CREATE INDEX event_guests_member ON event_guests(member_id) WHERE member_id IS NOT NULL;

CREATE TABLE event_hold_candidates (
 hold_id TEXT NOT NULL REFERENCES event_holds(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 PRIMARY KEY(hold_id, event_id)
) WITHOUT ROWID;

CREATE INDEX event_hold_candidates_event ON event_hold_candidates(event_id);

CREATE TABLE event_holds (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('luma_guests','reflections')),
 batch_id TEXT REFERENCES import_batches(id) ON DELETE CASCADE,
 event_id TEXT REFERENCES events(id) ON DELETE CASCADE,
 incoming_luma_id TEXT NOT NULL,
 incoming_name TEXT NOT NULL,
 incoming_starts_at TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','merged','separate')),
 merged_into TEXT REFERENCES events(id) ON DELETE SET NULL,
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER,
 created_at INTEGER NOT NULL,
 CHECK((batch_id IS NULL) <> (event_id IS NULL))
);

CREATE INDEX event_holds_batch ON event_holds(batch_id);

CREATE INDEX event_holds_event ON event_holds(event_id);

CREATE UNIQUE INDEX event_holds_pending ON event_holds(incoming_luma_id, kind) WHERE status = 'pending';

CREATE TABLE event_host_officers (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 position INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(event_id, user_id)
) WITHOUT ROWID;

CREATE INDEX event_host_officers_user ON event_host_officers(user_id);

CREATE TABLE event_host_teams (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id),
 position INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(event_id, subteam_id)
) WITHOUT ROWID;

CREATE INDEX event_host_teams_team ON event_host_teams(subteam_id);

CREATE TABLE event_luma_hosts (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 host_id TEXT NOT NULL,
 email TEXT NOT NULL CHECK(email = lower(email)),
 name TEXT,
 PRIMARY KEY(event_id, host_id)
) WITHOUT ROWID;

CREATE TABLE "events" (
 id TEXT PRIMARY KEY NOT NULL, luma_id TEXT, name TEXT NOT NULL, starts_at TEXT, ends_at TEXT,
 location TEXT, url TEXT, host_user_id TEXT REFERENCES users(id),
 created_at INTEGER NOT NULL DEFAULT (unixepoch('subsec')*1000), updated_at INTEGER NOT NULL DEFAULT (unixepoch('subsec')*1000),
 status TEXT NOT NULL DEFAULT 'published' CHECK(status IN ('draft','published','completed','cancelled')),
 description TEXT CHECK(description IS NULL OR length(description)<=20000),
 capacity INTEGER CHECK(capacity IS NULL OR (typeof(capacity)='integer' AND capacity BETWEEN 1 AND 100000)),
 host_subteam_id TEXT REFERENCES subteams(id), luma_url TEXT CHECK(luma_url IS NULL OR luma_url GLOB 'https://*'), notion_url TEXT,
 design_need TEXT NOT NULL DEFAULT 'unknown' CHECK(design_need IN ('unknown','needed','not_needed')), starts_at_ms INTEGER,
 tentative_from TEXT, tentative_to TEXT,
 luma_description TEXT CHECK(luma_description IS NULL OR length(luma_description)<=5000),
 CHECK(starts_at IS NOT NULL OR (tentative_from IS NOT NULL AND tentative_to>=tentative_from))
);

CREATE INDEX events_calendar_start_idx ON events(julianday(starts_at));

CREATE UNIQUE INDEX events_luma_id_unique ON events(luma_id);

CREATE UNIQUE INDEX events_luma_url_unique ON events(lower(luma_url)) WHERE luma_url IS NOT NULL;

CREATE INDEX events_starts_idx ON events(starts_at);

CREATE INDEX events_starts_ms_id_idx ON events(starts_at_ms,id);

CREATE TRIGGER event_calendar_history_insert AFTER INSERT ON events WHEN NEW.starts_at IS NOT NULL BEGIN
 INSERT INTO event_calendar_history VALUES(NEW.id,json_object('id',NEW.id,'name',NEW.name,'startsAt',NEW.starts_at,'endsAt',NEW.ends_at,'location',NEW.location,'url',NEW.url));
END;

CREATE TRIGGER event_calendar_history_update AFTER UPDATE ON events WHEN NEW.starts_at IS NOT NULL BEGIN
 INSERT INTO event_calendar_history VALUES(NEW.id,json_object('id',NEW.id,'name',NEW.name,'startsAt',NEW.starts_at,'endsAt',NEW.ends_at,'location',NEW.location,'url',NEW.url))
 ON CONFLICT(event_id) DO UPDATE SET snapshot=excluded.snapshot;
END;

CREATE TABLE `fiscal_periods` (
	`id` text PRIMARY KEY NOT NULL,
	`fiscal_year` integer NOT NULL,
	`name` text NOT NULL,
	`start_date` text NOT NULL,
	`end_date` text NOT NULL,
	`status` text DEFAULT 'open' NOT NULL,
	`closed_at` integer,
	`closed_by` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`closed_by`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "fiscal_periods_status_check" CHECK("fiscal_periods"."status" IN ('open', 'closed', 'locked')),
	CONSTRAINT "fiscal_periods_dates" CHECK("fiscal_periods"."end_date" >= "fiscal_periods"."start_date")
);

CREATE UNIQUE INDEX `fiscal_periods_range_uq` ON `fiscal_periods` (`start_date`,`end_date`);

CREATE TRIGGER `fiscal_periods_no_rekey_onto_closed`
BEFORE UPDATE OF `id`, `start_date`, `end_date` ON `fiscal_periods`
WHEN EXISTS (
  SELECT 1 FROM fiscal_periods
  WHERE status IN ('closed', 'locked') AND id <> OLD.id
    AND (id = NEW.id OR (start_date = NEW.start_date AND end_date = NEW.end_date))
)
BEGIN
  SELECT RAISE(ABORT, 'cannot replace a closed fiscal period');
END;

CREATE TRIGGER `fiscal_periods_no_replace_closed`
BEFORE INSERT ON `fiscal_periods`
WHEN EXISTS (
  SELECT 1 FROM fiscal_periods
  WHERE status IN ('closed', 'locked')
    AND (id = NEW.id OR (start_date = NEW.start_date AND end_date = NEW.end_date))
)
BEGIN
  SELECT RAISE(ABORT, 'cannot replace a closed fiscal period');
END;

CREATE TRIGGER period_no_delete_closed BEFORE DELETE ON fiscal_periods
WHEN OLD.status <> 'open'
BEGIN SELECT RAISE(ABORT, 'closed period cannot be deleted'); END;

CREATE TRIGGER period_no_reopen BEFORE UPDATE ON fiscal_periods
WHEN (OLD.status = 'locked') OR (OLD.status = 'closed' AND (NEW.status <> 'locked' OR NEW.start_date <> OLD.start_date OR NEW.end_date <> OLD.end_date))
BEGIN SELECT RAISE(ABORT, 'closed period cannot reopen or change dates'); END;

CREATE TABLE former_officers (
 user_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 made_at INTEGER NOT NULL,
 made_by TEXT REFERENCES users(id) ON DELETE SET NULL,
 team_ids TEXT NOT NULL CHECK(json_type(team_ids) = 'array')
) WITHOUT ROWID;

CREATE TABLE "fulfillment_jobs" (
	`id` text PRIMARY KEY NOT NULL,
	`request_id` text NOT NULL,
	`status` text DEFAULT 'queued' NOT NULL,
	`claimed_by_token_id` text,
	`claimed_at` integer,
	`attempts` integer DEFAULT 0 NOT NULL,
	`last_error` text,
	`result_json` text,
	`payload_json` text,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	`updated_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`request_id`) REFERENCES `purchase_requests`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`claimed_by_token_id`) REFERENCES `service_tokens`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "fulfillment_jobs_status_check" CHECK("status" IN ('queued', 'claimed', 'held', 'done', 'failed', 'cancelled')),
	CONSTRAINT "fulfillment_jobs_attempts_nonneg" CHECK("attempts" >= 0)
);

CREATE INDEX fulfillment_jobs_request_idx ON fulfillment_jobs(request_id);

CREATE INDEX `fulfillment_jobs_status_idx` ON `fulfillment_jobs` (`status`);

CREATE TABLE `funds` (
	`id` text PRIMARY KEY NOT NULL,
	`code` text NOT NULL,
	`name` text NOT NULL,
	`kind` text NOT NULL,
	`restriction` text NOT NULL,
	`purpose` text,
	`donor_id` text,
	`start_date` text,
	`end_date` text,
	`amount_awarded_cents` integer,
	`released_at` integer,
	`active` integer DEFAULT true NOT NULL,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`donor_id`) REFERENCES `donors`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "funds_kind_check" CHECK("funds"."kind" IN ('general', 'grant', 'sponsor', 'other')),
	CONSTRAINT "funds_restriction_check" CHECK("funds"."restriction" IN ('without_donor', 'with_donor')),
	CONSTRAINT "funds_amount_nonneg" CHECK("funds"."amount_awarded_cents" IS NULL OR "funds"."amount_awarded_cents" >= 0),
	CONSTRAINT "funds_amount_int" CHECK("funds"."amount_awarded_cents" IS NULL OR typeof("funds"."amount_awarded_cents") = 'integer'),
	CONSTRAINT "funds_dates" CHECK("funds"."end_date" IS NULL OR "funds"."start_date" IS NULL OR "funds"."end_date" >= "funds"."start_date")
);

CREATE UNIQUE INDEX `funds_code_unique` ON `funds` (`code`);

CREATE TABLE google_calendar_tokens (
 user_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 account_email TEXT,
 sealed_refresh_token TEXT NOT NULL,
 sealed_access_token TEXT,
 access_expires_at INTEGER,
 connected_at INTEGER NOT NULL
, account_sub TEXT, oauth_client_id TEXT);

CREATE VIEW guest_rsvp AS
SELECT id, event_id, member_id, attendee_id, checked_in_at IS NOT NULL AS attended,
 (checked_in_at IS NOT NULL OR approval_status IS NULL OR
  replace(replace(replace(replace(lower(trim(approval_status)), '-', ' '), '  ', ' '), '  ', ' '), ' ', '_') NOT IN
  ('declined','rejected','waitlist','waitlisted','pending','pending_approval','invited','cancelled','canceled')) AS rsvp
FROM event_guests;

CREATE TABLE guests_apart (guest_row_id TEXT PRIMARY KEY REFERENCES event_guests(id) ON DELETE CASCADE) WITHOUT ROWID;

CREATE TABLE import_batches (
 id TEXT PRIMARY KEY,
 event_id TEXT REFERENCES events(id) ON DELETE CASCADE,
 source TEXT NOT NULL CHECK(source IN ('csv','api','ingest')),
 kind TEXT NOT NULL CHECK(kind IN ('luma_guests','reflections')),
 file_sha256 TEXT,
 file_name TEXT,
 rows_total INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL CHECK(status IN ('previewed','held','applied','duplicate')),
 counts_json TEXT,
 duplicate_of TEXT REFERENCES import_batches(id) ON DELETE SET NULL,
 held_json TEXT,
 created_by TEXT REFERENCES users(id),
 created_at INTEGER NOT NULL,
 CHECK((status = 'held') = (held_json IS NOT NULL))
);

CREATE UNIQUE INDEX import_batches_applied ON import_batches(event_id, file_sha256) WHERE status = 'applied';

CREATE TABLE invite_group_people (
 id TEXT PRIMARY KEY NOT NULL,
 group_id TEXT NOT NULL REFERENCES invite_groups(id) ON DELETE CASCADE,
 name TEXT CHECK(name IS NULL OR length(trim(name)) > 0),
 email TEXT CHECK(email IS NULL OR
  (email = lower(trim(email)) AND length(email) BETWEEN 3 AND 254 AND instr(email, '@') > 1)),
 created_at INTEGER NOT NULL,
 joined_at INTEGER,
 user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
 CHECK((joined_at IS NULL) = (email IS NOT NULL)),
 CHECK((joined_at IS NULL) = (name IS NOT NULL)),
 CHECK(user_id IS NULL OR joined_at IS NOT NULL)
);

CREATE UNIQUE INDEX invite_group_people_email ON invite_group_people(email) WHERE email IS NOT NULL;

CREATE INDEX invite_group_people_group ON invite_group_people(group_id);

CREATE UNIQUE INDEX invite_group_people_user ON invite_group_people(user_id) WHERE user_id IS NOT NULL;

CREATE TRIGGER access_sync_group_person_delete AFTER DELETE ON invite_group_people BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER access_sync_group_person_insert AFTER INSERT ON invite_group_people BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER access_sync_group_person_update AFTER UPDATE ON invite_group_people BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER invite_group_people_email_insert BEFORE INSERT ON invite_group_people
WHEN NEW.email IS NOT NULL
 AND (EXISTS (SELECT 1 FROM users WHERE access_email = NEW.email)
  OR EXISTS (SELECT 1 FROM invites WHERE accepted_at IS NULL AND access_email = NEW.email))
BEGIN SELECT RAISE(ABORT, 'access email belongs to an account or a pending invite'); END;

CREATE TRIGGER invite_group_people_email_update BEFORE UPDATE OF email ON invite_group_people
WHEN NEW.email IS NOT NULL
 AND (EXISTS (SELECT 1 FROM users WHERE access_email = NEW.email)
  OR EXISTS (SELECT 1 FROM invites WHERE accepted_at IS NULL AND access_email = NEW.email))
BEGIN SELECT RAISE(ABORT, 'access email belongs to an account or a pending invite'); END;

CREATE TABLE invite_group_subteams (
 group_id TEXT NOT NULL REFERENCES invite_groups(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id) ON DELETE CASCADE,
 PRIMARY KEY(group_id, subteam_id)
) WITHOUT ROWID;

CREATE INDEX invite_group_subteams_team ON invite_group_subteams(subteam_id);

CREATE TABLE invite_groups (
 id TEXT PRIMARY KEY NOT NULL,
 created_by TEXT NOT NULL REFERENCES users(id),
 token_hash TEXT NOT NULL UNIQUE,
 sealed_token TEXT,
 expires_at INTEGER NOT NULL,
 created_at INTEGER NOT NULL,
 ended_at INTEGER,
 end_reason TEXT CHECK(end_reason IN ('expired','turned_off')),
 never_joined INTEGER NOT NULL DEFAULT 0,
 CHECK((ended_at IS NULL) = (sealed_token IS NOT NULL)),
 CHECK((ended_at IS NULL) = (end_reason IS NULL))
);

CREATE INDEX invite_groups_open ON invite_groups(expires_at) WHERE ended_at IS NULL;

CREATE TRIGGER access_sync_group_expiry AFTER UPDATE OF expires_at, ended_at ON invite_groups BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TABLE invite_subteams (
 invite_id TEXT NOT NULL REFERENCES invites(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id),
 PRIMARY KEY(invite_id, subteam_id)
) WITHOUT ROWID;

CREATE INDEX invite_subteams_team ON invite_subteams(subteam_id);

CREATE TABLE invites (
 id TEXT PRIMARY KEY NOT NULL,
 name TEXT NOT NULL CHECK(length(trim(name)) > 0),
 discord_id TEXT NOT NULL,
 invited_by TEXT NOT NULL REFERENCES users(id),
 method TEXT NOT NULL CHECK(method IN ('dm','link','both')),
 dm_sent_at INTEGER,
 token_hash TEXT NOT NULL UNIQUE,
 accepted_at INTEGER,
 created_at INTEGER NOT NULL DEFAULT (unixepoch('subsec') * 1000)
, expires_at INTEGER, dm_error TEXT, user_id TEXT REFERENCES users(id) ON DELETE SET NULL, onboarded_at INTEGER CHECK(onboarded_at IS NULL OR accepted_at IS NOT NULL), onboarding_step INTEGER NOT NULL DEFAULT 1 CHECK(onboarding_step BETWEEN 1 AND 6), access_email TEXT CHECK(access_email IS NULL OR
 (access_email = lower(trim(access_email)) AND length(access_email) BETWEEN 3 AND 254 AND instr(access_email, '@') > 1)), school_email TEXT CHECK(school_email IS NULL OR
 (school_email = lower(trim(school_email)) AND length(school_email) BETWEEN 3 AND 254 AND instr(school_email, '@') > 1)), personal_email TEXT CHECK(personal_email IS NULL OR
 (personal_email = lower(trim(personal_email)) AND length(personal_email) BETWEEN 3 AND 254 AND instr(personal_email, '@') > 1)), access_use_personal INTEGER NOT NULL DEFAULT 0 CHECK(access_use_personal IN (0,1)));

CREATE UNIQUE INDEX invites_pending_access_email ON invites(access_email) WHERE accepted_at IS NULL AND access_email IS NOT NULL;

CREATE UNIQUE INDEX invites_pending_discord ON invites(discord_id) WHERE accepted_at IS NULL;

CREATE INDEX invites_user ON invites(user_id) WHERE user_id IS NOT NULL;

CREATE TRIGGER access_sync_invite_delete AFTER DELETE ON invites BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER access_sync_invite_insert AFTER INSERT ON invites BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER access_sync_invite_update AFTER UPDATE ON invites BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER invites_access_email_insert BEFORE INSERT ON invites
WHEN NEW.access_email IS NOT NULL AND NEW.accepted_at IS NULL
 AND EXISTS (SELECT 1 FROM users WHERE access_email = NEW.access_email AND discord_id <> NEW.discord_id)
BEGIN SELECT RAISE(ABORT, 'access email belongs to another account'); END;

CREATE TRIGGER invites_access_email_update BEFORE UPDATE OF access_email ON invites
WHEN NEW.access_email IS NOT NULL AND NEW.accepted_at IS NULL
 AND EXISTS (SELECT 1 FROM users WHERE access_email = NEW.access_email AND discord_id <> NEW.discord_id)
BEGIN SELECT RAISE(ABORT, 'access email belongs to another account'); END;

CREATE TRIGGER invites_group_email_insert BEFORE INSERT ON invites
WHEN NEW.access_email IS NOT NULL AND NEW.accepted_at IS NULL
 AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;

CREATE TRIGGER invites_group_email_update BEFORE UPDATE OF access_email ON invites
WHEN NEW.access_email IS NOT NULL AND NEW.accepted_at IS NULL
 AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;

CREATE TRIGGER invites_no_existing_user BEFORE INSERT ON invites
WHEN EXISTS (SELECT 1 FROM users WHERE discord_id = NEW.discord_id)
BEGIN SELECT RAISE(ABORT, 'discord account already has a dashboard account'); END;

CREATE TABLE `journal_entries` (
	`id` text PRIMARY KEY NOT NULL,
	`entry_date` text NOT NULL,
	`memo` text NOT NULL,
	`status` text DEFAULT 'draft' NOT NULL,
	`source` text DEFAULT 'manual' NOT NULL,
	`purchase_request_id` text,
	`contribution_id` text,
	`reverses_entry_id` text,
	`created_by` text,
	`posted_by` text,
	`posted_at` integer,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL, settlement_key TEXT,
	FOREIGN KEY (`purchase_request_id`) REFERENCES `purchase_requests`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`reverses_entry_id`) REFERENCES `journal_entries`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`created_by`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`posted_by`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "journal_entries_status_check" CHECK("journal_entries"."status" IN ('draft', 'posted')),
	CONSTRAINT "journal_entries_source_check" CHECK("journal_entries"."source" IN ('manual', 'purchase_request', 'contribution', 'reversal', 'release', 'import', 'opening_balance')),
	CONSTRAINT "journal_entries_posted_at" CHECK(("journal_entries"."status" = 'posted') = ("journal_entries"."posted_at" IS NOT NULL))
);

CREATE INDEX `journal_entries_date_idx` ON `journal_entries` (`entry_date`);

CREATE INDEX `journal_entries_request_idx` ON `journal_entries` (`purchase_request_id`);

CREATE UNIQUE INDEX journal_reversal_once ON journal_entries(reverses_entry_id) WHERE reverses_entry_id IS NOT NULL;

CREATE UNIQUE INDEX purchase_settlement_once ON journal_entries(settlement_key) WHERE settlement_key IS NOT NULL;

CREATE TRIGGER `journal_entries_insert_draft`
BEFORE INSERT ON `journal_entries`
WHEN NEW.status <> 'draft'
BEGIN
  SELECT RAISE(ABORT, 'journal entry must be created as draft, then posted');
END;

CREATE TRIGGER `journal_entries_no_rekey_onto_posted`
BEFORE UPDATE OF `id` ON `journal_entries`
WHEN NEW.id <> OLD.id AND EXISTS (SELECT 1 FROM journal_entries WHERE id = NEW.id AND status = 'posted')
BEGIN
  SELECT RAISE(ABORT, 'posted journal entry is immutable; cannot be replaced');
END;

CREATE TRIGGER `journal_entries_no_replace_posted`
BEFORE INSERT ON `journal_entries`
WHEN EXISTS (SELECT 1 FROM journal_entries WHERE id = NEW.id AND status = 'posted')
BEGIN
  SELECT RAISE(ABORT, 'posted journal entry is immutable; cannot be replaced');
END;

CREATE TRIGGER `journal_entries_post_balanced`
BEFORE UPDATE OF `status` ON `journal_entries`
WHEN OLD.status = 'draft' AND NEW.status = 'posted'
BEGIN
  SELECT RAISE(ABORT, 'journal entry needs at least two lines to post')
  WHERE (SELECT count(*) FROM journal_lines WHERE entry_id = NEW.id) < 2;
  SELECT RAISE(ABORT, 'journal entry is unbalanced: debits must equal credits')
  WHERE (SELECT coalesce(sum(debit_cents), 0) - coalesce(sum(credit_cents), 0)
         FROM journal_lines WHERE entry_id = NEW.id) <> 0;
  SELECT RAISE(ABORT, 'fiscal period is closed for this entry date')
  WHERE EXISTS (
    SELECT 1 FROM fiscal_periods
    WHERE status IN ('closed', 'locked')
      AND NEW.entry_date BETWEEN start_date AND end_date
  );
END;

CREATE TRIGGER `journal_entries_posted_no_delete`
BEFORE DELETE ON `journal_entries`
WHEN OLD.status = 'posted'
BEGIN
  SELECT RAISE(ABORT, 'posted journal entry is immutable; post a reversing entry instead');
END;

CREATE TRIGGER `journal_entries_posted_no_update`
BEFORE UPDATE ON `journal_entries`
WHEN OLD.status = 'posted'
BEGIN
  SELECT RAISE(ABORT, 'posted journal entry is immutable; post a reversing entry instead');
END;

CREATE TABLE `journal_lines` (
	`id` text PRIMARY KEY NOT NULL,
	`entry_id` text NOT NULL,
	`line_no` integer NOT NULL,
	`account_id` text NOT NULL,
	`fund_id` text NOT NULL,
	`functional_class` text,
	`debit_cents` integer DEFAULT 0 NOT NULL,
	`credit_cents` integer DEFAULT 0 NOT NULL,
	`memo` text,
	FOREIGN KEY (`entry_id`) REFERENCES `journal_entries`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`account_id`) REFERENCES `accounts`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`fund_id`) REFERENCES `funds`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "journal_lines_debit_nonneg" CHECK("journal_lines"."debit_cents" >= 0),
	CONSTRAINT "journal_lines_debit_int" CHECK(typeof("journal_lines"."debit_cents") = 'integer'),
	CONSTRAINT "journal_lines_credit_int" CHECK(typeof("journal_lines"."credit_cents") = 'integer'),
	CONSTRAINT "journal_lines_credit_nonneg" CHECK("journal_lines"."credit_cents" >= 0),
	CONSTRAINT "journal_lines_one_side" CHECK(("journal_lines"."debit_cents" = 0) <> ("journal_lines"."credit_cents" = 0)),
	CONSTRAINT "journal_lines_functional_class_check" CHECK("journal_lines"."functional_class" IS NULL OR "journal_lines"."functional_class" IN ('program', 'mgmt_general', 'fundraising'))
);

CREATE INDEX `journal_lines_account_idx` ON `journal_lines` (`account_id`);

CREATE UNIQUE INDEX `journal_lines_entry_line_uq` ON `journal_lines` (`entry_id`,`line_no`);

CREATE INDEX `journal_lines_fund_idx` ON `journal_lines` (`fund_id`);

CREATE TRIGGER `journal_lines_no_rekey_onto_posted`
BEFORE UPDATE OF `id`, `entry_id`, `line_no` ON `journal_lines`
WHEN EXISTS (
  SELECT 1 FROM journal_lines l JOIN journal_entries e ON e.id = l.entry_id
  WHERE e.status = 'posted' AND l.id <> OLD.id
    AND (l.id = NEW.id OR (l.entry_id = NEW.entry_id AND l.line_no = NEW.line_no))
)
BEGIN
  SELECT RAISE(ABORT, 'posted journal line is immutable; cannot be replaced');
END;

CREATE TRIGGER `journal_lines_no_replace_posted`
BEFORE INSERT ON `journal_lines`
WHEN EXISTS (
  SELECT 1 FROM journal_lines l JOIN journal_entries e ON e.id = l.entry_id
  WHERE e.status = 'posted' AND (l.id = NEW.id OR (l.entry_id = NEW.entry_id AND l.line_no = NEW.line_no))
)
BEGIN
  SELECT RAISE(ABORT, 'posted journal line is immutable; cannot be replaced');
END;

CREATE TRIGGER `journal_lines_posted_no_delete`
BEFORE DELETE ON `journal_lines`
WHEN (SELECT status FROM journal_entries WHERE id = OLD.entry_id) = 'posted'
BEGIN
  SELECT RAISE(ABORT, 'posted journal line is immutable');
END;

CREATE TRIGGER `journal_lines_posted_no_insert`
BEFORE INSERT ON `journal_lines`
WHEN (SELECT status FROM journal_entries WHERE id = NEW.entry_id) = 'posted'
BEGIN
  SELECT RAISE(ABORT, 'posted journal entry is immutable; cannot add lines');
END;

CREATE TRIGGER `journal_lines_posted_no_update`
BEFORE UPDATE ON `journal_lines`
WHEN (SELECT status FROM journal_entries WHERE id = OLD.entry_id) = 'posted'
  OR (SELECT status FROM journal_entries WHERE id = NEW.entry_id) = 'posted'
BEGIN
  SELECT RAISE(ABORT, 'posted journal line is immutable');
END;

CREATE TABLE local_receipt_files (id TEXT PRIMARY KEY, mime_type TEXT NOT NULL, body BLOB NOT NULL);

CREATE TABLE luma_guests (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 guest_id TEXT NOT NULL,
 email TEXT NOT NULL,
 name TEXT,
 status TEXT NOT NULL,
 registered_at TEXT,
 checked_in_at TEXT,
 member_id TEXT,
 updated_at INTEGER NOT NULL,
 PRIMARY KEY(event_id, guest_id)
) WITHOUT ROWID;

CREATE INDEX luma_guests_email ON luma_guests(email);

CREATE TABLE luma_links (
 event_id TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
 no_luma INTEGER NOT NULL DEFAULT 0 CHECK(no_luma IN (0,1)),
 luma_event_id TEXT,
 url TEXT,
 push_pending INTEGER NOT NULL DEFAULT 0 CHECK(push_pending IN (0,1)),
 pushed_at INTEGER,
 sync_error TEXT
, edited_at INTEGER, notes_at INTEGER);

CREATE UNIQUE INDEX luma_links_luma_event ON luma_links(luma_event_id) WHERE luma_event_id IS NOT NULL;

CREATE INDEX luma_links_pending ON luma_links(push_pending) WHERE push_pending = 1;

CREATE TABLE luma_milestones (
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 milestone TEXT NOT NULL CHECK(milestone IN ('half_full','sold_out','waitlist')),
 fired_at INTEGER NOT NULL,
 PRIMARY KEY(event_id, milestone)
) WITHOUT ROWID;

CREATE TABLE luma_settings (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 plan TEXT NOT NULL DEFAULT 'none' CHECK(plan IN ('none','free','plus')),
 webhook_id TEXT,
 updated_at INTEGER,
 updated_by TEXT REFERENCES users(id)
, plan_in_use TEXT NOT NULL DEFAULT 'none' CHECK(plan_in_use IN ('none','free','plus')));

CREATE TABLE luma_status (
 event_id TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
 registered INTEGER,
 capacity INTEGER,
 registration TEXT CHECK(registration IN ('open','waitlist','sold_out','closed')),
 approval_required INTEGER CHECK(approval_required IN (0,1)),
 starts_at TEXT,
 ends_at TEXT,
 ok_at INTEGER,
 checked_at INTEGER,
 error TEXT,
 guests_error TEXT,
 next_check_at INTEGER
);

CREATE INDEX luma_status_due ON luma_status(next_check_at) WHERE next_check_at IS NOT NULL;

CREATE TABLE luma_webhook_events (
 id TEXT PRIMARY KEY,
 type TEXT NOT NULL,
 event_id TEXT,
 received_at INTEGER NOT NULL,
 outcome TEXT NOT NULL
);

CREATE TABLE match_reviews (
 id TEXT PRIMARY KEY,
 attendee_id TEXT REFERENCES attendees(id) ON DELETE SET NULL,
 email TEXT NOT NULL,
 guest_name TEXT NOT NULL,
 candidate_person_id TEXT NOT NULL,
 reason TEXT NOT NULL DEFAULT 'name',
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','confirmed','rejected','superseded')),
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER,
 batch_id TEXT REFERENCES import_batches(id) ON DELETE SET NULL,
 created_at INTEGER NOT NULL,
 UNIQUE(email, candidate_person_id)
);

CREATE INDEX match_reviews_attendee ON match_reviews(attendee_id);

CREATE INDEX match_reviews_pending ON match_reviews(created_at) WHERE status = 'pending';

CREATE TABLE meeting_note_attendees (
 meeting_id TEXT NOT NULL REFERENCES meeting_notes(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 PRIMARY KEY (meeting_id, user_id)
) WITHOUT ROWID;

CREATE TABLE meeting_note_item_events (
 item_id TEXT NOT NULL REFERENCES meeting_note_items(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 PRIMARY KEY (item_id, event_id)
) WITHOUT ROWID;

CREATE INDEX meeting_note_item_events_event ON meeting_note_item_events(event_id);

CREATE TABLE meeting_note_item_projects (
 item_id TEXT NOT NULL REFERENCES meeting_note_items(id) ON DELETE CASCADE,
 project_id TEXT NOT NULL REFERENCES buildspace_launchpad_projects(id) ON DELETE CASCADE,
 PRIMARY KEY (item_id, project_id)
) WITHOUT ROWID;

CREATE INDEX meeting_note_item_projects_project ON meeting_note_item_projects(project_id);

CREATE TABLE meeting_note_items (
 id TEXT PRIMARY KEY,
 meeting_id TEXT NOT NULL REFERENCES meeting_notes(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('decision','update','task')),
 certainty TEXT NOT NULL CHECK(certainty IN ('decided','proposed','unclear')),
 text TEXT NOT NULL CHECK(length(text) BETWEEN 1 AND 500),
 owner TEXT CHECK(length(owner) <= 100),
 due TEXT CHECK(length(due) <= 100),
 done INTEGER NOT NULL DEFAULT 0 CHECK(done IN (0,1) AND (done = 0 OR kind = 'task'))
);

CREATE INDEX meeting_note_items_meeting ON meeting_note_items(meeting_id, position);

CREATE TABLE meeting_note_parts (
 meeting_id TEXT NOT NULL REFERENCES meeting_notes(id) ON DELETE CASCADE,
 event_id TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
 part_sha TEXT NOT NULL,
 added_at INTEGER NOT NULL,
 PRIMARY KEY (meeting_id, event_id)
) WITHOUT ROWID;

CREATE INDEX meeting_note_parts_event ON meeting_note_parts(event_id);

CREATE TABLE meeting_notes (
 id TEXT PRIMARY KEY,
 title TEXT NOT NULL CHECK(length(title) BETWEEN 1 AND 200),
 starts_at INTEGER NOT NULL,
 ends_at INTEGER CHECK(ends_at IS NULL OR ends_at >= starts_at),
 kind TEXT NOT NULL CHECK(kind IN ('in_person','discord','written')),
 recorder_id TEXT NOT NULL REFERENCES users(id),
 event_id TEXT REFERENCES events(id) ON DELETE SET NULL,
 summary TEXT NOT NULL DEFAULT '' CHECK(length(summary) <= 4000),
 gaps TEXT NOT NULL DEFAULT '[]',
 status TEXT NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','shared','private')),
 restricted INTEGER NOT NULL DEFAULT 0 CHECK(restricted IN (0,1)),
 recording TEXT CHECK(recording IN ('recording','processing','failed','done')),
 recording_reason TEXT CHECK(length(recording_reason) <= 200),
 recording_at INTEGER,
 text_edited INTEGER NOT NULL DEFAULT 0 CHECK(text_edited IN (0,1)),
 officer_start INTEGER NOT NULL DEFAULT 0 CHECK(officer_start IN (0,1)),
 officer_end INTEGER NOT NULL DEFAULT 0 CHECK(officer_end IN (0,1)),
 officer_attendees INTEGER NOT NULL DEFAULT 0 CHECK(officer_attendees IN (0,1)),
 version INTEGER NOT NULL DEFAULT 1,
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 updated_by TEXT REFERENCES users(id)
);

CREATE INDEX meeting_notes_drafts ON meeting_notes(created_at) WHERE status = 'draft';

CREATE INDEX meeting_notes_starts ON meeting_notes(starts_at DESC, id DESC);

CREATE TABLE member_discord (
 discord_id TEXT PRIMARY KEY NOT NULL,
 person_id TEXT NOT NULL REFERENCES members_mirror(person_id) ON DELETE CASCADE,
 username TEXT NOT NULL
);

CREATE INDEX member_discord_person ON member_discord(person_id);

CREATE VIEW member_email AS
WITH best AS (
 SELECT DISTINCT email, person_id FROM (
  SELECT email, person_id, rank, min(rank) OVER (PARTITION BY email) AS top FROM (
   SELECT lower(trim(uw_email, char(9,10,13,32))) AS email, person_id, 1 AS rank FROM members_mirror
   UNION ALL SELECT lower(trim(json_extract(record_json, '$.cs_email'), char(9,10,13,32))), person_id, 2 FROM members_mirror
   UNION ALL SELECT lower(trim(json_extract(record_json, '$.personal_email'), char(9,10,13,32))), person_id, 3 FROM members_mirror
  ) WHERE email <> ''
 ) WHERE rank = top
), claim AS (SELECT email, count(*) AS people, min(person_id) AS person_id FROM best GROUP BY email)
SELECT email, person_id, 'email' AS via FROM claim WHERE people = 1
UNION ALL
SELECT a.email, a.person_id, 'alias' FROM member_emails a LEFT JOIN claim c ON c.email = a.email
 WHERE coalesce(c.people, 0) <> 1 AND a.person_id IN (SELECT person_id FROM members_mirror);

CREATE TABLE member_emails (
 email TEXT PRIMARY KEY CHECK(email = lower(email)),
 person_id TEXT NOT NULL,
 confirmed_by TEXT REFERENCES users(id),
 confirmed_at INTEGER NOT NULL
);

CREATE INDEX member_emails_person ON member_emails(person_id);

CREATE TRIGGER officer_links_email_delete AFTER DELETE ON member_emails BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;

CREATE TRIGGER officer_links_email_insert AFTER INSERT ON member_emails BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;

CREATE TRIGGER officer_links_email_update AFTER UPDATE ON member_emails BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;

CREATE TABLE member_flags (
 person_id TEXT PRIMARY KEY,
 potential_alum_at INTEGER,
 potential_alum_by TEXT,
 note TEXT,
 name TEXT
);

CREATE TABLE member_merges (
 id TEXT PRIMARY KEY,
 kept_id TEXT NOT NULL,
 extra_id TEXT NOT NULL CHECK(extra_id <> kept_id),
 state TEXT NOT NULL CHECK(state IN ('merging','merged','undoing')),
 started_at INTEGER NOT NULL,
 started_by TEXT,
 undo_until INTEGER NOT NULL,
 plan_json TEXT NOT NULL CHECK(json_valid(plan_json)),
 local_json TEXT NOT NULL CHECK(json_valid(local_json)),
 undo_json TEXT CHECK(undo_json IS NULL OR json_valid(undo_json)),
 expires_at INTEGER,
 revision INTEGER NOT NULL DEFAULT 0,
 tries INTEGER NOT NULL DEFAULT 0,
 problem TEXT, moved_json TEXT CHECK(moved_json IS NULL OR json_valid(moved_json)),
 CHECK((state = 'undoing') = (undo_json IS NOT NULL)),
 CHECK(state <> 'merged' OR expires_at IS NULL),
 CHECK(state <> 'merged' OR problem IS NULL)
);

CREATE TABLE member_status (
 person_id TEXT PRIMARY KEY,
 state TEXT NOT NULL CHECK(state IN ('removing','removed','restored','expired')),
 removed_at INTEGER NOT NULL,
 removed_by TEXT,
 undo_until INTEGER NOT NULL,
 snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json)),
 undo_json TEXT CHECK(undo_json IS NULL OR json_valid(undo_json)),
 registered_again TEXT,
 unanswered_at INTEGER,
 mismatch TEXT CHECK(mismatch IN ('back','gone')),
 CHECK(state <> 'expired' OR snapshot_json = '{}')
);

CREATE TABLE members_generation (id INTEGER PRIMARY KEY CHECK(id=1), generation INTEGER NOT NULL);

CREATE TABLE members_mirror (
 person_id TEXT PRIMARY KEY,
 first_name TEXT NOT NULL,
 last_name TEXT NOT NULL,
 uw_email TEXT,
 major TEXT,
 grad_year TEXT,
 campus TEXT,
 join_date TEXT NOT NULL,
 has_been_officer INTEGER NOT NULL CHECK(has_been_officer IN (0,1)),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);

CREATE INDEX members_filters ON members_mirror(campus,grad_year,has_been_officer);

CREATE INDEX members_joined ON members_mirror(join_date DESC,person_id);

CREATE TRIGGER members_generation_delete AFTER DELETE ON members_mirror BEGIN UPDATE members_generation SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER members_generation_insert AFTER INSERT ON members_mirror BEGIN UPDATE members_generation SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER members_generation_update AFTER UPDATE ON members_mirror BEGIN UPDATE members_generation SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER officer_links_member_delete AFTER DELETE ON members_mirror BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;

CREATE TRIGGER officer_links_member_insert AFTER INSERT ON members_mirror BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;

CREATE TRIGGER officer_links_member_update AFTER UPDATE ON members_mirror BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;

CREATE TABLE members_submissions_mirror (
 submission_id TEXT PRIMARY KEY,
 person_id TEXT NOT NULL REFERENCES members_mirror(person_id) ON DELETE CASCADE,
 payload_json TEXT NOT NULL CHECK(json_valid(payload_json)),
 received_at TEXT NOT NULL
);

CREATE TABLE merged_members (
 old_id TEXT NOT NULL,
 old_joined TEXT NOT NULL,
 person_id TEXT NOT NULL CHECK(person_id <> old_id),
 person_joined TEXT NOT NULL,
 merge_id TEXT NOT NULL,
 merged_at INTEGER NOT NULL,
 trace_json TEXT NOT NULL CHECK(json_valid(trace_json)),
 PRIMARY KEY(old_id, old_joined)
);

CREATE INDEX merged_members_person ON merged_members(person_id);

CREATE TABLE mutation_guards (id TEXT PRIMARY KEY, ok INTEGER NOT NULL CHECK(ok = 1));

CREATE TABLE `oauth_clients` (
	`id` text PRIMARY KEY NOT NULL,
	`name` text NOT NULL,
	`redirect_uris` text NOT NULL,
	`created_at` integer NOT NULL
);

CREATE TABLE `oauth_codes` (
	`code_hash` text PRIMARY KEY NOT NULL,
	`client_id` text NOT NULL,
	`user_id` text NOT NULL,
	`redirect_uri` text NOT NULL,
	`code_challenge` text NOT NULL,
	`expires_at` integer NOT NULL,
	-- Redeemed codes are kept (for an hour past expiry) so a replay can be told from a typo:
	-- presenting a used code again revokes the grant it produced (RFC 6749 §4.1.2).
	`used_at` integer,
	`grant_id` text,
	FOREIGN KEY (`client_id`) REFERENCES `oauth_clients`(`id`) ON UPDATE no action ON DELETE cascade,
	FOREIGN KEY (`user_id`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE cascade
);

CREATE INDEX oauth_codes_client ON oauth_codes(client_id);

CREATE TABLE `oauth_grants` (
	`id` text PRIMARY KEY NOT NULL,
	`client_id` text NOT NULL,
	`user_id` text NOT NULL,
	`access_hash` text NOT NULL,
	`access_expires_at` integer NOT NULL,
	`refresh_hash` text NOT NULL,
	`refresh_expires_at` integer NOT NULL,
	-- The refresh token this one replaced: presenting it again means it leaked (RFC 9700).
	`prev_refresh_hash` text,
	-- When the refresh token last rotated: a replay of the previous one within a few seconds
	-- is a concurrent refresh by the same client, not a leak.
	`rotated_at` integer,
	`created_at` integer NOT NULL,
	`last_used_at` integer,
	`revoked_at` integer,
	FOREIGN KEY (`client_id`) REFERENCES `oauth_clients`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`user_id`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action
);

CREATE UNIQUE INDEX `oauth_grants_access` ON `oauth_grants` (`access_hash`);

CREATE INDEX oauth_grants_client ON oauth_grants(client_id);

CREATE INDEX `oauth_grants_prev_refresh` ON `oauth_grants` (`prev_refresh_hash`);

CREATE UNIQUE INDEX `oauth_grants_refresh` ON `oauth_grants` (`refresh_hash`);

CREATE INDEX `oauth_grants_user` ON `oauth_grants` (`user_id`);

CREATE TABLE `oauth_refresh_history` (
	`refresh_hash` text PRIMARY KEY NOT NULL,
	`grant_id` text NOT NULL,
	`rotated_at` integer NOT NULL,
	FOREIGN KEY (`grant_id`) REFERENCES `oauth_grants`(`id`) ON UPDATE no action ON DELETE cascade
);

CREATE INDEX `oauth_refresh_history_grant` ON `oauth_refresh_history` (`grant_id`);

CREATE VIEW officer_address AS
SELECT id AS user_id, lower(trim(school_email, char(9,10,13,32))) AS email, 1 AS rank FROM users WHERE trim(school_email, char(9,10,13,32)) <> ''
UNION ALL SELECT id, lower(trim(personal_email, char(9,10,13,32))), 2 FROM users WHERE trim(personal_email, char(9,10,13,32)) <> ''
UNION ALL SELECT id, lower(trim(email, char(9,10,13,32))), 3 FROM users WHERE trim(email, char(9,10,13,32)) <> '';

CREATE VIEW officer_address_member AS
SELECT a.user_id, CASE WHEN min(m.person_id) = max(m.person_id) THEN min(m.person_id) END AS person_id
FROM officer_address a JOIN member_email m ON m.email = a.email GROUP BY a.user_id;

CREATE TABLE officer_calendars (
 user_id TEXT PRIMARY KEY REFERENCES users(id),
 google_calendar_id TEXT UNIQUE, acl_rule_id TEXT, shared_to TEXT,
 name TEXT NOT NULL DEFAULT '', owner_subject TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL DEFAULT 'creating' CHECK(state IN ('creating','ready','problem','offboarded','deleted')),
 offboarded_at INTEGER, delete_after INTEGER,
 next_attempt_at INTEGER NOT NULL DEFAULT 0, attempts INTEGER NOT NULL DEFAULT 0
);

CREATE TRIGGER officer_calendar_delivery AFTER UPDATE OF google_calendar_id ON officer_calendars BEGIN
 UPDATE org_cal_invite_state SET generation=generation+1;
END;

CREATE TABLE officer_link_changes (user_id TEXT PRIMARY KEY REFERENCES users(id), changes INTEGER NOT NULL);

CREATE VIEW officer_link_claim AS
SELECT l.user_id, l.person_id, l.paused IS NULL AS active
FROM officer_links l JOIN members_mirror m ON m.person_id = l.person_id AND m.join_date = l.join_date
WHERE l.paused IS NULL OR l.paused = 'emails';

CREATE TABLE officer_links (
 user_id TEXT PRIMARY KEY REFERENCES users(id),
 person_id TEXT NOT NULL,
 join_date TEXT NOT NULL,
 linked_by TEXT REFERENCES users(id),
 linked_at INTEGER NOT NULL,
 paused TEXT CHECK(paused IN ('emails','removed','registered_again','returned')),
 paused_at INTEGER,
 revision TEXT NOT NULL,
 CHECK((paused IS NULL) = (paused_at IS NULL))
);

CREATE INDEX officer_links_person ON officer_links(person_id);

CREATE TRIGGER officer_links_deleted AFTER DELETE ON officer_links BEGIN INSERT INTO officer_link_changes(user_id, changes) VALUES(OLD.user_id, 1) ON CONFLICT(user_id) DO UPDATE SET changes = changes + 1; END;

CREATE TRIGGER officer_links_inserted AFTER INSERT ON officer_links BEGIN INSERT INTO officer_link_changes(user_id, changes) VALUES(NEW.user_id, 1) ON CONFLICT(user_id) DO UPDATE SET changes = changes + 1; END;

CREATE TRIGGER officer_links_updated AFTER UPDATE ON officer_links BEGIN INSERT INTO officer_link_changes(user_id, changes) VALUES(NEW.user_id, 1) ON CONFLICT(user_id) DO UPDATE SET changes = changes + 1; END;

CREATE TABLE officer_links_check (id INTEGER PRIMARY KEY CHECK(id = 1), due INTEGER NOT NULL);

CREATE VIEW officer_member AS
SELECT a.user_id, CASE WHEN l.person_id IS NULL OR l.person_id = a.person_id THEN a.person_id END AS person_id
FROM officer_address_member a LEFT JOIN officer_link_claim l ON l.user_id = a.user_id
UNION ALL
SELECT user_id, person_id FROM officer_link_claim WHERE active AND user_id NOT IN (SELECT user_id FROM officer_address_member);

CREATE TABLE "officer_profiles" (
 user_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 phone TEXT NOT NULL CHECK(length(trim(phone)) > 0),
 birthday TEXT NOT NULL CHECK(birthday GLOB '[0-1][0-9]-[0-3][0-9]'),
 preferred_name TEXT, pronouns TEXT, grad_date TEXT, title TEXT, start_term TEXT, linkedin TEXT,
 calendar_delivery_mode TEXT NOT NULL DEFAULT 'ics' CHECK(calendar_delivery_mode IN ('ics','google'))
, team TEXT);

CREATE TABLE officer_subteams (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 subteam_id TEXT NOT NULL REFERENCES subteams(id),
 PRIMARY KEY(user_id, subteam_id)
) WITHOUT ROWID;

CREATE INDEX officer_subteams_team ON officer_subteams(subteam_id);

CREATE TRIGGER org_cal_invite_teams_del AFTER DELETE ON officer_subteams BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;

CREATE TRIGGER org_cal_invite_teams_ins AFTER INSERT ON officer_subteams BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;

CREATE TABLE org_cal_acl_state (id INTEGER PRIMARY KEY CHECK(id=1), generation INTEGER NOT NULL DEFAULT 0);

CREATE TABLE org_cal_channels (
 calendar_ref TEXT PRIMARY KEY CHECK(calendar_ref IN ('internal','external','programs','events','inbox')),
 channel_id TEXT NOT NULL UNIQUE, resource_id TEXT NOT NULL, token_hash TEXT NOT NULL,
 address TEXT NOT NULL, expires_at INTEGER NOT NULL, created_at INTEGER NOT NULL,
 confirmed_at INTEGER, last_message_at INTEGER
);

CREATE TABLE org_cal_copies (
 event_id TEXT NOT NULL, occurrence TEXT NOT NULL DEFAULT '', user_id TEXT NOT NULL,
 calendar_id TEXT NOT NULL, copy_id TEXT NOT NULL, hash TEXT NOT NULL,
 PRIMARY KEY(event_id,occurrence,user_id)
);

CREATE TABLE org_cal_events (
 id TEXT PRIMARY KEY, calendar_key TEXT NOT NULL REFERENCES org_calendars(key),
 title TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', location TEXT NOT NULL DEFAULT '',
 starts_at TEXT, ends_at TEXT, all_day INTEGER NOT NULL DEFAULT 0,
 tentative_from TEXT, tentative_to TEXT, rrule TEXT,
 reminders TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(reminders)), send_invites INTEGER NOT NULL DEFAULT 0,
 source_kind TEXT NOT NULL DEFAULT 'manual' CHECK(source_kind IN ('manual','event','program')),
 source_id TEXT, google_event_id TEXT, google_etag TEXT,
 created_by TEXT REFERENCES users(id), updated_by TEXT REFERENCES users(id),
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, deleted_at INTEGER,
 revision INTEGER NOT NULL DEFAULT 1, recurrence TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(recurrence)), timezone TEXT NOT NULL DEFAULT 'America/Los_Angeles', attendee_status TEXT NOT NULL DEFAULT '{}', google_calendar_key TEXT REFERENCES org_calendars(key), pushed_hash TEXT, invite_hash TEXT, origin TEXT NOT NULL DEFAULT 'dashboard' CHECK(origin IN ('dashboard','inbound')), inbound_google_id TEXT, organizer_email TEXT, guests_can_invite INTEGER NOT NULL DEFAULT 0 CHECK(guests_can_invite IN (0,1)), kind TEXT NOT NULL DEFAULT 'meeting' CHECK(kind IN ('meeting','deadline')), done INTEGER NOT NULL DEFAULT 0 CHECK(done IN (0,1)),
 CHECK((starts_at IS NOT NULL AND ends_at IS NOT NULL) OR (tentative_from IS NOT NULL AND tentative_to >= tentative_from)),
 UNIQUE(source_kind,source_id), UNIQUE(calendar_key,google_event_id)
);

CREATE UNIQUE INDEX org_cal_events_inbound ON org_cal_events(inbound_google_id) WHERE inbound_google_id IS NOT NULL;

CREATE INDEX org_cal_events_range_idx ON org_cal_events(calendar_key,starts_at) WHERE deleted_at IS NULL;

CREATE TABLE org_cal_guest_changes (
 event_id TEXT NOT NULL REFERENCES org_cal_events(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id), old_address TEXT NOT NULL,
 status TEXT, revision INTEGER NOT NULL,
 PRIMARY KEY(event_id,user_id)
);

CREATE TABLE org_cal_inbox_state (id INTEGER PRIMARY KEY CHECK(id=1), sync_token TEXT, last_import_at INTEGER);

CREATE TABLE org_cal_invite_state (id INTEGER PRIMARY KEY CHECK(id=1), generation INTEGER NOT NULL DEFAULT 0);

CREATE TABLE "org_cal_invitees" (
 event_id TEXT NOT NULL REFERENCES org_cal_events(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('subteam','user','email','all')), ref TEXT NOT NULL,
 PRIMARY KEY(event_id,kind,ref)
);

CREATE TABLE org_cal_old_channels (
 channel_id TEXT PRIMARY KEY, calendar_ref TEXT NOT NULL, resource_id TEXT NOT NULL,
 token_hash TEXT NOT NULL, stop_after INTEGER NOT NULL
);

CREATE TABLE org_cal_outbox (
 event_id TEXT PRIMARY KEY REFERENCES org_cal_events(id) ON DELETE CASCADE,
 revision INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
 next_attempt_at INTEGER NOT NULL DEFAULT 0, last_error TEXT
);

CREATE TABLE org_cal_overrides (
 calendar_key TEXT NOT NULL REFERENCES org_calendars(key), google_event_id TEXT NOT NULL,
 master_google_id TEXT NOT NULL, original_start TEXT NOT NULL, payload TEXT NOT NULL CHECK(json_valid(payload)),
 PRIMARY KEY(calendar_key,google_event_id)
);

CREATE TABLE org_cal_sync_state (
 calendar_key TEXT PRIMARY KEY REFERENCES org_calendars(key), sync_token TEXT
);

CREATE TABLE org_calendars (
 key TEXT PRIMARY KEY CHECK(key IN ('internal','external','programs','events')),
 name TEXT NOT NULL, google_calendar_id TEXT, hue TEXT NOT NULL, locked INTEGER NOT NULL CHECK(locked IN (0,1))
, title_prefix TEXT NOT NULL DEFAULT '');

CREATE TABLE org_google_account (
 id INTEGER PRIMARY KEY CHECK(id=1), subject TEXT NOT NULL, email TEXT NOT NULL,
 sealed_refresh TEXT NOT NULL, sealed_access TEXT NOT NULL, expires_at INTEGER NOT NULL, connected_by TEXT REFERENCES users(id)
, oauth_client_id TEXT);

CREATE TABLE owner_access_emails (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 email TEXT NOT NULL CHECK(email = lower(trim(email)) AND instr(email, '@') > 1),
 PRIMARY KEY(user_id, email)
) WITHOUT ROWID;

CREATE VIEW person_events AS
WITH person_email AS (
 SELECT email, 'member' AS kind, person_id, 0 AS rank FROM member_email
 UNION ALL SELECT email, 'attendee', id, 10 FROM attendees
), officer_match AS MATERIALIZED (
 SELECT user_id, person_id FROM officer_member
), officer_person AS (
 SELECT user_id, 'member' AS kind, person_id FROM officer_match
 UNION ALL SELECT user_id, 'attendee', person_id FROM (
  SELECT u.user_id, a.id AS person_id, min(u.rank) FROM officer_address u JOIN attendees a ON a.email = u.email
  WHERE u.user_id NOT IN (SELECT user_id FROM officer_match) GROUP BY u.user_id
 )
), luma_host AS (
 SELECT l.event_id, l.host_id, p.kind, p.person_id, min(p.rank) FROM event_luma_hosts l JOIN person_email p ON p.email = l.email GROUP BY l.event_id, l.host_id
)
SELECT person_kind, person_id, event_id, max(rsvp) AS rsvp, max(attended) AS attended, max(hosted) AS hosted FROM (
 SELECT CASE WHEN member_id IS NOT NULL THEN 'member' ELSE 'attendee' END AS person_kind, coalesce(member_id, attendee_id) AS person_id, event_id, rsvp, attended, 0 AS hosted FROM guest_rsvp
 UNION ALL SELECT o.kind, o.person_id, h.event_id, 0, 0, 1 FROM event_host_officers h JOIN officer_person o ON o.user_id = h.user_id
 UNION ALL SELECT kind, person_id, event_id, 0, 0, 1 FROM luma_host
) WHERE person_id IS NOT NULL GROUP BY person_kind, person_id, event_id;

CREATE TABLE program_exceptions (
 program_id TEXT NOT NULL REFERENCES programs(id) ON DELETE CASCADE, on_date TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('skip','move')), new_starts_at TEXT, new_ends_at TEXT, new_location TEXT,
 CHECK(kind='skip' OR (new_starts_at IS NOT NULL AND new_ends_at IS NOT NULL)), PRIMARY KEY(program_id,on_date)
);

CREATE TABLE program_tracks (id TEXT PRIMARY KEY, key TEXT NOT NULL UNIQUE, name TEXT NOT NULL, hue TEXT NOT NULL);

CREATE TABLE programs (
 id TEXT PRIMARY KEY, track_id TEXT NOT NULL REFERENCES program_tracks(id), name TEXT NOT NULL,
 weekday INTEGER NOT NULL CHECK(weekday BETWEEN 0 AND 6), start_time TEXT NOT NULL,
 duration_min INTEGER NOT NULL CHECK(duration_min BETWEEN 1 AND 1440),
 location TEXT NOT NULL DEFAULT '', starts_on TEXT NOT NULL, ends_on TEXT NOT NULL CHECK(ends_on>=starts_on),
 description TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);

CREATE TABLE purchase_request_token_creators (
 request_id TEXT NOT NULL REFERENCES purchase_requests(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 PRIMARY KEY (request_id, user_id)
) WITHOUT ROWID;

CREATE TABLE `purchase_requests` (
	`id` text PRIMARY KEY NOT NULL,
	`number` text NOT NULL,
	`requester_id` text NOT NULL,
	`type` text NOT NULL,
	`title` text NOT NULL,
	`vendor` text NOT NULL,
	`item_url` text,
	`quantity` integer DEFAULT 1 NOT NULL,
	`unit_cost_cents` integer NOT NULL,
	`tax_ship_cents` integer DEFAULT 0 NOT NULL,
	`total_cents` integer NOT NULL,
	`actual_total_cents` integer,
	`expense_account_id` text NOT NULL,
	`fund_id` text NOT NULL,
	`event_id` text,
	`functional_class` text DEFAULT 'program' NOT NULL,
	`justification` text NOT NULL,
	`needed_by` text,
	`status` text DEFAULT 'draft' NOT NULL,
	`submitted_at` integer,
	`decided_at` integer,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	`updated_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`requester_id`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`expense_account_id`) REFERENCES `accounts`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`fund_id`) REFERENCES `funds`(`id`) ON UPDATE no action ON DELETE no action,
	FOREIGN KEY (`event_id`) REFERENCES `events`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "purchase_requests_type_check" CHECK("purchase_requests"."type" IN ('reimbursement', 'club_purchase')),
	CONSTRAINT "purchase_requests_status_check" CHECK("purchase_requests"."status" IN ('draft', 'submitted', 'approved', 'denied', 'fulfilling', 'fulfilled', 'reimbursed', 'closed', 'cancelled')),
	CONSTRAINT "purchase_requests_fc_check" CHECK("purchase_requests"."functional_class" IN ('program', 'mgmt_general', 'fundraising')),
	CONSTRAINT "purchase_requests_qty_pos" CHECK("purchase_requests"."quantity" > 0),
	CONSTRAINT "purchase_requests_qty_int" CHECK(typeof("purchase_requests"."quantity") = 'integer'),
	CONSTRAINT "purchase_requests_unit_int" CHECK(typeof("purchase_requests"."unit_cost_cents") = 'integer'),
	CONSTRAINT "purchase_requests_taxship_int" CHECK(typeof("purchase_requests"."tax_ship_cents") = 'integer'),
	CONSTRAINT "purchase_requests_total_int" CHECK(typeof("purchase_requests"."total_cents") = 'integer'),
	CONSTRAINT "purchase_requests_actual_int" CHECK("purchase_requests"."actual_total_cents" IS NULL OR typeof("purchase_requests"."actual_total_cents") = 'integer'),
	CONSTRAINT "purchase_requests_actual_nonneg" CHECK("purchase_requests"."actual_total_cents" IS NULL OR "purchase_requests"."actual_total_cents" >= 0),
	CONSTRAINT "purchase_requests_unit_nonneg" CHECK("purchase_requests"."unit_cost_cents" >= 0),
	CONSTRAINT "purchase_requests_taxship_nonneg" CHECK("purchase_requests"."tax_ship_cents" >= 0),
	CONSTRAINT "purchase_requests_total" CHECK("purchase_requests"."total_cents" = "purchase_requests"."quantity" * "purchase_requests"."unit_cost_cents" + "purchase_requests"."tax_ship_cents")
);

CREATE INDEX purchase_requests_created_id_idx ON purchase_requests(created_at, id);

CREATE INDEX purchase_requests_needed_by_idx ON purchase_requests(needed_by, id) WHERE needed_by IS NOT NULL;

CREATE UNIQUE INDEX `purchase_requests_number_unique` ON `purchase_requests` (`number`);

CREATE INDEX `purchase_requests_requester_idx` ON `purchase_requests` (`requester_id`);

CREATE INDEX `purchase_requests_status_idx` ON `purchase_requests` (`status`);

CREATE TABLE `reflections` (
	`id` text PRIMARY KEY NOT NULL,
	`event_id` text NOT NULL,
	`email` text NOT NULL,
	`submitted_at` integer NOT NULL,
	`rating` integer,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`event_id`) REFERENCES `events`(`id`) ON UPDATE no action ON DELETE cascade,
	CONSTRAINT "reflections_email_lower" CHECK("reflections"."email" = lower("reflections"."email")),
	CONSTRAINT "reflections_rating_range" CHECK("reflections"."rating" IS NULL OR "reflections"."rating" BETWEEN 1 AND 5)
);

CREATE UNIQUE INDEX `reflections_event_email_uq` ON `reflections` (`event_id`,`email`);

CREATE TABLE `request_counters` (
	`fiscal_year` integer PRIMARY KEY NOT NULL,
	`last` integer NOT NULL,
	CONSTRAINT "request_counters_last_nonneg" CHECK(`last` >= 0)
);

CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL);

CREATE TABLE `service_tokens` (
	`id` text PRIMARY KEY NOT NULL,
	`name` text NOT NULL,
	`token_hash` text NOT NULL,
	`prefix` text NOT NULL,
	`scopes` text NOT NULL,
	`created_by` text NOT NULL,
	`last_used_at` integer,
	`expires_at` integer,
	`revoked_at` integer,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	FOREIGN KEY (`created_by`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE no action,
	CONSTRAINT "service_tokens_scopes_json" CHECK(json_valid("service_tokens"."scopes"))
);

CREATE UNIQUE INDEX `service_tokens_token_hash_unique` ON `service_tokens` (`token_hash`);

CREATE TABLE `sessions` (
	`id` text PRIMARY KEY NOT NULL,
	`user_id` text NOT NULL,
	`expires_at` integer NOT NULL,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	`user_agent` text,
	FOREIGN KEY (`user_id`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE cascade
);

CREATE INDEX `sessions_user_idx` ON `sessions` (`user_id`);

CREATE TABLE subteams (
 id TEXT PRIMARY KEY NOT NULL,
 name TEXT NOT NULL UNIQUE CHECK(length(trim(name)) > 0)
, handles_design INTEGER NOT NULL DEFAULT 0 CHECK(handles_design IN (0,1)));

CREATE TABLE team_permissions (
    subteam_id TEXT NOT NULL REFERENCES subteams(id) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    PRIMARY KEY (subteam_id, permission)
) WITHOUT ROWID;

CREATE TABLE token_sealing_key_check (
 id INTEGER PRIMARY KEY CHECK(id=1),
 fingerprint TEXT NOT NULL,
 recorded_at INTEGER NOT NULL
);

CREATE TABLE user_prefs (
 user_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 widget_layout TEXT NOT NULL CHECK(json_valid(widget_layout) AND json_type(widget_layout) = 'array'),
 updated_at INTEGER NOT NULL
, timezone_mode TEXT NOT NULL DEFAULT 'club' CHECK(timezone_mode IN ('club','auto','manual')), timezone TEXT NOT NULL DEFAULT '', dashboard_tutorial_seen INTEGER NOT NULL DEFAULT 0, sidebar_width INTEGER NOT NULL DEFAULT 0, tour_version INTEGER NOT NULL DEFAULT 0);

CREATE TABLE "users" (
	`id` text PRIMARY KEY NOT NULL,
	`discord_id` text NOT NULL,
	`name` text NOT NULL,
	`email` text,
	`avatar_url` text,
	`role` text DEFAULT 'officer' NOT NULL,
 `is_owner` integer DEFAULT 0 NOT NULL CHECK(is_owner IN (0,1)),
	`active` integer DEFAULT true NOT NULL,
	`title` text,
	`last_login_at` integer,
	`created_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL,
	`updated_at` integer DEFAULT (unixepoch('subsec') * 1000) NOT NULL, onboarding_version INTEGER NOT NULL DEFAULT 0, onboarding_step INTEGER NOT NULL DEFAULT 1, access_email TEXT CHECK(access_email IS NULL OR
 (access_email = lower(trim(access_email)) AND length(access_email) BETWEEN 3 AND 254 AND instr(access_email, '@') > 1)), school_email TEXT CHECK(school_email IS NULL OR
 (school_email = lower(trim(school_email)) AND length(school_email) BETWEEN 3 AND 254 AND instr(school_email, '@') > 1)), personal_email TEXT CHECK(personal_email IS NULL OR
 (personal_email = lower(trim(personal_email)) AND length(personal_email) BETWEEN 3 AND 254 AND instr(personal_email, '@') > 1)), access_use_personal INTEGER NOT NULL DEFAULT 0 CHECK(access_use_personal IN (0,1)), calendar_email TEXT CHECK(calendar_email IS NULL OR
 (calendar_email = lower(trim(calendar_email)) AND length(calendar_email) BETWEEN 3 AND 254 AND instr(calendar_email,'@') > 1)), calendar_mode TEXT NOT NULL DEFAULT 'invites' CHECK(calendar_mode IN ('invites','calendar')),
	CHECK(is_owner = 0 OR (role = 'leadership' AND active = 1)),
	CONSTRAINT "users_role_check" CHECK("role" IN ('leadership', 'director', 'officer'))
);

CREATE UNIQUE INDEX users_access_email ON users(access_email) WHERE access_email IS NOT NULL;

CREATE UNIQUE INDEX users_discord_id_unique ON users(discord_id);

CREATE TRIGGER access_sync_user_delete AFTER DELETE ON users BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER access_sync_user_insert AFTER INSERT ON users BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER access_sync_user_update AFTER UPDATE OF access_email,active,is_owner ON users BEGIN UPDATE access_sync_state SET generation=generation+1 WHERE id=1; END;

CREATE TRIGGER officer_calendar_mode AFTER UPDATE OF calendar_mode ON users BEGIN
 UPDATE org_cal_invite_state SET generation=generation+1;
 UPDATE officer_calendars SET next_attempt_at=0 WHERE user_id=new.id;
END;

CREATE TRIGGER officer_calendar_name AFTER UPDATE OF name ON users BEGIN
 UPDATE officer_calendars SET next_attempt_at=0 WHERE user_id=new.id;
END;

CREATE TRIGGER officer_calendar_roster AFTER UPDATE OF active,email,calendar_email ON users BEGIN
 UPDATE officer_calendars SET next_attempt_at=0 WHERE user_id=new.id;
END;

CREATE TRIGGER officer_links_account AFTER UPDATE OF school_email, personal_email, email ON users BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;

CREATE TRIGGER officer_links_account_moved AFTER UPDATE OF school_email, personal_email, email ON users
WHEN OLD.school_email IS NOT NEW.school_email OR OLD.personal_email IS NOT NEW.personal_email OR OLD.email IS NOT NEW.email
BEGIN
 UPDATE officer_links SET paused = 'emails', paused_at = CAST(unixepoch('subsec') * 1000 AS INTEGER), revision = lower(hex(randomblob(16))) WHERE user_id = NEW.id AND paused = 'removed';
END;

CREATE TRIGGER org_cal_acl_user_delete AFTER DELETE ON users BEGIN UPDATE org_cal_acl_state SET generation=generation+1; END;

CREATE TRIGGER org_cal_acl_user_insert AFTER INSERT ON users BEGIN UPDATE org_cal_acl_state SET generation=generation+1; END;

CREATE TRIGGER org_cal_acl_user_update AFTER UPDATE OF email,active ON users BEGIN UPDATE org_cal_acl_state SET generation=generation+1; END;

CREATE TRIGGER org_cal_invite_users_del AFTER DELETE ON users BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;

CREATE TRIGGER org_cal_invite_users_ins AFTER INSERT ON users BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;

CREATE TRIGGER org_cal_invite_users_upd AFTER UPDATE OF email, active, calendar_email ON users BEGIN UPDATE org_cal_invite_state SET generation=generation+1; END;

CREATE TRIGGER owner_access_emails_insert AFTER INSERT ON users
WHEN NEW.is_owner = 1 AND NEW.access_email IS NOT NULL
BEGIN INSERT OR IGNORE INTO owner_access_emails(user_id, email) VALUES(NEW.id, NEW.access_email); END;

CREATE TRIGGER owner_access_emails_update AFTER UPDATE OF access_email, is_owner ON users
WHEN NEW.is_owner = 1
BEGIN
 INSERT OR IGNORE INTO owner_access_emails(user_id, email) SELECT NEW.id, NEW.access_email WHERE NEW.access_email IS NOT NULL;
 INSERT OR IGNORE INTO owner_access_emails(user_id, email) SELECT NEW.id, OLD.access_email WHERE OLD.access_email IS NOT NULL AND OLD.is_owner = 1;
END;

CREATE TRIGGER users_access_email_insert BEFORE INSERT ON users
WHEN NEW.access_email IS NOT NULL
 AND EXISTS (SELECT 1 FROM invites WHERE accepted_at IS NULL AND access_email = NEW.access_email AND discord_id <> NEW.discord_id)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a pending invite'); END;

CREATE TRIGGER users_access_email_update BEFORE UPDATE OF access_email ON users
WHEN NEW.access_email IS NOT NULL
 AND EXISTS (SELECT 1 FROM invites WHERE accepted_at IS NULL AND access_email = NEW.access_email AND discord_id <> NEW.discord_id)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a pending invite'); END;

CREATE TRIGGER users_group_email_insert BEFORE INSERT ON users
WHEN NEW.access_email IS NOT NULL AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;

CREATE TRIGGER users_group_email_update BEFORE UPDATE OF access_email ON users
WHEN NEW.access_email IS NOT NULL AND EXISTS (SELECT 1 FROM invite_group_people WHERE email = NEW.access_email)
BEGIN SELECT RAISE(ABORT, 'access email belongs to a group invite'); END;

CREATE TRIGGER users_last_owner BEFORE UPDATE OF is_owner, role, active ON users
WHEN OLD.is_owner = 1 AND (NEW.is_owner = 0 OR NEW.role <> 'leadership' OR NEW.active <> 1)
 AND NOT EXISTS (SELECT 1 FROM users WHERE id <> OLD.id AND is_owner = 1)
BEGIN SELECT RAISE(ABORT, 'cannot remove last owner'); END;

CREATE TRIGGER users_last_owner_delete BEFORE DELETE ON users
WHEN OLD.is_owner = 1 AND NOT EXISTS (SELECT 1 FROM users WHERE id <> OLD.id AND is_owner = 1)
BEGIN SELECT RAISE(ABORT, 'cannot remove last owner'); END;

CREATE TRIGGER users_owner_no_rekey BEFORE UPDATE OF id, discord_id ON users
WHEN EXISTS (SELECT 1 FROM users WHERE is_owner = 1 AND id <> OLD.id AND (id = NEW.id OR discord_id = NEW.discord_id))
BEGIN SELECT RAISE(ABORT, 'cannot replace an owner'); END;

CREATE TRIGGER users_owner_no_replace BEFORE INSERT ON users
WHEN EXISTS (SELECT 1 FROM users WHERE is_owner = 1 AND (id = NEW.id OR discord_id = NEW.discord_id))
BEGIN SELECT RAISE(ABORT, 'cannot replace an owner'); END;

CREATE TABLE welcome_pictures (
 id TEXT PRIMARY KEY NOT NULL,
 position INTEGER NOT NULL,
 alt TEXT NOT NULL CHECK(length(alt) BETWEEN 1 AND 200),
 mime_type TEXT NOT NULL CHECK(mime_type = 'image/jpeg'),
 width INTEGER NOT NULL CHECK(width > 0),
 height INTEGER NOT NULL CHECK(height > 0),
 bytes BLOB NOT NULL CHECK(length(bytes) BETWEEN 1 AND 5242880),
 created_at INTEGER NOT NULL
);
