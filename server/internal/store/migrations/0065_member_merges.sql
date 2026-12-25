-- One row per merge of two member records in D1 that is under way or can still be undone. Private:
-- it holds both original records in full, so no API returns it and the audit log only has its ID.
-- Keyed by the operation; the D1 person_ids have no foreign key, because every sync refills the
-- member mirror and these rows must outlive that.
--
-- 'merging' and 'undoing' are unsettled: written before D1 is called, so a crash or a lost answer
-- never loses a record. 'merged' was read back from D1 and can be undone.
-- plan_json and undo_json are the states D1 passes through on the way (cloudflare.MergePlan): the
-- first of plan_json is both original records, the last the intended result.
-- local_json is what the merge changes in the dashboard itself: {"version":1,"sections":{…}}, each
-- section with its original and intended entries by a stable ID. A section that isn't there means
-- the feature didn't exist yet, which is not the same as an empty one.
-- expires_at is when, by D1's own clock in seconds, the statements last sent there stop matching.
-- revision goes up with every change, so of two processes only one goes on. tries counts the
-- looks that D1 didn't answer. problem is why a person has to look.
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
 problem TEXT,
 CHECK((state = 'undoing') = (undo_json IS NOT NULL)),
 CHECK(state <> 'merged' OR expires_at IS NULL),
 CHECK(state <> 'merged' OR problem IS NULL)
);
