"use client";

import { Button, Input } from "@baton/ui";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import {
  useDesktopState,
  type DesktopBridge,
  type DesktopState,
} from "../platform/desktop-bridge";
import { errorMessage } from "./error-message";

export function isValidDesktopServerUrl(value: string): boolean {
  if (!/^https?:\/\//iu.test(value)) return false;
  try {
    const parsed = new URL(value);
    return (parsed.protocol === "http:" || parsed.protocol === "https:") && Boolean(parsed.host);
  } catch {
    return false;
  }
}

export function DesktopServerSwitcher({
  bridge,
  defaultExpanded = false,
  onSaved,
}: {
  bridge: DesktopBridge;
  defaultExpanded?: boolean;
  onSaved?: (serverUrl: string) => void;
}) {
  const subscribedState = useDesktopState(bridge);
  const [latestAction, setLatestAction] = useState<{ base: DesktopState | null; value: DesktopState } | null>(null);
  const desktopState = latestAction && latestAction.base === subscribedState ? latestAction.value : subscribedState;
  const [editing, setEditing] = useState(defaultExpanded);
  const [draftOverride, setDraftOverride] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [serverError, setServerError] = useState<string>();

  if (!desktopState) return null;

  const draft = draftOverride ?? desktopState.serverUrl;

  async function saveServer(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const nextUrl = draft.trim();
    if (!isValidDesktopServerUrl(nextUrl)) {
      setServerError(t("desktopServerUrlInvalid"));
      return;
    }
    setSaving(true);
    setServerError(undefined);
    try {
      const base = subscribedState;
      const updated = await bridge.updateConfig({ serverUrl: nextUrl });
      setLatestAction({ base, value: updated });
      setDraftOverride(null);
      if (!defaultExpanded) {
        setEditing(false);
      }
      onSaved?.(updated.serverUrl);
    } catch (cause) {
      setServerError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  }

  if (!editing) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-divider pt-3 text-caption">
        <span className="min-w-0 truncate text-muted">
          {t("desktopServerCurrent", { url: desktopState.serverUrl })}
        </span>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => {
            setDraftOverride(desktopState.serverUrl);
            setServerError(undefined);
            setEditing(true);
          }}
        >
          {t("desktopSwitchServer")}
        </Button>
      </div>
    );
  }

  return (
    <form
      noValidate
      className="grid gap-2 border-t border-divider pt-3 text-caption"
      onSubmit={(event) => { void saveServer(event); }}
    >
      {defaultExpanded && (
        <span className="text-muted">
          {t("desktopServerCurrent", { url: desktopState.serverUrl })}
        </span>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 flex-1">
          <Input
            aria-label={t("desktopServerUrl")}
            aria-invalid={serverError ? true : undefined}
            placeholder="https://baton.example.com"
            disabled={saving}
            value={draft}
            onChange={(event) => {
              setDraftOverride(event.currentTarget.value);
              setServerError(undefined);
            }}
          />
        </div>
        <Button type="submit" size="sm" loading={saving}>{t("save")}</Button>
        {!defaultExpanded && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={saving}
            onClick={() => {
              setDraftOverride(null);
              setEditing(false);
              setServerError(undefined);
            }}
          >
            {t("cancel")}
          </Button>
        )}
      </div>
      {serverError && <p role="alert" className="text-caption text-danger-ink">{serverError}</p>}
    </form>
  );
}
