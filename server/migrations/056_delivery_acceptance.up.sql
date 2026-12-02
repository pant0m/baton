ALTER TABLE issue_reviews
    ADD COLUMN automatic boolean NOT NULL DEFAULT false,
    ADD COLUMN processing_id uuid,
    ADD COLUMN processing_until timestamptz,
    ADD COLUMN waiting_for_merge boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT issue_reviews_processing_pair CHECK ((processing_id IS NULL) = (processing_until IS NULL));
