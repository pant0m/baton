import { issueSearchQueryOptions, type Issue } from "@baton/core";
import { Input, popoverEnterClassName } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useState, type InputHTMLAttributes, type KeyboardEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

export function IssueLookupInput({
  value,
  excludeIssueId,
  onValueChange,
  onPickIssue,
  placeholder,
  onKeyDown,
  ...inputProps
}: Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange"> & {
  value: string;
  excludeIssueId?: string;
  onValueChange: (next: string) => void;
  onPickIssue?: (issue: Issue) => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const listId = useId();
  const [focused, setFocused] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const [debounced, setDebounced] = useState("");
  const term = value.trim().replace(/^#+/u, "");

  useEffect(() => {
    if (!focused || term.length === 0) {
      setDebounced("");
      return;
    }
    const timer = window.setTimeout(() => setDebounced(term), 150);
    return () => window.clearTimeout(timer);
  }, [focused, term]);

  const query = useQuery({
    ...issueSearchQueryOptions(api, wsId, debounced, 6),
    enabled: focused && debounced.length > 0 && typeof (api as { listIssues?: unknown }).listIssues === "function",
  });

  const matches = debounced === term && !query.isFetching
    ? (query.data?.issues ?? []).filter(item => item.id !== excludeIssueId)
    : [];
  const showMenu = focused && !dismissed && debounced.length > 0 && debounced === term && !query.isFetching && matches.length > 0;
  const clampedActive = matches.length === 0 ? -1 : Math.min(activeIndex, matches.length - 1);

  function pick(item: Issue) {
    setDismissed(true);
    onValueChange(item.identifier);
    onPickIssue?.(item);
  }

  function handleKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    onKeyDown?.(event);
    if (event.defaultPrevented || event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (!showMenu) return;

    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActiveIndex((Math.max(clampedActive, 0) + step + matches.length) % matches.length);
    } else if (event.key === "Enter") {
      const target = matches[clampedActive];
      if (target) {
        event.preventDefault();
        pick(target);
      }
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setDismissed(true);
    }
  }

  return (
    <div className="relative min-w-0">
      <Input
        {...inputProps}
        role="combobox"
        value={value}
        aria-autocomplete="list"
        aria-expanded={showMenu}
        aria-controls={showMenu ? listId : undefined}
        aria-activedescendant={showMenu && clampedActive >= 0 ? `${listId}-${clampedActive}` : undefined}
        placeholder={placeholder ?? t("issueLookupPlaceholder")}
        onFocus={event => {
          setFocused(true);
          setDismissed(false);
          inputProps.onFocus?.(event);
        }}
        onBlur={event => {
          setFocused(false);
          inputProps.onBlur?.(event);
        }}
        onKeyDown={handleKeyDown}
        onChange={event => {
          setDismissed(false);
          setActiveIndex(0);
          onValueChange(event.currentTarget.value);
        }}
      />
      {showMenu && (
        <ul
          id={listId}
          role="listbox"
          aria-label={t("issues")}
          className={`absolute inset-x-0 top-full z-20 mt-1 grid max-h-48 gap-px overflow-y-auto rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top" })}`}
        >
          {matches.map((item, index) => {
            const selected = index === clampedActive;
            return (
              <li
                key={item.id}
                id={`${listId}-${index}`}
                role="option"
                aria-selected={selected}
                ref={node => {
                  if (selected) node?.scrollIntoView?.({ block: "nearest" });
                }}
                onMouseDown={event => {
                  event.preventDefault();
                  pick(item);
                }}
                onMouseMove={() => {
                  if (index !== clampedActive) setActiveIndex(index);
                }}
                className={`flex w-full cursor-pointer items-baseline gap-1.5 rounded-control px-2 py-1.5 text-left text-caption text-ink transition-colors duration-(--duration-micro) ${
                  selected ? "bg-surface-subtle" : "hover:bg-surface-subtle"
                }`}
              >
                <span className="shrink-0 font-mono text-muted tabular-nums">{item.identifier}</span>
                <span className="min-w-0 truncate">{item.title}</span>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
