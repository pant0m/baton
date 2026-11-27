import type { ApiClient } from "../api/client";
import type { CreateSquadInput, ListSquadsInput, Squad, SquadArchiveResult, SquadList, UpdateSquadInput } from "./schema";

export function listSquads(
  client: Pick<ApiClient, "listSquads">,
  input?: ListSquadsInput,
  scope?: { workspaceId?: string | null; signal?: AbortSignal },
): Promise<SquadList> {
  return client.listSquads(input, scope);
}

export function getSquad(
  client: Pick<ApiClient, "getSquad">,
  id: string,
  scope?: { workspaceId?: string | null; signal?: AbortSignal },
): Promise<Squad> {
  return client.getSquad(id, scope);
}

export function createSquad(client: Pick<ApiClient, "createSquad">, input: CreateSquadInput): Promise<Squad> {
  return client.createSquad(input);
}

export function updateSquad(client: Pick<ApiClient, "updateSquad">, id: string, input: UpdateSquadInput): Promise<Squad> {
  return client.updateSquad(id, input);
}

export function archiveSquad(client: Pick<ApiClient, "archiveSquad">, id: string): Promise<SquadArchiveResult> {
  return client.archiveSquad(id);
}
