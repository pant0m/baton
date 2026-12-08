//go:build darwin || linux

package cliproc

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The test executable carries ordinary readable environment metadata on both hosts.
func TestRestartSelectsOnlyThisInstallation(t *testing.T) {
	t.Parallel()
	if ready := os.Getenv("CLIPROC_TEST_READY"); ready != "" {
		if err := os.WriteFile(ready, nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	launch := func(id string) <-chan error {
		ready := filepath.Join(t.TempDir(), "ready")
		cmd := exec.Command(os.Args[0], "-test.run=^TestRestartSelectsOnlyThisInstallation$")
		cmd.Env = append(os.Environ(), "CLIPROC_TEST_READY="+ready, "_CLIPROC_OWNER=fixture-"+filepath.Base(filepath.Dir(ready)))
		if id != "" {
			cmd.Env = append(cmd.Env, "_CLIPROC_INSTALLATION="+id)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("fixture did not start")
			}
			time.Sleep(10 * time.Millisecond)
		}
		return done
	}
	owner := t.TempDir()
	own, foreign, legacy := launch(owner), launch(t.TempDir()), launch("")
	if _, err := RecoverInstallation(t.Context(), owner, t.TempDir(), "docker"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-own:
	case <-time.After(5 * time.Second):
		t.Fatal("owned orphan survived restart")
	}
	select {
	case <-foreign:
		t.Fatal("foreign installation signalled")
	case <-legacy:
		t.Fatal("legacy process signalled")
	default:
	}
}

func TestRecoveryRetriesRetainedContainer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	docker := filepath.Join(dir, "docker")
	id := string(bytes.Repeat([]byte("a"), 64))
	if err := os.WriteFile(docker, []byte("#!/bin/sh\nexit 2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, err := RecoverInstallation(context.Background(), dir, dir, docker)
	if err != nil {
		t.Fatal(err)
	}
	env, err := writeContainerEnvFile(ctx, []string{"FAKE_SECRET=test"})
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(filepath.Dir(env), "cid")
	if err = os.WriteFile(record, []byte(id), 0600); err != nil {
		t.Fatal(err)
	}
	cleanupContainerRun(docker, env)
	if _, err = os.Stat(env); !os.IsNotExist(err) {
		t.Fatal("credential file retained")
	}
	if err = os.WriteFile(docker, []byte("#!/bin/sh\ntest \"$*\" = \"stop --time 3 "+id+"\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = RecoverInstallation(context.Background(), dir, dir, docker); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(record); !os.IsNotExist(err) {
		t.Fatal("recovered record still present")
	}
}
