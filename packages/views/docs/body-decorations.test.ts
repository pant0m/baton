import { authorsForBlocks, decode, splitBlocks } from "@baton/editor";
import { expect, it } from "vitest";
import { anchoredThreads, blockAuthors, decorations, selectionAnchor } from "./body-decorations";

it("anchors the selected occurrence of repeated marked text", () => {
  const doc = decode("first **quote** here\n\nsecond *quote* there");
  let from = 0;
  doc.descendants((n, pos) => {
    if (n.text === "quote") from = pos;
  });
  expect(selectionAnchor(doc, from, from + 5)).toEqual({
    anchorQuote: "quote",
    anchorPrefix: "first quote here\n\nsecond ",
    anchorSuffix: " there",
  });
});
it("suppresses single-author and mismatched block metadata", () => {
  const source = "first\n\nsecond",
    member = {
      id: "m",
      type: "member" as const,
      updated_at: "2026-12-02T00:00:00Z",
    };
  expect(
    blockAuthors(decode(source), splitBlocks(source), [member, member], member),
  ).toEqual([]);
  expect(
    blockAuthors(decode(source), splitBlocks(source), [member], member),
  ).toEqual([]);
});

it("keeps the neighbor's avatar when a local edit duplicates its paragraph", () => {
  const original = splitBlocks("first\n\nsecond");
  const author = { id: "original", type: "member" as const, updated_at: "2026-12-02T00:00:00Z" };
  const editor = { ...author, id: "editor" };
  expect(blockAuthors(decode("second\n\nsecond"), original, [author, author], editor)).toEqual([editor, author]);
});

it("highlights a discussion selection spanning a mention and a hard break", () => {
  const doc = decode("see [Atlas](mention://doc/atlas)  \nnext");
  const from = 1,
    to = doc.content.size - 1;
  const selection = selectionAnchor(doc, from, to);
  expect(selection.anchorQuote).toBe("see Atlas\nnext");
  const highlights = decorations(
    doc,
    [],
    [{ id: "thread", parentId: null, ...selection }],
    () => {
      throw new Error("unexpected avatar");
    },
    () => "",
  ).find();
  expect(highlights.map(({ from, to }) => [from, to])).toEqual([[from, to]]);
});

it("maps UTF-8 byte ranges onto editor blocks and keeps unattributed spans blank", () => {
  const source = "first 😀\n\nsecond\n\nunattributed\n\nlast";
  const encoder = new TextEncoder();
  const blocks = splitBlocks(source);
  const b0 = encoder.encode(blocks[0]!).length;
  const b1 = b0 + encoder.encode(blocks[1]!).length;
  const b2 = b1 + encoder.encode(blocks[2]!).length;
  const b3 = b2 + encoder.encode(blocks[3]!).length;
  const alice = { id: "alice", type: "member" as const, updated_at: "2026-12-02T00:00:00Z", start: 0, end: b1 };
  const bot = { id: "bot", type: "agent" as const, updated_at: "2026-12-02T00:00:00Z", start: b2, end: b3 };
  const mapped = authorsForBlocks(source, [alice, bot]);
  expect(mapped.map((a) => a?.id)).toEqual(["alice", "alice", undefined, "bot"]);
  expect(
    blockAuthors(decode(source), blocks, mapped, {
      id: "viewer",
      type: "member",
      updated_at: "2026-12-02T00:00:00Z",
    }).map((a) => a?.id),
  ).toEqual(["alice", "alice", undefined, "bot"]);
});

it("hides inactive resolved highlights while keeping attachment status and marking the active thread", () => {
  const doc = decode("Alpha passage and Beta passage");
  const comments = [
    { id: "open-1", parentId: null, anchorQuote: "Alpha", anchorPrefix: "", anchorSuffix: " passage", resolvedAt: null },
    {
      id: "resolved-1",
      parentId: null,
      anchorQuote: "Beta",
      anchorPrefix: "and ",
      anchorSuffix: " passage",
      resolvedAt: "2026-12-02T00:00:00Z",
    },
  ];
  const noAvatar = () => {
    throw new Error("unexpected avatar");
  };

  // Both open and resolved anchored passages remain attached.
  expect(anchoredThreads(doc, comments)).toEqual({ attached: new Set(["open-1", "resolved-1"]), edited: new Set() });

  // Without an active thread, only the open thread is highlighted.
  const idle = decorations(doc, [], comments, noAvatar, () => "").find();
  expect(idle.map((d) => d.spec.thread)).toEqual(["open-1"]);

  // Activating the resolved thread highlights it with data-thread-active="true".
  const activeResolved = decorations(doc, [], comments, noAvatar, () => "", undefined, "resolved-1").find();
  expect(activeResolved.map((d) => d.spec.thread)).toEqual(["open-1", "resolved-1"]);
  const resolvedDeco = activeResolved.find((d) => d.spec.thread === "resolved-1") as unknown as {
    type?: { attrs?: Record<string, string> };
  };
  expect(resolvedDeco.type?.attrs?.["data-thread-active"]).toBe("true");
});

it("keeps a thread on its passage when the quoted text was edited between unchanged neighbours", () => {
  const anchor = (id: string, quote: string, prefix: string, suffix: string) =>
    ({ id, parentId: null, anchorQuote: quote, anchorPrefix: prefix, anchorSuffix: suffix, resolvedAt: null });
  const doc = decode("Intro line here.\n\nThe launch moves to Friday after review.\n\nClosing words.");
  const comments = [
    anchor("edited", "moves to Monday", "Intro line here.\n\nThe launch ", " after review."),
    anchor("at-start", "Opening", "", " line here."),
    anchor("lost", "vanished words", "nothing like this ", " anywhere else"),
    anchor("deleted", "gone", "Intro line here.", "\n\nThe launch"),
    anchor("exact", "Closing", "review.\n\n", " words."),
  ];
  expect(anchoredThreads(doc, comments)).toEqual({
    attached: new Set(["edited", "at-start", "exact"]),
    edited: new Set(["edited", "at-start"]),
  });
  const marks = decorations(doc, [], comments, () => { throw new Error("unexpected avatar"); }, () => "").find();
  const edited = marks.find(d => d.spec.thread === "edited")!;
  expect(doc.textBetween(edited.from, edited.to)).toBe("moves to Friday");
  const start = marks.find(d => d.spec.thread === "at-start")!;
  expect(doc.textBetween(start.from, start.to)).toBe("Intro");
});

it("does not guess a passage when the unchanged neighbours occur more than once", () => {
  const doc = decode("See the plan below.\n\nSee the draft below.");
  const comments = [{ id: "ambiguous", parentId: null, anchorQuote: "final", anchorPrefix: "See the ", anchorSuffix: " below.", resolvedAt: null }];
  expect(anchoredThreads(doc, comments)).toEqual({ attached: new Set(), edited: new Set() });
});
