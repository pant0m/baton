import { issueSearchQueryOptions, type Issue } from "@baton/core";
import { Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState, type InputHTMLAttributes } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

export function IssueLookupInput({
  value,
  excludeIssueId,
  onValueChange,
  onPickIssue,
  placeholder,
  ...inputProps
}: Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange"> & {
  value: string;
  excludeIssueId?: string;
  onValueChange: (next: string) => void;
  onPickIssue?: (issue: Issue) => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const [focused, setFocused] = useState(false);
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

  const matches = (query.data?.issues ?? []).filter(item => item.id !== excludeIssueId);
  const showMenu = focused && debounced.length > 0 && matches.length > 0;

  return (
    <div className="relative min-w-0">
      <Input
        {...inputProps}
        value={value}
        placeholder={placeholder ?? t("issueLookupPlaceholder")}
        onFocus={event => {
          setFocused(true);
          inputProps.onFocus?.(event);
        }}
        onBlur={event => {
          setFocused(false);
          inputProps.onBlur?.(event);
        }}
        onChange={event => onValueChange(event.currentTarget.value)}
      />
      {showMenu && (
        <ul
          role="listbox"
          aria-label={t("issues")}
          className="absolute inset-x-0 top-full z-20 mt-1 grid max-h-48 gap-px overflow-y-auto rounded-control border border-divider bg-surface p-1 shadow-(--shadow-popover)"
        >
          {matches.map(item => (
            <li key={item.id}>
              <button
                type="button"
                onMouseDown={event => {
                  event.preventDefault();
                  setFocused(false);
                  onValueChange(item.identifier);
                  onPickIssue?.(item);
                }}
                className="flex w-full cursor-pointer items-baseline gap-1.5 rounded-control px-2 py-1.5 text-left text-caption text-ink transition-colors hover:bg-surface-subtle"
              >
                <span className="shrink-0 font-mono text-muted tabular-nums">{item.identifier}</span>
                <span className="min-w-0 truncate">{item.title}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
