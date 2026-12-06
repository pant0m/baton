import { ApiError, type ApiClient, type Attachment, type AttachmentPreview } from "@baton/core";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { beforeAll, expect, test, vi } from "vitest";
import { ChatMessageAttachments } from "../chats/chat-attachments";
import { formatByteSize, t } from "../i18n";
import { AttachmentLinks, CommentAttachments, markdownImageAttachmentIds } from "../issues/attachment-list";
import { setup } from "../test-support";
import { Markdown } from "./markdown";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const id = "12345678-aaaa-4aaa-aaaa-123456789abc";
const createdAt = "2026-12-05T08:00:00Z";

function file(filename: string, contentType = "text/plain; charset=utf-8", size = 64): Attachment {
  return { id, filename, contentType, size, url: `/api/attachments/${id}`, createdAt };
}

function preview(fields: Partial<AttachmentPreview> & Pick<AttachmentPreview, "filename" | "content">): AttachmentPreview {
  return { ...file(fields.filename), kind: "text", truncated: false, ...fields };
}

function previewApi(result: AttachmentPreview | Error) {
  const previewAttachment = vi.fn<ApiClient["previewAttachment"]>();
  if (result instanceof Error) previewAttachment.mockRejectedValue(result);
  else previewAttachment.mockResolvedValue(result);
  return { previewAttachment };
}

async function openPreview(name: string) {
  fireEvent.click(screen.getByRole("button", { name: t("attachmentPreviewOpen", { name }) }));
  return within(await screen.findByRole("dialog", { name }));
}

test("a log attachment opens a line-numbered text preview that shows markup as source", async () => {
  const content = "first line\r\n<script>window.hacked = true</script>\nthird line\n";
  const api = previewApi(preview({ filename: "build.log", content, size: 2048 }));
  setup(<AttachmentLinks files={[file("build.log", "text/plain; charset=utf-8", 2048)]} apiBase="https://api.test/" />, { api });
  const dialog = await openPreview("build.log");

  const viewer = await dialog.findByRole("region", { name: "build.log" });
  const [gutter, text] = viewer.querySelectorAll("pre");
  expect(gutter!.getAttribute("aria-hidden")).toBe("true");
  expect(gutter!.textContent).toBe("1\n2\n3");
  expect(text!.textContent).toBe("first line\n<script>window.hacked = true</script>\nthird line");
  expect(document.querySelector("script")).toBeNull();
  expect(dialog.getByText(formatByteSize(2048))).toBeTruthy();
  expect(api.previewAttachment).toHaveBeenCalledWith(id, expect.objectContaining({ workspaceId: "" }));

  const download = dialog.getByRole("link", { name: t("attachmentPreviewDownload") });
  expect(download.getAttribute("href")).toBe(`https://api.test/api/attachments/${id}?download=1`);
  expect(download.getAttribute("rel")).toBe("noopener noreferrer");
  expect(dialog.queryByText(t("attachmentPreviewDownloadFull"))).toBeNull();
});

test("Copy contents copies the previewed text", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  setup(<AttachmentLinks files={[file("notes.md")]} apiBase="" />, { api: previewApi(preview({ filename: "notes.md", content: "# Notes\n" })) });
  const dialog = await openPreview("notes.md");
  const copy = dialog.getByRole("button", { name: t("attachmentPreviewCopy") });
  await waitFor(() => expect((copy as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(copy);
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("# Notes\n"));
});

test("a truncated preview says how much is shown and links the full download", async () => {
  const content = "a".repeat(1024);
  setup(<AttachmentLinks files={[file("big.txt", undefined, 200_000)]} apiBase="" />, {
    api: previewApi(preview({ filename: "big.txt", content, size: 200_000, truncated: true })),
  });
  const dialog = await openPreview("big.txt");
  expect(await dialog.findByText(t("attachmentPreviewTruncated", { shown: formatByteSize(1024), total: formatByteSize(200_000) }))).toBeTruthy();
  expect(dialog.getByRole("link", { name: t("attachmentPreviewDownloadFull") }).getAttribute("href")).toBe(`/api/attachments/${id}?download=1`);
});

test("Copy contents of a truncated preview copies the whole file", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const full = "a".repeat(1024) + "rest of the file\n";
  const attachmentText = vi.fn<ApiClient["attachmentText"]>().mockResolvedValue(full);
  setup(<AttachmentLinks files={[file("big.txt", undefined, 200_000)]} apiBase="" />, {
    api: { ...previewApi(preview({ filename: "big.txt", content: "a".repeat(1024), size: 200_000, truncated: true })), attachmentText },
  });
  const dialog = await openPreview("big.txt");
  const copy = dialog.getByRole("button", { name: t("attachmentPreviewCopy") });
  await waitFor(() => expect((copy as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(copy);
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(full));
  expect(attachmentText).toHaveBeenCalledWith(id, expect.objectContaining({ workspaceId: "" }));
});

test("a truncated preview whose full file cannot be loaded labels the copy as partial", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const shown = "a".repeat(1024);
  const attachmentText = vi.fn<ApiClient["attachmentText"]>().mockRejectedValue(new ApiError("unreachable", { status: 0, code: "network" }));
  setup(<AttachmentLinks files={[file("big.txt", undefined, 200_000)]} apiBase="" />, {
    api: { ...previewApi(preview({ filename: "big.txt", content: shown, size: 200_000, truncated: true })), attachmentText },
  });
  const dialog = await openPreview("big.txt");
  const copy = await dialog.findByRole("button", { name: t("attachmentPreviewCopyPartial", { shown: formatByteSize(1024) }) });
  fireEvent.click(copy);
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(shown));
});

test("a CSV preview shows a sortable, filterable table and the raw text", async () => {
  const content = 'name,count\n"Lee, Ada",10\nGrace,9\n\nLin,100\n';
  setup(<AttachmentLinks files={[file("people.csv")]} apiBase="" />, {
    api: previewApi(preview({ filename: "people.csv", content, kind: "csv" })),
  });
  const dialog = await openPreview("people.csv");
  const table = await dialog.findByRole("table", { name: "people.csv" });
  const names = () => within(table).getAllByRole("row").slice(1).map(row => within(row).getAllByRole("cell")[1]!.textContent);
  expect(names()).toEqual(["Lee, Ada", "Grace", "Lin"]);

  fireEvent.click(within(table).getByRole("button", { name: "count" }));
  expect(names()).toEqual(["Grace", "Lee, Ada", "Lin"]);
  fireEvent.change(dialog.getByRole("searchbox", { name: t("richMediaTableFilter") }), { target: { value: "li" } });
  expect(names()).toEqual(["Lin"]);

  fireEvent.click(dialog.getByRole("button", { name: t("attachmentPreviewRawView") }));
  expect(dialog.queryByRole("table")).toBeNull();
  expect(dialog.getByRole("region", { name: "people.csv" }).querySelectorAll("pre")[1]!.textContent).toBe(content.trimEnd());
});

test("a file the server cannot preview explains why and keeps the download", async () => {
  const unsupported = new ApiError("this file cannot be previewed as text", { status: 415, code: "unsupported_media_type" });
  setup(<AttachmentLinks files={[file("binary.log")]} apiBase="" />, { api: previewApi(unsupported) });
  const dialog = await openPreview("binary.log");
  expect(await dialog.findByText(t("attachmentPreviewUnsupported"))).toBeTruthy();
  expect(dialog.queryByRole("button", { name: t("retry") })).toBeNull();
  expect((dialog.getByRole("button", { name: t("attachmentPreviewCopy") }) as HTMLButtonElement).disabled).toBe(true);
  expect(dialog.getByRole("link", { name: t("attachmentPreviewDownload") })).toBeTruthy();
});

test("only previewable files get a preview button and the file link still downloads", () => {
  setup(<AttachmentLinks apiBase="" files={[
    { ...file("notes.txt"), id: "file-1" },
    { ...file("paper.pdf", "application/pdf"), id: "file-2" },
    { ...file("photo.png", "image/png"), id: "file-3" },
    { ...file("data.tsv"), id: "file-4" },
  ]} />);
  expect(screen.getAllByRole("button", { name: /^预览|^Preview/u }).map(button => button.getAttribute("aria-label"))).toEqual([
    t("attachmentPreviewOpen", { name: "notes.txt" }), t("attachmentPreviewOpen", { name: "data.tsv" }),
  ]);
  expect(screen.getByRole("link", { name: "notes.txt" }).getAttribute("href")).toBe("/api/attachments/file-1?download=1");
});

test("chat attachment chips offer a preview for text files", async () => {
  setup(<ChatMessageAttachments files={[file("trace.json"), { ...file("photo.png", "image/png"), id: "file-2" }]} />, {
    api: previewApi(preview({ filename: "trace.json", content: "{\"ok\":true}" })),
  });
  expect(screen.getAllByRole("button", { name: /^预览|^Preview/u })).toHaveLength(1);
  const dialog = await openPreview("trace.json");
  expect(await dialog.findByText("{\"ok\":true}")).toBeTruthy();
});

test("a Markdown attachment link keeps downloading and adds a preview that survives re-renders", async () => {
  const api = previewApi(preview({ filename: "notes.log", content: "line\n" }));
  function Rerendering() {
    const [renders, setRenders] = useState(0);
    return <>
      <button type="button" onClick={() => setRenders(renders + 1)}>render again {renders}</button>
      <Markdown slug="acme" members={[]} apiBase="https://api.test" source={`See [notes.log](/api/attachments/${id}) and [plain](/api/attachments/${id}).`} />
    </>;
  }
  setup(<Rerendering />, { api });
  expect(screen.getByRole("link", { name: "notes.log" }).getAttribute("href")).toBe(`https://api.test/api/attachments/${id}?download=1`);
  expect(screen.getAllByRole("button", { name: /^预览|^Preview/u })).toHaveLength(1);
  const dialog = await openPreview("notes.log");
  expect(await dialog.findByRole("region", { name: "notes.log" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "render again 0" }));
  expect(screen.getByRole("button", { name: "render again 1" })).toBeTruthy();
  expect(screen.getByRole("dialog", { name: "notes.log" })).toBeTruthy();
  expect(api.previewAttachment).toHaveBeenCalledTimes(1);
});

test("Markdown without an API client renders attachment links without a preview", () => {
  render(<Markdown slug="acme" members={[]} source={`[notes.log](/api/attachments/${id})`} />);
  expect(screen.getByRole("link", { name: "notes.log" })).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
});

test("comment images show as thumbnails that open the full-size image in the preview dialog", async () => {
  const api = previewApi(preview({ filename: "unused", content: "" }));
  setup(<Markdown slug="acme" members={[]} apiBase="https://api.test" imageThumbnails
    source={`Before ![screen.png](/api/attachments/${id}) after`} />, { api });
  const open = screen.getByRole("button", { name: t("markdownImageOpen", { name: "screen.png" }) });
  expect(open.querySelector("img")?.getAttribute("src")).toBe(`https://api.test/api/attachments/${id}`);
  fireEvent.click(open);
  const dialog = within(await screen.findByRole("dialog", { name: "screen.png" }));
  const full = dialog.getByRole("img", { name: "screen.png" });
  expect(full.getAttribute("src")).toBe(`https://api.test/api/attachments/${id}`);
  expect(dialog.getByRole("link", { name: t("attachmentPreviewDownload") }).getAttribute("href")).toBe(`https://api.test/api/attachments/${id}?download=1`);
  expect(dialog.queryByRole("button", { name: t("attachmentPreviewCopy") })).toBeNull();
  expect(api.previewAttachment).not.toHaveBeenCalled();
});

test("closing a comment image preview puts focus back on its thumbnail", async () => {
  // Emulates the browser: a modal dialog's close() returns focus to what was focused when it opened.
  let opener: Element | null = null;
  const { showModal, close } = HTMLDialogElement.prototype;
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { opener = document.activeElement; this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; (opener as HTMLElement | null)?.focus(); } },
  });
  try {
    setup(<Markdown slug="acme" members={[]} apiBase="https://api.test" imageThumbnails
      source={`Before\n![screen.png](/api/attachments/${id})`} />, { api: previewApi(preview({ filename: "unused", content: "" })) });
    const open = screen.getByRole("button", { name: t("markdownImageOpen", { name: "screen.png" }) });
    open.focus();
    fireEvent.click(open);
    const dialog = within(await screen.findByRole("dialog", { name: "screen.png" }));
    fireEvent.click(dialog.getByRole("button", { name: t("close") }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(open.isConnected).toBe(true);
    expect(document.activeElement).toBe(open);
  } finally {
    Object.defineProperties(HTMLDialogElement.prototype, {
      showModal: { configurable: true, value: showModal },
      close: { configurable: true, value: close },
    });
  }
});

test("finds the attachments a comment body shows as images", () => {
  const other = "87654321-bbbb-4bbb-bbbb-cba987654321";
  expect(markdownImageAttachmentIds([
    `Text ![a \\[draft\\].png](/api/attachments/${id.toUpperCase()})`,
    `[notes.log](/api/attachments/${other})`,
    "`![code.png](/api/attachments/" + other + ")`",
  ].join("\n\n"))).toEqual(new Set([id]));
});

test("comment attachments show unembedded images as thumbnails that open the preview and skip images already in the body", async () => {
  const shown = { ...file("shot.png", "image/png"), id: "87654321-bbbb-4bbb-bbbb-cba987654321" };
  const embedded = file("inline.png", "image/png");
  const notes = { ...file("notes.txt"), id: "11111111-cccc-4ccc-cccc-111111111111" };
  setup(<CommentAttachments body={`![inline.png](/api/attachments/${id})`} files={[embedded, shown, notes]} apiBase="https://api.test" />,
    { api: previewApi(preview({ filename: "unused", content: "" })) });
  const thumbnails = screen.getByRole("list", { name: t("commentImageAttachments") });
  expect(within(thumbnails).getAllByRole("button")).toHaveLength(1);
  expect(screen.queryByRole("button", { name: t("markdownImageOpen", { name: "inline.png" }) })).toBeNull();
  expect(screen.queryByRole("link", { name: "inline.png" })).toBeNull();
  expect(screen.queryByRole("link", { name: "shot.png" })).toBeNull();
  expect(screen.getByRole("link", { name: "notes.txt" })).toBeTruthy();

  fireEvent.click(within(thumbnails).getByRole("button", { name: t("markdownImageOpen", { name: "shot.png" }) }));
  const dialog = within(await screen.findByRole("dialog", { name: "shot.png" }));
  expect(dialog.getByRole("img", { name: "shot.png" }).getAttribute("src")).toBe(`https://api.test/api/attachments/${shown.id}`);
});

test("Markdown outside comments keeps images inline without a viewer button", () => {
  render(<Markdown slug="acme" members={[]} source={`![screen.png](/api/attachments/${id})`} />);
  expect(screen.getByRole("img", { name: "screen.png" })).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
});

test("an image inside a link stays a plain image instead of a viewer button", () => {
  render(<Markdown slug="acme" members={[]} imageThumbnails
    source={`[![screen.png](/api/attachments/${id})](https://example.test/page)`} />);
  expect(screen.getByRole("link").querySelector("img")).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
});
