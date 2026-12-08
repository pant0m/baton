package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func TestDockerWorktreeProbeAndContainerExecution(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell fake docker script requires POSIX sh")
	}
	tmp := t.TempDir()
	dockerArgsLog := filepath.Join(tmp, "docker-run-args.log")

	fakeDocker := filepath.Join(tmp, "fake-docker")
	dockerScript := `#!/bin/sh
set -eu
if [ "${1:-}" = "info" ]; then
  printf '27.3.1\n'
  exit 0
fi
if [ "${1:-}" = "--version" ]; then
  printf 'Docker version 27.3.1\n'
  exit 0
fi
if [ "${1:-}" != "run" ]; then
  echo "unexpected docker subcommand: $*" >&2
  exit 1
fi
printf '%s\n' "$@" > "` + dockerArgsLog + `"
shift
envfile=""
workdir=""
while [ $# -gt 0 ]; do
  case "$1" in
    --rm|-i|--init)
      shift
      ;;
    --security-opt|--cap-drop|--network|--env-file|--cidfile|-w|-v)
      flag="$1"
      val="$2"
      if [ "$flag" = "--env-file" ]; then envfile="$val"; fi
      if [ "$flag" = "-w" ]; then workdir="$val"; fi
      shift 2
      ;;
    --add-host=*)
      shift
      ;;
    *)
      image="$1"
      shift
      break
      ;;
  esac
done
export FAKE_CONTAINER_IMAGE="$image"
if [ -n "$envfile" ]; then
  set -a
  . "$envfile"
  set +a
fi
if [ -n "$workdir" ]; then
  cd "$workdir"
fi
exec "$@"
`
	if err := os.WriteFile(fakeDocker, []byte(dockerScript), 0700); err != nil {
		t.Fatal(err)
	}

	browseRoot, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		DataDir:              t.TempDir(),
		BrowseRoot:           browseRoot,
		MachineName:          "docker-test",
		MaxConcurrency:       2,
		SkillScanDirs:        []string{},
		LocalUserConfigDir:   t.TempDir(),
		PollInterval:         50 * time.Millisecond,
		WSHeartbeatInterval:  100 * time.Millisecond,
		RunHeartbeatInterval: 30 * time.Millisecond,
		DockerBinary:         fakeDocker,
	}
	if !probeDockerSandbox(t.Context(), cfg) {
		t.Fatal("probeDockerSandbox = false, want true with fake docker")
	}

	source := filepath.Join(cfg.BrowseRoot, "repo")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	wsCfg := WorkspaceConfig{DataDir: cfg.DataDir, BrowseRoot: cfg.BrowseRoot}
	git := func(args ...string) {
		t.Helper()
		if _, err := workspaceGit(wsCfg).Output(t.Context(), "", append([]string{"-C", source}, args...)...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	git("init", "-b", "main")
	git("config", "user.email", "dev@example.com")
	git("config", "user.name", "Dev")
	if err := os.WriteFile(filepath.Join(source, "app.txt"), []byte("initial\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "app.txt")
	git("commit", "-m", "initial")

	fakeAgent := fakePi(t, `
printf 'container-image=%s\napi=%s\n' "$FAKE_CONTAINER_IMAGE" "$BATON_API_URL" > container-proof.txt
printf '%s\n' '{"type":"session","id":"docker-wt-sess"}'
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","provider":"test","model":"test","stopReason":"stop","content":[{"type":"text","text":"sandboxed work complete"}],"usage":{"input":3,"output":5,"totalTokens":8}}}'
printf '%s\n' '{"type":"agent_settled"}'
`)
	cfg.Binaries = map[string]string{agent.KindPi: fakeAgent}

	workspaceID := uuid.New()
	runtimeID := uuid.New()
	runID := uuid.New()
	issueID := uuid.New()
	projectID := uuid.New()
	agentID := uuid.New()
	skillID := uuid.New()
	cfg.WorkspaceID = workspaceID.String()

	var registeredDockerCap atomic.Bool
	var startAck atomic.Pointer[protocol.RunContextAck]
	finished := make(chan protocol.FinishRunRequest, 1)
	var claimed atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			in := readRequest[protocol.RegisterRequest](t, r)
			if len(in.Runtimes) == 1 && in.Runtimes[0].Capabilities.DockerSandbox && in.Runtimes[0].Capabilities.LocalWorktree {
				registeredDockerCap.Store(true)
			}
			respond(t, w, protocol.RegisterResponse{
				MachineID: in.MachineID,
				Runtimes: []protocol.RegisteredRuntime{{
					ID:         runtimeID,
					MachineID:  in.MachineID,
					CLIKind:    agent.KindPi,
					Generation: 1,
				}},
			})
		case "/api/daemon/ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/api/daemon/runs/claim":
			if claimed.Swap(true) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			idData, _ := os.ReadFile(filepath.Join(cfg.DataDir, "identity.json"))
			var ident struct {
				MachineID string `json:"machine_id"`
			}
			_ = json.Unmarshal(idData, &ident)
			respond(t, w, protocol.RunExecutionBundle{
				Run: protocol.RunDescriptor{
					ID:          runID,
					WorkspaceID: workspaceID,
					Scope:       "issue",
					IssueID:     issueID,
					AgentID:     agentID,
					RuntimeID:   runtimeID,
					RunMode:     "json",
					Attempt:     1,
					TriggerKind: "assign",
					Generation:  1,
				},
				RunToken:          testRunToken,
				RunTokenExpiresAt: time.Now().Add(time.Hour),
				Issue: protocol.IssueSnapshot{
					ID:         issueID,
					Identifier: "BAT-42",
					Title:      "Run inside Docker worktree",
					StatusKey:  "in_progress",
					Priority:   "high",
					ProjectID:  &projectID,
				},
				Project: &protocol.ProjectSnapshot{
					ID:   projectID,
					Name: "Sandbox Project",
					Resources: []protocol.ProjectResourceSnapshot{{
						ID:          uuid.New(),
						Kind:        "local_directory",
						MachineID:   ident.MachineID,
						Path:        source,
						Mode:        "docker_worktree",
						DockerImage: "node:22-bookworm",
					}},
				},
				Agent: protocol.AgentExecutionConfig{
					ID:      agentID,
					Name:    "Builder",
					EnvVars: map[string]string{"CUSTOM_SECRET": "top-secret-42"},
				},
				Skills: []protocol.SkillBundle{{
					ID:          skillID,
					Name:        "docker-helper",
					Description: "Helper skill",
					Content:     "Use container safely.",
				}},
			})
		case "/api/daemon/runs/" + runID.String() + "/start":
			in := readRequest[protocol.StartRunRequest](t, r)
			if in.ContextAck != nil {
				ackCopy := *in.ContextAck
				startAck.Store(&ackCopy)
			}
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", StartedAt: time.Now().UTC()})
		case "/api/daemon/runs/" + runID.String() + "/events":
			in := readRequest[protocol.EventsBatchRequest](t, r)
			var last int64
			if len(in.Events) > 0 {
				last = in.Events[len(in.Events)-1].Seq
			}
			respond(t, w, protocol.EventsBatchResponse{Inserted: len(in.Events), AckedSeq: last})
		case "/api/daemon/runs/" + runID.String() + "/usage",
			"/api/daemon/runs/" + runID.String() + "/diff",
			"/api/daemon/runs/" + runID.String() + "/session",
			"/api/daemon/runs/" + runID.String() + "/directory-wait":
			w.WriteHeader(http.StatusNoContent)
		case "/api/daemon/runs/" + runID.String() + "/heartbeat":
			respond(t, w, protocol.RunHeartbeatResponse{
				RunID:      runID,
				Status:     "running",
				LeaseUntil: time.Now().Add(time.Minute),
			})
		case "/api/daemon/runs/" + runID.String() + "/finish":
			in := readRequest[protocol.FinishRunRequest](t, r)
			select {
			case finished <- in:
			default:
			}
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: "completed"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	cfg.APIURL = server.URL
	cfg.PAT = testPAT
	runCtx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(runCtx, cfg)
	}()

	var fin protocol.FinishRunRequest
	select {
	case fin = <-finished:
		cancel()
	case <-runCtx.Done():
		t.Fatal("timed out waiting for docker_worktree run to finish")
	}
	if err := <-done; err != nil {
		t.Fatalf("daemon Run returned error: %v", err)
	}

	if !registeredDockerCap.Load() {
		t.Fatal("daemon did not advertise DockerSandbox capability")
	}
	ack := startAck.Load()
	if ack == nil || ack.WorkspaceStrategy != "docker_worktree" || ack.WorktreeBranch != "baton/builder/bat-42" || ack.StagedSkillCount != 1 {
		t.Fatalf("unexpected start context ack: %+v", ack)
	}
	if fin.Outcome != "completed" || fin.BranchName != "baton/builder/bat-42" {
		t.Fatalf("unexpected finish request: %+v", fin)
	}

	proof, err := workspaceGit(wsCfg).Output(t.Context(), "", "-C", source, "show", "baton/builder/bat-42:container-proof.txt")
	if err != nil {
		t.Fatalf("read committed container-proof.txt from branch: %v", err)
	}
	if !strings.Contains(proof, "container-image=node:22-bookworm") || !strings.Contains(proof, "api=http://host.docker.internal:") {
		t.Fatalf("unexpected container proof content:\n%s", proof)
	}

	dockerArgs, err := os.ReadFile(dockerArgsLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dockerArgs), testRunToken) || strings.Contains(string(dockerArgs), "top-secret-42") {
		t.Fatalf("credentials leaked into docker run argv:\n%s", string(dockerArgs))
	}
}
