import { paths } from "@baton/core";
import { AppShell } from "@baton/views/layout/app-shell";
import { RootRedirect } from "@baton/views/layout/root-redirect";
import { useNavigation } from "@baton/views/platform/navigation";
import { WorkspaceGuard } from "@baton/views/platform/workspace-guard";
import { AuthGuard } from "@baton/views/shared/auth-guard";
import { lazy, Suspense, useEffect, type ReactNode } from "react";
import { DesktopPersonalRealtime, DesktopRealtime } from "./realtime";
import { decodeSegment, workspaceRouteOf } from "./routes";

const AgentDetailPage = lazy(() => import("@baton/views/agents/agent-detail-page").then(m => ({ default: m.AgentDetailPage })));
const AgentsPage = lazy(() => import("@baton/views/agents/agents-page").then(m => ({ default: m.AgentsPage })));
const AppsPage = lazy(() => import("@baton/views/mcp/apps-page").then(m => ({ default: m.AppsPage })));
const ChatDetailPage = lazy(() => import("@baton/views/chats/chat-detail-page").then(m => ({ default: m.ChatDetailPage })));
const ChatsPage = lazy(() => import("@baton/views/chats/chats-page").then(m => ({ default: m.ChatsPage })));
const ChatsWorkbench = lazy(() => import("@baton/views/chats/chats-page").then(m => ({ default: m.ChatsWorkbench })));
const CliAuthPage = lazy(() => import("@baton/views/auth/cli-auth-page").then(m => ({ default: m.CliAuthPage })));
const DashboardPage = lazy(() => import("@baton/views/dashboard/dashboard-page").then(m => ({ default: m.DashboardPage })));
const DocHistoryPage = lazy(() => import("@baton/views/docs/doc-history-route").then(m => ({ default: m.DocHistoryPage })));
const DocsPage = lazy(() => import("@baton/views/docs/docs-route").then(m => ({ default: m.DocsPage })));
const InboxPage = lazy(() => import("@baton/views/inbox/inbox-page").then(m => ({ default: m.InboxPage })));
const InviteAcceptPage = lazy(() => import("@baton/views/auth/invite-accept-page").then(m => ({ default: m.InviteAcceptPage })));
const IssueBoard = lazy(() => import("@baton/views/issues/issues-page").then(m => ({ default: m.IssueBoard })));
const IssuePage = lazy(() => import("@baton/views/issues/issue-page").then(m => ({ default: m.IssuePage })));
const IssuesPage = lazy(() => import("@baton/views/issues/issues-page").then(m => ({ default: m.IssuesPage })));
const LoginPage = lazy(() => import("@baton/views/auth/login-page").then(m => ({ default: m.LoginPage })));
const MemberDetailPage = lazy(() => import("@baton/views/team/member-detail-page").then(m => ({ default: m.MemberDetailPage })));
const MessageDraftPage = lazy(() => import("@baton/views/issues/message-draft-page").then(m => ({ default: m.MessageDraftPage })));
const MessagingBindPage = lazy(() => import("@baton/views/settings/messaging-bind-page").then(m => ({ default: m.MessagingBindPage })));
const MyIssuesPage = lazy(() => import("@baton/views/issues/my-issues-page").then(m => ({ default: m.MyIssuesPage })));
const MyReviewsPage = lazy(() => import("@baton/views/issues/my-reviews-page").then(m => ({ default: m.MyReviewsPage })));
const OnboardingPage = lazy(() => import("@baton/views/onboarding/onboarding-page").then(m => ({ default: m.OnboardingPage })));
const PluginPageRoute = lazy(() => import("@baton/views/shared/plugin-page").then(m => ({ default: m.PluginPageRoute })));
const ProjectPage = lazy(() => import("@baton/views/projects/project-page").then(m => ({ default: m.ProjectPage })));
const ProjectsPage = lazy(() => import("@baton/views/projects/projects-page").then(m => ({ default: m.ProjectsPage })));
const RunComparePage = lazy(() => import("@baton/views/runs/run-compare-page").then(m => ({ default: m.RunComparePage })));
const RunDetailPage = lazy(() => import("@baton/views/runs/run-detail-page").then(m => ({ default: m.RunDetailPage })));
const RuntimesPage = lazy(() => import("@baton/views/runtimes/runtimes-page").then(m => ({ default: m.RuntimesPage })));
const SkillDetailPage = lazy(() => import("@baton/views/skills/skill-detail-page").then(m => ({ default: m.SkillDetailPage })));
const SkillsPage = lazy(() => import("@baton/views/skills/skills-page").then(m => ({ default: m.SkillsPage })));
const SquadDetailPage = lazy(() => import("@baton/views/squads/squad-detail-page").then(m => ({ default: m.SquadDetailPage })));
const SquadsPage = lazy(() => import("@baton/views/squads/squads-page").then(m => ({ default: m.SquadsPage })));
const TeamMembersPage = lazy(() => import("@baton/views/team/team-members-page").then(m => ({ default: m.TeamMembersPage })));
const TeamUsagePage = lazy(() => import("@baton/views/team/team-usage-page").then(m => ({ default: m.TeamUsagePage })));
const ViewsDirectoryPage = lazy(() => import("@baton/views/issues/views-directory-page").then(m => ({ default: m.ViewsDirectoryPage })));

function WorkspaceHomeRedirect({ slug }: { slug: string }) {
  const { replace } = useNavigation();
  useEffect(() => {
    replace(paths.issues(slug));
  }, [replace, slug]);
  return <IssuesPage />;
}

function renderWorkspaceRoute(slug: string, rest: readonly string[], search: string): ReactNode {
  const route = workspaceRouteOf(rest);
  switch (route.page) {
    case "home":
    case "unknown":
      return <WorkspaceHomeRedirect slug={slug} />;
    case "issues":
      return <IssuesPage />;
    case "views":
      return <ViewsDirectoryPage />;
    case "issue":
      return <IssuePage issue={route.issue} />;
    case "messageDraft":
      return <MessageDraftPage id={route.id} />;
    case "messagingBind":
      return <MessagingBindPage key={search} />;
    case "inbox":
      return <InboxPage />;
    case "myIssues":
      return <MyIssuesPage />;
    case "reviews":
      return <MyReviewsPage />;
    case "projects":
      return <ProjectsPage />;
    case "project":
      return <ProjectPage id={route.id} board={<IssueBoard projectId={route.id} />} />;
    case "docs":
      return <DocsPage selectedDocId={route.docId} />;
    case "docHistory":
      return <DocHistoryPage docId={route.docId} />;
    case "chats":
      return (
        <ChatsWorkbench>
          {route.id === undefined ? <ChatsPage /> : <ChatDetailPage id={route.id} />}
        </ChatsWorkbench>
      );
    case "agents":
      return <AgentsPage />;
    case "agent":
      return <AgentDetailPage id={route.id} />;
    case "squads":
      return <SquadsPage />;
    case "squad":
      return <SquadDetailPage id={route.id} />;
    case "apps":
      return <AppsPage />;
    case "skills":
      return <SkillsPage />;
    case "skill":
      return <SkillDetailPage id={route.id} />;
    case "runtimes":
      return <RuntimesPage />;
    case "member":
      return <MemberDetailPage userId={route.id} />;
    case "members":
      return <TeamMembersPage />;
    case "usage":
      return <TeamUsagePage />;
    case "pluginPage":
      return <PluginPageRoute pluginId={route.pluginId} pageId={route.pageId} />;
    case "dashboard":
      return <DashboardPage />;
    case "runCompare": {
      const query = new URLSearchParams(search);
      return (
        <RunComparePage
          leftRunId={query.get("left") ?? undefined}
          rightRunId={query.get("right") ?? undefined}
        />
      );
    }
    case "run":
      return <RunDetailPage slug={slug} id={route.id} />;
    case "settings":
      return null;
  }
}

export function DesktopRouter() {
  const { pathname, search } = useNavigation();
  const normalized = pathname.length > 1 ? pathname.replace(/\/+$/u, "") : pathname;

  if (normalized === "/") {
    return (
      <AuthGuard>
        <RootRedirect />
      </AuthGuard>
    );
  }

  if (normalized === "/login") {
    return <Suspense fallback={null}><LoginPage /></Suspense>;
  }

  if (normalized === "/cli-auth") {
    return (
      <AuthGuard>
        <Suspense fallback={null}><CliAuthPage /></Suspense>
      </AuthGuard>
    );
  }

  if (normalized === "/onboarding") {
    return (
      <AuthGuard>
        <DesktopPersonalRealtime><Suspense fallback={null}><OnboardingPage /></Suspense></DesktopPersonalRealtime>
      </AuthGuard>
    );
  }

  const segments = normalized.slice(1).split("/");
  if (segments.length === 2 && segments[1] && (segments[0] === "invite" || (segments[0] === "invites" && segments[1].startsWith("bati_")))) {
    return <Suspense fallback={null}><InviteAcceptPage token={decodeSegment(segments[1])} /></Suspense>;
  }
  const rawSlug = segments[0];
  if (!rawSlug) {
    return (
      <AuthGuard>
        <RootRedirect />
      </AuthGuard>
    );
  }

  const slug = decodeSegment(rawSlug);
  const page = renderWorkspaceRoute(slug, segments.slice(1), search);

  return (
    <AuthGuard>
      <WorkspaceGuard slug={slug}>
        <DesktopRealtime>
          <AppShell><Suspense fallback={null}>{page}</Suspense></AppShell>
        </DesktopRealtime>
      </WorkspaceGuard>
    </AuthGuard>
  );
}
