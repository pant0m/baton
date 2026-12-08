import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { controlStack } from "./support/control";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

test.beforeAll(() => controlStack("enable-live"));
test.afterAll(() => controlStack("disable-live"));

const body = (page: Page) =>
  page.getByRole("textbox", { name: t("docContentLabel") });
// ProseMirror reads a second mouse press on the same spot within 500 ms as a
// double click and selects the paragraph's last word, and End does not move
// the caret on macOS. Place the caret through the editor so that typing
// appends to the paragraph instead of replacing that word.
async function append(page: Page, paragraph: number, text: string) {
  const target = body(page).locator(":scope > p").nth(paragraph);
  await target.click();
  await target.evaluate((p) => {
    type Bound = {
      view: { posAtDOM(node: Node, offset: number): number; focus(): void };
      commands: { setTextSelection(position: number): boolean };
    };
    const { editor } = p.parentElement as HTMLElement & { editor: Bound };
    editor.commands.setTextSelection(
      editor.view.posAtDOM(p, p.childNodes.length),
    );
    // A first click leaves the browser's caret at the start of the document
    // until the editor's focus timer runs. Write the selection out now.
    editor.view.focus();
  });
  await page.keyboard.insertText(text);
}

test("live paragraphs, named cursors, attribution, local undo and titles converge", async ({
  page,
  browser,
  baseURL,
}) => {
  const ws = await workspace(page);
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    const member = await joinAsMember(peer, ws);
    const response = await write(page, "POST", "/api/docs", ws.id, {
      title: "Shared",
      content: "First\n\nSecond",
    });
    const { id } = await response.json();
    const route = "/" + ws.slug + "/docs/" + id;
    await Promise.all([page.goto(route), peer.goto(route)]);
    for (const p of [page, peer])
      await expect(p.getByText(t("docLive"), { exact: true })).toBeVisible();
    const read = async () =>
      (
        await page.request.get("/api/docs/" + id, {
          headers: { "X-Workspace-ID": ws.id },
        })
      ).json();
    const paragraphs = (p: Page) =>
      body(p)
        .locator(":scope > p")
        .evaluateAll((nodes) =>
          nodes
            .map((node) => {
              const copy = node.cloneNode(true) as HTMLElement;
              copy
                .querySelectorAll(
                  ".ProseMirror-yjs-cursor,[data-author-avatar]",
                )
                .forEach((decoration) => decoration.remove());
              return copy.textContent;
            })
            .join("\n\n"),
        );
    const me = (await (await page.request.get("/api/me")).json()).user;
    await expect(
      page.locator('[data-visitor="' + me.id + '"]'),
    ).toHaveAttribute("title", me.name);
    await expect(
      peer.locator('[data-visitor="' + me.id + '"]'),
    ).toHaveAttribute("title", me.name);
    expect((await read()).revision).toBe(1);
    await Promise.all([append(page, 0, " alpha"), append(peer, 1, " beta")]);
    for (const p of [page, peer]) {
      await expect(body(p)).toContainText("First alpha");
      await expect(body(p)).toContainText("Second beta");
    }
    await expect(body(page).locator(".ProseMirror-yjs-cursor")).toContainText(
      member.name,
    );
    expect((await read()).content).toBe("First alpha\n\nSecond beta");
    await expect(
      page.locator('[data-author-avatar="' + member.id + '"]'),
    ).toBeVisible();
    for (const p of [page, peer]) {
      await expect(body(p).locator(":scope > p").nth(0)).toHaveAttribute(
        "data-author-id",
        me.id,
      );
      await expect(body(p).locator(":scope > p").nth(1)).toHaveAttribute(
        "data-author-id",
        member.id,
      );
      await expect(
        p.locator('[data-author-avatar="' + me.id + '"]'),
      ).toBeVisible();
      await expect(
        p.locator('[data-author-avatar="' + member.id + '"]'),
      ).toBeVisible();
    }
    // Yjs merges local edits made within 500 ms into one undo step, so on a fast run
    // " alpha" and "-local" could be undone together. A fresh view starts an empty history.
    await page.reload();
    await expect(page.getByText(t("docLive"), { exact: true })).toBeVisible();
    await body(page).locator(":scope > p").first().click();
    await expect(body(peer).locator(".ProseMirror-yjs-cursor")).toContainText(
      me.name,
    );
    await append(page, 1, "-local");
    await expect.poll(() => paragraphs(peer)).toBe("First alpha\n\nSecond beta-local");
    await append(peer, 1, "-peer");
    await expect.poll(() => paragraphs(page)).toBe("First alpha\n\nSecond beta-local-peer");
    await page.keyboard.press("ControlOrMeta+z");
    await expect
      .poll(async () => (await read()).content)
      .toBe("First alpha\n\nSecond beta-peer");
    await expect(body(peer)).not.toContainText("-local");
    await page.getByLabel(t("docTitleLabel"), { exact: true }).fill("Renamed");
    await expect(
      peer.getByLabel(t("docTitleLabel"), { exact: true }),
    ).toHaveValue("Renamed");
    expect((await read()).content).toBe("First alpha\n\nSecond beta-peer");
    await Promise.all([append(page, 0, "-A"), append(peer, 0, "-B")]);
    await expect
      .poll(async () => {
        const saved: string = (await read()).content;
        return (
          saved.includes("-A") &&
          saved.includes("-B") &&
          (await paragraphs(page)) === saved &&
          (await paragraphs(peer)) === saved
        );
      })
      .toBe(true);
  } finally {
    await context.close();
  }
});

async function documentFixture(page: Page, content = "First\n\nSecond") {
  const ws = await workspace(page);
  const result = await write(page, "POST", "/api/docs", ws.id, {
    title: "Notes",
    content,
  });
  expect(result.ok()).toBe(true);
  const { id } = await result.json();
  const path = "/api/docs/" + id;
  return {
    ws,
    id,
    path,
    route: "/" + ws.slug + "/docs/" + id,
    read: async () =>
      (
        await page.request.get(path, { headers: { "X-Workspace-ID": ws.id } })
      ).json(),
  };
}
const live = (page: Page) => page.getByText(t("docLive"), { exact: true });
const reconnecting = (page: Page) =>
  page.getByText(t("docReconnecting"), { exact: true });

test("a retained solo draft can be restored and undone in a live document", async ({ page, context, browser, baseURL }) => {
  const d = await documentFixture(page, "Published paragraph");
  await page.route("**/collab-ticket", route => route.fulfill({ json: { enabled: false } }));
  await page.route("**" + d.path, route => route.request().method() === "PATCH" ? route.abort() : route.continue());
  await page.goto(d.route);
  // Closing the tab while the route handler is still pending lets the PATCH reach the server,
  // so the draft must be seen to fail before the tab goes away.
  const failed = page.waitForEvent("requestfailed", r => r.method() === "PATCH" && r.url().endsWith(d.path));
  await body(page).fill("Recovered paragraph");
  await failed;
  await page.close();

  const peerContext = await browser.newContext({ baseURL });
  try {
    const editor = await context.newPage();
    const peer = await peerContext.newPage();
    await joinAsMember(peer, d.ws);
    const savedContent = async () =>
      (await (await peer.request.get(d.path, { headers: { "X-Workspace-ID": d.ws.id } })).json()).content;
    await Promise.all([editor.goto(d.route), peer.goto(d.route)]);
    for (const tab of [editor, peer]) await expect(live(tab)).toBeVisible();
    await editor.getByRole("button", { name: t("restoreLocalDraft") }).click();
    await expect(body(peer)).toContainText("Recovered paragraph");
    await expect.poll(savedContent).toBe("Recovered paragraph");
    await body(editor).focus();
    await editor.keyboard.press("ControlOrMeta+z");
    await expect(body(peer)).toContainText("Published paragraph");
    await expect.poll(savedContent).toBe("Published paragraph");
  } finally {
    await peerContext.close();
  }
});

test("a member who returns to a document left moments ago is shown to others again", async ({
  page,
  browser,
  baseURL,
}) => {
  const d = await documentFixture(page);
  const elsewhere = await write(page, "POST", "/api/docs", d.ws.id, {
    title: "Elsewhere",
    content: "First",
  });
  expect(elsewhere.ok()).toBe(true);
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    await joinAsMember(peer, d.ws);
    await Promise.all([page.goto(d.route), peer.goto(d.route)]);
    for (const p of [page, peer]) await expect(live(p)).toBeVisible();
    const me = (await (await page.request.get("/api/me")).json()).user;
    const seen = peer.locator('[data-visitor="' + me.id + '"]');
    await expect(seen).toBeVisible();
    await page.getByRole("link", { name: "Elsewhere", exact: true }).first().click();
    await expect(page).toHaveURL(new RegExp((await elsewhere.json()).id + "$"));
    await expect(seen).toBeHidden();
    await page.goBack();
    await expect(page).toHaveURL(new RegExp(d.id + "$"));
    await expect(live(page)).toBeVisible();
    await expect(seen).toBeVisible();
  } finally {
    await context.close();
  }
});

test("service death, solo saves and a concurrent direct write recover exactly once", async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(60000);
  const d = await documentFixture(page, "First\n\nAnchor\n\nSecond");
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    await joinAsMember(peer, d.ws);
    await Promise.all([page.goto(d.route), peer.goto(d.route)]);
    await expect(live(peer)).toBeVisible();
    await expect(live(page)).toBeVisible();
    await append(page, 0, " before");
    await expect(body(peer)).toContainText("First before");
    const passiveWrites: string[] = [];
    peer.on("request", (r) => {
      if (r.method() === "PATCH" && r.url().endsWith(d.path))
        passiveWrites.push(r.url());
    });
    await controlStack("kill-live");
    try {
      await expect(reconnecting(page)).toBeVisible();
      // The preceding click may still be in the OS double-click interval.
      // Place the insertion point explicitly so typing cannot replace "before".
      await body(page).focus();
      await body(page).locator(":scope > p").first().evaluate(paragraph => {
        window.getSelection()!.collapse(paragraph, paragraph.childNodes.length);
      });
      await page.keyboard.insertText(" gap");
      const current = await d.read();
      expect(
        (
          await write(peer, "PATCH", d.path, d.ws.id, {
            expected_revision: current.revision,
            content: current.content.replace("Second", "Direct"),
          })
        ).ok(),
      ).toBe(true);
      await expect(reconnecting(page)).toBeHidden({ timeout: 12000 });
      await append(page, 0, " solo");
      await expect
        .poll(async () => (await d.read()).content)
        .toBe("First before gap solo\n\nAnchor\n\nDirect");
    } finally {
      await controlStack("start-live");
    }
    await expect(live(page)).toBeVisible({ timeout: 20000 });
    expect((await d.read()).content).toBe("First before gap solo\n\nAnchor\n\nDirect");
    await expect(body(peer)).toContainText("First before gap solo");
    expect(passiveWrites).toHaveLength(0);
  } finally {
    await context.close();
  }
});

test("a transport interruption synchronizes offline typing once", async ({
  page,
  browser,
  baseURL,
}) => {
  const d = await documentFixture(page);
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    await joinAsMember(peer, d.ws);
    await peer.goto(d.route);
    await expect(live(peer)).toBeVisible();
    let disconnect: () => void = () => {};
    await page.routeWebSocket("**/api/collab", (client) => {
      const upstream = client.connectToServer();
      disconnect = () => {
        upstream.close();
        client.close({ code: 1001 });
      };
    });
    await page.goto(d.route);
    await expect(live(page)).toBeVisible();
    disconnect();
    await expect(reconnecting(page)).toBeVisible();
    await append(page, 0, " offline");
    await expect(live(page)).toBeVisible();
    await expect
      .poll(async () => (await d.read()).content)
      .toBe("First offline\n\nSecond");
    await expect(body(peer)).toContainText("First offline");
  } finally {
    await context.close();
  }
});

test("stalled first sync saves what was typed through the solo editor", async ({
  page,
}) => {
  const d = await documentFixture(page);
  let attempted = false;
  await page.routeWebSocket("**/api/collab", () => {
    attempted = true;
  });
  await page.goto(d.route);
  await expect.poll(() => attempted).toBe(true);
  await append(page, 0, " waiting");
  await page.waitForTimeout(8100);
  await expect(live(page)).toBeHidden();
  expect((await d.read()).content).toBe("First waiting\n\nSecond");
});

test("a legacy oversized document uses only the solo editor", async ({
  page,
}) => {
  const d = await documentFixture(page);
  await controlStack(`oversize ${d.ws.id} ${d.id}`);
  let sockets = 0;
  page.on("websocket", (socket) => {
    if (socket.url().endsWith("/api/collab")) sockets++;
  });
  const grant = page.waitForResponse((r) => r.url().endsWith("collab-ticket"));
  await page.goto(d.route);
  expect(await (await grant).json()).toEqual({ enabled: false });
  await expect(body(page)).toBeVisible();
  expect(sockets).toBe(0);
});

test("a renewed epoch retains a disconnected draft", async ({
  page,
  browser,
  baseURL,
}) => {
  let holdEdits = false;
  let connections = 0;
  // Open docs share one socket, so the renewed epoch joins as a second room
  // on it rather than on a new connection.
  const rooms = new Set<string>();
  await page.routeWebSocket("**/api/collab", (client) => {
    const upstream = client.connectToServer();
    const original = ++connections === 1;
    client.onMessage((data) => {
      // Room names here are shorter than 128 bytes: a one-byte length prefix.
      if (typeof data !== "string") rooms.add(data.subarray(1, 1 + data[0]!).toString());
      if (!original || !holdEdits) upstream.send(data);
    });
  });
  const d = await documentFixture(page);
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    await joinAsMember(peer, d.ws);
    await page.goto(d.route);
    await expect(live(page)).toBeVisible();
    await append(page, 0, " initial");
    await d.read();
    holdEdits = true;
    await append(page, 0, "-unacknowledged");
    expect((await d.read()).content).toBe("First initial\n\nSecond");
    await controlStack(`reset-epoch ${d.ws.id} ${d.id}`);
    await peer.goto(d.route);
    await expect(live(peer)).toBeVisible();
    holdEdits = false;
    await append(page, 0, " after");
    await expect
      .poll(async () => (await d.read()).content, { timeout: 15000 })
      .toBe("First initial-unacknowledged after\n\nSecond");
    await expect(live(page)).toBeVisible({ timeout: 15000 });
    expect(rooms.size).toBeGreaterThan(1);
    await expect(body(peer)).toContainText(" after");
  } finally {
    await context.close();
  }
});

test("remote edits during IME composition preserve both paragraphs and access revocation closes the editor", async ({
  page,
  browser,
  baseURL,
}) => {
  const d = await documentFixture(page);
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    const member = await joinAsMember(peer, d.ws);
    const socketReady = page.waitForEvent("websocket", (socket) =>
      socket.url().endsWith("/api/collab"),
    );
    await Promise.all([page.goto(d.route), peer.goto(d.route)]);
    const socket = await socketReady;
    for (const p of [page, peer]) await expect(live(p)).toBeVisible();
    const ime = await page.context().newCDPSession(page);
    for (const [i, word] of ["输入", "中文"].entries()) {
      await body(page).locator("p").first().click();
      await page.keyboard.press("End");
      await ime.send("Input.imeSetComposition", {
        text: word,
        selectionStart: 2,
        selectionEnd: 2,
      });
      const arrived = socket.waitForEvent("framereceived", (frame) =>
        frame.payload.includes("-peer" + i),
      );
      await append(peer, 1 - i, "-peer" + i);
      await arrived;
      await expect(body(page)).not.toContainText("-peer" + i);
      await ime.send("Input.insertText", { text: word });
      await expect
        .poll(async () => {
          const content: string = (await d.read()).content;
          return (
            content.includes("-peer" + i) && content.split(word).length === 2
          );
        })
        .toBe(true);
    }
    expect(
      (await write(page, "DELETE", "/api/members/" + member.id, d.ws.id)).ok(),
    ).toBe(true);
    await expect(body(peer)).toBeHidden({ timeout: 15000 });
    expect(
      (
        await peer.request.get(d.path, {
          headers: { "X-Workspace-ID": d.ws.id },
        })
      ).ok(),
    ).toBe(false);
  } finally {
    await context.close();
  }
});

for (const reason of ["visitor_limit", "workspace_limit", "document_limit"]) {
  test(
    reason + " preserves a draft typed during admission",
    async ({ page, browser, baseURL }) => {
      const d = await documentFixture(page);
      const context = await browser.newContext({
        baseURL,
        ...(reason === "visitor_limit"
          ? { storageState: await page.context().storageState() }
          : {}),
      });
      try {
        const peer = await context.newPage();
        if (reason !== "visitor_limit") await joinAsMember(peer, d.ws);
        let target = d.id;
        if (reason !== "document_limit") {
          await page.goto(d.route);
          await expect(live(page)).toBeVisible();
        }
        if (reason === "workspace_limit") {
          const second = await write(page, "POST", "/api/docs", d.ws.id, {
            title: "Another",
            content: "First",
          });
          target = (await second.json()).id;
        }
        let release!: () => void;
        const hold = new Promise<void>((resolve) => {
          release = resolve;
        });
        await peer.route(
          "**/collab-ticket",
          async (r) => {
            const response = await r.fetch();
            if (reason === "document_limit")
              await controlStack(`oversize ${d.ws.id} ${target}`);
            await hold;
            await r.fulfill({ response });
          },
          { times: 1 },
        );
        const messages: string[] = [];
        peer.on("websocket", (ws) =>
          ws.on("framereceived", (f) => messages.push(f.payload.toString())),
        );
        await peer.goto("/" + d.ws.slug + "/docs/" + target);
        await append(peer, 0, " draft");
        release();
        await expect
          .poll(() => messages.some((frame) => frame.includes(reason)))
          .toBe(true);
        await expect(live(peer)).toBeHidden();
        await expect(body(peer)).toContainText("First draft");
      } finally {
        await context.close();
      }
    },
  );
}

test("an agent patch preserves the cursor and pending typing and records its own revision", async ({
  page,
}) => {
  const d = await documentFixture(page);
  const token = (
    await (
      await write(page, "POST", "/api/tokens", d.ws.id, {
        name: "document-run",
      })
    ).json()
  ).token;
  const headers = {
    Authorization: "Bearer " + token,
    "X-Workspace-ID": d.ws.id,
  };
  const registered = await page.request.post("/api/daemon/register", {
    headers,
    data: {
      machine_id: "document-test",
      machine_name: "Test",
      boot_id: crypto.randomUUID(),
      daemon_secret: crypto.randomUUID(),
      runtimes: [{ cli_kind: "codex", cli_version: "1", max_concurrency: 1 }],
    },
  });
  expect(registered.ok()).toBe(true);
  const runtime = (await registered.json()).runtimes[0];
  const agent = await write(page, "POST", "/api/agents", d.ws.id, {
    name: "DocReviewer",
    runtime_id: runtime.id,
  });
  expect(agent.ok()).toBe(true);
  const actor = await agent.json();
  expect(
    (
      await write(page, "POST", d.path + "/comments", d.ws.id, {
        body: "@DocReviewer review",
        mention_agent_id: actor.id,
      })
    ).ok(),
  ).toBe(true);
  const claim = await page.request.post("/api/daemon/runs/claim", {
    headers,
    data: { runtime_id: runtime.id, generation: runtime.generation },
  });
  expect(claim.status()).toBe(200);
  const { run_token } = await claim.json();
  await page.goto(d.route);
  await expect(live(page)).toBeVisible();
  await append(page, 0, " typing");
  await body(page).evaluate(el => {
    const observer = new MutationObserver(() => {
      if (el.textContent?.includes("Agent patch\\n")) el.setAttribute("data-escaped-line-break-seen", "true");
    });
    observer.observe(el, { childList: true, characterData: true, subtree: true });
  });
  const replacement = "Agent patch\n\n1. Prepare\n2. Open\n3. Review\n\nExample: `\\n`";
  const edit = await page.request.post(d.path + "/edit", {
    headers: { ...headers, Authorization: "Bearer " + run_token },
    data: { old: "Second", new: replacement },
  });
  expect(edit.ok()).toBe(true);
  await expect(
    page.locator('[data-visitor="' + actor.id + '"]'),
  ).toHaveAttribute("title", "DocReviewer");
  await expect(body(page)).toContainText("Agent patch");
  await expect(body(page).locator("ol > li")).toHaveText(["Prepare", "Open", "Review"]);
  await expect(body(page).locator("code")).toHaveText("\\n");
  await expect(body(page)).not.toHaveAttribute("data-escaped-line-break-seen");
  await page.keyboard.insertText(" here");
  await expect
    .poll(async () => (await d.read()).content)
    .toBe("First typing here\n\n" + replacement);
  const history = await page.request.get(d.path + "/revisions/3", {
    headers: { "X-Workspace-ID": d.ws.id },
  });
  expect(await history.json()).toMatchObject({
    content: "First typing\n\n" + replacement,
  });
  await expect(page.locator('[data-visitor="' + actor.id + '"]')).toBeHidden();
});

test("discussion anchors, block and mention menus and image paste reach a second editor", async ({
  page,
  browser,
  baseURL,
}) => {
  const d = await documentFixture(
    page,
    [
      "# One",
      "# Two",
      "# Three",
      "```mermaid\ngraph TD\nA-->B\n```",
      "```html\n<html><body><p>Preview</p></body></html>\n```",
      "First **bold** text",
      "Last",
    ].join("\n\n"),
  );
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    await joinAsMember(peer, d.ws);
    await Promise.all([page.goto(d.route), peer.goto(d.route)]);
    for (const p of [page, peer]) await expect(live(p)).toBeVisible();
    await peer.setViewportSize({ width: 1440, height: 950 });
    await expect(
      body(peer).locator('[data-rich-media="mermaid"] svg[role="img"]'),
    ).toBeVisible();
    await expect(
      body(peer).locator('iframe[sandbox="allow-scripts"]'),
    ).toBeVisible();
    await peer
      .getByRole("complementary", { name: t("docInspectorLabel") })
      .getByRole("button", { name: /Three/u })
      .click();
    await peer.getByRole("button", { name: t("moreActions") }).click();
    await expect(
      peer.getByRole("button", { name: t("docTabHistory") }),
    ).toBeVisible();
    await peer.getByRole("button", { name: t("moreActions") }).click();
    await body(page).getByText("bold", { exact: true }).dblclick();
    await page.getByRole("button", { name: t("docSelectionComment") }).click();
    const inspector = page.getByRole("complementary", { name: t("docInspectorLabel") });
    const draft = inspector.getByRole("group", { name: t("docCommentPopoverTitle") });
    await expect(draft.locator("blockquote")).toHaveText("bold");
    await draft.getByPlaceholder(t("docCommentBodyLabel")).fill("Discuss");
    await draft.getByRole("button", { name: t("docCommentSubmit") }).click();
    await expect(body(peer).locator("[data-thread]")).toHaveText("bold");
    await page.getByRole("button", { name: t("close"), exact: true }).click();
    await body(page).getByText("Last", { exact: true }).click();
    await page.keyboard.press("End");
    await page.keyboard.press("Enter");
    await page.keyboard.insertText("/");
    await page
      .getByRole("option", { name: t("docBlockHeading"), exact: true })
      .click();
    await page.keyboard.insertText("Heading");
    await expect(body(peer).locator("h2")).toContainText("Heading");
    await page.keyboard.press("Enter");
    await page.keyboard.insertText("@Notes");
    await page.getByRole("option").filter({ hasText: "Notes" }).first().click();
    await expect(body(peer).locator('[data-mention-kind="doc"]')).toBeVisible();
    for (const [index, action] of ["paste", "drop"].entries()) {
      await body(page).evaluate((el, action) => {
        const bytes = Uint8Array.from(
          atob(
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+nmX8AAAAASUVORK5CYII=",
          ),
          (c) => c.charCodeAt(0),
        );
        const data = new DataTransfer();
        data.items.add(new File([bytes], "pixel.png", { type: "image/png" }));
        const bounds = el.getBoundingClientRect();
        el.dispatchEvent(
          action === "drop"
            ? new DragEvent("drop", {
                bubbles: true,
                cancelable: true,
                dataTransfer: data,
                clientX: bounds.left + 16,
                clientY: bounds.top + 8,
              })
            : new ClipboardEvent("paste", {
                bubbles: true,
                cancelable: true,
                clipboardData: data,
              }),
        );
      }, action);
      await expect(
        body(peer).locator('img[src*="/api/attachments/"]'),
      ).toHaveCount(index + 1);
    }
  } finally {
    await context.close();
  }
});

test("the production desktop renderer converges through its loopback bridge", async ({
  page,
  browser,
}) => {
  const { BridgeServer } = await import(
    "../apps/desktop/electron/bridge-server"
  );
  const { serverUrl } = await import("./support/ports");
  const d = await documentFixture(page);
  const bridge = new BridgeServer({
    targetServerUrl: serverUrl,
    staticDir: "apps/desktop/dist",
  });
  const origin = await bridge.start();
  const context = await browser.newContext({ baseURL: origin });
  try {
    const desktop = await context.newPage();
    await joinAsMember(desktop, d.ws);
    const opened = desktop.waitForEvent(
      "websocket",
      (s) => s.url() === origin.replace(/^http/, "ws") + "/api/collab",
    );
    await Promise.all([desktop.goto(d.route), page.goto(d.route), opened]);
    for (const p of [desktop, page]) await expect(live(p)).toBeVisible();
    await append(desktop, 0, " desktop");
    await expect(body(page)).toContainText("First desktop");
    await append(page, 1, " web");
    await expect(body(desktop)).toContainText("Second web");
    expect((await d.read()).content).toBe("First desktop\n\nSecond web");
  } finally {
    await context.close();
    await bridge.stop();
  }
});

test("removal from a private project disconnects its editor", async ({
  page,
  browser,
  baseURL,
}) => {
  const ws = await workspace(page);
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    const member = await joinAsMember(peer, ws);
    const project = await write(page, "POST", "/api/projects", ws.id, {
      name: "Private",
      visibility: "private",
    });
    expect(project.ok()).toBe(true);
    const projectId = (await project.json()).id;
    const members = "/api/projects/" + projectId + "/members";
    expect(
      (await write(page, "POST", members, ws.id, { user_id: member.id })).ok(),
    ).toBe(true);
    const doc = await write(page, "POST", "/api/docs", ws.id, {
      title: "Private draft",
      content: "Private",
      project_id: projectId,
    });
    const { id } = await doc.json();
    await peer.goto("/" + ws.slug + "/docs/" + id);
    await expect(live(peer)).toBeVisible();
    expect(
      (await write(page, "DELETE", members + "/" + member.id, ws.id)).ok(),
    ).toBe(true);
    await expect(
      peer.getByRole("heading", { name: t("docsNotFound") }),
    ).toBeVisible();
    await expect(body(peer)).toBeHidden();
  } finally {
    await context.close();
  }
});

test("private document references keep titles out of updates and reconnect snapshots", async ({ page, browser, baseURL }) => {
  const d = await documentFixture(page);
  const title = "FixtureReferenceSentinel";
  const project = await write(page, "POST", "/api/projects", d.ws.id, { name: "Private", visibility: "private" });
  const target = await write(page, "POST", "/api/docs", d.ws.id, { title, project_id: (await project.json()).id });
  const id = (await target.json()).id;
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    await joinAsMember(peer, d.ws);
    const frames: Buffer[] = [];
    for (const p of [page, peer]) p.on("websocket", socket => {
      if (!socket.url().endsWith("/api/collab")) return;
      socket.on("framesent", f => frames.push(Buffer.from(f.payload)));
      socket.on("framereceived", f => frames.push(Buffer.from(f.payload)));
    });
    await Promise.all([page.goto(d.route), peer.goto(d.route)]);
    for (const p of [page, peer]) await expect(live(p)).toBeVisible();
    await append(page, 1, " @");
    await page.keyboard.insertText(title);
    await page.getByRole("option").filter({ hasText: title }).click();
    await expect(body(peer).getByText(t("docRefHidden"))).toHaveCount(1);
    await body(page).evaluate((el, path) => {
      const data = new DataTransfer();
      data.setData("text/plain", new URL(path, location.origin).href);
      el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
    }, "/" + d.ws.slug + "/docs/" + id);
    await expect(body(page).getByText(title, { exact: true })).toHaveCount(2);
    await expect(body(peer).getByText(t("docRefHidden"))).toHaveCount(2);
    const { readdirSync, readFileSync } = await import("node:fs");
    const { dirname, join } = await import("node:path");
    const dir = join(dirname(process.env.BATON_E2E_CONTROL!), "collab");
    const filename = readdirSync(dir).find(f => f.startsWith(d.ws.id + "_" + d.id + "_"))!;
    const journal = readFileSync(join(dir, filename), "utf8")
      .trim()
      .split("\n")
      .map(line => JSON.parse(line) as { state?: string; update?: string });
    const persisted = journal.map(entry => Buffer.from((entry.state ?? entry.update)!, "base64"));
    expect(persisted.some(buf => buf.includes(id))).toBe(true);
    expect.soft(persisted.some(buf => buf.includes(title)), "checkpoint").toBe(false);
    expect.soft(frames.some(f => f.includes(title)), "shared frames").toBe(false);
    frames.length = 0;
    await peer.reload();
    await expect(live(peer)).toBeVisible();
    await expect(body(peer).getByText(t("docRefHidden"))).toHaveCount(2);
    const shared = await body(peer).evaluate(el => {
      type SyncState = { doc?: { getXmlFragment(name: string): {toString(): string} } };
      type State = { plugins: {getState(state: State): SyncState | undefined}[] };
      const { state } = (el as HTMLElement & { editor: { state: State } }).editor;
      return state.plugins.map(plugin => plugin.getState(state)?.doc?.getXmlFragment?.("body").toString()).find(Boolean);
    });
    expect(shared).toContain("mention://doc/" + id);
    expect(shared).not.toContain(title);
    expect(frames.some(f => f.includes(id))).toBe(true);
    expect(frames.some(f => f.includes(title)), "reconnect state").toBe(false);
  } finally {
    await context.close();
  }
});

test("established document limit retains text until shortening and rejoining", async ({page}) => {
  const d = await documentFixture(page, "First");
  await page.goto(d.route);
  await expect(live(page)).toBeVisible();
  let grants = 0;
  page.on("request", r => { if (r.url().endsWith("/collab-ticket")) grants++; });
  const draft = "retain ".repeat(300000);
  await body(page).fill(draft);
  await expect(page.getByText(/文档过大|Document too large/u)).toBeVisible();
  expect((await body(page).textContent())?.trimEnd()).toBe(draft.trimEnd());
  await page.waitForTimeout(5200);
  expect(grants).toBe(0);
  await body(page).fill("shorter recovered body");
  await expect(live(page)).toBeVisible({timeout: 15000});
  expect((await d.read()).content).toBe("shorter recovered body");
});

test("oversized unbroken legacy text remains editable without slow wrapping", async ({page}) => {
  const d = await documentFixture(page);
  await controlStack(`oversize-word ${d.ws.id} ${d.id}`);
  const start = performance.now();
  await page.goto(d.route);
  await expect(body(page)).toBeVisible();
  const opened = performance.now() - start;
  expect(await body(page).evaluate(el => el.textContent?.length)).toBe(2097153);
  console.log("legacy single-word open (ms)", Math.round(opened));
  expect(opened).toBeLessThan(5000);
});
