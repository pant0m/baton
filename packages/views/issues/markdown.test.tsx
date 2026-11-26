import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import "../test-support";
import { t } from "../i18n";
import { Markdown } from "./markdown";

const id = "12345678-aaaa-4aaa-aaaa-123456789abc";
const own = "/api/attachments/" + id;
const member = { userId: id, name: "Current name", email: "", role: "member" } as const;

test("drops raw HTML and only links allowed schemes", () => {
  const hostile = ["javascript:alert%281%29", "data:text/html,hi", "vbscript:run", "file:///etc/passwd",
    "custom:target", "//foreign.test/a", "/local", "java&#x73;cript:run"];
  const source = [
    '<script>alert(1)</script>', '<img src=x onerror="alert(1)">', '<iframe src="https://foreign.test"></iframe>',
    '<span style="color:red" onclick="alert(1)">inline</span>',
    ...hostile.map((url, i) => `[hostile-${i}](${url})`),
    "[http](http://safe.test)", "[https](https://safe.test)", "[mail](mailto:a@safe.test)",
  ].join("\n\n");
  const { container } = render(<Markdown source={source} slug="acme" members={[]} />);
  expect(container.querySelector("script,img,iframe,[style],[onclick],[onerror]")).toBeNull();
  expect(screen.getAllByRole("link")).toHaveLength(3);
  for (const anchor of screen.getAllByRole("link")) {
    expect(anchor.getAttribute("target")).toBe("_blank");
    expect(anchor.getAttribute("rel")).toBe("noopener noreferrer");
  }
  hostile.forEach((_, i) => expect(screen.getByText(`hostile-${i}`).closest("a")).toBeNull());
});

test("renders parsed mentions using current names and safe internal issue links", () => {
  render(<Markdown slug="acme" members={[member]} source={[
    `[@Old](mention://member/${id})`,
    "[@Former](mention://member/ffffffff-ffff-4fff-afff-ffffffffffff)",
    `[Related](mention://issue/${id})`, `[@Agent](mention://agent/${id})`, `[@Squad](mention://squad/${id})`,
    `\`[@Literal](mention://member/${id})\``,
  ].join(" ")} />);
  expect(screen.getByText("@Current name").closest("a")).toBeNull();
  expect(screen.getByText("@Former").getAttribute("title")).toBe(t("workflowFormerMember"));
  expect(screen.getByRole("link", { name: "Related" }).getAttribute("href")).toBe(`/acme/issues/${id}`);
  expect(screen.getAllByRole("link")).toHaveLength(1);
  expect(screen.getByText("@Agent")).toBeTruthy();
  expect(screen.getByText("@Squad")).toBeTruthy();
  expect(screen.getByText(/@Literal/).tagName).toBe("CODE");
});

test("only fetches exact attachment images and preserves GFM and code", () => {
  const source = [
    `![own](${own}?download=1)`, "![foreign](https://other.test/a.png)",
    `![absolute](https://api.test${own})`, `![extra](${own}?other=1)`, "![broken](/api/attachments/invalid)",
    "![data](data:image/png;base64,AAAA)", `![encoded](${own}%2f)`, `![fragment](${own}#x)`, `![nested](/x/..${own})`,
    "| header |\n| --- |\n| cell |", "- [x] task", "~~strike~~ and `inline code`", "```ts\nconst a = 1;\n```",
  ].join("\n\n");
  const { container } = render(<Markdown slug="acme" members={[]} source={source} apiBase="https://api.test/" />);
  const image = screen.getByRole("img", { name: "own" });
  expect(image.getAttribute("src")).toBe("https://api.test" + own);
  expect(image.getAttribute("loading")).toBe("lazy");
  expect(screen.getAllByRole("img")).toHaveLength(1);
  expect(screen.getAllByRole("link").map(anchor => anchor.textContent)).toEqual(["foreign", "absolute"]);
  expect(screen.getByRole("table")).toBeTruthy();
  expect((screen.getByRole("checkbox") as HTMLInputElement).checked).toBe(true);
  expect(screen.getByText("strike").tagName).toBe("DEL");
  expect(screen.getByText("inline code").tagName).toBe("CODE");
  expect(container.querySelector("pre code")?.textContent).toBe("const a = 1;\n");
});

test("links only exact attachment paths as downloads", () => {
  const near = [own + "/x", own + "?x=1", "//other.test" + own, "https://other.test" + own, "/api/attachments/../x"];
  render(<Markdown slug="acme" members={[]} apiBase="https://api.test/" source={[
    `[plain](${own})`, `[query](${own}?download=1)`, ...near.map((url, i) => `[near-${i}](${url})`),
  ].join("\n\n")} />);
  expect(screen.getAllByRole("link")).toHaveLength(2);
  for (const name of ["plain", "query"]) {
    const link = screen.getByRole("link", { name });
    expect(link.getAttribute("href")).toBe("https://api.test" + own + "?download=1");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  }
  near.forEach((_, i) => expect(screen.getByText(`near-${i}`).closest("a")).toBeNull());
});
