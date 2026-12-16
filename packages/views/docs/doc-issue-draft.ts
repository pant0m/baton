import type { DocVisibility } from "@baton/core";
import { t } from "../i18n";
import type { InitialIssueDraft } from "../shared/create-issue-context";

const MAX_ISSUE_TITLE_CHARS = 120;

function stripLeadingMarkdownMarker(line: string): string {
  return line
    .replace(/^\s*(?:[-*+]\s+\[[ xX]\]\s+|[-*+]\s+|\d+\.\s+|>\s+|#{1,6}\s+)/u, "")
    .trim();
}

export function buildIssueDraftFromDocSnippet(
  rawText: string,
  doc: {
    id: string;
    projectId: string | null;
    visibility?: DocVisibility;
  },
): InitialIssueDraft | null {
  const normalized = rawText.replace(/\r\n?/gu, "\n").trim();
  if (!normalized) return null;

  const lines = normalized
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
  if (lines.length === 0) return null;

  const cleanFirstLine = stripLeadingMarkdownMarker(lines[0]!) || lines[0]!;
  const chars = Array.from(cleanFirstLine);
  const title =
    chars.length > MAX_ISSUE_TITLE_CHARS
      ? `${chars.slice(0, MAX_ISSUE_TITLE_CHARS - 1).join("").trimEnd()}…`
      : cleanFirstLine;
  if (!title) return null;

  const isPrivate = doc.visibility === "private";
  const includeBodySnippet = lines.length > 1 || chars.length > MAX_ISSUE_TITLE_CHARS;
  const parts: string[] = [];
  if (includeBodySnippet) {
    parts.push(normalized);
  }
  if (!isPrivate) {
    parts.push(`${t("docCreateIssueSourceLabel")}[doc](mention://doc/${doc.id})`);
  }

  return {
    title,
    description: parts.join("\n\n"),
    defaultProjectId: doc.projectId ?? undefined,
    fromPrivateDoc: isPrivate,
  };
}
