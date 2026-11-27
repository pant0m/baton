package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"baton/server/internal/daemonws"
)

func TestDaemonRPCTimeoutHTTPStatus(t *testing.T) {
	w := httptest.NewRecorder()
	new(Handler).writeDaemonRPCError(w, daemonws.ErrRPCTimeout)
	if w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), `"code":"rpc_timeout"`) {
		t.Fatalf("timeout response: %d %s", w.Code, w.Body.String())
	}
}
