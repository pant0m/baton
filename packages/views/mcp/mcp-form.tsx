import type {
  AgentPrivateMCPServer,
  CreateAgentPrivateMCPInput,
  MCPOAuthConfigInput,
  MCPServer,
  MCPTransport,
  UpdateAgentPrivateMCPInput,
} from "@baton/core";
import { Button, Callout, Checkbox, Dialog, Field, Input, Select, Textarea } from "@baton/ui";
import { useRef, useState, type FormEvent } from "react";
import { AgentEnvFields, type EnvRow } from "../shared/agent-env-fields";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";

function parseTransport(value: string | undefined): MCPTransport {
  if (value === "http" || value === "sse") return value;
  return "stdio";
}

function configuredKeys(server: MCPServer | AgentPrivateMCPServer | undefined, transport: MCPTransport): EnvRow[] {
  if (!server || server.transport !== transport) return [];
  const keys = transport === "stdio" ? server.envKeys : server.headerKeys;
  return keys.map(key => ({ id: `existing:${key}`, key, existing: true }));
}

function isWorkspaceMCPServer(server: MCPServer | AgentPrivateMCPServer | undefined): server is MCPServer {
  return Boolean(server && "oauthEnabled" in server);
}

type MCPSave =
  | { kind: "create"; input: CreateAgentPrivateMCPInput }
  | { kind: "edit"; id: string; input: UpdateAgentPrivateMCPInput };

export function MCPForm({ server: initialServer, isPrivate = false, remoteOnly = false, save, onClose }: {
  server?: MCPServer | AgentPrivateMCPServer;
  isPrivate?: boolean;
  remoteOnly?: boolean;
  save: (submission: MCPSave) => Promise<unknown>;
  onClose: () => void;
}) {
  const [server] = useState(initialServer);
  const initialWorkspaceServer = isWorkspaceMCPServer(server) ? server : undefined;
  const [transport, setTransport] = useState<MCPTransport>(remoteOnly ? "http" : parseTransport(server?.transport));
  const [args, setArgs] = useState<{ id: number; value: string }[]>([]);
  const [replaceArgs, setReplaceArgs] = useState(false);
  const [replaceCwd, setReplaceCwd] = useState(false);
  const [rows, setRows] = useState(() => configuredKeys(server, transport));

  const [oauthEnabled, setOauthEnabled] = useState(Boolean(initialWorkspaceServer?.oauthEnabled));
  const [oauthClientId, setOauthClientId] = useState(initialWorkspaceServer?.oauthClientId ?? "");
  const [oauthClientSecret, setOauthClientSecret] = useState("");
  const [oauthAuthUrl, setOauthAuthUrl] = useState(initialWorkspaceServer?.oauthAuthUrl ?? "");
  const [oauthTokenUrl, setOauthTokenUrl] = useState(initialWorkspaceServer?.oauthTokenUrl ?? "");
  const [oauthScopes, setOauthScopes] = useState(initialWorkspaceServer?.oauthScopes ?? "");
  const [allowedAccounts, setAllowedAccounts] = useState<"team" | "personal" | "both">("team");

  const nextId = useRef(0);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const keepsTransport = server?.transport === transport;
  const isRemote = transport === "http" || transport === "sse";
  const supportsOAuth = !isPrivate && isRemote;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    setError(undefined);
    const form = new FormData(event.currentTarget);
    const command = String(form.get("command") ?? "");
    const url = String(form.get("url") ?? "").trim();
    const keys = rows.map(row => row.key.trim());
    const keyPattern = isRemote ? /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/u : /^[A-Za-z_][A-Za-z0-9_]*$/u;
    if (keys.some(key => !keyPattern.test(key))) {
      setError(t(isRemote ? "mcpHeaderInvalid" : "agentEnvKeyInvalid"));
      return;
    }
    if (new Set(keys.map(key => isRemote ? key.toLowerCase() : key)).size !== keys.length) {
      setError(t(isRemote ? "mcpHeaderDuplicate" : "agentEnvKeyDuplicate"));
      return;
    }

    let oauthPatch: MCPOAuthConfigInput | undefined;
    if (supportsOAuth) {
      const trimmedClientId = oauthClientId.trim();
      const trimmedClientSecret = oauthClientSecret.trim();
      const trimmedAuthUrl = oauthAuthUrl.trim();
      const trimmedTokenUrl = oauthTokenUrl.trim();
      const trimmedScopes = oauthScopes.trim();

      if (oauthEnabled && (!trimmedClientId || !trimmedAuthUrl || !trimmedTokenUrl)) {
        setError(t("mcpOAuthValidationRequired"));
        return;
      }

      const wasEnabled = Boolean(initialWorkspaceServer?.oauthEnabled);
      if (server) {
        if (!oauthEnabled && wasEnabled) {
          oauthPatch = { enabled: false, client_id: "", auth_url: "", token_url: "" };
        } else if (oauthEnabled) {
          const changed = !wasEnabled
            || trimmedClientId !== (initialWorkspaceServer?.oauthClientId ?? "")
            || Boolean(trimmedClientSecret)
            || trimmedAuthUrl !== (initialWorkspaceServer?.oauthAuthUrl ?? "")
            || trimmedTokenUrl !== (initialWorkspaceServer?.oauthTokenUrl ?? "")
            || trimmedScopes !== (initialWorkspaceServer?.oauthScopes ?? "");
          if (changed) {
            oauthPatch = {
              enabled: true,
              client_id: trimmedClientId,
              ...(trimmedClientSecret ? { client_secret: trimmedClientSecret } : {}),
              auth_url: trimmedAuthUrl,
              token_url: trimmedTokenUrl,
              scopes: trimmedScopes,
            };
          }
        }
      } else if (oauthEnabled) {
        oauthPatch = {
          enabled: true,
          client_id: trimmedClientId,
          ...(trimmedClientSecret ? { client_secret: trimmedClientSecret } : {}),
          auth_url: trimmedAuthUrl,
          token_url: trimmedTokenUrl,
          ...(trimmedScopes ? { scopes: trimmedScopes } : {}),
        };
      }
    }

    const patch = Object.fromEntries(rows.flatMap((row, index) =>
      row.value === undefined ? [] : [[keys[index], row.value] as const]));
    const values = Object.keys(patch).length ? patch : undefined;
    const initialEnabled = server && "enabled" in server ? server.enabled : true;
    const fields = {
      name: String(form.get("name")).trim(),
      description: String(form.get("description")),
      ...(isPrivate && { enabled: form.has("enabled") }),
    };
    const stdio = {
      args: !keepsTransport || replaceArgs ? args.map(arg => arg.value) : undefined,
      cwd: !keepsTransport || replaceCwd ? String(form.get("cwd") ?? "") : undefined,
      env: values,
    };
    setPending(true);
    try {
      if (server) {
        await save({ kind: "edit", id: server.id, input: {
          name: fields.name !== server.name ? fields.name : undefined,
          description: fields.description !== server.description.replace(/\r\n?/g, "\n") ? fields.description : undefined,
          enabled: fields.enabled !== initialEnabled ? fields.enabled : undefined,
          transport: !keepsTransport ? transport : undefined,
          ...(isRemote
            ? { url: url || undefined, headers: values, ...(oauthPatch ? { oauth: oauthPatch } : {}) }
            : { command: command || undefined, ...stdio }),
        } });
      } else {
        // Personal accounts need OAuth, so an app without it is always team-only.
        const accounts = remoteOnly ? { allowedAccounts: oauthEnabled ? allowedAccounts : "team" as const } : {};
        await save({ kind: "create", input: transport === "http"
          ? { ...fields, ...accounts, transport: "http", url, headers: values, ...(oauthPatch ? { oauth: oauthPatch } : {}) }
          : transport === "sse"
            ? { ...fields, ...accounts, transport: "sse", url, headers: values, ...(oauthPatch ? { oauth: oauthPatch } : {}) }
            : { ...fields, transport: "stdio", command, ...stdio } });
      }
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog title={t(server ? "mcpEdit" : remoteOnly ? "appCustom" : "mcpCreate")} busy={pending} onClose={onClose}>
      <form onSubmit={event => { void submit(event); }}>
        <fieldset disabled={pending} className="grid min-w-0 gap-4">
          <Field label={t("mcpName")} hint={t("mcpNameHint")}>
            {control => <Input {...control} name="name" required autoFocus defaultValue={server?.name} pattern="[A-Za-z0-9_\-]{1,64}" />}
          </Field>
          <Field label={t("agentDescription")}>
            {control => <Textarea {...control} name="description" defaultValue={server?.description} />}
          </Field>
          <Field label={t("mcpTransport")}>
            {control => <Select {...control} value={transport} onChange={event => {
              const next = parseTransport(event.target.value);
              setTransport(next);
              setRows(configuredKeys(server, next));
              setArgs([]);
              setReplaceArgs(false);
              setReplaceCwd(false);
            }}>
              {!remoteOnly && <option value="stdio">stdio</option>}
              <option value="http">http</option>
              <option value="sse">sse</option>
            </Select>}
          </Field>
          {server && !keepsTransport && <Callout tone="warning">{t("mcpTransportWarning")}</Callout>}
          {transport === "stdio" ? <>
            <Field label={t("mcpCommand")} hint={keepsTransport ? t("mcpKeepStored") : undefined}>
              {control => <Input {...control} key="command" name="command" type="password" autoComplete="new-password" required={!keepsTransport} />}
            </Field>
            <fieldset className="grid min-w-0 gap-3">
              <legend className="font-medium">{t("mcpArgs")}</legend>
              {keepsTransport && <label className="flex items-center gap-2">
                <Checkbox checked={replaceArgs} onChange={event => setReplaceArgs(event.target.checked)} />{t("mcpReplaceArgs")}
              </label>}
              {(!keepsTransport || replaceArgs) && <>
                {args.map((arg, index) => (
                  <div key={arg.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
                    <Field label={t("agentArgNumber", { number: index + 1 })}>
                      {control => <Input {...control} value={arg.value} type="password" autoComplete="new-password" spellCheck={false}
                        onChange={event => setArgs(args.map(item => item.id === arg.id ? { ...item, value: event.target.value } : item))} />}
                    </Field>
                    <Button variant="ghost" aria-label={t("agentArgRemoveNumber", { number: index + 1 })}
                      onClick={() => setArgs(args.filter(item => item.id !== arg.id))}>{t("remove")}</Button>
                  </div>
                ))}
                <Button variant="ghost" className="justify-self-start" disabled={args.length >= 64}
                  onClick={() => setArgs([...args, { id: nextId.current++, value: "" }])}>{t("agentArgAdd")}</Button>
              </>}
            </fieldset>
            {keepsTransport && <label className="flex items-center gap-2">
              <Checkbox checked={replaceCwd} onChange={event => setReplaceCwd(event.target.checked)} />{t("mcpReplaceCwd")}
            </label>}
            {(!keepsTransport || replaceCwd) && <Field label={t("mcpCwd")}>
              {control => <Input {...control} name="cwd" autoComplete="off" spellCheck={false} />}
            </Field>}
          </> : (
            <Field label={t("mcpUrl")} hint={keepsTransport ? t("mcpKeepStored") : undefined}>
              {control => remoteOnly
                ? <Input {...control} key="url" name="url" type="url" autoComplete="off" spellCheck={false} required={!keepsTransport} />
                : <Input {...control} key="url" name="url" type="password" autoComplete="new-password" required={!keepsTransport} />}
            </Field>
          )}
          <AgentEnvFields rows={rows} change={setRows} headers={isRemote}
            add={() => setRows([...rows, { id: `new:${nextId.current++}`, key: "", existing: false, value: "" }])} />
          {supportsOAuth && (
            <fieldset className="grid min-w-0 gap-3 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
              <legend className="px-1 text-caption font-semibold text-ink">{t("mcpOAuthSectionTitle")}</legend>
              <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
                <Checkbox
                  checked={oauthEnabled}
                  onChange={event => {
                    setOauthEnabled(event.currentTarget.checked);
                    setError(undefined);
                  }}
                />
                <span>{t("mcpOAuthEnable")}</span>
              </label>
              {oauthEnabled && (
                <div className="grid gap-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t("mcpOAuthClientId")}>
                      {control => (
                        <Input
                          {...control}
                          required
                          spellCheck={false}
                          autoComplete="off"
                          value={oauthClientId}
                          onChange={event => setOauthClientId(event.currentTarget.value)}
                        />
                      )}
                    </Field>
                    <Field
                      label={t("mcpOAuthClientSecret")}
                      hint={initialWorkspaceServer?.oauthEnabled ? t("mcpKeepStored") : undefined}
                    >
                      {control => (
                        <Input
                          {...control}
                          type="password"
                          autoComplete="new-password"
                          spellCheck={false}
                          value={oauthClientSecret}
                          onChange={event => setOauthClientSecret(event.currentTarget.value)}
                        />
                      )}
                    </Field>
                  </div>
                  <Field label={t("mcpOAuthAuthUrl")}>
                    {control => (
                      <Input
                        {...control}
                        required
                        spellCheck={false}
                        autoComplete="off"
                        value={oauthAuthUrl}
                        onChange={event => setOauthAuthUrl(event.currentTarget.value)}
                      />
                    )}
                  </Field>
                  <Field label={t("mcpOAuthTokenUrl")}>
                    {control => (
                      <Input
                        {...control}
                        required
                        spellCheck={false}
                        autoComplete="off"
                        value={oauthTokenUrl}
                        onChange={event => setOauthTokenUrl(event.currentTarget.value)}
                      />
                    )}
                  </Field>
                  <Field label={t("mcpOAuthScopes")}>
                    {control => (
                      <Input
                        {...control}
                        spellCheck={false}
                        autoComplete="off"
                        value={oauthScopes}
                        onChange={event => setOauthScopes(event.currentTarget.value)}
                      />
                    )}
                  </Field>
                </div>
              )}
            </fieldset>
          )}
          {remoteOnly && !server && oauthEnabled && <Field label={t("appAccountPolicy")}>
            {control => <Select {...control} value={allowedAccounts} onChange={event => {
              const value = event.target.value;
              if (value === "team" || value === "personal" || value === "both") setAllowedAccounts(value);
            }}>
              <option value="team">{t("appScopeTeam")}</option>
              <option value="personal">{t("appScopePersonal")}</option>
              <option value="both">{t("appScopeBoth")}</option>
            </Select>}
          </Field>}
          {isPrivate && <label className="flex items-center gap-2">
            <Checkbox name="enabled" defaultChecked={server && "enabled" in server ? server.enabled : true} />
            {t("bindingEnabled")}
          </label>}
          {error && <Callout tone="warning" role="alert">{error}</Callout>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" loading={pending}>{t("save")}</Button>
            <Button variant="ghost" onClick={onClose}>{t("cancel")}</Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  );
}
