let currentWorkspace: { slug: string; id: string } | null = null;

export function setCurrentWorkspace(slug: string | null, id: string | null): void {
  currentWorkspace = slug !== null && id !== null ? { slug, id } : null;
}

export function getCurrentWorkspaceId(): string | null {
  return currentWorkspace?.id ?? null;
}

export function getCurrentWorkspaceSlug(): string | null {
  return currentWorkspace?.slug ?? null;
}
