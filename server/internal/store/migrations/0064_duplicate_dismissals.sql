-- Two records an officer said are not the same person (Members → Needs review). It holds IDs and the
-- kind of evidence, never a name or an address. The pair is listed again only for a stronger kind.
-- pair says what the IDs are. 'members': two D1 person_ids, the lower one first. 'officer_member':
-- a users.id and a person_id. The IDs have no foreign key, because every sync refills the mirror.
CREATE TABLE duplicate_dismissals (
 pair TEXT NOT NULL CHECK(pair IN ('members','officer_member')),
 a_id TEXT NOT NULL,
 b_id TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN ('uw_email','email','name','preferred_name')),
 decided_by TEXT REFERENCES users(id),
 decided_at INTEGER NOT NULL,
 PRIMARY KEY(pair, a_id, b_id),
 CHECK(pair <> 'members' OR a_id < b_id)
) WITHOUT ROWID;
