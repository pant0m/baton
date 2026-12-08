import { readFileSync } from "node:fs";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";

function issuePath(issue: string) {
  if (!/^[a-zA-Z0-9_-]+$/.test(issue)) throw new Error("Invalid issue identifier");
  return "/api/issues/" + issue;
}

function readRunEnvFile(path: string): Record<string, string> {
  let raw: string;
  try {
    raw = readFileSync(path, "utf8");
  } catch {
    throw new Error("Baton run credentials in BATON_RUN_ENV_FILE are unavailable");
  }
  const vars: Record<string, string> = {};
  for (const line of raw.split("\n")) {
    const trimmed = line.endsWith("\r") ? line.slice(0, -1) : line;
    if (!trimmed) continue;
    const eq = trimmed.indexOf("=");
    if (eq <= 0) {
      throw new Error("Baton run credentials in BATON_RUN_ENV_FILE are malformed");
    }
    vars[trimmed.slice(0, eq)] = trimmed.slice(eq + 1);
  }
  return vars;
}

function resolveRunCredentials(): { apiUrl: string; runToken: string; workspaceId: string } {
  const envFile = process.env.BATON_RUN_ENV_FILE?.trim();
  if (envFile) {
    // Warm-pool runs rotate credentials through BATON_RUN_ENV_FILE and scrub
    // BATON_RUN_TOKEN while parked idle, so always fail closed when it is set.
    const overlay = readRunEnvFile(envFile);
    const apiUrl = overlay.BATON_API_URL || overlay.BATON_SERVER_URL || "";
    const runToken = overlay.BATON_RUN_TOKEN || "";
    const workspaceId = overlay.BATON_WORKSPACE_ID || "";
    if (!apiUrl || !runToken || !workspaceId) {
      throw new Error("Baton run credentials are missing");
    }
    return { apiUrl, runToken, workspaceId };
  }
  const { BATON_API_URL, BATON_RUN_TOKEN, BATON_WORKSPACE_ID } = process.env;
  if (!BATON_API_URL || !BATON_RUN_TOKEN || !BATON_WORKSPACE_ID) {
    throw new Error("Baton run credentials are missing");
  }
  return { apiUrl: BATON_API_URL, runToken: BATON_RUN_TOKEN, workspaceId: BATON_WORKSPACE_ID };
}

async function request(path: string, signal?: AbortSignal, body?: object) {
  const { apiUrl, runToken, workspaceId } = resolveRunCredentials();

  let response: Response;
  try {
    response = await fetch(apiUrl.replace(/\/+$/, "") + path, {
      method: body === undefined ? "GET" : "POST",
      headers: {
        Authorization: "Bearer " + runToken,
        "X-Workspace-ID": workspaceId,
        "Content-Type": "application/json",
      },
      body: body === undefined ? undefined : JSON.stringify(body),
      redirect: "error",
      signal,
    });
  } catch {
    throw new Error(signal?.aborted ? "Baton API request cancelled" : "Baton API request failed");
  }
  if (!response.ok) {
    await response.body?.cancel();
    throw new Error("Baton API returned HTTP " + response.status);
  }
  const details: unknown = response.status === 204 ? null : await response.json();
  return {
    content: [{ type: "text" as const, text: JSON.stringify(details) }],
    details,
  };
}

export default function (pi: ExtensionAPI) {
  const issue = Type.String({ description: "Issue ID or issue identifier" });
  pi.registerTool({
    name: "baton_issue_get",
    label: "Get Baton issue",
    description: "Read a Baton issue by ID or identifier.",
    parameters: Type.Object({ issue }),
    execute: (_id, params, signal) => request(issuePath(params.issue), signal),
  });

  pi.registerTool({
    name: "baton_issue_list",
    label: "List Baton issues",
    description: "List workspace issues with optional filters.",
    parameters: Type.Object({
      status_key: Type.Optional(Type.String()),
      project_id: Type.Optional(Type.String()),
      parent_id: Type.Optional(Type.String()),
      q: Type.Optional(Type.String()),
      limit: Type.Optional(Type.Integer({ minimum: 1, maximum: 200 })),
    }),
    execute: (_id, params, signal) => {
      const query = new URLSearchParams();
      for (const key of ["status_key", "project_id", "parent_id", "q", "limit"] as const) {
        const value = params[key];
        if (value !== undefined) query.set(key, String(value));
      }
      return request("/api/issues" + (query.size ? "?" + query.toString() : ""), signal);
    },
  });

  if (process.env.BATON_RUN_SCOPE === "chat") {
    return;
  }

  pi.registerTool({
    name: "baton_issue_create",
    label: "Create Baton issue",
    description: "Create a Baton issue, optionally as a child of the current issue (squad leaders may assign child issues to workspace agents/members).",
    parameters: Type.Object({
      title: Type.String(),
      description: Type.Optional(Type.String()),
      priority: Type.Optional(Type.String()),
      status_key: Type.Optional(Type.String()),
      parent_id: Type.Optional(Type.String()),
      assignee: Type.Optional(Type.Object({
        type: Type.String(),
        id: Type.String(),
      })),
    }),
    execute: (_id, { title, description, priority, status_key, parent_id, assignee }, signal) =>
      request("/api/issues", signal, { title, description, priority, status_key, parent_id, assignee }),
  });

  pi.registerTool({
    name: "baton_issue_status",
    label: "Move Baton issue",
    description: "Move the current Baton issue to the given status.",
    parameters: Type.Object({ issue, status_key: Type.String() }),
    execute: (_id, params, signal) =>
      request(issuePath(params.issue) + "/move", signal, { status_key: params.status_key }),
  });

  pi.registerTool({
    name: "baton_issue_comment",
    label: "Comment on Baton issue",
    description: "Add a comment or reply to the current Baton issue.",
    parameters: Type.Object({
      issue,
      body: Type.String(),
      reply_to_id: Type.Optional(Type.String()),
    }),
    execute: (_id, params, signal) =>
      request(issuePath(params.issue) + "/comments", signal, {
        body: params.body,
        reply_to_id: params.reply_to_id,
      }),
  });
}
