-- Per-device backup schedule frequency. An empty frequency, weekday 0 and
-- month day 0 mean "inherit the global default" from Settings.
ALTER TABLE devices ADD COLUMN backup_frequency TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN backup_weekday INTEGER NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN backup_monthday INTEGER NOT NULL DEFAULT 0;
