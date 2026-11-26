// @vitest-environment node
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { expect, test } from "vitest";
import { deriveIssuePrefix, isValidIssuePrefix, isValidSlug, reservedSlugs, slugify } from "./slug";

test("slugify", () => {
  expect(slugify("Acme Inc")).toBe("acme-inc");
  expect(slugify("  Go!! Team ")).toBe("go-team");
  expect(slugify("我的团队")).toBe("");
  expect(slugify(`${"a".repeat(39)}!${"b".repeat(20)}`)).toBe("a".repeat(39));
  expect(slugify("a".repeat(60))).toHaveLength(40);
});

test("deriveIssuePrefix", () => {
  expect(deriveIssuePrefix("acme-inc")).toBe("ACM");
  expect(deriveIssuePrefix("go")).toBe("GO");
  expect(deriveIssuePrefix("42-labs")).toBe("LAB");
  expect(deriveIssuePrefix("123")).toBe("BAT");
});

test("isValidSlug rejects reserved words and bad shapes", () => {
  for (const slug of ["login", "a", "-ab", "ab-", "a--b", "Acme", "a".repeat(41)]) {
    expect(isValidSlug(slug)).toBe(false);
  }
  expect(isValidSlug("acme-inc")).toBe(true);
  expect(isValidSlug("a".repeat(40))).toBe(true);
});

test("reserved slugs exactly mirror the Go service list", () => {
  const goPath = fileURLToPath(new URL(
    "../../../server/internal/service/reserved_slugs.go",
    import.meta.url,
  ));
  const goSource = readFileSync(goPath, "utf8");
  const goSlugs = Array.from(goSource.matchAll(/^\s*"([^"]+)":\s*\{\},$/gm), (match) => match[1]);

  expect(goSlugs).toHaveLength(14);
  expect([...reservedSlugs].sort()).toEqual(goSlugs.sort());
});

test("isValidIssuePrefix", () => {
  expect(isValidIssuePrefix("ACM")).toBe(true);
  expect(isValidIssuePrefix("A1")).toBe(true);
  expect(isValidIssuePrefix("A123456789")).toBe(true);
  for (const prefix of ["A", "1AB", "abc", "A1234567890", "A-B"]) {
    expect(isValidIssuePrefix(prefix)).toBe(false);
  }
});
