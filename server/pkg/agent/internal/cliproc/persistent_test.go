//go:build unix

package cliproc

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/agent"
)

func TestPersistentProcessMultiTurnAndGroupTermination(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "worker.sh")
	cleanedFile := filepath.Join(dir, "cleaned")
	childReady := filepath.Join(dir, "child-ready")
	childHeartbeat := filepath.Join(dir, "child-hb")

	script := `#!/bin/sh
set -eu
(
  trap 'exit 0' TERM
  printf ready > "` + childReady + `"
  while :; do
    printf '.' >> "` + childHeartbeat + `"
    /bin/sleep 0.02
  done
) </dev/null >/dev/null 2>&1 &
while [ ! -f "` + childReady + `" ]; do /bin/sleep 0.01; done
while IFS= read -r line; do
  printf 'echo:%s\n' "$line"
done
wait
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	cleaned := false
	proc, err := StartPersistent(PersistentSpec{
		Name:            "TestWorker",
		Binary:          scriptPath,
		Dir:             dir,
		InitialRedactor: agent.NewRedactor("secret-123"),
		Cleanup: func() {
			cleaned = true
			_ = os.WriteFile(cleanedFile, []byte("ok"), 0o600)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()

	if proc.PID() <= 0 || !proc.Alive() {
		t.Fatalf("PID=%d Alive=%v", proc.PID(), proc.Alive())
	}

	for turn := 1; turn <= 2; turn++ {
		got := make(chan string, 1)
		proc.SetTurnHandlers(func(line []byte) {
			got <- string(line)
		}, nil)
		if _, err := proc.Stdin().WriteJSON(context.Background(), map[string]int{"turn": turn}); err != nil {
			t.Fatalf("turn %d write: %v", turn, err)
		}
		select {
		case reply := <-got:
			if !strings.HasPrefix(reply, "echo:") {
				t.Fatalf("turn %d reply = %q", turn, reply)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("turn %d timed out waiting for stdout", turn)
		}
		proc.SetTurnHandlers(nil, nil)
	}

	if err := proc.Close(); err != nil {
		t.Fatal(err)
	}
	if proc.Alive() {
		t.Fatal("process still reports Alive after Close")
	}
	if !cleaned {
		t.Fatal("cleanup did not run on Close")
	}
	if syscall.Kill(proc.PID(), 0) != syscall.ESRCH {
		t.Fatalf("leader PID %d still alive after Close", proc.PID())
	}
	time.Sleep(40 * time.Millisecond)
	before, _ := os.ReadFile(childHeartbeat)
	time.Sleep(80 * time.Millisecond)
	after, _ := os.ReadFile(childHeartbeat)
	if len(after) != len(before) {
		t.Fatalf("background child in process group survived Close (%d -> %d)", len(before), len(after))
	}
}

func TestVerificationReleasesBackgroundServerPort(t *testing.T) {
	t.Parallel()
	backgroundServerPort(t, false, false)
}

func TestAgentExitReleasesBackgroundServerPort(t *testing.T) {
	t.Parallel()
	backgroundServerPort(t, true, false)
}

func TestDetachedBackgroundServerPort(t *testing.T) {
	t.Parallel()
	for _, cli := range []bool{false, true} {
		t.Run(strconv.FormatBool(cli), func(t *testing.T) { backgroundServerPort(t, cli, true) })
	}
}

func backgroundServerPort(t *testing.T, cli, detached bool) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is required for the background server fixture")
	}
	dir, cmd := backgroundFixture(t, detached)
	if cli {
		session, _ := start(t, Spec{Binary: "/bin/sh", Args: []string{"-c", cmd}, Dir: dir, Timeout: 5 * time.Second})
		result, err := Drain(session)
		if err != nil || result.Outcome != "completed" {
			t.Fatalf("mock CLI: %+v %v", result, err)
		}
	} else {
		result, err := Exec(t.Context(), agent.CommandSpec{Dir: dir, Command: cmd, Timeout: 5 * time.Second})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("command: %+v %v", result, err)
		}
	}
	assertPortReleased(t, dir)
}

func backgroundFixture(t *testing.T, detached bool) (string, string) {
	t.Helper()
	dir := t.TempDir()
	script := `const fs = require('node:fs');
const server = require('node:net').createServer(s => s.end()).listen(0, '127.0.0.1', function() {
  fs.writeFileSync('port.tmp', String(this.address().port));
  fs.renameSync('port.tmp','port');
});
process.on('SIGTERM', () => {
  fs.writeFileSync('terminated','yes');
  server.close();
});
setInterval(() => { if(fs.existsSync('stop') || !fs.existsSync('server.js')) process.exit(0); }, 20).unref();
setTimeout(() => process.exit(1), 30000).unref();`
	if err := os.WriteFile(filepath.Join(dir, "server.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(dir, "stop"), nil, 0600) })
	cmd := "node server.js </dev/null >/dev/null 2>&1 &"
	if detached {
		cmd = `node -e "require('node:child_process').spawn(process.execPath,['server.js'],{detached:true,stdio:'ignore'}).unref()";`
	}
	return dir, cmd + " while [ ! -s port ]; do sleep 0.01; done"
}

func portAddress(t *testing.T, dir string) string {
	t.Helper()
	port, err := os.ReadFile(filepath.Join(dir, "port"))
	if err != nil {
		t.Fatal(err)
	}
	return "127.0.0.1:" + string(port)
}

func assertPortReleased(t *testing.T, dir string) {
	t.Helper()
	listener, err := net.Listen("tcp4", portAddress(t, dir))
	if err != nil {
		t.Fatalf("background server still owns port: %v", err)
	}
	listener.Close()
	if _, err := os.Stat(filepath.Join(dir, "terminated")); err != nil {
		t.Fatal("background server did not receive TERM")
	}
}

func TestConcurrentPersistentTurnsOwnDetachedServers(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node required")
	}
	launch := func() (*PersistentProcess, string) {
		dir, cmd := backgroundFixture(t, true)
		p, err := StartPersistent(PersistentSpec{Binary: "/bin/sh", Args: []string{"-c", `while read line; do ` + cmd + `; echo ready; done`}, Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		ready := make(chan struct{}, 1)
		p.SetTurnHandlers(func([]byte) { ready <- struct{}{} }, nil)
		if _, err := p.Stdin().WriteJSON(t.Context(), "start"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("mock CLI timed out")
		}
		return p, dir
	}
	first, a := launch()
	second, b := launch()
	first.SetTurnHandlers(nil, nil)
	if !first.Alive() {
		t.Fatal("detached command retired warm CLI")
	}
	c, err := net.DialTimeout("tcp4", portAddress(t, a), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	first.Close()
	assertPortReleased(t, a)
	conn, err := net.DialTimeout("tcp4", portAddress(t, b), time.Second)
	if err != nil {
		t.Fatalf("other run lost its server: %v", err)
	}
	conn.Close()
	second.Close()
	assertPortReleased(t, b)
}

func TestCompletedAgentKeepsVerdictDuringDetachedCleanup(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node required")
	}
	dir, cmd := backgroundFixture(t, true)
	f, err := os.OpenFile(filepath.Join(dir, "server.js"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("\nprocess.removeAllListeners('SIGTERM'); process.on('SIGTERM', () => fs.writeFileSync('terminated','yes'));\n")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatalf("configure TERM handler: %v %v", err, closeErr)
	}
	session, _ := start(t, Spec{Binary: "/bin/sh", Args: []string{"-c", cmd}, Dir: dir, Timeout: 2 * time.Second})
	result, err := Drain(session)
	if err != nil || result.Outcome != "completed" {
		t.Fatalf("successful CLI changed verdict during cleanup: %+v, %v", result, err)
	}
	assertPortReleased(t, dir)
}

func TestPersistentTurnKeepsStdioHelpers(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node required")
	}
	dir := t.TempDir()
	helper := `const fs = require('node:fs');
process.on('SIGTERM', () => {
  fs.writeFileSync(process.argv[1] + '.terminated', 'yes');
  process.exit(0);
});
setTimeout(() => process.exit(1), 30000);
process.stdin.pipe(process.stdout);`
	cli := `const {spawn} = require('node:child_process');
const readline = require('node:readline');
function start(name) {
  const child = spawn(process.execPath, ['-e', process.argv[1], name], {
    detached: name === 'startup', stdio: ['pipe', 'pipe', 'inherit']
  });
  return {child, replies: readline.createInterface({input: child.stdout})[Symbol.asyncIterator]()};
}
async function ping(helper, turn) {
  if (helper.child.stdin.destroyed) return 'closed';
  helper.child.stdin.write(turn + '\n');
  const reply = await helper.replies.next();
  return reply.done ? 'closed' : reply.value;
}
const startup = start('startup');
let lazy;
(async () => {
  for await (const turn of readline.createInterface({input: process.stdin})) {
    lazy ??= start('lazy');
    console.log('startup=' + await ping(startup, turn) + ' lazy=' + await ping(lazy, turn));
  }
})();`
	p, err := StartPersistent(PersistentSpec{Binary: "node", Args: []string{"-e", cli, helper}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for turn := 1; turn <= 3; turn++ {
		reply := make(chan string, 1)
		p.SetTurnHandlers(func(line []byte) { reply <- string(line) }, nil)
		if _, err := p.Stdin().WriteJSON(t.Context(), turn); err != nil {
			t.Fatal(err)
		}
		want := "startup=" + strconv.Itoa(turn) + " lazy=" + strconv.Itoa(turn)
		select {
		case got := <-reply:
			if got != want {
				t.Fatalf("turn %d: got %q, want %q", turn, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("turn %d: helper exchange timed out: %s", turn, p.Stderr(nil))
		}
		p.SetTurnHandlers(nil, nil)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"startup", "lazy"} {
		if _, err := os.Stat(filepath.Join(dir, name+".terminated")); err != nil {
			t.Errorf("helper %s did not receive TERM on close: %v", name, err)
		}
	}
}

func TestWrappedToolKeepsWarmSession(t *testing.T) {
	t.Parallel()
	p, err := StartPersistent(PersistentSpec{Binary: "/bin/sh", Args: []string{"-c",
		`mkfifo input output; sh -c 'cat <input >output &'; exec 3>input 4<output; while read x; do echo "$x" >&3; read y <&4; echo "$y"; done`}, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	reply := make(chan string, 1)
	p.SetTurnHandlers(func(line []byte) { reply <- string(line) }, nil)
	if _, err := p.Stdin().WriteJSON(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-reply:
		if got != "1" {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tool did not reply")
	}
	p.SetTurnHandlers(nil, nil)
	if !p.Alive() {
		t.Fatal("session with wrapped tool retired at turn end")
	}
}
