import { expect, test } from "vitest";
import { SLASH_BLOCK_ITEMS, matchesSlashBlockItem } from "./insert-menu";

function matchKeys(term: string): string[] {
  return SLASH_BLOCK_ITEMS.filter((item) => matchesSlashBlockItem(item, term)).map((item) => item.key);
}

test("slash menu matches full pinyin syllables and initials for every localized Chinese block item", () => {
  expect(matchKeys("biaoti")).toEqual(["docBlockHeading1", "docBlockHeading", "docBlockHeading3"]);
  expect(matchKeys("bt")).toEqual(["docBlockHeading1", "docBlockHeading", "docBlockHeading3"]);
  expect(matchKeys("biaoti1")).toEqual(["docBlockHeading1"]);
  expect(matchKeys("bt1")).toEqual(["docBlockHeading1"]);
  expect(matchKeys("biaoti2")).toEqual(["docBlockHeading"]);
  expect(matchKeys("bt2")).toEqual(["docBlockHeading"]);
  expect(matchKeys("biaoti3")).toEqual(["docBlockHeading3"]);
  expect(matchKeys("bt3")).toEqual(["docBlockHeading3"]);
  expect(matchKeys("yijibiaoti")).toEqual(["docBlockHeading1"]);
  expect(matchKeys("erjibiaoti")).toEqual(["docBlockHeading"]);
  expect(matchKeys("sanjibiaoti")).toEqual(["docBlockHeading3"]);

  expect(matchKeys("liebiao")).toEqual(["docBlockBullet", "docBlockOrdered", "docBlockTasks"]);
  expect(matchKeys("lb")).toEqual(["docBlockBullet", "docBlockOrdered", "docBlockTasks"]);
  expect(matchKeys("wuxuliebiao")).toEqual(["docBlockBullet"]);
  expect(matchKeys("wxlb")).toEqual(["docBlockBullet"]);
  expect(matchKeys("youxuliebiao")).toEqual(["docBlockOrdered"]);
  expect(matchKeys("yxlb")).toEqual(["docBlockOrdered"]);
  expect(matchKeys("daiban")).toEqual(["docBlockTasks"]);
  expect(matchKeys("db")).toEqual(["docBlockTasks"]);
  expect(matchKeys("dblb")).toEqual(["docBlockTasks"]);

  expect(matchKeys("daima")).toEqual(["docBlockCode"]);
  expect(matchKeys("dm")).toEqual(["docBlockCode"]);
  expect(matchKeys("daimakuai")).toEqual(["docBlockCode"]);
  expect(matchKeys("dmk")).toEqual(["docBlockCode"]);

  expect(matchKeys("zhengwen")).toEqual(["docBlockParagraph"]);
  expect(matchKeys("zw")).toEqual(["docBlockParagraph"]);
  expect(matchKeys("duanluo")).toEqual(["docBlockParagraph"]);
  expect(matchKeys("dl")).toEqual(["docBlockParagraph"]);

  expect(matchKeys("yinyong")).toEqual(["docBlockQuote"]);
  expect(matchKeys("yy")).toEqual(["docBlockQuote"]);

  expect(matchKeys("tubiao")).toEqual(["docBlockMermaid"]);
  expect(matchKeys("tb")).toEqual(["docBlockMermaid"]);
  expect(matchKeys("liuchengtu")).toEqual(["docBlockMermaid"]);
  expect(matchKeys("lct")).toEqual(["docBlockMermaid"]);

  expect(matchKeys("biaoge")).toEqual(["docBlockTable"]);
  expect(matchKeys("bg")).toEqual(["docBlockTable"]);

  expect(matchKeys("fenge")).toEqual(["docBlockRule"]);
  expect(matchKeys("fengexian")).toEqual(["docBlockRule"]);
  expect(matchKeys("fgx")).toEqual(["docBlockRule"]);

  expect(matchKeys("tupian")).toEqual(["docBlockImage"]);
  expect(matchKeys("tp")).toEqual(["docBlockImage"]);

  expect(matchKeys("wenjian")).toEqual(["docBlockFile"]);
  expect(matchKeys("wj")).toEqual(["docBlockFile"]);
  expect(matchKeys("fujian")).toEqual(["docBlockFile"]);
  expect(matchKeys("fj")).toEqual(["docBlockFile"]);
});

test("slash menu pinyin matching is case-insensitive, ignores spaces, and avoids cross-syllable false positives", () => {
  expect(matchKeys("BiaoTi")).toEqual(["docBlockHeading1", "docBlockHeading", "docBlockHeading3"]);
  expect(matchKeys("biao ti 2")).toEqual(["docBlockHeading"]);
  expect(matchKeys("DM")).toEqual(["docBlockCode"]);
  // Cross-syllable "ul" inside "youxuliebiao" must not leak orderedList into /ul.
  expect(matchKeys("ul")).toContain("docBlockBullet");
  expect(matchKeys("ul")).not.toContain("docBlockOrdered");
  expect(matchKeys("ol")).toEqual(["docBlockOrdered"]);
  expect(matchKeys("zzzzzz")).toEqual([]);
});
