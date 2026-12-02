CREATE TABLE backup_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    d1_schedule TEXT NOT NULL CHECK (d1_schedule IN ('hourly', '6h', 'daily')),
    d1_utc_hour INTEGER NOT NULL CHECK (typeof(d1_utc_hour) = 'integer' AND d1_utc_hour BETWEEN 0 AND 23),
    drive_schedule TEXT NOT NULL CHECK (drive_schedule IN ('off', 'weekly', 'monthly'))
);
