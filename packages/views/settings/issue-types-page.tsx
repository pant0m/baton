"use client";

import {
  actorKeyOf,
  decodeActorKey,
  issueTypesQueryOptions,
  membersQueryOptions,
  useCreateIssueTypeMutation,
  useDeleteIssueTypeMutation,
  useUpdateIssueTypeMutation,
  workflowsQueryOptions,
  type Agent,
  type IssueType,
  type IssueTypeFieldInput,
  type IssueTypeFieldKind,
  type Member,
  type Squad,
  type Workflow,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  Checkbox,
  ColorSwatch,
  ConfirmDialog,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  EmptyState,
  Field,
  Icon,
  Input,
  PlusIcon,
  Select,
  Textarea,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useMemo, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { labelPalette } from "../labels/labels-settings-page";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { findMember } from "../shared/actor-directory";
import {
  ActorOptions,
  agentName,
  isSquadSelectable,
  squadName,
  useWorkspaceAgents,
  useWorkspaceSquads,
} from "../shared/actor-options";
import { errorMessage, validationField } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { workflowDisplayName } from "./workflow-display-name";

const hexPattern = /^#[0-9a-f]{6}$/iu;
const fieldKeyPattern = /^[a-z0-9_]{1,48}$/u;
const fallbackColor = "#64748b";

function defaultAssigneeName(
  actor: { type: "member" | "agent" | "squad" | "unknown"; id: string },
  members: readonly Member[] | undefined,
  membersTruncated = false,
  agents?: readonly Agent[],
  squads?: readonly Squad[],
): string {
  if (actor.type === "member") {
    if (!members) return t("issueMemberUnavailable");
    return findMember(members, actor.id)?.name ?? t(membersTruncated ? "issueMemberUnavailable" : "workflowFormerMember");
  }
  if (actor.type === "agent") return agentName(actor.id, agents);
  if (actor.type === "squad") return squadName(actor.id, squads, agents);
  return t("workflowUnknownHandler");
}

function IssueTypeGlyph() {
  return (
    <Icon>
      <rect x="3.5" y="4" width="17" height="6" rx="1.5" />
      <rect x="3.5" y="14" width="10" height="6" rx="1.5" />
      <circle cx="17.5" cy="17" r="2.75" />
    </Icon>
  );
}

type IssueTypeDialogState =
  | { type: "create" }
  | { type: "edit"; issueType: IssueType }
  | { type: "delete"; issueType: IssueType };

export function IssueTypesPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = workspace.role === "owner" || workspace.role === "admin";

  const issueTypesQuery = useQuery(issueTypesQueryOptions(api, workspace.id));
  const workflowsQuery = useQuery(workflowsQueryOptions(api, workspace.id));
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();
  const squadsQuery = useWorkspaceSquads();
  const deleteIssueType = useDeleteIssueTypeMutation(api, workspace.id);

  const [dialog, setDialog] = useState<IssueTypeDialogState>();

  const orderedTypes = useMemo(() => {
    const list = issueTypesQuery.data?.issueTypes ?? [];
    return [...list].sort((a, b) => a.position - b.position);
  }, [issueTypesQuery.data?.issueTypes]);

  const workflows = workflowsQuery.data?.workflows;
  const workflowById = useMemo(
    () => new Map((workflows ?? []).map(workflow => [workflow.id, workflow])),
    [workflows],
  );
  const members = membersQuery.data?.members;
  const membersTruncated = membersQuery.data?.truncated;
  const agents = agentsQuery.data?.agents;
  const squads = squadsQuery.data?.squads;

  const close = () => setDialog(undefined);

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid max-w-2xl gap-1.5">
          <h1 className="text-title font-semibold tracking-tight">{t("issueTypeCfgNav")}</h1>
          <p className="text-[13.5px] text-muted">{t("issueTypeCfgIntro")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setDialog({ type: "create" })}>
            <PlusIcon />
            {t("issueTypeCfgNew")}
          </Button>
        )}
      </header>

      {!canManage && <Callout tone="info">{t("issueTypeCfgReadOnly")}</Callout>}
      <LoadFeedback queries={[issueTypesQuery]} />

      {issueTypesQuery.data && orderedTypes.length === 0 && (
        <EmptyState
          icon={<IssueTypeGlyph />}
          title={t("issueTypeCfgEmpty")}
          action={canManage ? (
            <Button variant="secondary" size="sm" onClick={() => setDialog({ type: "create" })}>
              {t("issueTypeCfgNew")}
            </Button>
          ) : undefined}
        />
      )}

      {orderedTypes.length > 0 && (
        <ul
          aria-label={t("issueTypeCfgNav")}
          className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)"
        >
          {orderedTypes.map(item => {
            const defaultAssigneeLabel = item.defaultAssignee
              ? defaultAssigneeName(item.defaultAssignee, members, membersTruncated, agents, squads)
              : null;
            const boundWorkflow = item.workflowId ? workflowById.get(item.workflowId) : undefined;
            const workflowBadgeText = item.workflowId
              ? t("issueTypeCfgWorkflowBadge", {
                  name: boundWorkflow ? workflowDisplayName(boundWorkflow) : t("issueTypeCfgWorkflowMissing"),
                })
              : null;

            return (
              <li key={item.id} className="grid gap-2.5 p-4 transition-colors hover:bg-surface-subtle/40 md:px-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="grid min-w-0 flex-1 gap-1.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <ColorSwatch color={item.color || fallbackColor} />
                      <strong className="text-body font-semibold text-ink wrap-anywhere">{item.name}</strong>
                      <code className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-muted">
                        {item.key}
                      </code>
                      {item.isBuiltin && <Badge tone="neutral">{t("issueTypeCfgBuiltin")}</Badge>}
                      {defaultAssigneeLabel && (
                        <Badge tone="info">
                          {t("issueTypeCfgDefaultAssigneeBadge", { name: defaultAssigneeLabel })}
                        </Badge>
                      )}
                      {workflowBadgeText && <Badge tone="neutral">{workflowBadgeText}</Badge>}
                      <span className="text-caption tabular-nums text-muted">
                        {item.fields.length > 0
                          ? t("issueTypeCfgFieldsCount", { count: item.fields.length })
                          : t("issueTypeCfgNoFields")}
                      </span>
                    </div>

                    {item.fields.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        {item.fields.map(field => (
                          <span
                            key={field.key}
                            className="inline-flex items-center gap-1 rounded-full border border-divider bg-surface-subtle px-2 py-0.5 text-[11px] leading-4 text-muted"
                          >
                            <span className="font-medium text-ink">{field.name}</span>
                            <code className="font-mono text-[10.5px]">{field.key}</code>
                          </span>
                        ))}
                      </div>
                    )}

                    {item.acceptanceTemplate.trim() !== "" && (
                      <div className="grid gap-1">
                        <span className="text-dense font-medium text-muted">{t("issueTypeCfgTemplateLabel")}</span>
                        <p className="line-clamp-2 rounded-control border border-divider/80 bg-canvas px-3 py-2 font-mono text-caption text-ink/90 whitespace-pre-wrap wrap-anywhere">
                          {item.acceptanceTemplate}
                        </p>
                      </div>
                    )}
                  </div>

                  {canManage && (
                    <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                      <Button
                        variant="secondary"
                        size="sm"
                        aria-label={t("issueTypeCfgEditNamed", { name: item.name })}
                        onClick={() => setDialog({ type: "edit", issueType: item })}
                      >
                        {t("issueTypeCfgEdit")}
                      </Button>
                      {!item.isBuiltin && (
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={t("issueTypeCfgDeleteNamed", { name: item.name })}
                          className="text-danger-ink! hover:bg-danger-surface!"
                          onClick={() => {
                            deleteIssueType.reset();
                            setDialog({ type: "delete", issueType: item });
                          }}
                        >
                          {t("issueTypeCfgDelete")}
                        </Button>
                      )}
                    </div>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      )}

      {canManage && (dialog?.type === "create" || dialog?.type === "edit") && (
        <IssueTypeFormDialog
          editing={dialog.type === "edit" ? dialog.issueType : undefined}
          workflows={workflows}
          members={members}
          membersTruncated={membersTruncated}
          agents={agents}
          squads={squads}
          onClose={close}
        />
      )}

      {canManage && dialog?.type === "delete" && (
        <ConfirmDialog
          title={t("issueTypeCfgConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deleteIssueType.isPending}
          error={deleteIssueType.isError ? errorMessage(deleteIssueType.error) : undefined}
          onClose={() => {
            deleteIssueType.reset();
            close();
          }}
          onConfirm={() => {
            deleteIssueType.mutate(dialog.issueType.id, { onSuccess: close });
          }}
        >
          <p className="text-muted">{t("issueTypeCfgDeleteWarning", { name: dialog.issueType.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

type DraftFieldRow = {
  draftId: string;
  key: string;
  name: string;
  kind: IssueTypeFieldKind;
  required: boolean;
  placeholder: string;
  optionsText: string;
};

type FormErrors = {
  name?: string;
  key?: string;
  color?: string;
  fields?: string;
  submit?: string;
};

function mapServerError(cause: unknown): FormErrors {
  const field = validationField(cause);
  if (field === "name") return { name: t("issueTypeCfgNameRequired") };
  if (field === "key") return { key: t("issueTypeCfgKeyInvalid") };
  if (field === "color") return { color: t("issueTypeCfgColorInvalid") };
  if (field === "fields") return { fields: errorMessage(cause) };
  return { submit: errorMessage(cause) };
}

function IssueTypeFormDialog({
  editing,
  workflows,
  members,
  membersTruncated,
  agents,
  squads,
  onClose,
}: {
  editing?: IssueType;
  workflows?: readonly Workflow[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createMutation = useCreateIssueTypeMutation(api, workspace.id);
  const updateMutation = useUpdateIssueTypeMutation(api, workspace.id);
  const pending = createMutation.isPending || updateMutation.isPending;

  const swatchGroup = useId();
  const [nextFieldCounter, setNextFieldCounter] = useState(() => (editing?.fields.length ?? 0) + 1);
  const [name, setName] = useState(editing?.name ?? "");
  const [typeKey, setTypeKey] = useState(editing?.key ?? "");
  const [color, setColor] = useState(() => (editing?.color || labelPalette[6].color).toLowerCase());
  const [assigneeKey, setAssigneeKey] = useState(() => actorKeyOf(editing?.defaultAssignee ?? null));
  const [workflowId, setWorkflowId] = useState(editing?.workflowId ?? "");
  const [acceptanceTemplate, setAcceptanceTemplate] = useState(editing?.acceptanceTemplate ?? "");
  const [fieldRows, setFieldRows] = useState<DraftFieldRow[]>(() =>
    (editing?.fields ?? []).map((field, index) => ({
      draftId: `field-${index}`,
      key: field.key,
      name: field.name,
      kind: field.kind,
      required: field.required,
      placeholder: field.placeholder,
      optionsText: field.options.join(", "),
    })),
  );
  const [errors, setErrors] = useState<FormErrors>({});

  const validColor = hexPattern.test(color);
  const decodedAssignee = assigneeKey ? decodeActorKey(assigneeKey) : null;
  const activeAgent =
    decodedAssignee?.type === "agent" &&
    agents?.some(agent => agent.id === decodedAssignee.id && agent.archivedAt === null);
  const activeSquad =
    decodedAssignee?.type === "squad" &&
    squads?.some(squad => squad.id === decodedAssignee.id && isSquadSelectable(squad, agents));
  const hasMatchingWorkflow = !workflowId || Boolean(workflows?.some(workflow => workflow.id === workflowId));

  function addFieldRow() {
    const id = `field-${nextFieldCounter}`;
    setNextFieldCounter(count => count + 1);
    setFieldRows(previous => [
      ...previous,
      {
        draftId: id,
        key: "",
        name: "",
        kind: "text",
        required: false,
        placeholder: "",
        optionsText: "",
      },
    ]);
    setErrors(previous => ({ ...previous, fields: undefined, submit: undefined }));
  }

  function updateFieldRow(draftId: string, patch: Partial<DraftFieldRow>) {
    setFieldRows(previous =>
      previous.map(row => (row.draftId === draftId ? { ...row, ...patch } : row)),
    );
    setErrors(previous => ({ ...previous, fields: undefined, submit: undefined }));
  }

  function removeFieldRow(draftId: string) {
    setFieldRows(previous => previous.filter(row => row.draftId !== draftId));
    setErrors(previous => ({ ...previous, fields: undefined, submit: undefined }));
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;

    const trimmedName = name.trim();
    const trimmedKey = typeKey.trim();
    const nextErrors: FormErrors = {};
    if (!trimmedName) nextErrors.name = t("issueTypeCfgNameRequired");
    if (editing && !editing.isBuiltin && !trimmedKey) {
      nextErrors.key = t("issueTypeCfgKeyInvalid");
    }
    if (!validColor) nextErrors.color = t("issueTypeCfgColorInvalid");

    const parsedFields: IssueTypeFieldInput[] = [];
    const seenKeys = new Set<string>();
    for (const row of fieldRows) {
      const fName = row.name.trim();
      const fKey = row.key.trim();
      const options =
        row.kind === "select"
          ? row.optionsText
              .split(/[,，]+/u)
              .map(option => option.trim())
              .filter(Boolean)
          : [];
      if (
        !fName ||
        !fieldKeyPattern.test(fKey) ||
        seenKeys.has(fKey) ||
        (row.kind === "select" && options.length === 0)
      ) {
        nextErrors.fields = t("issueTypeCfgFieldsValidationError");
        break;
      }
      seenKeys.add(fKey);
      parsedFields.push({
        key: fKey,
        name: fName,
        kind: row.kind,
        required: row.required,
        placeholder: row.placeholder.trim(),
        options,
      });
    }

    if (nextErrors.name || nextErrors.key || nextErrors.color || nextErrors.fields) {
      setErrors(nextErrors);
      return;
    }

    setErrors({});
    const normalizedColor = color.toLowerCase();
    const trimmedTemplate = acceptanceTemplate.trim();

    try {
      if (editing) {
        await updateMutation.mutateAsync({
          id: editing.id,
          input: {
            ...(!editing.isBuiltin ? { key: trimmedKey } : {}),
            name: trimmedName,
            color: normalizedColor,
            defaultAssignee: decodedAssignee ?? null,
            workflowId: workflowId || null,
            acceptanceTemplate: trimmedTemplate,
            fields: parsedFields,
          },
        });
      } else {
        await createMutation.mutateAsync({
          ...(trimmedKey ? { key: trimmedKey } : {}),
          name: trimmedName,
          color: normalizedColor,
          ...(decodedAssignee ? { defaultAssignee: decodedAssignee } : {}),
          ...(workflowId ? { workflowId } : {}),
          ...(trimmedTemplate ? { acceptanceTemplate: trimmedTemplate } : {}),
          ...(parsedFields.length > 0 ? { fields: parsedFields } : {}),
        });
      }
      onClose();
    } catch (cause) {
      setErrors(mapServerError(cause));
    }
  }

  return (
    <Dialog
      title={t(editing ? "issueTypeCfgEditTitle" : "issueTypeCfgNew")}
      busy={pending}
      size="lg"
      onClose={onClose}
    >
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={pending} className="grid min-w-0 gap-4">
            {errors.submit && <Callout tone="warning" role="alert">{errors.submit}</Callout>}

            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("issueTypeCfgNameLabel")} error={errors.name}>
                {props => (
                  <Input
                    {...props}
                    autoFocus
                    required
                    maxLength={80}
                    value={name}
                    onChange={event => {
                      setName(event.currentTarget.value);
                      setErrors(previous => ({ ...previous, name: undefined, submit: undefined }));
                    }}
                  />
                )}
              </Field>
              <Field
                label={t(editing ? "issueTypeCfgKeyEditLabel" : "issueTypeCfgKeyLabel")}
                hint={t("issueTypeCfgKeyHint")}
                error={errors.key}
              >
                {props => (
                  <Input
                    {...props}
                    disabled={Boolean(editing?.isBuiltin) || pending}
                    maxLength={48}
                    spellCheck={false}
                    className="font-mono"
                    value={typeKey}
                    onChange={event => {
                      setTypeKey(event.currentTarget.value);
                      setErrors(previous => ({ ...previous, key: undefined, submit: undefined }));
                    }}
                  />
                )}
              </Field>
            </div>

            <fieldset className="grid gap-2">
              <legend className="mb-1.5 font-medium">{t("issueTypeCfgColorLabel")}</legend>
              <div className="flex flex-wrap gap-2">
                {labelPalette.map(swatch => (
                  <label key={swatch.color} className="relative block">
                    <input
                      type="radio"
                      className="peer sr-only"
                      name={swatchGroup}
                      value={swatch.color}
                      aria-label={t(swatch.name)}
                      checked={color.toLowerCase() === swatch.color}
                      onChange={() => {
                        setColor(swatch.color);
                        setErrors(previous => ({ ...previous, color: undefined }));
                      }}
                    />
                    <span
                      aria-hidden="true"
                      style={{ backgroundColor: swatch.color }}
                      className="block size-7 cursor-pointer rounded-full ring-1 ring-black/5 ring-inset transition-transform peer-checked:ring-2 peer-checked:ring-action peer-checked:ring-offset-2 peer-checked:ring-offset-surface peer-focus-visible:outline-2 peer-focus-visible:outline-offset-4 peer-focus-visible:outline-action hover:scale-105 motion-reduce:transition-none peer-disabled:cursor-not-allowed peer-disabled:opacity-60 dark:ring-white/10"
                    />
                  </label>
                ))}
              </div>
              <div className="max-w-xs">
                <Field label={t("issueTypeCfgColorHexLabel")} error={errors.color}>
                  {props => (
                    <Input
                      {...props}
                      value={color}
                      spellCheck={false}
                      maxLength={7}
                      className="font-mono tabular-nums"
                      onChange={event => {
                        const value = event.currentTarget.value.trim();
                        setColor(value && !value.startsWith("#") ? `#${value}` : value);
                        setErrors(previous => ({ ...previous, color: undefined }));
                      }}
                    />
                  )}
                </Field>
              </div>
            </fieldset>

            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("issueTypeCfgAssigneeLabel")}>
                {props => (
                  <Select
                    {...props}
                    value={assigneeKey}
                    onChange={event => setAssigneeKey(event.currentTarget.value)}
                  >
                    <option value="">{t("issueTypeCfgAssigneeNone")}</option>
                    {decodedAssignee?.type === "member" &&
                      members &&
                      !members.some(member => member.userId === decodedAssignee.id) && (
                        <option value={assigneeKey}>
                          {defaultAssigneeName(decodedAssignee, members, membersTruncated, agents, squads)}
                        </option>
                      )}
                    {decodedAssignee?.type === "agent" && !activeAgent && (
                      <option value={assigneeKey} disabled>
                        {agentName(decodedAssignee.id, agents)}
                      </option>
                    )}
                    {decodedAssignee?.type === "squad" && !activeSquad && (
                      <option value={assigneeKey} disabled>
                        {squadName(decodedAssignee.id, squads, agents)}
                      </option>
                    )}
                    <ActorOptions members={members} agents={agents} squads={squads} />
                  </Select>
                )}
              </Field>
              <Field label={t("issueTypeCfgWorkflowLabel")}>
                {props => (
                  <Select
                    {...props}
                    value={workflowId}
                    onChange={event => setWorkflowId(event.currentTarget.value)}
                  >
                    <option value="">{t("issueTypeCfgWorkflowNone")}</option>
                    {(workflows ?? []).map(workflow => (
                      <option key={workflow.id} value={workflow.id}>
                        {workflowDisplayName(workflow)}
                      </option>
                    ))}
                    {!hasMatchingWorkflow && (
                      <option value={workflowId}>{t("issueTypeCfgWorkflowMissing")}</option>
                    )}
                  </Select>
                )}
              </Field>
            </div>

            <Field label={t("issueTypeCfgAcceptanceTemplateLabel")}>
              {props => (
                <Textarea
                  {...props}
                  rows={3}
                  placeholder={t("issueTypeCfgAcceptanceTemplatePlaceholder")}
                  value={acceptanceTemplate}
                  onChange={event => setAcceptanceTemplate(event.currentTarget.value)}
                />
              )}
            </Field>

            <div className="grid gap-3 rounded-control border border-divider p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-medium text-ink">{t("issueTypeCfgFieldsTitle")}</span>
                <Button variant="secondary" size="sm" onClick={addFieldRow}>
                  {t("issueTypeCfgFieldsAdd")}
                </Button>
              </div>

              {errors.fields && <Callout tone="warning" role="alert">{errors.fields}</Callout>}

              {fieldRows.length === 0 ? (
                <p className="text-caption text-muted">{t("issueTypeCfgFieldsEmptyHint")}</p>
              ) : (
                <div className="grid gap-3">
                  {fieldRows.map((row, index) => (
                    <div
                      key={row.draftId}
                      data-custom-field-row={index}
                      className="grid gap-3 rounded-control border border-divider/80 bg-surface-subtle/40 p-3"
                    >
                      <div className="grid gap-3 sm:grid-cols-3">
                        <Field label={t("issueTypeCfgFieldName")}>
                          {props => (
                            <Input
                              {...props}
                              value={row.name}
                              onChange={event => updateFieldRow(row.draftId, { name: event.currentTarget.value })}
                            />
                          )}
                        </Field>
                        <Field label={t("issueTypeCfgFieldKey")}>
                          {props => (
                            <Input
                              {...props}
                              spellCheck={false}
                              maxLength={48}
                              className="font-mono"
                              value={row.key}
                              onChange={event => updateFieldRow(row.draftId, { key: event.currentTarget.value })}
                            />
                          )}
                        </Field>
                        <Field label={t("issueTypeCfgFieldKind")}>
                          {props => (
                            <Select
                              {...props}
                              value={row.kind}
                              onChange={event =>
                                updateFieldRow(row.draftId, {
                                  kind: event.currentTarget.value as IssueTypeFieldKind,
                                })
                              }
                            >
                              <option value="text">{t("issueTypeCfgFieldKindText")}</option>
                              <option value="textarea">{t("issueTypeCfgFieldKindTextarea")}</option>
                              <option value="select">{t("issueTypeCfgFieldKindSelect")}</option>
                            </Select>
                          )}
                        </Field>
                      </div>

                      {row.kind === "select" && (
                        <Field label={t("issueTypeCfgFieldOptions")}>
                          {props => (
                            <Input
                              {...props}
                              placeholder={t("issueTypeCfgFieldOptionsPlaceholder")}
                              value={row.optionsText}
                              onChange={event =>
                                updateFieldRow(row.draftId, { optionsText: event.currentTarget.value })
                              }
                            />
                          )}
                        </Field>
                      )}

                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <label className="flex items-center gap-2 text-control">
                          <Checkbox
                            checked={row.required}
                            onChange={event =>
                              updateFieldRow(row.draftId, { required: event.currentTarget.checked })
                            }
                          />
                          <span>{t("issueTypeCfgFieldRequired")}</span>
                        </label>
                        <Button
                          variant="ghost"
                          size="sm"
                          className="text-danger-ink! hover:bg-danger-surface!"
                          onClick={() => removeFieldRow(row.draftId)}
                        >
                          {t("issueTypeCfgFieldRemove")}
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </fieldset>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" loading={pending}>
            {t("save")}
          </Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
