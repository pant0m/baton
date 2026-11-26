ALTER TABLE issue_activities
    ADD COLUMN public_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE;
