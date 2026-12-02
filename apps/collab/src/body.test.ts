import { readFileSync } from "node:fs";
import { validateBody } from "./body";
import { expect, test } from "vitest";
import * as Y from "yjs";
import { patch, markdown, recover, writerRanges } from "./body";
test("structural patch preserves unchanged paragraphs", () => {
  const doc = new Y.Doc();
  patch(doc, "first\n\nmiddle\n\nlast");
  const middle = doc.getXmlFragment("body").get(1);
  patch(doc, "FIRST\n\nmiddle\n\nLAST");
  expect(doc.getXmlFragment("body").get(1)).toBe(middle);
  expect(markdown(doc)).toBe("FIRST\n\nmiddle\n\nLAST");
});
test("overlap keeps both edits and includes untouched context once", () => {
  expect(
    recover("top\n\nbase\n\nend", "top\n\ndirect\n\nend", "top\n\nlive\n\nend"),
  ).toBe("top\n\ndirect\n\nlive\n\nend");
});

test("empty editor paragraphs do not shift stored block writers", () => {
  const doc = new Y.Doc();
  patch(doc, "first\n\nsecond");
  doc.getXmlFragment("body").insert(1, [new Y.XmlElement("paragraph")]);
  const bytes = Buffer.from(markdown(doc));
  expect(
    writerRanges(doc).map(({ start, end }) =>
      bytes.subarray(start, end).toString(),
    ),
  ).toEqual(["first\n\n", "\n\n", "second"]);
});

test("an interior block keeps its CRDT identity across two disjoint insertions", () => {
  const doc = new Y.Doc();
  patch(doc, "a\n\nb\n\nc\n\nd");
  const b = doc.getXmlFragment("body").get(1),
    c = doc.getXmlFragment("body").get(2);
  patch(doc, "A\n\nextra\n\nb\n\nc\n\nother\n\nD");
  expect(doc.getXmlFragment("body").get(2)).toBe(b);
  expect(doc.getXmlFragment("body").get(3)).toBe(c);
});
test("recovery recognizes checkpoint typing already extended by the solo editor across an anchor", () => {
  expect(
    recover(
      "First\n\nAnchor\n\nSecond",
      "First before gap solo\n\nAnchor\n\nDirect",
      "First before\n\nAnchor\n\nSecond",
    ),
  ).toBe("First before gap solo\n\nAnchor\n\nDirect");
});

test("keeps both disputed spans in writer order when repeated blocks make alignment ambiguous", () => {
  expect(
    recover(
      "todo\n\nother\n\ntodo\n\ntodo",
      "Remote\n\nother\n\ntodo\n\ntodo",
      "Local\n\nother\n\nOther edit\n\ntodo",
    ),
  ).toBe("Remote\n\nLocal\n\nother\n\nOther edit\n\ntodo");
});

test("keeps the document BOM when a live edit deletes the first block", () => {
  const doc = new Y.Doc();
  patch(doc, "\uFEFFfirst\n\nsecond");
  doc.getXmlFragment("body").delete(0);
  expect(markdown(doc)).toBe("\uFEFFsecond");
  patch(doc, "second");
  expect(markdown(doc)).toBe("second");
});
test("shares unchanged context in a near-limit repeated document on conflict", () => {
  const prefix = "context\n\n".repeat(120000);
  expect(
    recover(prefix + "old", prefix + "direct", prefix + "live") ===
      prefix + "direct\n\nlive",
  ).toBe(true);
});

test("the serializer attributes a closing EOF fence to its code node", () => {
  const doc = new Y.Doc();
  patch(doc, "~~~\nx");
  const paragraph = new Y.XmlElement("paragraph"),
    text = new Y.XmlText();
  text.insert(0, "😀");
  paragraph.insert(0, [text]);
  doc.getXmlFragment("body").insert(1, [paragraph]);
  const bytes = Buffer.from(markdown(doc));
  expect(
    writerRanges(doc).map((r) => bytes.subarray(r.start, r.end).toString()),
  ).toEqual(["~~~\nx\n~~~\n\n", "😀"]);
  doc.destroy();
});

test("anchors and independent edits survive two separate conflicts exactly once", () => {
  const render = (parts: string[]) => parts.join("\n\n");
  const base = render(["a", "anchor 1", "b", "anchor 2", "c"]);
  const direct = render(["A", "anchor 1", "direct", "anchor 2", "C"]);
  const draft = render(["AA", "anchor 1", "b", "anchor 2", "CC"]);
  expect(recover(base, direct, draft)).toBe(
    render(["A", "AA", "anchor 1", "direct", "anchor 2", "C", "CC"]),
  );
});
test("retains one copy of the large common paragraph during recovery", () => {
  const common = "# Header\n\n" + "text ".repeat(222000) + "\n\n";
  expect(
    recover(common + "old", common + "direct", common + "live") ===
      common + "direct\n\nlive",
  ).toBe(true);
});

test("Go and Node admit the same Markdown byte vectors", () => {
  const cases = JSON.parse(
    readFileSync(
      new URL(
        "../../../server/internal/service/testdata/doc-body.json",
        import.meta.url,
      ),
      "utf8",
    ),
  );
  for (const v of cases) {
    let accepted = false;
    try {
      const unit = new TextDecoder("utf-8", { fatal: true }).decode(
        Buffer.from(v.unit, "base64"),
      );
      accepted = !validateBody(unit.repeat(v.repeat));
    } catch {
      /* ill-formed wire text */
    }
    expect(accepted, v.name).toBe(v.valid);
  }
});

test("patch preserves CRDT block identity when trailing separators appear or disappear", () => {
  const gained = new Y.Doc();
  patch(gained, "base");
  const liveNode = gained.getXmlFragment("body").get(0) as Y.XmlElement;
  (liveNode.get(0) as Y.XmlText).delete(0, 4);
  (liveNode.get(0) as Y.XmlText).insert(0, "live");
  const tailNode = new Y.XmlElement("paragraph"),
    tailText = new Y.XmlText();
  tailText.insert(0, "tail");
  tailNode.insert(0, [tailText]);
  gained.getXmlFragment("body").insert(1, [tailNode]);

  patch(gained, "direct\n\nlive\n\ntail");
  expect(gained.getXmlFragment("body").get(1)).toBe(liveNode);
  expect(gained.getXmlFragment("body").get(2)).toBe(tailNode);
  expect(markdown(gained)).toBe("direct\n\nlive\n\ntail");
  gained.destroy();

  const lost = new Y.Doc();
  patch(lost, "base\n\ntail");
  const movedToEof = lost.getXmlFragment("body").get(0) as Y.XmlElement;
  (movedToEof.get(0) as Y.XmlText).delete(0, 4);
  (movedToEof.get(0) as Y.XmlText).insert(0, "live");

  patch(lost, "direct\n\nlive");
  expect(lost.getXmlFragment("body").get(1)).toBe(movedToEof);
  expect(markdown(lost)).toBe("direct\n\nlive");
  lost.destroy();
});
