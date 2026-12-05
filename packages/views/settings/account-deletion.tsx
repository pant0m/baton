"use client";

import {
  accountDeletionPreflightQueryOptions, ApiError, useSendAccountDeletionCodeMutation,
  type AccountDeletionWorkspace, type SendCodeResult,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { errorMessage, validationField } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { RoleBadge, SettingsCard, type SettingsError } from "./settings-controls";

function deletionError(cause: unknown): SettingsError {
  const field = validationField(cause);
  if (field === "email") return { field, message: t("accountDeletionEmailMismatch") };
  if (field === "code") return { field, message: t("errorInvalidCode") };
  return { field, message: errorMessage(cause) };
}

/** Whether the server's answer means the plan shown is out of date and must be fetched again. */
function planIsStale(cause: unknown) {
  return cause instanceof ApiError && (cause.code === "sole_owner" || cause.code === "account_deletion_changed");
}

export function DeleteAccountCard() {
  const [open, setOpen] = useState(false);
  return (
    <SettingsCard tone="danger" title={t("accountDeletionTitle")} description={t("accountDeletionHint")}
      footer={<Button variant="danger" size="sm" onClick={() => setOpen(true)}>{t("accountDeletionTitle")}</Button>}>
      {open && <DeleteAccountDialog onClose={() => setOpen(false)} />}
    </SettingsCard>
  );
}

function DeleteAccountDialog({ onClose }: { onClose: () => void }) {
  const api = useApi();
  const { deleteAccount } = useAuth();
  const preflight = useQuery(accountDeletionPreflightQueryOptions(api));
  const sendCode = useSendAccountDeletionCodeMutation(api);
  const [email, setEmail] = useState("");
  const [code, setCode] = useState("");
  const [sent, setSent] = useState<SendCodeResult>();
  const [changed, setChanged] = useState(false);
  const [error, setError] = useState<SettingsError>();
  const plan = preflight.data;
  const busy = deleteAccount.isPending;
  const emailMatches = plan !== undefined && email.trim().toLowerCase() === plan.email.toLowerCase();
  const canSubmit = plan?.canDelete === true && !preflight.isFetching && emailMatches && sent !== undefined
    && /^\d{6}$/u.test(code) && !busy;

  function close() {
    if (busy) return;
    deleteAccount.reset();
    onClose();
  }

  async function requestCode() {
    if (!emailMatches || sendCode.isPending) return;
    setError(undefined);
    try {
      setSent(await sendCode.mutateAsync(email.trim()));
    } catch (cause) {
      if (planIsStale(cause)) void preflight.refetch();
      else setError(deletionError(cause));
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!plan || !canSubmit) return;
    setError(undefined);
    setChanged(false);
    try {
      // On success the auth guard signs out and leaves for the sign-in page.
      await deleteAccount.mutateAsync({
        email: email.trim(), code, workspaceIdsToDelete: plan.workspacesToDelete.map(workspace => workspace.id),
      });
    } catch (cause) {
      if (!planIsStale(cause)) {
        setError(deletionError(cause));
        return;
      }
      // The code stays valid, so the person only has to review the new plan and confirm again.
      setChanged(cause instanceof ApiError && cause.code === "account_deletion_changed");
      void preflight.refetch();
    }
  }

  return (
    <Dialog title={t("accountDeletionTitle")} onClose={close} busy={busy} size="lg">
      <DialogForm onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid gap-4">
            <LoadFeedback queries={[preflight]} />
            {changed && <Callout tone="warning" role="alert">{t("accountDeletionChanged")}</Callout>}
            {plan && !plan.canDelete && <>
              <Callout tone="danger" role="alert">{t("accountDeletionBlocked")}</Callout>
              <WorkspaceList label={t("accountDeletionBlockedWorkspaces")} workspaces={plan.blockers.map(blocker => blocker.workspace)} />
            </>}
            {plan?.canDelete && <>
              <p className="text-muted">{t("accountDeletionConsequence")}</p>
              {plan.workspacesToDelete.length > 0 && <WorkspaceList label={t("accountDeletionWorkspacesToDelete")}
                hint={t("accountDeletionWorkspacesToDeleteHint")} workspaces={plan.workspacesToDelete} />}
              {plan.workspacesToLeave.length > 0 && <WorkspaceList label={t("accountDeletionWorkspacesToLeave")}
                hint={t("accountDeletionWorkspacesToLeaveHint")} workspaces={plan.workspacesToLeave} />}
              <div className="grid max-w-md gap-3">
                <Field label={t("accountDeletionEmail", { email: plan.email })}
                  error={error?.field === "email" ? error.message : undefined}>
                  {props => <Input {...props} type="email" value={email} autoComplete="off" spellCheck={false} disabled={busy}
                    onChange={event => {
                      setEmail(event.currentTarget.value);
                      setError(undefined);
                    }} />}
                </Field>
                <div className="flex flex-wrap items-center gap-3">
                  <Button variant="secondary" size="sm" loading={sendCode.isPending} disabled={!emailMatches || busy}
                    onClick={() => { void requestCode(); }}>
                    {sent ? t("resendCode") : t("sendCode")}
                  </Button>
                  {sent && <span role="status" className="text-caption text-muted">{t("accountDeletionCodeSent", { email: plan.email })}</span>}
                </div>
                {sent?.devCode && <Callout>{t("devCode", { code: sent.devCode })}</Callout>}
                {sent && <Field label={t("verificationCode")} error={error?.field === "code" ? error.message : undefined}>
                  {props => <Input {...props} value={code} inputMode="numeric" autoComplete="one-time-code" maxLength={6}
                    disabled={busy} className="font-mono tabular-nums"
                    onChange={event => {
                      setCode(event.currentTarget.value.replace(/\D/gu, ""));
                      setError(undefined);
                    }} />}
                </Field>}
              </div>
            </>}
            {error && error.field !== "email" && error.field !== "code" && <Callout tone="warning" role="alert">{error.message}</Callout>}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button autoFocus variant="ghost" onClick={close} disabled={busy}>{t("cancel")}</Button>
          <Button type="submit" variant="danger" loading={busy} disabled={!canSubmit}>{t("accountDeletionConfirm")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function WorkspaceList({ label, hint, workspaces }: { label: string; hint?: string; workspaces: AccountDeletionWorkspace[] }) {
  return (
    <div className="grid gap-1.5">
      <h3 className="font-medium">{label}</h3>
      {hint && <p className="text-caption text-muted">{hint}</p>}
      <ul aria-label={label} className="divide-y divide-divider rounded-control bg-surface-subtle">
        {workspaces.map(workspace => (
          <li key={workspace.id} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
            <div className="grid min-w-0 flex-1">
              <span className="truncate text-control font-medium text-ink">{workspace.name}</span>
              <span className="truncate font-mono text-caption text-muted">/{workspace.slug}</span>
            </div>
            <span className="shrink-0 text-caption text-muted tabular-nums">
              {t("accountDeletionMemberCount", { count: workspace.memberCount })}
            </span>
            <RoleBadge role={workspace.role} />
          </li>
        ))}
      </ul>
    </div>
  );
}
