// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import {
  computeDagLayers,
  createApiClient,
  SquadActiveGraphSchema,
  squadActiveGraphQueryOptions,
  SubtaskGraphSchema,
  subtaskGraphQueryOptions,
} from "../index";

describe("computeDagLayers", () => {
  test("handles an empty graph", () => {
    expect(computeDagLayers([], [])).toEqual({
      nodes: [],
      stages: [],
      stats: { total: 0, done: 0, running: 0, waiting: 0 },
      hasCycle: false,
    });
  });

  test("layers a linear chain and computes summary stats", () => {
    const nodes = [
      { id: "a", statusCategory: "done" },
      { id: "b", statusCategory: "started", latestRun: { status: "running" } },
      { id: "c", statusCategory: "unstarted", dependencyStartHeld: true },
    ];
    const edges = [
      { fromId: "a", toId: "b" },
      { fromId: "b", toId: "c" },
    ];

    const layout = computeDagLayers(nodes, edges);
    expect(layout.hasCycle).toBe(false);
    expect(layout.nodes.map((n) => [n.id, n.stage])).toEqual([
      ["a", 0],
      ["b", 1],
      ["c", 2],
    ]);
    expect(layout.stages.map((s) => ({ stage: s.stage, ids: s.nodes.map((n) => n.id) }))).toEqual([
      { stage: 0, ids: ["a"] },
      { stage: 1, ids: ["b"] },
      { stage: 2, ids: ["c"] },
    ]);
    expect(layout.stats).toEqual({ total: 3, done: 1, running: 1, waiting: 1 });
  });

  test("layers fan-out/fan-in diamond with longest-path stage assignment", () => {
    const nodes = [
      { id: "root", statusCategory: "done" },
      { id: "left", statusCategory: "done" },
      { id: "right-1", statusCategory: "started", runStatus: "claimed" },
      { id: "right-2", statusCategory: "unstarted" },
      { id: "join", statusCategory: "unstarted" },
    ];
    const edges = [
      { blockerId: "root", issueId: "left" },
      { blockerId: "root", issueId: "right-1" },
      { blockerId: "right-1", issueId: "right-2" },
      { blockerId: "left", issueId: "join" },
      { blockerId: "right-2", issueId: "join" },
      // Ignored duplicate & out-of-subgraph edge
      { blockerId: "root", issueId: "left" },
      { blockerId: "missing", issueId: "join" },
    ];

    const layout = computeDagLayers(nodes, edges);
    expect(layout.hasCycle).toBe(false);
    expect(Object.fromEntries(layout.nodes.map((n) => [n.id, n.stage]))).toEqual({
      root: 0,
      left: 1,
      "right-1": 1,
      "right-2": 2,
      join: 3,
    });
    expect(layout.stages.map((s) => s.nodes.map((n) => n.id))).toEqual([
      ["root"],
      ["left", "right-1"],
      ["right-2"],
      ["join"],
    ]);
    expect(layout.stats).toEqual({ total: 5, done: 2, running: 1, waiting: 2 });
  });

  test("places isolated parallel nodes in stage 0", () => {
    const layout = computeDagLayers(
      [
        { id: "n1", statusCategory: "done" },
        { id: "n2", statusCategory: "closed" },
        { id: "n3", statusCategory: "started" },
        { id: "n4", statusCategory: "unstarted", latestRun: { status: "queued" } },
      ],
      [],
    );
    expect(layout.hasCycle).toBe(false);
    expect(layout.stages).toHaveLength(1);
    expect(layout.stages[0]?.stage).toBe(0);
    expect(layout.stages[0]?.nodes.map((n) => n.id)).toEqual(["n1", "n2", "n3", "n4"]);
    expect(layout.stats).toEqual({ total: 4, done: 2, running: 1, waiting: 1 });
  });

  test("breaks pure cycles, downstream cycles, and self-loops safely without infinite loops", () => {
    const pureCycle = computeDagLayers(
      [{ id: "a" }, { id: "b" }],
      [{ fromId: "a", toId: "b" }, { fromId: "b", toId: "a" }],
    );
    expect(pureCycle.hasCycle).toBe(true);
    expect(pureCycle.nodes).toHaveLength(2);
    expect(pureCycle.nodes.map((n) => [n.id, n.stage])).toEqual([
      ["a", 0],
      ["b", 0],
    ]);

    const downstreamCycle = computeDagLayers(
      [{ id: "root" }, { id: "c1" }, { id: "c2" }],
      [
        { fromId: "root", toId: "c1" },
        { fromId: "c1", toId: "c2" },
        { fromId: "c2", toId: "c1" },
      ],
    );
    expect(downstreamCycle.hasCycle).toBe(true);
    expect(Object.fromEntries(downstreamCycle.nodes.map((n) => [n.id, n.stage]))).toEqual({
      root: 0,
      c1: 1,
      c2: 1,
    });

    const selfLoop = computeDagLayers([{ id: "solo" }], [{ fromId: "solo", toId: "solo" }]);
    expect(selfLoop.hasCycle).toBe(true);
    expect(selfLoop.nodes[0]?.stage).toBe(0);
  });
});

describe("subtask graph & squad active graph schemas and queries", () => {
  const ws = "ws-1";
  const now = "2026-12-01T01:00:00Z";
  let client: QueryClient;

  beforeEach(() => {
    client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  });
  afterEach(() => client.clear());

  const wireSubtaskGraph = {
    parent: {
      id: "parent-1",
      identifier: "BAT-10",
      title: "Build DAG view",
      status_key: "in_progress",
      assignee: { type: "squad", id: "squad-1" },
    },
    squad: {
      id: "squad-1",
      name: "Core Squad",
      mode: "leader_dispatch",
    },
    nodes: [
      {
        id: "sub-1",
        identifier: "BAT-11",
        title: "Design schema",
        status_key: "done",
        status_category: "done",
        assignee: { type: "agent", id: "agent-1" },
        dependency_start_held: false,
        latest_run: {
          id: "run-1",
          status: "completed",
          agent_id: "agent-1",
          runtime_id: "rt-1",
          route_index: 1,
          effective_model: "claude-sonnet-4-5",
          started_at: now,
          finished_at: now,
          verification_passed: 2,
          verification_total: 2,
          diff_additions: 40,
          diff_deletions: 5,
          diff_files: 3,
        },
      },
      {
        id: "sub-2",
        identifier: "BAT-12",
        title: "Implement UI",
        status_key: "todo",
        status_category: "unstarted",
        assignee: null,
        dependency_start_held: true,
        latest_run: null,
      },
    ],
    edges: [
      { from_id: "sub-1", to_id: "sub-2", state: "satisfied" },
    ],
  };

  test("parses SubtaskGraphSchema and SquadActiveGraphSchema and plugs into computeDagLayers", async () => {
    const parsedGraph = SubtaskGraphSchema.parse(wireSubtaskGraph);
    expect(parsedGraph.parent.identifier).toBe("BAT-10");
    expect(parsedGraph.nodes[0]?.latestRun).toMatchObject({
      routeIndex: 1,
      effectiveModel: "claude-sonnet-4-5",
      verificationPassed: 2,
      verificationTotal: 2,
      diffAdditions: 40,
      diffDeletions: 5,
      diffFiles: 3,
    });
    expect(parsedGraph.edges).toEqual([{ fromId: "sub-1", toId: "sub-2", state: "satisfied" }]);

    const layout = computeDagLayers(parsedGraph.nodes, parsedGraph.edges);
    expect(layout.stages.map((s) => s.nodes.map((n) => n.identifier))).toEqual([["BAT-11"], ["BAT-12"]]);
    expect(layout.stats).toEqual({ total: 2, done: 1, running: 0, waiting: 1 });

    const parsedSquadGraph = SquadActiveGraphSchema.parse({
      squad: { id: "squad-1", name: "Core Squad", mode: "future_mode" },
      graphs: [wireSubtaskGraph],
    });
    expect(parsedSquadGraph.squad.mode).toBe("unknown");
    expect(parsedSquadGraph.graphs).toHaveLength(1);

    const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
      const url = String(input);
      if (url.endsWith("/api/issues/BAT%2F10/subtask-graph")) return Response.json(wireSubtaskGraph);
      if (url.endsWith("/api/squads/squad%2F1/active-graph")) {
        return Response.json({ squad: wireSubtaskGraph.squad, graphs: [wireSubtaskGraph] });
      }
      return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
    });

    const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws });
    await expect(client.fetchQuery(subtaskGraphQueryOptions(api, ws, "BAT/10"))).resolves.toEqual(parsedGraph);
    await expect(client.fetchQuery(squadActiveGraphQueryOptions(api, ws, "squad/1"))).resolves.toMatchObject({
      squad: { id: "squad-1" },
      graphs: [{ parent: { identifier: "BAT-10" } }],
    });
  });
});
