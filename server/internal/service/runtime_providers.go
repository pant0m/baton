package service

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

type runtimeProvidersCache = runtimeRPCCache[protocol.ProviderStatusResponse]

func newRuntimeProvidersCache() runtimeProvidersCache {
	return newRuntimeRPCCache(probeRuntimeProviders, func(out protocol.ProviderStatusResponse) protocol.ProviderStatusResponse {
		out.Providers = slices.Clone(out.Providers)
		return out
	})
}

// RuntimeProviders reports the runtime's per-provider credential readiness. It carries no credentials.
func (s *DaemonRPCService) RuntimeProviders(ctx context.Context, wsID, runtimeID uuid.UUID, refresh bool) (protocol.ProviderStatusResponse, error) {
	if err := s.requireRuntimeUse(ctx, wsID, runtimeID); err != nil {
		return protocol.ProviderStatusResponse{}, err
	}
	return s.providers.get(ctx, s, wsID, runtimeID, refresh)
}

func probeRuntimeProviders(ctx context.Context, s *DaemonRPCService, target protocol.RuntimeTarget, _ bool) (protocol.ProviderStatusResponse, error) {
	out, err := callDaemonTarget[protocol.ProviderStatusResponse](ctx, s, target, protocol.RPCProviderStatus, nil, daemonRPCTimeout)
	if err != nil {
		return out, err
	}
	for _, provider := range out.Providers {
		if strings.TrimSpace(provider.Provider) == "" || provider.ModelCount < 0 {
			return protocol.ProviderStatusResponse{}, ErrInvalidDaemonResponse
		}
		switch provider.Status {
		case "ready", "not_ready", "invalid", "unknown":
		default:
			return protocol.ProviderStatusResponse{}, ErrInvalidDaemonResponse
		}
	}
	if out.Providers == nil {
		out.Providers = []protocol.RuntimeProviderStatus{}
	}
	return out, nil
}
