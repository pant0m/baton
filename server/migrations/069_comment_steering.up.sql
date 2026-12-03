CREATE INDEX run_inputs_comment_steering_idx
    ON run_inputs (workspace_id, source_comment_id)
    WHERE kind = 'steer_comment' AND source_comment_id IS NOT NULL;
