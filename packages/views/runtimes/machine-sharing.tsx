"use client";

import {
  useRenameRuntimeMachineMutation, useUpdateRuntimeSharingMutation,
  type Runtime, type RuntimeSharingMode,
} from "@baton/core";
import {
  Badge, Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, SegmentedControl,
} from "@baton/ui";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage, validationField } from "../shared/error-message";
import { SharedMemberPicker } from "../shared/shared-member-picker";

/** The machine's sharing. Only people who manage the machine receive its member list, so others see no count. */
export function RuntimeSharingBadge({ mode, memberCount }: { mode: Runtime["sharingMode"]; memberCount?: number }) {
  if (mode === "unknown") return null;
  const label = mode === "workspace" ? t("runtimeSharingWorkspace")
    : mode === "private" ? t("runtimeSharingPrivate")
      : memberCount === undefined ? t("runtimeSharingMembers") : t("runtimeSharingMembersCount", { count: memberCount });
  return <Badge tone={mode === "workspace" ? "neutral" : "accent"}>{label}</Badge>;
}

/** `machine` is any runtime on the machine; the rename applies to all of them. */
export function RenameMachineDialog({ machine, onClose }: { machine: Runtime; onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const rename = useRenameRuntimeMachineMutation(api, workspace.id);
  const [name, setName] = useState(machine.machineName);
  const [errors, setErrors] = useState<{ name?: string; general?: string }>({});

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (rename.isPending) return;
    const trimmed = name.trim();
    if (!trimmed) {
      setErrors({ name: t("runtimeMachineNameRequired") });
      return;
    }
    setErrors({});
    try {
      await rename.mutateAsync({ runtimeId: machine.id, machineName: trimmed });
      onClose();
    } catch (cause) {
      setErrors(validationField(cause) === "machine_name" ? { name: errorMessage(cause) } : { general: errorMessage(cause) });
    }
  }

  return (
    <Dialog title={t("runtimeRenameMachine")} busy={rename.isPending} onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid gap-3">
            {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
            <Field label={t("runtimeMachineNameLabel")} error={errors.name} hint={t("runtimeRenameMachineHint")}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  required
                  maxLength={80}
                  disabled={rename.isPending}
                  placeholder={machine.reportedMachineName}
                  value={name}
                  onChange={event => {
                    setName(event.currentTarget.value);
                    setErrors({});
                  }}
                />
              )}
            </Field>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={rename.isPending}>{t("save")}</Button>
          <Button variant="ghost" disabled={rename.isPending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

/** `machine` is any runtime on the machine; the sharing applies to all of them. */
export function RuntimeSharingDialog({ machine, onClose }: { machine: Runtime; onClose: () => void }) {
  const api = useApi();
  const workspace = useWorkspace();
  const update = useUpdateRuntimeSharingMutation(api, workspace.id);
  // An unrecognized mode starts from the narrowest choice, so saving never widens access by accident.
  const [mode, setMode] = useState<RuntimeSharingMode>(machine.sharingMode === "unknown" ? "private" : machine.sharingMode);
  const [selected, setSelected] = useState<readonly string[]>(machine.sharedUserIds);
  const [error, setError] = useState<string>();
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (update.isPending) return;
    setError(undefined);
    try {
      await update.mutateAsync({ runtimeId: machine.id, input: { sharingMode: mode, sharedUserIds: [...selected] } });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    }
  }

  return (
    <Dialog title={t("runtimeSharingTitle", { name: machine.machineName })} busy={update.isPending} onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid gap-3">
            {error && <Callout tone="warning" role="alert">{error}</Callout>}
            <div className="grid gap-1.5">
              <SegmentedControl
                mode="radiogroup"
                label={t("runtimeSharingModeLabel")}
                value={mode}
                onChange={setMode}
                className="justify-self-start"
                options={[
                  { value: "workspace", label: t("runtimeSharingOptionWorkspace"), disabled: update.isPending },
                  { value: "members", label: t("runtimeSharingMembers"), disabled: update.isPending },
                  { value: "private", label: t("runtimeSharingPrivate"), disabled: update.isPending },
                ]}
              />
              <p className="text-caption text-muted">{t("runtimeSharingHint")}</p>
            </div>
            {mode === "members" && (
              <SharedMemberPicker workspaceId={workspace.id} ownerId={machine.ownerUserId}
                selected={selected} onChange={setSelected} disabled={update.isPending} />
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={update.isPending}>{t("save")}</Button>
          <Button variant="ghost" disabled={update.isPending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
