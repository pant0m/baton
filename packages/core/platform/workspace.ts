let currentWorkspaceId: string | null = null;

export function setCurrentWorkspace(slug: string | null, id: string | null): void {
  currentWorkspaceId = slug === null ? null : id;
}

export function getCurrentWorkspaceId(): string | null {
  return currentWorkspaceId;
}
