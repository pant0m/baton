import type { CreateProjectInput, Member, Project, UpdateProjectInput } from "@baton/core";
import { Button, Callout, Dialog, Field, Input, Select, Textarea } from "@baton/ui";
import { useState, type ChangeEvent, type FormEvent } from "react";
import { t } from "../i18n";
import { settingsError } from "../settings/settings-controls";
import { projectLeadLabel, projectPriorities, projectPriorityLabel, projectStatuses, projectStatusLabel } from "./project-display";

const fields = ["name", "icon", "description", "status", "priority", "lead", "start_date", "target_date"] as const;
type FieldName = typeof fields[number];
type Errors = Partial<Record<FieldName | "general", string>>;
type FormProps = { members: readonly Member[]; pending: boolean; onClose: () => void } & (
  { project: Project; onSave: (input: UpdateProjectInput) => Promise<unknown> } |
  { project?: undefined; onSave: (input: CreateProjectInput) => Promise<unknown> }
);

// Member IDs come from the API and are UUIDs. A separate value keeps an unsupported or former lead intact.
const storedLead = "stored-lead";

export function ProjectForm(props: FormProps) {
  const { project, members, pending, onClose } = props;
  const [initial] = useState<Record<FieldName, string>>(() => ({
    name: project?.name ?? "",
    icon: project?.icon ?? "",
    description: project?.description ?? "",
    status: project?.status === "unknown" ? "" : project?.status ?? "",
    priority: project?.priority === "unknown" ? "" : project?.priority ?? "",
    lead: !project?.lead ? "" : project.lead.type === "member" && members.some(member => member.userId === project.lead?.id)
      ? project.lead.id : storedLead,
    start_date: project?.startDate ?? "",
    target_date: project?.targetDate ?? "",
  }));
  const [draft, setDraft] = useState(initial);
  const [errors, setErrors] = useState<Errors>({});
  const change = (field: FieldName, value: string) => {
    setDraft({ ...draft, [field]: value });
    setErrors(current => ({ ...current, [field]: undefined, general: undefined,
      ...(field === "start_date" ? { target_date: undefined } : {}) }));
  };

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const name = draft.name.trim();
    const invalid: Errors = {};
    if (!name) invalid.name = t("projectNameRequired");
    if (draft.start_date && draft.target_date && draft.target_date < draft.start_date) {
      invalid.target_date = t("projectDateOrder");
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
    if (draft.lead !== initial.lead && draft.lead !== storedLead) {
      input.lead = draft.lead ? { type: "member", id: draft.lead } : null;
    }
    if (draft.start_date !== initial.start_date) input.startDate = draft.start_date || null;
    if (draft.target_date !== initial.target_date) input.targetDate = draft.target_date || null;

    try {
      if (!props.project) await props.onSave({ ...input, name });
      else if (Object.keys(input).length) await props.onSave(input);
      onClose();
    } catch (cause) {
      const { field, message } = settingsError(cause);
      setErrors({ [fields.find(key => key === field) ?? "general"]: message });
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
          <Field label={t("projectStatus")} error={errors.status}
            hint={project?.status === "unknown" ? projectStatusLabel(project.status) : undefined}>
            {control => <Select {...control} {...selectProps("status")}>
              <option value="" disabled={project?.status !== undefined && project.status !== "unknown"}>
                {t(project ? "projectKeepCurrent" : "projectUnset")}
              </option>
              {Object.entries(projectStatuses).map(([value, label]) => <option key={value} value={value}>{t(label)}</option>)}
            </Select>}
          </Field>
          <Field label={t("projectPriority")} error={errors.priority}
            hint={project?.priority === "unknown" ? projectPriorityLabel(project.priority) : undefined}>
            {control => <Select {...control} {...selectProps("priority")}>
              <option value="" disabled={project?.priority !== undefined && project.priority !== "unknown"}>
                {t(project ? "projectKeepCurrent" : "projectUnset")}
              </option>
              {Object.entries(projectPriorities).map(([value, label]) => <option key={value} value={value}>{t(label)}</option>)}
            </Select>}
          </Field>
        </div>
        <Field label={t("projectLead")} error={errors.lead}>
          {control => <Select {...control} {...selectProps("lead")}>
            <option value="">{t("projectNone")}</option>
            {initial.lead === storedLead && <option value={storedLead}>{projectLeadLabel(project?.lead ?? null, members)}</option>}
            {members.map(member => <option key={member.userId} value={member.userId}>{member.name}</option>)}
          </Select>}
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          {(["start_date", "target_date"] as const).map(field => (
            <Field key={field} label={t(field === "start_date" ? "projectStartDate" : "projectTargetDate")} error={errors[field]}>
              {control => <Input {...control} type="date" disabled={pending} value={draft[field]}
                onChange={event => change(field, event.target.value)} />}
            </Field>
          ))}
        </div>
        {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={pending}>{t(project ? "save" : "projectCreateSubmit")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </div>
      </form>
    </Dialog>
  );
}
