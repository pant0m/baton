package handler_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func expectSignedIn(t *testing.T, f projectFixture, pat string, want bool) {
	t.Helper()
	status := http.StatusUnauthorized
	if want {
		status = http.StatusOK
	}
	if resp, body := authRequest(t, f.client, f.server, http.MethodGet, "/api/me", "", ""); resp.StatusCode != status {
		t.Fatalf("session GET /api/me = %d %s, want %d", resp.StatusCode, body, status)
	}
	if pat == "" {
		return
	}
	if resp, body := bearerRequest(t, f.server, http.MethodGet, "/api/me", pat, ""); resp.StatusCode != status {
		t.Fatalf("token GET /api/me = %d %s, want %d", resp.StatusCode, body, status)
	}
}

func activeCredentials(t *testing.T, f projectFixture, userID uuid.UUID) (sessions, tokens int) {
	t.Helper()
	err := f.server.Pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM user_sessions WHERE user_id = $1 AND revoked_at IS NULL),
		(SELECT count(*) FROM access_tokens WHERE user_id = $1 AND revoked_at IS NULL)`, userID).
		Scan(&sessions, &tokens)
	if err != nil {
		t.Fatal(err)
	}
	return sessions, tokens
}

func TestEndingTheLastMembershipRevokesSessionsAndTokens(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	other := f
	other.ws = f.otherWorkspace(t)

	// Removed by an administrator while still a member of another workspace: nothing is revoked.
	peer, peerID := f.member(t, f.ws, "leaver@example.com", "member")
	testutil.AddWorkspaceMember(t, f.server.Pool, other.ws, peerID, "member")
	pat := createAccessToken(t, f.server, peer.client, peer.csrf, tokenPayload).Token
	resp, body := collaborationRequest(t, f, http.MethodDelete, "/api/members/"+peerID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove member = %d %s", resp.StatusCode, body)
	}
	expectSignedIn(t, peer, pat, true)

	// Leaving the last workspace revokes every session and personal token of the account.
	peerOther := peer
	peerOther.ws = other.ws
	peerWS := openRealtime(t, peerOther)
	resp, body = collaborationRequest(t, peerOther, http.MethodDelete, "/api/members/"+peerID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("leave workspace = %d %s", resp.StatusCode, body)
	}
	realtimeClose(t, peerWS, 4401)
	expectSignedIn(t, peer, pat, false)
	if sessions, tokens := activeCredentials(t, f, peerID); sessions != 0 || tokens != 0 {
		t.Fatalf("after leaving the last workspace: %d sessions, %d tokens remain", sessions, tokens)
	}

	// Removed by an administrator from the only workspace.
	only, onlyID := f.member(t, f.ws, "only-member@example.com", "member")
	onlyPAT := createAccessToken(t, f.server, only.client, only.csrf, tokenPayload).Token
	resp, body = collaborationRequest(t, f, http.MethodDelete, "/api/members/"+onlyID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove member = %d %s", resp.StatusCode, body)
	}
	expectSignedIn(t, only, onlyPAT, false)

	// The administrator who removed them keeps their own access.
	expectSignedIn(t, f, "", true)
}

func TestSignOutMemberEverywhere(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner, err := db.New(f.server.Pool).GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}
	admin, adminID := f.member(t, f.ws, "admin@example.com", "admin")
	coOwner, coOwnerID := f.member(t, f.ws, "co-owner@example.com", "owner")
	target, targetID := f.member(t, f.ws, "target@example.com", "member")
	plain, _ := f.member(t, f.ws, "plain@example.com", "member")
	path := func(id uuid.UUID) string { return "/api/members/" + id.String() + "/sign-out" }

	resp, body := collaborationRequest(t, f, http.MethodPost, path(owner.ID), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "sign_out_self", "")
	resp, body = collaborationRequest(t, plain, http.MethodPost, path(targetID), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = collaborationRequest(t, admin, http.MethodPost, path(coOwnerID), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "member_outranks_actor", "")
	resp, body = collaborationRequest(t, f, http.MethodPost, path(uuid.New()), "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// A workspace the administrator does not administer protects the target there.
	elsewhere := coOwner
	elsewhere.ws = coOwner.otherWorkspace(t)
	testutil.AddWorkspaceMember(t, f.server.Pool, elsewhere.ws, targetID, "member")
	resp, body = collaborationRequest(t, admin, http.MethodPost, path(targetID), "")
	assertStatusError(t, resp, body, http.StatusForbidden, "member_in_unmanaged_workspace", "")
	expectSignedIn(t, target, "", true)

	// An administrator of every workspace the target belongs to signs them out of all of them.
	testutil.AddWorkspaceMember(t, f.server.Pool, elsewhere.ws, adminID, "admin")
	pat := createAccessToken(t, f.server, target.client, target.csrf, tokenPayload).Token
	setup := collaborationFields(t, target, http.MethodPost, "/api/daemon/setup-tokens", "", http.StatusCreated)
	rt := registerTestDaemon(t, target, pat, testDaemonRegistration())
	targetWS, targetDaemon := openRealtime(t, target), openDaemon(t, target, pat, rt)
	ownerWS := openRealtime(t, f)
	resp, body = collaborationRequest(t, admin, http.MethodPost, path(targetID), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("sign out member = %d %s", resp.StatusCode, body)
	}
	expectRealtime(t, ownerWS, f.ws, service.EventMemberChanged)
	realtimeClose(t, targetWS, 4401)
	expectDaemonClosed(t, targetDaemon)
	expectSignedIn(t, target, pat, false)
	resp, body = bearerRequest(t, f.server, http.MethodPost, "/api/daemon/setup/exchange", teamModeString(t, setup["token"]), `{"machine_name":"Workstation"}`)
	assertStatusError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	if sessions, tokens := activeCredentials(t, f, targetID); sessions != 0 || tokens != 0 {
		t.Fatalf("after sign-out: %d sessions, %d tokens remain", sessions, tokens)
	}

	// The target stays a member and the actors keep their own sessions.
	resp, body = collaborationRequest(t, f, http.MethodGet, "/api/members", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, targetID.String()) {
		t.Fatalf("members after sign-out = %d %s", resp.StatusCode, body)
	}
	expectSignedIn(t, f, "", true)
	expectSignedIn(t, admin, "", true)
}
