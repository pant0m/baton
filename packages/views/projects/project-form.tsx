import {
  runtimesQueryOptions,
  type AddProjectResourceInput, type CreateProjectInput, type Member, type Project,
  type UpdateProjectInput, type Workflow,
} from "@baton/core";
import {
  Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, IconButton, IconPicker, Input,
  MaximizeIcon, MinimizeIcon, MoreHorizontalIcon, PropertyChip, PropertyPicker, SegmentedControl, Select,
  StatusDot, Textarea,
  type PropertyOption, type StatusDotTone,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState, type ChangeEvent, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage, validationField } from "../shared/error-message";
import { projectLeadLabel, projectPriorities, projectStatuses } from "./project-display";
import { getProjectVisibility, type ProjectVisibility } from "./project-members-dialog";

const fields = ["name", "icon", "description", "status", "priority", "lead", "visibility", "start_date", "target_date"] as const;
type FieldName = typeof fields[number];
type ResourceKindOption = "none" | "repository" | "local_directory";
type Errors = Partial<Record<FieldName | "resource" | "general", string>>;

type FormProps = {
  members: readonly Member[];
  membersTruncated?: boolean;
  pending: boolean;
  onClose: () => void;
} & (
  { project: Project; workflows?: undefined; canChangeLead: boolean; onSave: (input: UpdateProjectInput) => Promise<unknown> } |
  {
    project?: undefined;
    workflows: readonly Workflow[];
    canChangeLead?: undefined;
    onSave: (input: CreateProjectInput, initialResource?: AddProjectResourceInput) => Promise<unknown>;
  }
);

// Member IDs come from the API and are UUIDs. A separate value keeps an unsupported or former lead intact.
const storedLead = "stored-lead";
const iconSegmenter = new Intl.Segmenter();
const utf8 = new TextEncoder();

const statusDotTones: Record<keyof typeof projectStatuses, StatusDotTone> = {
  planned: "offline",
  in_progress: "busy",
  paused: "warning",
  completed: "online",
  cancelled: "offline",
};

export function deriveProjectResourceLabel(raw: string): string | undefined {
  const cleaned = raw.trim().replace(/[\\/]+$/u, "").replace(/\.git$/iu, "");
  const segment = cleaned.split(/[/:\\]/u).filter(Boolean).at(-1);
  return segment && segment.length <= 80 ? segment : undefined;
}

function isValidRepoUrl(value: string): boolean {
  return !/\s/u.test(value) && /^(https?:\/\/|ssh:\/\/|[^@:\s]+@[^@:\s]+:.+)/u.test(value);
}

function isAbsolutePath(value: string): boolean {
  return /^(?:\/|[a-z]:[\\/]|\\\\)/iu.test(value);
}

export function ProjectForm(props: FormProps) {
  const { project, members, workflows, pending, onClose } = props;
  const api = useApi();
  const workspace = useWorkspace();
  const canChangeLead = !project || props.canChangeLead;
  const canChangeVisibility = !project || Boolean(props.canChangeLead) || workspace.role === "owner" || workspace.role === "admin";
  const [initial] = useState<Record<FieldName, string>>(() => ({
    name: project?.name ?? "",
    icon: project?.icon ?? "",
    description: project?.description ?? "",
    status: project?.status === "unknown" ? "" : project?.status ?? "planned",
    priority: project?.priority === "unknown" ? "" : project?.priority ?? "none",
    lead: !project?.lead ? "" : project.lead.type === "member" && members.some(member => member.userId === project.lead?.id)
      ? project.lead.id : storedLead,
    visibility: getProjectVisibility(project as (Project & { visibility?: string }) | undefined),
    start_date: project?.startDate ?? "",
    target_date: project?.targetDate ?? "",
  }));
  const [draft, setDraft] = useState(initial);
  const defaultWorkflowId = workflows?.find(workflow => workflow.isDefault)?.id ?? workflows?.[0]?.id;
  const [selectedWorkflowId, setSelectedWorkflowId] = useState(defaultWorkflowId);
  const [resourceKind, setResourceKind] = useState<ResourceKindOption>("none");
  const [resourceTarget, setResourceTarget] = useState("");
  const [machineIdDraft, setMachineIdDraft] = useState("");
  const [errors, setErrors] = useState<Errors>({});
  const [showMore, setShowMore] = useState(false);
  const [iconOpen, setIconOpen] = useState(false);
  const [expanded, setExpanded] = useState(false);

  // Lazily fetch runtimes only when user picks local directory on project creation.
  const runtimesQuery = useQuery({
    ...runtimesQueryOptions(api, workspace.id),
    enabled: !project && resourceKind === "local_directory",
  });

  const machines = useMemo(() => {
    const byMachine = new Map<string, { machineId: string; machineName: string; online: boolean }>();
    for (const runtime of runtimesQuery.data?.runtimes ?? []) {
      const existing = byMachine.get(runtime.machineId);
      if (!existing || (runtime.online && !existing.online)) {
        byMachine.set(runtime.machineId, {
          machineId: runtime.machineId,
          machineName: runtime.machineName || runtime.machineId,
          online: runtime.online,
        });
      }
    }
    return [...byMachine.values()].sort((a, b) => Number(b.online) - Number(a.online));
  }, [runtimesQuery.data?.runtimes]);

  const workflowId = workflows?.find(workflow => workflow.id === selectedWorkflowId)?.id ?? defaultWorkflowId;
  const resolvedMachineId = machineIdDraft || machines[0]?.machineId || "local";

  const change = (field: FieldName, value: string) => {
    setDraft(current => ({ ...current, [field]: value }));
    setErrors(current => ({
      ...current,
      [field]: undefined,
      general: undefined,
      ...(field === "start_date" ? { target_date: undefined } : {}),
    }));
  };

  async function submitForm() {
    if (pending || (!project && !workflowId)) return;
    const name = draft.name.trim();
    const invalid: Errors = {};
    if (!name) invalid.name = t("projectNameRequired");
    else if ([...name].length > 80) invalid.name = t("projectNameTooLong");
    if (draft.icon && (utf8.encode(draft.icon).length > 16 ||
      iconSegmenter.segment(draft.icon).containing(0)?.segment !== draft.icon)) {
      invalid.icon = t("projectIconInvalid");
    }
    if (draft.start_date && draft.target_date && draft.target_date < draft.start_date) {
      invalid.target_date = t("projectDateOrder");
    }

    let initialResource: AddProjectResourceInput | undefined;
    if (!props.project && resourceKind !== "none") {
      const trimmedTarget = resourceTarget.trim();
      if (resourceKind === "repository") {
        if (!trimmedTarget || !isValidRepoUrl(trimmedTarget)) {
          invalid.resource = t("projectRepositoryUrlInvalid");
        } else {
          initialResource = {
            kind: "repository",
            label: deriveProjectResourceLabel(trimmedTarget),
            ref: { url: trimmedTarget },
          };
        }
      } else {
        if (!trimmedTarget || !isAbsolutePath(trimmedTarget)) {
          invalid.resource = t("projectInitialResourcePathInvalid");
        } else {
          initialResource = {
            kind: "local_directory",
            label: deriveProjectResourceLabel(trimmedTarget),
            ref: { machineId: resolvedMachineId, path: trimmedTarget },
          };
        }
      }
    }

    setErrors(invalid);
    if (Object.keys(invalid).length) {
      if (!project) {
        if (invalid.icon) setIconOpen(true);
        if (invalid.lead || invalid.start_date || invalid.target_date || invalid.resource) setShowMore(true);
      }
      return;
    }

    const input: UpdateProjectInput = {};
    if (name !== initial.name.trim()) input.name = name;
    if (draft.icon !== initial.icon) input.icon = draft.icon;
    if (draft.description !== initial.description) input.description = draft.description;
    const status = Object.keys(projectStatuses).find(key => key === draft.status) as UpdateProjectInput["status"];
    const priority = Object.keys(projectPriorities).find(key => key === draft.priority) as UpdateProjectInput["priority"];
    if (status && status !== initial.status) input.status = status;
    if (priority && priority !== initial.priority) input.priority = priority;
    if (canChangeLead && draft.lead !== initial.lead && draft.lead !== storedLead) {
      input.lead = draft.lead ? { type: "member", id: draft.lead } : null;
    }
    const nextVisibility: ProjectVisibility = draft.visibility === "private" ? "private" : "workspace";
    const initialVisibility: ProjectVisibility = initial.visibility === "private" ? "private" : "workspace";
    if (canChangeVisibility && nextVisibility !== initialVisibility) {
      (input as UpdateProjectInput & { visibility?: ProjectVisibility }).visibility = nextVisibility;
    }
    if (draft.start_date !== initial.start_date) input.startDate = draft.start_date || null;
    if (draft.target_date !== initial.target_date) input.targetDate = draft.target_date || null;

    try {
      if (!props.project) {
        const createInput: CreateProjectInput = {
          ...input,
          name,
          workflowId,
        };
        await props.onSave(createInput, initialResource);
      } else if (Object.keys(input).length) {
        await props.onSave(input);
      }
      onClose();
    } catch (cause) {
      const field = validationField(cause);
      const target = fields.find(key => key === field) ?? "general";
      if (!project) {
        if (target === "icon") setIconOpen(true);
        if (target === "lead" || target === "start_date" || target === "target_date") setShowMore(true);
      }
      setErrors({ [target]: errorMessage(cause) });
    }
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    void submitForm();
  }

  if (!project) {
    const statusOptions: PropertyOption[] = Object.entries(projectStatuses).map(([id, key]) => ({
      id, label: t(key),
    }));
    const priorityOptions: PropertyOption[] = Object.entries(projectPriorities).map(([id, key]) => ({
      id, label: t(key),
    }));
    const leadOptions: PropertyOption[] = [
      { id: "", label: t("projectUnset") },
      ...members.map(member => ({ id: member.userId, label: member.name })),
    ];
    const workflowOptions: PropertyOption[] = (workflows ?? []).map(workflow => ({
      id: workflow.id,
      label: workflow.isDefault ? t("projectWorkflowDefaultLabel", { name: workflow.name }) : workflow.name,
    }));
    const visibilityOptions: PropertyOption[] = [
      { id: "workspace", label: t("projectVisibilityWorkspaceOption") },
      { id: "private", label: t("projectVisibilityPrivateOption") },
    ];
    const statusKey = (draft.status in projectStatuses ? draft.status : "planned") as keyof typeof projectStatuses;
    const priorityKey = (draft.priority in projectPriorities ? draft.priority : "none") as keyof typeof projectPriorities;
    const selectedWorkflow = (workflows ?? []).find(workflow => workflow.id === workflowId);
    const visibilityDisplay = draft.visibility === "private"
      ? t("projectVisibilityPrivateBadge")
      : t("projectVisibilityWorkspaceShort");
    const hasExtraDetails = Boolean(draft.lead || draft.start_date || draft.target_date || resourceKind !== "none");

    return (
      <Dialog
        title={t("projectCreate")}
        header={<p className="truncate text-caption text-muted">{t("projectCreateBreadcrumb", { workspace: workspace.name })}</p>}
        headerActions={
          <IconButton
            size="sm"
            aria-label={t(expanded ? "projectCreateCollapse" : "projectCreateExpand")}
            aria-pressed={expanded}
            title={t(expanded ? "projectCreateCollapse" : "projectCreateExpand")}
            disabled={pending}
            onClick={() => setExpanded(value => !value)}
          >
            {expanded ? <MinimizeIcon /> : <MaximizeIcon />}
          </IconButton>
        }
        closeLabel={t("close")}
        size={expanded ? "xl" : "lg"}
        busy={pending}
        onClose={onClose}
      >
        <DialogForm
          noValidate
          onSubmit={handleSubmit}
          onKeyDown={event => {
            if (event.nativeEvent.isComposing || event.keyCode === 229) return;
            if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
              event.preventDefault();
              if (!pending && draft.name.trim() && workflowId) void submitForm();
            }
          }}
        >
          <DialogBody>
            <div className={expanded ? "flex min-h-full flex-col gap-3" : "grid gap-3"}>
              <div className={expanded ? "flex flex-1 flex-col gap-2" : "grid gap-2"}>
                <div className="justify-self-start">
                  <IconPicker
                    label={t("projectIcon")}
                    value={draft.icon}
                    customLabel={t("projectIconCustom")}
                    clearLabel={t("projectIconNone")}
                    error={errors.icon}
                    disabled={pending}
                    open={iconOpen}
                    onOpenChange={setIconOpen}
                    onChange={value => change("icon", value)}
                  />
                </div>
                <Field label={t("projectCreateTitle")} hideLabel error={errors.name}>
                  {control => (
                    <Input
                      {...control}
                      autoFocus
                      required
                      disabled={pending}
                      placeholder={t("projectCreateTitle")}
                      className="h-auto! border-0! bg-transparent! px-0! py-0.5! text-title! font-semibold shadow-none! focus:ring-0!"
                      value={draft.name}
                      onChange={event => change("name", event.currentTarget.value)}
                    />
                  )}
                </Field>
                <div className={expanded ? "flex flex-1 flex-col" : undefined}>
                  <Field label={t("projectCreateDescription")} hideLabel error={errors.description}>
                    {control => (
                      <Textarea
                        {...control}
                        disabled={pending}
                        placeholder={t("projectCreateDescription")}
                        className={expanded
                          ? "min-h-48! flex-1 resize-none border-0! bg-transparent! px-0! py-0! shadow-none! focus:ring-0!"
                          : "min-h-20! resize-none border-0! bg-transparent! px-0! py-0! shadow-none! focus:ring-0!"}
                        value={draft.description}
                        onChange={event => change("description", event.currentTarget.value)}
                      />
                    )}
                  </Field>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-1.5 border-t border-divider pt-3">
                <PropertyChip
                  label={t("projectStatus")}
                  value={draft.status}
                  display={t(projectStatuses[statusKey])}
                  decoration={<StatusDot tone={statusDotTones[statusKey]} />}
                  options={statusOptions}
                  disabled={pending}
                  onSelect={value => change("status", value)}
                  search={{ label: t("issuePropertySearch", { property: t("projectStatus") }), empty: t("issuePropertyNoMatches") }}
                />
                <PropertyChip
                  label={t("projectPriority")}
                  value={draft.priority}
                  display={t(projectPriorities[priorityKey])}
                  options={priorityOptions}
                  disabled={pending}
                  onSelect={value => change("priority", value)}
                  search={{ label: t("issuePropertySearch", { property: t("projectPriority") }), empty: t("issuePropertyNoMatches") }}
                />
                <PropertyChip
                  label={t("projectWorkflowLabel")}
                  value={workflowId ?? ""}
                  display={selectedWorkflow?.name ?? ""}
                  options={workflowOptions}
                  disabled={pending || !workflowId}
                  onSelect={setSelectedWorkflowId}
                  search={{ label: t("issuePropertySearch", { property: t("projectWorkflowLabel") }), empty: t("issuePropertyNoMatches") }}
                />
                <PropertyChip
                  label={t("projectVisibilityLabel")}
                  value={draft.visibility}
                  display={visibilityDisplay}
                  options={visibilityOptions}
                  disabled={pending}
                  onSelect={value => change("visibility", value)}
                  search={{ label: t("issuePropertySearch", { property: t("projectVisibilityLabel") }), empty: t("issuePropertyNoMatches") }}
                />
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={pending}
                  aria-label={t("projectMoreProperties")}
                  aria-expanded={showMore}
                  title={t("projectMoreProperties")}
                  onClick={() => setShowMore(value => !value)}
                  className="px-2! text-muted"
                >
                  <MoreHorizontalIcon />
                  {hasExtraDetails && !showMore && <span aria-hidden="true" className="size-1.5 rounded-full bg-action" />}
                </Button>
              </div>

              {showMore && (
                <CompactProjectDetails
                  draft={draft}
                  errors={errors}
                  pending={pending}
                  memberOptions={leadOptions}
                  resourceKind={resourceKind}
                  resourceTarget={resourceTarget}
                  machineId={resolvedMachineId}
                  machines={machines}
                  onChange={change}
                  onResourceKindChange={kind => {
                    setResourceKind(kind);
                    setErrors(current => ({ ...current, resource: undefined, general: undefined }));
                  }}
                  onResourceTargetChange={value => {
                    setResourceTarget(value);
                    setErrors(current => ({ ...current, resource: undefined, general: undefined }));
                  }}
                  onMachineChange={setMachineIdDraft}
                />
              )}
            </div>
          </DialogBody>

          {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
          <DialogFooter>
            <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
            <Button type="submit" loading={pending} disabled={!draft.name.trim() || !workflowId}>
              {t("projectCreateSubmit")}
            </Button>
          </DialogFooter>
        </DialogForm>
      </Dialog>
    );
  }

  const selectProps = (field: FieldName) => ({
    disabled: pending,
    value: draft[field],
    onChange: (event: ChangeEvent<HTMLSelectElement>) => change(field, event.target.value),
  });

  return (
    <Dialog title={t("projectEdit")} busy={pending} onClose={onClose}>
      <DialogForm
        noValidate
        onSubmit={handleSubmit}
        onKeyDown={event => {
          if (event.nativeEvent.isComposing || event.keyCode === 229) return;
          if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
            event.preventDefault();
            if (!pending) void submitForm();
          }
        }}
      >
        <DialogBody>
          <div className="grid gap-4">
            <div className="grid grid-cols-[auto_minmax(0,1fr)] items-end gap-2.5">
              <div className="pb-0.5">
                <IconPicker
                  label={t("projectIcon")}
                  value={draft.icon}
                  customLabel={t("projectIconCustom")}
                  clearLabel={t("projectIconNone")}
                  error={errors.icon}
                  disabled={pending}
                  open={iconOpen}
                  onOpenChange={setIconOpen}
                  onChange={value => change("icon", value)}
                />
              </div>
              <Field label={t("projectName")} error={errors.name}>
                {control => <Input {...control} autoFocus required disabled={pending} value={draft.name}
                  onChange={event => change("name", event.target.value)} />}
              </Field>
            </div>
            <Field label={t("workflowDescription")} error={errors.description}>
              {control => <Textarea {...control} disabled={pending} value={draft.description}
                onChange={event => change("description", event.target.value)} />}
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("projectStatus")} error={errors.status}>
                {control => <Select {...control} {...selectProps("status")}>
                  {project.status === "unknown" && <option value="" disabled>{t("projectUnknownStatus")}</option>}
                  {Object.entries(projectStatuses).map(([value, label]) => (
                    <option key={value} value={value}>{t(label)}</option>
                  ))}
                </Select>}
              </Field>
              <Field label={t("projectPriority")} error={errors.priority}>
                {control => <Select {...control} {...selectProps("priority")}>
                  {project.priority === "unknown" && <option value="" disabled>{t("projectUnknownPriority")}</option>}
                  {Object.entries(projectPriorities).map(([value, label]) => (
                    <option key={value} value={value}>{t(label)}</option>
                  ))}
                </Select>}
              </Field>
            </div>
            {canChangeLead && <Field label={t("projectLead")} error={errors.lead}>
              {control => <Select {...control} {...selectProps("lead")}>
                <option value="">{t("projectUnset")}</option>
                {initial.lead === storedLead && <option value={storedLead}>{projectLeadLabel(project.lead, members, props.membersTruncated)}</option>}
                {members.map(member => <option key={member.userId} value={member.userId}>{member.name}</option>)}
              </Select>}
            </Field>}
            {canChangeVisibility && (
              <Field label={t("projectVisibilityLabel")} error={errors.visibility}>
                {control => (
                  <Select {...control} {...selectProps("visibility")}>
                    <option value="workspace">{t("projectVisibilityWorkspaceOption")}</option>
                    <option value="private">{t("projectVisibilityPrivateOption")}</option>
                  </Select>
                )}
              </Field>
            )}
            <div className="grid gap-4 sm:grid-cols-2">
              {(["start_date", "target_date"] as const).map(field => (
                <Field key={field} label={t(field === "start_date" ? "projectStartDate" : "projectTargetDate")} error={errors[field]}>
                  {control => <Input {...control} type="date" disabled={pending} value={draft[field]}
                    onChange={event => change(field, event.target.value)} />}
                </Field>
              ))}
            </div>
          </div>
        </DialogBody>

        {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={pending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

type CompactProjectDetailsProps = {
  draft: Record<FieldName, string>;
  errors: Errors;
  pending: boolean;
  memberOptions: readonly PropertyOption[];
  resourceKind: ResourceKindOption;
  resourceTarget: string;
  machineId: string;
  machines: readonly { machineId: string; machineName: string; online: boolean }[];
  onChange: (field: FieldName, value: string) => void;
  onResourceKindChange: (kind: ResourceKindOption) => void;
  onResourceTargetChange: (value: string) => void;
  onMachineChange: (value: string) => void;
};

function CompactProjectDetails({
  draft, errors, pending, memberOptions, resourceKind, resourceTarget, machineId, machines,
  onChange, onResourceKindChange, onResourceTargetChange, onMachineChange,
}: CompactProjectDetailsProps) {
  const leadDisplay = memberOptions.find(option => option.id === draft.lead)?.label ?? t("projectUnset");
  return (
    <div className="grid gap-3 rounded-control border border-divider/80 bg-surface-subtle/50 p-3">
      <PropertyPicker
        label={t("projectLead")}
        value={draft.lead}
        display={leadDisplay}
        options={memberOptions}
        error={errors.lead}
        onSelect={value => onChange("lead", value)}
        search={{ label: t("issuePropertySearch", { property: t("projectLead") }), empty: t("issuePropertyNoMatches") }}
        disabled={pending}
      />
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t("projectStartDate")} error={errors.start_date}>
          {control => <Input {...control} type="date" disabled={pending} value={draft.start_date}
            onChange={event => onChange("start_date", event.currentTarget.value)} />}
        </Field>
        <Field label={t("projectTargetDate")} error={errors.target_date}>
          {control => <Input {...control} type="date" disabled={pending} value={draft.target_date}
            onChange={event => onChange("target_date", event.currentTarget.value)} />}
        </Field>
      </div>
      <div className="grid gap-2">
        <span className="text-control font-medium text-ink">{t("projectInitialResourceLabel")}</span>
        <SegmentedControl
          label={t("projectInitialResourceLabel")}
          size="sm"
          value={resourceKind}
          onChange={onResourceKindChange}
          options={[
            { value: "none", label: t("projectInitialResourceNone") },
            { value: "repository", label: t("projectInitialResourceGit") },
            { value: "local_directory", label: t("projectLocalDirectory") },
          ]}
        />
        {resourceKind === "local_directory" && machines.length > 0 && (
          <Field label={t("projectInitialResourceLocalMachine")}>
            {control => (
              <Select {...control} disabled={pending} value={machineId} onChange={event => onMachineChange(event.currentTarget.value)}>
                {machines.map(machine => <option key={machine.machineId} value={machine.machineId}>{machine.machineName}</option>)}
              </Select>
            )}
          </Field>
        )}
        {resourceKind !== "none" && (
          <Field label={t(resourceKind === "repository" ? "projectRepositoryUrl" : "projectDirectoryPath")} error={errors.resource}>
            {control => (
              <Input {...control} spellCheck={false} disabled={pending}
                placeholder={t(resourceKind === "repository" ? "projectInitialResourceUrlPlaceholder" : "projectInitialResourcePathPlaceholder")}
                value={resourceTarget} onChange={event => onResourceTargetChange(event.currentTarget.value)} />
            )}
          </Field>
        )}
      </div>
    </div>
  );
}
