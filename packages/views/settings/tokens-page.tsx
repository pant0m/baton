"use client";

import {
  invalidateAccessTokens, tokensQueryOptions, useRevokeTokenMutation, type AccessToken, type CreateTokenInput,
} from "@baton/core";
import {
  Button, Callout, ConfirmDialog, DataTable, Dialog, EmptyState, Field, Input, inputClassName, KeyIcon, TableBody,
  TableCell, TableHead, TableHeaderCell, TableRow, useCopy,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { errorMessage, validationField } from "../shared/error-message";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";

const expiryOptions = [
  { value: "30", days: 30, label: "tokenThirty" },
  { value: "90", days: 90, label: "tokenNinety" },
  { value: "365", days: 365, label: "tokenYear" },
  { value: "never", days: null, label: "tokenNever" },
] as const satisfies readonly { value: string; days: CreateTokenInput["expiresInDays"]; label: MessageKey }[];

type TokenDialog = { type: "create" } | { type: "revoke"; token: AccessToken };

function TokenDate({ value, empty }: { value: string | null; empty: string }) {
  return value ? <time dateTime={value}>{formatDateTimeShort(value)}</time> : empty;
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
      <LoadFeedback queries={[query]} />
      {tokens?.length === 0 && <EmptyState icon={<KeyIcon />} title={t("tokensEmpty")} />}
      {tokens && tokens.length > 0 && (
        <DataTable>
          <TableHead>
            {(["tokenName", "tokenPrefix", "tokenExpiresAt", "tokenLastUsed", "tokenActions"] as const).map((key) =>
              <TableHeaderCell key={key}>{t(key)}</TableHeaderCell>,
            )}
          </TableHead>
          <TableBody>
            {tokens.map((token) => (
              <TableRow key={token.id}>
                <TableHeaderCell scope="row">{token.name}</TableHeaderCell>
                <TableCell><code className="text-caption text-muted">{token.prefix}</code></TableCell>
                <TableCell className="whitespace-nowrap tabular-nums text-muted"><TokenDate value={token.expiresAt} empty={t("tokenNever")} /></TableCell>
                <TableCell className="whitespace-nowrap tabular-nums text-muted"><TokenDate value={token.lastUsedAt} empty={t("tokenUnused")} /></TableCell>
                <TableCell>
                  <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" onClick={() => setDialog({ type: "revoke", token })}>{t("revokeToken")}</Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </DataTable>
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
  const { status: copyStatus, copy } = useCopy(null);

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
      void invalidateAccessTokens(queryClient);
    } catch (cause) {
      setError({
        message: errorMessage(cause),
        field: validationField(cause),
      });
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog title={secret ? t("tokenCreated") : t("newToken")} onClose={onClose} busy={pending}>
      {secret ? (
        <div className="grid gap-4">
          <Callout tone="warning">{t("tokenOnce")}</Callout>
          <code className="rounded-control border border-divider bg-canvas p-3 wrap-anywhere select-all">{secret}</code>
          {copyStatus === "failed" && <Callout tone="warning" role="alert">{t("copyFailed")}</Callout>}
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={onClose}>{t("close")}</Button>
            <Button autoFocus onClick={() => void copy(secret)}>
              <span role={copyStatus === "copied" ? "status" : undefined}>
                {copyStatus === "copied" ? t("copied") : t("copyToken")}
              </span>
            </Button>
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
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
            <Button type="submit" loading={pending}>{t("createToken")}</Button>
          </div>
        </form>
      )}
    </Dialog>
  );
}

function RevokeTokenDialog({ token, onClose }: { token: AccessToken; onClose: () => void }) {
  const revoke = useRevokeTokenMutation(useApi());

  return (
    <ConfirmDialog title={t("confirmRevoke")} cancelLabel={t("cancel")} danger pending={revoke.isPending}
      error={revoke.isError ? errorMessage(revoke.error) : undefined}
      onConfirm={() => { void revoke.mutateAsync(token.id).then(onClose, () => {}); }} onClose={onClose}>
      <p className="font-medium wrap-anywhere">{token.name}</p>
      <p className="text-muted">{t("revokeWarning")}</p>
    </ConfirmDialog>
  );
}
