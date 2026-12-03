UPDATE issue_views SET layout = 'list' WHERE layout = 'table';
ALTER TABLE issue_views DROP CONSTRAINT IF EXISTS issue_views_layout_check;
ALTER TABLE issue_views ADD CONSTRAINT issue_views_layout_check CHECK (layout IN ('board', 'swimlane', 'list', 'gantt'));
