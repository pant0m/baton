package cli

import (
	"strings"
	"testing"
)

func TestRuntimeRenameAndShareCommands(t *testing.T) {
	const runtimeID = "4f7c1d2e-8a6b-4c3d-9e1f-0a2b3c4d5e6f"
	const memberID = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	machine := `{"runtimes":[{"id":"` + runtimeID + `","machine_name":"Build box","cli_kind":"claude","online":true,"cli_version":"2.1","sharing_mode":"members"}]}`

	issueTestServer(t, expectedRequest{
		method: "PATCH", path: "/api/runtimes/" + runtimeID, body: `{"machine_name":"Build box"}`, response: machine,
	})
	stdout, stderr, err := runIssueCLI(t, "", "runtime", "rename", runtimeID, "Build box")
	if err != nil || stderr != "" || !strings.Contains(stdout, "SHARING") || !strings.Contains(stdout, "Build box") || !strings.Contains(stdout, "members") {
		t.Fatalf("rename output = %q, %q, %v", stdout, stderr, err)
	}

	issueTestServer(t, expectedRequest{
		method: "PUT", path: "/api/runtimes/" + runtimeID + "/sharing",
		body: `{"shared_user_ids":["` + memberID + `"],"sharing_mode":"members"}`, response: machine,
	})
	stdout, stderr, err = runIssueCLI(t, "", "runtime", "share", runtimeID, "--mode", "members", "--member", memberID, "--output", "json")
	if err != nil || stderr != "" || !strings.Contains(stdout, `"sharing_mode":"members"`) {
		t.Fatalf("share output = %q, %q, %v", stdout, stderr, err)
	}

	issueTestServer(t, expectedRequest{
		method: "PUT", path: "/api/runtimes/" + runtimeID + "/sharing", body: `{"shared_user_ids":[],"sharing_mode":"private"}`,
		status: 403, response: `{"error":{"code":"forbidden","message":"only the runtime owner or a workspace admin may change this machine"}}`,
	})
	if _, stderr, err = runIssueCLI(t, "", "runtime", "share", runtimeID, "--mode", "private"); err == nil || !strings.Contains(stderr, "runtime owner") {
		t.Fatalf("forbidden share = %q, %v", stderr, err)
	}

	for _, tc := range []struct {
		message string
		args    []string
	}{
		{"runtime ID must be a UUID", []string{"runtime", "rename", "laptop", "Build box"}},
		{"machine name cannot be empty", []string{"runtime", "rename", runtimeID, "  "}},
		{"--mode must be private, members, or workspace", []string{"runtime", "share", runtimeID}},
		{"--member requires --mode members", []string{"runtime", "share", runtimeID, "--mode", "workspace", "--member", memberID}},
		{"must be a user UUID", []string{"runtime", "share", runtimeID, "--mode", "members", "--member", "alice"}},
	} {
		expectCLIError(t, tc.message, tc.args...)
	}
}
