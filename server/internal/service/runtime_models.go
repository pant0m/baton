package service

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

type runtimeModelsCache = runtimeRPCCache[protocol.ListModelsResponse]

func newRuntimeModelsCache() runtimeModelsCache {
	return newRuntimeRPCCache(probeRuntimeModels, func(out protocol.ListModelsResponse) protocol.ListModelsResponse {
		out.Models = slices.Clone(out.Models)
		out.Unavailable = slices.Clone(out.Unavailable)
		return out
	})
}

func (s *DaemonRPCService) RuntimeModels(ctx context.Context, wsID, runtimeID uuid.UUID, refresh bool) (protocol.ListModelsResponse, error) {
	return s.models.get(ctx, s, wsID, runtimeID, refresh)
}

func probeRuntimeModels(ctx context.Context, s *DaemonRPCService, target protocol.RuntimeTarget, refresh bool) (protocol.ListModelsResponse, error) {
	var params any
	if refresh {
		params = protocol.ListModelsRequest{Refresh: true}
	}
	out, err := callDaemonTarget[protocol.ListModelsResponse](ctx, s, target, protocol.RPCListModels, params, daemonRPCTimeout)
	if err != nil {
		return out, err
	}
	for _, model := range out.Models {
		if strings.TrimSpace(model.ID) == "" {
			return protocol.ListModelsResponse{}, ErrInvalidDaemonResponse
		}
	}
	for _, model := range out.Unavailable {
		if strings.TrimSpace(model.ID) == "" {
			return protocol.ListModelsResponse{}, ErrInvalidDaemonResponse
		}
	}
	if out.Models == nil {
		out.Models = []protocol.RuntimeModel{}
	}
	return out, nil
}
