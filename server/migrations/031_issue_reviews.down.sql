DROP TABLE issue_reviews;
ALTER TABLE runs DROP COLUMN first_delivery_at;
ALTER TABLE comments DROP COLUMN source_run_id;
ALTER TABLE issues DROP COLUMN acceptance_criteria;
ALTER TABLE workflow_steps DROP COLUMN requires_review;
