import * as fc from "fast-check";
import { describe, expect, it } from "vitest";
import { decode, encode, encodeParts, schema, splitChunks } from "./index.ts";

const mdBlockArb = fc.oneof(
  fc.constant("# Heading One"),
  fc.constant("## Heading Two"),
  fc.constant("### Heading Three"),
  fc
    .stringMatching(/^[A-Za-z0-9 .,!?_-]{1,32}$/)
    .map((s) => s.trim() || "text"),
  fc.constant("- alpha\n- beta"),
  fc.constant("1. first\n2. second"),
  fc.constant("- [ ] todo item\n- [x] done item"),
  fc.constant("> quoted line\n> second line"),
  fc.constant("```ts\nconst x = 1;\n```"),
  fc.constant("~~~\nplain fence\n~~~"),
  fc.constant("| col a | col b |\n| --- | --- |\n| 1 | 2 |"),
  fc.constant("---"),
  fc.constant("See [@Alice](mention://member/00000000-0000-4000-8000-000000000001) and <mark>note</mark>."),
  fc.constant("<!-- html comment -->"),
  fc.constant("中文段落 😀 **bold** *italic* `code`"),
);

const markdownDocArb = fc
  .tuple(
    fc.boolean(),
    fc.array(mdBlockArb, { minLength: 1, maxLength: 7 }),
    fc.constantFrom("\n\n", "\r\n\r\n"),
    fc.constantFrom("", "\n", "\r\n"),
  )
  .map(([bom, blocks, sep, tail]) => (bom ? "\uFEFF" : "") + blocks.join(sep) + tail);

describe("P3: Markdown <-> ProseMirror round-trip properties", () => {
  it("preserves arbitrary generated markdown source losslessly across decode/encode and JSON checkpoints", () => {
    fc.assert(
      fc.property(markdownDocArb, (source) => {
        const doc = decode(source);
        const encoded = encode(doc);
        expect(encoded).toBe(source);

        const fromJson = schema.nodeFromJSON(doc.toJSON());
        expect(encode(fromJson)).toBe(source);
        expect(encodeParts(doc).join("")).toBe(source);
      }),
      { numRuns: 150 },
    );
  });

  it("editing a single textblock preserves untouched prefix/suffix bytes and reaches a fixed point", () => {
    fc.assert(
      fc.property(
        markdownDocArb,
        fc.nat({ max: 20 }),
        fc.stringMatching(/^[A-Za-z0-9]{1,8}$/),
        (source, pick, suffix) => {
          const doc = decode(source);
          const textblocks = doc.content.content.filter(
            (n) => n.isTextblock && n.textContent.length > 0 && typeof n.attrs.sourceStart === "number" && typeof n.attrs.source === "string",
          );
          if (textblocks.length === 0) return;

          const target = textblocks[pick % textblocks.length]!;
          const start = target.attrs.sourceStart as number;
          const origSource = target.attrs.source as string;
          const editedNode = target.copy(
            target.content.append(schema.node("paragraph", null, schema.text(" " + suffix)).content),
          );
          const nextDoc = schema.node(
            "doc",
            doc.attrs,
            doc.content.content.map((n) => (n === target ? editedNode : n)),
          );
          const nextMd = encode(nextDoc);

          expect(nextMd.startsWith(source.slice(0, start))).toBe(true);
          expect(nextMd.endsWith(source.slice(start + origSource.length))).toBe(true);
          // Re-decoding and re-encoding the edited document must be an exact fixed point.
          expect(encode(decode(nextMd))).toBe(nextMd);
        },
      ),
      { numRuns: 120 },
    );
  });

  it("splitChunks partitions any arbitrary string losslessly", () => {
    fc.assert(
      fc.property(fc.string({ maxLength: 200 }), (text) => {
        expect(splitChunks(text).join("")).toBe(text);
      }),
      { numRuns: 200 },
    );
  });
});
