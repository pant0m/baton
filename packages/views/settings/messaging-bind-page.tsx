"use client";

import { ApiError, messagingBindingPreviewQueryOptions, paths, refreshMessagingBindings } from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { imProviderLabel } from "../shared/im-provider-label";
import { LoadFeedback } from "../shared/load-feedback";

export function MessagingBindPage() {
  const { search } = useNavigation();
  const code = new URLSearchParams(search).get("code");
  return <MessagingBindForm key={code} code={code} />;
}

function MessagingBindForm({ code }: { code: string | null }) {
  useLanguage();
  const api = useApi();
  const ws = useWorkspace();
  const guest = useIsGuest();
  const { me } = useAuth();
  const client = useQueryClient();
  const preview = useQuery({
    ...messagingBindingPreviewQueryOptions(api, ws.id, me.user.id, code ?? ""),
    enabled: Boolean(code) && !guest,
  });
  const [pending, setPending] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState<unknown>();
  async function bind() {
    if (!code || pending) return;
    setPending(true);
    setError(undefined);
    try {
      await api.bindMessagingSender(code, { workspaceId: ws.id });
      setDone(true);
      await refreshMessagingBindings(client, ws.id, me.user.id);
    } catch (cause) {
      setError(cause);
    } finally {
      setPending(false);
    }
  }
  const invalid = (cause: unknown) => cause instanceof ApiError && cause.status === 404;
  const data = preview.data;
  const blocked = guest ? "imBindGuest" as const
    : data?.state === "bound" ? "imBindAlreadyBound" as const
    : data?.state === "forbidden" ? "imBindNoAgentAccess" as const
    : undefined;
  return <section className="mx-auto grid max-w-md justify-items-start gap-4 px-5 py-12">
    <h1 className="text-title font-semibold">{t("imBindTitle")}</h1>
    {done ? <>
      <p role="status">{t("imBindingDone")}</p>
      <NavigationLink variant="inline" href={paths.settingsProfile(ws.slug)}>{t("settingsProfile")}</NavigationLink>
    </> : !code ? <p>{t("imBindPrivately")}</p>
      : preview.isError && invalid(preview.error) ? <Callout role="alert" tone="warning">{t("imBindInvalid")}</Callout>
      : guest || data ? <>
        {data && <dl className="grid w-full grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-control">
          <dt className="text-muted">{t("imBindPlatform")}</dt><dd>{imProviderLabel(data.provider)}</dd>
          {data.agentName && <><dt className="text-muted">{t("imBindAgent")}</dt><dd className="wrap-anywhere">{data.agentName}</dd></>}
          <dt className="text-muted">{t("imBindAccount")}</dt><dd className="font-mono text-caption wrap-anywhere">{data.senderId}</dd>
        </dl>}
        {blocked ? <Callout role="status" tone="info">{t(blocked)}</Callout>
          : <p>{t("imBindIdentity", { email: me.user.email, workspace: ws.name })}</p>}
        {error !== undefined && <Callout role="alert" tone="warning">
          {invalid(error) ? t("imBindInvalid") : errorMessage(error)}
        </Callout>}
        {data?.state !== "bound" &&
          <Button loading={pending} disabled={Boolean(blocked)} onClick={() => void bind()}>{t("imBindSubmit")}</Button>}
      </> : <LoadFeedback queries={[preview]} />}
  </section>;
}
