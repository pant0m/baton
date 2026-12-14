"use client";

import {
  autopilotsQueryOptions, inboxCountQueryOptions, issueQueryOptions, issueSearchQueryOptions,
  membersQueryOptions, pinsQueryOptions, projectQueryOptions, projectsQueryOptions,
  savedIssueViewsQueryOptions, skillsQueryOptions, statusesQueryOptions, useCreatePinMutation,
  useDeletePinMutation, useMarkAllInboxReadMutation, useSetIssueSubscribedMutation,
  workspaceSearchQueryOptions, type IssueDetail, type Project, type SearchCategory,
} from "@baton/core";
import { Badge, Callout, dialogMotionClassName, SearchIcon, useCopy, useModalDialog } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useRecentWorkPages, workPageFromPath } from "../platform/current-work-page";
import { useDesktopBridge, usePublicServerUrl } from "../platform/desktop-bridge";
import { useNavigation } from "../platform/navigation";
import { useOnboardingGuide } from "../platform/onboarding-guide";
import type { QuickChatOpenOptions } from "../platform/quick-chat";
import { useTheme } from "../platform/theme-provider";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { getSettingsSections } from "../settings/settings-sections";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { useOptionalIssueView } from "../shared/issue-view-provider";
import {
  appendContextAndNavigationCommands,
  appendServerSearchCommands,
  appendWorkspaceEntityCommands,
  scopeBadgeLabel,
} from "./command-palette-commands";
import { CommandPaletteFooter } from "./command-palette-footer";
import { isExactWorkspaceIdentifier, parseSearchScope, type SearchScope } from "./command-palette-matching";
import {
  basePageEntries, CommandRow, guestPageKeys, HighlightedText, openHrefInNewTab,
  SEARCH_CATEGORIES, type Command, type GroupKey, type PageEntry,
} from "./command-palette-render";
import { SubpageCheckmark, subpageTitle, useSubpageOptions, type CommandPaletteSubpage } from "./command-palette-subpages";

export { renderHighlightedSnippet } from "./command-palette-render";
export type { CommandPaletteSubpage } from "./command-palette-subpages";

const SEARCH_DEBOUNCE_MS = 180;
const ISSUE_LIMIT = 8;
const WORKSPACE_SEARCH_LIMIT = 24;

function useDebounced(value: string, delay: number): string {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    if (delay <= 0) {
      setDebounced(value);
      return;
    }
    const timer = setTimeout(() => setDebounced(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

export function CommandPalette({ onClose, onCreateIssue, onOpenQuickChat, initialPage }: {
  onClose: () => void;
  onCreateIssue: () => void;
  /** Present only inside the app shell, which owns the quick-chat drawer. */
  onOpenQuickChat?: (options?: QuickChatOpenOptions) => void;
  /** Optional subpage to open directly (e.g. from issue detail single-key shortcuts). */
  initialPage?: CommandPaletteSubpage;
}) {
  const language = useLanguage();
  const api = useApi();
  const { me } = useAuth();
  const workspace = useWorkspace();
  const guest = useIsGuest();
  const { pathname, search, push } = useNavigation();
  const { reopen } = useOnboardingGuide();
  const { theme, setTheme } = useTheme();
  const hasDesktop = useDesktopBridge() !== null;
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const issueView = useOptionalIssueView(workspace.id);

  const pageEntries = useMemo<readonly PageEntry[]>(() => [
    ...basePageEntries.filter(entry => !guest || guestPageKeys.has(entry.key)),
    ...getSettingsSections(hasDesktop, guest).map(({ key, labelKey, keywords, href, icon }) => ({
      key, label: t(labelKey), keywords, href, icon,
    })),
  ], [hasDesktop, guest, language]);

  const modal = useModalDialog({ onClose });
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState<SearchCategory>("all");
  const [activeIndex, setActiveIndex] = useState(0);
  const [subpage, setSubpage] = useState<CommandPaletteSubpage | null>(initialPage ?? null);
  const [actionError, setActionError] = useState<string>();

  // Detect active issue or project route for contextual commands and recent items.
  const currentRef = useMemo(() => workPageFromPath(pathname, workspace.slug), [pathname, workspace.slug]);
  const currentIssueQuery = useQuery({
    ...issueQueryOptions(api, workspace.id, currentRef?.id ?? ""),
    enabled: currentRef?.type === "issue",
    retry: false,
  });
  const currentProjectQuery = useQuery({
    ...projectQueryOptions(api, workspace.id, currentRef?.id ?? ""),
    enabled: currentRef?.type === "project",
    retry: false,
  });
  const currentIssue: IssueDetail | undefined = currentRef?.type === "issue" ? currentIssueQuery.data : undefined;
  const currentIssueIdentifier = currentRef?.type === "issue" ? currentIssue?.identifier ?? currentRef.id.toUpperCase() : undefined;
  const currentProject: Project | undefined = currentRef?.type === "project" ? currentProjectQuery.data : undefined;

  const { scope, text: searchText } = subpage ? { scope: "all" as SearchScope, text: query.trim() } : parseSearchScope(query);
  const trimmed = query.trim();
  const effectiveCategory: SearchCategory = scope === "issues"
    ? "issue"
    : scope === "all" && trimmed.length > 0
      ? category
      : "all";
  const serverQueryEnabled = !subpage && (scope === "all" || scope === "issues") && searchText.length > 0;
  const debounceMs = isExactWorkspaceIdentifier(searchText, workspace.issuePrefix) ? 0 : SEARCH_DEBOUNCE_MS;
  const debounced = useDebounced(serverQueryEnabled ? searchText : "", debounceMs);
  const terms = searchText.toLocaleLowerCase().split(/\s+/u).filter(Boolean);

  const workspaceSearch = useQuery({
    ...workspaceSearchQueryOptions(api, workspace.id, {
      q: debounced,
      category: effectiveCategory,
      limit: WORKSPACE_SEARCH_LIMIT,
    }),
    enabled: serverQueryEnabled && debounced.length > 0,
    retry: false,
    staleTime: 10_000,
  });
  const issueSearch = useQuery({
    ...issueSearchQueryOptions(api, workspace.id, debounced, ISSUE_LIMIT),
    enabled: serverQueryEnabled && debounced.length > 0 && (effectiveCategory === "all" || effectiveCategory === "issue") && workspaceSearch.isError,
    staleTime: 10_000,
  });

  const statuses = useQuery({ ...statusesQueryOptions(api, workspace.id), retry: false });
  const projects = useQuery({ ...projectsQueryOptions(api, workspace.id), retry: false });
  const skills = useQuery({ ...skillsQueryOptions(api, workspace.id), enabled: !guest, retry: false });
  const agents = useWorkspaceAgents(!guest);
  const squads = useWorkspaceSquads(!guest);

  const needsPeopleLookup = !guest && !subpage && (scope === "people" || (scope === "all" && searchText.length > 0));
  const membersQuery = useQuery({
    ...membersQueryOptions(api, workspace.id),
    enabled: needsPeopleLookup,
    retry: false,
  });
  const viewsQuery = useQuery({
    ...savedIssueViewsQueryOptions(api, workspace.id),
    enabled: !guest && !subpage && scope === "all" && searchText.length > 0,
    retry: false,
  });
  const autopilotsQuery = useQuery({
    ...autopilotsQueryOptions(api, workspace.id),
    enabled: !guest && !subpage && scope === "all" && searchText.length > 0,
    retry: false,
  });
  const pinsQuery = useQuery({
    ...pinsQueryOptions(api, workspace.id),
    enabled: Boolean(currentIssue || currentProject),
    retry: false,
  });
  const inboxQuery = useQuery({
    ...inboxCountQueryOptions(api, workspace.id),
    enabled: !subpage && scope !== "issues" && scope !== "people",
    retry: false,
  });

  const recentPages = useRecentWorkPages(me.user.id, !subpage && !trimmed, currentRef);
  const createPin = useCreatePinMutation(api, workspace.id);
  const deletePin = useDeletePinMutation(api, workspace.id);
  const setSubscribed = useSetIssueSubscribedMutation(api, workspace.id);
  const markAllInboxRead = useMarkAllInboxReadMutation(api, workspace.id);

  const subpageState = useSubpageOptions({
    page: subpage,
    query,
    issue: currentIssue,
    project: currentProject,
    onDone: onClose,
    onError: setActionError,
  });

  useLayoutEffect(() => inputRef.current?.focus(), [subpage]);

  const go = (href: string) => () => {
    onClose();
    push(href);
    if (href.includes("#") && typeof window !== "undefined") {
      // SPA pushes don't emit hashchange, and the web router may commit the URL after this handler.
      window.dispatchEvent(new HashChangeEvent("hashchange", { newURL: new URL(href, window.location.href).href }));
    }
  };

  const enterSubpage = (next: CommandPaletteSubpage) => () => {
    setActionError(undefined);
    setSubpage(next);
    setQuery("");
    setActiveIndex(0);
  };

  const copyAbsoluteUrl = (path: string) => () => {
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    void copy(`${base}${path}`);
    onClose();
  };

  const pins = pinsQuery.data?.pins ?? [];
  const isCurrentIssuePinned = Boolean(currentIssue && pins.some(pin => pin.itemType === "issue" && pin.itemId === currentIssue.id));
  const isCurrentProjectPinned = Boolean(currentProject && pins.some(pin => pin.itemType === "project" && pin.itemId === currentProject.id));

  async function runWithError(work: () => Promise<unknown>) {
    setActionError(undefined);
    try {
      await work();
      onClose();
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  const contextLabel = currentIssue ? currentIssue.identifier : currentProject ? currentProject.name : "";
  const groupLabels: Record<GroupKey, string> = {
    context: contextLabel,
    recent: t("commandGroupRecent"),
    actions: t("commandGroupActions"),
    pages: t("commandGroupPages"),
    issues: t("commandGroupIssues"),
    comments: t("commandGroupComments"),
    docs: t("commandGroupDocs"),
    chats: t("commandGroupChats"),
    projects: t("commandGroupProjects"),
    views: t("commandGroupViews"),
    members: t("commandGroupMembers"),
    agents: t("commandGroupAgents"),
    squads: t("commandGroupSquads"),
    autopilots: t("commandGroupAutopilots"),
    skills: t("commandGroupSkills"),
    workspaces: t("commandGroupWorkspaces"),
  };

  const commands: Command[] = [];
  const commandsAllowed = !subpage && (scope === "all" || scope === "commands") && effectiveCategory === "all";

  if (commandsAllowed) {
    appendContextAndNavigationCommands(commands, {
      workspace,
      guest,
      searchText,
      trimmed,
      scope,
      currentIssue,
      currentProject,
      isCurrentIssuePinned,
      isCurrentProjectPinned,
      recentPages,
      unreadInboxCount: inboxQuery.data?.unreadCount ?? 0,
      theme,
      pageEntries,
      onCreateIssue,
      onOpenQuickChat,
      onClose,
      push,
      go,
      enterSubpage,
      copyAbsoluteUrl,
      copyText: copy,
      setTheme,
      reopenGuide: reopen,
      runWithError,
      toggleIssueSubscribed: issue => setSubscribed.mutateAsync({ id: issue.id, subscribed: !issue.subscribed }),
      toggleIssuePin: issue => isCurrentIssuePinned
        ? deletePin.mutateAsync({ itemType: "issue", itemId: issue.id })
        : createPin.mutateAsync({ itemType: "issue", itemId: issue.id }),
      toggleProjectPin: project => isCurrentProjectPinned
        ? deletePin.mutateAsync({ itemType: "project", itemId: project.id })
        : createPin.mutateAsync({ itemType: "project", itemId: project.id }),
      markAllInboxRead: () => markAllInboxRead.mutateAsync(),
    });
  }

  const querySettled = Boolean(serverQueryEnabled && debounced && debounced === searchText);
  const useFallbackSearch = workspaceSearch.isError;
  const searchingWorkspace = serverQueryEnabled && (
    debounced !== searchText
    || workspaceSearch.isFetching
    || (useFallbackSearch && issueSearch.isFetching)
  );

  const statusByKey = new Map(statuses.data?.statuses.map(status => [status.key, status]));
  appendServerSearchCommands(commands, {
    slug: workspace.slug,
    pathname,
    search,
    currentIssueIdentifier,
    searchText,
    effectiveCategory,
    querySettled,
    workspaceSearchResults: workspaceSearch.isSuccess ? workspaceSearch.data.results : undefined,
    useFallbackSearch,
    fallbackIssues: issueSearch.data?.issues,
    statusByKey,
    go,
  });

  if (!subpage) {
    appendWorkspaceEntityCommands(commands, {
      workspace,
      allWorkspaces: me.workspaces,
      guest,
      scope,
      searchText,
      terms,
      effectiveCategory,
      workspaceSearchSucceeded: workspaceSearch.isSuccess,
      useFallbackSearch,
      members: membersQuery.data?.members ?? [],
      agents: agents.data?.agents ?? [],
      squads: squads.data?.squads ?? [],
      projects: projects.data?.projects ?? [],
      savedViews: viewsQuery.data?.views ?? [],
      autopilots: autopilotsQuery.data?.autopilots ?? [],
      skills: skills.data?.skills ?? [],
      issueView,
      onOpenQuickChat,
      onClose,
      push,
      go,
    });
  }

  const totalItems = subpage ? subpageState.options.length : commands.length;
  const active = totalItems === 0 ? -1 : Math.min(activeIndex, totalItems - 1);
  const optionId = (index: number) => `${listId}-option-${index}`;
  const activeId = active >= 0 ? optionId(active) : undefined;
  const activeCommand = !subpage && active >= 0 ? commands[active] : undefined;

  useEffect(() => {
    if (activeId) document.getElementById(activeId)?.scrollIntoView?.({ block: "nearest" });
  }, [activeId]);

  function popSubpage() {
    setActionError(undefined);
    if (initialPage && subpage === initialPage) {
      onClose();
      return;
    }
    setSubpage(null);
    setQuery("");
    setActiveIndex(0);
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;

    const isDown = event.key === "ArrowDown" || (event.ctrlKey && !event.metaKey && !event.altKey && event.key.toLowerCase() === "n");
    const isUp = event.key === "ArrowUp" || (event.ctrlKey && !event.metaKey && !event.altKey && event.key.toLowerCase() === "p");

    if (isDown || isUp) {
      event.preventDefault();
      if (totalItems === 0) return;
      const step = isDown ? 1 : -1;
      setActiveIndex((Math.max(active, 0) + step + totalItems) % totalItems);
    } else if (event.key === "Backspace" && subpage && query === "") {
      event.preventDefault();
      popSubpage();
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (active < 0) return;
      if (subpage) {
        void subpageState.options[active]?.run();
      } else {
        const chosen = commands[active];
        if (!chosen) return;
        if ((event.metaKey || event.ctrlKey) && chosen.href) {
          openHrefInNewTab(chosen.href);
          onClose();
        } else {
          chosen.run();
        }
      }
    } else if (event.key === "Escape") {
      event.preventDefault();
      if (subpage && !(initialPage && subpage === initialPage)) {
        popSubpage();
      } else {
        onClose();
      }
    }
  }

  const statusGroup: GroupKey = effectiveCategory === "comment"
    ? "comments"
    : effectiveCategory === "doc"
      ? "docs"
      : effectiveCategory === "chat"
        ? "chats"
        : effectiveCategory === "project"
          ? "projects"
          : "issues";

  const groups = (Object.keys(groupLabels) as GroupKey[])
    .map(group => ({ group, items: commands.flatMap((command, index) => command.group === group ? [{ command, index }] : []) }))
    .filter(({ group, items }) => items.length > 0 || (group === statusGroup && searchingWorkspace));

  const scopeBadge = !subpage ? scopeBadgeLabel(scope) : null;
  const showCategoryPills = !subpage && scope === "all" && trimmed.length > 0;

  return (
    <dialog {...modal} aria-label={t("commandPaletteLabel")}
      onClick={event => {
        if (event.target === event.currentTarget) onClose();
      }}
      className={`mx-auto mt-[12vh] max-h-[min(36rem,78vh)] w-[calc(100%-2rem)] max-w-xl flex-col overflow-hidden rounded-panel border border-divider
        bg-surface p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex ${dialogMotionClassName}`}>
      {subpage && (
        <div className="flex shrink-0 items-center gap-2 border-b border-divider bg-surface-subtle/40 px-3.5 py-2 text-caption">
          <button
            type="button"
            onClick={popSubpage}
            className="cursor-pointer rounded-control px-1.5 py-0.5 text-muted transition-colors hover:bg-surface-subtle hover:text-ink"
          >
            ← {t("commandSubpageBack")}
          </button>
          {contextLabel && (
            <>
              <span className="text-muted/60">/</span>
              <span className="truncate font-mono text-muted">{contextLabel}</span>
            </>
          )}
          <span className="text-muted/60">/</span>
          <span className="truncate font-medium text-ink">{subpageTitle(subpage)}</span>
        </div>
      )}
      <div className="flex shrink-0 items-center gap-2.5 border-b border-divider px-3.5">
        <span className="text-muted"><SearchIcon /></span>
        {scopeBadge && (
          <Badge tone="info" className="shrink-0">{scopeBadge}</Badge>
        )}
        <input ref={inputRef} type="text" role="combobox" aria-autocomplete="list" aria-expanded="true"
          aria-controls={listId} aria-activedescendant={activeId} aria-label={t("quickSearch")}
          placeholder={subpage ? t("commandSubpagePlaceholder") : t("quickSearchPlaceholder")}
          autoFocus autoComplete="off" spellCheck={false}
          value={query} onKeyDown={onKeyDown}
          onChange={event => {
            const nextValue = event.currentTarget.value;
            setQuery(nextValue);
            if (!nextValue.trim()) setCategory("all");
            setActiveIndex(0);
          }}
          className="h-12 min-w-0 flex-1 bg-transparent text-[14.5px] text-ink outline-none placeholder:text-muted" />
        <kbd aria-hidden="true" className="rounded border border-divider bg-surface-subtle px-1.5 py-0.5 font-mono text-[10.5px] leading-none text-muted">
          Esc
        </kbd>
      </div>
      {actionError && (
        <div className="shrink-0 border-b border-divider px-3.5 py-2">
          <Callout tone="warning" role="alert">{actionError}</Callout>
        </div>
      )}
      {showCategoryPills && (
        <div role="group" aria-label={t("commandSearchFilterLabel")}
          className="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-divider bg-surface-subtle/30 px-3.5 py-2">
          {SEARCH_CATEGORIES.map(entry => {
            const selected = effectiveCategory === entry.value;
            return (
              <button
                key={entry.value}
                type="button"
                aria-pressed={selected}
                onMouseDown={event => event.preventDefault()}
                onClick={() => {
                  setCategory(entry.value);
                  setActiveIndex(0);
                }}
                className={`cursor-pointer rounded-full px-2.5 py-0.5 text-caption font-medium transition-colors duration-(--duration-micro) ${
                  selected
                    ? "bg-action text-on-action"
                    : "border border-divider bg-surface text-muted hover:text-ink"
                }`}
              >
                {t(entry.labelKey)}
              </button>
            );
          })}
        </div>
      )}
      <div id={listId} role="listbox" aria-label={t("commandPaletteLabel")} className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {subpage ? (
          <>
            {subpageState.loading && subpageState.options.length === 0 ? (
              <p role="status" className="px-4 py-8 text-center text-caption text-muted">{t("loading")}</p>
            ) : subpageState.options.length === 0 ? (
              <p className="px-4 py-8 text-center text-caption text-muted">
                {subpageState.emptyMessage ?? t("commandEmpty")}
              </p>
            ) : (
              subpageState.options.map((option, index) => {
                const Glyph = option.icon;
                const selected = index === active;
                return (
                  <div
                    key={option.id}
                    id={optionId(index)}
                    role="option"
                    aria-selected={selected}
                    tabIndex={-1}
                    onMouseDown={event => event.preventDefault()}
                    onMouseMove={() => { if (index !== active) setActiveIndex(index); }}
                    onClick={() => { void option.run(); }}
                    className={`flex min-h-9 cursor-pointer items-center gap-2.5 rounded-control px-2.5 py-1.5 text-[13.5px] transition-colors ${
                      selected ? "bg-surface-subtle text-ink" : "text-ink/90"
                    }`}
                  >
                    {option.color && (
                      <span aria-hidden="true" className="size-2.5 shrink-0 rounded-full" style={{ backgroundColor: option.color }} />
                    )}
                    {Glyph && <span className={selected ? "text-ink" : "text-muted"}><Glyph /></span>}
                    <span className="min-w-0 flex-1 truncate">
                      <HighlightedText text={option.label} query={query} />
                    </span>
                    {option.warning && <Badge tone="warning">{option.warning}</Badge>}
                    {option.detail && (
                      <span className="max-w-[45%] shrink-0 truncate text-caption text-muted">{option.detail}</span>
                    )}
                    <SubpageCheckmark checked={option.checked} />
                  </div>
                );
              })
            )}
          </>
        ) : (
          <>
            {groups.map(({ group, items }) => {
              const headingId = `${listId}-${group}`;
              return (
                <div key={group} role="group" aria-labelledby={headingId} className="pb-1 not-first:pt-1">
                  <p id={headingId} className="px-2.5 pt-1.5 pb-1 text-dense font-medium tracking-wide text-muted uppercase">
                    {groupLabels[group]}
                  </p>
                  {items.map(({ command, index }) => (
                    <CommandRow
                      key={command.id}
                      id={optionId(index)}
                      command={command}
                      query={searchText}
                      selected={index === active}
                      onClose={onClose}
                      onHover={() => { if (index !== active) setActiveIndex(index); }}
                    />
                  ))}
                  {group === statusGroup && searchingWorkspace && items.length === 0 && (
                    <p role="status" className="px-2.5 py-1.5 text-caption text-muted">{t("commandSearching")}</p>
                  )}
                </div>
              );
            })}
            {commands.length === 0 && !searchingWorkspace && (
              <p className="px-4 py-8 text-center text-caption text-muted">{t("commandEmpty")}</p>
            )}
          </>
        )}
      </div>
      <CommandPaletteFooter
        inSubpage={Boolean(subpage)}
        searching={searchingWorkspace}
        hasCommands={totalItems > 0}
        canOpenInNewTab={Boolean(activeCommand?.href)}
      />
    </dialog>
  );
}
