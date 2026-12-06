import { paths } from "@baton/core";
import {
  AgentDetailPage,
  AgentsPage,
  AppShell,
  AuthGuard,
  ChatDetailPage,
  ChatsPage,
  ChatsWorkbench,
  CliAuthPage,
  DashboardPage,
  DocHistoryPage,
  DocsPage,
  InboxPage,
  InviteAcceptPage,
  IssueBoard,
  IssuePage,
  IssuesPage,
  LoginPage,
  MemberDetailPage,
  MyIssuesPage,
  MyReviewsPage,
  OnboardingPage,
  ProjectPage,
  ProjectsPage,
  RootRedirect,
  RunComparePage,
  RunDetailPage,
  RuntimesPage,
  SkillDetailPage,
  AppsPage, SkillsPage,
  SquadDetailPage,
  SquadsPage,
  TeamMembersPage,
  TeamUsagePage,
  ViewsDirectoryPage,
  useNavigation,
  WorkspaceGuard,
} from "@baton/views";
import { lazy, Suspense, useEffect, type ReactNode } from "react";
import { DesktopPersonalRealtime, DesktopRealtime } from "./realtime";
import { decodeSegment, workspaceRouteOf } from "./routes";

const MessageDraftPage = lazy(() => import("@baton/views/issues/message-draft-page").then(module => ({ default: module.MessageDraftPage })));
const MessagingBindPage = lazy(() => import("@baton/views/settings/messaging-bind-page").then(module => ({ default: module.MessagingBindPage })));
const PluginPageRoute = lazy(() =>
  import("@baton/views/shared/plugin-page").then(({ PluginPageRoute }) => ({ default: PluginPageRoute })),
);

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
      return <Suspense><MessageDraftPage id={route.id} /></Suspense>;
    case "messagingBind":
      return <Suspense><MessagingBindPage key={search} /></Suspense>;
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
      return <Suspense fallback={null}><PluginPageRoute pluginId={route.pluginId} pageId={route.pageId} /></Suspense>;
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
    return <LoginPage />;
  }

  if (normalized === "/cli-auth") {
    return (
      <AuthGuard>
        <CliAuthPage />
      </AuthGuard>
    );
  }

  if (normalized === "/onboarding") {
    return (
      <AuthGuard>
        <DesktopPersonalRealtime><OnboardingPage /></DesktopPersonalRealtime>
      </AuthGuard>
    );
  }

  const segments = normalized.slice(1).split("/");
  if (segments.length === 2 && segments[1] && (segments[0] === "invite" || (segments[0] === "invites" && segments[1].startsWith("bati_")))) {
    return <InviteAcceptPage token={decodeSegment(segments[1])} />;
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
          <AppShell>{page}</AppShell>
        </DesktopRealtime>
      </WorkspaceGuard>
    </AuthGuard>
  );
}
