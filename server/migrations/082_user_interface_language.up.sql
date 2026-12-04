ALTER TABLE users
ADD COLUMN interface_language text NOT NULL DEFAULT ''
    CONSTRAINT users_interface_language_check CHECK (interface_language IN ('', 'zh-CN', 'en'));
