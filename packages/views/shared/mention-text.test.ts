import { expect, test } from "vitest";
import { collapseMentions, expandMentions, mentionRanges, parseMentionText, editMentionText, remapMentionOffset, serializeMentionText, mentionInsertion, type MentionRef } from "./mention-text";

const agent = "55660960-12af-4646-b124-f6cc0ec45ec4";
const member = "11111111-2222-4333-8444-555555555555";
const project = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee";
const link = (label: string, type: string, id: string) => `[@${label}](mention://${type}/${id})`;

test("mention links collapse to their visible name and expand back to the same markdown", () => {
  const markdown = `请 ${link("Baton UI/UX 体验设计师", "agent", agent)} 看一下，抄送 ${link("李煜", "member", member)}。`;
  const { text, mentions } = collapseMentions(markdown);
  expect(text).toBe("请 @Baton UI/UX 体验设计师 看一下，抄送 @李煜。");
  expect(mentions.get("Baton UI/UX 体验设计师")).toEqual({ type: "agent", id: agent });
  expect(expandMentions(text, mentions)).toBe(markdown);
});

test("escaped label characters are shown plainly and escaped again on the way back", () => {
  const markdown = link("Architect \\[Lead\\] \\`x\\`", "agent", agent) + " hi";
  const { text, mentions } = collapseMentions(markdown);
  expect(text).toBe("@Architect [Lead] `x` hi");
  expect(expandMentions(text, mentions)).toBe(markdown);
});

test("the longest matching name wins, and unknown @words and existing links are left alone", () => {
  const mentions = new Map<string, MentionRef>([
    ["Baton", { type: "project", id: project }],
    ["Baton UI", { type: "agent", id: agent }],
  ]);
  expect(expandMentions("@Baton UI and @Baton and @nobody", mentions))
    .toBe(`${link("Baton UI", "agent", agent)} and ${link("Baton", "project", project)} and @nobody`);
  const raw = `see ${link("Baton", "project", project)}`;
  expect(expandMentions(raw, mentions)).toBe(raw);
});

test("links that cannot be shown by name without changing their meaning stay as written", () => {
  // Two entities share one name: only the first collapses.
  const clash = `${link("Alex", "member", member)} ${link("Alex", "agent", agent)}`;
  const collapsed = collapseMentions(clash);
  expect(collapsed.text).toBe(`@Alex ${link("Alex", "agent", agent)}`);
  expect(expandMentions(collapsed.text, collapsed.mentions)).toBe(clash);

  // Collapsing "@Baton" before " UI" would read as the longer name, so nothing collapses.
  const ambiguous = `${link("Baton", "project", project)} UI ${link("Baton UI", "agent", agent)}`;
  expect(collapseMentions(ambiguous)).toEqual({ text: ambiguous, mentions: new Map() });

  // Labels without the @ marker, other link schemes and malformed IDs are not mentions to collapse.
  for (const other of [`[Related](mention://issue/${agent})`, "[@x](https://example.test)", "[@x](mention://agent/nope)"]) {
    expect(collapseMentions(other).text).toBe(other);
  }
});

test("a name only links where it stands as its own word", () => {
  const mentions = new Map<string, MentionRef>([["Mika", { type: "agent", id: agent }]]);
  const mika = link("Mika", "agent", agent);
  expect(expandMentions("mail me@Mika.dev or @Mikado, but 请@Mika看 and (@Mika)", mentions))
    .toBe(`mail me@Mika.dev or @Mikado, but 请${mika}看 and (${mika})`);
});

test("typing keeps a stable round trip so the caret never jumps", () => {
  const mentions = new Map<string, MentionRef>([["Mika", { type: "agent", id: agent }]]);
  for (const typed of ["@", "@Mi", "@Mika", "@Mika ", "a@Mika你好", "(@Mika)", "@Mika @Mika", "mail me@Mikado"]) {
    const markdown = expandMentions(typed, mentions);
    expect(collapseMentions(markdown).text).toBe(typed);
  }
});

test("choosing a suggestion inserts its name, or the full link when the name is already taken", () => {
  const mentions = new Map<string, MentionRef>();
  expect(mentionInsertion({ type: "agent", id: agent, name: "Mika" }, mentions)).toBe("@Mika ");
  expect(mentions.get("Mika")).toEqual({ type: "agent", id: agent });
  expect(mentionInsertion({ type: "agent", id: agent, name: "Mika" }, mentions)).toBe("@Mika ");
  expect(mentionInsertion({ type: "member", id: member, name: "Mika" }, mentions)).toBe(`${link("Mika", "member", member)} `);
  expect(mentionInsertion({ type: "issue", id: project, name: "Fix login", insertLabel: "ACM-1 Fix login" }, mentions))
    .toBe("@ACM-1 Fix login ");
  expect(mentions.get("ACM-1 Fix login")).toEqual({ type: "issue", id: project });
});

test("ranges exclude unknown names, addresses and longer words", () => {
  const mentions = new Map<string, MentionRef>([["Mika", { type: "agent", id: agent }]]);
  expect(mentionRanges("@x @Mika a@Mika @Mikado (@Mika)", mentions))
    .toEqual([{ start: 3, end: 8 }, { start: 25, end: 30 }]);
});

test("a hand-typed copy of a selected name remains plain across draft restoration", () => {
  const selected = link("Mika", "agent", agent);
  const original = parseMentionText(selected + " ");
  const edited = editMentionText(original, "@Mika @Mika", 11);
  expect(edited.ranges.map(({ start, end }) => [start, end])).toEqual([[0, 5]]);
  expect(serializeMentionText(edited)).toBe(selected + " @Mika");
  expect(parseMentionText(serializeMentionText(edited))).toEqual(edited);
  expect(editMentionText(edited, "@Mika", 0).ranges).toEqual([]);
});

test("a document link is shown by the title it is given and is written back unchanged", () => {
  const first = `[doc](mention://doc/${project})`;
  const second = `[doc](mention://doc/${member})`;
  const markdown = `see ${first} and ${second} now`;
  // A document link carries no title, so without one it can only be shown by its fixed label.
  expect(parseMentionText(markdown).text).toBe("see @doc and " + second + " now");
  const titles = new Map([[project, "Launch plan"], [member, "Launch plan"]]);
  const shown = parseMentionText(markdown, titles);
  // Two documents with one title cannot both be shown by it; the second stays as written.
  expect(shown.text).toBe("see @Launch plan and " + second + " now");
  expect(shown.ranges).toEqual([{ start: 4, end: 16, link: first }]);
  expect(serializeMentionText(shown)).toBe(markdown);
  // A title that cannot stand for a link in the input is not used.
  expect(parseMentionText(markdown, new Map([[project, "Launch plan"], [member, " padded"]])).text)
    .toBe("see @Launch plan and @doc now");
});

test("remapMentionOffset keeps offsets before, between and after resolved document titles aligned", () => {
  const first = `[doc](mention://doc/${project})`;
  const second = `[doc](mention://doc/${member})`;
  const markdown = `prefix ${first} mid ${second} tail`;
  const before = parseMentionText(markdown);
  const after = parseMentionText(markdown, new Map([[project, "Architecture Spec"], [member, "Runbook"]]));

  expect(before.text).toBe(`prefix @doc mid ${second} tail`);
  expect(after.text).toBe("prefix @Architecture Spec mid @Runbook tail");

  expect(remapMentionOffset(before, after, "pref".length)).toBe("pref".length);
  expect(remapMentionOffset(before, after, "prefix ".length)).toBe("prefix ".length);
  expect(remapMentionOffset(before, after, "prefix @doc mi".length)).toBe("prefix @Architecture Spec mi".length);
  expect(remapMentionOffset(before, after, before.text.length - "ail".length)).toBe(after.text.length - "ail".length);
  expect(remapMentionOffset(before, after, before.text.length)).toBe(after.text.length);
});
