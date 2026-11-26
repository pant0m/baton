// @vitest-environment node
import { expect, test, vi } from "vitest";
import { createApiClient } from "../index";

test("aborting after upload completion does not abort the request or call progress", async () => {
  class FakeUpload {
    static latest: FakeUpload;
    upload: { onprogress: ((event: Pick<ProgressEvent, "lengthComputable" | "loaded" | "total">) => void) | null } = { onprogress: null };
    onload: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onabort: (() => void) | null = null;
    status = 201;
    responseText = JSON.stringify({
      id: "file", filename: "notes.txt", content_type: "text/plain", size: 5,
      url: "/file", created_at: "2026-11-27T01:00:00Z",
    });
    withCredentials = false;
    abort = vi.fn();
    open() {}
    send() {}
    setRequestHeader() {}
    getResponseHeader() { return null; }
    constructor() { FakeUpload.latest = this; }
  }

  const controller = new AbortController();
  const onProgress = vi.fn();
  const api = createApiClient({ baseUrl: "", XMLHttpRequestImpl: FakeUpload });
  const completed = api.uploadAttachment(new File(["notes"], "notes.txt"), { signal: controller.signal, onProgress });
  const request = FakeUpload.latest;
  request.onload?.();
  await expect(completed).resolves.toMatchObject({ id: "file" });
  controller.abort();
  request.upload.onprogress?.({ lengthComputable: true, loaded: 5, total: 5 });
  expect(request.abort).not.toHaveBeenCalled();
  expect(onProgress).not.toHaveBeenCalled();
  await expect(completed).resolves.toMatchObject({ id: "file" });
});
