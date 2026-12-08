import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { setup } from "../test-support";
import { t } from "../i18n";
import { Markdown } from "./markdown";

const id = "12345678-aaaa-4aaa-aaaa-123456789abc";
const own = "/api/attachments/" + id;
const member = { userId: id, name: "Current name", email: "", avatar: "", role: "member" } as const;

test("drops raw HTML and only links allowed schemes", () => {
  const hostile = ["javascript:alert%281%29", "data:text/html,hi", "vbscript:run", "file:///etc/passwd",
    "custom:target", "//foreign.test/a", "/local", "java&#x73;cript:run",
    "JaVaScRiPt:run", " javascript:run", "mention://member/invalid", `mention://unknown/${id}`];
  const source = [
    '<!-- hidden comment -->', '<svg onload="alert(1)"></svg>',
    "[reference]\n\n[reference]: JaVaScRiPt:run", "<JaVaScRiPt:run>",
    '<script>alert(1)</script>', '<img src=x onerror="alert(1)">', '<iframe src="https://foreign.test"></iframe>',
    '<span style="color:red" onclick="alert(1)">inline</span>',
    ...hostile.map((url, i) => `[hostile-${i}](${url})`),
    "[http](http://safe.test)", "[https](https://safe.test)", "[mail](mailto:a@safe.test)",
  ].join("\n\n");
  const { container } = render(<Markdown source={source} slug="acme" members={[]} />);
  expect(container.querySelector("script,img,iframe,svg,[style],[onclick],[onerror],[onload]")).toBeNull();
  expect(container.innerHTML).not.toContain("hidden comment");
  expect(screen.getByText("reference").closest("a")).toBeNull();
  expect(screen.getByText("JaVaScRiPt:run").closest("a")).toBeNull();
  expect(screen.getAllByRole("link").map(link => link.textContent)).toEqual(["http", "https", "mail"]);
  for (const anchor of screen.getAllByRole("link")) {
    expect(anchor.getAttribute("target")).toBe("_blank");
    expect(anchor.getAttribute("rel")).toBe("noopener noreferrer");
  }
  hostile.forEach((_, i) => expect(screen.getByText(`hostile-${i}`).closest("a")).toBeNull());
});

test("renders parsed mentions using current names, clickable entity pills, and workflow badges", async () => {
  const { navigation } = setup(<Markdown
    slug="acme"
    members={[member]}
    projects={[{ id, name: "Core API" } as never]}
    workflows={[{ id, name: "Release Flow" } as never]}
    source={[
      `[@Old](mention://member/${id})`,
      "[@Former](mention://member/ffffffff-ffff-4fff-afff-ffffffffffff)",
      `[Related](mention://issue/${id})`,
      `[@Coder](mention://agent/${id})`,
      `[@Squad](mention://squad/${id})`,
      `[@Proj](mention://project/${id})`,
      `[@Flow](mention://workflow/${id})`,
      `[![Agent](https://other.test/a.png)](mention://agent/${id})`,
      `[![Former image](https://other.test/a.png)](mention://member/ffffffff-ffff-4fff-afff-ffffffffffff)`,
      `\`[@Literal](mention://member/${id})\``,
    ].join(" ")}
  />, {api: { getWorkspaceId: () => "ws", getIssue: async () => ({ id } as never) } });
  expect(screen.getByText("@Current name").closest("a")).toBeNull();
  expect(screen.getByText("@Former").getAttribute("title")).toBe(t("workflowFormerMember"));
  const related = await screen.findByRole("link", { name: "Related" });
  expect(related.getAttribute("href")).toBe(`/acme/issues/${id}`);
  fireEvent.click(related);
  expect(navigation.push).toHaveBeenCalledWith(`/acme/issues/${id}`);

  const agentLink = screen.getByRole("link", { name: "@Coder" });
  expect(agentLink.getAttribute("href")).toBe(`/acme/agents/${id}`);
  expect(agentLink.getAttribute("data-mention-kind")).toBe("agent");
  expect(agentLink.getAttribute("title")).toBe(t("mentionAgent"));
  expect(agentLink.classList.contains("bg-info-surface")).toBe(true);

  const squadLink = screen.getByRole("link", { name: "@Squad" });
  expect(squadLink.getAttribute("href")).toBe(`/acme/squads/${id}`);
  expect(squadLink.getAttribute("data-mention-kind")).toBe("squad");
  expect(squadLink.getAttribute("title")).toBe(t("mentionSquad"));
  expect(squadLink.classList.contains("bg-info-surface")).toBe(true);

  const projectLink = screen.getByRole("link", { name: "@Core API" });
  expect(projectLink.getAttribute("href")).toBe(`/acme/projects/${id}`);
  expect(projectLink.getAttribute("data-mention-kind")).toBe("project");
  expect(projectLink.getAttribute("title")).toBe(t("mentionProject"));
  expect(projectLink.classList.contains("bg-info-surface")).toBe(true);

  expect(screen.getAllByRole("link")).toHaveLength(4);

  const workflowBadge = screen.getByText("@Release Flow");
  expect(workflowBadge.getAttribute("data-mention-kind")).toBe("workflow");
  expect(workflowBadge.getAttribute("title")).toBe(t("mentionWorkflow"));
  expect(workflowBadge.classList.contains("bg-info-surface")).toBe(true);
  expect(workflowBadge.closest("a")).toBeNull();

  expect(screen.getByText("Agent").classList.contains("bg-info-surface")).toBe(false);
  expect(screen.getByText("Agent").closest("a")).toBeNull();
  expect(screen.getByText("Former image").closest("a")).toBeNull();
  expect(screen.getByText(/@Literal/).tagName).toBe("CODE");
});

test("mention labels with nested images or unescaped delimiters render as plain text", () => {
  const { container } = setup(<Markdown slug="acme" members={[member]} source={[
    `[![Avatar](https://example.com/a.png)](mention://member/${id})`,
    `[**![Icon](https://example.com/a.png)**](mention://issue/${id})`,
    "[`Closing ] bracket`](mention://issue/" + id + ")",
    "[`Image ![ opener`](mention://member/" + id + ")",
  ].join("\n\n")} />);
  for (const label of ["Avatar", "Icon", "Closing ] bracket", "Image ![ opener"]) {
    expect(screen.getByText(label).tagName).toBe("SPAN");
  }
  expect(container.querySelectorAll("a, img, .bg-info-surface, .bg-canvas, .border-divider")).toHaveLength(0);
});

test.each(["issue", "member", "agent", "squad", "project", "workflow"] as const)("a leading BOM preserves a valid %s mention", async kind => {
  setup(<Markdown slug="acme" members={[member]} source={`\uFEFF[@Label](mention://${kind}/${id})`} />, {api: { getWorkspaceId: () => "ws", getIssue: async () => ({ id } as never), getProject: async () => ({ id } as never), getWorkflow: async () => ({ id } as never) } });
  if (kind === "issue") {
    expect((await screen.findByRole("link", { name: "@Label" })).getAttribute("href")).toBe(`/acme/issues/${id}`);
  } else if (kind === "project") {
    expect((await screen.findByRole("link", { name: "@Label" })).getAttribute("href")).toBe(`/acme/projects/${id}`);
  } else if (kind === "agent") {
    expect((await screen.findByRole("link", { name: "@Label" })).getAttribute("href")).toBe(`/acme/agents/${id}`);
  } else if (kind === "squad") {
    expect((await screen.findByRole("link", { name: "@Label" })).getAttribute("href")).toBe(`/acme/squads/${id}`);
  } else if (kind === "member") {
    expect(screen.getByText("@Current name").classList.contains("bg-info-surface")).toBe(true);
  } else {
    const badge = await screen.findByText("@Label");
    expect(badge.classList.contains("bg-info-surface")).toBe(true);
    expect(badge.getAttribute("data-mention-kind")).toBe(kind);
  }
});

test("a leading BOM preserves literal footnote references and definitions", () => {
  render(<Markdown slug="acme" members={[]} source={"\uFEFFA note[^1]\n\n[^1]: Detail"} />);
  expect(screen.getByText("A note[^1]")).toBeTruthy();
  expect(screen.getByText("[^1]: Detail")).toBeTruthy();
});

test("escaped delimiters are allowed inside mention labels", async () => {
  setup(<Markdown slug="acme" members={[]} source={`[Closing \\] bracket and \\!\\[image](mention://issue/${id})`} />, {api: { getWorkspaceId: () => "ws", getIssue: async () => ({ id } as never) } });
  expect(await screen.findByRole("link", { name: "Closing ] bracket and ![image" })).toBeTruthy();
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
  const near = [own + "/x", own + "?x=1", "//other.test" + own, "/api/attachments/../x"];
  render(<Markdown slug="acme" members={[]} apiBase="https://api.test/" source={[
    `[plain](${own})`, `[query](${own}?download=1)`, `[external](https://other.test${own})`, ...near.map((url, i) => `[near-${i}](${url})`),
  ].join("\n\n")} />);
  expect(screen.getAllByRole("link")).toHaveLength(3);
  const external = screen.getByRole("link", { name: "external" });
  expect(external.getAttribute("href")).toBe("https://other.test" + own);
  expect(external.getAttribute("target")).toBe("_blank");
  expect(external.getAttribute("rel")).toBe("noopener noreferrer");
  for (const name of ["plain", "query"]) {
    const link = screen.getByRole("link", { name });
    expect(link.getAttribute("href")).toBe("https://api.test" + own + "?download=1");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  }
  near.forEach((_, i) => expect(screen.getByText(`near-${i}`).closest("a")).toBeNull());
});

test("uses the address for a foreign image with no alt text", () => {
  const url = "https://other.test/a.png";
  render(<Markdown slug="acme" members={[]} source={`![](${url})`} />);
  expect(screen.getByRole("link", { name: url }).getAttribute("href")).toBe(url);
  expect(screen.queryByRole("img")).toBeNull();
});

test("member mention fallback stays neutral while members load", () => {
  const { rerender } = render(<Markdown slug="acme" membersReady={false} members={[]} source={`[@Pending](mention://member/${id})`} />);
  expect(screen.getByText("@Pending").getAttribute("title")).toBeNull();
  rerender(<Markdown slug="acme" members={[]} source={`[@Pending](mention://member/${id})`} />);
  expect(screen.getByText("@Pending").getAttribute("title")).toBe(t("workflowFormerMember"));
});

test("only canonical inline Markdown links render as mentions", () => {
  const zero = "00000000-0000-0000-0000-000000000000";
  const invalid = [
    `[@CEO](MENTION://member/${zero})`,
    `[@Bot](mention://agent/${zero} "t")`,
    "[@Team][team]",
    `[Titled](mention://member/${id} "title")`,
    `[Angled](<mention://issue/${id}>)`,
    `[Spaced]( mention://issue/${id})`,
    `[Issue ref][issue]`,
    "[Malformed](mention://member/invalid)",
    `[Unknown](mention://unknown/${id})`,
    `[Case](mention://Member/${id})`,
    `[Encoded](mention&#58;//issue/${id})`,
    `[Multiple
lines](mention://issue/${id})`,
    `[![Nested](https://other.test/image.png)](MENTION://member/${id})`,
    `[![Nested agent](https://other.test/image.png)](mention://agent/${id})`,
    `[Titled squad](mention://squad/${id} "title")`,
    `[team]: mention://squad/${zero}`,
    `[issue]: mention://issue/${id}`,
  ];
  render(<Markdown slug="acme" members={[member]} source={invalid.join("\n\n")} />);
  expect(screen.queryByRole("link")).toBeNull();
  for (const label of ["@CEO", "@Bot", "@Team", "Titled", "Angled", "Spaced", "Issue ref", "Malformed", "Unknown",
    "Case", "Encoded", "Multiple lines", "Nested", "Nested agent", "Titled squad"]) {
    const text = screen.getByText(label);
    expect(text.closest("a, .rounded-control")).toBeNull();
  }
});

test("renders fenced mermaid and html blocks via rich-media renderers while keeping other code blocks plain", async () => {
  const source = [
    "```mermaid",
    "flowchart TD",
    "  Planner[Planner Agent] --> Reviewer{Pass Gate?}",
    "```",
    "",
    "```html",
    '<base href="https://evil.test/"><div class="demo">Interactive Card</div>',
    "```",
    "",
    "```ts",
    "export const version = 3;",
    "```",
  ].join("\n");

  const { container } = render(<Markdown slug="acme" members={[]} source={source} />);

  expect(await screen.findByText("Planner Agent")).toBeTruthy();
  expect(container.querySelector("[data-rich-media='mermaid'] svg[role='img']")).not.toBeNull();

  const iframe = screen.getByTitle(t("richMediaSandboxTitle"));
  expect(iframe.getAttribute("sandbox")).toBe("allow-scripts");
  expect(iframe.getAttribute("referrerpolicy")).toBe("no-referrer");
  expect(iframe.getAttribute("srcdoc")).not.toContain("evil.test");

  expect(container.querySelector("pre code")?.textContent).toBe("export const version = 3;\n");
});

test.each(["issue", "project", "workflow"])("an unavailable %s reference hides the stored label",async kind => {
  setup(<Markdown slug="acme" members={[]} source={"[Private title](mention://" + kind + "/" + id+")"}/>,{api: { getWorkspaceId: () => "ws"}});
  expect(await screen.findByText(t("docRefHidden"))).toBeTruthy();
  expect(screen.queryByText("Private title")).toBeNull();
});
