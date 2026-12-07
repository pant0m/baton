package handler_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func collabPort(t *testing.T) string {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

// This opt-in suite launches the same two entry points as the release, with
// credentials issued by the standard run fixture and its private database.
func TestLiveDocumentProcesses(t *testing.T) {
	binary := os.Getenv("BATON_COLLAB_TEST_SERVER")
	if binary == "" {
		t.Skip("set BATON_COLLAB_TEST_SERVER to the built server binary for headless integration")
	}
	f := newRunAuthFixture(t)
	other, otherID := f.member(t, f.ws, "live-contributor@example.test", "member")
	second := createAccessToken(t, other.server, other.client, other.csrf, tokenPayload).Token
	oversized := fieldID(t, collaborationFields(t, f.projectFixture, "POST", "/api/docs", `{"title":"Legacy large"}`, 201)["id"])
	if _, e := f.server.Pool.Exec(t.Context(), "UPDATE docs SET content=$1 WHERE workspace_id=$2 AND id=$3", strings.Repeat("x", (2<<20)+1), f.ws, oversized); e != nil {
		t.Fatal(e)
	}
	uri, e := url.Parse(os.Getenv("BATON_TEST_DATABASE_URL"))
	if e != nil {
		t.Fatal(e)
	}
	uri.Path = "/" + f.server.Pool.Config().ConnConfig.Database
	public, internal, collab := collabPort(t), collabPort(t), collabPort(t)
	var saveStatus, refused atomic.Int32
	var restart func() error
	var processMu sync.Mutex
	internalOrigin, _ := url.Parse("http://127.0.0.1:" + internal)
	internalProxy := httputil.NewSingleHostReverseProxy(internalOrigin)
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status := saveStatus.Load(); status != 0 && strings.HasSuffix(r.URL.Path, "/save") {
			refused.Add(1)
			http.Error(w, "test save refusal", int(status))
			return
		}
		internalProxy.ServeHTTP(w, r)
	}))
	defer private.Close()
	var blockControl atomic.Bool
	reset := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/save-status" {
			if code := r.URL.Query().Get("code"); code != "" {
				n, err := strconv.Atoi(code)
				if err != nil {
					http.Error(w, "invalid status", 400)
					return
				}
				saveStatus.Store(int32(n))
				refused.Store(0)
			}
			fmt.Fprint(w, refused.Load())
			return
		}
		if r.URL.Path == "/restart-go" {
			processMu.Lock()
			defer processMu.Unlock()
			if err := restart(); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/control" {
			blockControl.Store(r.URL.Query().Get("off") == "1")
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/agent-trigger" {
			_, err := f.server.Pool.Exec(r.Context(), "UPDATE runs SET triggered_by_type='agent', triggered_by_id=agent_id, origin_user_id=NULL WHERE workspace_id=$1 AND id=$2", f.ws, f.bundle.Run.ID)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			w.WriteHeader(204)
			return
		}
		_, e := f.server.Pool.Exec(r.Context(), "UPDATE doc_collab_states SET state=NULL WHERE workspace_id=$1 AND doc_id=$2", f.ws, r.URL.Query().Get("id"))
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		w.WriteHeader(204)
	}))
	defer reset.Close()
	shared := []string{"BATON_COLLAB_SECRET=test-only-secret-at-least-32-bytes", "BATON_COLLAB_URL=http://127.0.0.1:" + collab, "BATON_COLLAB_INTERNAL_URL=" + private.URL, "BATON_COLLAB_INTERNAL_ADDR=127.0.0.1:" + internal, "BATON_COLLAB_PORT=" + collab, "BATON_COLLAB_STATE_DIR=" + t.TempDir()}
	upstream, _ := url.Parse("http://127.0.0.1:" + collab)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blockControl.Load() && strings.HasPrefix(r.URL.Path, "/internal/") {
			http.Error(w, "unavailable", 503)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer control.Close()
	env := append(append(os.Environ(), shared...), "BATON_COLLAB_URL="+control.URL, "BATON_DATABASE_URL="+uri.String(), "BATON_JWT_SECRET=0123456789abcdef0123456789abcdef", "BATON_HOST=127.0.0.1", "BATON_PORT="+public, "BATON_STORAGE_DIR="+t.TempDir())
	var goServer *exec.Cmd
	start := func() error {
		goServer = exec.Command(binary)
		goServer.Env = env
		goServer.Stderr = os.Stderr
		return goServer.Start()
	}
	restart = func() error { goServer.Process.Kill(); goServer.Wait(); return start() }
	if err := start(); err != nil {
		t.Fatal(err)
	}
	defer func() { processMu.Lock(); defer processMu.Unlock(); goServer.Process.Kill(); goServer.Wait() }()
	cmd := exec.CommandContext(t.Context(), "pnpm", "exec", "vitest", "run", "integration/live.test.ts", "--reporter=verbose", "--testTimeout=15000")

	cmd.Dir = filepath.Join("..", "..", "..", "apps", "collab")
	origin, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var cookies []string
	for _, cookie := range f.client.Jar.Cookies(origin) {
		cookies = append(cookies, cookie.String())
	}
	cmd.Env = append(append(os.Environ(), shared...), "LIVE_COOKIE="+strings.Join(cookies, "; "), "LIVE_CSRF="+f.csrf, "LIVE_RESET="+reset.URL, "LIVE_API=http://127.0.0.1:"+public, "LIVE_WS="+f.ws.String(), "LIVE_PAT="+f.pat, "LIVE_OTHER="+second, "LIVE_OTHER_ID="+otherID.String(), "LIVE_AGENT="+f.bundle.RunToken, "LIVE_LARGE="+oversized)
	output, err := cmd.CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal(err)
	}
}
