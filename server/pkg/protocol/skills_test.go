package protocol

import (
	"testing"

	"github.com/google/uuid"
)

func TestSkillBundleHashAndRef(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000099")
	base := SkillBundle{
		ID:          id,
		Name:        "release-check",
		Description: "Verify release artifacts",
		Source:      SkillSourceWorkspace,
		Content:     "---\nname: release-check\ndescription: Verify release artifacts\n---\nBody\n",
		Files: []SkillFileBundle{
			{RelPath: "b.txt", Content: "second"},
			{RelPath: "a.txt", Content: "first"},
		},
	}
	reordered := base
	reordered.Files = []SkillFileBundle{
		{RelPath: "a.txt", Content: "first"},
		{RelPath: "b.txt", Content: "second"},
	}

	h1 := SkillBundleHash(base)
	h2 := SkillBundleHash(reordered)
	if !IsValidSkillContentHash(h1) {
		t.Fatalf("SkillBundleHash returned invalid hash %q", h1)
	}
	if h1 != h2 {
		t.Fatalf("file ordering changed skill hash: %q vs %q", h1, h2)
	}

	mutated := base
	mutated.Files = []SkillFileBundle{
		{RelPath: "a.txt", Content: "first-edited"},
		{RelPath: "b.txt", Content: "second"},
	}
	if SkillBundleHash(mutated) == h1 {
		t.Fatal("mutated file content produced identical hash")
	}

	ref := SkillRefFromBundle(base)
	if ref.ID != id || ref.Name != base.Name || ref.Description != base.Description ||
		ref.Source != SkillSourceWorkspace || ref.ContentHash != h1 ||
		ref.SizeBytes != int64(len(base.Content)+len("first")+len("second")) || ref.FileCount != 2 {
		t.Fatalf("unexpected SkillRef: %+v", ref)
	}

	for _, bad := range []string{"", "abc", "ZZZZ" + h1[4:], h1[:63], h1 + "0"} {
		if IsValidSkillContentHash(bad) {
			t.Errorf("IsValidSkillContentHash(%q) = true, want false", bad)
		}
	}
}

func TestCapabilitiesAndWireRoundTrip(t *testing.T) {
	if HasCapability(nil, DaemonCapabilitySkillBundlesV1) {
		t.Fatal("nil capabilities matched")
	}
	caps := []string{DaemonCapabilitySkillBundlesV1, DaemonCapabilityPlatformSkillV1}
	if !HasCapability(caps, DaemonCapabilitySkillBundlesV1) || !HasCapability(caps, DaemonCapabilityPlatformSkillV1) || HasCapability(caps, "other") {
		t.Fatalf("HasCapability mismatch for %v", caps)
	}

	checkJSONRoundTrip[ClaimRequest](t, `{
		"runtime_id":"00000000-0000-4000-8000-000000000001",
		"generation":2,
		"capabilities":["skill-bundles-v1","platform-skill-v1"]
	}`)
	checkJSONRoundTrip[ClaimRequest](t, `{
		"runtime_id":"00000000-0000-4000-8000-000000000001",
		"generation":2
	}`)
	checkJSONRoundTrip[ResolveRunSkillsRequest](t, `{
		"runtime_id":"00000000-0000-4000-8000-000000000001",
		"generation":2,
		"refs":[{"id":"00000000-0000-4000-8000-00000000c051","source":"builtin","content_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}]
	}`)
	checkJSONRoundTrip[ResolveRunSkillsResponse](t, `{
		"skills":[{
			"id":"00000000-0000-4000-8000-00000000c051",
			"name":"baton-chief-of-staff",
			"description":"Built-in workflow",
			"content":"# Playbook",
			"files":[],
			"source":"builtin",
			"content_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			"size_bytes":10
		}]
	}`)
	checkJSONRoundTrip[RunExecutionBundle](t, `{
		"run":{
			"id":"00000000-0000-4000-8000-000000000001","workspace_id":"00000000-0000-4000-8000-000000000002",
			"scope":"chat","chat_id":"00000000-0000-4000-8000-000000000022",
			"agent_id":"00000000-0000-4000-8000-000000000004","runtime_id":"00000000-0000-4000-8000-000000000005",
			"run_mode":"rpc","attempt":1,"trigger_kind":"chat","generation":4
		},
		"run_token":"test-token","run_token_expires_at":"2026-11-27T05:00:00Z",
		"project":null,
		"agent":{
			"id":"00000000-0000-4000-8000-000000000004","name":"Chief","instructions":"Be helpful",
			"model":"p1/m1","thinking_level":"low","env_vars":{},"custom_args":[],
			"doom_loop_protection":true,"is_chief_of_staff":true
		},
		"skills":[],
		"skill_refs":[{
			"id":"00000000-0000-4000-8000-00000000c051","name":"baton-chief-of-staff","description":"Built-in",
			"source":"builtin","content_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","size_bytes":100
		}],
		"platform_instructions":{
			"system_section":"Chief system section",
			"chat_mode_section":"Execution mode: CONFIRM FIRST."
		},
		"workspace_mcp_servers":[],
		"agent_private_mcp_servers":[],
		"chat":{
			"id":"00000000-0000-4000-8000-000000000022","title":"Chief Chat","turn_seq":1,
			"trigger_message_id":"00000000-0000-4000-8000-000000000023","trigger_body":"Hello",
			"requested_skill_ref":{
				"id":"00000000-0000-4000-8000-000000000099","name":"deploy-check","source":"workspace",
				"content_hash":"abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789","size_bytes":42,"file_count":1
			}
		}
	}`)
}
