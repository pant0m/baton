// @vitest-environment node
import { describe, expect, test } from "vitest";
import { parseUnifiedDiff } from "./diff-parser";

describe("parseUnifiedDiff", () => {
  test("returns an empty list for empty or whitespace-only patches", () => {
    expect(parseUnifiedDiff("")).toEqual([]);
    expect(parseUnifiedDiff("   \n\t\r\n")).toEqual([]);
  });

  test("parses multi-file patches with additions, deletions, and context line numbers", () => {
    const patch = [
      "diff --git a/src/a.ts b/src/a.ts",
      "index 1111111..2222222 100644",
      "--- a/src/a.ts",
      "+++ b/src/a.ts",
      "@@ -1,4 +1,5 @@ export function greet() {",
      " const a = 1;",
      "-const b = 2;",
      "+const b = 20;",
      "+const c = 30;",
      " return a + b;",
      "diff --git a/src/b.ts b/src/b.ts",
      "--- a/src/b.ts",
      "+++ b/src/b.ts",
      "@@ -10,3 +10,2 @@",
      " keep();",
      "-remove();",
      " end();",
      "",
    ].join("\n");

    const files = parseUnifiedDiff(patch);
    expect(files).toHaveLength(2);

    const [first, second] = files;
    expect(first).toMatchObject({
      oldPath: "src/a.ts",
      newPath: "src/a.ts",
      path: "src/a.ts",
      isNew: false,
      isDeleted: false,
      isBinary: false,
      additions: 2,
      deletions: 1,
    });
    expect(first?.hunks).toHaveLength(1);
    expect(first?.hunks[0]).toMatchObject({
      oldStart: 1,
      oldCount: 4,
      newStart: 1,
      newCount: 5,
    });
    expect(first?.lines).toEqual([
      { type: "hunk", oldLine: null, newLine: null, content: "@@ -1,4 +1,5 @@ export function greet() {" },
      { type: "context", oldLine: 1, newLine: 1, content: "const a = 1;" },
      { type: "del", oldLine: 2, newLine: null, content: "const b = 2;" },
      { type: "add", oldLine: null, newLine: 2, content: "const b = 20;" },
      { type: "add", oldLine: null, newLine: 3, content: "const c = 30;" },
      { type: "context", oldLine: 3, newLine: 4, content: "return a + b;" },
    ]);

    expect(second).toMatchObject({
      path: "src/b.ts",
      additions: 0,
      deletions: 1,
    });
    expect(second?.lines).toEqual([
      { type: "hunk", oldLine: null, newLine: null, content: "@@ -10,3 +10,2 @@" },
      { type: "context", oldLine: 10, newLine: 10, content: "keep();" },
      { type: "del", oldLine: 11, newLine: null, content: "remove();" },
      { type: "context", oldLine: 12, newLine: 11, content: "end();" },
    ]);
  });

  test("parses new files, deleted files, renames, binary files, and quoted paths", () => {
    const patch = [
      "diff --git a/src/new.ts b/src/new.ts",
      "new file mode 100644",
      "--- /dev/null",
      "+++ b/src/new.ts",
      "@@ -0,0 +1,2 @@",
      "+export const x = 1;",
      "+export const y = 2;",
      "diff --git a/src/old.ts b/src/old.ts",
      "deleted file mode 100644",
      "--- a/src/old.ts",
      "+++ /dev/null",
      "@@ -1,2 +0,0 @@",
      "-const legacy = true;",
      "-export default legacy;",
      "diff --git \"a/docs/my file.md\" \"b/docs/renamed file.md\"",
      "similarity index 95%",
      "rename from docs/my file.md",
      "rename to docs/renamed file.md",
      "--- \"a/docs/my file.md\"",
      "+++ \"b/docs/renamed file.md\"",
      "@@ -1 +1 @@",
      "-old title",
      "+new title",
      "diff --git a/assets/logo.png b/assets/logo.png",
      "Binary files a/assets/logo.png and b/assets/logo.png differ",
    ].join("\n");

    const files = parseUnifiedDiff(patch);
    expect(files).toHaveLength(4);

    expect(files[0]).toMatchObject({
      oldPath: "",
      newPath: "src/new.ts",
      path: "src/new.ts",
      isNew: true,
      isDeleted: false,
      additions: 2,
      deletions: 0,
    });
    expect(files[0]?.hunks[0]?.lines).toEqual([
      { type: "add", oldLine: null, newLine: 1, content: "export const x = 1;" },
      { type: "add", oldLine: null, newLine: 2, content: "export const y = 2;" },
    ]);

    expect(files[1]).toMatchObject({
      oldPath: "src/old.ts",
      newPath: "",
      path: "src/old.ts",
      isNew: false,
      isDeleted: true,
      additions: 0,
      deletions: 2,
    });
    expect(files[1]?.hunks[0]?.lines).toEqual([
      { type: "del", oldLine: 1, newLine: null, content: "const legacy = true;" },
      { type: "del", oldLine: 2, newLine: null, content: "export default legacy;" },
    ]);

    expect(files[2]).toMatchObject({
      oldPath: "docs/my file.md",
      newPath: "docs/renamed file.md",
      path: "docs/renamed file.md",
      isNew: false,
      isDeleted: false,
    });
    expect(files[2]?.hunks[0]).toMatchObject({
      oldStart: 1,
      oldCount: 1,
      newStart: 1,
      newCount: 1,
    });

    expect(files[3]).toMatchObject({
      path: "assets/logo.png",
      isBinary: true,
      hunks: [],
      lines: [],
    });
  });

  test("tracks multi-hunk line numbers accurately across CRLF and no-newline markers", () => {
    const patch = [
      "diff --git a/pkg/main.go b/pkg/main.go",
      "--- a/pkg/main.go",
      "+++ b/pkg/main.go",
      "@@ -3,3 +3,4 @@ package main",
      " import \"fmt\"",
      "+import \"os\"",
      " ",
      " func a() {}",
      "@@ -20,2 +21,2 @@ func b() {",
      "-    fmt.Println(1)",
      "+    fmt.Println(os.Args)",
      " }",
      "\\ No newline at end of file",
    ].join("\r\n");

    const [file] = parseUnifiedDiff(patch);
    expect(file?.hunks).toHaveLength(2);
    expect(file?.hunks[0]?.lines).toEqual([
      { type: "context", oldLine: 3, newLine: 3, content: 'import "fmt"' },
      { type: "add", oldLine: null, newLine: 4, content: 'import "os"' },
      { type: "context", oldLine: 4, newLine: 5, content: "" },
      { type: "context", oldLine: 5, newLine: 6, content: "func a() {}" },
    ]);
    expect(file?.hunks[1]?.lines).toEqual([
      { type: "del", oldLine: 20, newLine: null, content: "    fmt.Println(1)" },
      { type: "add", oldLine: null, newLine: 21, content: "    fmt.Println(os.Args)" },
      { type: "context", oldLine: 21, newLine: 22, content: "}" },
    ]);
    expect(file?.additions).toBe(2);
    expect(file?.deletions).toBe(1);
  });

  test("handles truncated patches and diffs without git headers safely", () => {
    const truncated = [
      "--- a/partial.ts",
      "+++ b/partial.ts",
      "@@ -5,10 +5,12 @@",
      " line5",
      "+inserted",
      "-removed",
    ].join("\n");

    const files = parseUnifiedDiff(truncated);
    expect(files).toHaveLength(1);
    expect(files[0]?.path).toBe("partial.ts");
    expect(files[0]?.lines).toEqual([
      { type: "hunk", oldLine: null, newLine: null, content: "@@ -5,10 +5,12 @@" },
      { type: "context", oldLine: 5, newLine: 5, content: "line5" },
      { type: "add", oldLine: null, newLine: 6, content: "inserted" },
      { type: "del", oldLine: 6, newLine: null, content: "removed" },
    ]);

    expect(parseUnifiedDiff("diff --git a/cut.ts b/cut.ts\n--- a/cut.ts")).toEqual([
      {
        oldPath: "cut.ts",
        newPath: "cut.ts",
        path: "cut.ts",
        isNew: false,
        isDeleted: false,
        isBinary: false,
        additions: 0,
        deletions: 0,
        hunks: [],
        lines: [],
      },
    ]);
  });

  test("decodes Git C-quoted UTF-8 octal paths, spaces, escaped quotes, and C escapes", () => {
    const patch = [
      'diff --git "a/\\344\\270\\255\\346\\226\\207/\\346\\226\\207\\346\\241\\243.md" "b/\\344\\270\\255\\346\\226\\207/\\346\\226\\207\\346\\241\\243.md"',
      '--- "a/\\344\\270\\255\\346\\226\\207/\\346\\226\\207\\346\\241\\243.md"',
      '+++ "b/\\344\\270\\255\\346\\226\\207/\\346\\226\\207\\346\\241\\243.md"',
      "@@ -1 +1 @@",
      "-旧内容",
      "+新内容",
      'diff --git "a/docs/say \\"hi\\"\\\\sub\\tdir.md" "b/docs/say \\"hi\\"\\\\sub\\tdir.md"',
      '--- "a/docs/say \\"hi\\"\\\\sub\\tdir.md"',
      '+++ "b/docs/say \\"hi\\"\\\\sub\\tdir.md"',
      "@@ -1 +1 @@",
      "-before",
      "+after",
      'diff --git a/ascii name.md "b/\\344\\270\\255\\346\\226\\207 \\346\\226\\260\\345\\220\\215.md"',
      "similarity index 100%",
      "rename from ascii name.md",
      'rename to "\\344\\270\\255\\346\\226\\207 \\346\\226\\260\\345\\220\\215.md"',
      'diff --git "a/ctrl/\\a\\b\\f\\v\\r\\n.txt" "b/ctrl/\\a\\b\\f\\v\\r\\n.txt"',
      '--- "a/ctrl/\\a\\b\\f\\v\\r\\n.txt"',
      '+++ "b/ctrl/\\a\\b\\f\\v\\r\\n.txt"',
      "@@ -1 +1 @@",
      "-a",
      "+b",
    ].join("\n");

    const files = parseUnifiedDiff(patch);
    expect(files).toHaveLength(4);

    expect(files[0]).toMatchObject({
      oldPath: "中文/文档.md",
      newPath: "中文/文档.md",
      path: "中文/文档.md",
      additions: 1,
      deletions: 1,
    });
    expect(files[1]).toMatchObject({
      oldPath: 'docs/say "hi"\\sub\tdir.md',
      newPath: 'docs/say "hi"\\sub\tdir.md',
      path: 'docs/say "hi"\\sub\tdir.md',
      additions: 1,
      deletions: 1,
    });
    expect(files[2]).toMatchObject({
      oldPath: "ascii name.md",
      newPath: "中文 新名.md",
      path: "中文 新名.md",
    });
    expect(files[3]).toMatchObject({
      oldPath: "ctrl/\x07\b\f\v\r\n.txt",
      newPath: "ctrl/\x07\b\f\v\r\n.txt",
      path: "ctrl/\x07\b\f\v\r\n.txt",
    });

    const bomPatch = [
      'diff --git a/plain.txt "b/\\357\\273\\277bom-file.txt"',
      "similarity index 100%",
      "rename from plain.txt",
      'rename to "\\357\\273\\277bom-file.txt"',
    ].join("\n");
    const [bomFile] = parseUnifiedDiff(bomPatch);
    expect(bomFile?.newPath).toBe("\uFEFFbom-file.txt");
    expect(bomFile?.path).toBe("\uFEFFbom-file.txt");
  });
});
