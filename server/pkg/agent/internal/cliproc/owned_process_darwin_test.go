package cliproc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDetachedSystemShellAfterParentExit(t *testing.T) {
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
	// SIP hides the environment of /bin/sh. The original parent identity
	// remains available even after the shell moves to launchd.
	js := `const fs=require('node:fs');
require('node:child_process').spawn('/bin/sh',['-c',"trap 'echo yes > terminated; exit' TERM; touch ready; while test -f running; do sleep 0.02; done"],{detached:true,stdio:'ignore'}).unref();
const ready=setInterval(()=>{if(fs.existsSync('ready'))clearInterval(ready)},10);`
	s, _ := start(t, Spec{Binary: "node", Args: []string{"-e", js}, Dir: dir, Timeout: 5 * time.Second})
	result, err := Drain(s)
	if err != nil || result.Outcome != "completed" {
		t.Fatalf("%+v %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "terminated")); err != nil {
		t.Fatal("detached system shell survived parent exit")
	}
}
