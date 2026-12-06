import { mentionTermAtCaret } from "./markdown-source";
import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
const cases: {
  display: string[];
  merge: [string, string, string, string | null][];
} = JSON.parse(
  readFileSync(
    new URL(
      "../../server/internal/docmerge/testdata/cases.json",
      import.meta.url,
    ),
    "utf8",
  ),
);
import {
  decode,
  encode,
  merge,
  splitBlocks,
  authorColor,
  schema,
} from "./index";

describe("shared document fixtures", () => {
  for (const input of cases.display)
    it("maps source blocks: " + String(input).slice(0, 24), () => {
      const source = String(input);
      const display = splitBlocks(source);
      expect(display.join("")).toBe(source);
      const doc = decode(source);
      expect(doc.childCount).toBe(Math.max(1, display.length));
      expect(encode(doc)).toBe(source);
    });
  for (const row of cases.merge)
    it("merges the shared case " + cases.merge.indexOf(row), () => {
      expect(merge(row[0]!, row[1]!, row[2]!)).toBe(row[3]);
    });
});

it("keeps nested rich content and untouched source when another paragraph changes", () => {
  const links = [
    "doc",
    "issue",
    "project",
    "workflow",
    "agent",
    "squad",
    "member",
  ]
    .map((k) => "[name](mention://" + k + "/id)")
    .join(" ");
  const source =
    "# Head\n\n- list\n  1. nested\n\n     ```js\n     <b>\n     ```\n\n* [x] task\n\n> [web](https://example.com) **bold** *italic* ~~gone~~ `x`\n\n| col |\n|---|\n| **value** |\n\n" +
    links +
    "\n\n![img](attachment://id)\n\n---\n\ntext <i>raw</i>\n\n```mermaid\ngraph TD\n```\n\nend";
  const doc = decode(source);
  expect(encode(doc)).toBe(source);
  // Exercise regeneration without letting cached source hide a lossy codec.
  const structural = (value: typeof doc) =>
    schema.node(
      "doc",
      null,
      value.content.content.map((n) =>
        n.type.create(
          {
            ...n.attrs,
            source: null,
            sourceStart: null,
            originalContent: null,
          },
          n.content,
          n.marks,
        ),
      ),
    );
  const rebuilt = structural(doc);
  expect(structural(decode(encode(rebuilt))).toJSON()).toEqual(
    rebuilt.toJSON(),
  );
  const types = new Set<string>();
  doc.descendants((n) => {
    types.add(n.type.name);
    n.marks.forEach((m) => types.add(m.type.name));
  });
  for (const type of [
    "heading",
    "bulletList",
    "orderedList",
    "taskItem",
    "codeBlock",
    "blockquote",
    "table",
    "bold",
    "italic",
    "strike",
    "code",
    "link",
    "mention",
    "image",
    "horizontalRule",
  ])
    expect(types.has(type), type).toBe(true);
  const edited = doc.replace(
    doc.content.size - 4,
    doc.content.size - 1,
    schema.node("paragraph", null, schema.text("END")).slice(0),
  );
  expect(encode(edited)).toBe(source.slice(0, -3) + "END");
});
it("assigns a stable cursor colour", () => {
  expect(authorColor("a")).toBe(authorColor("a"));
  expect(authorColor("b")).not.toBe(authorColor("a"));
});
it("keeps marks across links, task checkboxes, table alignment and code metadata on edits", () => {
  const source =
    "**one [two](https://example.com) three**\n\n- [ ] task\n- regular\n\n| left | right |\n| :--- | ---: |\n| a | b |\n\n```js example\nrun()\n```";
  const before = decode(source);
  let changed = before;
  for (const needle of ["three", "task", "right", "run()"]) {
    let pos = -1;
    changed.descendants((n, p) => {
      if (n.isText && n.text?.includes(needle))
        pos = p + n.text.indexOf(needle);
    });
    expect(pos).toBeGreaterThanOrEqual(0);
    changed = changed.replace(
      pos,
      pos + 1,
      schema
        .node(
          "paragraph",
          null,
          schema.text("X", changed.resolve(pos + 1).marks()),
        )
        .slice(0),
    );
  }
  const result = encode(changed);
  expect(result).toContain("js example");
  expect(result).toMatch(/\|\s*:-+\s*\|\s*-+:\s*\|/);
  expect(result).toContain("[ ]");
  expect(decode(result).textContent).toEqual(changed.textContent);
});

it("preserves paragraph boundaries when a heading with a single newline becomes plain text", () => {
  const doc = decode("# first\nsecond");
  const first = doc.firstChild!;
  const changed = schema.node("doc", null, [
    schema.node("paragraph", first.attrs, first.content),
    doc.lastChild!,
  ]);
  expect(decode(encode(changed)).childCount).toBe(2);
  expect(decode(encode(changed)).textContent).toBe("firstsecond");
});

it("opens empty blockquotes including quotes nested in lists", () => {
  const source = ">\n\n- >\n\nend";
  const doc = decode(source);
  doc.check();
  expect(encode(doc)).toBe(source);
});

it("preserves a link with an empty label when its paragraph changes", () => {
  const source = "[](/kept) some text";
  const doc = decode(source);
  const pos = doc.content.size - 1;
  const edited = doc.replace(
    pos,
    pos,
    schema.node("paragraph", null, schema.text("!")).slice(0),
  );
  expect(encode(edited)).toBe(source + "!");
});
it("keeps a leading BOM outside editable content", () => {
  const source = "\uFEFFIntro\n# Head\n\nLast";
  const doc = decode(source);
  expect(doc.childCount).toBe(3);
  expect(doc.firstChild!.textContent).toBe("Intro");
  const edited = schema.node("doc", doc.attrs, [
    ...doc.content.content.slice(0, -1),
    schema.node("paragraph", null, schema.text("Last edited")),
  ]);
  expect(encode(edited)).toBe(source + " edited");
});

it("preserves raw HTML and code when editing text inside a nested container", () => {
  for (const content of [
    "<div>\nHTML\n</div>",
    "````js\nraw\n````",
    "~~~~\nraw",
    "```\nraw\n```",
  ]) {
    for (const prefix of ["> ", "> - ", "- > "]) {
      const rest =
        prefix === "> - " ? ">   " : prefix === "- > " ? "  > " : "> ";
      const source =
        prefix +
        "edit\n" +
        rest.trimEnd() +
        "\n" +
        content
          .split("\n")
          .map((line) => rest + line)
          .join("\n");
      const doc = decode(source);
      let pos = 0;
      doc.descendants((n, p) => {
        if (n.isText && n.text === "edit") pos = p;
      });
      const edited = doc.replace(
        pos,
        pos + 4,
        schema.node("paragraph", null, schema.text("first edit")).slice(0),
      );
      const reopened = decode(encode(edited));
      expect(reopened.firstChild!.content.toJSON(), source).toEqual(
        edited.firstChild!.content.toJSON(),
      );
    }
  }
});

it("keeps appended paragraphs outside EOF fences", () => {
  for (const fence of ["```", "~~~~~", "````"])
    for (const suffix of ["", "\n", "\n\n"]) {
      const before = decode("first\n\n" + fence + "text\nraw code" + suffix);
      const added = schema.node("paragraph", null, schema.text("My paragraph"));
      const reopened = decode(
        encode(schema.node("doc", null, [...before.content.content, added])),
      );
      expect(reopened.childCount).toBe(3);
      expect(reopened.child(1).textContent).toBe(before.child(1).textContent);
      expect(reopened.lastChild!.textContent).toBe("My paragraph");
    }
});

it("closes open HTML blocks that ignore blank lines only when a new seam follows", () => {
  const cases: Array<[string, string]> = [
    ["<!-- pending", "-->"],
    ["<script>\nconst x = 1;", "</script>"],
    ["<SCRIPT type=\"module\">\nconst x = 1;", "</script>"],
    ["<pre>\nraw text", "</pre>"],
    ["<style>\nbody { color: red; }", "</style>"],
    ["<textarea>\ndraft", "</textarea>"],
    ["<?xml version=\"1.0\"", "?>"],
    ["<!DOCTYPE html", ">"],
    ["<!doctype html", ">"],
    ["<![CDATA[\nraw <data>", "]]>"],
  ];
  const added = schema.node("paragraph", null, schema.text("After"));
  for (const [source, terminator] of cases) {
    const original = decode(source);
    expect(encode(original), source).toBe(source);
    const saved = encode(
      schema.node("doc", null, [...original.content.content, added]),
    );
    expect(saved, source).toBe(`${source}\n${terminator}\n\nAfter`);
    const reopened = decode(saved);
    expect(reopened.childCount, source).toBe(2);
    expect(reopened.lastChild!.textContent, source).toBe("After");

    const closed = `${source}\n${terminator}`;
    const closedDoc = decode(closed);
    const savedClosed = encode(
      schema.node("doc", null, [...closedDoc.content.content, added]),
    );
    expect(savedClosed, closed).toBe(`${closed}\n\nAfter`);
  }
});

it("round-trips highlight marks cleanly to and from <mark> Markdown", () => {
  expect(schema.marks.highlight).toBeDefined();

  const source =
    "Before <mark>key point</mark> and <mark>mixed **bold** text</mark> and **outer <mark>inner</mark>**\n\n| Col |\n| --- |\n| <mark>cell</mark> |";
  const doc = decode(source);
  expect(encode(doc)).toBe(source);

  const highlightedTexts: string[] = [];
  doc.descendants((node) => {
    if (
      node.isText &&
      node.marks.some((mark) => mark.type.name === "highlight")
    ) {
      highlightedTexts.push(node.text!);
    }
  });
  expect(highlightedTexts).toEqual([
    "key point",
    "mixed ",
    "bold",
    " text",
    "inner",
    "cell",
  ]);

  // Strip cached source so serialize() must emit <mark>...</mark>.
  const stripped = schema.node(
    "doc",
    null,
    doc.content.content.map((n) =>
      n.type.create(
        {
          ...n.attrs,
          source: null,
          sourceStart: null,
          originalContent: null,
        },
        n.content,
        n.marks,
      ),
    ),
  );
  const serialized = encode(stripped);
  expect(serialized).toContain("<mark>key point</mark>");
  expect(serialized).toContain("<mark>mixed **bold** text</mark>");
  expect(serialized).toContain("<mark>cell</mark>");

  const reopened = decode(serialized);
  const reopenedStripped = schema.node(
    "doc",
    null,
    reopened.content.content.map((n) =>
      n.type.create(
        {
          ...n.attrs,
          source: null,
          sourceStart: null,
          originalContent: null,
        },
        n.content,
        n.marks,
      ),
    ),
  );
  expect(reopenedStripped.toJSON()).toEqual(stripped.toJSON());

  // Unpaired <mark> tags remain raw HTML without corrupting the document.
  for (const unpaired of ["keep <mark> open", "stray </mark> tag"]) {
    expect(encode(decode(unpaired))).toBe(unpaired);
  }
});

it.each([
  "@ ", "meet @ ", "@ foo", "@foo  ", "@foo  bar",
  "See @Alpha, next", "@Alpha;", "@版本。", "@版本，", "@Alpha\n", "@Alpha\nBeta",
  "mail@example", "@" + "a".repeat(81),
])("stops mention lookup in prose: %s", text => {
  expect(mentionTermAtCaret(text)).toBeUndefined();
});

it.each(["", "Alice [QA]", "v1.2", "fix: auth", "a".repeat(80)])("preserves mention titles and identifiers: %s", term => {
  expect(mentionTermAtCaret("See @" + term)).toBe(term);
});
