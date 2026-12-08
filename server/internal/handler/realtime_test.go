package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/testutil"
)

const realtimeOrigin = "http://127.0.0.1:3000"

func dialRealtime(t *testing.T, f projectFixture, workspace, origin, bearer string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return dialRealtimeQuery(t, f, "workspace_id="+workspace, origin, bearer)
}

func dialRealtimeQuery(t *testing.T, f projectFixture, query, origin, bearer string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	headers := make(http.Header)
	if origin != "" {
		headers.Set("Origin", origin)
	}
	if bearer != "" {
		headers.Set("Authorization", "Bearer "+bearer)
	} else if f.client != nil {
		u, err := url.Parse(f.server.URL)
		if err != nil {
			t.Fatal(err)
		}
		for _, cookie := range f.client.Jar.Cookies(u) {
			headers.Add("Cookie", cookie.String())
		}
	}
	conn, resp, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(f.server.URL, "http")+"/api/realtime?"+query, headers)
	if conn != nil {
		t.Cleanup(func() { conn.Close() })
	}
	return conn, resp, err
}

func openRealtime(t *testing.T, f projectFixture) *websocket.Conn {
	t.Helper()
	conn, resp, err := dialRealtime(t, f, f.ws.String(), realtimeOrigin, "")
	if err != nil {
		t.Fatalf("upgrade: %v (%v)", err, resp)
	}
	return conn
}

func rejectedRealtime(t *testing.T, f projectFixture, workspace, origin, bearer string, status int, body string) {
	t.Helper()
	_, resp, err := dialRealtime(t, f, workspace, origin, bearer)
	if err == nil || resp == nil {
		t.Fatalf("upgrade response = %v, error = %v", resp, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status || strings.TrimSpace(string(raw)) != body {
		t.Fatalf("upgrade = %d %s (%v), want %d %s", resp.StatusCode, raw, err, status, body)
	}
}

const forbiddenRealtime = `{"error":{"code":"forbidden","message":"forbidden"}}`

func TestUpgradeRequiresMembership(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	outside := f
	outside.client = nil
	rejectedRealtime(t, outside, "bad", "", "", 401, `{"error":{"code":"unauthorized","message":"unauthorized"}}`)
	outside.client, _ = loginOtherTokenUser(t, f.server)
	rejectedRealtime(t, outside, f.ws.String(), realtimeOrigin, "", 403, forbiddenRealtime)
	rejectedRealtime(t, f, uuid.NewString(), realtimeOrigin, "", 403, forbiddenRealtime)
	rejectedRealtime(t, f, "bad", realtimeOrigin, "", 403, forbiddenRealtime)
	rejectedRealtime(t, f, f.ws.String()+"&workspace_id="+f.ws.String(), realtimeOrigin, "", 403, forbiddenRealtime)
}

func TestUpgradeChecksOrigin(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	rejectedRealtime(t, f, f.ws.String(), "http://evil.example", "", 403, forbiddenRealtime)
	rejectedRealtime(t, f, f.ws.String(), realtimeOrigin+"/", "", 403, forbiddenRealtime)
	rejectedRealtime(t, f, f.ws.String(), "", "", 403, forbiddenRealtime)
	rejectedRealtime(t, f, f.ws.String(), "null", "", 403, forbiddenRealtime)
	openRealtime(t, f)
	token := createAccessToken(t, f.server, f.client, f.csrf, `{"name":"Realtime"}`)
	if _, resp, err := dialRealtime(t, f, f.ws.String(), "", token.Token); err != nil {
		t.Fatalf("bearer upgrade: %v (%v)", err, resp)
	}
}

type receivedEvent struct {
	Type        string          `json:"type"`
	WorkspaceID uuid.UUID       `json:"workspace_id"`
	Actor       json.RawMessage `json:"actor"`
	Payload     json.RawMessage `json:"payload"`
}

func expectRealtime(t *testing.T, conn *websocket.Conn, ws uuid.UUID, kinds ...string) []receivedEvent {
	t.Helper()
	out := make([]receivedEvent, 0, len(kinds))
	for _, kind := range kinds {
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var event receivedEvent
		frame, payload, err := conn.ReadMessage()
		if err != nil || frame != websocket.TextMessage || json.Unmarshal(payload, &event) != nil || event.Type != kind || event.WorkspaceID != ws || len(event.Actor) == 0 || len(event.Payload) == 0 {
			t.Fatalf("frame = %d %s (%v), want %s in %s", frame, payload, err, kind, ws)
		}
		out = append(out, event)
	}
	return out
}

func sameRealtimeJSON(t *testing.T, a, b []byte) {
	t.Helper()
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil || !reflect.DeepEqual(x, y) {
		t.Fatalf("JSON differs\n%s\n%s", a, b)
	}
}

func TestIssueLifecycleEventsArriveAfterCommit(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	conn := openRealtime(t, f.projectFixture)
	path, created := f.create(t, `{"title":"Before"}`)
	events := expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
	resp, body := f.request(t, "GET", path, "")
	if resp.StatusCode != 200 {
		t.Fatal(body)
	}
	sameRealtimeJSON(t, events[0].Payload, []byte(body))
	sameRealtimeJSON(t, events[0].Actor, created["creator"])
	sameRealtimeJSON(t, events[1].Payload, []byte(fmt.Sprintf(`{"issue_id":%s}`, created["id"])))
	f.write(t, "PATCH", path, `{"title":"After","revision":1}`, 200)
	expectRealtime(t, conn, f.ws, "issue:updated", "activity:created")
	resp, body = f.request(t, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatal(body)
	}
	expectRealtime(t, conn, f.ws, "issue:deleted")
}

func TestFailedWritePublishesNothing(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Before"}`)
	f.write(t, "PATCH", path, `{"title":"After","revision":1}`, 200)
	conn := openRealtime(t, f.projectFixture)
	resp, body := f.request(t, "PATCH", path, `{"title":"Stale","revision":1}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
	resp, body = f.request(t, "PATCH", path, `{"priority":"invalid"}`)
	assertStatusError(t, resp, body, 400, "validation", "priority")
	member, _ := f.member(t, f.ws, "realtime-denied@example.com", "member")
	resp, body = issueFixture{member}.request(t, "DELETE", path, "")
	assertStatusError(t, resp, body, 403, "forbidden", "")
	f.write(t, "PATCH", path, `{"title":"After","revision":2}`, 200)
	f.write(t, "PATCH", path, `{"description":"Sentinel","revision":2}`, 200)
	events := expectRealtime(t, conn, f.ws, "issue:updated", "activity:created")
	if !strings.Contains(string(events[0].Payload), "Sentinel") {
		t.Fatalf("an event from an earlier write arrived: %s", events[0].Payload)
	}
}

func realtimeRequest(t *testing.T, f projectFixture, method, path, data string, status int) string {
	t.Helper()
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, data)
	if resp.StatusCode != status {
		t.Fatalf("%s %s = %d %s, want %d", method, path, resp.StatusCode, body, status)
	}
	return body
}

func expectPayload(t *testing.T, conn *websocket.Conn, ws uuid.UUID, kind, payload string) {
	t.Helper()
	sameRealtimeJSON(t, expectRealtime(t, conn, ws, kind)[0].Payload, []byte(payload))
}

func TestUpgradeConnectionLimit(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	var first *websocket.Conn
	for range 20 {
		conn := openRealtime(t, f)
		if first == nil {
			first = conn
		}
	}
	rejectedRealtime(t, f, f.ws.String(), realtimeOrigin, "", 429, `{"error":{"code":"rate_limited","message":"too many realtime connections"}}`)
	rejectedRealtime(t, f, f.ws.String(), "https://forbidden.example", "", 403, forbiddenRealtime)
	other, _ := f.member(t, f.ws, "realtime-cap@example.com", "member")
	otherConn := openRealtime(t, other)
	secondWorkspace := f
	secondWorkspace.ws = f.otherWorkspace(t)
	secondConn := openRealtime(t, secondWorkspace)
	first.Close()
	waitRealtimeCount(t, f, 21)
	openRealtime(t, f)
	otherConn.Close()
	secondConn.Close()
	f.server.Realtime.Close()
	waitRealtimeCount(t, f, 0)
}

func TestUpgradeFailureReleasesReservation(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	for range 21 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/api/realtime?workspace_id="+f.ws.String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", realtimeOrigin)
		resp, err := f.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("plain GET = %d, want 400", resp.StatusCode)
		}
	}
	waitRealtimeCount(t, f, 0)
	openRealtime(t, f)
}

func TestUpgradeConnectionLimitConcurrent(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	type result struct {
		conn   *websocket.Conn
		status int
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, 40)
	for range cap(results) {
		go func() {
			<-start
			conn, resp, err := dialRealtime(t, f, f.ws.String(), realtimeOrigin, "")
			var status int
			if resp != nil {
				status = resp.StatusCode
				resp.Body.Close()
			}
			results <- result{conn, status, err}
		}()
	}
	close(start)
	var opened []*websocket.Conn
	for range cap(results) {
		r := <-results
		if r.err == nil {
			opened = append(opened, r.conn)
		} else if r.status != http.StatusTooManyRequests {
			t.Errorf("upgrade = %d (%v), want 101 or 429", r.status, r.err)
		}
	}
	if len(opened) != 20 {
		t.Fatalf("%d upgrades succeeded, want 20", len(opened))
	}
	waitRealtimeCount(t, f, 20)
	for _, conn := range opened {
		conn.Close()
	}
	waitRealtimeCount(t, f, 0)
}

func waitRealtimeCount(t *testing.T, f projectFixture, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for n := f.server.Realtime.Count(); n != want; n = f.server.Realtime.Count() {
		if time.Now().After(deadline) {
			t.Fatalf("connections = %d, want %d", n, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func realtimeClose(t *testing.T, conn *websocket.Conn, code int) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, frame, err := conn.ReadMessage()
	if !websocket.IsCloseError(err, code) {
		t.Fatalf("received %s (%v), want close code %d", frame, err, code)
	}
}

func TestUpgradeAllowsConfiguredOriginAndRejectsRepeatedOrigin(t *testing.T) {
	t.Parallel()
	const allowed = "https://app.example:8043"
	s := testutil.NewServer(t, testutil.WithConfig(func(c *config.Config) {
		c.AllowedOrigins = []string{allowed}
	}))
	client, csrf := loginClient(t, s)
	f := projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
	if _, resp, err := dialRealtime(t, f, f.ws.String(), allowed, ""); err != nil {
		t.Fatalf("allowed upgrade: %v (%v)", err, resp)
	}
	rejectedRealtime(t, f, f.ws.String(), "https://app.example", "", 403, forbiddenRealtime)
	rejectedRealtime(t, f, f.ws.String(), allowed+", "+realtimeOrigin, "", 403, forbiddenRealtime)
}

func TestUpgradeMatchesCanonicalConfiguredOrigins(t *testing.T) {
	t.Setenv("BATON_ENV", "production")
	t.Setenv("BATON_DATABASE_URL", "postgres://127.0.0.1/baton")
	t.Setenv("BATON_JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("BATON_APP_URL", "HTTP://Example.COM:80")
	t.Setenv("BATON_ALLOWED_ORIGINS", "HTTP://Other.Example:80/")
	loaded, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	s := testutil.NewServer(t, testutil.WithConfig(func(c *config.Config) {
		c.AppURL, c.AllowedOrigins = loaded.AppURL, loaded.AllowedOrigins
	}))
	client, csrf := loginClient(t, s)
	f := projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
	for _, host := range []string{"Example.COM", "Other.Example"} {
		canonical := "http://" + strings.ToLower(host)
		if _, resp, err := dialRealtime(t, f, f.ws.String(), canonical, ""); err != nil {
			t.Fatalf("upgrade from %s: %v (%v)", canonical, err, resp)
		}
		rejectedRealtime(t, f, f.ws.String(), canonical+":80", "", 403, forbiddenRealtime)
		rejectedRealtime(t, f, f.ws.String(), "http://"+host, "", 403, forbiddenRealtime)
	}
}

func TestUpgradeClosesRevokedBearer(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	token := createAccessToken(t, f.server, f.client, f.csrf, `{"name":"Realtime","expires_in_days":null}`)
	conn, resp, err := dialRealtime(t, f, f.ws.String(), "", token.Token)
	if err != nil {
		t.Fatalf("upgrade: %v (%v)", err, resp)
	}
	revokeAccessToken(t, f.server, f.client, f.csrf, token.ID)
	realtimeClose(t, conn, 4401)
	waitRealtimeCount(t, f, 0)
	rejectedRealtime(t, f, f.ws.String(), "", token.Token, 401, `{"error":{"code":"unauthorized","message":"unauthorized"}}`)
}

func TestUpgradeRejectsBearerRevokedDuringHandshake(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	token := createAccessToken(t, f.server, f.client, f.csrf, `{"name":"Realtime","expires_in_days":null}`)
	ctx, finish := concurrencyTestContext(t, f.server.Pool)
	defer finish()
	tx, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(ctx)) })
	if _, err := tx.Exec(ctx, "LOCK TABLE members IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	var blocker int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&blocker); err != nil {
		t.Fatal(err)
	}

	status := make(chan int, 1)
	go func() {
		_, resp, _ := dialRealtime(t, f.projectFixture, f.ws.String(), "", token.Token)
		if resp == nil {
			status <- 0
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()
	waitForIssueBlocker(t, ctx, f, blocker, "name: GetMember")
	revoke, err := http.NewRequestWithContext(ctx, http.MethodDelete, f.server.URL+"/api/tokens/"+token.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := performAuthRequest(t, f.client, revoke, f.csrf); resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("revoke during handshake = %d %s, want 204 with empty body", resp.StatusCode, body)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-status:
		if code != http.StatusUnauthorized {
			t.Fatalf("upgrade after revocation = %d, want 401", code)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitRealtimeCount(t, f.projectFixture, 0)
}

func TestUpgradeClosesLoggedOutUserAcrossWorkspaces(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	second := f
	second.ws = f.otherWorkspace(t)
	firstConn := openRealtime(t, f)
	secondConn := openRealtime(t, second)
	other, _ := f.member(t, f.ws, "realtime-logout@example.com", "member")
	otherConn := openRealtime(t, other)

	resp, body := authRequest(t, f.client, f.server, http.MethodPost, "/api/auth/logout", "", f.csrf)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout = %d %s, want 204", resp.StatusCode, body)
	}
	realtimeClose(t, firstConn, 4401)
	realtimeClose(t, secondConn, 4401)
	waitRealtimeCount(t, f, 1)
	issueFixture{other}.create(t, `{"title":"Other member still connected"}`)
	expectRealtime(t, otherConn, other.ws, "issue:created")
}

func TestUpgradeClosesExpiredCredentials(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	cookie := openRealtime(t, f.projectFixture)
	token := createAccessToken(t, f.server, f.client, f.csrf, `{"name":"Realtime","expires_in_days":30}`)
	bearer, resp, err := dialRealtime(t, f.projectFixture, f.ws.String(), "", token.Token)
	if err != nil {
		t.Fatalf("upgrade: %v (%v)", err, resp)
	}
	f.server.Clock.Advance(31 * 24 * time.Hour)
	// Drive the next send with the injected time already past both credentials.
	f.server.Realtime.Publish(f.ws, nil, []byte("{}"))
	realtimeClose(t, cookie, 4401)
	realtimeClose(t, bearer, 4401)
	waitRealtimeCount(t, f.projectFixture, 0)
}

func TestUpgradeClosesIdleExpiredSession(t *testing.T) {
	t.Parallel()
	var secret []byte
	s := testutil.NewServer(t, testutil.WithConfig(func(c *config.Config) {
		secret = c.JWTSecret
	}))
	client, csrf := loginClient(t, s)
	f := projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
	var userID uuid.UUID
	if err := s.Pool.QueryRow(t.Context(), "SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'", f.ws).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	shortSession, err := auth.SignSession(secret, userID, s.Clock.Now(), 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	app, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the cookie jar independent of the signed session's injected expiry.
	client.Jar.SetCookies(app, []*http.Cookie{{Name: middleware.SessionCookieName, Value: shortSession, Path: "/"}})
	conn := openRealtime(t, f)
	s.Clock.Advance(time.Second)
	realtimeClose(t, conn, 4401)
	waitRealtimeCount(t, f, 0)
}

func TestUpgradeInboundLimitAndShutdown(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	conn := openRealtime(t, f)
	if err := conn.WriteMessage(websocket.TextMessage, []byte("ignored")); err != nil {
		t.Fatal(err)
	}
	f.create(t, `{"name":"Still connected"}`)
	expectRealtime(t, conn, f.ws, "project:created")
	if err := conn.WriteMessage(websocket.BinaryMessage, make([]byte, 4097)); err != nil {
		t.Fatal(err)
	}
	realtimeClose(t, conn, websocket.CloseMessageTooBig)
	waitRealtimeCount(t, f, 0)
	conn = openRealtime(t, f)
	f.server.Realtime.Close()
	realtimeClose(t, conn, websocket.CloseGoingAway)
	waitRealtimeCount(t, f, 0)
}

func TestUpgradeRejectsOversizedFragmentedMessage(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	conn := openRealtime(t, f)
	writer, err := conn.NextWriter(websocket.BinaryMessage)
	if err != nil {
		t.Fatal(err)
	}
	// Two writes overflow the default 4 KiB write buffer, producing continuations.
	for range 2 {
		if _, err := writer.Write(make([]byte, 3072)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	realtimeClose(t, conn, websocket.CloseMessageTooBig)
	waitRealtimeCount(t, f, 0)
}

func TestCommentAndActivityEvents(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue"}`)
	conn := openRealtime(t, f.projectFixture)
	file := uploadAttachment(t, f.projectFixture, "example.txt", []byte("attached"))
	root := f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Root","attachment_ids":[%q]}`, file))
	rootURL := "/api/comments/" + strings.Trim(string(root["id"]), `"`)
	assertComment := func(kind string) {
		t.Helper()
		event := expectRealtime(t, conn, f.ws, kind)[0]
		list := f.write(t, "GET", path+"/comments", "", 200)
		var rows []json.RawMessage
		if err := json.Unmarshal(list["comments"], &rows); err != nil || len(rows) != 1 {
			t.Fatalf("comment list = %s (%v)", list["comments"], err)
		}
		sameRealtimeJSON(t, event.Payload, rows[0])
	}
	assertComment("comment:created")
	realtimeRequest(t, f.projectFixture, "PATCH", rootURL, `{"body":"Root","revision":1}`, 200)
	realtimeRequest(t, f.projectFixture, "PATCH", rootURL, `{"body":"Edited","revision":1}`, 200)
	assertComment("comment:updated")
	reply := f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Reply","reply_to_id":%s}`, root["id"]))
	expectRealtime(t, conn, f.ws, "comment:created")
	realtimeRequest(t, f.projectFixture, "DELETE", rootURL, "", 204)
	expectPayload(t, conn, f.ws, "comment:deleted", fmt.Sprintf(`{"id":%s,"issue_id":%s,"placeholder":true}`, root["id"], issue["id"]))
	realtimeRequest(t, f.projectFixture, "DELETE", "/api/comments/"+strings.Trim(string(reply["id"]), `"`), "", 204)
	for _, id := range []json.RawMessage{reply["id"], root["id"]} {
		expectPayload(t, conn, f.ws, "comment:deleted", fmt.Sprintf(`{"id":%s,"issue_id":%s,"placeholder":false}`, id, issue["id"]))
	}
	f.write(t, "PATCH", path, `{"priority":"urgent"}`, 200)
	expectRealtime(t, conn, f.ws, "issue:updated", "activity:created")
}

func TestPinEventIsPrivate(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Pin"}`)
	_, project := f.projectFixture.create(t, `{"name":"Project"}`)
	member, _ := f.member(t, f.ws, "realtime-pin@example.com", "member")
	first := openRealtime(t, f.projectFixture)
	second := openRealtime(t, f.projectFixture)
	other := openRealtime(t, member)
	pins := pinFixture{f.projectFixture}
	expectPrivate := func() {
		t.Helper()
		for _, conn := range []*websocket.Conn{first, second} {
			expectPayload(t, conn, f.ws, "pin:changed", "{}")
		}
	}
	a := pins.create(t, "issue", issue["id"])
	expectPrivate()
	b := pins.create(t, "project", project["id"])
	expectPrivate()
	for _, ids := range []string{fmt.Sprintf("%s,%s", a["id"], b["id"]), fmt.Sprintf("%s,%s", b["id"], a["id"])} {
		realtimeRequest(t, f.projectFixture, "PUT", "/api/pins/order", `{"ids":[`+ids+`]}`, 200)
	}
	expectPrivate()
	realtimeRequest(t, f.projectFixture, "DELETE", "/api/pins/project/"+strings.Trim(string(project["id"]), `"`), "", 204)
	expectPrivate()
	realtimeRequest(t, f.projectFixture, "DELETE", "/api/issues"+path, "", 204)
	f.projectFixture.create(t, `{"name":"Sentinel"}`)
	for _, conn := range []*websocket.Conn{first, second, other} {
		expectRealtime(t, conn, f.ws, "issue:deleted", "project:created")
	}
}

func TestStatusAndWorkflowEventsCarryNoRows(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	conn := openRealtime(t, f.projectFixture)
	for _, step := range []struct {
		method, path, body string
		status             int
		events             []string
	}{
		{"POST", "/api/statuses", `{"name":"QA","category":"started"}`, 201, []string{"issue_status:changed"}},
		{"PATCH", "/api/statuses/qa", `{"name":"Verify"}`, 200, []string{"issue_status:changed"}},
		{"PATCH", "/api/statuses/qa", `{"color":"#ff0000"}`, 200, []string{"issue_status:changed"}},
		{"PATCH", "/api/statuses/qa", `{"color":"#FF0000"}`, 200, nil},
		{"PUT", "/api/statuses/order", `{"category":"started","keys":["qa","in_progress","in_review","blocked"]}`, 204, []string{"issue_status:changed"}},
		{"DELETE", "/api/statuses/qa", "", 204, []string{"issue_status:changed"}},
	} {
		realtimeRequest(t, f.projectFixture, step.method, step.path, step.body, step.status)
		for _, event := range step.events {
			expectPayload(t, conn, f.ws, event, "{}")
		}
	}
	workflow := remapTarget(t, f, workflowBody)
	expectPayload(t, conn, f.ws, "issue_workflow:changed", "{}")
	path := "/api/workflows/" + workflow
	realtimeRequest(t, f.projectFixture, "PUT", path, workflowBody, 200)
	realtimeRequest(t, f.projectFixture, "PUT", path, strings.Replace(workflowBody, "For releases", "Updated", 1), 200)
	expectPayload(t, conn, f.ws, "issue_workflow:changed", "{}")
	realtimeRequest(t, f.projectFixture, "DELETE", path, "", 204)
	expectPayload(t, conn, f.ws, "issue_workflow:changed", "{}")
	f.create(t, `{"title":"Sentinel"}`)
	expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
}

func TestRebalanceEmitsPositionsChanged(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	f.create(t, `{"title":"Crowded","status_key":"in_progress"}`)
	card, _ := f.create(t, `{"title":"Card"}`)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position = -1e30 WHERE workspace_id = $1 AND status_key = 'in_progress'", f.ws); err != nil {
		t.Fatal(err)
	}
	conn := openRealtime(t, f.projectFixture)
	row := f.move(t, card, "in_progress", "", "")
	issueField(t, row, "rebalanced", "true")
	update := expectRealtime(t, conn, f.ws, "issue:updated", "activity:created")[0]
	resp, body := f.request(t, "GET", card, "")
	if resp.StatusCode != 200 {
		t.Fatal(body)
	}
	sameRealtimeJSON(t, update.Payload, []byte(body))
	expectPayload(t, conn, f.ws, "issue_positions:changed", `{"status_key":"in_progress"}`)
	f.move(t, card, "in_progress", "", "")
	f.create(t, `{"title":"Sentinel"}`)
	expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
}

func TestRealtimeProjectAndResourceWrites(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	conn := openRealtime(t, f.projectFixture)
	project, row := f.projectFixture.create(t, `{"name":"Project"}`)
	path := "/api/projects" + project
	expectPayload(t, conn, f.ws, "project:created", realtimeRequest(t, f.projectFixture, "GET", path, "", 200))
	projectCard(t, f, project[1:], "done")
	expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
	realtimeRequest(t, f.projectFixture, "PATCH", path, `{"name":"Updated"}`, 200)
	expectPayload(t, conn, f.ws, "project:updated", realtimeRequest(t, f.projectFixture, "GET", path, "", 200))
	body := realtimeRequest(t, f.projectFixture, "POST", path+"/resources", `{"kind":"repository","ref":{"url":"https://example.com/team/repo"},"label":"Source"}`, 201)
	var resource struct{ ID uuid.UUID }
	if err := json.Unmarshal([]byte(body), &resource); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"project_id":%s}`, row["id"])
	expectPayload(t, conn, f.ws, "project_resource:changed", payload)
	resourcePath := path + "/resources/" + resource.ID.String()
	realtimeRequest(t, f.projectFixture, "PATCH", resourcePath, `{"label":"Repo"}`, 200)
	expectPayload(t, conn, f.ws, "project_resource:changed", payload)
	realtimeRequest(t, f.projectFixture, "DELETE", resourcePath, "", 204)
	expectPayload(t, conn, f.ws, "project_resource:changed", payload)
	realtimeRequest(t, f.projectFixture, "DELETE", path, "", 204)
	expectPayload(t, conn, f.ws, "project:deleted", fmt.Sprintf(`{"id":%s}`, row["id"]))
	f.create(t, `{"title":"Sentinel"}`)
	expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
}

func TestRealtimeIssueAttachmentWrites(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue"}`)
	conn := openRealtime(t, f.projectFixture)
	orphan := uploadAttachment(t, f.projectFixture, "orphan.txt", []byte("unbound"))
	realtimeRequest(t, f.projectFixture, "DELETE", "/api/attachments/"+orphan, "", 204)
	file := uploadAttachment(t, f.projectFixture, "file.txt", []byte("attached"))
	f.write(t, "PATCH", path, fmt.Sprintf(`{"description_attachment_ids":[%q],"revision":1}`, file), 200)
	expectPayload(t, conn, f.ws, "issue:updated", realtimeRequest(t, f.projectFixture, "GET", "/api/issues"+path, "", 200))
	payload := fmt.Sprintf(`{"issue_id":%s}`, issue["id"])
	expectPayload(t, conn, f.ws, "activity:created", payload)
	expectPayload(t, conn, f.ws, "issue_attachments:changed", payload)
	f.write(t, "PATCH", path, fmt.Sprintf(`{"description_attachment_ids":[%q],"revision":2}`, file), 200)
	realtimeRequest(t, f.projectFixture, "DELETE", "/api/attachments/"+file, "", 204)
	expectPayload(t, conn, f.ws, "issue:updated", realtimeRequest(t, f.projectFixture, "GET", "/api/issues"+path, "", 200))
	expectPayload(t, conn, f.ws, "activity:created", payload)
	expectPayload(t, conn, f.ws, "issue_attachments:changed", payload)
}

func TestRealtimeWorkflowRemapWrites(t *testing.T) {
	t.Parallel()
	for _, editing := range []bool{false, true} {
		for _, count := range []int{1, 20, 21} {
			failSnapshot := count == 1
			t.Run(fmt.Sprintf("edit=%t/count=%d/snapshot_failure=%t", editing, count, failSnapshot), func(t *testing.T) {
				f := newIssueFixture(t)
				var project, workflow string
				if editing {
					project, workflow = f.projectWithWorkflow(t, workflowBody)
				} else {
					path, _ := f.projectFixture.create(t, `{"name":"Project"}`)
					project = path[1:]
					workflow = remapTarget(t, f, replacementWorkflowBody)
				}
				moved := make(map[string]bool)
				for range count {
					moved[projectCard(t, f, project, "in_review")] = true
				}
				f.create(t, `{"title":"Destination card","status_key":"done"}`)
				if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position = -1e30 WHERE workspace_id = $1 AND status_key = 'done'", f.ws); err != nil {
					t.Fatal(err)
				}
				conn := openRealtime(t, f.projectFixture)
				if failSnapshot {
					renameSnapshotColumn(t, f, "uploader_type", "unavailable_uploader_type")
				}
				if editing {
					body := strings.TrimSuffix(replacementWorkflowBody, "}") + `,"remap":{"in_review":"done"}}`
					realtimeRequest(t, f.projectFixture, "PUT", "/api/workflows/"+workflow, body, 200)
					expectPayload(t, conn, f.ws, "issue_workflow:changed", "{}")
				} else {
					path := "/api/projects/" + project
					body := switchBody(workflow, `{"in_review":"done","blocked":"todo"}`)
					realtimeRequest(t, f.projectFixture, "PUT", path+"/workflow", body, 200)
					realtimeRequest(t, f.projectFixture, "PUT", path+"/workflow", body, 200)
					expectPayload(t, conn, f.ws, "project:updated", realtimeRequest(t, f.projectFixture, "GET", path, "", 200))
				}
				for _, status := range []string{"done", "in_review"} {
					expectPayload(t, conn, f.ws, "issue_positions:changed", fmt.Sprintf(`{"status_key":%q}`, status))
				}
				if failSnapshot {
					renameSnapshotColumn(t, f, "unavailable_uploader_type", "uploader_type")
					assertSnapshotWarning(t, f)
					for path := range moved {
						issue := f.write(t, "GET", path, "", 200)
						issueField(t, issue, "status_key", `"done"`)
					}
				}
				if count == 20 {
					kinds := make([]string, count)
					for i := range kinds {
						kinds[i] = "issue:updated"
					}
					for i, event := range expectRealtime(t, conn, f.ws, kinds...) {
						var row struct {
							ID     uuid.UUID
							Status string `json:"status_key"`
						}
						if err := json.Unmarshal(event.Payload, &row); err != nil || row.Status != "done" || !moved["/"+row.ID.String()] {
							t.Fatalf("unexpected moved issue: %s (%v)", event.Payload, err)
						}
						delete(moved, "/"+row.ID.String())
						if i == 0 {
							expect := realtimeRequest(t, f.projectFixture, "GET", "/api/issues/"+row.ID.String(), "", 200)
							sameRealtimeJSON(t, event.Payload, []byte(expect))
						}
					}
				}
				f.create(t, `{"title":"Sentinel"}`)
				expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
			})
		}
	}
}

func TestRealtimeIssueDeleteDetachesChildren(t *testing.T) {
	t.Parallel()
	for _, count := range []int{1, 2, 21} {
		failSnapshot := count == 2
		t.Run(fmt.Sprintf("count=%d/snapshot_failure=%t", count, failSnapshot), func(t *testing.T) {
			f := newIssueFixture(t)
			parent, parentRow := f.create(t, `{"title":"Parent"}`)
			var child string
			for i := range count {
				status := "todo"
				if i%2 == 1 {
					status = "done"
				}
				child, _ = f.create(t, fmt.Sprintf(`{"title":"Child","parent_id":%s,"status_key":%q}`, parentRow["id"], status))
			}
			conn := openRealtime(t, f.projectFixture)
			if failSnapshot {
				renameSnapshotColumn(t, f, "uploader_type", "unavailable_uploader_type")
			}
			realtimeRequest(t, f.projectFixture, "DELETE", "/api/issues"+parent, "", 204)
			if failSnapshot {
				renameSnapshotColumn(t, f, "unavailable_uploader_type", "uploader_type")
				assertSnapshotWarning(t, f)
				realtimeRequest(t, f.projectFixture, "GET", "/api/issues"+parent, "", 404)
				issue := f.write(t, "GET", child, "", 200)
				issueField(t, issue, "parent_id", `null`)
			}
			expectPayload(t, conn, f.ws, "issue:deleted", fmt.Sprintf(`{"id":%s}`, parentRow["id"]))
			if count == 1 {
				expectPayload(t, conn, f.ws, "issue:updated", realtimeRequest(t, f.projectFixture, "GET", "/api/issues"+child, "", 200))
			} else {
				expectPayload(t, conn, f.ws, "issue_positions:changed", `{"status_key":"done"}`)
				expectPayload(t, conn, f.ws, "issue_positions:changed", `{"status_key":"todo"}`)
			}
			f.create(t, `{"title":"Sentinel"}`)
			expectRealtime(t, conn, f.ws, "issue:created", "activity:created")
		})
	}
}

func renameSnapshotColumn(t *testing.T, f issueFixture, from, to string) {
	t.Helper()
	// The snapshot selects uploader_type, which none of the tested writes reads.
	if _, err := f.server.Pool.Exec(t.Context(), "ALTER TABLE attachments RENAME COLUMN "+from+" TO "+to); err != nil {
		t.Fatal(err)
	}
}

func assertSnapshotWarning(t *testing.T, f issueFixture) {
	t.Helper()
	if logs := f.server.Logs.String(); !strings.Contains(logs, `level=WARN msg="read realtime issue snapshots" workspace_id=`+f.ws.String()) {
		t.Errorf("missing snapshot warning in injected logs: %s", logs)
	}
}
