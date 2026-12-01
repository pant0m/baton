"use client";

import {
  cliKindLabel, deriveRuntimeProfileSlug, isValidRuntimeProfileSlug, KNOWN_CLI_KINDS, profileCliKind,
  useCreateRuntimeProfile, useUpdateRuntimeProfile, type Runtime, type RuntimeProfile,
} from "@baton/core";
import {
  Badge, Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select, Textarea,
} from "@baton/ui";
import { useMemo, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

const CUSTOM_MACHINE_VALUE = "__custom__";
const envKeyPattern = /^[A-Za-z_][A-Za-z0-9_]*$/u;

export interface MachineOption {
  machineId: string;
  machineName: string;
}

export function collectMachineOptions(runtimes: readonly Runtime[]): MachineOption[] {
  const seen = new Map<string, string>();
  for (const runtime of runtimes) {
    const id = runtime.machineId.trim();
    if (!id || seen.has(id)) continue;
    seen.set(id, runtime.machineName.trim() || id);
  }
  return Array.from(seen, ([machineId, machineName]) => ({ machineId, machineName }));
}

export function parseEnvOverridesText(
  raw: string,
): { ok: true; overrides: Record<string, string>; hasEntries: boolean } | { ok: false } {
  const overrides: Record<string, string> = {};
  let hasEntries = false;
  for (const rawLine of raw.split(/\r?\n/u)) {
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    const eqIndex = rawLine.indexOf("=");
    if (eqIndex <= 0) return { ok: false };
    const key = rawLine.slice(0, eqIndex).trim();
    const value = rawLine.slice(eqIndex + 1).trim();
    if (!envKeyPattern.test(key)) return { ok: false };
    overrides[key] = value;
    hasEntries = true;
  }
  return { ok: true, overrides, hasEntries };
}

export function parseFixedArgsText(raw: string): string[] {
  return raw
    .split(/\r?\n/u)
    .map(line => line.trim())
    .filter(line => line.length > 0);
}

export function ProfileEnabledSwitch({
  checked,
  disabled,
  label,
  onChange,
}: {
  checked: boolean;
  disabled?: boolean;
  label: string;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className={`relative inline-flex shrink-0 items-center ${disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer"}`}>
      <input
        type="checkbox"
        role="switch"
        aria-label={label}
        aria-checked={checked}
        checked={checked}
        disabled={disabled}
        onChange={event => onChange(event.currentTarget.checked)}
        className="peer absolute inset-0 z-10 m-0 size-full cursor-pointer opacity-0 disabled:cursor-not-allowed"
      />
      <span
        aria-hidden="true"
        className={`flex h-5 w-9 items-center rounded-full border p-0.5 transition-colors peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-action ${
          checked
            ? "border-action bg-action"
            : "border-control-border bg-surface-subtle"
        }`}
      >
        <span
          className={`size-3.5 rounded-full shadow-xs transition-transform ${
            checked
              ? "translate-x-4 bg-on-action"
              : "translate-x-0 bg-ink/50"
          }`}
        />
      </span>
    </label>
  );
}

export function RuntimeProfileDialog({
  profile,
  runtimes,
  onClose,
}: {
  profile?: RuntimeProfile;
  runtimes: readonly Runtime[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const isEdit = profile !== undefined;

  const createProfile = useCreateRuntimeProfile(api, workspace.id);
  const updateProfile = useUpdateRuntimeProfile(api, workspace.id);
  const pending = createProfile.isPending || updateProfile.isPending;

  const machineOptions = useMemo(() => collectMachineOptions(runtimes), [runtimes]);

  const initialMachineInList = profile
    ? machineOptions.some(option => option.machineId === profile.machineId)
    : machineOptions.length > 0;

  const [name, setName] = useState(profile?.name ?? "");
  const [slug, setSlug] = useState(profile?.slug ?? "");
  const [slugTouched, setSlugTouched] = useState(Boolean(profile));
  const [protocolFamily, setProtocolFamily] = useState(profile?.protocolFamily ?? "claude");
  const [machineSelection, setMachineSelection] = useState(() => {
    if (profile) return initialMachineInList ? profile.machineId : CUSTOM_MACHINE_VALUE;
    return machineOptions[0]?.machineId ?? CUSTOM_MACHINE_VALUE;
  });
  const [customMachineId, setCustomMachineId] = useState(() => {
    if (profile && !initialMachineInList) return profile.machineId;
    return "";
  });
  const [commandPath, setCommandPath] = useState(profile?.commandPath ?? "");
  const [fixedArgsText, setFixedArgsText] = useState(() => (profile?.fixedArgs ?? []).join("\n"));
  const [envText, setEnvText] = useState("");
  const [description, setDescription] = useState(profile?.description ?? "");
  const [enabled, setEnabled] = useState(profile?.enabled ?? true);
  const [errors, setErrors] = useState<{
    name?: string;
    slug?: string;
    machine?: string;
    command?: string;
    env?: string;
    general?: string;
  }>({});

  const effectiveSlug = isEdit ? profile.slug : slug.trim();
  const previewKey = isEdit ? profile.runtimeKey : profileCliKind(effectiveSlug || "custom");
  const showCustomMachine = machineSelection === CUSTOM_MACHINE_VALUE || machineOptions.length === 0;
  const effectiveMachineId = (showCustomMachine ? customMachineId : machineSelection).trim();

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;

    const trimmedName = name.trim();
    const trimmedCommand = commandPath.trim();
    const parsedEnv = parseEnvOverridesText(envText);
    const nextErrors: typeof errors = {};

    if (!trimmedName) nextErrors.name = t("runtimeProfileNameRequired");
    if (!isEdit && !isValidRuntimeProfileSlug(effectiveSlug)) nextErrors.slug = t("runtimeProfileSlugInvalid");
    if (!effectiveMachineId) nextErrors.machine = t("runtimeProfileMachineRequired");
    if (!trimmedCommand) nextErrors.command = t("runtimeProfileCommandRequired");
    if (!parsedEnv.ok) nextErrors.env = t("runtimeProfileEnvInvalid");

    if (nextErrors.name || nextErrors.slug || nextErrors.machine || nextErrors.command || nextErrors.env) {
      setErrors(nextErrors);
      return;
    }

    const fixedArgs = parseFixedArgsText(fixedArgsText);
    setErrors({});

    try {
      if (isEdit) {
        await updateProfile.mutateAsync({
          id: profile.id,
          input: {
            name: trimmedName,
            commandPath: trimmedCommand,
            fixedArgs,
            ...(parsedEnv.ok && parsedEnv.hasEntries ? { envOverrides: parsedEnv.overrides } : {}),
            machineId: effectiveMachineId,
            description: description.trim(),
            enabled,
          },
        });
      } else if (parsedEnv.ok) {
        await createProfile.mutateAsync({
          name: trimmedName,
          slug: effectiveSlug,
          protocolFamily,
          commandPath: trimmedCommand,
          fixedArgs,
          envOverrides: parsedEnv.overrides,
          machineId: effectiveMachineId,
          description: description.trim(),
          enabled,
        });
      }
      onClose();
    } catch (cause) {
      setErrors({ general: errorMessage(cause) });
    }
  }

  return (
    <Dialog
      title={t(isEdit ? "runtimeProfileEditTitle" : "runtimeProfileCreateTitle")}
      size="lg"
      busy={pending}
      onClose={onClose}
    >
      <DialogForm noValidate onSubmit={event => { void handleSubmit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}

            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("runtimeProfileNameLabel")} error={errors.name}>
                {props => (
                  <Input
                    {...props}
                    autoFocus
                    required
                    disabled={pending}
                    placeholder={t("runtimeProfileNamePlaceholder")}
                    value={name}
                    onChange={event => {
                      const nextName = event.currentTarget.value;
                      setName(nextName);
                      if (!isEdit && !slugTouched) {
                        setSlug(deriveRuntimeProfileSlug(nextName));
                      }
                      setErrors(prev => ({ ...prev, name: undefined, slug: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>

              <Field
                label={t("runtimeProfileSlugLabel")}
                error={errors.slug}
                hint={t(isEdit ? "runtimeProfileSlugEditHint" : "runtimeProfileSlugHint", { runtimeKey: previewKey })}
              >
                {props => (
                  <Input
                    {...props}
                    required
                    readOnly={isEdit}
                    disabled={pending || isEdit}
                    spellCheck={false}
                    value={slug}
                    onChange={event => {
                      if (isEdit) return;
                      setSlugTouched(true);
                      setSlug(event.currentTarget.value.toLowerCase());
                      setErrors(prev => ({ ...prev, slug: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>
            </div>

            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("runtimeProfileProtocolLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={pending || isEdit}
                    value={protocolFamily}
                    onChange={event => setProtocolFamily(event.currentTarget.value)}
                  >
                    {isEdit && !KNOWN_CLI_KINDS.some(kind => kind === protocolFamily) && (
                      <option value={protocolFamily}>{cliKindLabel(protocolFamily)}</option>
                    )}
                    {KNOWN_CLI_KINDS.map(kind => (
                      <option key={kind} value={kind}>
                        {cliKindLabel(kind)} ({kind})
                      </option>
                    ))}
                  </Select>
                )}
              </Field>

              <Field
                label={t("runtimeProfileMachineSelectLabel")}
                error={showCustomMachine ? undefined : errors.machine}
              >
                {props => (
                  <Select
                    {...props}
                    disabled={pending}
                    value={showCustomMachine ? CUSTOM_MACHINE_VALUE : machineSelection}
                    onChange={event => {
                      setMachineSelection(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, machine: undefined, general: undefined }));
                    }}
                  >
                    {machineOptions.map(option => (
                      <option key={option.machineId} value={option.machineId}>
                        {option.machineName} ({option.machineId})
                      </option>
                    ))}
                    <option value={CUSTOM_MACHINE_VALUE}>{t("runtimeProfileMachineCustomOption")}</option>
                  </Select>
                )}
              </Field>
            </div>

            {showCustomMachine && (
              <Field label={t("runtimeProfileMachineCustomLabel")} error={errors.machine}>
                {props => (
                  <Input
                    {...props}
                    required
                    spellCheck={false}
                    disabled={pending}
                    placeholder={t("runtimeProfileMachineCustomPlaceholder")}
                    value={customMachineId}
                    onChange={event => {
                      setCustomMachineId(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, machine: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>
            )}

            <Field label={t("runtimeProfileCommandLabel")} error={errors.command}>
              {props => (
                <Input
                  {...props}
                  required
                  spellCheck={false}
                  disabled={pending}
                  placeholder={t("runtimeProfileCommandPlaceholder")}
                  value={commandPath}
                  onChange={event => {
                    setCommandPath(event.currentTarget.value);
                    setErrors(prev => ({ ...prev, command: undefined, general: undefined }));
                  }}
                />
              )}
            </Field>

            <Field label={t("runtimeProfileFixedArgsLabel")}>
              {props => (
                <Textarea
                  {...props}
                  rows={3}
                  spellCheck={false}
                  disabled={pending}
                  placeholder={t("runtimeProfileFixedArgsPlaceholder")}
                  value={fixedArgsText}
                  onChange={event => setFixedArgsText(event.currentTarget.value)}
                />
              )}
            </Field>

            <div className="grid gap-2">
              <Field
                label={t("runtimeProfileEnvLabel")}
                error={errors.env}
                hint={
                  isEdit && profile.envKeys.length > 0
                    ? t("runtimeProfileEnvExistingHint", { keys: profile.envKeys.join(", ") })
                    : undefined
                }
              >
                {props => (
                  <Textarea
                    {...props}
                    rows={3}
                    spellCheck={false}
                    disabled={pending}
                    placeholder={t("runtimeProfileEnvPlaceholder")}
                    value={envText}
                    onChange={event => {
                      setEnvText(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, env: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>
              {isEdit && profile.envKeys.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {profile.envKeys.map(key => (
                    <Badge key={key} tone="neutral">
                      <span className="font-mono text-dense">{t("runtimeProfileEnvMasked", { key })}</span>
                    </Badge>
                  ))}
                </div>
              )}
            </div>

            <Field label={t("runtimeProfileDescLabel")}>
              {props => (
                <Input
                  {...props}
                  disabled={pending}
                  value={description}
                  onChange={event => setDescription(event.currentTarget.value)}
                />
              )}
            </Field>

            <div className="flex items-center justify-between gap-3 rounded-control border border-divider bg-surface-subtle/40 px-3.5 py-2.5">
              <span className="text-control font-medium text-ink">{t("runtimeProfileEnabledLabel")}</span>
              <ProfileEnabledSwitch
                label={t("runtimeProfileEnabledLabel")}
                checked={enabled}
                disabled={pending}
                onChange={setEnabled}
              />
            </div>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={pending}>
            {t(isEdit ? "save" : "runtimeProfileSaveCreate")}
          </Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>
            {t("cancel")}
          </Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
