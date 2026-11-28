"use client";

import {
  ApiError, tokenKeys, tokensQueryOptions, useRevokeTokenMutation, type AccessToken, type CreateTokenInput,
} from "@baton/core";
import { Button, Callout, Dialog, EmptyState, Field, Input, KeyIcon, inputClassName } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";

const dateFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short" });
const expiryOptions = [
  { value: "30", days: 30, label: "tokenThirty" },
  { value: "90", days: 90, label: "tokenNinety" },
  { value: "365", days: 365, label: "tokenYear" },
  { value: "never", days: null, label: "tokenNever" },
] as const satisfies readonly { value: string; days: CreateTokenInput["expiresInDays"]; label: Parameters<typeof t>[0] }[];

type TokenDialog = { type: "create" } | { type: "revoke"; token: AccessToken };

function TokenDate({ value, empty }: { value: string | null; empty: string }) {
  return value ? <time dateTime={value}>{dateFormat.format(new Date(value))}</time> : empty;
}

export function TokensPage() {
  const api = useApi();
  const query = useQuery(tokensQueryOptions(api));
  const [dialog, setDialog] = useState<TokenDialog>();
  const closeDialog = () => setDialog(undefined);
  const tokens = query.data?.tokens;

  return (
    <section className="grid gap-5">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h1 className="text-title font-semibold tracking-tight">{t("tokens")}</h1>
          <p className="text-[13.5px] text-muted">{t("tokensIntro")}</p>
        </div>
        <Button onClick={() => setDialog({ type: "create" })}>{t("newToken")}</Button>
      </header>
      {query.isPending && <p role="status" className="text-muted">{t("loading")}</p>}
      {query.isError && (
        <div className="grid justify-items-start gap-3">
          <Callout tone="warning" role="alert">{errorMessage(query.error)}</Callout>
          <Button loading={query.isFetching} variant="secondary" onClick={() => { void query.refetch(); }}>{t("retry")}</Button>
        </div>
      )}
      {tokens?.length === 0 && <EmptyState icon={<KeyIcon />} title={t("tokensEmpty")} />}
      {tokens && tokens.length > 0 && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          <table className="w-full text-left text-[13.5px]">
            <thead className="border-b border-divider bg-surface-subtle/60 text-caption text-muted">
              <tr>
                {(["tokenName", "tokenPrefix", "tokenExpiresAt", "tokenLastUsed", "tokenActions"] as const).map((key) =>
                  <th scope="col" key={key} className="px-4 py-2.5 font-medium whitespace-nowrap">{t(key)}</th>,
                )}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {tokens.map((token) => (
                <tr key={token.id} className="transition-colors hover:bg-surface-subtle/40">
                  <th scope="row" className="px-4 py-2.5 text-left font-medium text-ink">{token.name}</th>
                  <td className="px-4 py-2.5"><code className="text-caption text-muted">{token.prefix}</code></td>
                  <td className="px-4 py-2.5 whitespace-nowrap tabular-nums text-muted"><TokenDate value={token.expiresAt} empty={t("tokenNever")} /></td>
                  <td className="px-4 py-2.5 whitespace-nowrap tabular-nums text-muted"><TokenDate value={token.lastUsedAt} empty={t("tokenUnused")} /></td>
                  <td className="px-4 py-2">
                    <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" onClick={() => setDialog({ type: "revoke", token })}>{t("revokeToken")}</Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {dialog?.type === "create" && <CreateTokenDialog onClose={closeDialog} />}
      {dialog?.type === "revoke" && <RevokeTokenDialog token={dialog.token} onClose={closeDialog} />}
    </section>
  );
}

function CreateTokenDialog({ onClose }: { onClose: () => void }) {
  const api = useApi();
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [expiry, setExpiry] = useState("90");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<{ message: string; field?: string }>();
  const [secret, setSecret] = useState<string>();
  const [copyStatus, setCopyStatus] = useState<"copied" | "failed">();

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const option = expiryOptions.find(({ value }) => value === expiry);
    if (!option || pending) return;
    setPending(true);
    setError(undefined);
    try {
      // Keep plaintext out of the shared mutation cache.
      const { token } = await api.createToken({ name: name.trim(), expiresInDays: option.days });
      setSecret(token);
      void queryClient.invalidateQueries({ queryKey: tokenKeys.all });
    } catch (cause) {
      setError({
        message: errorMessage(cause),
        field: cause instanceof ApiError && cause.code === "validation" ? cause.field : undefined,
      });
    } finally {
      setPending(false);
    }
  }

  async function copy() {
    if (!secret) return;
    try {
      await navigator.clipboard.writeText(secret);
      setCopyStatus("copied");
    } catch {
      setCopyStatus("failed");
    }
  }

  return (
    <Dialog title={secret ? t("tokenCreated") : t("newToken")} onClose={onClose} busy={pending}>
      {secret ? (
        <div className="grid gap-4">
          <Callout tone="warning">{t("tokenOnce")}</Callout>
          <code className="rounded-control border border-divider bg-canvas p-3 wrap-anywhere select-all">{secret}</code>
          {copyStatus === "copied" && <p role="status">{t("tokenCopied")}</p>}
          {copyStatus === "failed" && <Callout tone="warning" role="alert">{t("copyFailed")}</Callout>}
          <div className="flex flex-wrap gap-2">
            <Button autoFocus onClick={copy}>{t("copyToken")}</Button>
            <Button variant="ghost" onClick={onClose}>{t("close")}</Button>
          </div>
        </div>
      ) : (
        <form className="grid gap-4" onSubmit={create}>
          {error && error.field !== "name" && error.field !== "expires_in_days" &&
            <Callout tone="warning" role="alert">{error.message}</Callout>}
          <Field label={t("tokenName")} error={error?.field === "name" ? error.message : undefined}>
            {(props) => <Input {...props} autoFocus required disabled={pending} value={name}
              onChange={(event) => { setName(event.target.value); setError(undefined); }} />}
          </Field>
          <Field label={t("tokenExpiry")} error={error?.field === "expires_in_days" ? error.message : undefined}>
            {(props) => (
              <select {...props} className={inputClassName} disabled={pending} value={expiry}
                onChange={(event) => { setExpiry(event.target.value); setError(undefined); }}>
                {expiryOptions.map(({ value, label }) => <option key={value} value={value}>{t(label)}</option>)}
              </select>
            )}
          </Field>
          <div className="flex flex-wrap gap-2">
            <Button type="submit" loading={pending}>{t("createToken")}</Button>
            <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          </div>
        </form>
      )}
    </Dialog>
  );
}

function RevokeTokenDialog({ token, onClose }: { token: AccessToken; onClose: () => void }) {
  const revoke = useRevokeTokenMutation(useApi());

  return (
    <Dialog title={t("confirmRevoke")} onClose={onClose} busy={revoke.isPending}>
      <div className="grid gap-4">
        <p className="font-medium wrap-anywhere">{token.name}</p>
        <p className="text-muted">{t("revokeWarning")}</p>
        {revoke.isError && <Callout tone="warning" role="alert">{errorMessage(revoke.error)}</Callout>}
        <div className="flex flex-wrap gap-2">
          <Button variant="ghost" autoFocus disabled={revoke.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button loading={revoke.isPending}
            onClick={() => revoke.mutate(token.id, { onSuccess: onClose })}>{t("confirmRevoke")}</Button>
        </div>
      </div>
    </Dialog>
  );
}
