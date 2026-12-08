import { readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { z } from "zod";
import { AgentSchema, AgentWorkloadSchema } from "../agents/schema";
import { AttachmentSchema } from "../attachments/schema";
import { AutopilotRunSchema, AutopilotSchema } from "../autopilots/schema";
import { ChatMessageSchema, ChatSchema } from "../chats/schema";
import { CommentSchema } from "../comments/schema";
import { DocCommentSchema, DocDetailSchema, DocRevisionSchema, DocSummarySchema } from "../docs/schema";
import { InboxItemSchema } from "../inbox/schema";
import { IssuePropertySchema } from "../issue-properties/schema";
import { SavedIssueViewSchema } from "../issue-views/schema";
import { IssueDetailSchema, IssueSchema } from "../issues/schema";
import { LabelSchema, LabelSummarySchema } from "../labels/schema";
import { AgentMCPBindingSchema, AgentPrivateMCPServerSchema, MCPServerSchema } from "../mcp/schema";
import { MemberSchema } from "../members/schema";
import { MessagingChannelSchema } from "../messaging-channels/schema";
import { PinSchema } from "../pins/schema";
import { AgentPluginSchema, PluginFileSchema, PluginSchema } from "../plugins/schema";
import { ProjectListItemSchema, ProjectMemberSchema, ProjectSchema } from "../projects/schema";
import { IssuePullRequestSchema } from "../pull-requests/schema";
import { QuickActionSchema } from "../quick-actions/schema";
import { RunInputSchema, RunSchema, RunSummarySchema } from "../runs/schema";
import { RuntimeSchema } from "../runtimes/schema";
import { SearchResultItemSchema } from "../search/schema";
import { SkillDetailSchema, SkillSummarySchema } from "../skills/schema";
import { SquadMemberSchema, SquadSchema } from "../squads/schema";
import { StatusSchema } from "../statuses/schema";
import { WebhookSchema } from "../webhooks/schema";
import { WorkflowSchema, WorkflowStepSchema } from "../workflows/schema";
import { AccessTokenSchema, AuthSessionSchema, UserSchema, WorkspaceSchema } from "./schema";

const serverRoot = resolve(import.meta.dirname, "../../../server");

interface GoJsonField {
  name: string;
  omitempty: boolean;
}

interface ParsedStructField {
  kind: "field" | "embedded";
  goName?: string;
  embedType?: string;
  jsonName?: string;
  /** True when a `struct{}` field with `omitzero` intentionally hides a promoted embedded field. */
  suppressed?: boolean;
  omitempty: boolean;
}

/** Strips Go line/block comments while preserving interpreted and raw string literals. */
function stripGoComments(source: string): string {
  let out = "";
  let i = 0;
  while (i < source.length) {
    const ch = source[i]!;
    const next = source[i + 1];
    if (ch === "`") {
      const end = source.indexOf("`", i + 1);
      if (end < 0) {
        out += source.slice(i);
        break;
      }
      out += source.slice(i, end + 1);
      i = end + 1;
    } else if (ch === "\"") {
      let j = i + 1;
      while (j < source.length) {
        if (source[j] === "\\") {
          j += 2;
        } else if (source[j] === "\"") {
          j += 1;
          break;
        } else {
          j += 1;
        }
      }
      out += source.slice(i, j);
      i = j;
    } else if (ch === "/" && next === "/") {
      const nl = source.indexOf("\n", i + 2);
      if (nl < 0) break;
      out += "\n";
      i = nl + 1;
    } else if (ch === "/" && next === "*") {
      const close = source.indexOf("*/", i + 2);
      if (close < 0) break;
      // Preserve newlines so line-oriented struct field parsing stays intact.
      out += source.slice(i, close + 2).replace(/[^\n]/gu, " ");
      i = close + 2;
    } else {
      out += ch;
      i += 1;
    }
  }
  return out;
}

function splitTopLevelStructEntries(body: string): string[] {
  const entries: string[] = [];
  let current = "";
  let braceDepth = 0;
  let inBacktick = false;
  let inQuote = false;

  for (let i = 0; i < body.length; i++) {
    const ch = body[i]!;
    if (inBacktick) {
      current += ch;
      if (ch === "`") inBacktick = false;
      continue;
    }
    if (inQuote) {
      current += ch;
      if (ch === "\\") {
        if (i + 1 < body.length) current += body[++i]!;
      } else if (ch === "\"") {
        inQuote = false;
      }
      continue;
    }
    if (ch === "`") {
      inBacktick = true;
      current += ch;
    } else if (ch === "\"") {
      inQuote = true;
      current += ch;
    } else if (ch === "{") {
      braceDepth += 1;
      current += ch;
    } else if (ch === "}") {
      braceDepth -= 1;
      current += ch;
    } else if ((ch === "\n" || ch === ";") && braceDepth === 0) {
      const trimmed = current.trim();
      if (trimmed) entries.push(trimmed);
      current = "";
    } else {
      current += ch;
    }
  }
  const tail = current.trim();
  if (tail) entries.push(tail);
  return entries;
}

function parseJsonTag(tagContent: string): { jsonName?: string; ignored: boolean; omitempty: boolean; omitzero: boolean } {
  const match = /\bjson:"([^"]*)"/u.exec(tagContent);
  if (!match) return { ignored: false, omitempty: false, omitzero: false };
  const raw = match[1]!;
  if (raw === "-") return { ignored: true, omitempty: false, omitzero: false };
  const parts = raw.split(",");
  const jsonName = parts[0] || undefined;
  const options = parts.slice(1);
  const omitzero = options.includes("omitzero");
  const omitempty = options.includes("omitempty") || omitzero;
  return { jsonName, ignored: false, omitempty, omitzero };
}

function parseStructFields(body: string): ParsedStructField[] {
  const fields: ParsedStructField[] = [];
  for (const entry of splitTopLevelStructEntries(body)) {
    let head = entry;
    let tagContent = "";
    const tagMatch = /`([^`]*)`\s*$/u.exec(entry);
    if (tagMatch) {
      tagContent = tagMatch[1]!;
      head = entry.slice(0, tagMatch.index).trim();
    }
    if (!head) continue;

    const tag = parseJsonTag(tagContent);
    if (tag.ignored) continue;

    // Embedded field: single type token such as `issueResponse`, `*projectListItem`, or `service.PluginSummary`.
    const embeddedMatch = /^\*?([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)?)$/u.exec(head);
    if (embeddedMatch) {
      if (tag.jsonName) {
        fields.push({
          kind: "field",
          goName: embeddedMatch[1],
          jsonName: tag.jsonName,
          omitempty: tag.omitempty,
        });
      } else {
        fields.push({
          kind: "embedded",
          embedType: embeddedMatch[1],
          omitempty: tag.omitempty,
        });
      }
      continue;
    }

    // Standard field declaration: `Name Type` or `A, B Type`.
    const namePartMatch = /^([A-Za-z_][A-Za-z0-9_]*(?:\s*,\s*[A-Za-z_][A-Za-z0-9_]*)*)\s+([\s\S]+)$/u.exec(head);
    if (!namePartMatch) continue;
    const names = namePartMatch[1]!.split(",").map(s => s.trim());
    const goType = namePartMatch[2]!.trim();
    const isSuppressedEmptyStruct = tag.omitzero && /^struct\s*\{\s*\}$/u.test(goType);

    for (const goName of names) {
      // Unexported fields are skipped by encoding/json.
      if (!/^[A-Z]/u.test(goName)) continue;
      fields.push({
        kind: "field",
        goName,
        jsonName: tag.jsonName ?? goName,
        suppressed: isSuppressedEmptyStruct,
        omitempty: tag.omitempty,
      });
    }
  }
  return fields;
}

function parseStructsFromGoSource(pkg: string, source: string, out: Map<string, ParsedStructField[]>) {
  const clean = stripGoComments(source);
  const declRe = /\btype\s+([A-Za-z_][A-Za-z0-9_]*)\s+struct\s*\{/gu;
  for (let match = declRe.exec(clean); match !== null; match = declRe.exec(clean)) {
    const structName = match[1]!;
    const openBrace = match.index + match[0].length - 1;
    let depth = 0;
    let inBacktick = false;
    let inQuote = false;
    let closeBrace = -1;
    for (let i = openBrace; i < clean.length; i++) {
      const ch = clean[i]!;
      if (inBacktick) {
        if (ch === "`") inBacktick = false;
        continue;
      }
      if (inQuote) {
        if (ch === "\\") i += 1;
        else if (ch === "\"") inQuote = false;
        continue;
      }
      if (ch === "`") inBacktick = true;
      else if (ch === "\"") inQuote = true;
      else if (ch === "{") depth += 1;
      else if (ch === "}") {
        depth -= 1;
        if (depth === 0) {
          closeBrace = i;
          break;
        }
      }
    }
    if (closeBrace < 0) continue;
    const body = clean.slice(openBrace + 1, closeBrace);
    out.set(`${pkg}.${structName}`, parseStructFields(body));
    declRe.lastIndex = closeBrace + 1;
  }
}

function loadGoStructIndex(): Map<string, ParsedStructField[]> {
  const index = new Map<string, ParsedStructField[]>();
  const dirs: Array<{ pkg: string; dir: string }> = [
    { pkg: "handler", dir: resolve(serverRoot, "internal/handler") },
    { pkg: "service", dir: resolve(serverRoot, "internal/service") },
    { pkg: "db", dir: resolve(serverRoot, "pkg/db/generated") },
  ];
  for (const { pkg, dir } of dirs) {
    for (const file of readdirSync(dir)) {
      if (!file.endsWith(".go") || file.endsWith("_test.go")) continue;
      parseStructsFromGoSource(pkg, readFileSync(resolve(dir, file), "utf8"), index);
    }
  }
  return index;
}

function resolveGoJsonFields(
  index: ReadonlyMap<string, ParsedStructField[]>,
  qualifiedName: string,
  seen = new Set<string>(),
): Map<string, GoJsonField> {
  if (seen.has(qualifiedName)) return new Map();
  seen.add(qualifiedName);

  const fields = index.get(qualifiedName);
  if (!fields) {
    throw new Error(`Go struct ${qualifiedName} was not found in server sources`);
  }
  const pkg = qualifiedName.split(".")[0]!;
  const resolved = new Map<string, GoJsonField>();

  // Expand embedded structs first so direct fields shadow promoted fields (matching encoding/json).
  for (const entry of fields) {
    if (entry.kind !== "embedded" || !entry.embedType) continue;
    const target = entry.embedType.includes(".") ? entry.embedType : `${pkg}.${entry.embedType}`;
    for (const [wireName, field] of resolveGoJsonFields(index, target, new Set(seen))) {
      if (!resolved.has(wireName)) {
        resolved.set(wireName, field);
      }
    }
  }
  for (const entry of fields) {
    if (entry.kind !== "field" || !entry.jsonName) continue;
    if (entry.suppressed) {
      resolved.delete(entry.jsonName);
      continue;
    }
    resolved.set(entry.jsonName, { name: entry.jsonName, omitempty: entry.omitempty });
  }
  return resolved;
}

type ZodLikeSchema = {
  def?: {
    type?: string;
    in?: ZodLikeSchema;
    innerType?: ZodLikeSchema;
  };
  shape?: Record<string, z.ZodType>;
};

function unwrapObjectShape(schema: z.ZodType): Record<string, z.ZodType> {
  let cursor: ZodLikeSchema | undefined = schema as unknown as ZodLikeSchema;
  for (let depth = 0; depth < 16 && cursor; depth++) {
    if (cursor.def?.type === "object" && cursor.shape) {
      return cursor.shape;
    }
    if (cursor.def?.type === "pipe" && cursor.def.in) {
      cursor = cursor.def.in;
      continue;
    }
    if (cursor.def?.innerType) {
      cursor = cursor.def.innerType;
      continue;
    }
    break;
  }
  throw new Error(`Could not unwrap Zod object shape from schema (def.type=${String(cursor?.def?.type)})`);
}

interface ContractPair {
  name: string;
  goStruct: string;
  schema: z.ZodType;
  /** Fields emitted by Go that the web Zod schema intentionally ignores (e.g. CLI/backend-only). */
  goOnlyFields?: readonly string[];
  /** Fields accepted by the web Zod schema for backward compatibility with older/newer servers. */
  tsOnlyFields?: readonly string[];
  /** Fields marked `omitempty` in Go that are guaranteed populated on this endpoint. */
  omitemptyPopulated?: readonly string[];
}

const CONTRACT_PAIRS: readonly ContractPair[] = [
  { name: "User", goStruct: "handler.userResponse", schema: UserSchema },
  { name: "Workspace", goStruct: "handler.workspaceResponse", schema: WorkspaceSchema },
  { name: "AccessToken", goStruct: "handler.listTokenResponse", schema: AccessTokenSchema },
  { name: "AuthSession", goStruct: "handler.sessionResponse", schema: AuthSessionSchema },
  { name: "Member", goStruct: "handler.memberResponse", schema: MemberSchema },
  { name: "Status", goStruct: "handler.statusResponse", schema: StatusSchema },
  { name: "LabelSummary", goStruct: "handler.labelSummaryResponse", schema: LabelSummarySchema },
  { name: "Label", goStruct: "handler.labelResponse", schema: LabelSchema },
  { name: "WorkflowStep", goStruct: "handler.workflowStepResponse", schema: WorkflowStepSchema },
  { name: "Workflow", goStruct: "handler.workflowResponse", schema: WorkflowSchema },
  { name: "ProjectListItem", goStruct: "handler.projectListItem", schema: ProjectListItemSchema },
  { name: "Project", goStruct: "handler.projectResponse", schema: ProjectSchema },
  { name: "ProjectMember", goStruct: "service.ProjectMemberView", schema: ProjectMemberSchema },
  { name: "Issue", goStruct: "handler.issueResponse", schema: IssueSchema },
  {
    name: "IssueDetail",
    goStruct: "handler.issueDetailResponse",
    schema: IssueDetailSchema,
    // Returned to CLI/automation callers on issue completion; not displayed by web views.
    goOnlyFields: ["completion_review"],
  },
  {
    name: "IssueProperty",
    goStruct: "handler.issuePropertyResponse",
    schema: IssuePropertySchema,
    // Audit metadata emitted by Go; not needed by the web client.
    goOnlyFields: ["created_by"],
  },
  { name: "SavedIssueView", goStruct: "handler.issueViewResponse", schema: SavedIssueViewSchema },
  { name: "Comment", goStruct: "handler.commentResponse", schema: CommentSchema },
  { name: "Attachment", goStruct: "handler.attachmentResponse", schema: AttachmentSchema },
  { name: "RunSummary", goStruct: "handler.runSummaryResponse", schema: RunSummarySchema },
  {
    name: "Run",
    goStruct: "handler.runDetailResponse",
    schema: RunSchema,
    // Internal silent check-in telemetry emitted for CLI/daemon diagnostics.
    goOnlyFields: ["silent_checkin_at", "silent_checkin_note"],
    // Backward-compatibility aliases accepted from older servers.
    tsOnlyFields: ["session_id", "verification"],
  },
  { name: "RunInput", goStruct: "handler.runInputResponse", schema: RunInputSchema },
  { name: "Agent", goStruct: "service.AgentResponse", schema: AgentSchema },
  { name: "AgentWorkload", goStruct: "handler.agentWorkloadResponse", schema: AgentWorkloadSchema },
  { name: "Runtime", goStruct: "service.Runtime", schema: RuntimeSchema },
  { name: "Squad", goStruct: "service.SquadResponse", schema: SquadSchema },
  { name: "SquadMember", goStruct: "service.SquadMemberResponse", schema: SquadMemberSchema },
  {
    name: "Chat",
    goStruct: "handler.chatWithPendingWakeups",
    schema: ChatSchema,
    // Promoted from embedded db.Chat; only used by backend doc-discussion and issue-creation helpers.
    goOnlyFields: ["doc_id", "issue_creation", "issue_creation_project_id"],
  },
  {
    name: "ChatMessage",
    goStruct: "handler.chatMessageResponse",
    schema: ChatMessageSchema,
    // Promoted from embedded db.ChatMessage; internal steering state unused by web UI.
    goOnlyFields: ["withdrawn_at"],
  },
  { name: "DocSummary", goStruct: "service.DocSummary", schema: DocSummarySchema },
  { name: "DocDetail", goStruct: "service.DocDetail", schema: DocDetailSchema },
  { name: "DocRevision", goStruct: "service.DocRevision", schema: DocRevisionSchema },
  { name: "DocComment", goStruct: "service.DocComment", schema: DocCommentSchema },
  {
    name: "Autopilot",
    goStruct: "service.AutopilotView",
    schema: AutopilotSchema,
    // Relative webhook path helper for API/CLI consumers; web builds full URLs from webhook_token.
    goOnlyFields: ["webhook_path"],
  },
  { name: "AutopilotRun", goStruct: "service.AutopilotRunView", schema: AutopilotRunSchema },
  { name: "InboxItem", goStruct: "service.InboxItemView", schema: InboxItemSchema },
  { name: "SkillSummary", goStruct: "service.SkillSummary", schema: SkillSummarySchema },
  { name: "SkillDetail", goStruct: "service.SkillDetail", schema: SkillDetailSchema },
  { name: "Plugin", goStruct: "service.PluginDetail", schema: PluginSchema },
  {
    name: "PluginFile",
    goStruct: "service.PluginFileView",
    schema: PluginFileSchema,
    // File row metadata omitted by the lightweight plugin file viewer schema.
    goOnlyFields: ["created_at", "id"],
  },
  {
    name: "AgentPlugin",
    goStruct: "service.AgentPluginView",
    schema: AgentPluginSchema,
    // Embedded binding & plugin fields omitted by the compact agent-binding list schema.
    goOnlyFields: ["agent_id", "auto_bind", "created_at", "plugin_enabled", "source_kind", "updated_at", "workspace_id"],
  },
  {
    name: "MCPServer",
    goStruct: "service.WorkspaceMCPServer",
    schema: MCPServerSchema,
    // Consumed by the extended InstalledApp schema in packages/core/mcp/apps.ts.
    goOnlyFields: ["catalog_id"],
  },
  { name: "AgentMCPBinding", goStruct: "service.AgentMCPAssignment", schema: AgentMCPBindingSchema },
  { name: "AgentPrivateMCPServer", goStruct: "service.PrivateMCPServer", schema: AgentPrivateMCPServerSchema },
  { name: "MessagingChannel", goStruct: "service.MessagingChannelView", schema: MessagingChannelSchema },
  { name: "SearchResultItem", goStruct: "service.SearchResultItem", schema: SearchResultItemSchema },
  { name: "IssuePullRequest", goStruct: "service.PullRequestView", schema: IssuePullRequestSchema },
  { name: "QuickAction", goStruct: "service.QuickActionView", schema: QuickActionSchema },
  { name: "Pin", goStruct: "handler.pinResponse", schema: PinSchema },
  { name: "Webhook", goStruct: "handler.webhookResponse", schema: WebhookSchema },
];

function compareContract(
  goFields: ReadonlyMap<string, GoJsonField>,
  schema: z.ZodType,
  options?: Pick<ContractPair, "goOnlyFields" | "tsOnlyFields" | "omitemptyPopulated">,
) {
  const tsShape = unwrapObjectShape(schema);
  const goOnly = new Set(options?.goOnlyFields ?? []);
  const tsOnly = new Set(options?.tsOnlyFields ?? []);
  const omitemptyPopulated = new Set(options?.omitemptyPopulated ?? []);

  return {
    missingInTs: [...goFields.keys()]
      .filter(key => !(key in tsShape) && !goOnly.has(key))
      .sort(),
    missingInGo: Object.keys(tsShape)
      .filter(key => !goFields.has(key) && !tsOnly.has(key))
      .sort(),
    staleGoOnly: [...goOnly].filter(key => !goFields.has(key) || key in tsShape).sort(),
    staleTsOnly: [...tsOnly].filter(key => !(key in tsShape) || goFields.has(key)).sort(),
    requiredButOmitempty: [...goFields.values()]
      .filter(field => field.omitempty && field.name in tsShape && !omitemptyPopulated.has(field.name))
      .filter(field => !tsShape[field.name]!.safeParse(undefined).success)
      .map(field => field.name)
      .sort(),
  };
}

describe("Go struct parser for response contract guard", () => {
  it("parses tags, embedded structs, nested inline structs, omitzero suppression, and ignores comments and json:\"-\"", () => {
    const structs = new Map<string, ParsedStructField[]>();
    parseStructsFromGoSource("handler", `
      package handler
      type baseResp struct {
        ID string \`json:"id"\`
        Hidden string \`json:"hidden"\`
        // comment with fake \`json:"ignored_comment"\`
        Secret string \`json:"-"\`
        unexported string
      }
      type childResp struct {
        baseResp
        Hidden struct{} \`json:"hidden,omitzero"\`
        /* block comment */
        Meta struct {
          Nested string \`json:"nested"\`
        } \`json:"meta,omitempty"\`
        Title string \`json:"title"\`
      }
    `, structs);

    const fields = resolveGoJsonFields(structs, "handler.childResp");
    expect([...fields.keys()].sort()).toEqual(["id", "meta", "title"]);
    expect(fields.get("meta")?.omitempty).toBe(true);
    expect(fields.get("title")?.omitempty).toBe(false);
  });

  it("reports missing fields, stale allowlists, and required-but-omitempty mismatches", () => {
    const structs = new Map<string, ParsedStructField[]>();
    parseStructsFromGoSource("handler", `
      package handler
      type sampleResp struct {
        ID    string \`json:"id"\`
        Label string \`json:"label,omitempty"\`
        Extra string \`json:"extra"\`
      }
    `, structs);

    const schema = z.object({
      id: z.string(),
      label: z.string(),
      ghost: z.string().optional(),
    }).transform(row => row);

    expect(compareContract(resolveGoJsonFields(structs, "handler.sampleResp"), schema, {
      goOnlyFields: ["id"],
      tsOnlyFields: ["nonexistent"],
    })).toEqual({
      missingInTs: ["extra"],
      missingInGo: ["ghost"],
      staleGoOnly: ["id"],
      staleTsOnly: ["nonexistent"],
      requiredButOmitempty: ["label"],
    });
  });
});

describe("Go HTTP response structs match packages/core Zod schemas", () => {
  const goStructs = loadGoStructIndex();

  for (const pair of CONTRACT_PAIRS) {
    it(`${pair.name} (${pair.goStruct}) stays in sync with its Zod schema`, () => {
      const goFields = resolveGoJsonFields(goStructs, pair.goStruct);
      expect(compareContract(goFields, pair.schema, pair)).toEqual({
        missingInTs: [],
        missingInGo: [],
        staleGoOnly: [],
        staleTsOnly: [],
        requiredButOmitempty: [],
      });
    });
  }
});
