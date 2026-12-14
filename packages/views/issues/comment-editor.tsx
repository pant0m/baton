import {
  COMMENT_BODY_MAX_CHARS, agentSkillsQueryOptions, docsQueryOptions, agentsQueryOptions, issueSearchQueryOptions, projectsQueryOptions, useSquads, workflowsQueryOptions,
  type Actor, type Agent, type Attachment, type Member,
} from "@baton/core";
import { Button, Field, Textarea } from "@baton/ui";
import { useQueries, useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useAgentWorkload } from "../shared/agent-workload";
import { t } from "../i18n";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { commentSkillOptions } from "./comment-skills";
import { DraftUploads, formatAttachmentInsertion, initialDraftFiles } from "./draft-uploads";
import { Markdown } from "../shared/markdown";
import { MentionHighlight } from "../shared/mention-highlight";
import { editMentionText, remapMentionOffset, serializeMentionText, useMentionText } from "../shared/mention-text";
import {
  detectComposerTrigger, groupMentionOptions, UnifiedComposerPopover,
  type MentionEntityType, type SkillSlashOption, type UnifiedMentionOption,
} from "../shared/unified-composer-popover";
import { VoiceDictationButton } from "../shared/voice-dictation-button";

const COMMENT_MENTION_ORDER: readonly MentionEntityType[] = [
  "member", "agent", "squad", "issue", "project", "workflow", "doc",
];

type Props = {
  issueId: string;
  replyToId?: string;
  members: readonly Member[];
  label: string;
  submitLabel: string;
  statusHint?: string;
  pending: boolean;
  error?: string;
  onSubmit: (text: string, ids: string[], note?: true) => Promise<unknown>;
  onDraftChange?: () => void;
  onMarkdownChange?: (markdown: string) => void;
  onRemoveStoredAttachment?: (id: string) => void;
  onCancel?: () => void;
  initial?: string;
  attachments?: readonly Attachment[];
  initialFiles?: readonly File[];
  allowUploads?: boolean;
  previewBase?: string;
  membersReady?: boolean;
  membersTruncated?: boolean;
  required?: boolean;
  autoFocus?: boolean;
  comment?: "create" | "edit" | "discussion";
  compact?: boolean;
  assignee?: Actor | null;
  recipientAgents?: readonly Agent[];
};

const limit = 100_000;
const CommentRecipientChip = lazy(() => import("./comment-recipient-chip"));

export function CommentEditor({
  issueId, replyToId, members, label, submitLabel, statusHint, pending, error, onSubmit, onDraftChange, onMarkdownChange, onRemoveStoredAttachment, onCancel, initial = "",
  attachments = [], initialFiles, allowUploads = true, previewBase, membersReady, membersTruncated, required = true, autoFocus, comment, compact = false,
  assignee, recipientAgents,
}: Props) {
  const { id, slug } = useWorkspace();
  // A guest's comments reach people only, so agents and squads are not offered.
  const guest = useIsGuest();
  const api = useApi();
  const listId = useId();
  const textarea = useRef<HTMLTextAreaElement>(null);
  const addFilesRef = useRef<((files: readonly File[]) => void) | null>(null);
  // The input shows mention links by name; `markdown` is what gets previewed and submitted.
  const [markdown, setMarkdown] = useState(initial);
  const [dragging, setDragging] = useState(false);
  const [note, setNote] = useState(false);
  const restore = useRef(false);
  const composing = useRef(false);
  const pendingDictation = useRef<string[]>([]);
  const [files, setFiles] = useState(() => initialDraftFiles(attachments));
  const [preview, setPreview] = useState(false);
  const [invalid, setInvalid] = useState<string>();
  const [mention, setMention] = useState<{ start: number; end: number; term: string }>();
  const [slash, setSlash] = useState<{ start: number; end: number; term: string }>();
  const [routedAgents, setRoutedAgents] = useState<readonly string[]>([]);
  const [active, setActive] = useState(0);
  const loadActors = !!comment && !!mention && !pending && !preview;
  const agents = useQuery({ ...agentsQueryOptions(api, id), enabled: loadActors && !guest });
  const workload = useAgentWorkload(loadActors);
  const squads = useSquads(api, id, { enabled: loadActors && !guest });
  const issues = useQuery({ ...issueSearchQueryOptions(api, id, mention?.term ?? "", 8), enabled: loadActors });
  // Descriptions refer to projects too.
  const projects = useQuery({ ...projectsQueryOptions(api, id), enabled: !!mention && !pending && !preview });
  const docs = useQuery({ ...docsQueryOptions(api, id), enabled: !!mention || markdown.includes("](mention://doc/") });
  const workflows = useQuery({ ...workflowsQueryOptions(api, id), enabled: loadActors });
  const docTitles = useMemo(() => new Map((docs.data?.docs ?? []).map(doc => [doc.id, doc.title])), [docs.data]);
  const shown = useMentionText(markdown, setMarkdown, docTitles);
  const value = shown.text;
  const text = useRef(value);
  text.current = value;
  const latestParsed = useRef({ text: shown.text, ranges: shown.ranges });
  latestParsed.current = { text: shown.text, ranges: shown.ranges };
  const selection = useRef({ start: value.length, end: value.length });
  const previous = useRef({ markdown, parsed: { text: shown.text, ranges: shown.ranges } });
  const knownVoiceTerms = useMemo(() => {
    const names: string[] = [];
    for (const member of members) names.push(member.name);
    for (const agent of agents.data?.agents ?? []) {
      if (!agent.archivedAt) names.push(agent.name);
    }
    for (const squad of squads.data?.squads ?? []) {
      if (!squad.archivedAt) names.push(squad.name);
    }
    for (const project of projects.data?.projects ?? []) names.push(project.name);
    for (const workflow of workflows.data?.workflows ?? []) names.push(workflow.name);
    return names;
  }, [members, agents.data?.agents, squads.data?.squads, projects.data?.projects, workflows.data?.workflows]);
  const rawSuggestions: UnifiedMentionOption[] = [];
  if (mention) {
    const term = mention.term.toLowerCase();
    for (const doc of docs.data?.docs ?? []) {
      if (!doc.archivedAt && doc.title.toLowerCase().includes(term)) rawSuggestions.push({ type: "doc", id: doc.id, name: doc.title });
    }
    for (const member of members) {
      if (member.name.toLowerCase().includes(term)) {
        rawSuggestions.push({ type: "member", id: member.userId, name: member.name, avatar: member.avatar });
      }
    }
    for (const project of projects.data?.projects ?? []) {
      if (project.name.toLowerCase().includes(term)) {
        rawSuggestions.push({ type: "project", id: project.id, name: project.name });
      }
    }
    if (comment) {
      const activeAgents = guest ? [] : (agents.data?.agents ?? []).filter(agent => !agent.archivedAt);
      for (const agent of activeAgents) {
        if (agent.name.toLowerCase().includes(term)) {
          rawSuggestions.push({
            type: "agent", id: agent.id, name: agent.name, workload: workload.get(agent.id),
            isChiefOfStaff: agent.isChiefOfStaff, avatar: agent.avatar,
          });
        }
      }
      const activeAgentIds = new Set(activeAgents.map(agent => agent.id));
      for (const squad of guest ? [] : squads.data?.squads ?? []) {
        if (comment !== "discussion" && !squad.archivedAt && activeAgentIds.has(squad.leaderAgentId) && squad.name.toLowerCase().includes(term)) {
          rawSuggestions.push({ type: "squad", id: squad.id, name: squad.name });
        }
      }
      for (const issue of issues.data?.issues ?? []) {
        if (issue.identifier.toLowerCase().includes(term) || issue.title.toLowerCase().includes(term)) {
          rawSuggestions.push({
            type: "issue", id: issue.id, name: issue.title, secondary: issue.identifier,
            insertLabel: `${issue.identifier} ${issue.title}`,
          });
        }
      }
      for (const workflow of workflows.data?.workflows ?? []) {
        if (workflow.name.toLowerCase().includes(term)) {
          rawSuggestions.push({ type: "workflow", id: workflow.id, name: workflow.name });
        }
      }
    }
  }
  const { flat: suggestions } = groupMentionOptions(rawSuggestions, COMMENT_MENTION_ORDER);
  const agentSkills = useQueries({
    queries: routedAgents.map(agentId => ({ ...agentSkillsQueryOptions(api, id, agentId), enabled: !!slash })),
  });
  const skillOptions = slash ? commentSkillOptions(slash.term, agentSkills.map(query => query.data?.skills ?? [])) : [];
  const skillsOpen = skillOptions.length > 0 && !pending && !preview;
  const open = suggestions.length > 0 && !pending && !preview;
  const listCount = open ? suggestions.length : skillsOpen ? skillOptions.length : 0;
  const activeIndex = Math.min(active, listCount - 1);

  useLayoutEffect(() => {
    const prior = previous.current;
    previous.current = { markdown, parsed: { text: shown.text, ranges: shown.ranges } };
    if (prior.markdown === markdown && prior.parsed.text !== shown.text) {
      const start = remapMentionOffset(prior.parsed, shown, selection.current.start);
      const end = remapMentionOffset(prior.parsed, shown, selection.current.end);
      selection.current = { start, end };
      restore.current = false;
      textarea.current?.setSelectionRange(start, end);
      setMention(current => current ? {
        ...current,
        start: remapMentionOffset(prior.parsed, shown, current.start),
        end: remapMentionOffset(prior.parsed, shown, current.end),
      } : undefined);
      return;
    }
    if (!restore.current) return;
    restore.current = false;
    textarea.current?.setSelectionRange(selection.current.start, selection.current.end);
  });

  function change(next: string, caret?: number, picked?: { start: number; end: number; option: UnifiedMentionOption }) {
    text.current = next;
    const edited = editMentionText(latestParsed.current, next, caret, picked);
    latestParsed.current = edited;
    const serialized = serializeMentionText(edited);
    setMarkdown(serialized);
    setInvalid(undefined);
    onMarkdownChange?.(serialized);
    onDraftChange?.();
  }

  function capture(control: HTMLTextAreaElement, findMention: boolean) {
    const { selectionStart, selectionEnd, value } = control;
    selection.current = { start: selectionStart, end: selectionEnd };
    if (!findMention) {
      const keep = <T extends { end: number }>(previous: T | undefined) =>
        selectionStart === selectionEnd && selectionEnd === previous?.end ? previous : undefined;
      setMention(keep);
      setSlash(keep);
      return;
    }
    const next = detectComposerTrigger(value, selectionStart, selectionEnd, { allowSkill: routedAgents.length > 0 });
    const afterLink = latestParsed.current.ranges.some(range => range.start === next?.start && range.end < selectionEnd);
    setMention(next?.kind === "mention" && !afterLink ? next : undefined);
    setSlash(next?.kind === "skill" && next.term ? next : undefined);
    setActive(0);
  }

  function insert(source: string, at = selection.current, option?: UnifiedMentionOption) {
    const next = text.current.slice(0, at.start) + source + text.current.slice(at.end);
    const caret = at.start + source.length;
    selection.current = { start: caret, end: caret };
    restore.current = true;
    setMention(undefined);
    setSlash(undefined);
    change(next, caret, option ? { ...at, option } : undefined);
  }

  function insertAttachment(link: string) {
    const { start, end } = selection.current;
    insert(formatAttachmentInsertion(text.current.slice(0, start), text.current.slice(end), link));
  }

  function selectMention(option: UnifiedMentionOption) {
    if (!mention) return;
    insert(shown.insertionFor(option), mention, option);
    textarea.current?.focus();
  }

  function selectSkill(skill: SkillSlashOption) {
    if (!slash) return;
    insert(`/${skill.name} `, slash);
    textarea.current?.focus();
  }

  function applyVoiceChunk(chunk: string) {
    const trimmed = chunk.trim();
    if (!trimmed) return;
    const at = selection.current;
    const before = text.current.slice(0, at.start);
    const needsSpace = before.length > 0 && !/\s$/u.test(before);
    insert(needsSpace ? ` ${trimmed}` : trimmed, at);
    textarea.current?.focus();
  }

  function handleVoiceTranscript(dictated: string) {
    const trimmed = dictated.trim();
    if (!trimmed) return;
    if (composing.current) {
      pendingDictation.current.push(trimmed);
      return;
    }
    applyVoiceChunk(trimmed);
  }

  function flushPendingDictation() {
    if (pendingDictation.current.length === 0) return;
    const combined = pendingDictation.current.splice(0).join(" ");
    const endPos = text.current.length;
    selection.current = { start: endPos, end: endPos };
    applyVoiceChunk(combined);
  }

  const removeLink = (source: string) => {
    change(text.current.replaceAll(source, ""));
    const caret = Math.min(selection.current.start, text.current.length);
    selection.current = { start: caret, end: caret };
    restore.current = true;
  };
  const submitDisabled = files.some(file => file.busy || !file.attachment || file.error);
  const issueComment = comment === "create" || comment === "edit";
  // A comment stored before the limit may be saved again as long as the edit does not grow it.
  const commentLimit = comment === "edit" ? Math.max(COMMENT_BODY_MAX_CHARS, [...initial].length) : COMMENT_BODY_MAX_CHARS;

  function submitForm() {
    if (pending || submitDisabled) return;
    if (required && !value.trim()) {
      setInvalid(t("issueCommentRequired"));
      return;
    }
    const length = [...markdown].length;
    if (issueComment && length > commentLimit) {
      setInvalid(t("commentBodyTooLong", { limit: COMMENT_BODY_MAX_CHARS, count: length }));
      return;
    }
    if (length > limit) {
      setInvalid(t("issueMarkdownTooLong"));
      return;
    }
    setMention(undefined);
    setSlash(undefined);
    const ids = files.flatMap(file => file.file && file.attachment ? [file.attachment.id] : []);
    void (note ? onSubmit(markdown, ids, true) : onSubmit(markdown, ids));
  }

  const recipients = comment === "create" && !guest && <Suspense fallback={null}>
    <CommentRecipientChip issueId={issueId} body={markdown} replyToId={replyToId}
      assignee={assignee} agents={recipientAgents ?? agents.data?.agents} note={note} disabled={pending}
      onNoteChange={value => { setNote(value); onDraftChange?.(); }} onRoutedAgents={setRoutedAgents} />
  </Suspense>;
  const compactToolbarActions = <>
    {recipients}
    <div className="ml-auto flex shrink-0 flex-wrap items-center gap-2">
      {!preview && (
        <VoiceDictationButton
          workspaceId={id}
          knownTerms={knownVoiceTerms}
          disabled={pending}
          onTranscript={handleVoiceTranscript}
        />
      )}
      {previewBase !== undefined && <Button variant="ghost" size="sm" disabled={pending} onClick={() => {
        setPreview(!preview);
        setMention(undefined);
      }}>{t(preview ? "issueEditMarkdown" : "issuePreview")}</Button>}
      {onCancel && <Button variant="ghost" size="sm" disabled={pending} onClick={onCancel}>{t("cancel")}</Button>}
      <Button type="submit" size="sm" loading={pending} disabled={submitDisabled}>
        {submitLabel}
      </Button>
    </div>
  </>;

  return <form
    className={`grid min-w-0 transition-colors ${compact ? "gap-2" : "gap-3"} ${
      dragging ? "rounded-panel bg-info-surface/35 ring-2 ring-action/40" : ""
    }`}
    onDragOver={event => {
      if (!allowUploads || pending || preview || !event.dataTransfer.types.includes("Files")) return;
      event.preventDefault();
      if (!dragging) setDragging(true);
    }}
    onDragLeave={event => {
      if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false);
    }}
    onDrop={event => {
      if (!allowUploads || pending || preview) return;
      const dropped = Array.from(event.dataTransfer.files);
      setDragging(false);
      if (dropped.length === 0) return;
      event.preventDefault();
      addFilesRef.current?.(dropped);
    }}
    onSubmit={event => {
      event.preventDefault();
      submitForm();
    }}
  >
    {preview ? (value ? <Markdown source={markdown} slug={slug} members={members} agents={agents.data?.agents}
      squads={squads.data?.squads} projects={projects.data?.projects} workflows={workflows.data?.workflows}
      membersReady={membersReady} membersTruncated={membersTruncated} apiBase={previewBase} /> :
      <p className="text-muted">{t("issueDescriptionEmpty")}</p>) : <Field label={label} hideLabel={compact} error={invalid ?? error} hint={!compact && comment === "create" ? t("commentNoteHint") : undefined}>
      {props => <div className="relative">
        <MentionHighlight text={value} ranges={shown.ranges} input={textarea}>
          <Textarea {...props} ref={textarea} autoFocus={autoFocus} rows={compact ? 2 : previewBase === undefined ? 3 : 7}
            placeholder={compact ? label : undefined}
            className={compact ? "min-h-[3.25rem]! max-h-44 resize-y" : undefined}
            value={value} disabled={pending} aria-autocomplete="list" aria-haspopup="listbox"
            aria-controls={listCount ? listId : undefined} aria-activedescendant={listCount ? `${listId}-${activeIndex}` : undefined}
            onCompositionStart={() => {
              composing.current = true;
            }}
            onCompositionEnd={event => {
              composing.current = false;
              text.current = event.currentTarget.value;
              flushPendingDictation();
            }}
            onChange={event => {
              change(event.target.value, event.target.selectionStart);
              capture(event.target, true);
            }}
            onSelect={event => {
              // React can report the caret from before an insertion in the same event that made it.
              // The caret waiting to be restored is the newer one.
              if (!restore.current) capture(event.currentTarget, false);
            }}
            onBlur={() => {
              setMention(undefined);
              setSlash(undefined);
            }}
            onPaste={event => {
              if (!allowUploads || pending) return;
              const pastedFiles: File[] = [];
              if (event.clipboardData?.files?.length) {
                pastedFiles.push(...Array.from(event.clipboardData.files));
              } else if (event.clipboardData?.items?.length) {
                for (const item of Array.from(event.clipboardData.items)) {
                  if (item.kind === "file") {
                    const file = item.getAsFile();
                    if (file) pastedFiles.push(file);
                  }
                }
              }
              if (pastedFiles.length > 0) {
                event.preventDefault();
                addFilesRef.current?.(pastedFiles);
              }
            }}
            onKeyDown={event => {
              if (event.nativeEvent.isComposing || composing.current) return;
              const discussion = comment === "discussion";
              const menu = listCount > 0;
              const shortcut = (event.metaKey || event.ctrlKey) && (discussion || !menu);
              if (event.key === "Enter" && (shortcut || discussion && !menu && !event.shiftKey && !event.altKey)) {
                event.preventDefault();
                if (!event.repeat) submitForm();
                return;
              }
              if (event.key === "Escape" && !menu && !pending && onCancel) {
                if (markdown === initial && files.every(f => !f.file)) {
                  event.preventDefault();
                  event.stopPropagation();
                  onCancel();
                  return;
                }
              }
              if (!menu) return;
              if (event.key === "Escape") {
                event.preventDefault();
                setMention(undefined);
                setSlash(undefined);
              } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                event.preventDefault();
                const direction = event.key === "ArrowDown" ? 1 : -1;
                setActive((activeIndex + direction + listCount) % listCount);
              } else if (event.key === "Enter" && (!discussion || !event.shiftKey && !event.altKey)) {
                event.preventDefault();
                const option = suggestions[activeIndex];
                const skill = skillOptions[activeIndex];
                if (open && option) selectMention(option);
                else if (skill) selectSkill(skill);
              }
            }} />
        </MentionHighlight>
        <UnifiedComposerPopover
          mode="mention"
          id={listId}
          options={open ? suggestions : []}
          activeIndex={activeIndex}
          onSelect={selectMention}
          groupOrder={COMMENT_MENTION_ORDER}
          showGroups={!!comment}
          extended={!!comment}
          placement="below"
        />
        {skillsOpen && !open && <UnifiedComposerPopover mode="skill" id={listId} skills={skillOptions}
          activeIndex={activeIndex} onSelect={selectSkill} placement="below" />}
      </div>}
    </Field>}
    {preview && (invalid ?? error) && <p role="alert" className="text-caption text-error">{invalid ?? error}</p>}
    {statusHint && <p className="text-caption text-muted">{statusHint}</p>}
    {compact ? (allowUploads ? <DraftUploads issueId={issueId} files={files} initialFiles={initialFiles} addFilesRef={addFilesRef} compact onChange={nextFiles => {
      setFiles(nextFiles);
      onDraftChange?.();
    }} insert={insertAttachment} disabled={pending}
      onRemoveStoredAttachment={onRemoveStoredAttachment}
      removeLink={removeLink}
      actions={compactToolbarActions} /> : <div className="flex flex-wrap items-center gap-2">
        {compactToolbarActions}
      </div>) : <>
      {allowUploads && <DraftUploads issueId={issueId} files={files} initialFiles={initialFiles} addFilesRef={addFilesRef} onChange={nextFiles => {
        setFiles(nextFiles);
        onDraftChange?.();
      }} insert={insertAttachment} disabled={pending}
        onRemoveStoredAttachment={onRemoveStoredAttachment}
        removeLink={removeLink} />}
      <div className="flex flex-wrap items-center gap-2">
        {recipients}
        <Button type="submit" loading={pending} disabled={submitDisabled}>
          {submitLabel}
        </Button>
        {previewBase !== undefined && <Button variant="ghost" disabled={pending} onClick={() => {
          setPreview(!preview);
          setMention(undefined);
        }}>{t(preview ? "issueEditMarkdown" : "issuePreview")}</Button>}
        {!preview && (
          <VoiceDictationButton
            workspaceId={id}
            knownTerms={knownVoiceTerms}
            disabled={pending}
            onTranscript={handleVoiceTranscript}
          />
        )}
        {onCancel && <Button variant="ghost" disabled={pending} onClick={onCancel}>{t("cancel")}</Button>}
      </div>
    </>}
  </form>;
}
