package cliproc_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
)

type lineCaptureParser struct {
	lines []string
}

func (p *lineCaptureParser) Line(_ *cliproc.Emitter, line []byte) {
	p.lines = append(p.lines, string(line))
}

func (p *lineCaptureParser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	if waitErr != nil {
		return cliproc.Verdict{Failure: cliproc.ExitFailure(waitErr, stderr)}
	}
	return cliproc.Verdict{FinalText: strings.Join(p.lines, "\n")}
}

func TestStartContainerUsesEnvFileRewritesLocalhostAndStripsSecretsFromArgv(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell fake docker script requires POSIX sh")
	}
	tmp := t.TempDir()
	hostWork := filepath.Join(tmp, "work")
	skillDir := filepath.Join(tmp, "skills")
	if err := os.MkdirAll(hostWork, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skillDir, 0700); err != nil {
		t.Fatal(err)
	}

	argvDump := filepath.Join(tmp, "docker-argv.txt")
	envFilePathRecord := filepath.Join(tmp, "env-file-path.txt")
	envContentDump := filepath.Join(tmp, "env-content.txt")

	fakeDocker := filepath.Join(tmp, "fake-docker")
	script := `#!/bin/sh
set -eu
printf '%s\n' "$@" > "` + argvDump + `"
envfile=""
workdir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--env-file" ]; then
    envfile="$arg"
  elif [ "$prev" = "-w" ]; then
    workdir="$arg"
  fi
  prev="$arg"
done
printf '%s' "$envfile" > "` + envFilePathRecord + `"
cp "$envfile" "` + envContentDump + `"
set -a
. "$envfile"
set +a
cd "$workdir"
printf 'api=%s\n' "$BATON_API_URL"
`
	if err := os.WriteFile(fakeDocker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	secretToken := "bat_run_0123456789abcdef0123456789abcdef01234567"
	secretAPIKey := "sk-super-secret-container-test-key-123456"
	redactor := agent.NewRedactor(secretToken, secretAPIKey)
	parser := &lineCaptureParser{}

	sess, err := cliproc.Start(t.Context(), cliproc.Spec{
		Name:   "ContainerTest",
		Binary: "fake-agent-cli",
		Args:   []string{"--headless", "--flag", "safe"},
		Env: []string{
			"BATON_API_URL=http://127.0.0.1:8080",
			"BATON_RUN_TOKEN=" + secretToken,
			"OPENAI_API_KEY=" + secretAPIKey,
		},
		Dir:      hostWork,
		Timeout:  10 * time.Second,
		Redactor: redactor,
		Parser:   parser,
		Container: &cliproc.ContainerSpec{
			DockerBinary:     fakeDocker,
			Image:            "ubuntu:24.04",
			HostWorkDir:      hostWork,
			ContainerWorkDir: hostWork,
			Mounts: []cliproc.MountSpec{
				{HostPath: skillDir, ContainerPath: skillDir, ReadOnly: true},
			},
			Network: "bridge",
		},
	})
	if err != nil {
		t.Fatalf("cliproc.Start with Container: %v", err)
	}
	res, err := cliproc.Drain(sess)
	if err != nil || res.Outcome != "completed" {
		t.Fatalf("Drain = %+v, err = %v", res, err)
	}
	if !strings.Contains(res.FinalText, "api=http://host.docker.internal:8080") {
		t.Fatalf("FinalText = %q, want rewritten host.docker.internal BATON_API_URL", res.FinalText)
	}

	argvBytes, err := os.ReadFile(argvDump)
	if err != nil {
		t.Fatal(err)
	}
	argv := string(argvBytes)
	for _, secret := range []string{secretToken, secretAPIKey} {
		if strings.Contains(argv, secret) {
			t.Fatalf("secret %q leaked into docker CLI arguments:\n%s", secret, argv)
		}
	}
	for _, required := range []string{
		"run", "--rm", "-i", "--init",
		"--security-opt", "no-new-privileges",
		"--cap-drop", "ALL",
		"--add-host=host.docker.internal:host-gateway",
		"--network", "bridge",
		"--env-file",
		"-w", hostWork,
		hostWork + ":" + hostWork,
		skillDir + ":" + skillDir + ":ro",
		"ubuntu:24.04", "fake-agent-cli", "--headless",
	} {
		if !strings.Contains(argv, required) {
			t.Errorf("docker argv missing %q:\n%s", required, argv)
		}
	}

	envContentBytes, err := os.ReadFile(envContentDump)
	if err != nil {
		t.Fatal(err)
	}
	envContent := string(envContentBytes)
	if !strings.Contains(envContent, "BATON_API_URL=http://host.docker.internal:8080\n") ||
		!strings.Contains(envContent, "BATON_RUN_TOKEN="+secretToken+"\n") {
		t.Fatalf("unexpected env file content:\n%s", envContent)
	}

	envFilePathBytes, err := os.ReadFile(envFilePathRecord)
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(string(envFilePathBytes)); !os.IsNotExist(statErr) {
		t.Fatalf("expected temp env file %q to be removed after run cleanup, statErr = %v", string(envFilePathBytes), statErr)
	}
}

func TestCancelledContainerStopsItsExactID(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	const id = "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
	fake := filepath.Join(dir, "docker")
	body := `#!/bin/sh
if [ "$1" = stop ]; then printf '%s' "$*" > "` + dir + `/stopped"; exit 0; fi
while [ "$#" -gt 1 ]; do
 if [ "$1" = --cidfile ]; then printf '%s' "` + id + `" > "$2"; break; fi
 shift
done
touch "` + dir + `/started"
exec sleep 60
`
	if err := os.WriteFile(fake, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := cliproc.Start(ctx, cliproc.Spec{Binary: "fixture", Redactor: agent.NewRedactor(), Parser: &lineCaptureParser{}, Container: &cliproc.ContainerSpec{DockerBinary: fake}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			cliproc.Drain(s)
			t.Fatal("mock docker did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	cliproc.Drain(s)
	stopped, err := os.ReadFile(filepath.Join(dir, "stopped"))
	if err != nil || string(stopped) != "stop --time 3 "+id {
		t.Fatalf("missing container stop: %s %v", stopped, err)
	}
}

func TestFailedDockerClientStopsRecordedID(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	const id = "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
	fake := filepath.Join(dir, "docker")
	body := `#!/bin/sh
if [ "$1" = stop ]; then printf '%s' "$*" > "` + dir + `/stopped"; exit 0; fi
while [ "$#" -gt 1 ]; do
 if [ "$1" = --cidfile ]; then printf '%s' "` + id + `" > "$2"; break; fi
 shift
done
touch "` + dir + `/started"
exit 1
`
	if err := os.WriteFile(fake, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := cliproc.Start(ctx, cliproc.Spec{Binary: "fixture", Redactor: agent.NewRedactor(), Parser: &lineCaptureParser{}, Container: &cliproc.ContainerSpec{DockerBinary: fake}})
	if err != nil {
		t.Fatal(err)
	}
	cliproc.Drain(s)
	stopped, err := os.ReadFile(filepath.Join(dir, "stopped"))
	if err != nil || string(stopped) != "stop --time 3 "+id {
		t.Fatalf("missing container stop: %s %v", stopped, err)
	}
}

func TestFailedContainerStopRetainsFullID(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	const id = "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
	fake := filepath.Join(dir, "docker")
	body := `#!/bin/sh
if [ "$1" = stop ]; then printf '%s' "$*" > "` + dir + `/stopped"; exit 1; fi
while [ "$#" -gt 1 ]; do
 if [ "$1" = --cidfile ]; then printf '%s' "` + id + `" > "$2"; printf "%s" "$2" > "` + dir + `/cidpath"; break; fi
 shift
done
touch "` + dir + `/started"
exit 1
`
	if err := os.WriteFile(fake, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := cliproc.Start(ctx, cliproc.Spec{Binary: "fixture", Redactor: agent.NewRedactor(), Parser: &lineCaptureParser{}, Container: &cliproc.ContainerSpec{DockerBinary: fake}})
	if err != nil {
		t.Fatal(err)
	}
	cliproc.Drain(s)
	stopped, err := os.ReadFile(filepath.Join(dir, "stopped"))
	if err != nil || string(stopped) != "stop --time 3 "+id {
		t.Fatalf("missing container stop: %s %v", stopped, err)
	}
	path, err := os.ReadFile(filepath.Join(dir, "cidpath"))
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(string(path)))
	if retained, err := os.ReadFile(string(path)); err != nil || string(retained) != id {
		t.Fatalf("failed container stop lost full ID: %v", err)
	}
}
