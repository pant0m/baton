"use client";

import { cliAuthCallbackUrl, parseCliAuthParams } from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t, useLanguage } from "../i18n";
import { FormPage } from "../shared/form-page";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";

export function CliAuthPage() {
  useLanguage();
  const { search } = useNavigation();
  return <CliAuthorization key={search} search={search} />;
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
