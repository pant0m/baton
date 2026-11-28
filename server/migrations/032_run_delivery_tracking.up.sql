-- The enqueueing server opts in so older runs and older writers retain unknown coverage.
ALTER TABLE runs ADD COLUMN delivery_tracking_enabled boolean NOT NULL DEFAULT false;
