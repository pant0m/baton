package hookrelay

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestHookRelayAuthHostHeaderBodyCapAndDrain(t *testing.T) {
	srv, err := NewServer(FormatAntigravity)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	if len(srv.Token()) != 64 {
		t.Fatalf("expected 64-char hex token, got len=%d", len(srv.Token()))
	}

	client := &http.Client{}

	// 1. Missing or invalid Bearer token -> 401
	for _, hdr := range []string{"", "Bearer wrong", "Bearer " + srv.Token()[:63] + "x"} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL(), strings.NewReader(`{}`))
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("auth=%q: got status %d, want 401", hdr, resp.StatusCode)
		}
	}

	// 2. DNS rebinding Host header -> 403
	reqSpoof, _ := http.NewRequest(http.MethodPost, srv.URL(), strings.NewReader(`{}`))
	reqSpoof.Host = "evil.attacker.example:80"
	reqSpoof.Header.Set("Authorization", "Bearer "+srv.Token())
	respSpoof, err := client.Do(reqSpoof)
	if err != nil {
		t.Fatal(err)
	}
	respSpoof.Body.Close()
	if respSpoof.StatusCode != http.StatusForbidden {
		t.Fatalf("spoofed Host status = %d, want 403", respSpoof.StatusCode)
	}

	// 3. Oversized request body (> 64 KiB) -> 413
	huge := `{"event":"PreInvocation","pad":"` + strings.Repeat("a", (64<<10)+256) + `"}`
	reqBig, _ := http.NewRequest(http.MethodPost, srv.URL(), strings.NewReader(huge))
	reqBig.Header.Set("Authorization", "Bearer "+srv.Token())
	respBig, err := client.Do(reqBig)
	if err != nil {
		t.Fatal(err)
	}
	respBig.Body.Close()
	if respBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want 413", respBig.StatusCode)
	}

	// 4. Concurrent QueueSteer + ForwardWithEnv (even with >64 KiB raw CLI stdin!)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := "in-" + string(rune('a'+idx))
			msg := "steer-" + string(rune('a'+idx))
			if qerr := srv.QueueSteer(id, msg); qerr != nil {
				t.Errorf("QueueSteer: %v", qerr)
			}
		}(i)
	}
	wg.Wait()

	var out bytes.Buffer
	hugeCLIStdin := `{"conversationId":"conv-1","event":"PreInvocation","hugeToolOutput":"` + strings.Repeat("z", 100<<10) + `"}`
	err = ForwardWithEnv(strings.NewReader(hugeCLIStdin), &out, func(k string) string {
		switch k {
		case EnvURL:
			return srv.URL()
		case EnvToken:
			return srv.Token()
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("ForwardWithEnv: %v", err)
	}
	reply := strings.TrimSpace(out.String())
	if !strings.Contains(reply, `"injectSteps"`) || !strings.Contains(reply, "steer-a") || !strings.Contains(reply, "steer-b") {
		t.Fatalf("unexpected PreInvocation drain reply: %s", reply)
	}

	// Second drain after queue is empty returns "{}"
	out.Reset()
	_ = ForwardWithEnv(strings.NewReader(`{"conversationId":"conv-1"}`), &out, func(k string) string {
		if k == EnvURL {
			return srv.URL()
		}
		if k == EnvToken {
			return srv.Token()
		}
		return ""
	})
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("expected empty {} after drain, got %q", out.String())
	}

	// 5. Fail-open when server is closed / missing env / malformed stdin
	_ = srv.Close()
	for _, stdinVal := range []string{"not-json", `{}`} {
		out.Reset()
		if ferr := ForwardWithEnv(strings.NewReader(stdinVal), &out, func(k string) string {
			if k == EnvURL {
				return srv.URL()
			}
			return srv.Token()
		}); ferr != nil || strings.TrimSpace(out.String()) != "{}" {
			t.Fatalf("expected fail-open {}, got %q (err=%v)", out.String(), ferr)
		}
	}
}

func TestStageHookConfigPreservesUserHooksAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	staged, cleanup, extraEnv, err := StageHookConfig(dir, ".cursor", "hooks.json", []byte(`{"managed":"hook-relay"}`+"\n"), "hook-relay", nil)
	if err != nil || !staged {
		t.Fatalf("StageHookConfig = staged:%v, err:%v", staged, err)
	}
	if extraEnv["GIT_CONFIG_COUNT"] != "1" || extraEnv["GIT_CONFIG_KEY_0"] != "core.excludesFile" {
		t.Fatalf("unexpected git excludes env: %+v", extraEnv)
	}
	cleanup()
	if _, err := os.Stat(filepath.Join(dir, ".cursor")); !os.IsNotExist(err) {
		t.Fatalf("expected created .cursor dir to be removed on cleanup, stat err=%v", err)
	}

	// Existing unmanaged hooks.json must NOT be overwritten!
	if err := os.MkdirAll(filepath.Join(dir, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	userHooks := filepath.Join(dir, ".cursor", "hooks.json")
	if err := os.WriteFile(userHooks, []byte(`{"version":1,"user":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	staged2, cleanup2, _, err := StageHookConfig(dir, ".cursor", "hooks.json", []byte(`{"managed":"hook-relay"}`), "hook-relay", nil)
	if err != nil || staged2 {
		t.Fatalf("expected staged=false when user hooks exist, got staged=%v err=%v", staged2, err)
	}
	cleanup2()
	gotUser, _ := os.ReadFile(userHooks)
	if string(gotUser) != `{"version":1,"user":true}` {
		t.Fatalf("user hooks modified: %q", string(gotUser))
	}
}
