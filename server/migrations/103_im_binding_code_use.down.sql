DELETE FROM im_binding_codes WHERE used_at IS NOT NULL;
ALTER TABLE im_binding_codes DROP COLUMN used_at;
