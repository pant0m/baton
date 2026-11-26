export const reservedSlugs = [
  "login",
  "logout",
  "onboarding",
  "cli-auth",
  "auth",
  "api",
  "settings",
  "new",
  "health",
  "static",
  "assets",
  "admin",
  "workspaces",
  "invite",
] as const;

const reservedSlugSet: ReadonlySet<string> = new Set(reservedSlugs);
const slugPattern = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
const issuePrefixPattern = /^[A-Z][A-Z0-9]{1,9}$/;

export function slugify(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40)
    .replace(/-+$/g, "");
}

export function deriveIssuePrefix(slug: string): string {
  const prefix = slug.replace(/[^a-zA-Z0-9]/g, "").replace(/^[\d]+/, "");
  if (prefix.length < 2) {
    return "BAT";
  }
  return prefix.slice(0, 3).toUpperCase();
}

export function isValidSlug(slug: string): boolean {
  return slug.length >= 2
    && slug.length <= 40
    && !reservedSlugSet.has(slug)
    && slugPattern.test(slug);
}

export function isValidIssuePrefix(prefix: string): boolean {
  return issuePrefixPattern.test(prefix);
}
