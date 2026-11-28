import { agentsQueryOptions, useSquads, type Attachment, type Member } from "@baton/core";
import { Button, Field, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { useAgentWorkload } from "../agents/agent-workload";
import { t } from "../i18n";
import { tCollab } from "../i18n/zh-collab";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { DraftUploads, escapeMarkdownName, initialDraftFiles } from "./draft-uploads";
import { Markdown } from "./markdown";
import { MentionPopover, type MentionOption } from "./mention-popover";

type Props = {
  issueId: string;
  members: readonly Member[];
  label: string;
  submitLabel: string;
  pending: boolean;
  error?: string;
  onSubmit: (text: string, ids: string[]) => Promise<unknown>;
  onDraftChange?: () => void;
  onRemoveStoredAttachment?: (id: string) => void;
  onCancel?: () => void;
  initial?: string;
  attachments?: readonly Attachment[];
  allowUploads?: boolean;
  previewBase?: string;
  membersReady?: boolean;
  membersTruncated?: boolean;
  required?: boolean;
  autoFocus?: boolean;
  comment?: "create" | "edit";
};

const limit = 100_000;

export function CommentEditor({
  issueId, members, label, submitLabel, pending, error, onSubmit, onDraftChange, onRemoveStoredAttachment, onCancel, initial = "",
  attachments = [], allowUploads = true, previewBase, membersReady, membersTruncated, required = true, autoFocus, comment,
}: Props) {
  const { id, slug } = useWorkspace();
  const api = useApi();
  const listId = useId();
  const textarea = useRef<HTMLTextAreaElement>(null);
  const [value, setValue] = useState(initial);
  const text = useRef(initial);
  const selection = useRef({ start: initial.length, end: initial.length });
  const restore = useRef(false);
  const [files, setFiles] = useState(() => initialDraftFiles(attachments));
  const [preview, setPreview] = useState(false);
  const [invalid, setInvalid] = useState<string>();
  const [mention, setMention] = useState<{ start: number; end: number; term: string }>();
  const [active, setActive] = useState(0);
  const loadActors = !!comment && !!mention && !pending && !preview;
  const agents = useQuery({ ...agentsQueryOptions(api, id), enabled: loadActors });
  const workload = useAgentWorkload(loadActors);
  const squads = useSquads(api, id, { enabled: loadActors });
  const suggestions: MentionOption[] = [];
  if (mention) {
    const term = mention.term.toLowerCase();
    for (const member of members) {
      if (member.name.toLowerCase().includes(term)) suggestions.push({ type: "member", id: member.userId, name: member.name });
    }
    if (comment) {
      const activeAgents = (agents.data?.agents ?? []).filter(agent => !agent.archivedAt);
      for (const agent of activeAgents) {
        if (agent.name.toLowerCase().includes(term)) suggestions.push({ type: "agent", id: agent.id, name: agent.name, workload: workload.get(agent.id) });
      }
      const activeAgentIds = new Set(activeAgents.map(agent => agent.id));
      for (const squad of squads.data?.squads ?? []) {
        if (!squad.archivedAt && activeAgentIds.has(squad.leaderAgentId) && squad.name.toLowerCase().includes(term)) {
          suggestions.push({ type: "squad", id: squad.id, name: squad.name });
        }
      }
    }
  }
  const activeIndex = Math.min(active, suggestions.length - 1);
  const open = suggestions.length > 0 && !pending && !preview;

  useLayoutEffect(() => {
    if (!restore.current) return;
    restore.current = false;
    textarea.current?.setSelectionRange(selection.current.start, selection.current.end);
  });

  function change(next: string) {
    text.current = next;
    setValue(next);
    setInvalid(undefined);
    onDraftChange?.();
  }

  function capture(control: HTMLTextAreaElement, findMention: boolean) {
    const { selectionStart, selectionEnd, value } = control;
    selection.current = { start: selectionStart, end: selectionEnd };
    if (!findMention) {
      setMention(previous => selectionStart === selectionEnd && selectionEnd === previous?.end ? previous : undefined);
      return;
    }
    const term = selectionStart === selectionEnd
      ? /(?:^|[\s(])@([^\s@]*)$/.exec(value.slice(0, selectionEnd))?.[1]
      : undefined;
    setMention(term === undefined ? undefined : { start: selectionEnd - term.length - 1, end: selectionEnd, term });
    setActive(0);
  }

  function insert(source: string, at = selection.current) {
    const next = text.current.slice(0, at.start) + source + text.current.slice(at.end);
    const caret = at.start + source.length;
    selection.current = { start: caret, end: caret };
    restore.current = true;
    setMention(undefined);
    change(next);
  }

  function selectMention(option: MentionOption) {
    if (!mention) return;
    const name = escapeMarkdownName(option.name);
    insert(`[@${name}](mention://${option.type}/${option.id}) `, mention);
    textarea.current?.focus();
  }

  return <form className="grid min-w-0 gap-3" onSubmit={event => {
    event.preventDefault();
    if (pending || files.some(file => file.busy || !file.attachment || file.error)) return;
    if (required && !value.trim()) {
      setInvalid(t("issueCommentRequired"));
      return;
    }
    if ([...value].length > limit) {
      setInvalid(t("issueMarkdownTooLong"));
      return;
    }
    setMention(undefined);
    void onSubmit(value, files.flatMap(file => file.file && file.attachment ? [file.attachment.id] : []));
  }}>
    {preview ? (value ? <Markdown source={value} slug={slug} members={members} membersReady={membersReady} membersTruncated={membersTruncated} apiBase={previewBase} /> :
      <p className="text-muted">{t("issueDescriptionEmpty")}</p>) : <Field label={label} error={invalid ?? error} hint={comment === "create" ? tCollab("commentNoteHint") : undefined}>
      {props => <div className="relative">
        <Textarea {...props} ref={textarea} autoFocus={autoFocus} rows={previewBase === undefined ? 3 : 7}
          value={value} disabled={pending} aria-autocomplete="list" aria-haspopup="listbox"
          aria-controls={open ? listId : undefined} aria-activedescendant={open ? `${listId}-${activeIndex}` : undefined}
          onChange={event => {
            change(event.target.value);
            capture(event.target, true);
          }}
          onSelect={event => capture(event.currentTarget, false)}
          onBlur={() => setMention(undefined)}
          onKeyDown={event => {
            if (event.nativeEvent.isComposing || !mention) return;
            if (event.key === "Escape") {
              event.preventDefault();
              setMention(undefined);
            } else if (open && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
              event.preventDefault();
              const direction = event.key === "ArrowDown" ? 1 : -1;
              setActive((activeIndex + direction + suggestions.length) % suggestions.length);
            } else if (open && event.key === "Enter") {
              event.preventDefault();
              const option = suggestions[activeIndex];
              if (option) selectMention(option);
            }
          }} />
        <MentionPopover id={listId} options={open ? suggestions : []} activeIndex={activeIndex}
          onSelect={selectMention} extended={!!comment} />
      </div>}
    </Field>}
    {preview && (invalid ?? error) && <p role="alert" className="text-caption text-error">{invalid ?? error}</p>}
    {allowUploads && <DraftUploads issueId={issueId} files={files} onChange={nextFiles => {
      setFiles(nextFiles);
      onDraftChange?.();
    }} insert={insert} disabled={pending}
      onRemoveStoredAttachment={onRemoveStoredAttachment}
      removeLink={source => {
        change(text.current.replaceAll(source, ""));
        const caret = Math.min(selection.current.start, text.current.length);
        selection.current = { start: caret, end: caret };
        restore.current = true;
      }} />}
    <div className="flex flex-wrap gap-2">
      <Button type="submit" loading={pending} disabled={files.some(file => file.busy || !file.attachment || file.error)}>
        {submitLabel}
      </Button>
      {previewBase !== undefined && <Button variant="ghost" disabled={pending} onClick={() => {
        setPreview(!preview);
        setMention(undefined);
      }}>{t(preview ? "issueEditMarkdown" : "issuePreview")}</Button>}
      {onCancel && <Button variant="ghost" disabled={pending} onClick={onCancel}>{t("cancel")}</Button>}
    </div>
  </form>;
}
