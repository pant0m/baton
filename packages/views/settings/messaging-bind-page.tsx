"use client";

import { ApiError, paths, refreshMessagingBindings } from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export function MessagingBindPage() {
  const { search } = useNavigation();
  const code = new URLSearchParams(search).get("code");
  return <MessagingBindForm key={code} code={code} />;
}

function MessagingBindForm({ code }: { code: string | null }) {
  useLanguage();
  const api = useApi();
  const ws = useWorkspace();
  const { me } = useAuth();
  const client = useQueryClient();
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
  return <section className="mx-auto grid max-w-md justify-items-start gap-4 px-5 py-12">
    <h1 className="text-title font-semibold">{t("imBindTitle")}</h1>
    {done ? <>
      <p role="status">{t("imBindingDone")}</p>
      <NavigationLink variant="inline" href={paths.settingsProfile(ws.slug)}>{t("settingsProfile")}</NavigationLink>
    </> : code ? <>
      <p>{t("imBindIdentity", { email: me.user.email, workspace: ws.name })}</p>
      {error !== undefined && <Callout role="alert" tone="warning">
        {error instanceof ApiError && error.status === 404 ? t("imBindInvalid") : errorMessage(error)}
      </Callout>}
      <Button loading={pending} onClick={() => void bind()}>{t("imBindSubmit")}</Button>
    </> : <p>{t("imBindPrivately")}</p>}
  </section>;
}
