import { labelsQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";

export function useWorkspaceLabels(enabled = true) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...labelsQueryOptions(api, id), enabled });
}
