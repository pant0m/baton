package cliproc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCloseReapsDetachedChildWithEmptyEnvAndLiveParent(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node required")
	}
	dir := t.TempDir()
	running := filepath.Join(dir, "running")
	if err := os.WriteFile(running, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(running) })
	js := `require('node:child_process').spawn('/bin/sh',['-c',"trap 'echo yes > terminated; exit' TERM; touch ready; while test -f running; do sleep 0.02; done"],{env:{},detached:true,stdio:'ignore'}).unref();
setInterval(()=>{},1000);`
	p, err := StartPersistent(PersistentSpec{Binary: "node", Args: []string{"-e", js}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child failed to start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.SetTurnHandlers(nil, nil)
	if _, err := os.Stat(filepath.Join(dir, "terminated")); !os.IsNotExist(err) {
		t.Fatal("turn cleanup signalled a still-parented child")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "terminated")); err != nil {
		t.Fatal("detached shell survived session close")
	}
}

func TestProcNamespaceMustAgreeWithPidfd(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status string
		want   bool
	}{
		{"NSpid:\t42\n", true}, {"NSpid:\t900\t42\n", false},
		{"NSpid:\t42\t42\n", false}, {"NSpid:\t17\n", false}, {"Pid:\t42\n", false},
	} {
		if got := sameProcNamespace([]byte(tc.status), 42); got != tc.want {
			t.Errorf("%q: verified=%v", tc.status, got)
		}
	}
}
