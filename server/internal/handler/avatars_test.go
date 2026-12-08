package handler_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func testPNGDataURI(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 136, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// testNoisyPNGDataURI creates a valid PNG whose raw bytes are ~40..46 KiB
// (base64 > 54 KiB), exercising the 128 KiB JSON body limit when combined with
// about_me or agent instructions.
func testNoisyPNGDataURI(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 126, 126))
	var state uint32 = 0x12345678
	for y := 0; y < 126; y++ {
		for x := 0; x < 126; x++ {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			img.SetRGBA(x, y, color.RGBA{
				R: byte(state),
				G: byte(state >> 8),
				B: byte(state >> 16),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if buf.Len() > 48*1024 {
		t.Fatalf("noisy PNG unexpectedly > 48 KiB: %d", buf.Len())
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestMeAndMembersAvatarHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	_, memberID := f.member(t, f.ws, "avatar-peer@example.com", "member")

	// PATCH /api/me with preset avatar
	resp, body := authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", `{"avatar":"  preset:chief-fox  "}`, f.csrf)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"avatar":"preset:chief-fox"`) {
		t.Fatalf("PATCH /api/me preset avatar = %d %s", resp.StatusCode, body)
	}

	// GET /api/me returns updated avatar
	resp, body = authRequest(t, f.client, f.server, http.MethodGet, "/api/me", "", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"avatar":"preset:chief-fox"`) {
		t.Fatalf("GET /api/me = %d %s", resp.StatusCode, body)
	}

	// GET /api/members includes owner's updated avatar
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/members", "")
	fields := projectFields(t, resp, body, http.StatusOK)
	var members []struct {
		Email  string `json:"email"`
		Avatar string `json:"avatar"`
	}
	if err := json.Unmarshal(fields["members"], &members); err != nil {
		t.Fatal(err)
	}
	foundOwnerAvatar := false
	for _, m := range members {
		if m.Email == "alice@x.com" && m.Avatar == "preset:chief-fox" {
			foundOwnerAvatar = true
		}
	}
	if !foundOwnerAvatar {
		t.Fatalf("GET /api/members missing owner avatar: %s", body)
	}

	// PATCH /api/members/{user_id} returns avatar field in member response
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/members/"+memberID.String(), `{"role":"admin"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"avatar":""`) {
		t.Fatalf("PATCH /api/members/{id} = %d %s", resp.StatusCode, body)
	}

	// PATCH /api/me with valid ~45 KiB PNG data URI + about_me (exceeds old 64 KiB limit, fits under 128 KiB limit)
	pngURI := testNoisyPNGDataURI(t)
	payload, _ := json.Marshal(map[string]string{"avatar": pngURI, "about_me": strings.Repeat("a", 2000)})
	if len(payload) <= 64<<10 {
		t.Fatalf("expected payload > 64 KiB to test 128 KiB limit, got %d", len(payload))
	}
	resp, body = authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", string(payload), f.csrf)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, pngURI) {
		t.Fatalf("PATCH /api/me png avatar = %d %s", resp.StatusCode, body)
	}

	// PATCH /api/me rejects SVG XSS with 400 validation on field "avatar"
	svgURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg onload="alert(1)"/>`))
	badPayload, _ := json.Marshal(map[string]string{"avatar": svgURI})
	resp, body = authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", string(badPayload), f.csrf)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "avatar")

	// PATCH /api/me rejects >256px PNG
	bigPayload, _ := json.Marshal(map[string]string{"avatar": testPNGDataURI(t, 300, 64)})
	resp, body = authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", string(bigPayload), f.csrf)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "avatar")

	// Clearing avatar to "" resets to auto avatar
	resp, body = authRequest(t, f.client, f.server, http.MethodPatch, "/api/me", `{"avatar":""}`, f.csrf)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"avatar":""`) {
		t.Fatalf("PATCH /api/me clear avatar = %d %s", resp.StatusCode, body)
	}
}

func TestAgentAvatarAndChiefOfStaffRenameHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)

	// Default seeded Chief of Staff is named "接力官" with empty default avatar
	resp, body := agentRequest(t, f, http.MethodGet, "", "")
	var listed struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &listed) != nil || len(listed.Agents) != 1 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chief := listed.Agents[0]
	if !chief.IsChiefOfStaff || chief.Name != "接力官" || chief.Avatar != "" {
		t.Fatalf("seeded chief = %+v, want Name=接力官 Avatar=''", chief)
	}

	// POST /api/agents with preset avatar
	createdID := createAgent(t, f, `{"name":"FoxCoder","avatar":"preset:shiba-inu"}`)
	resp, body = agentRequest(t, f, http.MethodGet, "/"+createdID, "")
	var created service.AgentResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &created) != nil || created.Avatar != "preset:shiba-inu" {
		t.Fatalf("GET created agent = %d %s", resp.StatusCode, body)
	}

	// PATCH /api/agents/{id} with valid ~45 KiB PNG data URI + long instructions (verifies 128 KiB limit)
	pngURI := testNoisyPNGDataURI(t)
	patchBody, _ := json.Marshal(map[string]string{
		"avatar":       pngURI,
		"instructions": strings.Repeat("b", 16000),
	})
	if len(patchBody) <= 64<<10 {
		t.Fatalf("expected patchBody > 64 KiB to test 128 KiB limit, got %d", len(patchBody))
	}
	resp, body = agentRequest(t, f, http.MethodPatch, "/"+createdID, string(patchBody))
	var updated service.AgentResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &updated) != nil || updated.Avatar != pngURI {
		t.Fatalf("PATCH agent png avatar = %d %s", resp.StatusCode, body)
	}

	// POST /api/agents rejects invalid avatar (SVG XSS)
	svgURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg/>`))
	badCreate, _ := json.Marshal(map[string]string{"name": "BadAvatarAgent", "avatar": svgURI})
	resp, body = agentRequest(t, f, http.MethodPost, "", string(badCreate))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "avatar")

	// PATCH /api/agents/{id} rejects invalid preset
	resp, body = agentRequest(t, f, http.MethodPatch, "/"+createdID, `{"avatar":"preset:INVALID_ID"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "avatar")

	// Chief of Staff avatar can be updated via PATCH and cleared back to ""
	resp, body = agentRequest(t, f, http.MethodPatch, "/"+chief.ID.String(), `{"avatar":"preset:chief-fox"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"avatar":"preset:chief-fox"`) {
		t.Fatalf("PATCH chief avatar = %d %s", resp.StatusCode, body)
	}
	resp, body = agentRequest(t, f, http.MethodPatch, "/"+chief.ID.String(), `{"avatar":""}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"avatar":""`) {
		t.Fatalf("PATCH chief clear avatar = %d %s", resp.StatusCode, body)
	}
}

func TestSetupTokenPromptIncludesWindowsPowerShell(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	created := collaborationFields(t, f, http.MethodPost, "/api/daemon/setup-tokens", "", http.StatusCreated)
	plain := teamModeString(t, created["token"])
	prompt := teamModeString(t, created["prompt"])

	wantSubstrings := []string{
		f.server.URL + "/api/daemon/setup/context",
		f.server.URL + "/api/cli/install.sh",
		f.server.URL + "/api/cli/install.ps1",
		fmt.Sprintf("BATON_SETUP_TOKEN=%s baton setup --setup-token --all-workspaces --server-url '%s' --app-url '%s' --workspace 'acme-inc'", plain, f.server.URL, realtimeOrigin),
		fmt.Sprintf("$env:BATON_SETUP_TOKEN='%s'; baton setup --setup-token --all-workspaces --server-url '%s' --app-url '%s' --workspace 'acme-inc'", plain, f.server.URL, realtimeOrigin),
		"PowerShell",
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(prompt, want) {
			t.Errorf("setup prompt missing %q\nprompt:\n%s", want, prompt)
		}
	}
}
