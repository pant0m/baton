// @vitest-environment node
import { readFileSync } from "node:fs";
import { describe, expect, test, vi } from "vitest";
import { createApiClient } from "../api/client";
import { ApiError } from "../api/errors";
import { attachmentPreviewKind, textPreviewExtensions } from "./preview";
import { AttachmentPreviewSchema } from "./schema";

const file = {
  id: "file-1", filename: "data.csv", content_type: "text/plain; charset=utf-8", size: 70_000,
  url: "/api/attachments/file-1", created_at: "2026-12-05T08:00:00Z",
};

describe("attachmentPreviewKind", () => {
  test.each([
    ["notes.txt", "text"], ["BUILD.LOG", "text"], ["config.yml", "text"], ["main.go", "text"], ["page.html", "text"],
    ["diagram.svg", "text"], ["Dockerfile", "text"], ["makefile", "text"], [".env.example", "text"], ["env.example", "text"],
    ["data.csv", "csv"], ["Data.TSV", "csv"], [" report.csv ", "csv"],
    ["pixel.png", undefined], ["paper.pdf", undefined], ["archive.tar.gz", undefined], ["README", undefined],
    ["notes.", undefined], [".env", undefined], ["", undefined],
  ] as const)("%s previews as %s", (filename, kind) => {
    expect(attachmentPreviewKind(filename)).toBe(kind);
  });

  test("matches the extensions the server previews", () => {
    const source = readFileSync(new URL("../../../server/internal/service/attachment_preview.go", import.meta.url), "utf8");
    const block = /var previewTextExtensions = map\[string\]bool\{([^}]*)\}/u.exec(source)?.[1] ?? "";
    const server = [...block.matchAll(/"([a-z0-9]+)": true/gu)].map(([, extension]) => extension).sort();
    expect(server.length).toBeGreaterThan(0);
    expect([...textPreviewExtensions].sort()).toEqual(server);
  });
});

describe("AttachmentPreviewSchema", () => {
  test("maps the attachment fields and keeps the content", () => {
    expect(AttachmentPreviewSchema.parse({ ...file, kind: "csv", content: "a,b\n1,2\n", truncated: true })).toEqual({
      id: "file-1", filename: "data.csv", contentType: "text/plain; charset=utf-8", size: 70_000,
      url: "/api/attachments/file-1", createdAt: "2026-12-05T08:00:00Z", kind: "csv", content: "a,b\n1,2\n", truncated: true,
    });
  });

  test("falls back to text for an unknown kind and to complete content without a truncation flag", () => {
    const parsed = AttachmentPreviewSchema.parse({ ...file, kind: "notebook", content: "{}" });
    expect(parsed.kind).toBe("text");
    expect(parsed.truncated).toBe(false);
  });

  test("rejects a preview without string content", () => {
    expect(AttachmentPreviewSchema.safeParse({ ...file, kind: "text", content: null }).success).toBe(false);
  });
});

describe("api.previewAttachment", () => {
  test("requests the preview route of the attachment", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(
      JSON.stringify({ ...file, kind: "text", content: "hello", truncated: false }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    ));
    const api = createApiClient({ baseUrl: "http://baton.test", fetch: fetchMock });
    await expect(api.previewAttachment("file/1", { workspaceId: "ws-1" })).resolves.toMatchObject({ content: "hello", kind: "text" });
    const [url, init] = fetchMock.mock.calls[0]!;
    expect(url).toBe("http://baton.test/api/attachments/file%2F1/preview");
    expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe("ws-1");
  });

  test.each([
    [415, { error: { code: "unsupported_media_type", message: "this file cannot be previewed as text" } }, "unsupported_media_type"],
    [404, { error: { code: "not_found", message: "not found" } }, "not_found"],
    [200, { ...file, kind: "text", content: 42 }, "invalid_response"],
  ])("a %i response fails with %j", async (status, body, code) => {
    const api = createApiClient({
      baseUrl: "http://baton.test",
      fetch: vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify(body), { status })),
    });
    const error = await api.previewAttachment("file-1").catch((reason: unknown) => reason);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).code).toBe(code);
  });
});

describe("api.attachmentText", () => {
  test("reads the whole attachment from its download route as text", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response("line one\nline two\n", { status: 200 }));
    const api = createApiClient({ baseUrl: "http://baton.test", fetch: fetchMock });
    await expect(api.attachmentText("file/1", { workspaceId: "ws-1" })).resolves.toBe("line one\nline two\n");
    const [url, init] = fetchMock.mock.calls[0]!;
    expect(url).toBe("http://baton.test/api/attachments/file%2F1");
    expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe("ws-1");
  });
});
