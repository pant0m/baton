UPDATE issue_views SET layout = 'board' WHERE layout = 'swimlane';
ALTER TABLE issue_views DROP CONSTRAINT IF EXISTS issue_views_layout_check;
ALTER TABLE issue_views ADD CONSTRAINT issue_views_layout_check CHECK (layout IN ('board', 'list'));
