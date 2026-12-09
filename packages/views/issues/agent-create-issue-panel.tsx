import { paths, useDelegateIssueCreationMutation, type Agent, type AgentWorkload, type ProjectListItem } from "@baton/core";
import { Button, Callout, DialogBody, DialogFooter, DialogForm, Field, Select, SwitchModeIcon, Textarea } from "@baton/ui";
import { useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { workloadOptionLabel } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";

export default function AgentCreateIssuePanel({
  agents, workload, projects, fixedProject, initialProjectId, feedback, onClose, onPendingChange, onSwitchToManual,
}: {
  agents?: readonly Agent[];
  workload: ReadonlyMap<string, AgentWorkload>;
  projects: readonly ProjectListItem[];
  fixedProject?: ProjectListItem;
  initialProjectId?: string;
  feedback: ReactNode;
  onClose: () => void;
  onPendingChange: (pending: boolean) => void;
  onSwitchToManual?: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const { push } = useNavigation();
  const delegate = useDelegateIssueCreationMutation(api, id);
  const [pickedAgent, setPickedAgent] = useState<string>();
  const [projectId, setProjectId] = useState(initialProjectId ?? "");
  const [prompt, setPrompt] = useState("");
  const active = agents?.filter(agent => agent.archivedAt === null) ?? [];
  const defaultAgent = active.find(agent => agent.isChiefOfStaff && workload.get(agent.id)?.online) ?? active[0];
  const agentId = pickedAgent ?? defaultAgent?.id ?? "";
  const ready = active.some(agent => agent.id === agentId) && prompt.trim() !== "";

  return <DialogForm onSubmit={event => {
    event.preventDefault();
    if (!ready || delegate.isPending) return;
    onPendingChange(true);
    void delegate.mutateAsync({ agentId, projectId: fixedProject?.id ?? (projectId || undefined), prompt: prompt.trim() })
      .then(({ chatId }) => {
        onClose();
        push(paths.chat(slug, chatId));
      })
      .catch(() => undefined)
      .finally(() => onPendingChange(false));
  }}>
    <DialogBody>
      {feedback}
      <fieldset disabled={delegate.isPending} className="grid min-w-0 gap-3">
        <Field label={t("issueCreateAgent")} hint={agents && !active.length ? t("issueCreateAgentEmpty") : undefined}>
          {control => <Select {...control} value={agentId} disabled={!active.length}
            onChange={event => setPickedAgent(event.currentTarget.value)}>
            {active.map(agent => <option key={agent.id} value={agent.id}>{workloadOptionLabel(agent.name, workload.get(agent.id))}</option>)}
          </Select>}
        </Field>
        <Field label={t("projects")}>
          {control => <Select {...control} value={fixedProject?.id ?? projectId} disabled={Boolean(fixedProject)}
            onChange={event => setProjectId(event.currentTarget.value)}>
            <option value="">{t("issueNoProject")}</option>
            {fixedProject && !projects.some(project => project.id === fixedProject.id) &&
              <option value={fixedProject.id}>{fixedProject.name}</option>}
            {projects.filter(project => !project.archivedAt).map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
          </Select>}
        </Field>
        <Field label={t("issueCreateAgentPrompt")} hint={t("issueCreateAgentProgress")}>
          {control => <Textarea {...control} required rows={5} value={prompt} placeholder={t("issueCreateAgentPlaceholder")}
            onChange={event => setPrompt(event.currentTarget.value)} />}
        </Field>
      </fieldset>
      {delegate.isError && <Callout tone="warning" role="alert">{errorMessage(delegate.error)}</Callout>}
    </DialogBody>
    <DialogFooter>
      <div className="flex w-full flex-wrap items-center justify-between gap-2">
        <Button variant="ghost" size="sm" disabled={delegate.isPending} onClick={onClose}>{t("cancel")}</Button>
        <div className="flex flex-wrap items-center gap-2">
          {onSwitchToManual && (
            <Button variant="secondary" size="sm" disabled={delegate.isPending} onClick={onSwitchToManual}>
              <SwitchModeIcon />
              {t("issueCreateSwitchToManual")}
            </Button>
          )}
          <Button type="submit" disabled={!ready} loading={delegate.isPending}>{t("issueCreateAgentSubmit")}</Button>
        </div>
      </div>
    </DialogFooter>
  </DialogForm>;
}
