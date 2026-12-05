import {
  decodeActorKey, encodeActorKey, issuePropertiesForIssue, readIssuePropertyValue, useSetIssuePropertyValueMutation,
  ISSUE_PROPERTY_ACTOR_LIMIT, ISSUE_PROPERTY_TEXT_MAX,
  type Agent, type IssueDetail, type IssueProperty, type IssuePropertyActor, type IssuePropertyWriteValue, type Member,
} from "@baton/core";
import { Checkbox, CloseIcon, IconButton, Input, PropertyRow } from "@baton/ui";
import { useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { issuePropertyName, useWorkspaceIssueProperties } from "../shared/issue-properties";
import { LoadFeedback } from "../shared/load-feedback";
import { actorLabel } from "./issue-display";
import { IssueProperty as PropertyPicker, useFieldSave, type PropertyOption } from "./issue-property-field";
import { issuePropertyDisplay, type IssuePropertyDirectory } from "./issue-property-values";

/** The workspace's issue properties for one issue, edited in place. */
export function IssueCustomProperties({ issue, members, membersTruncated, agents }: {
  issue: IssueDetail;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
}) {
  const query = useWorkspaceIssueProperties();
  if (query.isError) return <LoadFeedback queries={[query]} />;
  const properties = issuePropertiesForIssue(query.data?.issueProperties ?? [], issue.propertyValues);
  if (!properties.length) return null;
  const directory = { members, membersTruncated, agents };
  return (
    <div role="group" aria-label={t("issueCustomProperties")} className="grid gap-1 border-t border-divider pt-2">
      {properties.map(property => (
        <CustomProperty key={property.id} issue={issue} property={property} directory={directory} />
      ))}
    </div>
  );
}

function CustomProperty({ issue, property, directory }: {
  issue: IssueDetail;
  property: IssueProperty;
  directory: IssuePropertyDirectory;
}) {
  const write = useSetIssuePropertyValueMutation(useApi(), useWorkspace().id);
  const field = useFieldSave();
  const raw = issue.propertyValues[property.id];
  const label = issuePropertyName(property);
  const save = (value: IssuePropertyWriteValue) =>
    field.run(() => write.mutateAsync({ issueId: issue.id, propertyId: property.id, value }));
  const display = issuePropertyDisplay(property, raw, directory);

  if (property.archivedAt || property.kind === "unknown") {
    return (
      <ReadOnlyProperty label={label} display={display ?? t("issuePropertyUnset")} error={field.error}
        onClear={display === undefined || field.pending ? undefined : () => void save(null)} />
    );
  }
  const value = readIssuePropertyValue(property, raw);
  switch (property.kind) {
    case "select": {
      const current = value?.kind === "select" ? value.value : "";
      const options: PropertyOption[] = [
        { id: "", label: t("issuePropertyUnset") },
        ...(current && !property.options.includes(current) ? [{ id: current, label: display ?? current, disabled: true }] : []),
        ...property.options.map(option => ({ id: option, label: option })),
      ];
      return <PropertyPicker label={label} value={current} display={display ?? t("issuePropertyUnset")} options={options}
        loading={field.pending} error={field.error} onSelect={next => { if (next !== current) void save(next || null); }} />;
    }
    case "multi_select": {
      const current = value?.kind === "multi_select" ? value.value : [];
      return <PropertyPicker label={label} value={current} display={display ?? t("issuePropertyUnset")}
        options={property.options.map(option => ({ id: option, label: option, disabled: field.pending }))}
        loading={field.pending} error={field.error} onSelect={option => {
          if (field.pending) return;
          const kept = current.filter(item => property.options.includes(item));
          const next = kept.includes(option) ? kept.filter(item => item !== option) : [...kept, option];
          void save(next.length ? next : null);
        }} />;
    }
    case "actor":
    case "multi_actor": {
      const current = value?.kind === "actor" ? [value.value] : value?.kind === "multi_actor" ? value.value : [];
      const keys: string[] = current.map(actor => encodeActorKey(actor.type, actor.id));
      const candidates = actorOptions(directory, field.pending);
      const known = new Set(candidates.map(option => option.id));
      const stale = current.filter(actor => !known.has(encodeActorKey(actor.type, actor.id))).map(actor => ({
        id: encodeActorKey(actor.type, actor.id), label: actorLabel(actor, directory.members, directory.membersTruncated, directory.agents),
        disabled: property.kind === "actor" || field.pending,
      }));
      if (property.kind === "actor") {
        return <PropertyPicker label={label} value={keys[0] ?? ""} display={display ?? t("issuePropertyUnset")}
          options={[{ id: "", label: t("issuePropertyUnset") }, ...stale, ...candidates]}
          loading={field.pending} error={field.error} onSelect={next => {
            if (next === (keys[0] ?? "")) return;
            void save(decodeActorKey(next, ["member", "agent"]));
          }} />;
      }
      return <PropertyPicker label={label} value={keys} display={display ?? t("issuePropertyUnset")} options={[...stale, ...candidates]}
        loading={field.pending} error={field.error} onSelect={key => {
          const picked = decodeActorKey(key, ["member", "agent"]);
          if (!picked || field.pending) return;
          const next: IssuePropertyActor[] = keys.includes(key)
            ? current.filter(actor => encodeActorKey(actor.type, actor.id) !== key)
            : [...current, picked].slice(0, ISSUE_PROPERTY_ACTOR_LIMIT);
          void save(next.length ? next : null);
        }} />;
    }
    case "checkbox":
      return (
        <PropertyRow label={label} details={field.error && <p role="alert" className="text-caption text-error">{field.error}</p>}>
          <span className="flex min-h-7 items-center px-1.5">
            <Checkbox aria-label={label} checked={value?.kind === "checkbox" && value.value} disabled={field.pending}
              aria-busy={field.pending || undefined} onChange={event => void save(event.currentTarget.checked)} />
          </span>
        </PropertyRow>
      );
    case "text":
    case "number":
    case "url":
    case "date": {
      const stored = value?.kind === "number" ? String(value.value) : value && typeof value.value === "string" ? value.value : "";
      return <InlineValue kind={property.kind} label={label} stored={stored} pending={field.pending} error={field.error}
        setError={field.setError} save={save} />;
    }
  }
}

function actorOptions(directory: IssuePropertyDirectory, disabled: boolean): PropertyOption[] {
  return [
    ...(directory.members ?? []).map(member => ({
      id: encodeActorKey("member", member.userId), label: member.name, description: member.email, group: t("actorMembers"), disabled,
    })),
    ...(directory.agents ?? []).filter(agent => agent.archivedAt === null).map(agent => ({
      id: encodeActorKey("agent", agent.id), label: agent.name, group: t("agents"), disabled,
    })),
  ];
}

function ReadOnlyProperty({ label, display, error, onClear }: {
  label: string;
  display: string;
  error?: string;
  onClear?: () => void;
}) {
  return (
    <PropertyRow label={label} details={error && <p role="alert" className="text-caption text-error">{error}</p>}>
      <span className="flex min-h-7 min-w-0 items-center gap-1 px-1.5 text-caption text-muted">
        <span className="truncate" title={display}>{display}</span>
        {onClear && <IconButton size="sm" aria-label={t("issuePropertyClearNamed", { name: label })} onClick={onClear}>
          <CloseIcon />
        </IconButton>}
      </span>
    </PropertyRow>
  );
}

type Parsed = { value: IssuePropertyWriteValue } | { error: string };

function parseInput(kind: "text" | "number" | "url" | "date", text: string): Parsed {
  if (!text) return { value: null };
  if (kind === "number") {
    const number = Number(text);
    return Number.isFinite(number) ? { value: number } : { error: t("issuePropertyInvalidNumber") };
  }
  if (kind === "url" && !/^https?:\/\/\S+$/iu.test(text)) return { error: t("issuePropertyInvalidUrl") };
  return { value: text };
}

const inputTypes = { text: "text", number: "number", url: "url", date: "date" } as const;

/** A text-like value edited in place: Enter or leaving the field saves, Escape restores the saved value. */
function InlineValue({ kind, label, stored, pending, error, setError, save }: {
  kind: "text" | "number" | "url" | "date";
  label: string;
  stored: string;
  pending: boolean;
  error?: string;
  setError: (error: string | undefined) => void;
  save: (value: IssuePropertyWriteValue) => Promise<boolean>;
}) {
  const [draft, setDraft] = useState<string>();
  const value = draft ?? stored;
  async function commit() {
    if (draft === undefined || pending) return;
    const text = kind === "text" ? draft : draft.trim();
    if (text === stored) {
      setDraft(undefined);
      return;
    }
    const parsed = parseInput(kind, text.trim() ? text : "");
    if ("error" in parsed) {
      setError(parsed.error);
      return;
    }
    if (await save(parsed.value)) setDraft(undefined);
  }
  let link: ReactNode;
  if (kind === "url" && stored && draft === undefined) {
    link = <a href={stored} target="_blank" rel="noreferrer" aria-label={t("issuePropertyOpenLink", { name: label })}
      className="shrink-0 rounded-control px-1 text-caption text-muted hover:text-ink">↗</a>;
  }
  return (
    <PropertyRow label={label} details={error && <p role="alert" className="text-caption text-error">{error}</p>}>
      <span className="flex min-w-0 items-center gap-1">
        <Input aria-label={label} type={inputTypes[kind]} value={value} placeholder={t("issuePropertyUnset")}
          maxLength={kind === "text" ? ISSUE_PROPERTY_TEXT_MAX : undefined} aria-busy={pending || undefined}
          aria-invalid={error ? true : undefined}
          className="h-7! min-w-0 border-transparent! bg-transparent! px-1.5! text-caption shadow-none! hover:border-control-border! focus:border-control-border!"
          onChange={event => {
            setDraft(event.currentTarget.value);
            setError(undefined);
          }}
          onBlur={() => void commit()}
          onKeyDown={event => {
            if (event.nativeEvent.isComposing) return;
            if (event.key === "Enter") {
              event.preventDefault();
              void commit();
            } else if (event.key === "Escape") {
              event.preventDefault();
              setDraft(undefined);
              setError(undefined);
            }
          }} />
        {link}
      </span>
    </PropertyRow>
  );
}
