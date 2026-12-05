import { QueryClient, QueryObserver, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { applyRealtimeEvents, resyncAfterReconnect, workKeys, type RealtimeEvent } from "../index";

const ws = "workspace";
const otherWs = "other-workspace";
const id = "changed";
const otherId = "other";
const runtimeList = workKeys.runtimes(ws);
const localSkills = workKeys.localSkills(ws, id);
const otherLocalSkills = workKeys.localSkills(ws, otherId);
const runtimeModels = workKeys.runtimeModels(ws, id);
const otherRuntimeModels = workKeys.runtimeModels(ws, otherId);
const agentList = workKeys.agents(ws);
const archiveList = workKeys.agents(ws, true);
const agentDetail = workKeys.agent(ws, id);
const otherAgentDetail = workKeys.agent(ws, otherId);
const skillList = workKeys.skills(ws);
const skillDetail = workKeys.skill(ws, id);
const otherSkillDetail = workKeys.skill(ws, otherId);
const agentSkills = workKeys.agentSkills(ws, id);
const otherAgentSkills = workKeys.agentSkills(ws, otherId);
const skillHistory = workKeys.skillRevisions(ws, id);
const otherSkillHistory = workKeys.skillRevisions(ws, otherId);
const promptHistory = workKeys.agentPromptRevisions(ws, id);
const otherPromptHistory = workKeys.agentPromptRevisions(ws, otherId);
const mcpList = workKeys.mcpServers(ws);
const agentMCP = workKeys.agentMCPServers(ws, id);
const privateMCP = workKeys.agentPrivateMCPServers(ws, otherId);
const keys = [
  runtimeList, localSkills, otherLocalSkills, runtimeModels, otherRuntimeModels, agentList, archiveList, agentDetail, otherAgentDetail,
  skillList, skillDetail, otherSkillDetail, agentSkills, otherAgentSkills,
  skillHistory, otherSkillHistory, promptHistory, otherPromptHistory,
  mcpList, agentMCP, privateMCP, workKeys.skills(otherWs), workKeys.agent(otherWs, id), workKeys.pins(ws),
];

let client: QueryClient;

const event = (type: string, payload: Record<string, unknown> = { id }, workspace_id = ws): RealtimeEvent =>
  ({ type, payload, workspace_id, actor: null });

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});

afterEach(() => client.clear());

test.each<[string, QueryKey[], QueryKey[]]>([
  ["runtime:changed", [runtimeList, localSkills, runtimeModels], [runtimeList, localSkills, otherLocalSkills, runtimeModels, otherRuntimeModels]],
  ["agent:changed", [agentList, archiveList, agentDetail, promptHistory],
    [agentList, archiveList, agentDetail, otherAgentDetail, promptHistory, otherPromptHistory]],
  ["skill:changed", [skillList, skillDetail, agentSkills, otherAgentSkills, skillHistory],
    [skillList, skillDetail, otherSkillDetail, agentSkills, otherAgentSkills, skillHistory, otherSkillHistory]],
  ["mcp:changed", [mcpList, agentMCP, privateMCP], [mcpList, agentMCP, privateMCP]],
])("%s only invalidates the matching workspace and query families", (type, targeted, broad) => {
  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event(type, { id }, otherWs), event(type)]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual(targeted);
  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event(type, { id: 42 })]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual(broad);
});

test.each<[string, QueryKey, QueryKey, Record<string, unknown>]>([
  ["runtime:changed", localSkills, otherLocalSkills, { id }],
  ["agent:changed", agentDetail, otherAgentDetail, { id }],
  ["skill:changed", skillDetail, otherSkillDetail, { id }],
  ["mcp:changed", mcpList, workKeys.mcpServers(otherWs), { id }],
])("%s replaces a targeted pending imperative read once per batch", async (type, target, unrelated, payload) => {
  let stale!: (value: string) => void;
  const pending = new Promise<string>(resolve => { stale = resolve; });
  const queryFn = vi.fn<() => Promise<string>>().mockReturnValueOnce(pending).mockResolvedValue("fresh");
  const result = client.fetchQuery({ queryKey: target, queryFn });
  client.setQueryData(unrelated, "unchanged");
  applyRealtimeEvents(client, ws, [event(type, payload), event(type, payload)]);
  stale("stale");
  await expect(result).resolves.toBe("fresh");
  expect(queryFn).toHaveBeenCalledTimes(2);
  expect(client.getQueryState(unrelated)?.isInvalidated).toBe(false);
});

test.each<[string, QueryKey, QueryKey]>([
  ["runtime:changed", localSkills, otherLocalSkills],
  ["agent:changed", agentList, archiveList],
  ["skill:changed", agentSkills, otherAgentSkills],
  ["mcp:changed", agentMCP, privateMCP],
])("%s refreshes observed broad matches without restarting unobserved reads", async (type, observed, unobserved) => {
  let finishObserved!: (value: string) => void;
  let finishUnobserved!: (value: string) => void;
  const observedRead = new Promise<string>(resolve => { finishObserved = resolve; });
  const unobservedRead = new Promise<string>(resolve => { finishUnobserved = resolve; });
  const observedFn = vi.fn<() => Promise<string>>().mockReturnValueOnce(observedRead).mockResolvedValue("fresh");
  const unobservedFn = vi.fn(() => unobservedRead);
  const observer = new QueryObserver(client, { queryKey: observed, queryFn: observedFn });
  const unsubscribe = observer.subscribe(() => {});
  try {
    const pending = client.fetchQuery({ queryKey: unobserved, queryFn: unobservedFn });
    applyRealtimeEvents(client, ws, [event(type, {})]);
    expect(client.getQueryState(unobserved)?.isInvalidated).toBe(true);
    finishObserved("stale");
    finishUnobserved("original");
    await expect(pending).resolves.toBe("original");
    await vi.waitFor(() => expect(observer.getCurrentResult().data).toBe("fresh"));
    expect(observedFn).toHaveBeenCalledTimes(2);
    expect(unobservedFn).toHaveBeenCalledOnce();
  } finally {
    unsubscribe();
  }
});

test("reconnect invalidates all four domain caches in the connected workspace", async () => {
  for (const key of keys) client.setQueryData(key, "initial");
  await resyncAfterReconnect(client, ws);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual(keys.filter(key => key[1] === ws));
});
