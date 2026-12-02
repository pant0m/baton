import { it, expect } from "vitest";
import { decode, encode, schema } from "./index.ts";
it("preserves source on decode and checkpoint reconstruction", () => {
  let rng = 34039;
  const rand = (n: number) =>
    ((rng = (Math.imul(rng, 1664525) + 1013904223) >>> 0) >>> 8) % n;
  const picks = (a: string[]) => a[rand(a.length)]!;
  const syntax = [
    String.fromCharCode(96).repeat(3),
    "    x",
    "\tx",
    "\t- x",
    "  - x",
    "> > x",
    "> continued",
    "lazy",
    ">",
    "| a | b |",
    "| a\\|b | b |",
    "| a | |",
    "| - | - |",
    "- | -",
    "=====",
    "---",
    "# Notes",
    "[a]: /url",
    " [a]: <foo>",
    '  "title"',
    "[^a]: x",
    "    continuation",
    "[a\\]]: /url",
    "<pre>",
    "</pre>",
    "<!-- c",
    "-->",
    "<?x",
    "?>",
    "<!X",
    "<![CDATA[",
    "]]>",
    "<div>",
    "</div>",
    "<custom-widget>",
    "- [ ] task",
    "- [x] task",
    "-",
    "+",
    "1.",
    "2. item",
    "😀字",
    "\u200b",
    "\u0000",
    "\uFEFFx",
    "\uFEFF",
    "# \u200b",
    "\u00a0",
    " \t ",
    "x  ",
    "***",
    "plain",
    "",
  ];
  const split = [
    ...new Set([
      "plain\n| a | b |\n| - | - |\ny",
      "| a | |\n| - | - |\ny",
      "| a | b |\n| - | - |\n    code",
      "| a | b |\n| - | - |\n<custom-widget>",
      '| a | b |\n| - | - |\n[a]: /u\n  "t"',
      "> hello\n\t> nested\nlazy\n---",
      "a\n *\t\nb",
      "\uFEFF\n# x\n\nok",
      "\uFEFF\uFEFF# x\n\nok",
      "\uFEFF",
      '[a]: /u "t"\n[a]',
      "\n",
      "\n\n",
      "\r",
      "\r\n",
      "\r\r\n",
      "x\r# y\rz",
      ...Array.from(
        { length: 8500 },
        () =>
          Array.from({ length: 2 + rand(8) }, () => picks(syntax)).join(
            picks(["\n", "\n", "\n", "\r\n", "\r", "\n\n", "\n \n"]),
          ) + (rand(4) === 0 ? "\n" : ""),
      ),
    ]),
  ];
  expect(split.length).toBe(8479);
  for (const source of split) {
    const doc = decode(source);
    expect(encode(doc)).toBe(source);
    expect(encode(schema.nodeFromJSON(doc.toJSON()))).toBe(source);
  }
}, 30000);
it("retains surrounding source and escaped mention labels on a paragraph edit", () => {
  const link = "[a\\]b](mention://doc/example)",
    before = ">\nplain\n\n> ~~~\n> ~~~\n\n",
    after = "\n\n- > item\n";
  const doc = decode(before + link + " edited" + after);
  const node = doc.child(doc.childCount - 2);
  const edited = node.copy(
    node.content.append(
      schema.node("paragraph", null, schema.text("!")).content,
    ),
  );
  expect(
    encode(
      schema.node("doc", doc.attrs, [
        ...doc.content.content.slice(0, -2),
        edited,
        doc.lastChild!,
      ]),
    ),
  ).toBe(before + link + " edited!" + after);
});
