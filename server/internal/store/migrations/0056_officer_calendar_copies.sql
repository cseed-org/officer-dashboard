-- Copies of org events on officers' CSEED calendars (D-37): Google refuses a secondary
-- calendar as an attendee, so the dashboard writes its own copy. occurrence is '' for the
-- event or series, else the original start of a moved occurrence. hash is what was written.
CREATE TABLE org_cal_copies (
 event_id TEXT NOT NULL, occurrence TEXT NOT NULL DEFAULT '', user_id TEXT NOT NULL,
 calendar_id TEXT NOT NULL, copy_id TEXT NOT NULL, hash TEXT NOT NULL,
 PRIMARY KEY(event_id,occurrence,user_id)
);
