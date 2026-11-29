-- Officer access sync, review round 3 (R-4): where each email the dashboard put in its group
-- came from when it was added, account or invite. Removals of account emails count toward the
-- hold on bulk removals; a row with no source (added before this column) counts as an account's.
-- Additive and nullable: the previous image never names the column and keeps working.
ALTER TABLE access_sync_members ADD COLUMN source TEXT CHECK(source IS NULL OR source IN ('account','invite'));
