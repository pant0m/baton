ALTER TABLE chats
    ADD COLUMN issue_creation boolean NOT NULL DEFAULT false,
    ADD COLUMN issue_creation_project_id uuid,
    ADD CONSTRAINT chats_issue_creation_private CHECK (
        (NOT issue_creation OR visibility = 'private')
        AND (issue_creation OR issue_creation_project_id IS NULL)
    );

ALTER TABLE issues ADD COLUMN on_behalf_of_user_id uuid,
    ADD CONSTRAINT issues_on_behalf_of_creator CHECK (on_behalf_of_user_id IS NULL OR creator_type = 'agent');

ALTER TABLE issue_subscribers ADD COLUMN subscribed_by_agent_id uuid;
