-- The newest dashboard tour each officer has finished or skipped (store.TourVersion). Everyone
-- starts at 0, those who finished an older tour included, so the six-stop tour runs once for all.
-- dashboard_tutorial_seen (0015) is still written, for an older version after a rollback.
ALTER TABLE user_prefs ADD COLUMN tour_version INTEGER NOT NULL DEFAULT 0;
