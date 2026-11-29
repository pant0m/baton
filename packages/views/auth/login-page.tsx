"use client";

import {
  ApiError, authProvidersQueryOptions, defaultAuthProviders, useSendCodeMutation, useVerifyCodeMutation,
  type AuthProvider, type SendCodeResult,
} from "@baton/core";
import { Button, buttonClassName, Callout, Field, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { FormPage } from "../shared/form-page";
import { useApi } from "../platform/api-context";
import {
  useDesktopBridge,
  useDesktopState,
  type DesktopBridge,
  type DesktopState,
} from "../platform/desktop-bridge";
import { useNavigation } from "../platform/navigation";

function isValidServerUrl(value: string): boolean {
  if (!/^https?:\/\//iu.test(value)) return false;
  try {
    const parsed = new URL(value);
    return (parsed.protocol === "http:" || parsed.protocol === "https:") && Boolean(parsed.host);
  } catch {
    return false;
  }
}

function loginDestination(search: string) {
  const next = new URLSearchParams(search).get("next");
  const localPath = /^\/(?![/\\])/;
  if (!next || !localPath.test(next) || /\p{Cc}/u.test(next)) return "/";
  const pathname = new URL(next, "http://baton.invalid").pathname;
  return localPath.test(pathname) && pathname !== "/login" && pathname !== "/login/" ? next : "/";
}

function oauthStartHref(provider: AuthProvider, destination: string) {
  const base = `/api/auth/oauth/${encodeURIComponent(provider.id)}/start`;
  return destination !== "/" ? `${base}?next=${encodeURIComponent(destination)}` : base;
}

function providerLabel(provider: AuthProvider) {
  return provider.id === "github" ? t("loginWithGitHub") : t("loginWithSso", { name: provider.name });
}

export function LoginPage() {
  const api = useApi();
  const bridge = useDesktopBridge();
  const { search, replace } = useNavigation();
  const providersQuery = useQuery(authProvidersQueryOptions(api));
  const authProviders = providersQuery.data ?? defaultAuthProviders;
  const sendCode = useSendCodeMutation(api);
  const verifyCode = useVerifyCodeMutation(api);
  const [email, setEmail] = useState("");
  const [code, setCode] = useState("");
  const [sent, setSent] = useState<SendCodeResult | null>(null);
  const [error, setError] = useState<{ message: string; field?: "email" | "code" }>();
  const verifying = verifyCode.isPending || verifyCode.isSuccess;
  const busy = sendCode.isPending || verifying;
  const destination = loginDestination(search);
  const showProviders = !sent && authProviders.providers.length > 0;
  const showEmailForm = Boolean(sent) || authProviders.emailCode || authProviders.providers.length === 0;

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
      <p className="-mt-2 text-muted">
        {sent ? t("verifyEmail", { email: email.trim() }) : showEmailForm ? t("loginIntro") : t("loginSsoIntro")}
      </p>
      {showProviders && (
        <div className="grid gap-2.5">
          {authProviders.providers.map((provider) => (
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
                  pattern="[0-9]{6}" maxLength={6} disabled={busy} value={code}
                  onChange={(event) => { setCode(event.target.value); setError(undefined); }} />}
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
                {(props) => <Input {...props} required type="email" autoComplete="email" disabled={busy} value={email}
                  onChange={(event) => { setEmail(event.target.value); setError(undefined); }} />}
              </Field>
              <Button type="submit" loading={sendCode.isPending}>{t("sendCode")}</Button>
            </>
          )}
        </form>
      )}
      {bridge && <DesktopServerStrip bridge={bridge} />}
    </FormPage>
  );
}

function DesktopServerStrip({ bridge }: { bridge: DesktopBridge }) {
  const subscribedState = useDesktopState(bridge);
  const [latestAction, setLatestAction] = useState<{ base: DesktopState | null; value: DesktopState } | null>(null);
  const desktopState = latestAction && latestAction.base === subscribedState ? latestAction.value : subscribedState;
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");
  const [saving, setSaving] = useState(false);
  const [serverError, setServerError] = useState<string>();

  if (!desktopState) return null;

  async function saveServer(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const nextUrl = draft.trim();
    if (!isValidServerUrl(nextUrl)) {
      setServerError(t("desktopServerUrlInvalid"));
      return;
    }
    setSaving(true);
    setServerError(undefined);
    try {
      const base = subscribedState;
      const updated = await bridge.updateConfig({ serverUrl: nextUrl });
      setLatestAction({ base, value: updated });
      setEditing(false);
    } catch (cause) {
      setServerError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  }

  if (!editing) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider pt-3 text-caption">
        <span className="min-w-0 truncate text-muted">
          {t("desktopServerCurrent", { url: desktopState.serverUrl })}
        </span>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => {
            setDraft(desktopState.serverUrl);
            setServerError(undefined);
            setEditing(true);
          }}
        >
          {t("desktopSwitchServer")}
        </Button>
      </div>
    );
  }

  return (
    <form noValidate className="grid gap-2 border-t border-divider pt-3 text-caption" onSubmit={event => { void saveServer(event); }}>
      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 flex-1">
          <Input
            aria-label={t("desktopServerUrl")}
            aria-invalid={serverError ? true : undefined}
            placeholder="https://baton.example.com"
            disabled={saving}
            value={draft}
            onChange={event => {
              setDraft(event.currentTarget.value);
              setServerError(undefined);
            }}
          />
        </div>
        <Button type="submit" size="sm" loading={saving}>{t("save")}</Button>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={saving}
          onClick={() => {
            setEditing(false);
            setServerError(undefined);
          }}
        >
          {t("cancel")}
        </Button>
      </div>
      {serverError && <p role="alert" className="text-caption text-danger-ink">{serverError}</p>}
    </form>
  );
}
