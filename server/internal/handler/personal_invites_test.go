package handler_test

import (
	"net/http"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func TestEmailInvitationConflictsHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	const path = "/api/workspace/invites"
	t.Run("existing member", func(t *testing.T) {
		resp, body := collaborationRequest(t, f, "POST", path, `{"role":"admin","email":"ALICE@X.COM"}`)
		assertStatusError(t, resp, body, 409, "already_member", "")
	})
	t.Run("pending email", func(t *testing.T) {
		collaborationFields(t, f, "POST", path, `{"role":"member","email":"invitee@example.com"}`, 201)
		resp, body := collaborationRequest(t, f, "POST", path, `{"role":"admin","email":"INVITEE@example.com"}`)
		assertStatusError(t, resp, body, 409, "invite_already_pending", "")
	})
}

func TestPersonalInvitationResponsesHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	const email = "recipient@example.com"
	const path = "/api/me/invites"
	recipient := f
	recipient.client, recipient.csrf = loginClientForEmail(t, f.server, email)
	pat := createAccessToken(t, f.server, recipient.client, recipient.csrf, tokenPayload)
	accountSocket, resp, err := dialRealtimeQuery(t, recipient, "scope=personal", realtimeOrigin, "")
	if err != nil {
		t.Fatalf("open onboarding socket: %v (%v)", err, resp)
	}
	create := func(body string) (string, string) {
		created := collaborationFields(t, f, "POST", "/api/workspace/invites", body, 201)
		return fieldID(t, nestedFields(t, created["invite"])["id"]),
			strings.TrimPrefix(teamModeString(t, created["invite_url"]), realtimeOrigin+"/invite/")
	}
	create(`{"role":"member","email":"someone-else@example.com"}`)
	shareID, shareToken := create(`{"role":"member"}`)
	resp, body := authRequest(t, http.DefaultClient, f.server, "GET", path, "", "")
	assertStatusError(t, resp, body, 401, "unauthorized", "")
	for _, action := range []string{"accept", "decline"} {
		resp, body = authRequest(t, recipient.client, f.server, "POST", path+"/invalid/"+action, "", recipient.csrf)
		assertStatusError(t, resp, body, 400, "validation", "id")
		resp, body = authRequest(t, recipient.client, f.server, "POST", path+"/"+shareID+"/"+action, "", recipient.csrf)
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	resp, body = authRequest(t, recipient.client, f.server, "POST", "/api/invites/"+shareToken+"/decline", "", recipient.csrf)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	const input = `{"role":"admin","email":"Recipient@example.com"}`
	for _, action := range []string{"token decline", "personal decline", "revoke", "personal accept"} {
		id, token := create(input)
		expectPayload(t, accountSocket, f.ws, service.EventPersonalInvitesChanged, "{}")
		resp, body = bearerRequest(t, f.server, "GET", path, pat.Token, "")
		rows := attachmentRows(t, projectFields(t, resp, body, 200)["invites"])
		if len(rows) != 1 {
			t.Fatalf("recipient sees %d invitations, want one", len(rows))
		}
		issueField(t, rows[0], "id", jsonString(id))
		issueField(t, rows[0], "workspace_id", jsonString(f.ws.String()))
		issueField(t, rows[0], "email", jsonString(email))
		issueField(t, rows[0], "project_count", "0")
		for _, forbiddenAction := range []string{"accept", "decline"} {
			resp, body = authRequest(t, f.client, f.server, "POST", path+"/"+id+"/"+forbiddenAction, "", f.csrf)
			assertStatusError(t, resp, body, 404, "not_found", "")
		}
		resp, body = authRequest(t, f.client, f.server, "POST", "/api/invites/"+token+"/decline", "", f.csrf)
		assertStatusError(t, resp, body, 403, "forbidden", "")
		resp, body = authRequest(t, recipient.client, f.server, "POST", path+"/"+id+"/accept", `{"role":"owner"}`, recipient.csrf)
		assertStatusError(t, resp, body, 400, "validation", "role")

		wantStatus := "declined"
		switch action {
		case "token decline":
			resp, body = authRequest(t, recipient.client, f.server, "POST", "/api/invites/"+token+"/decline", "", recipient.csrf)
		case "personal decline":
			resp, body = bearerRequest(t, f.server, "POST", path+"/"+id+"/decline", pat.Token, "")
		case "revoke":
			resp, body = collaborationRequest(t, f, "DELETE", "/api/workspace/invites/"+id, "")
			wantStatus = "revoked"
		case "personal accept":
			resp, body = authRequest(t, recipient.client, f.server, "POST", path+"/"+id+"/accept", "", recipient.csrf)
			issueField(t, nestedFields(t, projectFields(t, resp, body, 200)["workspace"]), "role", `"admin"`)
			wantStatus = "accepted"
		}
		if action != "personal accept" && resp.StatusCode != 204 {
			t.Fatalf("%s = %d %s", action, resp.StatusCode, body)
		}
		expectPayload(t, accountSocket, f.ws, service.EventPersonalInvitesChanged, "{}")
		resp, body = authRequest(t, recipient.client, f.server, "GET", "/api/invites/"+token, "", "")
		issueField(t, nestedFields(t, projectFields(t, resp, body, 200)["invite"]), "status", jsonString(wantStatus))
		resp, body = authRequest(t, recipient.client, f.server, "GET", path, "", "")
		issueField(t, projectFields(t, resp, body, 200), "invites", "[]")
	}
}

func TestInviteNotificationReachesRecipientInAnotherWorkspace(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	other := f.otherWorkspace(t)
	recipient, _ := f.member(t, other, "recipient@example.com", "guest")
	socket := openRealtime(t, recipient)
	collaborationFields(t, f, "POST", "/api/workspace/invites", `{"role":"member","email":"recipient@example.com"}`, 201)
	expectPayload(t, socket, f.ws, service.EventPersonalInvitesChanged, "{}")
}
