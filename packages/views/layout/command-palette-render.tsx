import { paths, type SearchCategory, type ThemePreference } from "@baton/core";
import {
  BadgeRibbonIcon, BotIcon, CheckIcon, ChecklistIcon, Icon, InboxIcon,
  MonitorIcon, MoonIcon, ProjectBoardIcon, SpeechIcon, SunIcon, TeamIcon, TerminalIcon,
} from "@baton/ui";
import type { MouseEvent, ReactNode } from "react";
import { t, type MessageKey } from "../i18n";
import { findHighlightRanges } from "./command-palette-matching";

export type GroupKey =
  | "context"
  | "recent"
  | "actions"
  | "pages"
  | "issues"
  | "comments"
  | "docs"
  | "chats"
  | "projects"
  | "views"
  | "members"
  | "agents"
  | "squads"
  | "autopilots"
  | "skills"
  | "workspaces";

export const SEARCH_CATEGORIES: readonly { value: SearchCategory; labelKey: MessageKey }[] = [
  { value: "all", labelKey: "commandSearchCategoryAll" },
  { value: "issue", labelKey: "commandSearchCategoryIssues" },
  { value: "comment", labelKey: "commandSearchCategoryComments" },
  { value: "doc", labelKey: "commandSearchCategoryDocs" },
  { value: "chat", labelKey: "commandSearchCategoryChats" },
  { value: "project", labelKey: "commandSearchCategoryProjects" },
];

export type Command = {
  id: string;
  group: GroupKey;
  label: string;
  icon?: () => ReactNode;
  /** Monospace prefix such as an issue identifier. */
  code?: string;
  detail?: string;
  snippet?: string;
  matchRanges?: ReadonlyArray<readonly [number, number]>;
  current?: boolean;
  hasSubpage?: boolean;
  /** Target URL when this item can be opened in a new browser tab with Cmd/Ctrl+Enter. */
  href?: string;
  score?: number;
  run: () => void;
};

export type PageEntry = {
  key: string;
  label: string;
  keywords: string;
  href: (slug: string) => string;
  icon: () => ReactNode;
};

export function DocsBookIcon() {
  return (
    <Icon>
      <path d="M5.5 4.5A2 2 0 0 1 7.5 2.5h11v17h-11a2 2 0 0 0-2 2v-17Z" />
      <path d="M5.5 19.5h13v2h-11a2 2 0 0 1-2-2Z" />
      <path d="M9 7.5h6M9 11h6" />
    </Icon>
  );
}

export function DashboardChartIcon() {
  return (
    <Icon>
      <path d="M4 19.5h16M7.5 16v-5M12 16V7.5M16.5 16v-8" />
    </Icon>
  );
}

export function UserPersonIcon() {
  return (
    <Icon>
      <circle cx="12" cy="8" r="4" />
      <path d="M4.5 20a7.5 7.5 0 0 1 15 0" />
    </Icon>
  );
}

export function LayersIcon() {
  return (
    <Icon>
      <path d="m12 3 9 4.5-9 4.5-9-4.5L12 3Z" />
      <path d="m3 12 9 4.5 9-4.5M3 16.5 12 21l9-4.5" />
    </Icon>
  );
}

export function BoltIcon() {
  return (
    <Icon>
      <path d="M13 2 4.5 13.5h6.5L10 22l9.5-12H13l0-8Z" />
    </Icon>
  );
}

/** The pages a guest may open; the rest belong to members (chats, the workforce, dashboards and saved views). */
export const guestPageKeys: ReadonlySet<string> = new Set(["issues", "inbox", "myIssues", "projects", "docs"]);

export const basePageEntries: readonly PageEntry[] = [
  { key: "issues", get label() { return t("issues"); }, keywords: "issues tasks board", href: paths.issues, icon: ChecklistIcon },
  { key: "dashboard", get label() { return t("navDashboard"); }, keywords: "dashboard analytics operations metrics overview", href: paths.dashboard, icon: DashboardChartIcon },
  { key: "inbox", get label() { return t("inboxTitle"); }, get keywords() { return `inbox notifications unread ${t("commandKeywordsInbox")}`; }, href: paths.inbox, icon: InboxIcon },
  { key: "myIssues", get label() { return t("myIssues"); }, get keywords() { return `my issues assigned created ${t("commandKeywordsMyIssues")}`; }, href: paths.myIssues, icon: InboxIcon },
  { key: "myReviews", get label() { return t("myReviews"); }, get keywords() { return `review ${t("commandKeywordsMyReviews")}`; }, href: paths.myReviews, icon: InboxIcon },
  { key: "views", get label() { return t("navAllViews"); }, get keywords() { return `views saved filters ${t("commandGroupViews")}`; }, href: paths.views, icon: LayersIcon },
  { key: "projects", get label() { return t("projects"); }, keywords: "projects", href: paths.projects, icon: ProjectBoardIcon },
  { key: "docs", get label() { return t("navDocs"); }, get keywords() { return `docs documents wiki knowledge base ${t("commandKeywordsDocs")}`; }, href: paths.docs, icon: DocsBookIcon },
  { key: "chats", get label() { return t("navChats"); }, keywords: "chats conversations messages", href: paths.chats, icon: SpeechIcon },
  { key: "agents", get label() { return t("agents"); }, keywords: "agents bots", href: paths.agents, icon: BotIcon },
  { key: "squads", get label() { return t("squads"); }, keywords: "squads teams", href: paths.squads, icon: TeamIcon },
  { key: "skills", get label() { return t("skills"); }, keywords: "skills", href: paths.skills, icon: BadgeRibbonIcon },
  { key: "runtimes", get label() { return t("runtimes"); }, keywords: "runtimes machines daemons", href: paths.runtimes, icon: TerminalIcon },
];

const themeKeywords = () => `theme appearance ${t("commandKeywordsTheme")}`;
export const themeEntries: readonly { value: ThemePreference; label: string; keywords: string; icon: () => ReactNode }[] = [
  { value: "light", get label() { return t("commandSwitchLight"); }, get keywords() { return `${themeKeywords()} light ${t("commandKeywordsLight")}`; }, icon: SunIcon },
  { value: "dark", get label() { return t("commandSwitchDark"); }, get keywords() { return `${themeKeywords()} dark night ${t("commandKeywordsDark")}`; }, icon: MoonIcon },
  { value: "system", get label() { return t("commandSwitchSystem"); }, get keywords() { return `${themeKeywords()} system auto ${t("commandKeywordsSystem")}`; }, icon: MonitorIcon },
];

export function openHrefInNewTab(href: string) {
  window.open(href, "_blank", "noopener,noreferrer");
}

/** Highlights UTF-8 code-point ranges in `snippet` with `<mark>` elements (never `dangerouslySetInnerHTML`). */
export function renderHighlightedSnippet(
  snippet: string,
  matchRanges: ReadonlyArray<readonly [number, number]>,
): ReactNode {
  if (!snippet) return null;
  if (!matchRanges.length) return snippet;
  const codePoints = Array.from(snippet);
  const len = codePoints.length;
  const clamped = matchRanges
    .map(([rawStart, rawEnd]) => [
      Math.max(0, Math.min(len, rawStart)),
      Math.max(0, Math.min(len, rawEnd)),
    ] as [number, number])
    .filter(([start, end]) => end > start)
    .sort((a, b) => a[0] - b[0] || a[1] - b[1]);

  if (!clamped.length) return snippet;

  const merged: Array<[number, number]> = [];
  for (const [start, end] of clamped) {
    const prev = merged.at(-1);
    if (prev && start <= prev[1]) {
      prev[1] = Math.max(prev[1], end);
    } else {
      merged.push([start, end]);
    }
  }

  const nodes: ReactNode[] = [];
  let cursor = 0;
  for (const [start, end] of merged) {
    if (start > cursor) {
      nodes.push(codePoints.slice(cursor, start).join(""));
    }
    nodes.push(
      <mark key={`${start}-${end}`} className="rounded-xs bg-warning-surface px-0.5 text-ink">
        {codePoints.slice(start, end).join("")}
      </mark>,
    );
    cursor = end;
  }
  if (cursor < len) {
    nodes.push(codePoints.slice(cursor).join(""));
  }
  return nodes;
}

export function HighlightedText({ text, query }: { text: string; query: string }) {
  if (!query) return text;
  const ranges = findHighlightRanges(text, query);
  if (!ranges.length) return text;
  return <>{renderHighlightedSnippet(text, ranges)}</>;
}

export function CommandRow({ id, command, query, selected, onClose, onHover }: {
  id: string;
  command: Command;
  query: string;
  selected: boolean;
  onClose: () => void;
  onHover: () => void;
}) {
  const { icon: Glyph, code, label, detail, snippet, matchRanges, current, hasSubpage, href, run } = command;

  function handleClick(event: MouseEvent<HTMLDivElement>) {
    if ((event.metaKey || event.ctrlKey) && href) {
      event.preventDefault();
      openHrefInNewTab(href);
      onClose();
      return;
    }
    run();
  }

  return (
    <div id={id} role="option" aria-selected={selected} tabIndex={-1}
      title={code ? `${t("commandOpenIssue")} ${code}` : undefined}
      // Keep focus in the search field so keyboard navigation continues after pointer use.
      onMouseDown={event => event.preventDefault()}
      onMouseMove={onHover}
      onClick={handleClick}
      className={`grid min-h-9 cursor-pointer gap-0.5 rounded-control px-2.5 py-1.5 text-[13.5px] transition-colors ${
        selected ? "bg-surface-subtle text-ink" : "text-ink/90"}`}>
      <div className="flex min-w-0 items-center gap-2.5">
        {Glyph && <span className={selected ? "text-ink" : "text-muted"}><Glyph /></span>}
        {code && (
          <span className="shrink-0 font-mono text-caption text-muted">
            <HighlightedText text={code} query={query} />
          </span>
        )}
        <span className="min-w-0 flex-1 truncate">
          <HighlightedText text={label} query={query} />
        </span>
        {detail && (
          <span className="max-w-[45%] shrink-0 truncate text-caption text-muted">
            <HighlightedText text={detail} query={query} />
          </span>
        )}
        {hasSubpage && (
          <span aria-hidden="true" className="shrink-0 text-caption text-muted">›</span>
        )}
        {current && (
          <span aria-hidden="true" title={t("commandActiveTheme")} className="flex items-center gap-1 text-[11.5px] text-muted">
            <CheckIcon />
            {t("commandActiveTheme")}
          </span>
        )}
      </div>
      {snippet && (
        <p className="truncate pl-6 text-caption text-muted">
          {renderHighlightedSnippet(snippet, matchRanges ?? [])}
        </p>
      )}
    </div>
  );
}
