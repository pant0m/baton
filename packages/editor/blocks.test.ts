import { readFileSync } from "node:fs";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { expect, it } from "vitest";
import { splitBlocks } from "./blocks.ts";

it("agrees with Go on Markdown source boundaries", () => {
  const shapes = [
    "plain",
    "# heading",
    "=======",
    "---",
    "| A | B |\n| - | - |",
    "[a\\]]: /url",
    "[foo]: /url",
    "[^f]: footnote",
    "\tcode",
    "~~~js\ncode\n~~~",
    "~~~\nraw",
    "> - nested\n>   - item",
    "- > quote",
    "<div>\nHTML\n</div>",
    "<!-- comment -->",
    "---\ntitle: Front\n---",
    "\u4e2d\u6587",
    "tail  ",
    "   ",
    "- [ ] task",
    "1. list",
    "***",
    "a\rb",
    "\t- indented",
    "    code\n    line",
    "[title](url)",
    "## ATX ##",
  ];
  const inputs = shapes.flatMap((a) =>
    shapes.flatMap((b) =>
      ["\n", "\n\n", "\r\n"].flatMap((sep) =>
        ["", "\uFEFF"].map((bom) => bom + a + sep + b + "\n\nLast"),
      ),
    ),
  );
  for (const shape of shapes)
    for (const next of shapes)
      inputs.push("| A | B |\n| - | - |\n" + shape + "\n" + next + "\n\nLast");
  for (const header of ["a", "| a |", "a | b", "a\\|b | c", "a | |"]) {
    for (const delimiter of [":-", "| --- |", "- | -", "---", "|-|-|-|"]) {
      for (const row of [
        "row",
        "2. item",
        "<span>",
        "    code",
        "| a |",
        "===",
      ])
        inputs.push(
          "intro\n" + header + "\n" + delimiter + "\n" + row + "\n# End",
        );
    }
  }
  const cwd = new URL("../../server/", import.meta.url);
  const goldmark = execFileSync(
    "go",
    ["list", "-f", "{{.Dir}}", "github.com/yuin/goldmark"],
    { cwd, encoding: "utf8" },
  ).trim();
  const spec: { markdown: string }[] = JSON.parse(
    readFileSync(join(goldmark, "_test/spec.json"), "utf8"),
  );
  inputs.push(...spec.map((example) => example.markdown));
  const output = execFileSync(
    "go",
    ["run", "./internal/docmerge/testdata/split.go"],
    {
      cwd,
      input: JSON.stringify(inputs),
      encoding: "utf8",
      maxBuffer: 8 << 20,
    },
  );
  const blocks: string[][] = JSON.parse(output);
  const mismatches = inputs.filter(
    (input, i) =>
      JSON.stringify(splitBlocks(input)) !== JSON.stringify(blocks[i]),
  );
  console.info(
    { total: inputs.length, mismatches: mismatches.length },
    mismatches.slice(0, 8),
  );
  expect(mismatches.length).toBe(0);
}, 120_000);
