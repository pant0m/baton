import { z } from "zod";
import { SavedIssueViewFiltersSchema } from "../issue-views/schema";

const text = (max: number) => z.string().trim().min(1).max(max);
// A string, or one string per UI locale; see pluginText for the fallback order.
const localized = (max: number) => z.union([
  text(max),
  z.strictObject({ "zh-CN": text(max).optional(), en: text(max).optional() })
    .refine(value => value["zh-CN"] !== undefined || value.en !== undefined),
]);
const title = localized(80);
export type PluginText = z.infer<typeof title>;

export function pluginText(value: PluginText | undefined, language: string): string {
  if (value === undefined) return "";
  if (typeof value === "string") return value;
  return (language === "en" ? value.en ?? value["zh-CN"] : value["zh-CN"] ?? value.en) ?? "";
}
const groupBy = z.union([z.enum(["status", "type", "label", "assignee"]), z.templateLiteral(["property:", z.uuid()])]);
const stats = z.object({ kind: z.literal("issue_stats"), filters: SavedIssueViewFiltersSchema.optional(), group_by: groupBy.optional() });
const issues = z.object({ kind: z.literal("issues"), filters: SavedIssueViewFiltersSchema.optional() });
const usage = z.object({
  kind: z.literal("usage"), range: z.enum(["7d", "30d", "90d"]).default("30d"),
  metric: z.enum(["run_count", "total_tokens", "duration_ms", "cost_usd"]).default("run_count"),
});
const pluginData = z.object({ kind: z.literal("plugin_data"), key: z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/) });

export function validPluginLink(href: string): boolean {
  if (/[\s\\\p{Cc}]/u.test(href) || href.startsWith("//")) return false;
  try {
    if (href.startsWith("/")) {
      const path = decodeURIComponent(href.split(/[?#]/, 1)[0] ?? "");
      return !path.includes("\\") && !path.split("/").includes("..");
    }
    const url = new URL(href);
    return (url.protocol === "https:" || url.protocol === "http:") && !!url.hostname && !url.username && !url.password;
  } catch {
    return false;
  }
}

const knownBlockTypes = new Set(["number", "table", "bar", "trend", "text", "link"]);
const knownBlock = z.discriminatedUnion("type", [
  z.object({ type: z.literal("number"), title, source: z.union([stats, usage, pluginData]) }),
  z.object({
    type: z.literal("table"), title, source: z.union([issues, pluginData]),
    columns: z.array(z.object({ key: z.string().min(1).max(64), label: title.optional() })).min(1).max(12).optional(),
  }),
  z.object({ type: z.literal("bar"), title, source: z.union([stats.extend({ group_by: groupBy }), pluginData]) }),
  z.object({ type: z.literal("trend"), title, source: z.union([usage, pluginData]) }),
  z.object({ type: z.literal("text"), title: title.optional(), markdown: localized(4000) }),
  z.object({ type: z.literal("link"), title, href: z.string().min(1).max(2048).refine(validPluginLink) }),
]);

const futureBlock = z.object({ type: z.string().regex(/^[a-z][a-z0-9_]{0,31}$/), title: title.optional().catch(undefined) });
export const PluginBlockSchema = z.unknown().transform(raw => {
  const parsed = knownBlock.safeParse(raw);
  if (parsed.success) return parsed.data;
  const future = futureBlock.safeParse(raw);
  if (!future.success || knownBlockTypes.has(future.data.type)) return { type: "unknown" as const };
  // The title tells readers what a newer Baton would show here.
  return { type: "unknown" as const, name: future.data.type, ...(future.data.title ? { title: future.data.title } : {}) };
});
export const PluginPageSchema = z.object({
  id: z.string().regex(/^[a-z][a-z0-9_-]{0,63}$/), title,
  mount: z.enum(["workspace", "project"]), icon: z.enum(["chart", "table", "file"]).catch("file"),
  rows: z.array(z.array(PluginBlockSchema).min(1).max(3)).min(1).max(12),
});
export const PluginUISchema = z.object({ version: z.literal(1), pages: z.array(z.unknown()).max(8) })
  .transform(({ pages }) => ({
    pages: pages.flatMap(page => {
      const parsed = PluginPageSchema.safeParse(page);
      return parsed.success ? [parsed.data] : [];
    })
  })).catch({ pages: [] });

export const PublishedPluginPagesSchema = z.object({
  plugins: z.array(z.object({ id: z.string(), name: z.string(), ui: PluginUISchema })).default([]),
});
export const IssueAggregateSchema = z.object({
  total: z.number().int().nonnegative(),
  groups: z.array(z.object({ key: z.string(), count: z.number().int().nonnegative() })).default([]),
});
export const PluginRowsSchema = z.array(z.record(z.string(), z.unknown()));
// A null value is a key the plugin has not written yet.
export const PluginDataSchema = z.object({ value: z.union([z.record(z.string(), z.unknown()), PluginRowsSchema, z.null()]) });

export const PluginPageWarningSchema = z.object({
  field: z.string(), code: z.enum(["unsupported_block", "unknown_property", "unknown_status"]), value: z.string(),
});
const warnings = z.array(z.unknown()).nullish().transform(items => (items ?? []).flatMap(item => {
  const parsed = PluginPageWarningSchema.safeParse(item);
  return parsed.success ? [parsed.data] : [];
}));
export const PluginUIPreviewSchema = z.object({
  ui: PluginUISchema, pages_changed: z.boolean().optional().default(false), warnings,
}).transform(({ ui, pages_changed, warnings }) => ({ ui, pagesChanged: pages_changed, warnings }));
export const PluginPageWarningsSchema = warnings;
export const PluginNumberSchema = z.object({ value: z.number() });
export const PluginBarValuesSchema = z.array(z.object({ label: z.string(), value: z.number().nonnegative() }));
export const PluginTrendValuesSchema = z.array(z.object({ date: z.iso.date(), value: z.number() }));

export type PluginBlock = z.infer<typeof PluginBlockSchema>;
export type PluginPage = z.infer<typeof PluginPageSchema>;
export type PublishedPluginPages = z.infer<typeof PublishedPluginPagesSchema>;
export type PluginData = z.infer<typeof PluginDataSchema>;
export type PluginPageWarning = z.infer<typeof PluginPageWarningSchema>;
export type PluginUIPreview = z.infer<typeof PluginUIPreviewSchema>;
export type IssueAggregate = z.infer<typeof IssueAggregateSchema>;
export type IssueAggregateInput = { filters?: z.input<typeof SavedIssueViewFiltersSchema>; groupBy?: string; projectId?: string };
