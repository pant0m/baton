export type DiffLineType = "context" | "add" | "del" | "hunk";

export interface ParsedDiffLine {
  type: DiffLineType;
  oldLine: number | null;
  newLine: number | null;
  content: string;
}

export interface ParsedDiffHunk {
  header: string;
  oldStart: number;
  oldCount: number;
  newStart: number;
  newCount: number;
  lines: ParsedDiffLine[];
}

export interface ParsedDiffFile {
  oldPath: string;
  newPath: string;
  path: string;
  isNew: boolean;
  isDeleted: boolean;
  isBinary: boolean;
  additions: number;
  deletions: number;
  hunks: ParsedDiffHunk[];
  lines: ParsedDiffLine[];
}

const HUNK_HEADER_RE = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(.*)$/;

const utf8Encoder = new TextEncoder();
const utf8Decoder = new TextDecoder("utf-8", { ignoreBOM: true });

const GIT_C_ESCAPES: Record<string, number> = {
  a: 0x07,
  b: 0x08,
  t: 0x09,
  n: 0x0a,
  v: 0x0b,
  f: 0x0c,
  r: 0x0d,
  '"': 0x22,
  "\\": 0x5c,
};

function isOctalDigit(ch: string | undefined): boolean {
  return ch !== undefined && ch >= "0" && ch <= "7";
}

function unquoteGitPath(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed.length < 2 || !trimmed.startsWith('"') || !trimmed.endsWith('"')) {
    return trimmed;
  }
  const inner = trimmed.slice(1, -1);
  const bytes: number[] = [];
  let literalStart = 0;

  const flushLiteral = (end: number) => {
    if (end > literalStart) {
      for (const byte of utf8Encoder.encode(inner.slice(literalStart, end))) {
        bytes.push(byte);
      }
    }
  };

  let i = 0;
  while (i < inner.length) {
    if (inner[i] !== "\\" || i + 1 >= inner.length) {
      i += 1;
      continue;
    }
    const next = inner[i + 1]!;
    if (isOctalDigit(next) && isOctalDigit(inner[i + 2]) && isOctalDigit(inner[i + 3])) {
      const value = Number.parseInt(inner.slice(i + 1, i + 4), 8);
      if (value <= 0xff) {
        flushLiteral(i);
        bytes.push(value);
        i += 4;
        literalStart = i;
        continue;
      }
    }
    const escapedByte = GIT_C_ESCAPES[next];
    if (escapedByte !== undefined) {
      flushLiteral(i);
      bytes.push(escapedByte);
      i += 2;
      literalStart = i;
      continue;
    }
    i += 1;
  }
  flushLiteral(inner.length);
  return utf8Decoder.decode(new Uint8Array(bytes));
}

function stripDiffPrefix(path: string, prefix: "a/" | "b/"): string {
  const cleaned = unquoteGitPath(path);
  return cleaned.startsWith(prefix) ? cleaned.slice(prefix.length) : cleaned;
}

function parseHeaderPath(raw: string, prefix: "a/" | "b/"): string {
  const withoutTimestamp = raw.split("\t")[0] ?? raw;
  const cleaned = unquoteGitPath(withoutTimestamp);
  if (cleaned === "/dev/null") return "";
  return cleaned.startsWith(prefix) ? cleaned.slice(prefix.length) : cleaned;
}

function parseDiffGitPaths(line: string): { oldPath: string; newPath: string } {
  const rest = line.slice("diff --git ".length).trim();
  if (rest.startsWith('"')) {
    let i = 1;
    while (i < rest.length) {
      if (rest[i] === "\\" && i + 1 < rest.length) {
        i += 2;
        continue;
      }
      if (rest[i] === '"') {
        i++;
        break;
      }
      i++;
    }
    const left = rest.slice(0, i);
    const right = rest.slice(i).trim();
    return {
      oldPath: stripDiffPrefix(left, "a/"),
      newPath: stripDiffPrefix(right, "b/"),
    };
  }
  const quotedSplitIdx = rest.indexOf(' "b/');
  if (quotedSplitIdx !== -1) {
    return {
      oldPath: stripDiffPrefix(rest.slice(0, quotedSplitIdx), "a/"),
      newPath: stripDiffPrefix(rest.slice(quotedSplitIdx + 1), "b/"),
    };
  }
  const splitIdx = rest.indexOf(" b/");
  if (splitIdx !== -1) {
    return {
      oldPath: stripDiffPrefix(rest.slice(0, splitIdx), "a/"),
      newPath: stripDiffPrefix(rest.slice(splitIdx + 1), "b/"),
    };
  }
  const spaceIdx = rest.indexOf(" ");
  if (spaceIdx !== -1) {
    return {
      oldPath: stripDiffPrefix(rest.slice(0, spaceIdx), "a/"),
      newPath: stripDiffPrefix(rest.slice(spaceIdx + 1), "b/"),
    };
  }
  const single = stripDiffPrefix(rest, "a/");
  return { oldPath: single, newPath: single };
}

function createEmptyFile(oldPath = "", newPath = ""): ParsedDiffFile {
  return {
    oldPath,
    newPath,
    path: newPath || oldPath,
    isNew: false,
    isDeleted: false,
    isBinary: false,
    additions: 0,
    deletions: 0,
    hunks: [],
    lines: [],
  };
}

function finalizeFilePath(file: ParsedDiffFile): void {
  file.path = file.isDeleted ? (file.oldPath || file.newPath) : (file.newPath || file.oldPath);
}

/**
 * Pure zero-dependency unified diff parser supporting multi-file git patches,
 * new/deleted/renamed/binary files, multi-hunk line numbering, and truncated patches.
 */
export function parseUnifiedDiff(patchText: string): ParsedDiffFile[] {
  if (!patchText || !patchText.trim()) return [];

  const normalized = patchText.replace(/\r\n/g, "\n");
  const rawLines = normalized.split("\n");
  if (rawLines.length > 0 && rawLines[rawLines.length - 1] === "") {
    rawLines.pop();
  }

  const files: ParsedDiffFile[] = [];
  let currentFile: ParsedDiffFile | null = null;
  let currentHunk: ParsedDiffHunk | null = null;
  let oldCursor = 0;
  let newCursor = 0;
  let oldRemaining = 0;
  let newRemaining = 0;

  const commitCurrentFile = () => {
    if (!currentFile) return;
    finalizeFilePath(currentFile);
    if (currentFile.path || currentFile.hunks.length > 0 || currentFile.isBinary) {
      files.push(currentFile);
    }
    currentFile = null;
    currentHunk = null;
    oldRemaining = 0;
    newRemaining = 0;
  };

  for (const line of rawLines) {
    if (line.startsWith("diff --git ")) {
      commitCurrentFile();
      const { oldPath, newPath } = parseDiffGitPaths(line);
      currentFile = createEmptyFile(oldPath, newPath);
      continue;
    }

    if (currentHunk !== null) {
      const nextHunkMatch = HUNK_HEADER_RE.exec(line);
      if (nextHunkMatch) {
        const oldStart = Number(nextHunkMatch[1]);
        const oldCount = nextHunkMatch[2] !== undefined ? Number(nextHunkMatch[2]) : 1;
        const newStart = Number(nextHunkMatch[3]);
        const newCount = nextHunkMatch[4] !== undefined ? Number(nextHunkMatch[4]) : 1;
        currentHunk = {
          header: line,
          oldStart,
          oldCount,
          newStart,
          newCount,
          lines: [],
        };
        currentFile?.hunks.push(currentHunk);
        currentFile?.lines.push({
          type: "hunk",
          oldLine: null,
          newLine: null,
          content: line,
        });
        oldCursor = oldStart;
        newCursor = newStart;
        oldRemaining = oldCount;
        newRemaining = newCount;
        continue;
      }

      if (line.startsWith("\\ ")) {
        // "\ No newline at end of file" metadata marker does not advance line numbers.
        continue;
      }

      if (line.startsWith("+") && (newRemaining > 0 || !line.startsWith("+++ "))) {
        const entry: ParsedDiffLine = {
          type: "add",
          oldLine: null,
          newLine: newCursor,
          content: line.slice(1),
        };
        newCursor += 1;
        if (newRemaining > 0) newRemaining -= 1;
        currentHunk.lines.push(entry);
        if (currentFile) {
          currentFile.lines.push(entry);
          currentFile.additions += 1;
        }
        continue;
      }

      if (line.startsWith("-") && (oldRemaining > 0 || !line.startsWith("--- "))) {
        const entry: ParsedDiffLine = {
          type: "del",
          oldLine: oldCursor,
          newLine: null,
          content: line.slice(1),
        };
        oldCursor += 1;
        if (oldRemaining > 0) oldRemaining -= 1;
        currentHunk.lines.push(entry);
        if (currentFile) {
          currentFile.lines.push(entry);
          currentFile.deletions += 1;
        }
        continue;
      }

      if (line.startsWith(" ")) {
        const entry: ParsedDiffLine = {
          type: "context",
          oldLine: oldCursor,
          newLine: newCursor,
          content: line.slice(1),
        };
        oldCursor += 1;
        newCursor += 1;
        if (oldRemaining > 0) oldRemaining -= 1;
        if (newRemaining > 0) newRemaining -= 1;
        currentHunk.lines.push(entry);
        currentFile?.lines.push(entry);
        continue;
      }

      if (line === "" && oldRemaining > 0 && newRemaining > 0) {
        // Some serializers strip the single leading space on empty context lines.
        const entry: ParsedDiffLine = {
          type: "context",
          oldLine: oldCursor,
          newLine: newCursor,
          content: "",
        };
        oldCursor += 1;
        newCursor += 1;
        oldRemaining -= 1;
        newRemaining -= 1;
        currentHunk.lines.push(entry);
        currentFile?.lines.push(entry);
        continue;
      }

      // Leaving the current hunk (e.g., new file header without `diff --git` or trailing truncation notice).
      currentHunk = null;
    }

    if (line.startsWith("--- ")) {
      if (currentFile && (currentFile.hunks.length > 0 || currentFile.isBinary)) {
        commitCurrentFile();
      }
      if (!currentFile) {
        currentFile = createEmptyFile();
      }
      const oldPath = parseHeaderPath(line.slice(4), "a/");
      if (oldPath === "") {
        currentFile.isNew = true;
        currentFile.oldPath = "";
      } else {
        currentFile.oldPath = oldPath;
      }
      finalizeFilePath(currentFile);
      continue;
    }

    if (line.startsWith("+++ ")) {
      if (!currentFile) {
        currentFile = createEmptyFile();
      }
      const newPath = parseHeaderPath(line.slice(4), "b/");
      if (newPath === "") {
        currentFile.isDeleted = true;
        currentFile.newPath = "";
      } else {
        currentFile.newPath = newPath;
      }
      finalizeFilePath(currentFile);
      continue;
    }

    if (line.startsWith("new file mode ")) {
      if (!currentFile) currentFile = createEmptyFile();
      currentFile.isNew = true;
      continue;
    }

    if (line.startsWith("deleted file mode ")) {
      if (!currentFile) currentFile = createEmptyFile();
      currentFile.isDeleted = true;
      continue;
    }

    if (line.startsWith("rename from ")) {
      if (!currentFile) currentFile = createEmptyFile();
      currentFile.oldPath = unquoteGitPath(line.slice("rename from ".length));
      finalizeFilePath(currentFile);
      continue;
    }

    if (line.startsWith("rename to ")) {
      if (!currentFile) currentFile = createEmptyFile();
      currentFile.newPath = unquoteGitPath(line.slice("rename to ".length));
      finalizeFilePath(currentFile);
      continue;
    }

    if (line.startsWith("Binary files ") || line === "GIT binary patch") {
      if (!currentFile) currentFile = createEmptyFile();
      currentFile.isBinary = true;
      continue;
    }

    const hunkMatch = HUNK_HEADER_RE.exec(line);
    if (hunkMatch) {
      if (!currentFile) {
        currentFile = createEmptyFile();
      }
      const oldStart = Number(hunkMatch[1]);
      const oldCount = hunkMatch[2] !== undefined ? Number(hunkMatch[2]) : 1;
      const newStart = Number(hunkMatch[3]);
      const newCount = hunkMatch[4] !== undefined ? Number(hunkMatch[4]) : 1;
      currentHunk = {
        header: line,
        oldStart,
        oldCount,
        newStart,
        newCount,
        lines: [],
      };
      currentFile.hunks.push(currentHunk);
      currentFile.lines.push({
        type: "hunk",
        oldLine: null,
        newLine: null,
        content: line,
      });
      oldCursor = oldStart;
      newCursor = newStart;
      oldRemaining = oldCount;
      newRemaining = newCount;
    }
  }

  commitCurrentFile();
  return files;
}
