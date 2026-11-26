import { ApiError } from "../api/errors";
import { AttachmentSchema, type Attachment } from "./schema";

export type UploadProgress = { loaded: number; total: number | null };
export type UploadAttachmentOptions = { onProgress?: (progress: UploadProgress) => void; signal?: AbortSignal };

export interface UploadRequest {
  upload: { onprogress: ((event: ProgressEvent) => void) | null };
  onload: ((event: ProgressEvent) => void) | null;
  onerror: ((event: ProgressEvent) => void) | null;
  onabort: ((event: ProgressEvent) => void) | null;
  status: number;
  responseText: string;
  withCredentials: boolean;
  open(method: string, url: string): void;
  setRequestHeader(name: string, value: string): void;
  getResponseHeader(name: string): string | null;
  send(body: FormData): void;
  abort(): void;
}

export function upload(
  url: string,
  file: File,
  { onProgress, signal }: UploadAttachmentOptions,
  Request: (new () => UploadRequest) | undefined,
  headers: () => Headers,
  responseError: (status: number, body: unknown, retryAfter: string | null) => ApiError,
): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const abortError = () => new ApiError("Attachment upload aborted", {
      status: 0, code: "aborted", cause: signal?.reason,
    });
    if (signal?.aborted) {
      reject(abortError());
      return;
    }
    if (!Request) {
      reject(new ApiError("Attachment uploads require XMLHttpRequest", { status: 0, code: "request_failed" }));
      return;
    }

    let xhr: UploadRequest;
    try {
      xhr = new Request();
    } catch (cause) {
      reject(new ApiError("The API request could not be prepared", { status: 0, code: "request_failed", cause }));
      return;
    }
    const cleanup = () => {
      signal?.removeEventListener("abort", abort);
      xhr.onload = xhr.onerror = xhr.onabort = xhr.upload.onprogress = null;
    };
    const fail = (error: ApiError) => {
      cleanup();
      reject(error);
    };
    const abort = () => {
      fail(abortError());
      xhr.abort();
    };
    xhr.onload = () => {
      let body: unknown;
      try {
        body = JSON.parse(xhr.responseText);
      } catch {
        body = undefined;
      }
      if (xhr.status < 200 || xhr.status >= 300) {
        fail(responseError(xhr.status, body, xhr.getResponseHeader("Retry-After")));
        return;
      }
      const parsed = AttachmentSchema.safeParse(body);
      if (parsed.success) {
        cleanup();
        resolve(parsed.data);
      } else {
        fail(new ApiError("The server returned an invalid success response", {
          status: xhr.status, code: "invalid_response", cause: parsed.error,
        }));
      }
    };
    xhr.onerror = () => fail(new ApiError("The API request could not reach the server", { status: 0, code: "network" }));
    xhr.onabort = () => fail(abortError());
    if (onProgress) {
      xhr.upload.onprogress = event => onProgress({ loaded: event.loaded, total: event.lengthComputable ? event.total : null });
    }
    try {
      xhr.open("POST", url);
      xhr.withCredentials = true;
      headers().forEach((value, name) => xhr.setRequestHeader(name, value));
      const form = new FormData();
      form.append("file", file);
      if (signal?.aborted) {
        abort();
        return;
      }
      signal?.addEventListener("abort", abort, { once: true });
      xhr.send(form);
    } catch (cause) {
      fail(new ApiError("The API request could not be prepared", { status: 0, code: "request_failed", cause }));
    }
  });
}
