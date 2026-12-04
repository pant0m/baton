"use client";

import {
  issueQueryOptions, projectQueryOptions, type ApiClient, type Issue, type Project, type WorkPageRef,
} from "@baton/core";
import { useQueries } from "@tanstack/react-query";
import { useEffect } from "react";
import { useApi } from "./api-context";
import { chatComposerPreferences, useChatComposerPreferences } from "./chat-composer-preferences";
import { useNavigation } from "./navigation";
import { useWorkspace } from "./workspace-guard";

export type WorkPage = WorkPageRef & { name: string; identifier?: string };

const noVisits: readonly WorkPageRef[] = [];

export function workPageFromPath(pathname: string, slug: string): WorkPageRef | undefined {
  const [root, workspace, section, segment, ...rest] = pathname.replace(/\/$/u, "").split("/");
  if (root !== "" || workspace !== slug || !segment || rest.length) return;
  const type = section === "issues" ? "issue" : section === "projects" ? "project" : undefined;
  if (!type) return;
  try {
    return { type, id: decodeURIComponent(segment) };
  } catch {
    return undefined;
  }
}

function selectIssuePage(issue: Issue): WorkPage {
  return { type: "issue", id: issue.id, name: issue.title, identifier: issue.identifier };
}

function selectProjectPage(project: Project): WorkPage {
  return { type: "project", id: project.id, name: project.name };
}

function workPageQuery(api: ApiClient, workspaceId: string, page: WorkPageRef) {
  return page.type === "issue"
    ? { ...issueQueryOptions(api, workspaceId, page.id), select: selectIssuePage }
    : { ...projectQueryOptions(api, workspaceId, page.id), select: selectProjectPage };
}

function useWorkPages(pages: readonly WorkPageRef[]) {
  const api = useApi();
  const { id } = useWorkspace();
  const queries = useQueries({ queries: pages.map(page => workPageQuery(api, id, page)) });
  return queries.flatMap(query => query.isSuccess ? [query.data] : []);
}

export function useCurrentWorkPage() {
  const { pathname } = useNavigation();
  const { slug } = useWorkspace();
  const ref = workPageFromPath(pathname, slug);
  const [page] = useWorkPages(ref ? [ref] : []);
  return { pathname, page };
}

export function useRecordWorkPageVisit(userId: string) {
  const { id: workspaceId } = useWorkspace();
  const { pathname, page } = useCurrentWorkPage();
  const type = page?.type;
  const id = page?.id;
  useEffect(() => {
    if (type && id) chatComposerPreferences.getState().recordVisit(userId, workspaceId, { type, id });
  }, [userId, workspaceId, pathname, type, id]);
}

export function useRecentWorkPages(userId: string, enabled: boolean, current: WorkPageRef | undefined) {
  const { id: workspaceId } = useWorkspace();
  const visits = useChatComposerPreferences(state => state.visits[`${userId}:${workspaceId}`] ?? noVisits);
  return useWorkPages(enabled ? visits.filter(visit => visit.id !== current?.id || visit.type !== current?.type) : noVisits);
}
