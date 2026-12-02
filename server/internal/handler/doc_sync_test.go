package handler

import (
	"baton/server/internal/config"
	"baton/server/internal/service"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCollabControlRefusalAndFallback(t *testing.T) {
	code := 400
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Collab-Secret") != "secret" {
			t.Error("missing control credential")
		}
		w.Header().Set("X-Baton-Collab", "1")
		w.WriteHeader(code)
	}))
	defer upstream.Close()
	h := &Handler{deps: Deps{Config: config.Config{CollabURL: upstream.URL, CollabSecret: "secret"}, Now: time.Now}}
	if err := h.collabControl(t.Context(), "flush", uuid.New(), uuid.New(), service.Actor{}); err == nil {
		t.Fatal("accepted refusal")
	}
	code = 503
	if err := h.collabControl(t.Context(), "flush", uuid.New(), uuid.New(), service.Actor{}); err != nil {
		t.Fatal(err)
	}
}

func TestCollabProxyForwardsOnlyWebSocketHandshake(t *testing.T) {
	seen := make(chan *http.Request, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Clone(r.Context())
		var upgrade websocket.Upgrader
		conn, err := upgrade.Upgrade(w, r, nil)
		if err == nil {
			conn.Close()
		}
	}))
	defer upstream.Close()
	h := &Handler{deps: Deps{Config: config.Config{CollabURL: upstream.URL, CollabSecret: "secret"}}}
	proxy := httptest.NewServer(http.HandlerFunc(h.collabSocket))
	defer proxy.Close()
	header := http.Header{"Cookie": {"session=example"}, "Authorization": {"Bearer example"}, "X-Collab-Secret": {"example"}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(proxy.URL, "http")+"/api/collab?ignored=true", header)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	forwarded := <-seen
	if forwarded.URL.RequestURI() != "/api/collab" || forwarded.Header.Get("Cookie") != "" || forwarded.Header.Get("Authorization") != "" || forwarded.Header.Get("X-Collab-Secret") != "" {
		t.Fatal("proxy forwarded request metadata beyond the handshake")
	}
}
