import { expect, test } from "vitest";
import { commentSkillOptions } from "./comment-skills";

const skill = (skillId: string, name: string, enabled = true, description = "") => ({ skillId, name, description, enabled });

test("comment skills come from the routed agents, enabled only, once each, matching name or description", () => {
  const lists = [
    [skill("s1", "review-pr"), skill("s2", "release-notes", false), skill("s3", "triage", true, "Review incoming bugs")],
    [skill("s1", "review-pr"), skill("s4", "deploy")],
  ];
  expect(commentSkillOptions("rev", lists)).toEqual([
    { id: "s1", name: "review-pr", description: "" },
    { id: "s3", name: "triage", description: "Review incoming bugs" },
  ]);
  expect(commentSkillOptions("", lists)).toEqual([]);
  expect(commentSkillOptions("release", lists)).toEqual([]);
});
