import { expect, test } from "vitest";
import { descriptionMentionOptions } from "./description-mentions";

const member = { userId: "u1", name: "Ada Atlas", avatar: "" };
const project = (id: string, name: string) => ({ id, name });
const doc = (id: string, title: string) => ({ id, title, archivedAt: null });

test("descriptions offer members, then projects, then docs that match the term", () => {
  const options = descriptionMentionOptions("atl", {
    members: [member, { userId: "u2", name: "Bob", avatar: "" }],
    projects: [project("p1", "Atlas"), project("p3", "Zeus")],
    docs: [doc("d1", "Atlas spec")],
  });
  expect(options.map(option => [option.type, option.id])).toEqual([["member", "u1"], ["project", "p1"], ["doc", "d1"]]);
});
