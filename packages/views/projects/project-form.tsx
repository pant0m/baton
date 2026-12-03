import {
  runtimesQueryOptions,
  type AddProjectResourceInput, type CreateProjectInput, type Member, type Project,
  type UpdateProjectInput, type Workflow,
} from "@baton/core";
import { Button, Callout, Dialog, Field, Input, SegmentedControl, Select, Textarea } from "@baton/ui";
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
    setDraft({ ...draft, [field]: value });
    setErrors(current => ({ ...current, [field]: undefined, general: undefined,
      ...(field === "start_date" ? { target_date: undefined } : {}) }));
  };

  async function submit(event: FormEvent) {
    event.preventDefault();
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
    if (Object.keys(invalid).length) return;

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
      setErrors({ [fields.find(key => key === field) ?? "general"]: errorMessage(cause) });
    }
  }

  const selectProps = (field: FieldName) => ({
    disabled: pending, value: draft[field], onChange: (event: ChangeEvent<HTMLSelectElement>) => change(field, event.target.value),
  });

  return (
    <Dialog title={t(project ? "projectEdit" : "projectCreate")} busy={pending} onClose={onClose}>
      <form className="grid gap-4" noValidate onSubmit={event => { void submit(event); }}>
        <Field label={t("projectName")} error={errors.name}>
          {control => <Input {...control} autoFocus required disabled={pending} value={draft.name}
            onChange={event => change("name", event.target.value)} />}
        </Field>
        <Field label={t("workflowDescription")} error={errors.description}>
          {control => <Textarea {...control} disabled={pending} value={draft.description}
            onChange={event => change("description", event.target.value)} />}
        </Field>
        <Field label={t("projectIcon")} error={errors.icon}>
          {control => <Input {...control} disabled={pending} value={draft.icon} onChange={event => change("icon", event.target.value)} />}
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("projectStatus")} error={errors.status}>
            {control => <Select {...control} {...selectProps("status")}>
              {project?.status === "unknown" && <option value="" disabled>{t("projectUnknownStatus")}</option>}
              {Object.entries(projectStatuses).map(([value, label]) => (
                <option key={value} value={value}>{t(!project && value === "planned" ? "projectPlannedDefault" : label)}</option>
              ))}
            </Select>}
          </Field>
          <Field label={t("projectPriority")} error={errors.priority}>
            {control => <Select {...control} {...selectProps("priority")}>
              {project?.priority === "unknown" && <option value="" disabled>{t("projectUnknownPriority")}</option>}
              {Object.entries(projectPriorities).map(([value, label]) => (
                <option key={value} value={value}>{t(!project && value === "none" ? "projectPriorityNoneDefault" : label)}</option>
              ))}
            </Select>}
          </Field>
        </div>
        {canChangeLead && <Field label={t("projectLead")} error={errors.lead}>
          {control => <Select {...control} {...selectProps("lead")}>
            <option value="">{t("projectUnset")}</option>
            {initial.lead === storedLead && <option value={storedLead}>{projectLeadLabel(project?.lead ?? null, members, props.membersTruncated)}</option>}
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

        {!project && (
          <div className="grid gap-3.5 border-t border-divider pt-3.5">
            <Field label={t("projectWorkflowLabel")}>
              {control => (
                <Select
                  {...control}
                  disabled={pending || !workflowId}
                  value={workflowId ?? ""}
                  onChange={event => setSelectedWorkflowId(event.currentTarget.value)}
                >
                  {workflows?.map(workflow => (
                    <option key={workflow.id} value={workflow.id}>
                      {workflow.isDefault ? t("projectWorkflowDefaultLabel", { name: workflow.name }) : workflow.name}
                    </option>
                  ))}
                </Select>
              )}
            </Field>

            <div className="grid gap-2">
              <span className="text-control font-medium text-ink">{t("projectInitialResourceLabel")}</span>
              <SegmentedControl
                label={t("projectInitialResourceLabel")}
                size="sm"
                value={resourceKind}
                onChange={next => {
                  setResourceKind(next);
                  setErrors(current => ({ ...current, resource: undefined, general: undefined }));
                }}
                options={[
                  { value: "none", label: t("projectInitialResourceNone") },
                  { value: "repository", label: t("projectInitialResourceGit") },
                  { value: "local_directory", label: t("projectLocalDirectory") },
                ]}
              />
              {resourceKind === "local_directory" && machines.length > 0 && (
                <Field label={t("projectInitialResourceLocalMachine")}>
                  {control => (
                    <Select
                      {...control}
                      disabled={pending}
                      value={resolvedMachineId}
                      onChange={event => setMachineIdDraft(event.currentTarget.value)}
                    >
                      {machines.map(machine => (
                        <option key={machine.machineId} value={machine.machineId}>
                          {machine.machineName}
                        </option>
                      ))}
                      {machines.length === 0 && (
                        <option value="local">{t("projectInitialResourceLocalDefaultMachine")}</option>
                      )}
                    </Select>
                  )}
                </Field>
              )}
              {resourceKind !== "none" && (
                <Field
                  label={t(resourceKind === "repository" ? "projectRepositoryUrl" : "projectDirectoryPath")}
                  error={errors.resource}
                >
                  {control => (
                    <Input
                      {...control}
                      spellCheck={false}
                      disabled={pending}
                      placeholder={t(
                        resourceKind === "repository"
                          ? "projectInitialResourceUrlPlaceholder"
                          : "projectInitialResourcePathPlaceholder",
                      )}
                      value={resourceTarget}
                      onChange={event => {
                        setResourceTarget(event.currentTarget.value);
                        setErrors(current => ({ ...current, resource: undefined, general: undefined }));
                      }}
                    />
                  )}
                </Field>
              )}
            </div>
          </div>
        )}

        {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={pending} disabled={!project && !workflowId}>
            {t(project ? "save" : "projectCreateSubmit")}
          </Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </div>
      </form>
    </Dialog>
  );
}
