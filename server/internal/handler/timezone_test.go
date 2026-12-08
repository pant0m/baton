package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"baton/server/internal/testutil"
)

func TestMeTimezone(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)

	decodeMe := func(method, payload string) (int, string, map[string]any) {
		t.Helper()
		resp, body := authRequest(t, client, server, method, "/api/me", payload, csrf)
		var decoded map[string]any
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal([]byte(body), &decoded); err != nil {
				t.Fatalf("decode %s /api/me: %v (%s)", method, err, body)
			}
		}
		return resp.StatusCode, body, decoded
	}

	// Unset timezone is returned explicitly as JSON null.
	status, body, decoded := decodeMe(http.MethodGet, "")
	if status != http.StatusOK {
		t.Fatalf("GET /api/me = %d %s", status, body)
	}
	userObj := decoded["user"].(map[string]any)
	rawTZ, hasKey := userObj["timezone"]
	if !hasKey || rawTZ != nil {
		t.Fatalf("initial user.timezone key=%v val=%#v, want explicit null (%s)", hasKey, rawTZ, body)
	}

	// Set a valid IANA timezone (with surrounding spaces trimmed).
	status, body, decoded = decodeMe(http.MethodPatch, `{"timezone":"  Asia/Shanghai  "}`)
	if status != http.StatusOK || decoded["user"].(map[string]any)["timezone"] != "Asia/Shanghai" {
		t.Fatalf("PATCH /api/me set timezone = %d %s", status, body)
	}

	// Updating another profile field leaves timezone untouched.
	status, body, decoded = decodeMe(http.MethodPatch, `{"name":"Alice"}`)
	if status != http.StatusOK || decoded["user"].(map[string]any)["timezone"] != "Asia/Shanghai" {
		t.Fatalf("PATCH /api/me name-only changed timezone = %d %s", status, body)
	}

	// GET /api/me reflects the saved timezone.
	status, body, decoded = decodeMe(http.MethodGet, "")
	if status != http.StatusOK || decoded["user"].(map[string]any)["timezone"] != "Asia/Shanghai" {
		t.Fatalf("GET /api/me after set = %d %s", status, body)
	}

	// Invalid names, empty strings, Local, and non-string JSON values return 400 validation on field "timezone".
	for _, invalid := range []string{`""`, `"   "`, `"Local"`, `"local"`, `"Mars/Olympus"`, `"Not_A_Timezone"`, `123`, `true`, `[]`} {
		resp, errBody := authRequest(t, client, server, http.MethodPatch, "/api/me", `{"timezone":`+invalid+`}`, csrf)
		assertStatusError(t, resp, errBody, http.StatusBadRequest, "validation", "timezone")
	}

	// Timezone remains unchanged after rejected updates.
	status, body, decoded = decodeMe(http.MethodGet, "")
	if status != http.StatusOK || decoded["user"].(map[string]any)["timezone"] != "Asia/Shanghai" {
		t.Fatalf("GET /api/me after invalid updates = %d %s", status, body)
	}

	// Explicit null clears timezone back to unset.
	status, body, decoded = decodeMe(http.MethodPatch, `{"timezone":null}`)
	if status != http.StatusOK {
		t.Fatalf("PATCH /api/me clear timezone = %d %s", status, body)
	}
	userObj = decoded["user"].(map[string]any)
	rawTZ, hasKey = userObj["timezone"]
	if !hasKey || rawTZ != nil {
		t.Fatalf("cleared user.timezone key=%v val=%#v, want explicit null (%s)", hasKey, rawTZ, body)
	}

	// GET /api/me returns null after clearing.
	status, body, decoded = decodeMe(http.MethodGet, "")
	if status != http.StatusOK || decoded["user"].(map[string]any)["timezone"] != nil {
		t.Fatalf("GET /api/me after clear = %d %s", status, body)
	}

	// UTC is accepted.
	status, body, decoded = decodeMe(http.MethodPatch, `{"timezone":"UTC"}`)
	if status != http.StatusOK || decoded["user"].(map[string]any)["timezone"] != "UTC" {
		t.Fatalf("PATCH /api/me UTC = %d %s", status, body)
	}
}
