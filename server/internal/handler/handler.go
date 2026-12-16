package handler

import (
	"context"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/config"
	"baton/server/internal/daemonws"
	"baton/server/internal/mailer"
	"baton/server/internal/middleware"
	"baton/server/internal/realtime"
	"baton/server/internal/service"
	"baton/server/internal/storage"
	"baton/server/pkg/assist"
	db "baton/server/pkg/db/generated"
)

type Deps struct {
	Pool             *pgxpool.Pool
	Realtime         *realtime.Hub
	DaemonHub        *daemonws.Hub
	Queries          *db.Queries
	Config           config.Config
	Now              func() time.Time
	Logger           *slog.Logger
	StatusUsage      service.StatusUsage
	WorkflowUsage    service.WorkflowUsage
	OnProjectDeleted []service.ProjectDeletedHook
	// OnIssueDeleted handles runs after attachment cleanup and before pin cleanup.
	OnIssueDeleted    []service.IssueDeletedHook
	OnAgentArchived   []service.AgentArchivedHook
	OnRunQueued       func(workspaceID, runtimeID uuid.UUID)
	OnRunCancelled    func(workspaceID, runtimeID, runID uuid.UUID)
	CommentHooks      service.CommentHooks
	Storage           storage.Storage
	JSONReadTimeout   time.Duration
	UploadIdleTimeout time.Duration
	UploadMaxDuration time.Duration
	GitHubHTTPClient  *http.Client
	GitHubAPIBase     string
	GitLabAPIBase     string
	OAuthHTTPClient   *http.Client
	WeixinHTTPClient  *http.Client
	IMHTTPClient      *http.Client
	Mailer            mailer.Sender
	Assist            *assist.Client
}

type Handler struct {
	liveSockets        sync.Map // proxy connection ID to liveSocket
	liveWrites         sync.Map // uuid.UUID to a request-scoped, at-most-once mutation
	collabWriteTimeout time.Duration
	realtimeDispatcher *realtimeDispatcher
	DaemonHub          *daemonws.Hub
	runSweeper         *service.RunSweeper
	daemonRPC          *service.DaemonRPCService
	deps               Deps
	account            *service.AccountService
	workspaces         *service.WorkspaceService
	tokens             *service.TokenService
	setupTokens        *service.SetupTokenService
	statuses           *service.StatusService
	workflows          *service.WorkflowService
	projects           *service.ProjectService
	issues             *service.IssueService
	comments           *service.CommentService
	squads             *service.SquadService
	chats              *service.ChatService
	attachments        *service.AttachmentService
	pins               *service.PinService
	runtimes           *service.RuntimeService
	runs               *service.RunService
	agents             *service.AgentService
	skills             *service.SkillService
	mcp                *service.MCPService
	usage              *service.UsageService
	labels             *service.LabelService
	issueProperties    *service.IssuePropertyService
	issueViews         *service.IssueViewService
	webhooks           *service.WebhookService
	weixin             *service.WeixinService
	imChannels         *service.IMChannelService
	search             *service.SearchService
	inbox              *service.InboxService
	plugins            *service.PluginService
	vcsPRs             *service.VCSPRService
	quickActions       *service.QuickActionService
	autopilots         *service.AutopilotService
	runtimeProfiles    *service.RuntimeProfileService
	issueEnvironments  *service.IssueEnvironmentService
	docs               *service.DocService
	issueDeliverables  *service.IssueDeliverableService
	wakeups            *service.WakeupService
	peerAsks           *service.PeerAskService
	dashboard          *service.DashboardService
	security           *service.SecurityService
}

func New(deps Deps) *Handler {
	if deps.JSONReadTimeout <= 0 {
		deps.JSONReadTimeout = 30 * time.Second
	}
	if deps.UploadIdleTimeout <= 0 {
		deps.UploadIdleTimeout = 30 * time.Second
	}
	if deps.UploadMaxDuration <= 0 {
		deps.UploadMaxDuration = 30 * time.Minute
	}
	statuses := service.NewStatusService(deps.Pool, deps.Queries, deps.Now, deps.StatusUsage)
	attachments := service.NewAttachmentService(deps.Pool, deps.Queries, deps.Storage, deps.Now, deps.Logger)
	commentHooks := attachments.CommentHooks(deps.CommentHooks)
	pins := service.NewPinService(deps.Pool, deps.Queries, deps.Now)
	runs := service.NewRunService(deps.Pool, deps.Queries, deps.Now)
	if deps.DaemonHub == nil {
		deps.DaemonHub = daemonws.NewHub()
	}
	runs.OnCloseSession = deps.DaemonHub.NotifyCloseSession
	runs.OnRunQueued = func(wsID, runtimeID uuid.UUID) {
		deps.DaemonHub.NotifyTaskAvailable(wsID, runtimeID)
		if deps.OnRunQueued != nil {
			deps.OnRunQueued(wsID, runtimeID)
		}
	}
	runs.OnRunCancelled = func(wsID, runtimeID, runID uuid.UUID) {
		deps.DaemonHub.NotifyCancelRun(wsID, runtimeID, runID, "cancelled")
		if deps.OnRunCancelled != nil {
			deps.OnRunCancelled(wsID, runtimeID, runID)
		}
	}
	runs.OnRunSteer = func(wsID, runtimeID uuid.UUID, generation int64, runID, inputID uuid.UUID, text string) {
		deps.DaemonHub.NotifySteerRunForGeneration(wsID, runtimeID, generation, runID, inputID, text)
	}
	chats := service.NewChatService(deps.Pool, deps.Queries, deps.Now, runs)
	chats.SetAssist(deps.Assist)
	chats.SetEventLogger(deps.Logger)
	inbox := service.NewInboxService(deps.Pool, deps.Queries, deps.Now)
	docs := service.NewDocService(deps.Pool, deps.Queries, chats, inbox, deps.Now)
	issueDeliverables := service.NewIssueDeliverableService(deps.Pool, deps.Queries, deps.Storage, deps.Now)
	issueHooks := &service.IssueDeleteHooks{
		Deliverables: issueDeliverables.OnIssueDeleted,
		Attachments:  attachments.OnIssueDeleted,
		RunService:   runs,
		Runs:         deps.OnIssueDeleted,
		Pins:         pins.OnIssueDeleted,
	}
	issueViews := service.NewIssueViewService(deps.Pool, deps.Queries, deps.Now)
	projectHooks := append(slices.Clone(deps.OnProjectDeleted), pins.OnProjectDeleted, issueViews.OnProjectDeleted, docs.OnProjectDeleted)
	h := &Handler{
		DaemonHub:         deps.DaemonHub,
		attachments:       attachments,
		runs:              runs,
		runtimes:          service.NewRuntimeService(deps.Pool, deps.Queries, deps.Now),
		agents:            service.NewAgentService(deps.Pool, deps.Queries, deps.Now),
		skills:            service.NewSkillService(deps.Pool, deps.Queries, deps.Now),
		mcp:               service.NewMCPService(deps.Pool, deps.Queries, deps.Now),
		pins:              pins,
		deps:              deps,
		account:           service.NewAccountService(deps.Pool, deps.Queries, deps.Config, deps.Now, deps.Logger),
		workspaces:        service.NewWorkspaceService(deps.Pool, deps.Queries, deps.Now),
		tokens:            service.NewTokenService(deps.Queries, deps.Now),
		setupTokens:       service.NewSetupTokenService(deps.Pool, deps.Queries, deps.Now),
		statuses:          statuses,
		workflows:         service.NewWorkflowService(deps.Pool, deps.Queries, deps.Now, statuses, deps.WorkflowUsage),
		projects:          service.NewProjectService(deps.Pool, deps.Queries, deps.Now, projectHooks),
		issues:            service.NewIssueService(deps.Pool, deps.Queries, deps.Now, statuses, issueHooks),
		comments:          service.NewCommentService(deps.Pool, deps.Queries, deps.Now, commentHooks),
		squads:            service.NewSquadService(deps.Pool, deps.Queries, deps.Now),
		chats:             chats,
		inbox:             inbox,
		docs:              docs,
		issueDeliverables: issueDeliverables,
		usage:             service.NewUsageService(deps.Pool, deps.Queries, deps.Now),
		labels:            service.NewLabelService(deps.Pool, deps.Queries, deps.Now),
		issueProperties:   service.NewIssuePropertyService(deps.Pool, deps.Queries, deps.Now),
		issueViews:        issueViews,
	}
	if deps.Realtime == nil {
		h.deps.Realtime = realtime.NewHub()
	}
	if deps.OAuthHTTPClient != nil {
		h.account.OAuthHTTPClient = deps.OAuthHTTPClient
	}
	if h.deps.Mailer == nil {
		h.deps.Mailer = mailer.NewFromConfig(deps.Config, nil)
	}
	h.account.SetMailer(h.deps.Mailer)
	h.account.Workspaces = h.workspaces
	h.workspaces.SetGitHubOAuthConfigured(deps.Config.GitHubClientID != "")
	h.workspaces.SetJWTSecret(deps.Config.JWTSecret)
	h.agents.SetMasterKey(deps.Config.JWTSecret)
	h.runs.SetMasterKey(deps.Config.JWTSecret)
	h.chats.SetMasterKey(deps.Config.JWTSecret)
	h.dashboard = service.NewDashboardService(deps.Pool, deps.Queries, deps.Now)
	h.security = service.NewSecurityService(deps.Pool, deps.Queries, deps.Now)
	h.security.SetMasterKey(deps.Config.JWTSecret)
	h.webhooks = service.NewWebhookService(deps.Pool, deps.Queries, h.issues, deps.Config, deps.Now, deps.Logger)
	h.weixin = service.NewWeixinService(deps.Pool, deps.Queries, h.chats, deps.Config, deps.Now, deps.Logger)
	h.imChannels = service.NewIMChannelService(deps.Pool, deps.Queries, h.chats, deps.Config, deps.Now, deps.Logger)
	h.search = service.NewSearchService(deps.Pool, deps.Queries)
	h.plugins = service.NewPluginService(deps.Pool, deps.Queries, deps.Now)
	h.vcsPRs = service.NewVCSPRService(deps.Pool, deps.Queries, h.issues, deps.Config.JWTSecret, deps.Now)
	h.quickActions = service.NewQuickActionService(deps.Pool, deps.Queries, h.comments, h.issues, deps.Now)
	h.autopilots = service.NewAutopilotService(deps.Pool, deps.Queries, h.issues, deps.Now, deps.Logger)
	h.autopilots.Runs = runs
	h.issues.Autopilots = h.autopilots
	h.comments.Autopilots = h.autopilots
	h.wakeups = service.NewWakeupService(deps.Pool, deps.Queries, runs, deps.Now, deps.Logger)
	h.peerAsks = service.NewPeerAskService(deps.Pool, deps.Queries, runs, deps.Now)
	if deps.WeixinHTTPClient != nil {
		h.weixin.HTTPClient = deps.WeixinHTTPClient
	}
	if deps.IMHTTPClient != nil {
		h.imChannels.HTTPClient = deps.IMHTTPClient
	}
	h.mcp.SetOAuthConfig(deps.Config.JWTSecret, deps.Config.Env, deps.Config.AllowPrivateWebhookURLs, deps.OAuthHTTPClient)
	h.runs.MCP = h.mcp
	h.mcp.OnAppAccessChanged = h.runs.CloseAgentSessions
	publisher := realtimePublisher{runs: runs, hub: h.deps.Realtime, webhooks: h.webhooks, docs: h.docs, issues: h.issues, projects: h.projects, comments: h.comments, logger: deps.Logger}
	h.realtimeDispatcher = newRealtimeDispatcher(publisher.publishSync, deps.Logger)
	publisher.dispatcher = h.realtimeDispatcher
	h.weixin.SetPublisher(publisher)
	h.weixin.SetEventLogger(deps.Logger)
	h.imChannels.SetPublisher(publisher)
	h.imChannels.SetEventLogger(deps.Logger)
	h.autopilots.SetPublisher(publisher)
	h.quickActions.SetPublisher(publisher)
	h.autopilots.SetEventLogger(deps.Logger)
	h.daemonRPC = service.NewDaemonRPCService(deps.Queries, deps.DaemonHub, h.skills, deps.Now)
	h.issues.DaemonRPC = h.daemonRPC
	h.runtimeProfiles = service.NewRuntimeProfileService(deps.Pool, deps.Queries, deps.Now)
	h.runtimeProfiles.Runs = runs
	h.runtimeProfiles.SetPublisher(publisher)
	h.runtimeProfiles.SetEventLogger(deps.Logger)
	h.issueEnvironments = service.NewIssueEnvironmentService(deps.Pool, deps.Queries, h.daemonRPC, h.runtimes, deps.Now)
	h.issueEnvironments.SetPublisher(publisher)
	h.issueEnvironments.SetEventLogger(deps.Logger)
	accessPublisher := collabAccessPublisher{Publisher: publisher, handler: h}
	h.docs.SetPublisher(accessPublisher)
	h.docs.SetEventLogger(deps.Logger)
	h.issueDeliverables.SetPublisher(publisher)
	h.issueDeliverables.SetEventLogger(deps.Logger)
	h.wakeups.SetPublisher(publisher)
	h.wakeups.SetEventLogger(deps.Logger)
	h.peerAsks.SetPublisher(publisher)
	h.peerAsks.SetEventLogger(deps.Logger)
	h.runSweeper = service.NewRunSweeper(runs, h.runtimes, deps.Logger, 0, 0)
	h.runtimes.OnGenerationReplaced = func(_ context.Context, wsID, runtimeID uuid.UUID, generation int64) {
		h.DaemonHub.DisconnectSuperseded(runtimeID, generation)
		h.runSweeper.OnGenerationReplaced(wsID, runtimeID, generation)
	}
	h.agents.OnAgentArchived = slices.Clone(deps.OnAgentArchived)
	h.agents.Runs = runs
	h.runtimes.Runs = runs
	h.runs.Inbox = h.inbox
	h.runs.OnShipPR = h.vcsPRs.UpsertFromShipRun
	h.runs.SetPublisher(publisher)
	h.runs.SetEventLogger(deps.Logger)
	h.runtimes.SetPublisher(publisher)
	h.agents.SetPublisher(publisher)
	h.skills.GitHubHTTPClient = deps.GitHubHTTPClient
	h.skills.GitHubAPIBase = deps.GitHubAPIBase
	h.skills.SetPublisher(publisher)
	h.plugins.HTTPClient = deps.GitHubHTTPClient
	h.plugins.GitHubAPIBase = deps.GitHubAPIBase
	h.plugins.GitLabAPIBase = deps.GitLabAPIBase
	h.mcp.SetPublisher(publisher)
	h.statuses.SetPublisher(publisher)
	h.workflows.SetPublisher(publisher)
	h.projects.SetPublisher(accessPublisher)
	h.issues.Inbox = h.inbox
	h.imChannels.Issues = h.issues
	h.imChannels.Weixin = h.weixin
	h.issues.SetPublisher(accessPublisher)
	h.workflows.Runs = runs
	h.projects.Runs = runs
	h.workflows.SetEventLogger(deps.Logger)
	h.issues.SetEventLogger(deps.Logger)
	h.attachments.SetEventLogger(deps.Logger)
	h.comments.Runs = runs
	h.comments.Inbox = h.inbox
	h.comments.SetPublisher(publisher)
	h.squads.Runs = runs
	h.squads.SetPublisher(publisher)
	h.chats.SetPublisher(publisher)
	h.attachments.SetPublisher(publisher)
	h.pins.SetPublisher(publisher)
	h.issueViews.SetPublisher(publisher)
	h.labels.SetPublisher(publisher)
	h.issueProperties.SetPublisher(publisher)
	h.workspaces.SetPublisher(accessPublisher)
	h.inbox.SetPublisher(publisher)
	h.inbox.SetEventLogger(deps.Logger)
	h.vcsPRs.SetPublisher(publisher)
	h.vcsPRs.SetEventLogger(deps.Logger)
	h.workspaces.Runs = h.runs
	h.workspaces.OnMemberRemoved = func(wsID, userID uuid.UUID) {
		h.deps.Realtime.DisconnectWorkspaceUser(wsID, userID)
		h.DaemonHub.DisconnectWorkspaceUser(wsID, userID)
		h.closeLiveSocketsForWorkspace(wsID, userID)
		h.docs.NudgePurgeWorker()
	}
	h.workspaces.OnAccountSignedOut = func(userID uuid.UUID) {
		h.deps.Realtime.DisconnectUser(userID)
		h.DaemonHub.DisconnectUser(userID)
		h.closeLiveSocketsForUser(userID, uuid.Nil)
	}
	h.workspaces.OnMemberAccessChanged = func(wsID, userID uuid.UUID) {
		// The socket reconnects with the member's new realtime audience.
		h.deps.Realtime.DisconnectWorkspaceUser(wsID, userID)
	}
	h.workspaces.OnWorkspaceDeleted = func(wsID uuid.UUID) {
		h.deps.Realtime.DisconnectWorkspace(wsID)
		h.DaemonHub.DisconnectWorkspace(wsID)
		h.closeLiveSocketsForWorkspace(wsID, uuid.Nil)
	}
	h.workspaces.OnWorkspaceFilesQueued = h.attachments.Kick
	h.DaemonHub.VerifyMembership = func(ctx context.Context, wsID, userID uuid.UUID) error {
		_, _, err := h.workspaces.GetForMember(ctx, wsID, userID)
		return err
	}
	return h
}

func (h *Handler) CloseWebhooks() {
	if h.realtimeDispatcher != nil {
		h.realtimeDispatcher.Close()
	}
	if h.webhooks != nil {
		h.webhooks.Close()
	}
}

func (h *Handler) CloseWeixin() {
	if h.weixin != nil {
		h.weixin.Close()
	}
	h.CloseIMChannels()
}

func (h *Handler) CloseIMChannels() {
	if h.imChannels != nil {
		h.imChannels.Close()
	}
}

func (h *Handler) CloseAutopilots() {
	if h.autopilots != nil {
		h.autopilots.Close()
	}
}

func (h *Handler) CloseWakeups() {
	if h.wakeups != nil {
		h.wakeups.Close()
	}
}

func (h *Handler) StartWorkers(ctx context.Context) <-chan struct{} {
	attachmentsDone := h.attachments.StartWorker(ctx)
	sweeperDone := h.runSweeper.Start(ctx)
	workspacePurgeDone := h.workspaces.StartPurgeWorker(ctx, h.deps.Logger)
	docsPurgeDone := h.docs.StartPurgeWorker(ctx, h.deps.Logger)
	weixinDone := h.weixin.Start(ctx)
	autopilotsDone := h.autopilots.Start(ctx)
	wakeupsDone := h.wakeups.Start(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-attachmentsDone
		<-sweeperDone
		<-workspacePurgeDone
		<-docsPurgeDone
		<-weixinDone
		<-autopilotsDone
		<-wakeupsDone
		h.CloseWebhooks()
		h.CloseWeixin()
		h.CloseAutopilots()
		h.CloseWakeups()
	}()
	return done
}

func (h *Handler) Routes() http.Handler {
	router := chi.NewRouter()
	router.Use(h.recoverPanic)
	if h.deps.Config.Env == "development" && h.deps.Config.DevVerificationCode != "" {
		router.Use(middleware.RequireLoopbackHost)
	}
	authDeps := middleware.Deps{
		Account:     h.account,
		Tokens:      h.tokens,
		SetupTokens: h.setupTokens,
		Runs:        h.runs,
		Config:      h.deps.Config,
		Now:         h.deps.Now,
		Logger:      h.deps.Logger,
	}
	rejectRun := middleware.RejectRunToken(authDeps)
	// Deliberate 403 for active run tokens: unmatched routes and disallowed
	// methods still authenticate bat_run_* tokens first so revoked/expired
	// tokens get 401, while active run tokens see a uniform default-deny 403
	// outside RequireActor's explicit route allowlist.
	router.NotFound(middleware.RejectRunTokenWithMessage(authDeps, "route does not exist or does not accept run tokens")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "not found")
	})).ServeHTTP)
	router.MethodNotAllowed(middleware.RejectRunTokenWithMessage(authDeps, "method is not allowed on this route or route does not accept run tokens")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	})).ServeHTTP)
	if h.deps.Config.CollabEnabled() {
		router.Get("/api/collab", h.collabSocket)
	}
	router.With(rejectRun).Get("/health", h.health)
	router.With(rejectRun).Get("/api/cli/version", h.cliVersion)
	router.With(rejectRun).Get("/api/cli/install.sh", h.cliInstallScript)
	router.With(rejectRun).Get("/api/cli/install.ps1", h.cliInstallPowerShell)
	router.With(rejectRun).Get("/api/cli/binary", h.cliBinary)
	router.With(rejectRun).Get("/api/invites/{token}", h.getWorkspaceInvite)
	router.With(rejectRun).Get("/api/auth/providers", h.getAuthProviders)
	router.With(rejectRun).Get("/api/auth/oauth/{provider}/start", h.startOAuth)
	router.With(rejectRun).Get("/api/auth/oauth/{provider}/callback", h.callbackOAuth)
	router.With(rejectRun).Post("/api/auth/send-code", h.sendCode)
	router.With(rejectRun).Post("/api/auth/verify-code", h.verifyCode)
	router.With(rejectRun).Post("/api/auth/cli-remote", h.createCLIRemoteLogin)
	router.With(rejectRun).Post("/api/auth/cli-remote/exchange", h.exchangeCLIRemoteLogin)
	router.With(rejectRun, allowUnknownJSONFields).Post("/api/hooks/inbound/{token}", h.handleInboundWebhook)
	router.With(rejectRun).Post("/api/vcs/webhooks/{slug}", h.handleVCSWebhook)
	router.With(rejectRun, allowUnknownJSONFields).Post("/api/webhooks/autopilots/{token}", h.handleAutopilotWebhook)
	router.With(rejectRun).Get("/api/im/inbound/{provider}/{token}", h.handleIMInbound)
	router.With(rejectRun).Post("/api/im/inbound/{provider}/{token}", h.handleIMInbound)
	requireWorkspace := middleware.RequireWorkspace(middleware.WorkspaceDeps{Workspaces: h.workspaces, Logger: h.deps.Logger})
	workspace := func(next http.Handler) http.Handler { return requireWorkspace(guestGate(next)) }
	actor := router.With(middleware.RequireActor(authDeps), middleware.RequireCSRF, workspace)
	// Routes marked allowUnknownJSONFields are the ones the baton CLI writes
	// to; they tolerate fields added by a newer CLI. Browser-only routes stay
	// strict.
	actor.With(requireUserOrChiefOfStaff).Get("/api/workspace", h.getWorkspace)
	actor.Get("/api/search", h.searchWorkspace)
	actor.Get("/api/members", h.listMembers)
	actor.With(rejectRun).Get("/api/members/{user_id}/overview", h.getMemberOverview)
	actor.Get("/api/squads", h.listSquads)
	actor.Get("/api/squads/{id}", h.getSquad)
	actor.Get("/api/squads/{id}/brief-preview", h.getSquadBriefPreview)
	actor.Get("/api/squads/{id}/active-graph", h.getSquadActiveGraph)
	actor.With(requireAdminOrChiefOfStaffAdmin).Post("/api/squads", h.createSquad)
	actor.With(requireAdminOrChiefOfStaffAdmin).Patch("/api/squads/{id}", h.updateSquad)
	actor.With(requireAdminOrChiefOfStaffAdmin).Post("/api/squads/{id}/archive", h.archiveSquad)
	actor.Get("/api/agents", h.listAgents)
	actor.Get("/api/agents/workload", h.listAgentWorkload)
	actor.Get("/api/agents/{id}", h.getAgent)
	actor.With(requireAdminOrChiefOfStaffAdmin).Post("/api/agents", h.createAgent)
	actor.With(requireUserOrChiefOfStaff).Patch("/api/agents/{id}", h.updateAgent)
	actor.With(requireUserOrChiefOfStaff).Get("/api/agents/{id}/prompt-revisions", h.listAgentPromptRevisions)
	actor.With(requireUserOrChiefOfStaff).Get("/api/agents/{id}/prompt-revisions/{revision}", h.getAgentPromptRevision)
	actor.With(requireAdminOrChiefOfStaffAdmin).Post("/api/agents/{id}/prompt-revisions/{revision}/rollback", h.rollbackAgentPrompt)
	actor.With(requireAdminOrChiefOfStaffAdmin).Post("/api/agents/{id}/archive", h.archiveAgent)
	actor.With(requireAdminOrChiefOfStaffAdmin).Post("/api/agents/{id}/restore", h.restoreAgent)
	actor.With(requireUserOrChiefOfStaff).Get("/api/runtimes", h.listRuntimes)
	actor.With(requireAdminOrChiefOfStaffAdmin).Get("/api/runtimes/{id}/models", h.listRuntimeModels)
	actor.With(requireUserOrChiefOfStaff).Get("/api/skills", h.listSkills)
	h.chiefSkillRoutes(actor)
	actor.With(requireUserOrChiefOfStaff).Get("/api/apps", h.listApps)
	actor.With(requireAdminOrChiefOfStaffAdmin, h.requireVisibleAgent).Put("/api/agents/{id}/mcp-servers/{mcp_id}", h.assignMCPServer)
	actor.Get("/api/issues/{issue}/attachments", h.listIssueAttachments)
	// Runs upload as their own agent; deleting an attachment stays with members.
	actor.Post("/api/attachments", h.uploadAttachment)
	actor.Get("/api/statuses", h.listStatuses)
	actor.Get("/api/labels", h.listLabels)
	actor.With(requireAdminOrChiefOfStaffAdmin).Post("/api/labels", h.createLabel)
	actor.With(requireAdminOrChiefOfStaffAdmin).Patch("/api/labels/{id}", h.updateLabel)
	actor.Get("/api/issue-properties", h.listIssueProperties)
	actor.With(requireUserOrChiefOfStaff).Get("/api/issue-views", h.listIssueViews)
	actor.With(requireUserOrChiefOfStaff).Post("/api/issue-views", h.createIssueView)
	actor.With(requireUserOrChiefOfStaff).Get("/api/issue-views/{id}", h.getIssueView)
	actor.With(requireUserOrChiefOfStaff).Patch("/api/issue-views/{id}", h.updateIssueView)
	h.inboxRoutes(actor.With(requireUserOrChiefOfStaff))
	h.quickActionRoutes(actor.With(requireUserOrChiefOfStaff))
	h.autopilotActorRoutes(actor)
	actor.Get("/api/workflows", h.listWorkflows)
	actor.Get("/api/workflows/{id}", h.getWorkflow)
	actor.Get("/api/projects", h.listProjects)
	actor.Get("/api/project-folders", h.listProjectFolders)
	actor.With(requireUserOrChiefOfStaff).Post("/api/project-folders", h.createProjectFolder)
	actor.With(requireUserOrChiefOfStaff).Post("/api/project-folders/reorder", h.reorderProjectFolders)
	actor.With(requireUserOrChiefOfStaff).Patch("/api/project-folders/{id}", h.updateProjectFolder)
	actor.With(requireUserOrChiefOfStaff).Delete("/api/project-folders/{id}", h.deleteProjectFolder)
	actor.With(requireUserOrChiefOfStaff).Post("/api/projects", h.createProject)
	actor.Get("/api/projects/{id}", h.getProject)
	actor.Get("/api/projects/{id}/progress", h.getProjectProgress)
	actor.Get("/api/projects/{id}/activities", h.listProjectActivities)
	actor.With(requireUserOrChiefOfStaff).Patch("/api/projects/{id}", h.updateProject)
	actor.With(requireUserOrChiefOfStaff).Post("/api/projects/{id}/archive", h.archiveProject)
	actor.With(requireUserOrChiefOfStaff).Post("/api/projects/{id}/restore", h.restoreProject)
	actor.With(requireUserOrChiefOfStaff).Get("/api/projects/{id}/workflow-preview", h.previewProjectWorkflow)
	actor.With(requireUserOrChiefOfStaff).Put("/api/projects/{id}/workflow", h.switchProjectWorkflow)
	actor.With(requireUserOrChiefOfStaff).Get("/api/projects/{id}/resources", h.listProjectResources)
	actor.With(requireUserOrChiefOfStaff).Post("/api/projects/{id}/resources", h.addProjectResource)
	actor.With(requireUserOrChiefOfStaff).Patch("/api/projects/{id}/resources/{rid}", h.updateProjectResource)
	actor.With(requireUserOrChiefOfStaff).Delete("/api/projects/{id}/resources/{rid}", h.removeProjectResource)
	actor.Get("/api/issue-types", h.listIssueTypes)
	actor.Get("/api/issues/{issue}/summons", h.listIssueSummons)
	actor.With(requirePluginDataWriter).Put("/api/plugins/{id}/data/{key}", h.putPluginData)
	actor.With(requirePluginDataWriter).Delete("/api/plugins/{id}/data/{key}", h.deletePluginData)
	actor.Get("/api/issues", h.listIssues)
	actor.Get("/api/issues/aggregate", h.aggregateIssues)
	actor.Get("/api/issues/dependencies", h.listIssueDependenciesAmong)
	actor.With(allowUnknownJSONFields).Post("/api/issues", h.createIssue)
	actor.With(requireUserOrChiefOfStaff).Post("/api/issues/batch", h.batchIssues)
	actor.Get("/api/issues/{issue}", h.getIssue)
	actor.With(denyChatRunWrites, allowUnknownJSONFields).Post("/api/issues/{issue}/move", h.moveIssue)
	// Run writes here are text edits, a squad leader's reassignment, or Chief of Staff updates.
	actor.With(denyChatRunWrites, allowUnknownJSONFields).Patch("/api/issues/{issue}", h.updateIssue)
	actor.With(denyChatRunWrites, allowUnknownJSONFields).Patch("/api/issues/{issue}/description", h.editIssueDescription)
	actor.Post("/api/issues/{issue}/collab-ticket", h.issueTicket)
	actor.With(denyChatRunWrites).Delete("/api/issues/{issue}", h.deleteIssue)
	actor.With(denyChatRunWrites).Post("/api/issues/{issue}/reactions", h.toggleIssueReaction)
	actor.With(denyChatRunWrites).Delete("/api/issues/{issue}/reactions/{emoji}", h.deleteIssueReaction)
	actor.With(denyChatRunWrites).Delete("/api/issues/{issue}/reactions", h.deleteIssueReaction)
	actor.With(denyChatRunWrites).Put("/api/issues/{issue}/properties/{property_id}", h.setIssuePropertyValue)
	actor.With(requireUserOrChiefOfStaff).Put("/api/issues/{issue}/subscribers/{user_id}", h.addIssueSubscriber)
	actor.With(requireUserOrChiefOfStaff).Delete("/api/issues/{issue}/subscribers/{user_id}", h.removeIssueSubscriber)
	actor.With(requireUserOrChiefOfStaff).Post("/api/issues/{issue}/duplicate", h.markIssueDuplicate)
	actor.Get("/api/issues/{issue}/children", h.listIssueChildren)
	actor.Get("/api/issues/{issue}/subtask-graph", h.getIssueSubtaskGraph)
	actor.Get("/api/issues/{issue}/dependencies", h.listIssueDependencies)
	actor.With(denyChatRunWrites).Post("/api/issues/{issue}/dependencies", h.addIssueDependency)
	actor.With(denyChatRunWrites).Delete("/api/issues/{issue}/dependencies/{blocker_id}", h.removeIssueDependency)
	actor.Get("/api/issues/{issue}/activities", h.listIssueActivities)
	actor.Get("/api/issues/{issue}/usage", h.getIssueUsage)
	actor.Get("/api/issues/{issue}/pull-requests", h.listIssuePullRequests)
	actor.Get("/api/issues/{issue}/runs", h.listRuns)
	actor.Get("/api/runs", h.listRuns)
	actor.Get("/api/runs/{id}", h.getRun)
	actor.With(requireUserOrChiefOfStaff).Post("/api/runs/{id}/cancel", h.cancelRun)
	actor.With(requireUserOrChiefOfStaff).Post("/api/runs/{id}/retry", h.retryRun)
	actor.Get("/api/issues/{issue}/comments", h.listComments)
	actor.With(denyChatRunWrites, allowUnknownJSONFields).Post("/api/issues/{issue}/comments", h.createComment)
	actor.With(denyChatRunWrites).Patch("/api/issues/{issue}/comments/{id}/resolve", h.resolveComment)
	actor.With(denyChatRunWrites).Patch("/api/issues/{issue}/comments/{id}/pin", h.pinComment)
	h.docRoutes(actor)
	h.issueDeliverableRoutes(actor)
	h.wakeupRoutes(actor)
	actor.Get("/api/chats/{id}/messages", h.listChatMessages)
	requireUser := middleware.RequireUser(authDeps)
	requireActor := middleware.RequireActor(authDeps)
	setup := router.With(middleware.RequireSetupToken(authDeps))
	setup.Get("/api/daemon/setup/context", h.getDaemonSetupContext)
	// A newer daemon may send fields this server does not know.
	setup.With(allowUnknownJSONFields).Post("/api/daemon/setup/exchange", h.exchangeDaemonSetupToken)
	authDeps.SkipSessionRenewal = true
	router.With(middleware.RequireUser(authDeps)).Get("/api/realtime", h.upgradeRealtime)
	router.With(middleware.RequireUser(authDeps), middleware.RequirePAT, workspace).Get("/api/daemon/ws", h.upgradeDaemon)
	router.With(attachmentDownloadHeaders, requireActor).Get("/api/attachments/{id}", h.downloadAttachment)
	router.With(attachmentPreviewHeaders, requireActor).Get("/api/attachments/{id}/preview", h.previewAttachment)
	router.With(attachmentDownloadHeaders, requireActor).Get("/api/deliverables/{id}/download", h.downloadDeliverable)
	router.Group(func(protected chi.Router) {
		protected.Use(requireUser, middleware.RequireCSRF)
		protected.Post("/api/auth/logout", h.logout)
		protected.Get("/api/me", h.getMe)
		protected.Patch("/api/me", h.updateMe)
		protected.Get("/api/me/notification-preferences", h.getNotificationPreferences)
		protected.Patch("/api/me/notification-preferences", h.updateNotificationPreferences)
		protected.With(middleware.RequireSession("creating a token requires a signed-in session")).
			Post("/api/tokens", h.createToken)
		protected.Get("/api/tokens", h.listTokens)
		protected.Delete("/api/tokens/{id}", h.revokeToken)
		protected.With(allowUnknownJSONFields).Post("/api/tokens/renew", h.renewToken)
		sessions := protected.With(middleware.RequireSession("managing sessions requires a signed-in session"))
		sessions.Get("/api/sessions", h.listSessions)
		sessions.Delete("/api/sessions/{id}", h.revokeSession)
		sessions.Post("/api/sessions/revoke-others", h.revokeOtherSessions)
		deletion := protected.With(requireSignedInSession)
		deletion.Get("/api/me/deletion/preflight", h.getAccountDeletionPreflight)
		deletion.Post("/api/me/deletion/code", h.sendAccountDeletionCode)
		deletion.Post("/api/me/deletion", h.deleteAccount)
		remoteLogin := protected.With(requireRemoteLoginSession)
		remoteLogin.Get("/api/auth/cli-remote/{code}", h.getCLIRemoteLogin)
		remoteLogin.Post("/api/auth/cli-remote/{code}/approve", h.approveCLIRemoteLogin)
		remoteLogin.Post("/api/auth/cli-remote/{code}/cancel", h.cancelCLIRemoteLogin)
		protected.Post("/api/workspaces", h.createWorkspace)
		invites := protected.With(rejectRun)
		invites.Post("/api/invites/{token}/accept", h.acceptWorkspaceInvite)
		invites.Post("/api/invites/{token}/decline", h.declineWorkspaceInvite)
		invites.Get("/api/me/invites", h.listPersonalInvites)
		invites.Post("/api/me/invites/{id}/accept", h.acceptPersonalInvite)
		invites.Post("/api/me/invites/{id}/decline", h.declinePersonalInvite)
		protected.Get("/api/mcp/oauth/callback", h.callbackMCPOAuth)
		protected.Group(func(scoped chi.Router) {
			scoped.Use(workspace)
			scoped.Delete("/api/workspace", h.deleteWorkspace)
			scoped.Get("/api/workspace/code-settings", h.getWorkspaceCodeSettings)
			scoped.Get("/api/workspace/repositories", h.listWorkspaceRepositories)
			scoped.Get("/api/members/{user_id}/departure-impact", h.memberDepartureImpact)
			scoped.Delete("/api/members/{user_id}", h.removeWorkspaceMember)
			scoped.Post("/api/members/{user_id}/sign-out", h.signOutWorkspaceMember)
			scoped.With(middleware.RequireSession("creating a daemon setup token requires a signed-in session")).
				Post("/api/daemon/setup-tokens", h.createDaemonSetupToken)
			scoped.Get("/api/dashboard/summary", h.getDashboardSummary)
			scoped.Get("/api/usage/summary", h.getUsageSummary)
			scoped.Get("/api/usage/budget", h.getUsageBudget)
			scoped.Get("/api/usage/model-pricing", h.listModelPricing)
			scoped.Get("/api/runtimes/{id}/metrics", h.getRuntimeMetrics)
			scoped.Put("/api/runtimes/{id}/rate-limits", h.updateRuntimeRateLimits)
			// The runtime's owner or a workspace admin renames or shares the runtime's whole machine.
			scoped.Patch("/api/runtimes/{id}", h.renameRuntimeMachine)
			scoped.Put("/api/runtimes/{id}/sharing", h.updateRuntimeSharing)
			scoped.Get("/api/security/encryption", h.getEncryptionStatus)
			scoped.With(middleware.RequirePAT, allowUnknownJSONFields).Post("/api/daemon/register", h.registerRuntimes)
			scoped.Get("/api/pins", h.listPins)
			scoped.Post("/api/pins", h.createPin)
			scoped.Delete("/api/pins/{item_type}/{item_id}", h.deletePin)
			scoped.Put("/api/pins/order", h.reorderPins)
			scoped.With(rejectRun).Post("/api/agents/{id}/smoke-test", h.smokeTestAgent)
			scoped.With(rejectRun).Post("/api/issues/{issue}/summon", h.summonIssue)
			scoped.With(rejectRun).Post("/api/issues/{issue}/start", h.startDeferredIssue)
			scoped.With(rejectRun).Post("/api/issues/delegate", h.delegateIssueCreation)
			scoped.Delete("/api/issue-views/{id}", h.deleteIssueView)
			scoped.Delete("/api/attachments/{id}", h.deleteAttachment)
			scoped.Delete("/api/projects/{id}", h.deleteProject)
			scoped.Get("/api/projects/{id}/subscription", h.getProjectSubscription)
			scoped.Put("/api/projects/{id}/subscription", h.subscribeProject)
			scoped.Delete("/api/projects/{id}/subscription", h.unsubscribeProject)
			scoped.Get("/api/projects/{id}/members", h.listProjectMembers)
			scoped.Post("/api/projects/{id}/members", h.addProjectMember)
			scoped.Delete("/api/projects/{id}/members/{user_id}", h.removeProjectMember)
			scoped.Post("/api/issues/{issue}/subscribe", h.subscribeIssue)
			scoped.Post("/api/issues/{issue}/read", h.markIssueRead)
			scoped.With(rejectRun).Post("/api/issues/{issue}/snooze", h.snoozeIssue)
			scoped.With(rejectRun).Post("/api/issues/{issue}/unsnooze", h.unsnoozeIssue)
			scoped.With(allowUnknownJSONFields).Post("/api/issues/{issue}/ci-status", h.reportIssueCIStatus)
			scoped.Post("/api/issues/{issue}/pull-requests", h.linkIssuePullRequest)
			scoped.Delete("/api/issues/{issue}/pull-requests/{prId}", h.deleteIssuePullRequest)
			scoped.Get("/api/reviews/mine", h.myIssueReviews)
			scoped.Get("/api/issues/{issue}/reviews", h.issueReviewHistory)
			scoped.Post("/api/issues/{issue}/reviews/{review}/decision", h.decideIssueReview)
			scoped.Post("/api/issues/{issue}/reviews/{review}/reviewer", h.reassignIssueReview)
			scoped.Get("/api/issues/{issue}/reviews/{reviewId}/diff", h.getIssueReviewDiff)
			scoped.Post("/api/issues/{issue}/reviews/{reviewId}/line-comments", h.createIssueReviewLineComment)
			scoped.Delete("/api/issues/{issue}/reviews/{reviewId}/line-comments/{commentId}", h.deleteIssueReviewLineComment)
			scoped.Post("/api/issues/{issue}/comments/preview", h.previewCommentRouting)
			scoped.Patch("/api/comments/{id}", h.editComment)
			scoped.Delete("/api/comments/{id}", h.deleteComment)
			scoped.Post("/api/issues/{issue}/comments/{id}/reactions", h.toggleCommentReaction)
			scoped.Delete("/api/issues/{issue}/comments/{id}/reactions/{emoji}", h.deleteCommentReaction)
			scoped.Delete("/api/issues/{issue}/comments/{id}/reactions", h.deleteCommentReaction)
			writes := scoped.With(requireWorkspaceAdmin)
			writes.Post("/api/agents/chief-of-staff", h.enableChiefOfStaff)
			writes.Put("/api/usage/budget", h.updateUsageBudget)
			writes.Put("/api/usage/model-pricing", h.upsertModelPricing)
			writes.Delete("/api/usage/model-pricing/{id}", h.deleteModelPricing)
			writes.Post("/api/security/rotate-dek", h.rotateDEK)
			writes.Patch("/api/workspace", h.updateWorkspace)
			writes.Patch("/api/workspace/code-settings", h.updateWorkspaceCodeSettings)
			writes.Patch("/api/members/{user_id}", h.updateWorkspaceMember)
			writes.Get("/api/members/{user_id}/projects", h.getGuestProjects)
			writes.Put("/api/members/{user_id}/projects", h.setGuestProjects)
			writes.Get("/api/workspace/invites", h.listWorkspaceInvites)
			writes.Post("/api/workspace/invites", h.createWorkspaceInvite)
			writes.Delete("/api/workspace/invites/{id}", h.revokeWorkspaceInvite)
			writes.Post("/api/issue-types", h.createIssueType)
			writes.Patch("/api/issue-types/{id}", h.updateIssueType)
			writes.Delete("/api/issue-types/{id}", h.deleteIssueType)
			writes.Delete("/api/labels/{id}", h.deleteLabel)
			// Definitions shape every issue, so only signed-in owners and admins change them; run tokens get 403.
			writes.Post("/api/issue-properties", h.createIssueProperty)
			writes.Patch("/api/issue-properties/{id}", h.updateIssueProperty)
			writes.Post("/api/issue-properties/reorder", h.reorderIssueProperties)
			writes.Post("/api/issue-properties/{id}/archive", h.archiveIssueProperty)
			writes.Post("/api/issue-properties/{id}/restore", h.restoreIssueProperty)
			h.skillRoutes(scoped, writes)
			h.pluginRoutes(scoped, writes)
			h.autopilotRoutes(scoped, writes)
			h.daemonRPCRoutes(scoped, writes)
			h.mcpRoutes(scoped, writes)
			h.webhookRoutes(scoped, writes)
			h.messagingRoutes(scoped)
			h.runRoutes(scoped)
			h.chatRoutes(scoped)
			h.runtimeProfileRoutes(actor, scoped, writes)
			h.issueEnvironmentRoutes(actor, scoped)
			h.peerAskAndCheckpointRoutes(actor, scoped)
			writes.Delete("/api/runtimes/{id}", h.deleteRuntime)
			// Owners and admins only; run tokens get 403.
			writes.Post("/api/runs/{id}/purge-transcript", h.purgeRunTranscript)
			writes.Post("/api/workflows", h.createWorkflow)
			writes.Put("/api/workflows/{id}", h.updateWorkflow)
			writes.Post("/api/workflows/{id}/default", h.setDefaultWorkflow)
			writes.Delete("/api/workflows/{id}", h.deleteWorkflow)
			writes.Post("/api/statuses", h.createStatus)
			writes.Patch("/api/statuses/{key}", h.updateStatus)
			writes.Put("/api/statuses/order", h.reorderStatuses)
			writes.Delete("/api/statuses/{key}", h.archiveStatus)
		})
	})
	return router
}

func (h *Handler) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if panicValue := recover(); panicValue != nil {
				h.deps.Logger.Error("HTTP handler panic", "panic", panicValue, "method", r.Method, "path", r.URL.Path, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func requireWorkspaceAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, member, _ := middleware.WorkspaceFrom(r.Context())
		if !service.CanAdministerWorkspace(member.Role) {
			writeError(w, http.StatusForbidden, "forbidden", "this action requires a workspace owner or admin")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func requireUserOrChiefOfStaff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if run, ok := middleware.RunPrincipalFrom(r.Context()); ok {
			if !run.IsChiefOfStaff {
				writeError(w, http.StatusForbidden, "forbidden", "run token cannot call this endpoint; only workspace members or the Chief of Staff agent may perform this action")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func requireAdminOrChiefOfStaffAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if run, ok := middleware.RunPrincipalFrom(r.Context()); ok {
			if !run.IsChiefOfStaff {
				writeError(w, http.StatusForbidden, "forbidden", "run token cannot call this endpoint; only a workspace admin or the Chief of Staff agent triggered by an admin may perform this action")
				return
			}
			if !service.CanAdministerWorkspace(run.TriggerUserRole) {
				writeError(w, http.StatusForbidden, "forbidden", "Chief of Staff run cannot perform this admin action because its originating member is not a workspace admin")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		_, member, _ := middleware.WorkspaceFrom(r.Context())
		if !service.CanAdministerWorkspace(member.Role) {
			writeError(w, http.StatusForbidden, "forbidden", "this action requires a workspace owner or admin")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func actorUserAndRole(ctx context.Context, member db.Member) (uuid.UUID, string) {
	if run, ok := middleware.RunPrincipalFrom(ctx); ok {
		if run.TriggerUserID != uuid.Nil {
			return run.TriggerUserID, run.TriggerUserRole
		}
		return run.AgentID, run.TriggerUserRole
	}
	return member.UserID, member.Role
}

// originatorUserID resolves the member a request acts for. A run acts for the member who
// triggered it directly: the member at the head of a longer chain decides what the run can
// see, not what it may do in a member's name. It fails closed when there is no such member.
func originatorUserID(ctx context.Context, member db.Member) (uuid.UUID, bool) {
	if run, ok := middleware.RunPrincipalFrom(ctx); ok {
		if run.TriggerUserID == uuid.Nil {
			return uuid.Nil, false
		}
		return run.TriggerUserID, true
	}
	if member.UserID == uuid.Nil {
		return uuid.Nil, false
	}
	return member.UserID, true
}

func requireOriginatorUserID(w http.ResponseWriter, r *http.Request, member db.Member, action string) (uuid.UUID, bool) {
	userID, ok := originatorUserID(r.Context(), member)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "this run has no originating workspace member and cannot "+action+"; use a member-initiated run or a personal login")
		return uuid.Nil, false
	}
	return userID, true
}

func denyChatRunWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := service.DenyChatRunPrincipal(r.Context()); err != nil {
			writeError(w, http.StatusForbidden, "forbidden", err.Error())
			return
		}
		next.ServeHTTP(w, r)
	})
}
