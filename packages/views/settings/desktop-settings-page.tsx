"use client";

import { Badge, Button, Callout, Checkbox, Field, Input, StatusDot, Switch, type BadgeTone } from "@baton/ui";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import {
  useDesktopBridge,
  useDesktopState,
  type DesktopBridge,
  type DesktopDaemonState,
  type DesktopState,
  type DesktopUpdateState,
} from "../platform/desktop-bridge";
import { errorMessage } from "../shared/error-message";
import { SavedStatus, SettingsCard } from "./settings-controls";

function isValidServerUrl(value: string): boolean {
  if (!/^https?:\/\//iu.test(value)) return false;
  try {
    const parsed = new URL(value);
    return (parsed.protocol === "http:" || parsed.protocol === "https:") && Boolean(parsed.host);
  } catch {
    return false;
  }
}

function updateBadgeProps(update: DesktopUpdateState): { tone: BadgeTone; label: string } {
  const latestVersion = update.latestVersion ?? "";
  const percent = Math.max(0, Math.min(100, Math.round(update.downloadPercent ?? 0)));
  switch (update.status) {
    case "idle":
    case "not_available":
      return { tone: "success", label: t("desktopUpdateLatest") };
    case "checking":
      return { tone: "info", label: t("desktopUpdateChecking") };
    case "available":
      return { tone: "info", label: t("desktopUpdateAvailable", { latestVersion }) };
    case "downloading":
      return { tone: "info", label: t("desktopUpdateDownloading", { latestVersion, percent }) };
    case "downloaded":
      return { tone: "success", label: t("desktopUpdateDownloaded", { latestVersion }) };
    case "dev_mode":
      return { tone: "neutral", label: t("desktopUpdateDevMode") };
    case "error":
      return { tone: "warning", label: t("desktopUpdateError") };
  }
}

function DaemonStatusBadge({ daemon }: { daemon: DesktopDaemonState }) {
  switch (daemon.status) {
    case "running":
      return (
        <Badge tone="success">
          <StatusDot tone="online" />
          {daemon.pid !== null ? t("desktopDaemonRunningPid", { pid: daemon.pid }) : t("desktopDaemonRunning")}
        </Badge>
      );
    case "starting":
      return (
        <Badge tone="info">
          <StatusDot tone="busy" pulse />
          {t("desktopDaemonStarting")}
        </Badge>
      );
    case "waiting_auth":
      return (
        <Badge tone="neutral">
          <StatusDot tone="offline" />
          {t("desktopDaemonWaitingAuth")}
        </Badge>
      );
    case "stopped":
      return (
        <Badge tone="neutral">
          <StatusDot tone="offline" />
          {t("desktopDaemonStopped")}
        </Badge>
      );
    case "error":
      return (
        <Badge tone="warning">
          <StatusDot tone="offline" />
          {t("desktopDaemonError")}
        </Badge>
      );
  }
}

export function DesktopSettingsPage() {
  const bridge = useDesktopBridge();
  const subscribedState = useDesktopState(bridge);
  const [latestAction, setLatestAction] = useState<{ base: DesktopState | null; value: DesktopState } | null>(null);
  const state = latestAction && latestAction.base === subscribedState ? latestAction.value : subscribedState;

  if (!bridge || state === null) {
    return (
      <section className="grid gap-6">
        <header className="grid gap-2">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsDesktop")}</h1>
          <p className="text-muted">{t("settingsDesktopIntro")}</p>
        </header>
        <p role="status" className="text-caption text-muted">{t("loading")}</p>
      </section>
    );
  }

  const applyState = async (run: () => Promise<DesktopState>) => {
    const base = subscribedState;
    const next = await run();
    setLatestAction({ base, value: next });
    return next;
  };

  return (
    <section className="grid gap-6">
      <header className="grid gap-2">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsDesktop")}</h1>
        <p className="text-muted">{t("settingsDesktopIntro")}</p>
      </header>
      <UpdateSettingsCard bridge={bridge} state={state} applyState={applyState} />
      <NotificationSettingsCard bridge={bridge} state={state} applyState={applyState} />
      <DaemonSettingsCard bridge={bridge} state={state} applyState={applyState} />
      <ServerSettingsCard bridge={bridge} state={state} applyState={applyState} />
    </section>
  );
}

function UpdateSettingsCard({ bridge, state, applyState }: {
  bridge: DesktopBridge;
  state: DesktopState;
  applyState: (run: () => Promise<DesktopState>) => Promise<DesktopState>;
}) {
  const [checking, setChecking] = useState(false);
  const [downloading, setDownloading] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [actionError, setActionError] = useState<string>();

  const { update, daemon } = state;
  const badge = updateBadgeProps(update);
  const isManualUpdate = Boolean(update.manualDownloadRequired);
  const manualReleaseUrl = update.releaseUrl ?? null;
  const downloadPercent = Math.max(0, Math.min(100, Math.round(update.downloadPercent ?? 0)));
  const isChecking = checking || update.status === "checking";
  const isDownloading = downloading || update.status === "downloading";

  async function handleCheckUpdates() {
    setChecking(true);
    setActionError(undefined);
    try {
      await applyState(() => bridge.checkForUpdates());
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setChecking(false);
    }
  }

  async function handleDownloadUpdate() {
    setDownloading(true);
    setActionError(undefined);
    try {
      await applyState(() => bridge.downloadUpdate());
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setDownloading(false);
    }
  }

  async function handleOpenReleasePage() {
    if (!manualReleaseUrl) return;
    setActionError(undefined);
    try {
      await bridge.openPath(manualReleaseUrl);
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  async function handleInstallUpdate() {
    setInstalling(true);
    setActionError(undefined);
    try {
      await bridge.quitAndInstallUpdate();
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setInstalling(false);
    }
  }

  async function handleToggleAutoUpdate(checked: boolean) {
    setActionError(undefined);
    try {
      await applyState(() => bridge.updateConfig({ autoUpdateApp: checked }));
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  return (
    <SettingsCard
      title={t("desktopUpdateTitle")}
      description={t("desktopUpdateIntro")}
      footer={
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="secondary"
            size="sm"
            loading={isChecking}
            disabled={isDownloading}
            onClick={() => { void handleCheckUpdates(); }}
          >
            {t("desktopCheckUpdate")}
          </Button>
          {update.status === "available" && (
            <Button
              type="button"
              size="sm"
              loading={downloading}
              onClick={() => { void handleDownloadUpdate(); }}
            >
              {t(isManualUpdate ? "desktopManualUpdateAction" : "desktopDownloadUpdate")}
            </Button>
          )}
          {update.status === "error" && isManualUpdate && manualReleaseUrl && (
            <Button
              type="button"
              size="sm"
              onClick={() => { void handleOpenReleasePage(); }}
            >
              {t("desktopManualUpdateAction")}
            </Button>
          )}
          {update.status === "downloaded" && !isManualUpdate && (
            <Button
              type="button"
              size="sm"
              loading={installing}
              onClick={() => { void handleInstallUpdate(); }}
            >
              {t("desktopInstallUpdate")}
            </Button>
          )}
        </div>
      }
    >
      <div className="flex flex-wrap items-center gap-2.5">
        <code className="rounded-control bg-surface-subtle px-2 py-0.5 font-mono text-caption text-ink ring-1 ring-divider ring-inset">
          v{update.currentVersion}
        </code>
        <code className="rounded-control bg-surface-subtle px-2 py-0.5 font-mono text-caption text-muted ring-1 ring-divider ring-inset">
          {state.platform}/{state.arch}
        </code>
        <Badge tone={badge.tone}>{badge.label}</Badge>
      </div>
      {isManualUpdate && update.status !== "dev_mode" && (
        <Callout tone="info" role="status">{t("desktopManualUpdateNotice")}</Callout>
      )}
      {update.status === "downloading" && (
        <div
          role="progressbar"
          aria-label={t("desktopUpdateTitle")}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={downloadPercent}
          className="h-2 overflow-hidden rounded-full bg-surface-subtle"
        >
          <div
            className="h-full w-full origin-left rounded-full bg-action transition-transform duration-(--duration-sheet) ease-(--ease-out-quart) motion-reduce:transition-none"
            style={{ transform: `scaleX(${Math.max(0, Math.min(1, (downloadPercent ?? 0) / 100))})` }}
          />
        </div>
      )}
      {update.status === "downloaded" && daemon.status === "running" && (
        <p className="text-caption text-muted">{t("desktopInstallDaemonNote")}</p>
      )}
      {update.status === "error" && update.error && (
        <Callout tone="warning" role="alert">{update.error}</Callout>
      )}
      {actionError && <Callout tone="warning" role="alert">{actionError}</Callout>}
      <label className="inline-flex cursor-pointer items-center gap-2 text-control text-ink">
        <Checkbox
          checked={state.autoUpdateApp}
          onChange={event => { void handleToggleAutoUpdate(event.currentTarget.checked); }}
        />
        <span>{t(isManualUpdate ? "desktopAutoCheckLabel" : "desktopAutoUpdateLabel")}</span>
      </label>
    </SettingsCard>
  );
}

function NotificationSettingsCard({ bridge, state, applyState }: {
  bridge: DesktopBridge;
  state: DesktopState;
  applyState: (run: () => Promise<DesktopState>) => Promise<DesktopState>;
}) {
  const [sendingTest, setSendingTest] = useState(false);
  const [testSent, setTestSent] = useState(false);
  const [actionError, setActionError] = useState<string>();

  async function handleToggleNotifications(checked: boolean) {
    setActionError(undefined);
    setTestSent(false);
    try {
      await applyState(() => bridge.updateConfig({ notificationsEnabled: checked }));
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  async function handleSendTestNotification() {
    setSendingTest(true);
    setActionError(undefined);
    setTestSent(false);
    try {
      const delivered = await bridge.notify({
        title: t("desktopTestNotificationTitle"),
        body: t("desktopTestNotificationBody"),
        force: true,
      });
      if (!delivered) {
        setActionError(t("desktopTestNotificationUnsupported"));
      } else {
        setTestSent(true);
      }
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setSendingTest(false);
    }
  }

  return (
    <SettingsCard
      title={t("desktopNotificationsTitle")}
      description={t("desktopNotificationsIntro")}
      footer={
        <>
          <span role="status" className="text-caption text-success-ink">
            {testSent ? t("desktopTestNotificationSent") : ""}
          </span>
          <div className="ml-auto flex flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="secondary"
              size="sm"
              loading={sendingTest}
              onClick={() => { void handleSendTestNotification(); }}
            >
              {t("desktopTestNotification")}
            </Button>
          </div>
        </>
      }
    >
      {actionError && <Callout tone="warning" role="alert">{actionError}</Callout>}
      <label className="inline-flex cursor-pointer items-center gap-2.5 text-control text-ink">
        <Switch
          checked={state.notificationsEnabled}
          onChange={checked => { void handleToggleNotifications(checked); }}
        />
        <span>{t("desktopNotificationsEnable")}</span>
      </label>
    </SettingsCard>
  );
}

function DaemonSettingsCard({ bridge, state, applyState }: {
  bridge: DesktopBridge;
  state: DesktopState;
  applyState: (run: () => Promise<DesktopState>) => Promise<DesktopState>;
}) {
  const { daemon } = state;
  const [machineNameDraft, setMachineNameDraft] = useState<string>();
  const [maxConcurrencyDraft, setMaxConcurrencyDraft] = useState<string>();
  const [browseRootDraft, setBrowseRootDraft] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [saved, setSaved] = useState(false);
  const [fieldError, setFieldError] = useState<{ field?: "machineName" | "maxConcurrency"; message: string }>();

  const machineName = machineNameDraft ?? daemon.machineName;
  const maxConcurrencyRaw = maxConcurrencyDraft ?? String(daemon.maxConcurrency);
  const browseRoot = browseRootDraft ?? daemon.browseRoot;

  const edited =
    machineName.trim() !== daemon.machineName ||
    maxConcurrencyRaw.trim() !== String(daemon.maxConcurrency) ||
    browseRoot.trim() !== daemon.browseRoot;

  async function handleToggleDaemon(checked: boolean) {
    setFieldError(undefined);
    try {
      await applyState(() => bridge.updateConfig({ daemonEnabled: checked }));
    } catch (cause) {
      setFieldError({ message: errorMessage(cause) });
    }
  }

  async function handleToggleLaunchAtLogin(checked: boolean) {
    setFieldError(undefined);
    try {
      await applyState(() => bridge.updateConfig({ launchAtLogin: checked }));
    } catch (cause) {
      setFieldError({ message: errorMessage(cause) });
    }
  }

  async function handlePickDirectory() {
    setFieldError(undefined);
    try {
      const picked = await bridge.pickDirectory();
      if (picked) {
        setBrowseRootDraft(picked);
        setSaved(false);
      }
    } catch (cause) {
      setFieldError({ message: errorMessage(cause) });
    }
  }

  async function handleRestartDaemon() {
    setRestarting(true);
    setFieldError(undefined);
    try {
      await applyState(() => bridge.restartDaemon());
    } catch (cause) {
      setFieldError({ message: errorMessage(cause) });
    } finally {
      setRestarting(false);
    }
  }

  async function handleSaveDaemon(event: FormEvent) {
    event.preventDefault();
    const nextMachineName = machineName.trim();
    if (!nextMachineName) {
      setFieldError({ field: "machineName", message: t("desktopMachineNameRequired") });
      return;
    }
    const concurrencyText = maxConcurrencyRaw.trim();
    const nextConcurrency = Number(concurrencyText);
    if (!/^\d+$/u.test(concurrencyText) || !Number.isInteger(nextConcurrency) || nextConcurrency < 1 || nextConcurrency > 16) {
      setFieldError({ field: "maxConcurrency", message: t("desktopMaxConcurrencyInvalid") });
      return;
    }

    setSaving(true);
    setFieldError(undefined);
    try {
      await applyState(() => bridge.updateConfig({
        machineName: nextMachineName,
        maxConcurrency: nextConcurrency,
        browseRoot: browseRoot.trim(),
      }));
      setMachineNameDraft(undefined);
      setMaxConcurrencyDraft(undefined);
      setBrowseRootDraft(undefined);
      setSaved(true);
    } catch (cause) {
      setFieldError({ message: errorMessage(cause) });
    } finally {
      setSaving(false);
    }
  }

  return (
    <form noValidate onSubmit={event => { void handleSaveDaemon(event); }}>
      <SettingsCard
        title={t("desktopDaemonTitle")}
        description={t("desktopDaemonIntro")}
        footer={
          <>
            <SavedStatus visible={saved && !edited} />
            <div className="ml-auto flex flex-wrap items-center gap-2">
              {daemon.enabled && (
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  loading={restarting}
                  onClick={() => { void handleRestartDaemon(); }}
                >
                  {t("desktopRestartDaemon")}
                </Button>
              )}
              <Button type="submit" size="sm" loading={saving} disabled={!edited}>
                {t("desktopSaveDaemon")}
              </Button>
            </div>
          </>
        }
      >
        <div className="flex flex-wrap items-center gap-2.5">
          <DaemonStatusBadge daemon={daemon} />
        </div>
        {daemon.error && <Callout tone="warning" role="alert">{daemon.error}</Callout>}
        {fieldError && !fieldError.field && <Callout tone="warning" role="alert">{fieldError.message}</Callout>}

        <div className="grid gap-2.5">
          <label className="inline-flex cursor-pointer items-center gap-2 text-control text-ink">
            <Checkbox
              checked={daemon.enabled}
              onChange={event => { void handleToggleDaemon(event.currentTarget.checked); }}
            />
            <span>{t("desktopDaemonEnable")}</span>
          </label>
          <label className="inline-flex cursor-pointer items-center gap-2 text-control text-ink">
            <Checkbox
              checked={state.launchAtLogin}
              onChange={event => { void handleToggleLaunchAtLogin(event.currentTarget.checked); }}
            />
            <span>{t("desktopLaunchAtLogin")}</span>
          </label>
        </div>

        <div className="grid max-w-xl gap-3.5">
          <Field
            label={t("desktopMachineName")}
            error={fieldError?.field === "machineName" ? fieldError.message : undefined}
          >
            {props => (
              <Input
                {...props}
                value={machineName}
                maxLength={80}
                disabled={saving}
                onChange={event => {
                  setMachineNameDraft(event.currentTarget.value);
                  setSaved(false);
                  setFieldError(undefined);
                }}
              />
            )}
          </Field>

          <Field
            label={t("desktopMaxConcurrency")}
            error={fieldError?.field === "maxConcurrency" ? fieldError.message : undefined}
          >
            {props => (
              <Input
                {...props}
                inputMode="numeric"
                value={maxConcurrencyRaw}
                disabled={saving}
                onChange={event => {
                  setMaxConcurrencyDraft(event.currentTarget.value);
                  setSaved(false);
                  setFieldError(undefined);
                }}
              />
            )}
          </Field>

          <Field label={t("desktopBrowseRoot")}>
            {props => (
              <div className="flex flex-wrap items-center gap-2">
                <div className="min-w-52 flex-1">
                  <Input
                    {...props}
                    value={browseRoot}
                    disabled={saving}
                    onChange={event => {
                      setBrowseRootDraft(event.currentTarget.value);
                      setSaved(false);
                      setFieldError(undefined);
                    }}
                  />
                </div>
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={saving}
                  onClick={() => { void handlePickDirectory(); }}
                >
                  {t("desktopPickDirectory")}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={!browseRoot.trim()}
                  onClick={() => { void bridge.openPath(browseRoot.trim()); }}
                >
                  {t("desktopOpenDirectory")}
                </Button>
              </div>
            )}
          </Field>
        </div>

        <details className="rounded-control border border-divider bg-surface-subtle/50">
          <summary className="cursor-pointer px-3 py-2 text-caption font-medium text-ink select-none">
            {t("desktopLogsTitle")}
          </summary>
          <div className="border-t border-divider px-3 py-2.5">
            {daemon.logs.length > 0 ? (
              <pre className="max-h-60 overflow-auto font-mono text-xs leading-relaxed whitespace-pre-wrap break-all text-ink">
                {daemon.logs.join("\n")}
              </pre>
            ) : (
              <p className="text-caption text-muted">{t("desktopLogsEmpty")}</p>
            )}
          </div>
        </details>
      </SettingsCard>
    </form>
  );
}

function ServerSettingsCard({ bridge, state, applyState }: {
  bridge: DesktopBridge;
  state: DesktopState;
  applyState: (run: () => Promise<DesktopState>) => Promise<DesktopState>;
}) {
  const [draft, setDraft] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<{ field?: "serverUrl"; message: string }>();

  const serverUrl = draft ?? state.serverUrl;
  const edited = serverUrl.trim() !== state.serverUrl;

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    const nextUrl = serverUrl.trim();
    if (!isValidServerUrl(nextUrl)) {
      setError({ field: "serverUrl", message: t("desktopServerUrlInvalid") });
      return;
    }

    setSaving(true);
    setError(undefined);
    try {
      await applyState(() => bridge.updateConfig({ serverUrl: nextUrl }));
      setDraft(undefined);
      setSaved(true);
    } catch (cause) {
      setError({ message: errorMessage(cause) });
    } finally {
      setSaving(false);
    }
  }

  return (
    <form noValidate onSubmit={event => { void handleSubmit(event); }}>
      <SettingsCard
        title={t("desktopServerTitle")}
        description={t("desktopServerIntro")}
        footer={
          <>
            <SavedStatus visible={saved && !edited} />
            <Button type="submit" variant="secondary" size="sm" loading={saving} disabled={!edited}>
              {t("save")}
            </Button>
          </>
        }
      >
        <div className="max-w-md">
          <Field
            label={t("desktopServerUrl")}
            error={error?.field === "serverUrl" ? error.message : undefined}
          >
            {props => (
              <Input
                {...props}
                type="url"
                placeholder="http://127.0.0.1:8080"
                value={serverUrl}
                disabled={saving}
                onChange={event => {
                  setDraft(event.currentTarget.value);
                  setSaved(false);
                  setError(undefined);
                }}
              />
            )}
          </Field>
        </div>
        {error && !error.field && <Callout tone="warning" role="alert">{error.message}</Callout>}
      </SettingsCard>
    </form>
  );
}
