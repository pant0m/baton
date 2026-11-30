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
