import { z } from "zod";
import {
  createDocBody,
  createDocCommentBody,
  createDocFolderBody,
  createPrivateDocBody,
  DeleteDocResultSchema,
  DocCommentListSchema,
  DocDiscussionRunsSchema,
  DocFolderListSchema,
  DocFolderSchema,
  DocListSchema,
  DocRecoveredDraftListSchema,
  DocRevisionListSchema,
  moveDocBody,
  moveDocFolderBody,
  parseDocCommentResponse,
  parseDocDetailResponse,
  rollbackDocBody,
  setDocVisibilityBody,
  updateDocBody,
  updateDocCommentBody,
  updateDocFolderBody,
} from "../../docs/schema";
import type { ApiClient } from "../client-contract";
import { CollabTicketSchema } from "../collab-ticket";
import { type RequestContext, withQuery } from "../request";
import {
  docCommentPath,
  docCommentsPath,
  docFolderMovePath,
  docFolderPath,
  docFoldersPath,
  docMovePath,
  docPath,
  docRevisionsPath,
  docRollbackPath,
  docsPath,
  docsPrivatePath,
  docVisibilityPath,
} from "./paths";

/** Workspace knowledge base documents, revision history, rollback, and inline anchored comments. */
export function docEndpoints({ request, requestText }: RequestContext) {
  return {
    listDocs({ projectId, folderId, includeArchived } = {}, scope = {}) {
      return request(
        () => withQuery(docsPath, { project_id: projectId, folder_id: folderId, include_archived: includeArchived }),
        scope,
        (data) => DocListSchema.parse(data),
      );
    },
    createDoc(input, scope = {}) {
      return request(
        docsPath,
        { ...scope, method: "POST", body: createDocBody(input) },
        (data) => parseDocDetailResponse(data),
      );
    },
    createPrivateDoc(input, scope = {}) {
      return request(
        docsPrivatePath,
        { ...scope, method: "POST", body: createPrivateDocBody(input) },
        (data) => parseDocDetailResponse(data),
      );
    },
    setDocVisibility(id, input, scope = {}) {
      return request(
        () => docVisibilityPath(id),
        { ...scope, method: "POST", body: setDocVisibilityBody(input) },
        (data) => parseDocDetailResponse(data),
      );
    },
    getDocReference(id, scope = {}) {
      return request(() => docPath(id) + "/reference", scope, data => z.object({
        status: z.enum(["visible", "forbidden", "deleted"]).catch("forbidden"), title: z.string().optional(),
      }).parse(data));
    },
    docCollabTicket(id, scope = {}) {
      return request(() => docPath(id) + "/collab-ticket", { ...scope, method: "POST" }, data => CollabTicketSchema.parse(data));
    },
    listDocRecoveredDrafts(id, scope = {}) {
      return request(
        () => docPath(id) + "/recovered-drafts",
        scope,
        (data) => DocRecoveredDraftListSchema.parse(data),
      );
    },
    getDocRecoveredDraft(id, draftId, scope = {}) {
      return requestText(() => docPath(id) + "/recovered-drafts/" + encodeURIComponent(draftId), scope);
    },
    getDoc(id, scope = {}) {
      return request(
        () => docPath(id),
        scope,
        (data) => parseDocDetailResponse(data),
      );
    },
    updateDoc(id, input, scope = {}) {
      return request(
        () => docPath(id),
        { ...scope, method: "PATCH", body: updateDocBody(input) },
        (data) => parseDocDetailResponse(data),
      );
    },
    moveDoc(id, input, scope = {}) {
      return request(
        () => docMovePath(id),
        { ...scope, method: "POST", body: moveDocBody(input) },
        (data) => parseDocDetailResponse(data),
      );
    },
    deleteDoc(id, scope = {}) {
      return request(
        () => docPath(id),
        { ...scope, method: "DELETE" },
        (data) => DeleteDocResultSchema.parse(data),
      );
    },
    listDocRevisions(id, scope = {}) {
      return request(
        () => docRevisionsPath(id),
        scope,
        (data) => DocRevisionListSchema.parse(data),
      );
    },
    rollbackDoc(id, input, scope = {}) {
      return request(
        () => docRollbackPath(id),
        { ...scope, method: "POST", body: rollbackDocBody(input) },
        (data) => parseDocDetailResponse(data),
      );
    },
    listDocComments(id, scope = {}) {
      return request(
        () => docCommentsPath(id),
        scope,
        (data) => DocCommentListSchema.parse(data),
      );
    },
    listDocDiscussionRuns(id, scope = {}) {
      return request(() => docPath(id) + "/discussion-runs", scope, data => DocDiscussionRunsSchema.parse(data));
    },
    createDocComment(id, input, scope = {}) {
      return request(
        () => docCommentsPath(id),
        { ...scope, method: "POST", body: createDocCommentBody(input) },
        (data) => parseDocCommentResponse(data),
      );
    },
    updateDocComment(docId, commentId, input, scope = {}) {
      return request(
        () => docCommentPath(docId, commentId),
        { ...scope, method: "PATCH", body: updateDocCommentBody(input) },
        (data) => parseDocCommentResponse(data),
      );
    },
    deleteDocComment(docId, commentId, scope = {}) {
      return request(
        () => docCommentPath(docId, commentId),
        { ...scope, method: "DELETE" },
        (data) => DeleteDocResultSchema.parse(data),
      );
    },
    listDocFolders(scope = {}) {
      return request(
        docFoldersPath,
        scope,
        (data) => DocFolderListSchema.parse(data),
      );
    },
    createDocFolder(input, scope = {}) {
      return request(
        docFoldersPath,
        { ...scope, method: "POST", body: createDocFolderBody(input) },
        (data) => DocFolderSchema.parse(data),
      );
    },
    updateDocFolder(id, input, scope = {}) {
      return request(
        () => docFolderPath(id),
        { ...scope, method: "PATCH", body: updateDocFolderBody(input) },
        (data) => DocFolderSchema.parse(data),
      );
    },
    moveDocFolder(id, input, scope = {}) {
      return request(
        () => docFolderMovePath(id),
        { ...scope, method: "POST", body: moveDocFolderBody(input) },
        (data) => DocFolderSchema.parse(data),
      );
    },
    deleteDocFolder(id, scope = {}) {
      return request(
        () => docFolderPath(id),
        { ...scope, method: "DELETE" },
        (data) => DeleteDocResultSchema.parse(data),
      );
    },
  } satisfies Partial<ApiClient>;
}
