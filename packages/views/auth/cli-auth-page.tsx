"use client";

import {
  ApiError,
  cliAuthCallbackUrl,
  cliRemoteLoginQueryOptions,
  parseCliAuthParams,
  parseCliRemoteCode,
  useApproveCliRemoteLoginMutation,
  useCancelCliRemoteLoginMutation,
} from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { t, useLanguage } from "../i18n";
import { FormPage } from "../shared/form-page";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";

export function CliAuthPage() {
  useLanguage();
  const { search } = useNavigation();
  const remoteCode = parseCliRemoteCode(search);
  if (remoteCode) {
    return <CliRemoteAuthorization key={remoteCode} code={remoteCode} />;
  }
  return <CliAuthorization key={search} search={search} />;
}

function CliRemoteAuthorization({ code }: { code: string }) {
  const api = useApi();
  const query = useQuery(cliRemoteLoginQueryOptions(api, code));
  const approve = useApproveCliRemoteLoginMutation(api);
  const cancel = useCancelCliRemoteLoginMutation(api);
  const notFound = query.error instanceof ApiError && query.error.status === 404;
  const mutationError = approve.isError ? approve.error : cancel.isError ? cancel.error : undefined;

  return (
    <FormPage title={t("cliTitle")}>
      {!query.isError && <LoadFeedback queries={[query]} />}
      {notFound ? (
        <Callout tone="warning" role="alert">{t("cliRemoteNotFound")}</Callout>
      ) : query.isError ? (
        <Callout tone="warning" role="alert">{errorMessage(query.error)}</Callout>
      ) : !query.data ? null : query.data.status === "approved" ? (
        <Callout tone="success" role="status">{t("cliRemoteApproved")}</Callout>
      ) : query.data.status === "consumed" ? (
        <p role="status" className="text-muted">{t("cliRemoteConsumed")}</p>
      ) : query.data.status === "cancelled" ? (
        <p role="status" className="text-muted">{t("cliRemoteCancelled")}</p>
      ) : query.data.status === "expired" ? (
        <Callout tone="warning" role="alert">{t("cliRemoteExpired")}</Callout>
      ) : (
        <>
          <p>{t("cliRemoteRequest", { name: query.data.deviceName })}</p>
          <p
            data-testid="cli-remote-code"
            className="w-fit rounded-control border border-divider bg-surface-subtle px-3.5 py-2 font-mono text-heading font-semibold tracking-wider tabular-nums text-ink"
          >
            {code}
          </p>
          {mutationError !== undefined && (
            <Callout tone="warning" role="alert">{errorMessage(mutationError)}</Callout>
          )}
          <div className="flex flex-wrap gap-2">
            <Button
              loading={approve.isPending}
              disabled={cancel.isPending}
              onClick={() => {
                cancel.reset();
                void approve.mutateAsync(code).catch(() => undefined);
              }}
            >
              {t("authorize")}
            </Button>
            <Button
              variant="ghost"
              loading={cancel.isPending}
              disabled={approve.isPending}
              onClick={() => {
                approve.reset();
                void cancel.mutateAsync(code).catch(() => undefined);
              }}
            >
              {t("cancel")}
            </Button>
          </div>
        </>
      )}
    </FormPage>
  );
}

function CliAuthorization({ search }: { search: string }) {
  const api = useApi();
  const { redirectExternal } = useNavigation();
  const params = parseCliAuthParams(search);
  const [status, setStatus] = useState<"idle" | "pending" | "authorized" | "cancelled">("idle");
  const [error, setError] = useState<string>();
  const pending = status === "pending";

  async function authorize() {
    if (!params || status !== "idle") return;
    setStatus("pending");
    setError(undefined);
    try {
      const { token, expiresAt } = await api.createToken({ name: `CLI (${params.name})`, expiresInDays: 90 });
      redirectExternal(cliAuthCallbackUrl(params.port, params.state, token, expiresAt));
      setStatus("authorized");
    } catch (cause) {
      setError(errorMessage(cause));
      setStatus("idle");
    }
  }

  return (
    <FormPage title={t("cliTitle")}>
      {!params ? <Callout tone="warning" role="alert">{t("cliInvalid")}</Callout>
        : status === "cancelled" ? <p role="status">{t("cancelled")}</p>
        : status === "authorized" ? <p role="status">{t("cliAuthorized")}</p>
        : (
          <>
            <p>{t("cliRequest", { name: params.name })}</p>
            {error && <Callout tone="warning" role="alert">{error}</Callout>}
            <div className="flex flex-wrap gap-2">
              <Button loading={pending} onClick={authorize}>{t("authorize")}</Button>
              <Button variant="ghost" disabled={pending} onClick={() => setStatus("cancelled")}>{t("cancel")}</Button>
            </div>
          </>
        )}
    </FormPage>
  );
}
