package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/internal/daemonws"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) upgradeDaemon(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["runtime_id"]) != 1 || len(query["generation"]) != 1 {
		writeValidationError(w, "", "expected runtime_id and generation")
		return
	}
	id, err := uuid.Parse(query.Get("runtime_id"))
	if err != nil || id == uuid.Nil {
		writeValidationError(w, "runtime_id", "runtime ID must be a UUID")
		return
	}
	generation, err := strconv.ParseInt(query.Get("generation"), 10, 64)
	if err != nil || generation < 1 {
		writeValidationError(w, "generation", "generation must be a positive integer")
		return
	}
	ctx := r.Context()
	ws, member, _ := middleware.WorkspaceFrom(ctx)
	token, _ := middleware.AccessTokenFrom(ctx)
	switch err := h.runtimes.VerifyDaemonConnection(ctx, ws.ID, member.UserID, id, generation); {
	case errors.Is(err, service.ErrRuntimeNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	case err != nil:
		h.writeRunError(w, "verify daemon connection", err)
		return
	}
	if !h.realtimeOriginAllowed(r) {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	upgrader := websocket.Upgrader{
		HandshakeTimeout: 5 * time.Second,
		CheckOrigin:      h.realtimeOriginAllowed,
		Error: func(w http.ResponseWriter, _ *http.Request, status int, _ error) {
			writeError(w, status, "invalid_upgrade", "invalid WebSocket upgrade")
		},
	}
	socket, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer socket.Close()
	conn := h.DaemonHub.Reserve(ctx, daemonws.Target{
		WorkspaceID: ws.ID, OwnerUserID: member.UserID, RuntimeID: id, Generation: generation,
	}, token.ID)
	closePolicy := func() {
		_ = socket.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, ""), time.Now().Add(time.Second))
	}
	if conn == nil {
		closePolicy()
		return
	}
	defer conn.Release()
	authExpiry := middleware.AuthExpiryFrom(ctx)
	verifyTimeout := 10 * time.Second
	if !authExpiry.IsZero() {
		verifyTimeout = min(verifyTimeout, authExpiry.Sub(h.deps.Now()))
	}
	verification, cancel := context.WithTimeout(conn.Context(), verifyTimeout)
	defer cancel()
	if _, err := h.tokens.GetUsable(verification, token.TokenHash, h.deps.Now()); err != nil {
		closePolicy()
		return
	}
	heartbeat := func(ctx context.Context) error {
		return h.runtimes.TouchHeartbeat(ctx, ws.ID, member.UserID, id, generation)
	}
	err = heartbeat(verification)
	verifiedAt := time.Now()
	if err != nil || !conn.Promote(verification, authExpiry, h.deps.Now) {
		closePolicy()
		return
	}
	cancel()
	// Wake a newly connected daemon to claim any backlog over HTTP.
	h.DaemonHub.NotifyTaskAvailable(ws.ID, id)
	conn.Serve(socket, verifiedAt, authExpiry, h.deps.Now, heartbeat)
}
