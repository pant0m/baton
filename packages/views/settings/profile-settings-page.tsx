"use client";

import {
  paths, sessionsQueryOptions, useRevokeOtherSessionsMutation, useRevokeSessionMutation, useUpdateMeMutation,
  type AuthSession, type SessionAuthMethod, type UpdateMeInput,
} from "@baton/core";
import {
  Avatar, Badge, Button, Callout, Combobox, Field, Input, Select, Textarea,
  type ComboboxGroup, type ComboboxLabels,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState, type FormEvent } from "react";
import { errorMessage, validationField } from "../shared/error-message";
import { detectBrowserTimezone } from "../shared/timezone";
import { formatDateTimeShort, loadLanguage, t, useLanguage, type MessageKey } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { monogramOf } from "../shared/monogram";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { AvatarPicker } from "../shared/avatar-picker";
import { LoadFeedback } from "../shared/load-feedback";
import { MessagingBindingsCard } from "./messaging-bindings-card";
import { DeleteAccountCard } from "./account-deletion";
import { RoleBadge, SavedStatus, SettingsCard, settingsError, type SettingsError } from "./settings-controls";

export function ProfileSettingsPage() {
  const { me } = useAuth();
  const current = useWorkspace();
  return (
    <section className="grid gap-6">
      <header className="grid gap-2">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsProfile")}</h1>
        <p className="text-muted">{t("settingsProfileIntro")}</p>
      </header>
      <DisplayNameForm
        key={me.user.id}
        userId={me.user.id}
        name={me.user.name}
        email={me.user.email}
        aboutMe={me.user.aboutMe}
        avatar={me.user.avatar}
      />
      <InterfaceLanguageCard />
      <TimezoneCard key={`tz:${me.user.id}`} storedTimezone={me.user.timezone} />
      <SettingsCard title={t("profileWorkspaces")} description={t("profileWorkspacesHint")}>
        <ul aria-label={t("profileWorkspaces")} className="-mx-5 -mb-4 divide-y divide-divider border-t border-divider">
          {me.workspaces.map(workspace => (
            <li key={workspace.id} className="flex min-w-0 items-center gap-3 px-5 py-2.5">
              <span aria-hidden="true" className="flex size-7 shrink-0 items-center justify-center rounded-md bg-action text-xs font-semibold text-on-action select-none">
                {monogramOf(workspace.name)}
              </span>
              <div className="grid min-w-0 flex-1">
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate text-[13.5px] font-medium text-ink">{workspace.name}</span>
                  {workspace.id === current.id && <Badge tone="neutral">{t("profileCurrentWorkspace")}</Badge>}
                </span>
                <span className="truncate font-mono text-[11.5px] text-muted">/{workspace.slug}</span>
              </div>
              <RoleBadge role={workspace.role} />
              {workspace.id !== current.id && <NavigationLink href={paths.issues(workspace.slug)}
                className="shrink-0 text-caption">{t("profileOpenWorkspace", { name: workspace.name })}</NavigationLink>}
            </li>
          ))}
        </ul>
      </SettingsCard>
      <MessagingBindingsCard />
      <ActiveSessionsCard />
      <DeleteAccountCard />
    </section>
  );
}

function InterfaceLanguageCard() {
  const language = useLanguage();
  const update = useUpdateMeMutation(useApi());
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<unknown>();

  async function changeLanguage(next: string) {
    if (next !== "en" && next !== "zh-CN") return;
    setError(undefined);
    setLoading(true);
    try {
      await loadLanguage(next);
      await update.mutateAsync({ interfaceLanguage: next });
    } catch (cause) {
      setError(cause);
    } finally {
      setLoading(false);
    }
  }

  return <SettingsCard title={t("profileLanguage")} description={t("profileLanguageHint")}>
    <Select aria-label={t("profileLanguage")} className="max-w-xs" value={language} disabled={loading}
      onChange={event => { void changeLanguage(event.currentTarget.value); }}>
      <option value="zh-CN">{t("languageSimplifiedChinese")}</option>
      <option value="en">{t("languageEnglish")}</option>
    </Select>
    {error !== undefined && <Callout tone="warning" role="alert">{errorMessage(error)}</Callout>}
  </SettingsCard>;
}

const FALLBACK_TIMEZONES = [
  "UTC",
  "Asia/Shanghai",
  "Asia/Tokyo",
  "Asia/Singapore",
  "Asia/Hong_Kong",
  "Asia/Seoul",
  "Europe/London",
  "Europe/Berlin",
  "Europe/Paris",
  "America/New_York",
  "America/Chicago",
  "America/Los_Angeles",
  "Australia/Sydney",
] as const;

function listSupportedTimezones(extras: readonly (string | null)[]): string[] {
  const supported = (Intl as typeof Intl & { supportedValuesOf?: (key: string) => string[] })
    .supportedValuesOf?.("timeZone");
  const set = new Set<string>(supported && supported.length > 0 ? supported : FALLBACK_TIMEZONES);
  set.add("UTC");
  for (const extra of extras) {
    const trimmed = extra?.trim();
    if (trimmed) set.add(trimmed);
  }
  return [...set].sort((left, right) => {
    if (left === "UTC") return -1;
    if (right === "UTC") return 1;
    return left.localeCompare(right);
  });
}

function buildTimezoneGroups(extras: readonly (string | null)[]): ComboboxGroup[] {
  const byRegion = new Map<string, { value: string; label: string }[]>();
  const ungrouped: { value: string; label: string }[] = [];
  for (const tz of listSupportedTimezones(extras)) {
    const slash = tz.indexOf("/");
    if (slash < 0) {
      ungrouped.push({ value: tz, label: tz });
      continue;
    }
    const region = tz.slice(0, slash);
    const items = byRegion.get(region);
    if (items) items.push({ value: tz, label: tz });
    else byRegion.set(region, [{ value: tz, label: tz }]);
  }
  const groups: ComboboxGroup[] = [];
  if (ungrouped.length > 0) groups.push({ options: ungrouped });
  for (const [label, options] of byRegion) groups.push({ label, options });
  return groups;
}

const timezoneComboboxLabels: ComboboxLabels = {
  get list() { return t("profileTimezoneList"); },
  get loading() { return t("loading"); },
  get noMatches() { return t("profileTimezoneNoMatches"); },
  custom: value => value,
};

function TimezoneCard({ storedTimezone }: { storedTimezone: string | null }) {
  const update = useUpdateMeMutation(useApi());
  const [detected] = useState<string | null>(() => detectBrowserTimezone());
  const [draft, setDraft] = useState<string | undefined>(() =>
    storedTimezone === null ? (detected ?? undefined) : undefined,
  );
  const [error, setError] = useState<SettingsError>();
  const [saved, setSaved] = useState(false);

  const value = draft ?? storedTimezone ?? "";
  const effectiveValue = value.trim() || null;
  const dirty = effectiveValue !== storedTimezone;
  const isPrefilled = storedTimezone === null && detected !== null && draft === detected;
  const groups = useMemo(() => buildTimezoneGroups([storedTimezone, detected]), [storedTimezone, detected]);
  const pinned = [{ value: "", label: t("profileTimezoneUnset") }];

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!dirty) return;
    setError(undefined);
    try {
      await update.mutateAsync({ timezone: effectiveValue });
      setDraft(undefined);
      setSaved(true);
    } catch (cause) {
      const field = validationField(cause);
      setError({ field, message: field === "timezone" ? t("profileTimezoneInvalid") : errorMessage(cause) });
    }
  }

  return (
    <form noValidate onSubmit={event => { void submit(event); }}>
      <SettingsCard
        title={t("profileTimezone")}
        description={t("profileTimezoneHint")}
        footer={<>
          <SavedStatus visible={saved && draft === undefined} />
          <Button type="submit" variant="secondary" size="sm" loading={update.isPending} disabled={!dirty}>
            {t("profileTimezoneSave")}
          </Button>
        </>}
      >
        <div className="max-w-lg">
          <Field
            label={t("profileTimezone")}
            hint={isPrefilled ? t("profileTimezonePrefilledHint") : undefined}
            error={error?.field === "timezone" ? error.message : undefined}
          >
            {props => (
              <Combobox
                {...props}
                value={value}
                groups={groups}
                pinned={pinned}
                disabled={update.isPending}
                placeholder={t("profileTimezonePlaceholder")}
                labels={timezoneComboboxLabels}
                onChange={next => {
                  setDraft(next);
                  setSaved(false);
                  setError(undefined);
                }}
                trailing={
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={update.isPending || value === ""}
                    onClick={() => {
                      setDraft("");
                      setSaved(false);
                      setError(undefined);
                    }}
                  >
                    {t("profileTimezoneClear")}
                  </Button>
                }
              />
            )}
          </Field>
        </div>
        {error && error.field !== "timezone" && (
          <Callout tone="warning" role="alert">{error.message}</Callout>
        )}
      </SettingsCard>
    </form>
  );
}

const ABOUT_ME_MAX_LENGTH = 2000;

function DisplayNameForm({
  userId,
  name: stored,
  email,
  aboutMe: storedAboutMe,
  avatar: storedAvatar,
}: {
  userId: string;
  name: string;
  email: string;
  aboutMe: string;
  avatar: string;
}) {
  const update = useUpdateMeMutation(useApi());
  const [draft, setDraft] = useState<string>();
  const [aboutMeDraft, setAboutMeDraft] = useState<string>();
  const [avatarDraft, setAvatarDraft] = useState<string>();
  const [error, setError] = useState<SettingsError>();
  const [saved, setSaved] = useState(false);
  const value = draft ?? stored;
  const aboutMeValue = aboutMeDraft ?? storedAboutMe;
  const avatarValue = avatarDraft ?? storedAvatar;
  const dirty = value.trim() !== stored || aboutMeValue !== storedAboutMe || avatarValue !== storedAvatar;

  async function submit(event: FormEvent) {
    event.preventDefault();
    const name = value.trim();
    if (!name) {
      setError({ field: "name", message: t("profileNameRequired") });
      return;
    }
    const input: UpdateMeInput = {};
    if (name !== stored) input.name = name;
    if (aboutMeValue !== storedAboutMe) input.aboutMe = aboutMeValue;
    if (avatarValue !== storedAvatar) input.avatar = avatarValue;
    setError(undefined);
    try {
      await update.mutateAsync(input);
      setDraft(undefined);
      setAboutMeDraft(undefined);
      setAvatarDraft(undefined);
      setSaved(true);
    } catch (cause) {
      setError(settingsError(cause));
    }
  }

  return (
    <form noValidate onSubmit={event => { void submit(event); }}>
      <SettingsCard title={t("profileDisplayName")} description={t("profileDisplayNameHint")} footer={<>
        <SavedStatus visible={saved && draft === undefined && aboutMeDraft === undefined && avatarDraft === undefined} />
        <Button type="submit" variant="secondary" size="sm" loading={update.isPending} disabled={!dirty}>{t("save")}</Button>
      </>}>
        <div className="flex min-w-0 items-center gap-3">
          <Avatar kind="member" size="lg" name={draft?.trim() || stored} avatar={avatarValue} seed={userId} />
          <div className="grid min-w-0">
            <span className="truncate font-medium text-ink">{stored}</span>
            <span className="truncate text-caption text-muted" title={t("profileEmail")}>{email}</span>
          </div>
        </div>
        <div className="grid max-w-2xl gap-4">
          <AvatarPicker
            kind="member"
            value={avatarValue}
            name={value.trim() || stored}
            seed={userId}
            disabled={update.isPending}
            error={error?.field === "avatar" ? error.message : undefined}
            onChange={nextAvatar => {
              setAvatarDraft(nextAvatar);
              setSaved(false);
              setError(undefined);
            }}
          />
          <div className="grid max-w-lg gap-3">
            <Field label={t("profileDisplayName")} error={error?.field === "name" ? error.message : undefined}>
              {props => <Input {...props} value={value} maxLength={80} autoComplete="name" disabled={update.isPending}
                onChange={event => {
                  setDraft(event.currentTarget.value);
                  setSaved(false);
                  setError(undefined);
                }} />}
            </Field>
            <Field label={t("profileEmail")}>
              {props => <Input {...props} value={email} readOnly disabled />}
            </Field>
            <Field
              label={t("profileAboutMe")}
              hint={t("profileAboutMeHint")}
              error={error?.field === "about_me" ? error.message : undefined}
            >
              {props => (
                <div className="grid gap-1">
                  <Textarea
                    {...props}
                    rows={4}
                    value={aboutMeValue}
                    maxLength={ABOUT_ME_MAX_LENGTH}
                    placeholder={t("profileAboutMePlaceholder")}
                    disabled={update.isPending}
                    onChange={event => {
                      setAboutMeDraft(event.currentTarget.value);
                      setSaved(false);
                      setError(undefined);
                    }}
                  />
                  <span className="justify-self-end text-caption text-muted">
                    {t("profileAboutMeCount", { count: aboutMeValue.length, max: ABOUT_ME_MAX_LENGTH })}
                  </span>
                </div>
              )}
            </Field>
          </div>
        </div>
        {error && error.field !== "name" && error.field !== "about_me" && error.field !== "avatar" && (
          <Callout tone="warning" role="alert">{error.message}</Callout>
        )}
      </SettingsCard>
    </form>
  );
}

const sessionAuthCopy: Record<SessionAuthMethod, MessageKey> = {
  email: "sessionAuthEmail",
  github: "sessionAuthGitHub",
  oidc: "sessionAuthOidc",
  unknown: "sessionAuthUnknown",
};

export function summarizeUserAgent(userAgent: string): string {
  const raw = userAgent.trim();
  if (!raw) return t("sessionUnknownDevice");
  let client: string | undefined;
  if (/\bbaton[-\s]?cli\b/iu.test(raw)) client = "Baton CLI";
  else if (/\bElectron\//u.test(raw)) client = "Baton Desktop";
  else if (/\bEdg(?:e|A|iOS)?\//u.test(raw)) client = "Edge";
  else if (/\b(?:OPR|OPiOS)\//u.test(raw)) client = "Opera";
  else if (/\bChromium\//u.test(raw)) client = "Chromium";
  else if (/\b(?:HeadlessChrome|Chrome|CriOS)\//u.test(raw)) client = "Chrome";
  else if (/\b(?:Firefox|FxiOS)\//u.test(raw)) client = "Firefox";
  else if (/\bSafari\//u.test(raw)) client = "Safari";
  else if (/\bcurl\//iu.test(raw)) client = "curl";

  let os: string | undefined;
  if (/\b(?:iPhone|iPad|iOS)\b/iu.test(raw)) os = "iOS";
  else if (/\bAndroid\b/iu.test(raw)) os = "Android";
  else if (/\b(?:Macintosh|Mac OS X)\b/iu.test(raw)) os = "macOS";
  else if (/\bWindows\b/iu.test(raw)) os = "Windows";
  else if (/\bLinux\b/iu.test(raw)) os = "Linux";

  if (client && os) return `${client} · ${os}`;
  if (client) return client;
  if (os) return os;
  return raw.length > 56 ? `${raw.slice(0, 53)}...` : raw;
}

function ActiveSessionsCard() {
  const api = useApi();
  const query = useQuery(sessionsQueryOptions(api));
  const revokeOne = useRevokeSessionMutation(api);
  const revokeOthers = useRevokeOtherSessionsMutation(api);
  const [revokingId, setRevokingId] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  const [revokedCount, setRevokedCount] = useState<number>();
  const sessions = query.data?.sessions;
  const busy = revokeOne.isPending || revokeOthers.isPending;

  async function handleRevoke(session: AuthSession) {
    if (busy || session.current) return;
    setActionError(undefined);
    setRevokedCount(undefined);
    setRevokingId(session.id);
    try {
      await revokeOne.mutateAsync(session.id);
    } catch (cause) {
      setActionError(errorMessage(cause));
    } finally {
      setRevokingId(undefined);
    }
  }

  async function handleRevokeOthers() {
    if (busy) return;
    setActionError(undefined);
    try {
      const result = await revokeOthers.mutateAsync(undefined);
      setRevokedCount(result.revoked);
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  const showFooter = (sessions && sessions.length > 1) || revokedCount !== undefined;

  return (
    <SettingsCard
      title={t("profileSessions")}
      description={t("profileSessionsHint")}
      footer={showFooter ? (
        <>
          {revokedCount !== undefined ? (
            <span role="status" className="text-caption text-success-ink">
              {t("sessionRevokedCount", { count: revokedCount })}
            </span>
          ) : <span />}
          {sessions && sessions.length > 1 && (
            <Button variant="secondary" size="sm" loading={revokeOthers.isPending} disabled={busy}
              onClick={() => { void handleRevokeOthers(); }}>
              {t("sessionRevokeOthers")}
            </Button>
          )}
        </>
      ) : undefined}
    >
      <LoadFeedback queries={[query]} />
      {actionError && <Callout tone="warning" role="alert">{actionError}</Callout>}
      {sessions?.length === 0 && <p className="text-caption text-muted">{t("profileSessionsEmpty")}</p>}
      {!!sessions?.length && (
        <ul aria-label={t("profileSessions")} className="-mx-5 -mb-4 divide-y divide-divider border-t border-divider">
          {sessions.map((session) => (
            <li key={session.id} className="flex flex-wrap items-center justify-between gap-3 px-5 py-3">
              <div className="grid min-w-0 gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-[13.5px] font-medium text-ink" title={session.userAgent || undefined}>
                    {summarizeUserAgent(session.userAgent)}
                  </span>
                  {session.current && <Badge tone="success">{t("sessionCurrent")}</Badge>}
                  <Badge tone="neutral">{t(sessionAuthCopy[session.authMethod])}</Badge>
                </div>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-caption text-muted">
                  {session.ipAddress && <span className="font-mono">{session.ipAddress}</span>}
                  <span>{t("sessionLastActive", { time: formatDateTimeShort(session.lastSeenAt) })}</span>
                </div>
              </div>
              {!session.current && (
                <Button
                  variant="ghost"
                  size="sm"
                  className="text-danger-ink! hover:bg-danger-surface!"
                  loading={revokingId === session.id && revokeOne.isPending}
                  disabled={busy}
                  onClick={() => { void handleRevoke(session); }}
                >
                  {t("sessionRevoke")}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </SettingsCard>
  );
}
