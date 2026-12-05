import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const ISSUE_PROPERTY_KINDS = [
  "text", "number", "select", "multi_select", "date", "checkbox", "url", "actor", "multi_actor",
] as const;
export type IssuePropertyKind = typeof ISSUE_PROPERTY_KINDS[number];

/** A workspace can use this many active properties at once; the server answers `issue_property_limit` beyond it. */
export const ISSUE_PROPERTY_ACTIVE_LIMIT = 20;
export const ISSUE_PROPERTY_OPTION_LIMIT = 200;
export const ISSUE_PROPERTY_NAME_MAX = 32;
export const ISSUE_PROPERTY_DESCRIPTION_MAX = 500;
export const ISSUE_PROPERTY_OPTION_MAX = 100;
export const ISSUE_PROPERTY_TEXT_MAX = 2000;
export const ISSUE_PROPERTY_ACTOR_LIMIT = 20;

export function issuePropertyHasOptions(kind: IssuePropertyKind | "unknown"): kind is "select" | "multi_select" {
  return kind === "select" || kind === "multi_select";
}

export const IssuePropertySchema = z.object({
  id: z.string(),
  name: z.string(),
  description: z.string().nullish().transform(value => value ?? ""),
  kind: withUnknown(ISSUE_PROPERTY_KINDS),
  options: z.array(z.string()).nullish().transform(items => items ?? []),
  position: z.number().int().default(0),
  archived_at: timestamp.nullish(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({ archived_at, created_at, updated_at, ...property }) => ({
  ...property,
  archivedAt: archived_at ?? null,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const IssuePropertyListSchema = z.object({
  issue_properties: z.array(IssuePropertySchema).nullish().transform(items => items ?? []),
}).transform(({ issue_properties }) => ({ issueProperties: issue_properties }));

export type IssueProperty = z.infer<typeof IssuePropertySchema>;
export type IssuePropertyList = z.infer<typeof IssuePropertyListSchema>;
export type CreateIssuePropertyInput = {
  name: string;
  kind: IssuePropertyKind;
  description?: string;
  options?: readonly string[];
};
export type UpdateIssuePropertyInput = { name?: string; description?: string; options?: readonly string[] };

export function createIssuePropertyBody({ name, kind, description, options }: CreateIssuePropertyInput) {
  return { name, kind, description, options };
}

export function updateIssuePropertyBody({ name, description, options }: UpdateIssuePropertyInput) {
  return { name, description, options };
}

export type IssuePropertyActor = { type: "member" | "agent"; id: string };

/** The JSON an issue stores for a property, typed by the property's kind. */
export type IssuePropertyValue =
  | { kind: "text" | "url" | "date" | "select"; value: string }
  | { kind: "number"; value: number }
  | { kind: "checkbox"; value: boolean }
  | { kind: "multi_select"; value: readonly string[] }
  | { kind: "actor"; value: IssuePropertyActor }
  | { kind: "multi_actor"; value: readonly IssuePropertyActor[] };

/** What a write sends: the value of an `IssuePropertyValue`, or null to clear. */
export type IssuePropertyWriteValue = IssuePropertyValue["value"] | null;

const actorValue = z.object({ type: z.enum(["member", "agent"]), id: z.string() });

/**
 * Reads the stored value of property. Returns undefined when the issue has none, or when the stored JSON does not
 * fit the property's kind, which a newer server could send; callers then show the property as unset.
 */
export function readIssuePropertyValue(property: Pick<IssueProperty, "kind">, raw: unknown): IssuePropertyValue | undefined {
  if (raw === undefined || raw === null) return undefined;
  function read<T>(schema: z.ZodType<T>, build: (value: T) => IssuePropertyValue) {
    const parsed = schema.safeParse(raw);
    return parsed.success ? build(parsed.data) : undefined;
  }
  switch (property.kind) {
    case "text":
    case "url":
    case "select": {
      const kind = property.kind;
      return read(z.string(), value => ({ kind, value }));
    }
    case "date":
      return read(z.iso.date(), value => ({ kind: "date", value }));
    case "number":
      return read(z.number(), value => ({ kind: "number", value }));
    case "checkbox":
      return read(z.boolean(), value => ({ kind: "checkbox", value }));
    case "multi_select":
      return read(z.array(z.string()), value => ({ kind: "multi_select", value }));
    case "actor":
      return read(actorValue, value => ({ kind: "actor", value }));
    case "multi_actor":
      return read(z.array(actorValue), value => ({ kind: "multi_actor", value }));
    case "unknown":
      return undefined;
  }
}

/** Active properties in position order, then the archived ones the issue still holds a value for. */
export function issuePropertiesForIssue(properties: readonly IssueProperty[], values: Readonly<Record<string, unknown>>) {
  return [
    ...properties.filter(property => !property.archivedAt).sort((a, b) => a.position - b.position),
    ...properties.filter(property => property.archivedAt && Object.hasOwn(values, property.id)),
  ];
}
