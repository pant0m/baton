import { z } from "zod";

export const SearchResultKindSchema = z.enum(["issue", "comment", "doc", "chat", "project"]);
export type SearchResultKind = z.infer<typeof SearchResultKindSchema>;

export const SearchCategorySchema = z.enum(["all", "issue", "comment", "doc", "chat", "project"]);
export type SearchCategory = z.infer<typeof SearchCategorySchema>;

export const MatchRangeSchema = z.tuple([z.number().int().nonnegative(), z.number().int().nonnegative()]);
export type MatchRange = z.infer<typeof MatchRangeSchema>;

export const SearchResultItemSchema = z.object({
  kind: SearchResultKindSchema,
  id: z.string(),
  title: z.string().nullish().transform((value) => value ?? ""),
  subtitle: z.string().nullish().transform((value) => value ?? ""),
  snippet: z.string().nullish().transform((value) => value ?? ""),
  match_ranges: z.array(MatchRangeSchema).nullish().transform((ranges) => ranges ?? []),
  issue_identifier: z.string().nullish().transform((value) => value ?? null),
  doc_id: z.string().nullish().transform((value) => value ?? null),
  chat_id: z.string().nullish().transform((value) => value ?? null),
  project_id: z.string().nullish().transform((value) => value ?? null),
  updated_at: z.string().nullish().transform((value) => value ?? ""),
}).transform(({
  match_ranges,
  issue_identifier,
  doc_id,
  chat_id,
  project_id,
  updated_at,
  ...item
}) => ({
  ...item,
  matchRanges: match_ranges,
  issueIdentifier: issue_identifier,
  docId: doc_id,
  chatId: chat_id,
  projectId: project_id,
  updatedAt: updated_at,
}));

export const SearchWorkspaceResponseSchema = z.object({
  query: z.string().nullish().transform((value) => value ?? ""),
  results: z.array(SearchResultItemSchema).nullish().transform((items) => items ?? []),
});

export type SearchResultItem = z.infer<typeof SearchResultItemSchema>;
export type SearchWorkspaceResponse = z.infer<typeof SearchWorkspaceResponseSchema>;

export interface SearchWorkspaceInput {
  q: string;
  category?: SearchCategory | "";
  limit?: number;
}
