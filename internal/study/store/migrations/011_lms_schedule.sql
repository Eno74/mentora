-- LMS sync on a schedule (item 96): every day, or on one weekday, at a time
-- of day in the student's time zone, instead of every N hours.
--
-- sync_weekday is -1 for every day, else the weekday (0 Sunday .. 6 Saturday);
-- sync_minute the time of day in minutes after midnight (360 is 06:00);
-- time_zone an IANA name the time is read in.
ALTER TABLE lms_connections ADD COLUMN sync_weekday INTEGER NOT NULL DEFAULT -1 CHECK (sync_weekday BETWEEN -1 AND 6);
ALTER TABLE lms_connections ADD COLUMN sync_minute INTEGER NOT NULL DEFAULT 360 CHECK (sync_minute BETWEEN 0 AND 1439);
ALTER TABLE lms_connections ADD COLUMN time_zone TEXT NOT NULL DEFAULT 'Asia/Seoul';

-- An interval of a week or more becomes a weekly sync (Monday 06:00); a
-- shorter one a daily sync at 06:00.
UPDATE lms_connections SET sync_weekday = 1 WHERE interval_hours >= 168;

ALTER TABLE lms_connections DROP COLUMN interval_hours;
