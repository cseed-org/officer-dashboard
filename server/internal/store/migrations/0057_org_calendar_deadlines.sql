-- A manual org calendar item is a meeting or a deadline (a task due on one day). A deadline
-- is a single all-day date; Google gets it as an all-day event. Existing rows are meetings.
ALTER TABLE org_cal_events ADD COLUMN kind TEXT NOT NULL DEFAULT 'meeting' CHECK(kind IN ('meeting','deadline'));
