"use client";

import {
  ApiError, authProvidersQueryOptions, defaultAuthProviders, useSendCodeMutation, useVerifyCodeMutation,
  type AuthProvider, type SendCodeResult,
} from "@baton/core";
import { Button, buttonClassName, Callout, Field, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { errorMessage } from "../shared/error-message";
import { t, useLanguage, type MessageKey } from "../i18n";
import { DesktopServerSwitcher } from "../shared/desktop-server-switcher";
import { FormPage } from "../shared/form-page";
import { useApi } from "../platform/api-context";
import { useDesktopBridge } from "../platform/desktop-bridge";
import { useNavigation } from "../platform/navigation";

function loginDestination(search: string) {
  const params = new URLSearchParams(search);
  // After a sign-out at the identity provider the destination comes back as `state`.
  const next = params.get("next") ?? params.get("state");
  const localPath = /^\/(?![/\\])/;
  if (!next || !localPath.test(next) || /\p{Cc}/u.test(next)) return "/";
  const pathname = new URL(next, "http://baton.invalid").pathname;
  return localPath.test(pathname) && pathname !== "/login" && pathname !== "/login/" ? next : "/";
}

function oauthStartHref(provider: AuthProvider, destination: string) {
  const base = `/api/auth/oauth/${encodeURIComponent(provider.id)}/start`;
  return destination !== "/" ? `${base}?next=${encodeURIComponent(destination)}` : base;
}

// The server redirects a failed sign-in here with one of these codes; a newer
// server may send one this client does not know.
const signInFailures: Readonly<Record<string, MessageKey>> = {
  cancelled: "loginErrorCancelled",
  state_invalid: "loginErrorStateInvalid",
  email_not_verified: "loginErrorEmailNotVerified",
  signup_not_allowed: "loginErrorSignupNotAllowed",
  provider_error: "loginErrorProviderError",
  provider_unavailable: "loginErrorProviderUnavailable",
  not_configured: "loginErrorNotConfigured",
};

// The key, not the text: the interface language may load after this page opens.
function signInFailureKey(search: string): MessageKey | undefined {
  const code = new URLSearchParams(search).get("error");
  if (!code) return undefined;
  return Object.hasOwn(signInFailures, code) ? signInFailures[code]! : "loginErrorGeneric";
}

function providerLabel(provider: AuthProvider) {
  return provider.id === "github" ? t("loginWithGitHub") : t("loginWithSso", { name: provider.name });
}

export function LoginPage() {
  useLanguage();
  const api = useApi();
  const bridge = useDesktopBridge();
  const { search, replace } = useNavigation();
  const providersQuery = useQuery(authProvidersQueryOptions(api));
  const authProviders = providersQuery.data ?? defaultAuthProviders;
  const sendCode = useSendCodeMutation(api);
  const verifyCode = useVerifyCodeMutation(api);
  const [email, setEmail] = useState(() => new URLSearchParams(search).get("email")?.trim() ?? "");
  const [code, setCode] = useState("");
  const [sent, setSent] = useState<SendCodeResult | null>(null);
  const [error, setError] = useState<{ message: string; field?: "email" | "code" }>();
  const [failure, setFailure] = useState(() => signInFailureKey(search));
  const verifying = verifyCode.isPending || verifyCode.isSuccess;
  const busy = sendCode.isPending || verifying;
  const destination = loginDestination(search);
  // The desktop app cannot complete a provider sign-in yet.
  const providers = bridge ? [] : authProviders.providers;
  const showProviders = !sent && providers.length > 0;
  const desktopSsoOnly = Boolean(bridge) && !authProviders.emailCode && authProviders.providers.length > 0;
  const showEmailForm = !desktopSsoOnly && (Boolean(sent) || authProviders.emailCode || authProviders.providers.length === 0);

  function showError(cause: unknown) {
    let field: "email" | "code" | undefined;
    if (cause instanceof ApiError) {
      if (cause.code === "signup_not_allowed" || (cause.code === "validation" && cause.field === "email")) {
        field = "email";
        setSent(null);
      } else if (cause.code === "invalid_code" || (cause.code === "validation" && cause.field === "code")) {
        field = "code";
      }
    }
    setError({ field, message: errorMessage(cause) });
  }

  async function requestCode() {
    setError(undefined);
    setFailure(undefined);
    try {
      setSent(await sendCode.mutateAsync(email.trim()));
      setCode("");
    } catch (cause) {
      showError(cause);
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    if (!sent) {
      await requestCode();
      return;
    }
    setError(undefined);
    try {
      await verifyCode.mutateAsync({ email: email.trim(), code });
      replace(destination);
    } catch (cause) {
      showError(cause);
    }
  }

  return (
    <FormPage title={sent ? t("verifyTitle") : t("login")}>
      {desktopSsoOnly ? (
        <Callout tone="info">{t("loginDesktopSsoOnly")}</Callout>
      ) : (
        <p className="-mt-2 text-muted">
          {sent ? t("verifyEmail", { email: email.trim() }) : showEmailForm ? t("loginIntro") : t("loginSsoIntro")}
        </p>
      )}
      {failure && !sent && <Callout tone="warning" role="alert">{t(failure)}</Callout>}
      {showProviders && (
        <div className="grid gap-2.5">
          {providers.map((provider) => (
            <a
              key={provider.id}
              href={oauthStartHref(provider, destination)}
              className={`${buttonClassName({ variant: "secondary" })} w-full hover:border-border-strong hover:bg-surface-subtle`}
            >
              {providerLabel(provider)}
            </a>
          ))}
          {showEmailForm && (
            <div className="flex items-center gap-3 py-1 text-caption text-muted">
              <span aria-hidden="true" className="h-px flex-1 bg-divider" />
              <span>{t("loginOrEmail")}</span>
              <span aria-hidden="true" className="h-px flex-1 bg-divider" />
            </div>
          )}
        </div>
      )}
      {showEmailForm && (
        <form className="grid gap-4" onSubmit={submit}>
          {error && !error.field && <Callout tone="warning" role="alert">{error.message}</Callout>}
          {sent ? (
            <>
              {sent.devCode && <Callout>{t("devCode", { code: sent.devCode })}</Callout>}
              <Field label={t("verificationCode")} error={error?.field === "code" ? error.message : undefined}>
                {(props) => <Input {...props} required autoFocus inputMode="numeric" autoComplete="one-time-code"
                  pattern="[0-9]{6}" disabled={busy} value={code}
                  onChange={(event) => { setCode(event.target.value.replace(/\s+/gu, "").slice(0, 6)); setError(undefined); }} />}
              </Field>
              <Button type="submit" loading={verifying} disabled={busy}>{t("verifyCode")}</Button>
              <div className="flex flex-wrap justify-between gap-1 border-t border-divider pt-3">
                <Button variant="ghost" disabled={busy} onClick={() => { setSent(null); setError(undefined); }}>
                  {t("changeEmail")}
                </Button>
                <Button variant="ghost" disabled={busy} loading={sendCode.isPending} onClick={requestCode}>
                  {t("resendCode")}
                </Button>
              </div>
            </>
          ) : (
            <>
              <Field label={t("email")} error={error?.field === "email" ? error.message : undefined}>
                {(props) => <Input {...props} required autoFocus={!showProviders} type="email" autoComplete="email" disabled={busy} value={email}
                  onChange={(event) => { setEmail(event.target.value); setError(undefined); }} />}
              </Field>
              <Button type="submit" loading={sendCode.isPending}>{t("sendCode")}</Button>
            </>
          )}
        </form>
      )}
      {bridge && <DesktopServerSwitcher bridge={bridge} />}
    </FormPage>
  );
}
