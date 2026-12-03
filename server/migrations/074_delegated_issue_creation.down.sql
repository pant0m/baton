ALTER TABLE issue_subscribers DROP COLUMN subscribed_by_agent_id;
ALTER TABLE issues DROP COLUMN on_behalf_of_user_id;
ALTER TABLE chats DROP COLUMN issue_creation_project_id, DROP COLUMN issue_creation;
