package handler

import (
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/pkg/agent"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func (h *Handler) setupURLs(r *http.Request) (serverURL, appURL string) {
	serverURL = h.deriveInstallBaseURL(r)
	appURL = config.Origin(h.deps.Config.AppURL)
	if h.deps.Config.AppURL.Host == "" {
		appURL = serverURL
	}
	return serverURL, appURL
}

func (h *Handler) createDaemonSetupToken(w http.ResponseWriter, r *http.Request) {
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	token, plain, err := h.setupTokens.Create(r.Context(), ws.ID, member.UserID)
	if err != nil {
		h.internalError(w, "create daemon setup token", err)
		return
	}
	serverURL, appURL := h.setupURLs(r)
	contextURL := serverURL + "/api/daemon/setup/context"
	installURL := serverURL + "/api/cli/install.sh"
	installPSURL := serverURL + "/api/cli/install.ps1"
	prompt := fmt.Sprintf(`Help me set up the Baton daemon on this machine. This setup token expires in 30 minutes and can be exchanged once.

1. Read the workspace context:
- macOS / Linux:
  curl -fsS -H 'Authorization: Bearer %s' '%s'
- Windows (PowerShell):
  Invoke-RestMethod -Headers @{ Authorization = 'Bearer %s' } -Uri '%s'

2. If the Baton CLI isn't installed, download and run the installer:
- macOS / Linux:
  %s
- Windows (PowerShell):
  irm '%s' | iex

3. Then run setup:
- macOS / Linux:
  BATON_SETUP_TOKEN=%s baton setup --setup-token --all-workspaces --server-url '%s' --app-url '%s' --workspace '%s'
- Windows (PowerShell):
  $env:BATON_SETUP_TOKEN='%s'; baton setup --setup-token --all-workspaces --server-url '%s' --app-url '%s' --workspace '%s'

Keep the token out of files and logs. Confirm that the daemon is online after setup.`,
		plain, contextURL,
		plain, contextURL,
		installURL,
		installPSURL,
		plain, serverURL, appURL, ws.Slug,
		plain, serverURL, appURL, ws.Slug,
	)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, struct {
		ID               uuid.UUID `json:"id"`
		Token            string    `json:"token"`
		TokenPrefix      string    `json:"token_prefix"`
		ExpiresAt        time.Time `json:"expires_at"`
		ContextURL       string    `json:"context_url"`
		InstallScriptURL string    `json:"install_script_url"`
		Prompt           string    `json:"prompt"`
	}{token.ID, plain, token.TokenPrefix, token.ExpiresAt, contextURL, installURL, prompt})
}

func (h *Handler) getDaemonSetupContext(w http.ResponseWriter, r *http.Request) {
	principal, _ := middleware.SetupTokenFrom(r.Context())
	ws := principal.Workspace
	runtimes, err := h.runtimes.List(r.Context(), ws.ID)
	if err != nil {
		h.internalError(w, "list runtimes for daemon setup", err)
		return
	}
	online := 0
	for _, runtime := range runtimes {
		if runtime.Online {
			online++
		}
	}
	serverURL, appURL := h.setupURLs(r)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, protocol.SetupContextResponse{
		WorkspaceID: ws.ID, WorkspaceSlug: ws.Slug, WorkspaceName: ws.Name,
		ServerURL: serverURL, AppURL: appURL, InstallScriptURL: serverURL + "/api/cli/install.sh",
		OnlineRuntimeCount: online, SupportedCLIs: agent.EngineKinds(), ExpiresAt: principal.ExpiresAt,
	})
}

func (h *Handler) exchangeDaemonSetupToken(w http.ResponseWriter, r *http.Request) {
	var input protocol.SetupExchangeRequest
	if !h.readCollaborationJSON(w, r, &input, 64<<10) {
		return
	}
	principal, _ := middleware.SetupTokenFrom(r.Context())
	token, plain, err := h.setupTokens.Exchange(r.Context(), principal, input.MachineName)
	if err != nil {
		h.writeServiceError(w, "exchange daemon setup token", err,
			serviceError{service.ErrInvalidSetupToken, http.StatusUnauthorized, "unauthorized", "unauthorized"})
		return
	}
	ws := principal.Workspace
	serverURL, appURL := h.setupURLs(r)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, protocol.SetupExchangeResponse{
		Token: plain, TokenPrefix: token.TokenPrefix, ExpiresAt: pgconv.PtrTimestamptz(token.ExpiresAt),
		WorkspaceID: ws.ID, WorkspaceSlug: ws.Slug, WorkspaceName: ws.Name, ServerURL: serverURL, AppURL: appURL,
	})
}
