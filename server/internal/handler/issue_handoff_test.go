package handler_test

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
)

func handoffFixture(t *testing.T) (issueFixture, string, uuid.UUID) {
	t.Helper()
	f := newIssueFixture(t)
	_, member := f.member(t, f.ws, "issue-handler@x.com", "member")
	p, _ := f.projectWithWorkflow(t, fmt.Sprintf(`{"name":"Handoff","steps":[
		{"status_key":"todo","handler":{"type":"member","id":"%[1]s"}},
		{"status_key":"in_review","handler":{"type":"member","id":"%[1]s"}},
		{"status_key":"done"},{"status_key":"cancelled"}]}`, member))
	return f, p, member
}

func TestHandoffOnStatusChangeAssignsTheMember(t *testing.T) {
	f, p, member := handoffFixture(t)
	path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","assignee":null}`, p))
	row := f.write(t, "PATCH", path, `{"status_key":"in_review"}`, 200)
	issueField(t, row, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, member))
}

func TestHandoffOnCreateWithoutAssignee(t *testing.T) {
	f, p, member := handoffFixture(t)
	_, row := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s"}`, p))
	issueField(t, row, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, member))
}

func TestNoHandoffWhenRequestSetsAssignee(t *testing.T) {
	f, p, _ := handoffFixture(t)
	_, explicit := f.member(t, f.ws, "issue-explicit@x.com", "member")
	path, row := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","assignee":null}`, p))
	issueField(t, row, "assignee", "null")
	row = f.write(t, "PATCH", path, fmt.Sprintf(`{"status_key":"in_review","assignee":{"type":"member","id":"%s"}}`, explicit), 200)
	issueField(t, row, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, explicit))
	row = f.write(t, "PATCH", path, `{"status_key":"todo","assignee":null}`, 200)
	issueField(t, row, "assignee", "null")
}

func TestNoHandoffWhenStatusUnchanged(t *testing.T) {
	f, p, _ := handoffFixture(t)
	path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","assignee":null}`, p))
	row := f.write(t, "PATCH", path, `{"title":"Edit","status_key":"todo"}`, 200)
	issueField(t, row, "assignee", "null")
}

func TestNoHandoffWithoutProject(t *testing.T) {
	f, _, _ := handoffFixture(t)
	path, row := f.create(t, `{"title":"Issue"}`)
	issueField(t, row, "assignee", "null")
	issueField(t, f.write(t, "PATCH", path, `{"status_key":"in_review"}`, 200), "assignee", "null")
}

func TestNoHandoffWhenMovingBetweenProjects(t *testing.T) {
	f, p, _ := handoffFixture(t)
	old, _ := f.projectFixture.create(t, `{"name":"Old"}`)
	for _, status := range []string{"in_progress", "todo"} {
		path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","status_key":"%s"}`, old[1:], status))
		input := fmt.Sprintf(`{"project_id":"%s"}`, p)
		if status == "todo" {
			input = fmt.Sprintf(`{"project_id":"%s","status_key":"in_review"}`, p)
		}
		row := f.write(t, "PATCH", path, input, 200)
		issueField(t, row, "status_key", `"in_review"`)
		issueField(t, row, "assignee", "null")
	}
}

func TestNoHandoffWhenHandlerLeftTheWorkspace(t *testing.T) {
	f, p, member := handoffFixture(t)
	_, explicit := f.member(t, f.ws, "issue-stays@x.com", "member")
	path, _ := f.create(t, fmt.Sprintf(`{"title":"Issue","project_id":"%s","assignee":{"type":"member","id":"%s"}}`, p, explicit))
	if _, err := f.server.Pool.Exec(t.Context(), "DELETE FROM members WHERE workspace_id=$1 AND user_id=$2", f.ws, member); err != nil {
		t.Fatal(err)
	}
	row := f.write(t, "PATCH", path, `{"status_key":"in_review"}`, 200)
	issueField(t, row, "status_key", `"in_review"`)
	issueField(t, row, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, explicit))
}
