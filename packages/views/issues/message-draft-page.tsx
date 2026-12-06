"use client";

import { ApiError, messageDraftQueryOptions, paths } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useLanguage, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { LoadFeedback } from "../shared/load-feedback";
import { GlobalCreateIssue } from "./global-create-issue";

export function MessageDraftPage({ id }: { id: string }) {
  useLanguage();
  const ws = useWorkspace();
  const { me } = useAuth();
  const { replace } = useNavigation();
  const draft = useQuery(messageDraftQueryOptions(useApi(), ws.id, me.user.id, id));
  const back = () => replace(paths.inbox(ws.slug));
  const data = draft.data;
  if (data?.status === "pending" && !draft.isError) {
    return <GlobalCreateIssue key={data.id} messageDraft={{ ...data, onProcessed: async () => { await draft.refetch(); } }} onClose={back} />;
  }
  return <section className="mx-auto grid max-w-md gap-3 px-5 py-12">
    {draft.error instanceof ApiError && draft.error.status === 404
      ? <p role="status">{t("messageDraftMissing")}</p>
      : data && !draft.isError ? <>
        {data.status === "created" && data.issueIdentifier
          ? <h1 className="wrap-anywhere text-title font-semibold">
            <NavigationLink variant="inline" href={paths.issue(ws.slug, data.issueIdentifier)}>
              <span className="font-mono">{data.issueIdentifier}</span> {data.issueTitle}
            </NavigationLink>
          </h1>
          : <h1 className="wrap-anywhere text-title font-semibold">{data.title}</h1>}
        <p role="status">{t(data.status === "created" ? "messageDraftCreated"
          : data.status === "discarded" ? "messageDraftDiscarded"
          : data.status === "expired" ? "messageDraftExpired" : "messageDraftUnknown")}</p>
      </> : <LoadFeedback queries={[draft]} />}
    <NavigationLink variant="inline" href={paths.inbox(ws.slug)}>{t("inboxTitle")}</NavigationLink>
  </section>;
}
