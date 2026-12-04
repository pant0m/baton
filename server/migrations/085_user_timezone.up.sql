ALTER TABLE users
ADD COLUMN timezone text NULL
    CONSTRAINT users_timezone_check CHECK (timezone IS NULL OR (btrim(timezone) <> '' AND timezone <> 'Local'));
