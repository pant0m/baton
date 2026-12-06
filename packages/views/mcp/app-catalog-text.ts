import { t, type MessageKey } from "../i18n";

const descriptions: Readonly<Record<string, MessageKey>> = {
  asana: "appCatalogAsana",
  linear: "appCatalogLinear",
  neon: "appCatalogNeon",
  notion: "appCatalogNotion",
  sentry: "appCatalogSentry",
  stripe: "appCatalogStripe",
  supabase: "appCatalogSupabase",
  vercel: "appCatalogVercel",
};

/** Catalog entries ship English descriptions; known entries are localized here. */
export function catalogDescription(catalogId: string, fallback: string): string {
  const key = Object.hasOwn(descriptions, catalogId) ? descriptions[catalogId] : undefined;
  return key ? t(key) : fallback;
}
