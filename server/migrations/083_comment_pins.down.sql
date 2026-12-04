DROP INDEX comments_issue_pins_idx;
ALTER TABLE comments
DROP CONSTRAINT comments_pin_check,
DROP COLUMN pinned_by_id,
DROP COLUMN pinned_by_type,
DROP COLUMN pinned_at;
