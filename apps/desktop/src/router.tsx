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
  InboxPage,
  InviteAcceptPage,
  IssueBoard,
  IssuePage,
  IssuesPage,
  LoginPage,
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
  SkillsPage,
  SquadDetailPage,
  SquadsPage,
  TeamMembersPage,
  TeamUsagePage,
  useNavigation,
  WorkspaceGuard,
} from "@baton/views";
import { useEffect, type ReactNode } from "react";
import { DesktopRealtime } from "./realtime";

function decodeSegment(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

function WorkspaceHomeRedirect({ slug }: { slug: string }) {
  const { replace } = useNavigation();
  useEffect(() => {
    replace(paths.issues(slug));
  }, [replace, slug]);
  return <IssuesPage />;
}

function renderWorkspaceRoute(slug: string, rest: readonly string[], search: string): ReactNode {
  const [section, param, extra] = rest;

  if (section === undefined) {
    return <WorkspaceHomeRedirect slug={slug} />;
  }

  if (section === "issues") {
    if (param === undefined) return <IssuesPage />;
    if (extra === undefined) return <IssuePage issue={decodeSegment(param)} />;
  }

  if (section === "inbox" && param === undefined) {
    return <InboxPage />;
  }

  if (section === "my-issues" && param === undefined) {
    return <MyIssuesPage />;
  }

  if (section === "reviews" && param === undefined) {
    return <MyReviewsPage />;
  }

  if (section === "projects") {
    if (param === undefined) return <ProjectsPage />;
    if (extra === undefined) {
      const projectId = decodeSegment(param);
      return <ProjectPage id={projectId} board={<IssueBoard projectId={projectId} />} />;
    }
  }

  if (section === "chats" && extra === undefined) {
    return (
      <ChatsWorkbench>
        {param === undefined ? <ChatsPage /> : <ChatDetailPage id={decodeSegment(param)} />}
      </ChatsWorkbench>
    );
  }

  if (section === "agents") {
    if (param === undefined) return <AgentsPage />;
    if (extra === undefined) return <AgentDetailPage id={decodeSegment(param)} />;
  }

  if (section === "squads") {
    if (param === undefined) return <SquadsPage />;
    if (extra === undefined) return <SquadDetailPage id={decodeSegment(param)} />;
  }

  if (section === "skills") {
    if (param === undefined) return <SkillsPage />;
    if (extra === undefined) return <SkillDetailPage id={decodeSegment(param)} />;
  }

  if (section === "runtimes" && param === undefined) {
    return <RuntimesPage />;
  }

  if (section === "members" && param === undefined) {
    return <TeamMembersPage />;
  }

  if (section === "usage" && param === undefined) {
    return <TeamUsagePage />;
  }

  if (section === "runs" && param === "compare" && extra === undefined) {
    const query = new URLSearchParams(search);
    return (
      <RunComparePage
        leftRunId={query.get("left") ?? undefined}
        rightRunId={query.get("right") ?? undefined}
      />
    );
  }

  if (section === "runs" && param !== undefined && extra === undefined) {
    return <RunDetailPage slug={slug} id={decodeSegment(param)} />;
  }

  if (section === "settings") {
    return null;
  }

  return <WorkspaceHomeRedirect slug={slug} />;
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
        <OnboardingPage />
      </AuthGuard>
    );
  }

  const segments = normalized.slice(1).split("/");
  if (segments[0] === "invite" && segments[1] && segments.length === 2) {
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
