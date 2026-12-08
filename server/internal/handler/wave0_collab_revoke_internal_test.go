package handler

import (
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/realtime"
	"baton/server/internal/storage"
)

func TestWave0_INV16_SignOutClosesLiveCollabSockets(t *testing.T) {
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := New(Deps{
		Config:      config.Config{JWTSecret: []byte("test-jwt-secret-at-least-32-bytes-long")},
		Now:         time.Now,
		Logger:      slog.Default(),
		Storage:  store,
		Realtime:    realtime.NewHub(),
	})
	relay := newRelayHarness(t, h)
	sock := relay.socket()
	userID := uuid.New()
	wsID := uuid.New()
	docID := uuid.New()
	epochID := uuid.New()
	ticket := liveTicket{
		Workspace: wsID,
		Doc:       docID,
		Epoch:     epochID,
		ID:        userID,
		Type:      "member",
		Exp:       time.Now().Add(5 * time.Minute).Unix(),
	}
	if !sock.bind(ticket, true) {
		t.Fatal("failed to bind live room")
	}

	// Simulate "Sign out everywhere" callback wired in Handler.New.
	h.workspaces.OnAccountSignedOut(userID)

	if err := relay.client.SetReadDeadline(time.Now().Add(400 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := relay.client.ReadMessage(); err == nil {
		t.Fatal("INV-16: live collab socket stayed open after OnAccountSignedOut")
	} else if !isClosedErr(err) {
		t.Fatalf("INV-16: expected live collab socket to be closed after OnAccountSignedOut, got timeout/other error: %v", err)
	}
}

func isClosedErr(err error) bool {
	if err == nil {
		return false
	}
	type timeout interface{ Timeout() bool }
	if te, ok := err.(timeout); ok && te.Timeout() {
		return false
	}
	return true
}
