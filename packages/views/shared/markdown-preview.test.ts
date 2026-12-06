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
