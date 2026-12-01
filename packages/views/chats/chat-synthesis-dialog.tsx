"use client";

import {
  ApiError,
  decodeActorKey,
  membersQueryOptions,
  paths,
  projectsQueryOptions,
  usePublishChatIssueBundleMutation,
  useSynthesizeChatDraftMutation,
  type ChatMessage,
  type Priority,
  type PublishChatIssueBundleSubtaskInput,
  type PublishedIssueBundle,
  type SynthesizedChatDraft,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  Checkbox,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  Field,
  Input,
  Select,
  Textarea,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { CustomFieldControl, useWorkspaceIssueTypes } from "../issues/use-issue-types";

type SelectablePriority = Exclude<Priority, "unknown">;

interface SubtaskDraft {
  key: string;
  title: string;
  description: string;
  dependsOnIndices: number[];
}

function normalizeDependsOnIndices(indices: readonly number[], maxExclusive: number): number[] {
  const seen = new Set<number>();
  const normalized: number[] = [];
  for (const dep of indices) {
    if (Number.isInteger(dep) && dep >= 0 && dep < maxExclusive && !seen.has(dep)) {
      seen.add(dep);
      normalized.push(dep);
    }
  }
  return normalized.sort((a, b) => a - b);
}

const PRIORITY_OPTIONS: readonly { value: SelectablePriority; labelKey: "issuePriorityNone" | "issuePriorityUrgent" | "issuePriorityHigh" | "issuePriorityMedium" | "issuePriorityLow" }[] = [
  { value: "none", labelKey: "issuePriorityNone" },
  { value: "urgent", labelKey: "issuePriorityUrgent" },
  { value: "high", labelKey: "issuePriorityHigh" },
  { value: "medium", labelKey: "issuePriorityMedium" },
  { value: "low", labelKey: "issuePriorityLow" },
];

function previewSnippet(body: string): string {
  const normalized = body.replace(/\s+/gu, " ").trim();
  return normalized.length > 110 ? `${normalized.slice(0, 110)}…` : normalized;
}

export function ChatSynthesisDialog({
  chatId,
  messages,
  onClose,
}: {
  chatId: string;
  messages: readonly ChatMessage[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();

  const synthesize = useSynthesizeChatDraftMutation(api, workspace.id);
  const publishBundle = usePublishChatIssueBundleMutation(api, workspace.id);
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();
  const squadsQuery = useWorkspaceSquads();
  const issueTypesQuery = useWorkspaceIssueTypes();
  const taskType = issueTypesQuery.data?.issueTypes.find(item => item.key === "task");
  const taskFields = taskType?.fields ?? [];

  const selectableMessages = useMemo(
    () => [...messages].filter(message => message.body.trim().length > 0).sort((a, b) => a.turnSeq - b.turnSeq),
    [messages],
  );

  const [selectedIds, setSelectedIds] = useState<string[]>(() =>
    selectableMessages.slice(-12).map(message => message.id),
  );
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [acceptanceCriteria, setAcceptanceCriteria] = useState("");
  const [projectId, setProjectId] = useState("");
  const [priority, setPriority] = useState<SelectablePriority>("none");
  const [assigneeKey, setAssigneeKey] = useState("");
  const [subtasks, setSubtasks] = useState<SubtaskDraft[]>([]);
  const [customFieldValues, setCustomFieldValues] = useState<Record<string, string>>({});
  const [customFieldErrors, setCustomFieldErrors] = useState<Record<string, string>>({});
  const [titleError, setTitleError] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  const [published, setPublished] = useState<PublishedIssueBundle | null>(null);

  const nextKeyRef = useRef(0);
  const didInitRef = useRef(false);

  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const selectedOrderedIds = useMemo(
    () => selectableMessages.filter(message => selectedSet.has(message.id)).map(message => message.id),
    [selectableMessages, selectedSet],
  );

  function createSubtaskKey(): string {
    nextKeyRef.current += 1;
    return `subtask-${nextKeyRef.current}`;
  }

  function applyDraft(draft: SynthesizedChatDraft) {
    setTitle(draft.title);
    setDescription(draft.description);
    setAcceptanceCriteria(draft.acceptanceCriteria);
    setTitleError(undefined);
    setSubtasks(
      draft.suggestedSubtasks.map((sub, index) => ({
        key: createSubtaskKey(),
        title: sub.title,
        description: sub.description,
        dependsOnIndices: normalizeDependsOnIndices(sub.dependsOnIndices, index),
      })),
    );
  }

  function runSynthesize(messageIds: readonly string[]) {
    if (messageIds.length === 0) {
      setActionError(t("chatSynthesisNoTurnsSelected"));
      return;
    }
    setActionError(undefined);
    synthesize.mutate(
      { chatId, input: { messageIds } },
      {
        onSuccess: draft => applyDraft(draft),
        onError: cause => setActionError(errorMessage(cause)),
      },
    );
  }

  useEffect(() => {
    if (didInitRef.current) return;
    didInitRef.current = true;
    const initialIds = selectableMessages.slice(-12).map(message => message.id);
    if (initialIds.length > 0) {
      runSynthesize(initialIds);
    }
  });

  function toggleMessage(id: string) {
    setSelectedIds(prev => (prev.includes(id) ? prev.filter(item => item !== id) : [...prev, id]));
  }

  function addSubtask() {
    setSubtasks(prev => [
      ...prev,
      { key: createSubtaskKey(), title: "", description: "", dependsOnIndices: [] },
    ]);
  }

  function updateSubtask(index: number, patch: Partial<Omit<SubtaskDraft, "key">>) {
    setSubtasks(prev => prev.map((item, idx) => (idx === index ? { ...item, ...patch } : item)));
  }

  function toggleSubtaskDependency(subtaskIndex: number, depIndex: number) {
    if (depIndex < 0 || depIndex >= subtaskIndex) return;
    setSubtasks(prev =>
      prev.map((item, idx) => {
        if (idx !== subtaskIndex) return item;
        const exists = item.dependsOnIndices.includes(depIndex);
        const nextDeps = exists
          ? item.dependsOnIndices.filter(dep => dep !== depIndex)
          : [...item.dependsOnIndices, depIndex];
        return { ...item, dependsOnIndices: normalizeDependsOnIndices(nextDeps, subtaskIndex) };
      }),
    );
  }

  function removeSubtask(removedIndex: number) {
    setSubtasks(prev =>
      prev
        .filter((_, idx) => idx !== removedIndex)
        .map((item, nextIndex) => {
          const remapped = item.dependsOnIndices
            .filter(dep => dep !== removedIndex)
            .map(dep => (dep > removedIndex ? dep - 1 : dep));
          return {
            ...item,
            dependsOnIndices: normalizeDependsOnIndices(remapped, nextIndex),
          };
        }),
    );
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (publishBundle.isPending || synthesize.isPending) return;
    const trimmedTitle = title.trim();
    const nextFieldErrors: Record<string, string> = {};
    for (const field of taskFields) {
      if (field.required && !(customFieldValues[field.key] ?? "").trim()) {
        nextFieldErrors[field.key] = t("issueTypeCfgRequiredField", { name: field.name });
      }
    }
    if (!trimmedTitle || Object.keys(nextFieldErrors).length > 0) {
      setTitleError(!trimmedTitle ? t("issueTitleRequired") : undefined);
      setCustomFieldErrors(nextFieldErrors);
      return;
    }
    const sourceMessageId = selectedOrderedIds[selectedOrderedIds.length - 1]
      ?? selectableMessages[selectableMessages.length - 1]?.id
      ?? "";
    if (!sourceMessageId) {
      setActionError(t("chatSynthesisNoTurnsSelected"));
      return;
    }

    const indexMap = new Map<number, number>();
    const kept: { originalIndex: number; item: SubtaskDraft }[] = [];
    subtasks.forEach((item, idx) => {
      if (item.title.trim()) {
        indexMap.set(idx, kept.length);
        kept.push({ originalIndex: idx, item });
      }
    });

    const payloadSubtasks: PublishChatIssueBundleSubtaskInput[] = kept.map(({ item }, keptIdx) => {
      const mappedDeps = normalizeDependsOnIndices(
        item.dependsOnIndices
          .map(dep => indexMap.get(dep))
          .filter((dep): dep is number => dep !== undefined),
        keptIdx,
      );
      return {
        title: item.title.trim(),
        ...(item.description.trim() ? { description: item.description.trim() } : {}),
        ...(mappedDeps.length > 0 ? { dependsOnIndices: mappedDeps } : {}),
      };
    });

    const assignee = assigneeKey ? decodeActorKey(assigneeKey) : null;
    const nonEmptyCustomFields: Record<string, string> = {};
    for (const field of taskFields) {
      const raw = customFieldValues[field.key] ?? "";
      if (raw.trim() !== "") {
        nonEmptyCustomFields[field.key] = raw;
      }
    }

    setTitleError(undefined);
    setCustomFieldErrors({});
    setActionError(undefined);
    try {
      const result = await publishBundle.mutateAsync({
        chatId,
        input: {
          sourceMessageId,
          title: trimmedTitle,
          description,
          acceptanceCriteria,
          ...(projectId ? { projectId } : {}),
          priority,
          ...(assignee ? { assignee } : {}),
          ...(Object.keys(nonEmptyCustomFields).length > 0 ? { customFields: nonEmptyCustomFields } : {}),
          subtasks: payloadSubtasks,
        },
      });
      setPublished(result);
    } catch (cause) {
      if (cause instanceof ApiError && cause.code === "validation" && cause.field?.startsWith("custom_fields.")) {
        const fieldKey = cause.field.slice("custom_fields.".length);
        setCustomFieldErrors({ [fieldKey]: errorMessage(cause) });
      } else {
        setActionError(errorMessage(cause));
      }
    }
  }

  const busy = synthesize.isPending || publishBundle.isPending;

  return (
    <Dialog title={t("chatSynthesisDialogTitle")} busy={publishBundle.isPending} size="lg" onClose={onClose}>
      {published ? (
        <div className="grid gap-4">
          <Callout tone="success" role="status">
            <div className="grid gap-2">
              <p className="font-semibold">{t("chatSynthesisReceiptTitle")}</p>
              <p>
                <NavigationLink
                  href={paths.issue(workspace.slug, published.parent.identifier)}
                  onClick={onClose}
                >
                  {published.parent.identifier} · {published.parent.title}
                </NavigationLink>
              </p>
              <p className="text-caption">
                {t("chatSynthesisReceiptSubtasks", { count: published.subtasks.length })}
                {published.dependenciesCreated > 0 && (
                  <> · {t("chatSynthesisReceiptDeps", { count: published.dependenciesCreated })}</>
                )}
              </p>
              {published.subtasks.length > 0 && (
                <ul className="grid gap-1 border-t border-success-ink/15 pt-2 text-caption">
                  {published.subtasks.map(subtask => (
                    <li key={subtask.id}>
                      <NavigationLink
                        href={paths.issue(workspace.slug, subtask.identifier)}
                        onClick={onClose}
                      >
                        {subtask.identifier} · {subtask.title}
                      </NavigationLink>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </Callout>
          <DialogFooter>
            <Button onClick={onClose}>{t("chatSynthesisReceiptDone")}</Button>
          </DialogFooter>
        </div>
      ) : (
        <DialogForm noValidate onSubmit={event => { void submit(event); }}>
          <DialogBody>
            <div className="grid min-w-0 gap-4">
              {actionError && <Callout tone="warning" role="alert">{actionError}</Callout>}

              {/* Selectable chat turns */}
              <div className="grid gap-2 rounded-panel border border-divider bg-canvas p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-caption font-semibold text-ink">{t("chatSynthesisTurnsLabel")}</span>
                    <Badge tone="neutral">
                      {t("chatSynthesisTurnsSelected", {
                        selected: selectedOrderedIds.length,
                        total: selectableMessages.length,
                      })}
                    </Badge>
                  </div>
                  <Button
                    variant="secondary"
                    size="sm"
                    loading={synthesize.isPending}
                    disabled={publishBundle.isPending || selectedOrderedIds.length === 0}
                    onClick={() => runSynthesize(selectedOrderedIds)}
                  >
                    {t("chatSynthesisResynthesize")}
                  </Button>
                </div>
                <ul
                  aria-label={t("chatSynthesisTurnsLabel")}
                  className="grid max-h-40 gap-1.5 overflow-y-auto pr-1"
                >
                  {selectableMessages.map(message => {
                    const checked = selectedSet.has(message.id);
                    const roleLabel = message.role === "user"
                      ? t("chatSynthesisRoleUser")
                      : t("chatSynthesisRoleAssistant");
                    return (
                      <li key={message.id}>
                        <label className="flex cursor-pointer items-start gap-2 rounded-control border border-divider/70 bg-surface px-2.5 py-1.5 text-caption hover:border-border-strong">
                          <Checkbox
                            checked={checked}
                            disabled={busy}
                            onChange={() => toggleMessage(message.id)}
                          />
                          <span className="min-w-0 flex-1">
                            <span className="mr-1.5 font-medium text-muted">
                              #{message.turnSeq} {roleLabel}
                            </span>
                            <span className="text-ink wrap-anywhere">{previewSnippet(message.body)}</span>
                          </span>
                        </label>
                      </li>
                    );
                  })}
                </ul>
              </div>

              {synthesize.isPending && (
                <Callout tone="info" role="status">{t("chatSynthesisLoading")}</Callout>
              )}

              {/* Structured parent issue form */}
              <div className="grid gap-3">
                <p className="text-caption font-semibold text-muted">{t("chatSynthesisFormSection")}</p>
                <Field label={t("issueTitle")} error={titleError}>
                  {props => (
                    <Input
                      {...props}
                      required
                      disabled={busy}
                      value={title}
                      onChange={event => {
                        setTitle(event.currentTarget.value);
                        if (titleError) setTitleError(undefined);
                      }}
                    />
                  )}
                </Field>
                <Field label={t("issueDescription")}>
                  {props => (
                    <Textarea
                      {...props}
                      rows={4}
                      disabled={busy}
                      value={description}
                      onChange={event => setDescription(event.currentTarget.value)}
                    />
                  )}
                </Field>
                <Field label={t("chatSynthesisAcceptanceCriteria")}>
                  {props => (
                    <Textarea
                      {...props}
                      rows={3}
                      disabled={busy}
                      placeholder={t("chatSynthesisAcceptancePlaceholder")}
                      value={acceptanceCriteria}
                      onChange={event => setAcceptanceCriteria(event.currentTarget.value)}
                    />
                  )}
                </Field>

                <div className="grid gap-3 sm:grid-cols-3">
                  <Field label={t("runContextProject")}>
                    {props => (
                      <Select
                        {...props}
                        disabled={busy}
                        value={projectId}
                        onChange={event => setProjectId(event.currentTarget.value)}
                      >
                        <option value="">{t("issueCreateNoProject")}</option>
                        {(projectsQuery.data?.projects ?? []).map(project => (
                          <option key={project.id} value={project.id}>{project.name}</option>
                        ))}
                      </Select>
                    )}
                  </Field>
                  <Field label={t("issuePriority")}>
                    {props => (
                      <Select
                        {...props}
                        disabled={busy}
                        value={priority}
                        onChange={event => setPriority(event.currentTarget.value as SelectablePriority)}
                      >
                        {PRIORITY_OPTIONS.map(option => (
                          <option key={option.value} value={option.value}>{t(option.labelKey)}</option>
                        ))}
                      </Select>
                    )}
                  </Field>
                  <Field label={t("issueAssignee")}>
                    {props => (
                      <Select
                        {...props}
                        disabled={busy}
                        value={assigneeKey}
                        onChange={event => setAssigneeKey(event.currentTarget.value)}
                      >
                        <option value="">{t("issueCreateNoAssignee")}</option>
                        <ActorOptions
                          members={membersQuery.data?.members}
                          agents={agentsQuery.data?.agents}
                          squads={squadsQuery.data?.squads}
                        />
                      </Select>
                    )}
                  </Field>
                </div>

                {taskFields.length > 0 && (
                  <div className="grid gap-3 rounded-control border border-divider/80 bg-surface-subtle/35 p-3">
                    <p className="text-caption font-semibold text-muted">{t("issueCustomFieldsHeading")}</p>
                    {taskFields.map(field => (
                      <CustomFieldControl
                        key={field.key}
                        field={field}
                        required={field.required}
                        disabled={busy}
                        value={customFieldValues[field.key] ?? ""}
                        error={customFieldErrors[field.key]}
                        onChange={nextValue => {
                          setCustomFieldValues(prev => ({ ...prev, [field.key]: nextValue }));
                          setCustomFieldErrors(prev => {
                            if (!prev[field.key]) return prev;
                            const copy = { ...prev };
                            delete copy[field.key];
                            return copy;
                          });
                        }}
                      />
                    ))}
                  </div>
                )}
              </div>

              {/* Editable subtasks list */}
              <div className="grid gap-2.5 border-t border-divider pt-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="text-caption font-semibold text-ink">{t("chatSynthesisSubtasksTitle")}</span>
                    <Badge tone="neutral">{subtasks.length}</Badge>
                  </div>
                  <Button variant="secondary" size="sm" disabled={busy} onClick={addSubtask}>
                    {t("chatSynthesisSubtasksAdd")}
                  </Button>
                </div>

                {subtasks.length === 0 ? (
                  <p className="text-caption text-muted">{t("chatSynthesisSubtasksEmpty")}</p>
                ) : (
                  <ol aria-label={t("chatSynthesisSubtasksTitle")} className="grid gap-2">
                    {subtasks.map((subtask, index) => (
                      <li
                        key={subtask.key}
                        className="grid gap-2 rounded-control border border-divider bg-canvas p-3"
                      >
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="shrink-0 font-mono text-caption font-semibold text-muted">
                            #{index + 1}
                          </span>
                          <Input
                            aria-label={t("chatSynthesisSubtaskTitleLabel", { index: index + 1 })}
                            className="min-w-40 flex-1"
                            disabled={busy}
                            placeholder={t("chatSynthesisSubtaskTitlePlaceholder")}
                            value={subtask.title}
                            onChange={event => updateSubtask(index, { title: event.currentTarget.value })}
                          />
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={t("chatSynthesisSubtaskRemove", { index: index + 1 })}
                            className="text-danger-ink! hover:bg-danger-surface!"
                            disabled={busy}
                            onClick={() => removeSubtask(index)}
                          >
                            {t("memberRemove")}
                          </Button>
                        </div>
                        <Input
                          disabled={busy}
                          placeholder={t("chatSynthesisSubtaskDescPlaceholder")}
                          value={subtask.description}
                          onChange={event => updateSubtask(index, { description: event.currentTarget.value })}
                        />
                        {index > 0 && (
                          <div
                            role="group"
                            aria-label={t("chatSynthesisSubtaskDepLabel", { index: index + 1 })}
                            className="flex flex-wrap items-center gap-1.5"
                          >
                            <span className="text-dense font-medium text-muted">
                              {t("chatSynthesisSubtaskDepLabel", { index: index + 1 })}
                            </span>
                            {subtasks.slice(0, index).map((prevSubtask, prevIndex) => {
                              const checked = subtask.dependsOnIndices.includes(prevIndex);
                              return (
                                <label
                                  key={prevSubtask.key}
                                  title={prevSubtask.title.trim() || undefined}
                                  className={`inline-flex cursor-pointer items-center gap-1.5 rounded-control border px-2 py-0.5 text-dense transition-colors ${
                                    checked
                                      ? "border-action/50 bg-info-surface/60 text-ink"
                                      : "border-divider bg-surface text-muted hover:text-ink"
                                  }`}
                                >
                                  <Checkbox
                                    checked={checked}
                                    disabled={busy}
                                    onChange={() => toggleSubtaskDependency(index, prevIndex)}
                                  />
                                  <span>{t("chatSynthesisSubtaskDepOption", { index: prevIndex + 1 })}</span>
                                </label>
                              );
                            })}
                            {subtask.dependsOnIndices.length === 0 && (
                              <span className="text-dense text-muted">{t("chatSynthesisSubtaskDepNone")}</span>
                            )}
                          </div>
                        )}
                      </li>
                    ))}
                  </ol>
                )}
              </div>
            </div>
          </DialogBody>
          <DialogFooter>
            <Button type="submit" loading={publishBundle.isPending} disabled={synthesize.isPending}>
              {t("chatSynthesisPublishSubmit")}
            </Button>
            <Button variant="ghost" disabled={publishBundle.isPending} onClick={onClose}>
              {t("cancel")}
            </Button>
          </DialogFooter>
        </DialogForm>
      )}
    </Dialog>
  );
}
