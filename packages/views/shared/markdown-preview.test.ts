import { expect, test } from "vitest";
import { stripMarkdownPreview } from "./markdown-preview";

test("strips Baton mention links and markdown headings/backticks for readable previews", () => {
  expect(
    stripMarkdownPreview("[@Alice](mention://member/eac3f926-af51) 请核对 PR 自动流转！"),
  ).toBe("@Alice 请核对 PR 自动流转！");

  expect(
    stripMarkdownPreview("### 交付摘要\n- 已完成 `daemon/harness.go` 5 阶段验证门禁\n- **单元测试** `go test -race` 全绿"),
  ).toBe("交付摘要 · 已完成 daemon/harness.go 5 阶段验证门禁 · 单元测试 go test -race 全绿");
});

test("shows a mention by the name it has now when the preview knows it", () => {
  const member = "6f1c2b9e-1d2a-4c3b-8e4f-5a6b7c8d9e0f";
  const agent = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d";
  const names = new Map([[`member/${member}`, "Alice Chen"], [`agent/${agent.toUpperCase()}`.toLowerCase(), "Planner"]]);
  expect(stripMarkdownPreview(`[@成员](mention://member/${member}) 看看 [@old](mention://agent/${agent.toUpperCase()})`, names))
    .toBe("@Alice Chen 看看 @Planner");
  expect(stripMarkdownPreview(`[@Gone](mention://member/${agent}) [@所有人](mention://all/all) [doc](mention://doc/${member})`, names))
    .toBe("@Gone @所有人 doc");
});

test("handles URLs with balanced parentheses, fenced code blocks, and nested emphasis without corrupting snake_case", () => {
  expect(
    stripMarkdownPreview("See [API Spec](https://example.test/wiki/Foo_(bar)) and ***`in_progress`*** with **_nested_** text."),
  ).toBe("See API Spec and in_progress with nested text.");

  expect(
    stripMarkdownPreview("```ts\nconst status = \"in_progress\";\n```\nDone."),
  ).toBe("const status = \"in_progress\"; Done.");

  expect(
    stripMarkdownPreview("~~~sh\necho run_command\n~~~"),
  ).toBe("echo run_command");

  // Nested emphasis with internal underscores, double-underscore identifiers, and code expressions stay intact.
  expect(stripMarkdownPreview("**_in_progress_**")).toBe("in_progress");
  expect(stripMarkdownPreview("snake__case__name")).toBe("snake__case__name");
  expect(stripMarkdownPreview("const x=a*b*c;")).toBe("const x=a*b*c;");
  expect(stripMarkdownPreview("`const x=a*b*c;`")).toBe("const x=a*b*c;");
  expect(stripMarkdownPreview("```ts\nconst x=a*b*c;\n```")).toBe("const x=a*b*c;");

  // Pathological inputs (unclosed links, unmatched underscores, long whitespace runs) must scale linearly (<50ms at 32 KiB).
  const pathologicalCases: ReadonlyArray<[string, string]> = [
    ["[a]((".repeat(6500), "[a]((".repeat(6500)],
    ["[a](__x".repeat(4600), "[a](__x".repeat(4600)],
    [" __x".repeat(8000), "__x" + " __x".repeat(7999)],
    [" ".repeat(32768), ""],
  ];
  for (const [input, expected] of pathologicalCases) {
    const started = performance.now();
    expect(stripMarkdownPreview(input)).toBe(expected);
    expect(performance.now() - started).toBeLessThan(50);
  }
});
