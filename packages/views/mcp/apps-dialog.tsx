import { ApiError, refreshMCPServers, type AccountScope, type Apps, type AppRegistration, type WorkspaceApp } from "@baton/core";
import { Button, Callout, ConnectorIcon, ConfirmDialog, Dialog, DialogBody, DialogFooter, Field, Input, Select } from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { catalogDescription } from "./app-catalog-text";
import { MCPForm } from "./mcp-form";

export type AppAction = { kind: "add" | "custom" } | { kind: "connect" | "connectTeam" | "disconnect" | "disconnectTeam" | "machines" | "policy" | "remove"; appId: string };
type AccountPolicy = AccountScope | "both";

const allowsScope = (policy: AccountPolicy, scope: WorkspaceApp["agents"][number]["accountScope"]) =>
  scope !== "unknown" && (policy === "both" || policy === scope);

export default function AppsDialog({ action, apps, onAction, onClose }: {
  action: AppAction; apps: Apps; onAction: (next: AppAction) => void; onClose: () => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const scope = { workspaceId };
  const client = useQueryClient();
  const nav = useNavigation();
  const app = "appId" in action ? apps.apps.find(item => item.id === action.appId) : undefined;
  const [shared, setShared] = useState(app?.allowSharedMachines ?? false);
  const [policy, setPolicy] = useState(app?.allowedAccounts ?? "team");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  async function save(write: () => Promise<unknown>) {
    if (pending) return;
    setPending(true); setError(undefined);
    try {
      await write();
      await refreshMCPServers(client, workspaceId, { edited: true });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setPending(false);
    }
  }
  const footer = (label: string, submit: () => void) => <DialogFooter>
    <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
    <Button loading={pending} disabled={pending} onClick={submit}>{label}</Button>
  </DialogFooter>;
  const feedback = error && <Callout tone="warning" role="alert">{error}</Callout>;
  if (action.kind === "custom") return <MCPForm remoteOnly onClose={onClose} save={async submission => {
    if (submission.kind === "create") await api.createMCPServer(submission.input);
    await refreshMCPServers(client, workspaceId);
  }} />;
  if (action.kind === "add") return <AppCatalog apps={apps} onCustom={() => onAction({ kind: "custom" })} onClose={onClose} />;
  if (!app) return null;
  if (action.kind === "disconnect" || action.kind === "disconnectTeam" || action.kind === "remove") {
    const label = t(action.kind === "remove" ? "appRemove" : action.kind === "disconnectTeam" ? "appDisconnectTeam" : "appDisconnectPersonal");
    const affected = app.agents.filter(a => action.kind === "remove" || a.accountScope === (action.kind === "disconnect" ? "personal" : "team"));
    return <ConfirmDialog title={label} cancelLabel={t("cancel")} pending={pending} error={error} onClose={onClose}
      onConfirm={() => void save(() => action.kind === "remove" ? api.deleteMCPServer(app.id)
        : action.kind === "disconnectTeam" ? api.disconnectMCPOAuth(app.id, scope) : api.disconnectPersonalApp(app.id, scope))}>
      <AffectedAgents app={app} agents={affected} />
      {action.kind === "remove" && app.oauthEnabled && <p className="text-control">{t("appRemoveConnections")}</p>}
    </ConfirmDialog>;
  }
  if (action.kind === "policy") {
    const stopping = policy === "unknown" ? [] : app.agents.filter(agent => !allowsScope(policy, agent.accountScope));
    return <Dialog title={t("appPolicyTitle")} onClose={onClose} busy={pending}>
      <DialogBody><div className="grid gap-3">
        <Field label={t("appAccountPolicy")}>{control => <Select {...control} value={policy} onChange={e => {
          const value = e.target.value;
          if (value === "team" || value === "personal" || value === "both") setPolicy(value);
        }}>
          <option value="team">{t("appScopeTeam")}</option><option value="personal">{t("appScopePersonal")}</option><option value="both">{t("appScopeBoth")}</option>
        </Select>}</Field>
        {stopping.length > 0 && <div className="grid gap-2">
          <p className="text-control">{t("appPolicyAffected")}</p>
          <ul className="list-inside list-disc">{stopping.map(agent => <li key={agent.id}>{agent.name}</li>)}</ul>
        </div>}
        {feedback}
      </div></DialogBody>
      {footer(t(stopping.length ? "appPolicyConfirm" : "save"), () => {
        if (policy !== "unknown") void save(() => api.updateMCPServer(app.id, { allowedAccounts: policy }));
      })}
    </Dialog>;
  }
  const team = action.kind === "connectTeam";
  const label = t(action.kind === "machines" ? "appMachineSetting" : team ? "appConnectTeam" : "appConnectPersonal");
  return <Dialog title={label} onClose={onClose} busy={pending}>
    <DialogBody><div className="grid gap-3"><strong>{app.name}</strong>
      {!team && <fieldset className="grid gap-2">
        <legend className="mb-2 text-control font-medium">{t("appMachineSetting")}</legend>
        {[false, true].map(value => <label key={String(value)} className="flex items-start gap-2 text-control">
          <input type="radio" name="machine" className="mt-1 accent-action" required checked={shared === value} onChange={() => setShared(value)} />
          {t(value ? "appSharedMachines" : "appOwnMachines")}
        </label>)}
        <p className="text-caption text-muted">{t(shared ? "appSharedConsequence" : "appOwnConsequence")}</p>
      </fieldset>}{feedback}
    </div></DialogBody>
    {footer(action.kind === "machines" ? t("save") : label, () => void save(async () => {
      if (action.kind === "machines") await api.setPersonalAppMachine(app.id, shared, scope);
      else {
        const start = team ? await api.startTeamApp(app.id, scope) : await api.startPersonalApp(app.id, shared, scope);
        nav.redirectExternal(start.authorizeUrl);
      }
    }))}
  </Dialog>;
}

// The catalog stays open so an administrator can add several apps in a row.
function AppCatalog({ apps, onCustom, onClose }: { apps: Apps; onCustom: () => void; onClose: () => void }) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const client = useQueryClient();
  const [installing, setInstalling] = useState<string>();
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [manual, setManual] = useState<string>();
  const [headerValues, setHeaderValues] = useState<Record<string, string>>({});
  const [registration, setRegistration] = useState<AppRegistration>({});
  async function install(entry: Apps["catalog"][number]) {
    if (installing) return;
    setInstalling(entry.id);
    setErrors(current => Object.fromEntries(Object.entries(current).filter(([id]) => id !== entry.id)));
    try {
      const input = entry.auth === "key" ? { header_value: headerValues[entry.id] } : manual === entry.id ? registration : {};
      await api.addCatalogApp(entry.id, input, { workspaceId });
      if (manual === entry.id) setManual(undefined);
      await refreshMCPServers(client, workspaceId, { edited: true });
    } catch (cause) {
      if (entry.auth === "oauth" && manual !== entry.id && cause instanceof ApiError && cause.code === "validation") {
        setRegistration({});
        setManual(entry.id);
      }
      setErrors(current => ({ ...current, [entry.id]: errorMessage(cause) }));
    } finally {
      setInstalling(undefined);
    }
  }
  const pending = installing !== undefined;
  return <Dialog title={t("appAdd")} onClose={onClose} busy={pending} closeLabel={t("close")}>
    <DialogBody><div className="grid gap-4">
      <Button variant="secondary" className="justify-self-start" disabled={pending} onClick={onCustom}>{t("appCustom")}</Button>
      {apps.catalog.map(entry => {
        const installed = apps.apps.some(item => item.catalogId === entry.id);
        return <div key={entry.id} role="group" aria-label={entry.name} className="grid gap-2">
          <div className="flex items-center gap-2"><ConnectorIcon /><strong>{entry.name}</strong></div><p className="text-control text-muted">{catalogDescription(entry.id, entry.description)}</p>
          {entry.auth === "key" && !installed && entry.key_header && <Field label={t("appKeyHeader", { name: entry.key_header })}>
            {control => <Input {...control} type="password" autoComplete="new-password" value={headerValues[entry.id] ?? ""}
              onChange={e => setHeaderValues({ ...headerValues, [entry.id]: e.target.value })} />}
          </Field>}
          {manual === entry.id && !installed && <div className="grid gap-2">
            <Field label={t("mcpOAuthClientId")}>{control => <Input {...control} value={registration.client_id ?? ""} onChange={e => setRegistration({ ...registration, client_id: e.target.value })} />}</Field>
            <Field label={t("mcpOAuthClientSecret")}>{control => <Input {...control} type="password" autoComplete="new-password" value={registration.client_secret ?? ""} onChange={e => setRegistration({ ...registration, client_secret: e.target.value })} />}</Field>
            <Field label={t("mcpOAuthAuthUrl")}>{control => <Input {...control} value={registration.auth_url ?? ""} onChange={e => setRegistration({ ...registration, auth_url: e.target.value })} />}</Field>
            <Field label={t("mcpOAuthTokenUrl")}>{control => <Input {...control} value={registration.token_url ?? ""} onChange={e => setRegistration({ ...registration, token_url: e.target.value })} />}</Field>
          </div>}
          {errors[entry.id] && <Callout tone="warning" role="alert">{errors[entry.id]}</Callout>}
          <Button size="sm" variant="secondary" className="justify-self-start" loading={installing === entry.id}
            disabled={installed || pending || entry.auth === "unknown" || (entry.auth === "key" && !headerValues[entry.id]?.trim())}
            onClick={() => void install(entry)}>{t(installed ? "appAdded" : "appInstall")}</Button>
        </div>;
      })}
    </div></DialogBody>
  </Dialog>;
}

function AffectedAgents({ app, agents }: { app: WorkspaceApp; agents: WorkspaceApp["agents"] }) {
  return <div className="grid gap-2"><strong>{app.name}</strong>
    <p className="text-control text-muted">{t(agents.length ? "appAffected" : "appUnaffected")}</p>
    {agents.length > 0 && <ul className="list-inside list-disc">{agents.map(agent => <li key={agent.id}>{agent.name}</li>)}</ul>}
  </div>;
}
