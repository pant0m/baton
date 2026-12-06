import { z } from "zod";
import { SavedIssueViewFiltersSchema } from "../issue-views/schema";

const title = z.string().trim().min(1).max(80);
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

const knownBlock = z.discriminatedUnion("type", [
  z.object({ type: z.literal("number"), title, source: z.union([stats, usage, pluginData]) }),
  z.object({ type: z.literal("table"), title, source: z.union([issues, pluginData]) }),
  z.object({ type: z.literal("bar"), title, source: z.union([stats.extend({ group_by: groupBy }), pluginData]) }),
  z.object({ type: z.literal("trend"), title, source: z.union([usage, pluginData]) }),
  z.object({ type: z.literal("text"), title: title.optional(), markdown: z.string().min(1).max(4000) }),
  z.object({ type: z.literal("link"), title, href: z.string().min(1).max(2048).refine(validPluginLink) }),
]);

export const PluginBlockSchema = z.unknown().transform(raw => {
  const parsed = knownBlock.safeParse(raw);
  return parsed.success ? parsed.data : { type: "unknown" as const };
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
export const PluginDataSchema = z.object({ value: z.union([z.record(z.string(), z.unknown()), PluginRowsSchema]) });
export const PluginNumberSchema = z.object({ value: z.number() });
export const PluginBarValuesSchema = z.array(z.object({ label: z.string(), value: z.number().nonnegative() }));
export const PluginTrendValuesSchema = z.array(z.object({ date: z.iso.date(), value: z.number() }));

export type PluginBlock = z.infer<typeof PluginBlockSchema>;
export type PluginPage = z.infer<typeof PluginPageSchema>;
export type PublishedPluginPages = z.infer<typeof PublishedPluginPagesSchema>;
export type PluginData = z.infer<typeof PluginDataSchema>;
export type IssueAggregate = z.infer<typeof IssueAggregateSchema>;
export type IssueAggregateInput = { filters?: z.input<typeof SavedIssueViewFiltersSchema>; groupBy?: string; projectId?: string };
