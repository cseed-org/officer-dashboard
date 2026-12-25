-- A member an officer was linked to by hand, for an account whose addresses name no member. It says
-- who somebody is in lists, history and figures, and nothing else: accounts, sign-in, Remove and
-- Delete go by the addresses on the member's own record. It is never an address or a confirmation.
-- join_date is the registration that was linked: the same ID with another join date is another one.
-- paused: why the link doesn't count. Only an officer, or the Undo of a removal, brings it back.
--  emails            the account's addresses name another member, or different ones
--  removed           the member was removed, or is gone from the member list. It becomes emails when
--                    the account's addresses change meanwhile, whatever they are changed to later
--  registered_again  the ID belongs to a newer registration
--  returned          the member was gone and is listed again without an Undo
-- revision changes with every change of the row, so nobody unlinks what they didn't see.
-- person_id has no foreign key, because every sync refills the mirror.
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
--> statement-breakpoint
CREATE INDEX officer_links_person ON officer_links(person_id);
--> statement-breakpoint
-- How often each account's link was made, changed, paused or ended. It outlives the link, so that a
-- confirmation from before all that is out of date.
CREATE TABLE officer_link_changes (user_id TEXT PRIMARY KEY REFERENCES users(id), changes INTEGER NOT NULL);
--> statement-breakpoint
CREATE TRIGGER officer_links_inserted AFTER INSERT ON officer_links BEGIN INSERT INTO officer_link_changes(user_id, changes) VALUES(NEW.user_id, 1) ON CONFLICT(user_id) DO UPDATE SET changes = changes + 1; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_updated AFTER UPDATE ON officer_links BEGIN INSERT INTO officer_link_changes(user_id, changes) VALUES(NEW.user_id, 1) ON CONFLICT(user_id) DO UPDATE SET changes = changes + 1; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_deleted AFTER DELETE ON officer_links BEGIN INSERT INTO officer_link_changes(user_id, changes) VALUES(OLD.user_id, 1) ON CONFLICT(user_id) DO UPDATE SET changes = changes + 1; END;
--> statement-breakpoint
-- due: something that can pause a link changed. Every write transaction looks at the links again
-- before it commits when this is set, or when the row is missing (store/officer_links.go).
CREATE TABLE officer_links_check (id INTEGER PRIMARY KEY CHECK(id = 1), due INTEGER NOT NULL);
--> statement-breakpoint
INSERT INTO officer_links_check(id, due) VALUES(1, 0);
--> statement-breakpoint
CREATE TRIGGER officer_links_account AFTER UPDATE OF school_email, personal_email, email ON users BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_account_moved AFTER UPDATE OF school_email, personal_email, email ON users
WHEN OLD.school_email IS NOT NEW.school_email OR OLD.personal_email IS NOT NEW.personal_email OR OLD.email IS NOT NEW.email
BEGIN
 UPDATE officer_links SET paused = 'emails', paused_at = CAST(unixepoch('subsec') * 1000 AS INTEGER), revision = lower(hex(randomblob(16))) WHERE user_id = NEW.id AND paused = 'removed';
END;
--> statement-breakpoint
CREATE TRIGGER officer_links_member_insert AFTER INSERT ON members_mirror BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_member_update AFTER UPDATE ON members_mirror BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_member_delete AFTER DELETE ON members_mirror BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_email_insert AFTER INSERT ON member_emails BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_email_update AFTER UPDATE ON member_emails BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;
--> statement-breakpoint
CREATE TRIGGER officer_links_email_delete AFTER DELETE ON member_emails BEGIN UPDATE officer_links_check SET due = 1 WHERE due = 0; END;
--> statement-breakpoint
-- The links that have a say. active: it can make the officer that member. One that is paused for
-- the addresses can't, but the officer isn't the other member either until somebody looks at it.
CREATE VIEW officer_link_claim AS
SELECT l.user_id, l.person_id, l.paused IS NULL AS active
FROM officer_links l JOIN members_mirror m ON m.person_id = l.person_id AND m.join_date = l.join_date
WHERE l.paused IS NULL OR l.paused = 'emails';
--> statement-breakpoint
-- What the addresses alone say, as officer_member was in 0066: person_id is NULL when they name
-- different members.
CREATE VIEW officer_address_member AS
SELECT a.user_id, CASE WHEN min(m.person_id) = max(m.person_id) THEN min(m.person_id) END AS person_id
FROM officer_address a JOIN member_email m ON m.email = a.email GROUP BY a.user_id;
--> statement-breakpoint
DROP VIEW officer_member;
--> statement-breakpoint
-- The addresses first; the link when they name nobody. person_id is NULL when the addresses name
-- different members, or another one than the link.
CREATE VIEW officer_member AS
SELECT a.user_id, CASE WHEN l.person_id IS NULL OR l.person_id = a.person_id THEN a.person_id END AS person_id
FROM officer_address_member a LEFT JOIN officer_link_claim l ON l.user_id = a.user_id
UNION ALL
SELECT user_id, person_id FROM officer_link_claim WHERE active AND user_id NOT IN (SELECT user_id FROM officer_address_member);
