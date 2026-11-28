package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"baton/server/internal/daemonws"
	"baton/server/pkg/protocol"
)

func newProviderCacheTest(t *testing.T) *modelCacheTest {
	f := newModelCacheTest(t)
	f.service.providers = newRuntimeProvidersCache()
	return f
}

func providerRequest(ctx context.Context, f *modelCacheTest, refresh bool) <-chan modelTestResult {
	done := make(chan modelTestResult, 1)
	go func() {
		out, err := f.service.RuntimeProviders(ctx, f.key.WorkspaceID, f.key.ID, refresh)
		// Reuse the models result helpers: each provider becomes one "provider:status" entry.
		var models protocol.ListModelsResponse
		for _, p := range out.Providers {
			models.Models = append(models.Models, protocol.RuntimeModel{ID: p.Provider + ":" + p.Status})
		}
		done <- modelTestResult{models, err}
	}()
	return done
}

func providerProbe(t *testing.T, f *modelCacheTest) modelTestCall {
	t.Helper()
	synctest.Wait()
	if got := len(f.runtime.calls); got != 1 {
		t.Fatalf("pending probes = %d, want 1", got)
	}
	call := <-f.runtime.calls
	if call.method != protocol.RPCProviderStatus || call.target.Generation != f.runtime.row.Generation {
		t.Fatalf("unexpected probe: %+v", call)
	}
	return call
}

func answerProviders(call modelTestCall, providers ...protocol.RuntimeProviderStatus) {
	result, _ := json.Marshal(protocol.ProviderStatusResponse{CheckedAt: time.Now().UTC(), Providers: providers})
	call.reply <- protocol.RPCResponsePayload{OK: true, Result: result}
}

func TestRuntimeProvidersCache(t *testing.T) {
	t.Run("fresh, refresh, and clone", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newProviderCacheTest(t)
			first := providerRequest(t.Context(), f, false)
			answerProviders(providerProbe(t, f), protocol.RuntimeProviderStatus{Provider: "openai", Status: "ready", ModelCount: 2})
			f.model(first, "openai:ready")

			out, err := f.service.RuntimeProviders(t.Context(), f.key.WorkspaceID, f.key.ID, false)
			if err != nil || len(out.Providers) != 1 {
				t.Fatalf("cached = %+v, %v", out, err)
			}
			out.Providers[0].Status = "caller mutation"
			f.advance(time.Minute - time.Nanosecond)
			f.model(providerRequest(t.Context(), f, false), "openai:ready")
			f.noProbe()

			forced := providerRequest(t.Context(), f, true)
			answerProviders(providerProbe(t, f), protocol.RuntimeProviderStatus{Provider: "openai", Status: "not_ready"})
			f.model(forced, "openai:not_ready")
			f.noProbe()

			// Models and providers are cached independently.
			if len(f.service.models.snapshots) != 0 || len(f.service.providers.snapshots) != 1 {
				t.Fatalf("snapshots: models=%d providers=%d", len(f.service.models.snapshots), len(f.service.providers.snapshots))
			}
		})
	})
	t.Run("invalid daemon responses", func(t *testing.T) {
		for name, provider := range map[string]protocol.RuntimeProviderStatus{
			"empty provider":  {Provider: " ", Status: "ready"},
			"open status":     {Provider: "openai", Status: "great"},
			"negative models": {Provider: "openai", Status: "ready", ModelCount: -1},
		} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newProviderCacheTest(t)
					done := providerRequest(t.Context(), f, false)
					answerProviders(providerProbe(t, f), provider)
					if result := f.result(done); !errors.Is(result.err, ErrInvalidDaemonResponse) {
						t.Fatalf("err = %v", result.err)
					}
					if len(f.service.providers.snapshots) != 0 {
						t.Fatal("invalid response was cached")
					}
				})
			})
		}
	})
	t.Run("null providers and offline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newProviderCacheTest(t)
			go func() {
				call := <-f.runtime.calls
				call.reply <- protocol.RPCResponsePayload{OK: true, Result: json.RawMessage(`{"providers":null}`)}
			}()
			out, err := f.service.RuntimeProviders(t.Context(), f.key.WorkspaceID, f.key.ID, false)
			if err != nil || out.Providers == nil || len(out.Providers) != 0 {
				t.Fatalf("null providers = %+v, %v", out, err)
			}
			f.runtime.connected = false
			if _, err := f.service.RuntimeProviders(t.Context(), f.key.WorkspaceID, f.key.ID, false); !errors.Is(err, daemonws.ErrRuntimeOffline) {
				t.Fatalf("offline err = %v", err)
			}
		})
	})
}
