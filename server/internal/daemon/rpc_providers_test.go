package daemon

import (
	"strings"
	"testing"

	"baton/server/pkg/agent/pi"
	"baton/server/pkg/protocol"
)

func TestProviderStatusRPCWithFakePi(t *testing.T) {
	t.Parallel()
	path := fakePi(t, `
case "$1" in
auth)
  case " $* " in *" --credentials "*) exit 7 ;; esac
  echo '{"status":"not_ready","provider":"p","reason":"credentials_not_configured"}'
  exit 1 ;;
*)
  /bin/cat >/dev/null
  echo '{"id":"1","type":"response","command":"get_available_models","success":true,"data":{"models":[{"provider":"p","id":"m"}]}}' ;;
esac
`)
	rpc := rpcHandler{adapter: pi.Adapter{BinaryPath: path, LocalUserConfigDir: t.TempDir()}}
	out := rpcDecode[protocol.ProviderStatusResponse](t, rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCProviderStatus}))
	if len(out.Providers) != 1 || out.CheckedAt.IsZero() {
		t.Fatalf("unexpected providers: %+v", out)
	}
	if p := out.Providers[0]; p.Provider != "p" || p.Status != "not_ready" || p.Reason != "credentials_not_configured" || p.ModelCount != 1 {
		t.Fatalf("unexpected provider: %+v", p)
	}
}

func TestProviderStatusRPCFailureIsLoggedButGenericOnTheWire(t *testing.T) {
	t.Parallel()
	path := fakePi(t, "/bin/cat >/dev/null\necho 'no providers configured in /home/me/.pi' >&2\nexit 2\n")
	var logged []error
	rpc := rpcHandler{adapter: pi.Adapter{BinaryPath: path, LocalUserConfigDir: t.TempDir()}, log: func(err error) { logged = append(logged, err) }}
	out := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCProviderStatus})
	if out.OK || out.Error == nil || out.Error.Code != "provider_status_failed" || strings.Contains(out.Error.Message, "/home/me") {
		t.Fatalf("unexpected response: %+v", out)
	}
	if len(logged) != 1 || !strings.Contains(logged[0].Error(), "providers.status: list Pi models: no providers configured") {
		t.Fatalf("logged = %v", logged)
	}
}
