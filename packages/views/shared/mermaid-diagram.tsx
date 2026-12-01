import { CheckIcon, CopyIcon, useCopy } from "@baton/ui";
import { useEffect, useId, useMemo, useState, type ReactNode } from "react";
import { t } from "../i18n";

const MAX_SOURCE_CHARS = 24_000;
const MAX_DIAGRAM_NODES = 120;
const ZOOM_STEPS = [0.5, 0.75, 1, 1.25, 1.5, 2] as const;

type Direction = "TD" | "TB" | "BT" | "LR" | "RL";
type NodeShape = "rect" | "round" | "diamond" | "stadium" | "subroutine" | "start" | "end";
type EdgeStyle = "solid" | "dotted" | "thick";

interface FlowNode {
  id: string;
  label: string;
  shape: NodeShape;
  subgraphId?: string | undefined;
}

interface FlowEdge {
  from: string;
  to: string;
  label?: string | undefined;
  style: EdgeStyle;
  directed: boolean;
  bidirectional?: boolean | undefined;
}

interface FlowSubgraph {
  id: string;
  title: string;
  nodeIds: string[];
}

interface PositionedNode extends FlowNode {
  lines: string[];
  x: number;
  y: number;
  width: number;
  height: number;
  rank: number;
}

interface PositionedEdge extends FlowEdge {
  path: string;
  labelX: number;
  labelY: number;
  isBackEdge?: boolean | undefined;
}

interface PositionedSubgraph {
  id: string;
  title: string;
  x: number;
  y: number;
  width: number;
  height: number;
}

interface FlowLayout {
  kind: "flow";
  width: number;
  height: number;
  nodes: PositionedNode[];
  edges: PositionedEdge[];
  subgraphs: PositionedSubgraph[];
}

interface SequenceParticipant {
  id: string;
  label: string;
  isActor: boolean;
}

interface SequenceMessage {
  kind: "message";
  from: string;
  to: string;
  text: string;
  dashed: boolean;
  openHead: boolean;
}

interface SequenceNote {
  kind: "note";
  placement: "left" | "right" | "over";
  actors: [string] | [string, string];
  text: string;
}

type SequenceStep = SequenceMessage | SequenceNote;

interface SequenceBlock {
  kindLabel: string;
  title: string;
  startStep: number;
  endStep: number;
  branches: Array<{ step: number; title: string }>;
}

interface SequenceLayout {
  kind: "sequence";
  width: number;
  height: number;
  participants: Array<SequenceParticipant & { cx: number; boxWidth: number }>;
  steps: Array<{ y: number; item: SequenceStep }>;
  blocks: SequenceBlock[];
  lifelineTop: number;
  lifelineBottom: number;
}

interface PieSlice {
  label: string;
  value: number;
  percentage: number;
  color: string;
}

interface PieLayout {
  kind: "pie";
  width: number;
  height: number;
  title?: string | undefined;
  showData: boolean;
  slices: PieSlice[];
}

type ParsedDiagram =
  | { ok: true; diagram: FlowLayout | SequenceLayout | PieLayout }
  | { ok: false; reason: "oversized" | "unsupported" };

const PIE_COLORS = [
  "#3b82f6",
  "#10b981",
  "#f59e0b",
  "#8b5cf6",
  "#ec4899",
  "#06b6d4",
  "#f97316",
  "#6366f1",
] as const;

function decodeEntities(raw: string): string {
  return raw
    .replace(/&quot;/gi, "\"")
    .replace(/&#39;|&apos;/gi, "'")
    .replace(/&lt;/gi, "<")
    .replace(/&gt;/gi, ">")
    .replace(/&amp;/gi, "&");
}

function splitLabelLines(label: string, maxChars = 28): string[] {
  const normalized = decodeEntities(label)
    .replace(/<br\s*\/?>/gi, "\n")
    .replace(/\\n/g, "\n")
    .trim();
  if (!normalized) return [""];

  const out: string[] = [];
  for (const paragraph of normalized.split("\n")) {
    const trimmed = paragraph.trim();
    if (trimmed.length <= maxChars) {
      out.push(trimmed);
      continue;
    }
    const words = trimmed.split(/\s+/);
    if (words.length === 1) {
      for (let i = 0; i < trimmed.length; i += maxChars) {
        out.push(trimmed.slice(i, i + maxChars));
      }
      continue;
    }
    let current = "";
    for (const word of words) {
      if (!current) {
        current = word;
      } else if (current.length + 1 + word.length <= maxChars) {
        current += ` ${word}`;
      } else {
        out.push(current);
        current = word;
      }
    }
    if (current) out.push(current);
  }
  return out.length > 0 ? out : [""];
}

function estimateTextWidth(text: string, fontPx = 12): number {
  let units = 0;
  for (const ch of text) {
    const code = ch.codePointAt(0) ?? 0;
    units += code > 0x2e7f ? 1.75 : 0.62;
  }
  return Math.ceil(units * fontPx);
}

function stripCommentsAndDirectives(source: string): string[] {
  const withoutInit = source.replace(/%%\{[\s\S]*?\}%%/g, "");
  const lines: string[] = [];
  for (const rawLine of withoutInit.split(/\r?\n/)) {
    let inQuote: string | null = null;
    let cutIndex = rawLine.length;
    for (let i = 0; i < rawLine.length; i++) {
      const ch = rawLine[i];
      if ((ch === "\"" || ch === "'") && rawLine[i - 1] !== "\\") {
        if (inQuote === ch) inQuote = null;
        else if (!inQuote) inQuote = ch;
      } else if (!inQuote && ch === "%" && rawLine[i + 1] === "%") {
        cutIndex = i;
        break;
      }
    }
    const cleaned = rawLine.slice(0, cutIndex).trim();
    if (cleaned.length > 0) lines.push(cleaned);
  }
  return lines;
}

function splitSemicolonsOutsideQuotes(line: string): string[] {
  const parts: string[] = [];
  let start = 0;
  let quote: string | null = null;
  let bracketDepth = 0;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if ((ch === "\"" || ch === "'") && line[i - 1] !== "\\") {
      if (quote === ch) quote = null;
      else if (!quote) quote = ch;
    } else if (!quote) {
      if (ch === "[" || ch === "(" || ch === "{") bracketDepth++;
      else if (ch === "]" || ch === ")" || ch === "}") bracketDepth = Math.max(0, bracketDepth - 1);
      else if (ch === ";" && bracketDepth === 0) {
        const piece = line.slice(start, i).trim();
        if (piece) parts.push(piece);
        start = i + 1;
      }
    }
  }
  const tail = line.slice(start).trim();
  if (tail) parts.push(tail);
  return parts;
}

function unwrapQuotes(value: string): string {
  const trimmed = value.trim();
  if (
    (trimmed.startsWith("\"") && trimmed.endsWith("\"")) ||
    (trimmed.startsWith("'") && trimmed.endsWith("'"))
  ) {
    return trimmed.slice(1, -1);
  }
  return trimmed;
}

interface NodeToken {
  id: string;
  label?: string | undefined;
  shape?: NodeShape | undefined;
}

function parseNodeToken(rawToken: string): NodeToken | null {
  const token = rawToken.trim().replace(/:::[A-Za-z0-9_-]+$/u, "").trim();
  if (!token) return null;

  const idMatch = /^([A-Za-z0-9_.\-\u00A0-\uFFFF]+)(.*)$/u.exec(token);
  const id = idMatch?.[1];
  if (!id) return null;
  const rest = (idMatch[2] ?? "").trim();
  if (!rest) return { id };

  if (rest.startsWith("[[") && rest.endsWith("]]")) {
    return { id, label: unwrapQuotes(rest.slice(2, -2)), shape: "subroutine" };
  }
  if (rest.startsWith("([") && rest.endsWith("])")) {
    return { id, label: unwrapQuotes(rest.slice(2, -2)), shape: "stadium" };
  }
  if (rest.startsWith("((") && rest.endsWith("))")) {
    return { id, label: unwrapQuotes(rest.slice(2, -2)), shape: "stadium" };
  }
  if (rest.startsWith("[(") && rest.endsWith(")]")) {
    return { id, label: unwrapQuotes(rest.slice(2, -2)), shape: "round" };
  }
  if (rest.startsWith("{{") && rest.endsWith("}}")) {
    return { id, label: unwrapQuotes(rest.slice(2, -2)), shape: "diamond" };
  }
  if (rest.startsWith("[") && rest.endsWith("]")) {
    return { id, label: unwrapQuotes(rest.slice(1, -1)), shape: "rect" };
  }
  if (rest.startsWith("(") && rest.endsWith(")")) {
    return { id, label: unwrapQuotes(rest.slice(1, -1)), shape: "round" };
  }
  if (rest.startsWith("{") && rest.endsWith("}")) {
    return { id, label: unwrapQuotes(rest.slice(1, -1)), shape: "diamond" };
  }
  return null;
}

interface EdgeHop {
  style: EdgeStyle;
  directed: boolean;
  bidirectional?: boolean | undefined;
  label?: string | undefined;
}

function splitFlowChain(statement: string): { groups: string[]; hops: EdgeHop[] } | null {
  const groups: string[] = [];
  const hops: EdgeHop[] = [];
  let cursor = 0;
  let i = 0;
  let quote: string | null = null;
  let depth = 0;

  const matchArrowAt = (pos: number): { len: number; hop: EdgeHop } | null => {
    const slice = statement.slice(pos);

    // Inline labeled edges: -- label -->, -. label .->, == label ==>, -- label ---
    const inlineSolid = /^--\s+(.+?)\s+(-->|---)/.exec(slice);
    const solidText = inlineSolid?.[1];
    if (inlineSolid && solidText && !solidText.includes("-->") && !solidText.includes("---")) {
      return {
        len: inlineSolid[0].length,
        hop: {
          style: "solid",
          directed: inlineSolid[2] === "-->",
          label: unwrapQuotes(solidText),
        },
      };
    }
    if (!/^-\.*->/.test(slice) && !/^-\.-/.test(slice)) {
      const inlineDotted = /^-\.\s*(.+?)\s*\.->/.exec(slice);
      const dottedText = inlineDotted?.[1];
      if (inlineDotted && dottedText && !dottedText.includes(".->")) {
        return {
          len: inlineDotted[0].length,
          hop: { style: "dotted", directed: true, label: unwrapQuotes(dottedText) },
        };
      }
    }
    const inlineThick = /^==\s+(.+?)\s+==>/.exec(slice);
    const thickText = inlineThick?.[1];
    if (inlineThick && thickText && !thickText.includes("==>")) {
      return {
        len: inlineThick[0].length,
        hop: { style: "thick", directed: true, label: unwrapQuotes(thickText) },
      };
    }

    const simplePatterns: Array<{ re: RegExp; style: EdgeStyle; directed: boolean; bidirectional?: boolean }> = [
      { re: /^<-\.+->/, style: "dotted", directed: true, bidirectional: true },
      { re: /^<==+>/, style: "thick", directed: true, bidirectional: true },
      { re: /^<--+>/, style: "solid", directed: true, bidirectional: true },
      { re: /^-\.+->/, style: "dotted", directed: true },
      { re: /^-\.-/, style: "dotted", directed: false },
      { re: /^==+>/, style: "thick", directed: true },
      { re: /^===+/, style: "thick", directed: false },
      { re: /^--+>/, style: "solid", directed: true },
      { re: /^---+/, style: "solid", directed: false },
    ];

    for (const pat of simplePatterns) {
      const m = pat.re.exec(slice);
      if (m) {
        let consumed = m[0].length;
        let label: string | undefined;
        const afterArrow = slice.slice(consumed);
        const pipeMatch = /^\s*\|([^|]*)\|/.exec(afterArrow);
        if (pipeMatch) {
          consumed += pipeMatch[0].length;
          label = unwrapQuotes(pipeMatch[1] ?? "");
        }
        return {
          len: consumed,
          hop: {
            style: pat.style,
            directed: pat.directed,
            bidirectional: pat.bidirectional,
            label,
          },
        };
      }
    }
    return null;
  };

  while (i < statement.length) {
    const ch = statement[i];
    if ((ch === "\"" || ch === "'") && statement[i - 1] !== "\\") {
      if (quote === ch) quote = null;
      else if (!quote) quote = ch;
      i++;
      continue;
    }
    if (!quote) {
      if (ch === "[" || ch === "(" || ch === "{") {
        depth++;
        i++;
        continue;
      }
      if (ch === "]" || ch === ")" || ch === "}") {
        depth = Math.max(0, depth - 1);
        i++;
        continue;
      }
      if (depth === 0) {
        const hit = matchArrowAt(i);
        if (hit) {
          const left = statement.slice(cursor, i).trim();
          if (!left) return null;
          groups.push(left);
          hops.push(hit.hop);
          i += hit.len;
          cursor = i;
          continue;
        }
      }
    }
    i++;
  }

  const last = statement.slice(cursor).trim();
  if (hops.length > 0) {
    if (!last) return null;
    groups.push(last);
  }
  return { groups, hops };
}

function splitAmpersandGroup(group: string): string[] {
  const parts: string[] = [];
  let start = 0;
  let quote: string | null = null;
  let depth = 0;
  for (let i = 0; i < group.length; i++) {
    const ch = group[i];
    if ((ch === "\"" || ch === "'") && group[i - 1] !== "\\") {
      if (quote === ch) quote = null;
      else if (!quote) quote = ch;
    } else if (!quote) {
      if (ch === "[" || ch === "(" || ch === "{") depth++;
      else if (ch === "]" || ch === ")" || ch === "}") depth = Math.max(0, depth - 1);
      else if (ch === "&" && depth === 0) {
        const token = group.slice(start, i).trim();
        if (token) parts.push(token);
        start = i + 1;
      }
    }
  }
  const tail = group.slice(start).trim();
  if (tail) parts.push(tail);
  return parts;
}

function layoutFlowGraph(
  direction: Direction,
  nodeMap: Map<string, FlowNode>,
  edges: FlowEdge[],
  subgraphs: FlowSubgraph[],
): FlowLayout {
  const nodes = Array.from(nodeMap.values());
  const nodeIds = nodes.map(n => n.id);
  const idSet = new Set(nodeIds);

  const outgoing = new Map<string, string[]>();
  for (const id of nodeIds) outgoing.set(id, []);
  for (const edge of edges) {
    if (idSet.has(edge.from) && idSet.has(edge.to) && edge.from !== edge.to) {
      outgoing.get(edge.from)?.push(edge.to);
    }
  }

  const state = new Map<string, 0 | 1 | 2>();
  const backEdgePairs = new Set<string>();
  const dfs = (u: string) => {
    state.set(u, 1);
    for (const v of outgoing.get(u) ?? []) {
      const st = state.get(v) ?? 0;
      if (st === 1) {
        backEdgePairs.add(`${u}->${v}`);
      } else if (st === 0) {
        dfs(v);
      }
    }
    state.set(u, 2);
  };

  const indegree = new Map<string, number>();
  for (const id of nodeIds) indegree.set(id, 0);
  for (const edge of edges) {
    if (edge.from !== edge.to && idSet.has(edge.to)) {
      indegree.set(edge.to, (indegree.get(edge.to) ?? 0) + 1);
    }
  }
  const sortedSeeds = [...nodeIds].sort((a, b) => (indegree.get(a) ?? 0) - (indegree.get(b) ?? 0));
  for (const id of sortedSeeds) {
    if ((state.get(id) ?? 0) === 0) dfs(id);
  }

  const dagParents = new Map<string, string[]>();
  const dagChildren = new Map<string, string[]>();
  const dagIndegree = new Map<string, number>();
  for (const id of nodeIds) {
    dagParents.set(id, []);
    dagChildren.set(id, []);
    dagIndegree.set(id, 0);
  }
  for (const edge of edges) {
    if (edge.from === edge.to || !idSet.has(edge.from) || !idSet.has(edge.to)) continue;
    const isBack = backEdgePairs.has(`${edge.from}->${edge.to}`);
    const u = isBack ? edge.to : edge.from;
    const v = isBack ? edge.from : edge.to;
    dagChildren.get(u)?.push(v);
    dagParents.get(v)?.push(u);
    dagIndegree.set(v, (dagIndegree.get(v) ?? 0) + 1);
  }

  const rank = new Map<string, number>();
  const queue: string[] = [];
  for (const id of nodeIds) {
    if ((dagIndegree.get(id) ?? 0) === 0) {
      rank.set(id, 0);
      queue.push(id);
    }
  }
  let head = 0;
  while (head < queue.length) {
    const u = queue[head++];
    if (!u) continue;
    const nextRank = (rank.get(u) ?? 0) + 1;
    for (const v of dagChildren.get(u) ?? []) {
      if (nextRank > (rank.get(v) ?? 0)) rank.set(v, nextRank);
      const rem = (dagIndegree.get(v) ?? 1) - 1;
      dagIndegree.set(v, rem);
      if (rem === 0) queue.push(v);
    }
  }
  for (const id of nodeIds) {
    if (!rank.has(id)) rank.set(id, 0);
  }

  const maxRank = Math.max(0, ...Array.from(rank.values()));
  const layers: string[][] = Array.from({ length: maxRank + 1 }, () => []);
  for (const id of nodeIds) {
    const layer = layers[rank.get(id) ?? 0];
    if (layer) layer.push(id);
  }
  const nonEmptyLayers = layers.filter(layer => layer.length > 0);
  nonEmptyLayers.forEach((layer, idx) => {
    for (const id of layer) rank.set(id, idx);
  });

  const orderIndex = new Map<string, number>();
  const refreshOrder = () => {
    for (const layer of nonEmptyLayers) {
      layer.forEach((id, idx) => orderIndex.set(id, idx));
    }
  };
  refreshOrder();

  for (let sweep = 0; sweep < 3; sweep++) {
    for (let r = 1; r < nonEmptyLayers.length; r++) {
      const layer = nonEmptyLayers[r];
      if (!layer) continue;
      layer.sort((a, b) => {
        const pa = (dagParents.get(a) ?? []).filter(p => (rank.get(p) ?? 0) < r);
        const pb = (dagParents.get(b) ?? []).filter(p => (rank.get(p) ?? 0) < r);
        const ba = pa.length ? pa.reduce((s, p) => s + (orderIndex.get(p) ?? 0), 0) / pa.length : (orderIndex.get(a) ?? 0);
        const bb = pb.length ? pb.reduce((s, p) => s + (orderIndex.get(p) ?? 0), 0) / pb.length : (orderIndex.get(b) ?? 0);
        return ba - bb;
      });
      refreshOrder();
    }
    for (let r = nonEmptyLayers.length - 2; r >= 0; r--) {
      const layer = nonEmptyLayers[r];
      if (!layer) continue;
      layer.sort((a, b) => {
        const ca = (dagChildren.get(a) ?? []).filter(c => (rank.get(c) ?? 0) > r);
        const cb = (dagChildren.get(b) ?? []).filter(c => (rank.get(c) ?? 0) > r);
        const ba = ca.length ? ca.reduce((s, c) => s + (orderIndex.get(c) ?? 0), 0) / ca.length : (orderIndex.get(a) ?? 0);
        const bb = cb.length ? cb.reduce((s, c) => s + (orderIndex.get(c) ?? 0), 0) / cb.length : (orderIndex.get(b) ?? 0);
        return ba - bb;
      });
      refreshOrder();
    }
  }

  const fallbackMeasure = { lines: [""], width: 88, height: 40 };
  const measured = new Map<string, { lines: string[]; width: number; height: number }>();
  for (const node of nodes) {
    if (node.shape === "start" || node.shape === "end") {
      measured.set(node.id, { lines: [], width: 28, height: 28 });
      continue;
    }
    const lines = splitLabelLines(node.label);
    const maxLineWidth = Math.max(...lines.map(line => estimateTextWidth(line, 12)));
    const baseWidth = Math.max(88, maxLineWidth + 32);
    const baseHeight = Math.max(40, lines.length * 18 + 20);
    const width = node.shape === "diamond" ? Math.round(baseWidth * 1.42) : node.shape === "subroutine" ? baseWidth + 14 : baseWidth;
    const height = node.shape === "diamond" ? Math.round(baseHeight * 1.45) : baseHeight;
    measured.set(node.id, { lines, width, height });
  }

  const isHorizontal = direction === "LR" || direction === "RL";
  const isReversed = direction === "BT" || direction === "RL";
  const orderedLayers = isReversed ? [...nonEmptyLayers].reverse() : nonEmptyLayers;

  const padX = 36;
  const padY = 36;
  const rankGap = isHorizontal ? 96 : 74;
  const siblingGap = isHorizontal ? 34 : 38;

  const positionedMap = new Map<string, PositionedNode>();
  let totalWidth: number;
  let totalHeight: number;

  if (!isHorizontal) {
    const layerWidths = orderedLayers.map(layer =>
      layer.reduce((sum, id, idx) => sum + (measured.get(id) ?? fallbackMeasure).width + (idx > 0 ? siblingGap : 0), 0));
    const maxLayerWidth = Math.max(160, ...layerWidths);
    totalWidth = maxLayerWidth + padX * 2;

    let cursorY = padY;
    orderedLayers.forEach((layer, layerIdx) => {
      const layerHeight = Math.max(...layer.map(id => (measured.get(id) ?? fallbackMeasure).height));
      const rowWidth = layerWidths[layerIdx] ?? 0;
      let cursorX = padX + (maxLayerWidth - rowWidth) / 2;

      for (const id of layer) {
        const node = nodeMap.get(id);
        if (!node) continue;
        const m = measured.get(id) ?? fallbackMeasure;
        positionedMap.set(id, {
          ...node,
          lines: m.lines,
          x: Math.round(cursorX),
          y: Math.round(cursorY + (layerHeight - m.height) / 2),
          width: m.width,
          height: m.height,
          rank: rank.get(id) ?? 0,
        });
        cursorX += m.width + siblingGap;
      }
      cursorY += layerHeight + (layerIdx < orderedLayers.length - 1 ? rankGap : 0);
    });
    totalHeight = cursorY + padY;
  } else {
    const layerHeights = orderedLayers.map(layer =>
      layer.reduce((sum, id, idx) => sum + (measured.get(id) ?? fallbackMeasure).height + (idx > 0 ? siblingGap : 0), 0));
    const maxLayerHeight = Math.max(120, ...layerHeights);
    totalHeight = maxLayerHeight + padY * 2;

    let cursorX = padX;
    orderedLayers.forEach((layer, layerIdx) => {
      const colWidth = Math.max(...layer.map(id => (measured.get(id) ?? fallbackMeasure).width));
      const colHeight = layerHeights[layerIdx] ?? 0;
      let cursorY = padY + (maxLayerHeight - colHeight) / 2;

      for (const id of layer) {
        const node = nodeMap.get(id);
        if (!node) continue;
        const m = measured.get(id) ?? fallbackMeasure;
        positionedMap.set(id, {
          ...node,
          lines: m.lines,
          x: Math.round(cursorX + (colWidth - m.width) / 2),
          y: Math.round(cursorY),
          width: m.width,
          height: m.height,
          rank: rank.get(id) ?? 0,
        });
        cursorY += m.height + siblingGap;
      }
      cursorX += colWidth + (layerIdx < orderedLayers.length - 1 ? rankGap : 0);
    });
    totalWidth = cursorX + padX;
  }

  const positionedSubgraphs: PositionedSubgraph[] = [];
  for (const sg of subgraphs) {
    const members = sg.nodeIds
      .map(id => positionedMap.get(id))
      .filter((n): n is PositionedNode => Boolean(n));
    if (members.length === 0) continue;
    const minX = Math.min(...members.map(m => m.x)) - 18;
    const minY = Math.min(...members.map(m => m.y)) - 32;
    const maxX = Math.max(...members.map(m => m.x + m.width)) + 18;
    const maxY = Math.max(...members.map(m => m.y + m.height)) + 16;
    positionedSubgraphs.push({
      id: sg.id,
      title: sg.title,
      x: minX,
      y: minY,
      width: Math.max(110, maxX - minX),
      height: Math.max(64, maxY - minY),
    });
  }

  const minAllX = Math.min(12, ...positionedSubgraphs.map(s => s.x));
  const minAllY = Math.min(12, ...positionedSubgraphs.map(s => s.y));
  const shiftX = minAllX < 12 ? 12 - minAllX : 0;
  const shiftY = minAllY < 12 ? 12 - minAllY : 0;
  if (shiftX > 0 || shiftY > 0) {
    for (const node of positionedMap.values()) {
      node.x += shiftX;
      node.y += shiftY;
    }
    for (const sg of positionedSubgraphs) {
      sg.x += shiftX;
      sg.y += shiftY;
    }
    totalWidth += shiftX;
    totalHeight += shiftY;
  }
  for (const sg of positionedSubgraphs) {
    totalWidth = Math.max(totalWidth, sg.x + sg.width + 20);
    totalHeight = Math.max(totalHeight, sg.y + sg.height + 20);
  }

  const pairCounter = new Map<string, number>();
  const positionedEdges: PositionedEdge[] = [];

  for (const edge of edges) {
    const src = positionedMap.get(edge.from);
    const dst = positionedMap.get(edge.to);
    if (!src || !dst) continue;

    if (src.id === dst.id) {
      const sx = src.x + src.width;
      const sy = src.y + src.height * 0.35;
      const ex = src.x + src.width;
      const ey = src.y + src.height * 0.7;
      const loopW = 36;
      const path = `M ${sx} ${sy} C ${sx + loopW} ${sy - 18}, ${ex + loopW} ${ey + 18}, ${ex} ${ey}`;
      totalWidth = Math.max(totalWidth, sx + loopW + 32);
      positionedEdges.push({
        ...edge,
        path,
        labelX: sx + loopW + 4,
        labelY: (sy + ey) / 2,
      });
      continue;
    }

    const pairKey = [src.id, dst.id].sort().join("::");
    const idx = pairCounter.get(pairKey) ?? 0;
    pairCounter.set(pairKey, idx + 1);
    const offset = idx === 0 ? 0 : (idx % 2 === 1 ? 1 : -1) * Math.ceil(idx / 2) * 22;
    const isBack = backEdgePairs.has(`${edge.from}->${edge.to}`);

    const srcCx = src.x + src.width / 2;
    const srcCy = src.y + src.height / 2;
    const dstCx = dst.x + dst.width / 2;
    const dstCy = dst.y + dst.height / 2;

    let sx: number;
    let sy: number;
    let ex: number;
    let ey: number;
    let c1x: number;
    let c1y: number;
    let c2x: number;
    let c2y: number;

    if (!isHorizontal) {
      const goingDown = dstCy >= srcCy;
      if (isBack) {
        sx = src.x + src.width;
        sy = srcCy;
        ex = dst.x + dst.width;
        ey = dstCy;
        const arcOut = Math.max(src.x + src.width, dst.x + dst.width) + 44 + Math.abs(offset);
        c1x = arcOut;
        c1y = sy;
        c2x = arcOut;
        c2y = ey;
        totalWidth = Math.max(totalWidth, arcOut + 36);
      } else if (Math.abs(dstCy - srcCy) < 12) {
        const goingRight = dstCx >= srcCx;
        sx = goingRight ? src.x + src.width : src.x;
        sy = srcCy + offset;
        ex = goingRight ? dst.x : dst.x + dst.width;
        ey = dstCy + offset;
        const midX = (sx + ex) / 2;
        c1x = midX;
        c1y = sy - 18;
        c2x = midX;
        c2y = ey - 18;
      } else {
        sx = srcCx + offset * 0.4;
        sy = goingDown ? src.y + src.height : src.y;
        ex = dstCx + offset * 0.4;
        ey = goingDown ? dst.y : dst.y + dst.height;
        const dy = Math.max(28, Math.abs(ey - sy) * 0.48);
        c1x = sx + offset;
        c1y = goingDown ? sy + dy : sy - dy;
        c2x = ex + offset;
        c2y = goingDown ? ey - dy : ey + dy;
      }
    } else {
      const goingRight = dstCx >= srcCx;
      if (isBack) {
        sx = srcCx;
        sy = src.y + src.height;
        ex = dstCx;
        ey = dst.y + dst.height;
        const arcDown = Math.max(src.y + src.height, dst.y + dst.height) + 42 + Math.abs(offset);
        c1x = sx;
        c1y = arcDown;
        c2x = ex;
        c2y = arcDown;
        totalHeight = Math.max(totalHeight, arcDown + 34);
      } else if (Math.abs(dstCx - srcCx) < 12) {
        const goingDown = dstCy >= srcCy;
        sx = srcCx + offset;
        sy = goingDown ? src.y + src.height : src.y;
        ex = dstCx + offset;
        ey = goingDown ? dst.y : dst.y + dst.height;
        const midY = (sy + ey) / 2;
        c1x = sx;
        c1y = midY;
        c2x = ex;
        c2y = midY;
      } else {
        sx = goingRight ? src.x + src.width : src.x;
        sy = srcCy + offset * 0.4;
        ex = goingRight ? dst.x : dst.x + dst.width;
        ey = dstCy + offset * 0.4;
        const dx = Math.max(28, Math.abs(ex - sx) * 0.48);
        c1x = goingRight ? sx + dx : sx - dx;
        c1y = sy + offset;
        c2x = goingRight ? ex - dx : ex + dx;
        c2y = ey + offset;
      }
    }

    const path = `M ${Math.round(sx)} ${Math.round(sy)} C ${Math.round(c1x)} ${Math.round(c1y)}, ${Math.round(c2x)} ${Math.round(c2y)}, ${Math.round(ex)} ${Math.round(ey)}`;
    const labelX = Math.round(0.125 * sx + 0.375 * c1x + 0.375 * c2x + 0.125 * ex);
    const labelY = Math.round(0.125 * sy + 0.375 * c1y + 0.375 * c2y + 0.125 * ey);

    positionedEdges.push({
      ...edge,
      path,
      labelX,
      labelY,
      isBackEdge: isBack,
    });
  }

  return {
    kind: "flow",
    width: Math.ceil(totalWidth),
    height: Math.ceil(totalHeight),
    nodes: Array.from(positionedMap.values()),
    edges: positionedEdges,
    subgraphs: positionedSubgraphs,
  };
}

function parseFlowchart(lines: string[]): ParsedDiagram {
  const firstLine = lines[0] ?? "";
  const header = /^(?:flowchart|graph)(?:\s+(TD|TB|BT|LR|RL))?\s*;?$/i.exec(firstLine);
  if (!header) return { ok: false, reason: "unsupported" };
  let direction: Direction = (header[1]?.toUpperCase() as Direction | undefined) ?? "TD";

  const nodeMap = new Map<string, FlowNode>();
  const edges: FlowEdge[] = [];
  const subgraphs: FlowSubgraph[] = [];
  const subgraphStack: FlowSubgraph[] = [];

  const registerNode = (token: NodeToken): boolean => {
    const existing = nodeMap.get(token.id);
    const activeSubgraph = subgraphStack[subgraphStack.length - 1];
    if (!existing) {
      if (nodeMap.size >= MAX_DIAGRAM_NODES) return false;
      nodeMap.set(token.id, {
        id: token.id,
        label: token.label ?? token.id,
        shape: token.shape ?? "rect",
        subgraphId: activeSubgraph?.id,
      });
    } else {
      if (token.label !== undefined) existing.label = token.label;
      if (token.shape !== undefined) existing.shape = token.shape;
      if (!existing.subgraphId && activeSubgraph) existing.subgraphId = activeSubgraph.id;
    }
    if (activeSubgraph && !activeSubgraph.nodeIds.includes(token.id)) {
      activeSubgraph.nodeIds.push(token.id);
    }
    return true;
  };

  for (const rawLine of lines.slice(1)) {
    const subStatements = splitSemicolonsOutsideQuotes(rawLine);
    for (const stmt of subStatements) {
      // Explicitly strip/ignore click, style, classDef, class, linkStyle directives (including javascript: click hrefs).
      if (/^(?:click|classDef|class|style|linkStyle)\b/i.test(stmt)) continue;

      const dirMatch = /^direction\s+(TD|TB|BT|LR|RL)$/i.exec(stmt);
      if (dirMatch?.[1]) {
        if (subgraphStack.length === 0) direction = dirMatch[1].toUpperCase() as Direction;
        continue;
      }

      if (/^end$/i.test(stmt)) {
        subgraphStack.pop();
        continue;
      }

      const sgMatch = /^subgraph\s+(.+)$/i.exec(stmt);
      if (sgMatch?.[1]) {
        const rawRest = sgMatch[1].trim();
        const bracketTitle = /^([A-Za-z0-9_.-]+)\s*\[(.+)\]$/.exec(rawRest);
        const id = bracketTitle?.[1] ?? `sg_${subgraphs.length + 1}`;
        const title = unwrapQuotes(bracketTitle?.[2] ?? rawRest);
        const sg: FlowSubgraph = { id, title, nodeIds: [] };
        subgraphs.push(sg);
        subgraphStack.push(sg);
        continue;
      }

      const chain = splitFlowChain(stmt);
      if (!chain) continue;

      if (chain.hops.length === 0) {
        const single = parseNodeToken(stmt);
        if (single && !registerNode(single)) {
          return { ok: false, reason: "oversized" };
        }
        continue;
      }

      const resolvedGroups: string[][] = [];
      for (const groupStr of chain.groups) {
        const members = splitAmpersandGroup(groupStr);
        const ids: string[] = [];
        for (const member of members) {
          const parsed = parseNodeToken(member);
          if (!parsed) return { ok: false, reason: "unsupported" };
          if (!registerNode(parsed)) return { ok: false, reason: "oversized" };
          ids.push(parsed.id);
        }
        resolvedGroups.push(ids);
      }

      for (let h = 0; h < chain.hops.length; h++) {
        const hop = chain.hops[h];
        const leftGroup = resolvedGroups[h];
        const rightGroup = resolvedGroups[h + 1];
        if (!hop || !leftGroup || !rightGroup) continue;
        for (const u of leftGroup) {
          for (const v of rightGroup) {
            edges.push({
              from: u,
              to: v,
              label: hop.label,
              style: hop.style,
              directed: hop.directed,
              bidirectional: hop.bidirectional,
            });
          }
        }
      }
    }
  }

  if (nodeMap.size === 0) return { ok: false, reason: "unsupported" };
  return { ok: true, diagram: layoutFlowGraph(direction, nodeMap, edges, subgraphs) };
}

function parseStateDiagram(lines: string[]): ParsedDiagram {
  const firstLine = lines[0] ?? "";
  if (!/^stateDiagram(?:-v2)?\b/i.test(firstLine)) return { ok: false, reason: "unsupported" };

  let direction: Direction = "TD";
  const nodeMap = new Map<string, FlowNode>();
  const edges: FlowEdge[] = [];
  const subgraphs: FlowSubgraph[] = [];
  const subgraphStack: FlowSubgraph[] = [];
  let startCount = 0;
  let endCount = 0;
  let skippingNote = false;

  const ensureState = (rawId: string, label?: string, shape: NodeShape = "round"): string | null => {
    const cleanId = unwrapQuotes(rawId);
    const activeSg = subgraphStack[subgraphStack.length - 1];
    const existing = nodeMap.get(cleanId);
    if (!existing) {
      if (nodeMap.size >= MAX_DIAGRAM_NODES) return null;
      nodeMap.set(cleanId, {
        id: cleanId,
        label: label ?? cleanId,
        shape,
        subgraphId: activeSg?.id,
      });
    } else {
      if (label) existing.label = label;
      if (shape !== "round") existing.shape = shape;
      if (!existing.subgraphId && activeSg) existing.subgraphId = activeSg.id;
    }
    if (activeSg && !activeSg.nodeIds.includes(cleanId)) {
      activeSg.nodeIds.push(cleanId);
    }
    return cleanId;
  };

  for (const line of lines.slice(1)) {
    if (skippingNote) {
      if (/^end\s+note$/i.test(line)) skippingNote = false;
      continue;
    }
    if (/^note\s+(?:left|right)\s+of\b/i.test(line)) {
      if (!line.includes(":")) skippingNote = true;
      continue;
    }
    if (/^(?:click|classDef|class|style)\b/i.test(line)) continue;

    const dirMatch = /^direction\s+(TD|TB|BT|LR|RL)$/i.exec(line);
    if (dirMatch?.[1]) {
      if (subgraphStack.length === 0) direction = dirMatch[1].toUpperCase() as Direction;
      continue;
    }

    if (line === "}") {
      subgraphStack.pop();
      continue;
    }

    const compositeMatch = /^state\s+(?:"([^"]+)"|([A-Za-z0-9_.-]+))(?:\s+as\s+([A-Za-z0-9_.-]+))?\s*\{\s*$/i.exec(line);
    if (compositeMatch) {
      const title = compositeMatch[1] ?? compositeMatch[2] ?? "State";
      const id = compositeMatch[3] ?? compositeMatch[2] ?? `state_sg_${subgraphs.length + 1}`;
      const sg: FlowSubgraph = { id, title, nodeIds: [] };
      subgraphs.push(sg);
      subgraphStack.push(sg);
      continue;
    }

    const choiceMatch = /^state\s+([A-Za-z0-9_.-]+)\s+<<(choice|fork|join)>>$/i.exec(line);
    if (choiceMatch?.[1] && choiceMatch[2]) {
      const shape: NodeShape = choiceMatch[2].toLowerCase() === "choice" ? "diamond" : "stadium";
      if (!ensureState(choiceMatch[1], choiceMatch[1], shape)) {
        return { ok: false, reason: "oversized" };
      }
      continue;
    }

    const aliasMatch = /^state\s+"([^"]+)"\s+as\s+([A-Za-z0-9_.-]+)$/i.exec(line);
    if (aliasMatch?.[1] && aliasMatch[2]) {
      if (!ensureState(aliasMatch[2], aliasMatch[1], "round")) {
        return { ok: false, reason: "oversized" };
      }
      continue;
    }

    const transMatch = /^(\[\*\]|"[^"]+"|[A-Za-z0-9_.\-\u00A0-\uFFFF]+)\s*-->\s*(\[\*\]|"[^"]+"|[A-Za-z0-9_.\-\u00A0-\uFFFF]+)(?:\s*:\s*(.*))?$/u.exec(line);
    if (transMatch?.[1] && transMatch[2]) {
      const rawFrom = transMatch[1];
      const rawTo = transMatch[2];
      const rawLabel = transMatch[3];
      let fromId: string | null;
      let toId: string | null;

      if (rawFrom === "[*]") {
        const sid = `__start_${subgraphStack.length}_${++startCount}`;
        fromId = ensureState(sid, "", "start");
      } else {
        fromId = ensureState(rawFrom);
      }

      if (rawTo === "[*]") {
        const eid = `__end_${subgraphStack.length}_${++endCount}`;
        toId = ensureState(eid, "", "end");
      } else {
        toId = ensureState(rawTo);
      }

      if (!fromId || !toId) return { ok: false, reason: "oversized" };
      edges.push({
        from: fromId,
        to: toId,
        label: rawLabel?.trim() ? unwrapQuotes(rawLabel.trim()) : undefined,
        style: "solid",
        directed: true,
      });
      continue;
    }

    const descMatch = /^([A-Za-z0-9_.\-\u00A0-\uFFFF]+)\s*:\s*(.+)$/u.exec(line);
    if (descMatch?.[1] && descMatch[2]) {
      if (!ensureState(descMatch[1], descMatch[2].trim(), "round")) {
        return { ok: false, reason: "oversized" };
      }
    }
  }

  if (nodeMap.size === 0) return { ok: false, reason: "unsupported" };
  return { ok: true, diagram: layoutFlowGraph(direction, nodeMap, edges, subgraphs) };
}

function parseSequenceDiagram(lines: string[]): ParsedDiagram {
  const firstLine = lines[0] ?? "";
  if (!/^sequenceDiagram\b/i.test(firstLine)) return { ok: false, reason: "unsupported" };

  const participantMap = new Map<string, SequenceParticipant>();
  const steps: SequenceStep[] = [];
  const blocks: SequenceBlock[] = [];
  const openBlocks: SequenceBlock[] = [];
  let autonumber = false;
  let msgNumber = 0;

  const ensureParticipant = (rawId: string, label?: string, isActor = false): string | null => {
    const id = unwrapQuotes(rawId.trim());
    if (!id) return null;
    const existing = participantMap.get(id);
    if (!existing) {
      if (participantMap.size + steps.length >= MAX_DIAGRAM_NODES) return null;
      participantMap.set(id, {
        id,
        label: label ? unwrapQuotes(label.trim()) : id,
        isActor,
      });
    } else {
      if (label) existing.label = unwrapQuotes(label.trim());
      if (isActor) existing.isActor = true;
    }
    return id;
  };

  for (const line of lines.slice(1)) {
    if (/^autonumber\b/i.test(line)) {
      autonumber = true;
      continue;
    }
    if (/^(?:activate|deactivate|links|link|click)\b/i.test(line)) continue;

    const partMatch = /^(participant|actor)\s+("[^"]+"|[^\s]+)(?:\s+as\s+(.+))?$/i.exec(line);
    if (partMatch?.[1] && partMatch[2]) {
      const isActor = partMatch[1].toLowerCase() === "actor";
      if (!ensureParticipant(partMatch[2], partMatch[3], isActor)) {
        return { ok: false, reason: "oversized" };
      }
      continue;
    }

    const blockStart = /^(alt|loop|opt|par|critical|break|rect)\b(.*)$/i.exec(line);
    if (blockStart?.[1]) {
      openBlocks.push({
        kindLabel: blockStart[1].toUpperCase(),
        title: (blockStart[2] ?? "").trim(),
        startStep: steps.length,
        endStep: steps.length,
        branches: [],
      });
      continue;
    }

    const branchMatch = /^(else|and)\b(.*)$/i.exec(line);
    if (branchMatch) {
      const current = openBlocks[openBlocks.length - 1];
      if (current) {
        current.branches.push({ step: steps.length, title: (branchMatch[2] ?? "").trim() });
      }
      continue;
    }

    if (/^end$/i.test(line)) {
      const closed = openBlocks.pop();
      if (closed) {
        closed.endStep = Math.max(closed.startStep, steps.length - 1);
        if (steps.length > closed.startStep) blocks.push(closed);
      }
      continue;
    }

    const noteMatch = /^Note\s+(left of|right of|over)\s+([^:]+):\s*(.*)$/i.exec(line);
    if (noteMatch?.[1] && noteMatch[2]) {
      if (participantMap.size + steps.length >= MAX_DIAGRAM_NODES) {
        return { ok: false, reason: "oversized" };
      }
      const mode = noteMatch[1].toLowerCase();
      const actorTokens = noteMatch[2].split(",").map(s => s.trim()).filter(Boolean);
      const first = ensureParticipant(actorTokens[0] ?? "");
      if (!first) continue;
      const second = actorTokens[1] ? ensureParticipant(actorTokens[1]) : null;
      steps.push({
        kind: "note",
        placement: mode === "left of" ? "left" : mode === "right of" ? "right" : "over",
        actors: second ? [first, second] : [first],
        text: decodeEntities((noteMatch[3] ?? "").trim()),
      });
      continue;
    }

    const msgMatch = /^("[^"]+"|[A-Za-z0-9_.\-\u00A0-\uFFFF]+?)\s*(-->>|->>|-->|->|--x|-x|--\)|-\))[+-]?\s*("[^"]+"|[A-Za-z0-9_.\-\u00A0-\uFFFF]+)(?:\s*:\s*(.*))?$/u.exec(line);
    if (msgMatch?.[1] && msgMatch[2] && msgMatch[3]) {
      if (participantMap.size + steps.length >= MAX_DIAGRAM_NODES) {
        return { ok: false, reason: "oversized" };
      }
      const from = ensureParticipant(msgMatch[1]);
      const arrow = msgMatch[2];
      const to = ensureParticipant(msgMatch[3]);
      if (!from || !to) return { ok: false, reason: "oversized" };
      msgNumber++;
      const rawText = decodeEntities((msgMatch[4] ?? "").trim());
      steps.push({
        kind: "message",
        from,
        to,
        text: autonumber ? `${msgNumber}. ${rawText}` : rawText,
        dashed: arrow.startsWith("--"),
        openHead: arrow === "->" || arrow === "-->" || arrow.endsWith(")"),
      });
    }
  }

  while (openBlocks.length > 0) {
    const closed = openBlocks.pop();
    if (!closed) break;
    closed.endStep = Math.max(closed.startStep, steps.length - 1);
    if (steps.length > closed.startStep) blocks.push(closed);
  }

  if (participantMap.size === 0) return { ok: false, reason: "unsupported" };

  const participants = Array.from(participantMap.values());
  const pIndex = new Map<string, number>();
  participants.forEach((p, idx) => pIndex.set(p.id, idx));

  const boxWidths = participants.map(p => Math.max(96, estimateTextWidth(p.label, 12) + 32));
  const gaps = participants.map((_, idx) =>
    idx < participants.length - 1
      ? Math.max(136, ((boxWidths[idx] ?? 96) + (boxWidths[idx + 1] ?? 96)) / 2 + 44)
      : 0);

  for (const step of steps) {
    if (step.kind === "message" && step.from !== step.to) {
      const i1 = pIndex.get(step.from) ?? 0;
      const i2 = pIndex.get(step.to) ?? 0;
      const lo = Math.min(i1, i2);
      const hi = Math.max(i1, i2);
      const needed = estimateTextWidth(step.text, 11) + 48;
      const spanCount = Math.max(1, hi - lo);
      const perSpan = Math.ceil(needed / spanCount);
      for (let k = lo; k < hi; k++) {
        gaps[k] = Math.max(gaps[k] ?? 0, perSpan);
      }
    }
  }

  let cursorCx = 36 + (boxWidths[0] ?? 96) / 2 + 44;
  const laidOutParticipants = participants.map((p, idx) => {
    const item = { ...p, cx: Math.round(cursorCx), boxWidth: boxWidths[idx] ?? 96 };
    cursorCx += gaps[idx] ?? 0;
    return item;
  });

  const headerTop = 20;
  const headerHeight = 42;
  const lifelineTop = headerTop + headerHeight;
  let currentY = lifelineTop + 34;

  const laidOutSteps = steps.map((step, idx) => {
    const startsBlock = blocks.some(b => b.startStep === idx);
    const hasBranch = blocks.some(b => b.branches.some(br => br.step === idx));
    if (startsBlock) currentY += 22;
    if (hasBranch) currentY += 18;
    const stepY = currentY;
    currentY += step.kind === "message" && step.from === step.to ? 58 : 48;
    return { y: stepY, item: step };
  });

  const lifelineBottom = Math.max(lifelineTop + 60, currentY + 12);
  const footerHeight = headerHeight + 20;
  const lastParticipant = laidOutParticipants[laidOutParticipants.length - 1];
  const hasSelfLoopOnLast = lastParticipant
    ? steps.some(s => s.kind === "message" && s.from === lastParticipant.id && s.to === lastParticipant.id)
    : false;
  const rightMargin = hasSelfLoopOnLast ? 140 : 64;
  const totalWidth = lastParticipant
    ? Math.ceil(lastParticipant.cx + lastParticipant.boxWidth / 2 + rightMargin)
    : 280;
  const totalHeight = Math.ceil(lifelineBottom + footerHeight);

  return {
    ok: true,
    diagram: {
      kind: "sequence",
      width: totalWidth,
      height: totalHeight,
      participants: laidOutParticipants,
      steps: laidOutSteps,
      blocks,
      lifelineTop,
      lifelineBottom,
    },
  };
}

function parsePieDiagram(lines: string[]): ParsedDiagram {
  const firstLine = lines[0] ?? "";
  const headerMatch = /^pie\b(.*)$/i.exec(firstLine);
  if (!headerMatch) return { ok: false, reason: "unsupported" };

  let rest = (headerMatch[1] ?? "").trim();
  let showData = false;
  let title: string | undefined;

  if (/^showData\b/i.test(rest)) {
    showData = true;
    rest = rest.replace(/^showData\b/i, "").trim();
  }
  const inlineTitle = /^title\s+(.+)$/i.exec(rest);
  if (inlineTitle?.[1]) {
    title = unwrapQuotes(inlineTitle[1]);
  }

  const rawSlices: Array<{ label: string; value: number }> = [];
  for (const line of lines.slice(1)) {
    if (/^showData$/i.test(line)) {
      showData = true;
      continue;
    }
    const titleMatch = /^title\s+(.+)$/i.exec(line);
    if (titleMatch?.[1]) {
      title = unwrapQuotes(titleMatch[1]);
      continue;
    }
    const sliceMatch = /^(?:"([^"]+)"|'([^']+)')\s*:\s*([+-]?\d+(?:\.\d+)?)$/.exec(line);
    if (sliceMatch?.[3]) {
      const label = decodeEntities(sliceMatch[1] ?? sliceMatch[2] ?? "");
      const value = Number(sliceMatch[3]);
      if (Number.isFinite(value) && value > 0) {
        if (rawSlices.length >= MAX_DIAGRAM_NODES) {
          return { ok: false, reason: "oversized" };
        }
        rawSlices.push({ label, value });
      }
    }
  }

  if (rawSlices.length === 0) return { ok: false, reason: "unsupported" };
  const total = rawSlices.reduce((sum, item) => sum + item.value, 0);
  if (total <= 0) return { ok: false, reason: "unsupported" };

  const slices: PieSlice[] = rawSlices.map((item, idx) => ({
    label: item.label,
    value: item.value,
    percentage: (item.value / total) * 100,
    color: PIE_COLORS[idx % PIE_COLORS.length] ?? "#3b82f6",
  }));

  const maxLegendText = Math.max(
    120,
    ...slices.map(s =>
      estimateTextWidth(`${s.label} (${s.percentage.toFixed(1)}%)`, 12) + (showData ? 44 : 16)),
  );
  const titleHeight = title ? 34 : 12;
  const radius = 84;
  const chartHeight = Math.max(radius * 2 + 32, slices.length * 26 + 24);
  const width = 44 + radius * 2 + 36 + maxLegendText + 32;
  const height = titleHeight + chartHeight + 16;

  return {
    ok: true,
    diagram: {
      kind: "pie",
      width,
      height,
      title,
      showData,
      slices,
    },
  };
}

export function parseMermaidDiagram(source: string): ParsedDiagram {
  if (source.length > MAX_SOURCE_CHARS) {
    return { ok: false, reason: "oversized" };
  }
  const lines = stripCommentsAndDirectives(source);
  const head = lines[0];
  if (!head) {
    return { ok: false, reason: "unsupported" };
  }
  if (/^(?:flowchart|graph)\b/i.test(head)) return parseFlowchart(lines);
  if (/^sequenceDiagram\b/i.test(head)) return parseSequenceDiagram(lines);
  if (/^stateDiagram(?:-v2)?\b/i.test(head)) return parseStateDiagram(lines);
  if (/^pie\b/i.test(head)) return parsePieDiagram(lines);
  return { ok: false, reason: "unsupported" };
}

function renderFlowNodeShape(node: PositionedNode): ReactNode {
  const { x, y, width, height, shape } = node;
  const cx = x + width / 2;
  const cy = y + height / 2;

  if (shape === "start") {
    return <circle cx={cx} cy={cy} r={10} className="fill-ink stroke-ink" strokeWidth={1.5} />;
  }
  if (shape === "end") {
    return (
      <g>
        <circle cx={cx} cy={cy} r={12} className="fill-surface stroke-ink" strokeWidth={1.75} />
        <circle cx={cx} cy={cy} r={6} className="fill-ink" />
      </g>
    );
  }
  if (shape === "diamond") {
    const points = `${cx},${y} ${x + width},${cy} ${cx},${y + height} ${x},${cy}`;
    return <polygon points={points} className="fill-surface stroke-border-strong" strokeWidth={1.5} />;
  }
  if (shape === "stadium") {
    return (
      <rect
        x={x}
        y={y}
        width={width}
        height={height}
        rx={Math.round(height / 2)}
        className="fill-surface stroke-border-strong"
        strokeWidth={1.5}
      />
    );
  }
  if (shape === "subroutine") {
    return (
      <g>
        <rect x={x} y={y} width={width} height={height} rx={5} className="fill-surface stroke-border-strong" strokeWidth={1.5} />
        <line x1={x + 8} y1={y} x2={x + 8} y2={y + height} className="stroke-border-strong" strokeWidth={1.25} />
        <line x1={x + width - 8} y1={y} x2={x + width - 8} y2={y + height} className="stroke-border-strong" strokeWidth={1.25} />
      </g>
    );
  }
  if (shape === "round") {
    return <rect x={x} y={y} width={width} height={height} rx={12} className="fill-surface stroke-border-strong" strokeWidth={1.5} />;
  }
  return <rect x={x} y={y} width={width} height={height} rx={6} className="fill-surface stroke-border-strong" strokeWidth={1.5} />;
}

function FlowSvg({ layout, zoom, markerPrefix }: { layout: FlowLayout; zoom: number; markerPrefix: string }) {
  const arrowEndId = `${markerPrefix}-arrow-end`;
  const arrowStartId = `${markerPrefix}-arrow-start`;

  return (
    <svg
      role="img"
      aria-label={t("richMediaMermaidTitle")}
      width={Math.round(layout.width * zoom)}
      height={Math.round(layout.height * zoom)}
      viewBox={`0 0 ${layout.width} ${layout.height}`}
      className="block max-w-none select-none text-ink"
    >
      <defs>
        <marker id={arrowEndId} viewBox="0 0 10 10" refX={9} refY={5} markerWidth={7} markerHeight={7} orient="auto-start-reverse">
          <path d="M 0 1.5 L 9 5 L 0 8.5 z" className="fill-muted" />
        </marker>
        <marker id={arrowStartId} viewBox="0 0 10 10" refX={1} refY={5} markerWidth={7} markerHeight={7} orient="auto">
          <path d="M 10 1.5 L 1 5 L 10 8.5 z" className="fill-muted" />
        </marker>
      </defs>

      {layout.subgraphs.map(sg => (
        <g key={sg.id} data-subgraph={sg.id}>
          <rect
            x={sg.x}
            y={sg.y}
            width={sg.width}
            height={sg.height}
            rx={8}
            strokeDasharray="5 4"
            className="fill-canvas/70 stroke-divider"
            strokeWidth={1.25}
          />
          <text x={sg.x + 12} y={sg.y + 19} className="fill-muted text-[11px] font-semibold">
            {sg.title}
          </text>
        </g>
      ))}

      {layout.edges.map((edge, idx) => {
        const strokeWidth = edge.style === "thick" ? 2.5 : 1.5;
        const dash = edge.style === "dotted" ? "5 4" : undefined;
        const labelText = edge.label;
        const pillWidth = labelText ? estimateTextWidth(labelText, 11) + 14 : 0;

        return (
          <g key={`${edge.from}-${edge.to}-${idx}`}>
            <path
              d={edge.path}
              fill="none"
              strokeWidth={strokeWidth}
              strokeDasharray={dash}
              markerEnd={edge.directed ? `url(#${arrowEndId})` : undefined}
              markerStart={edge.bidirectional ? `url(#${arrowStartId})` : undefined}
              className={edge.style === "thick" ? "stroke-action" : "stroke-muted"}
            />
            {labelText && (
              <g>
                <rect
                  x={edge.labelX - pillWidth / 2}
                  y={edge.labelY - 10}
                  width={pillWidth}
                  height={20}
                  rx={5}
                  className="fill-surface stroke-divider"
                  strokeWidth={1}
                />
                <text
                  x={edge.labelX}
                  y={edge.labelY + 4}
                  textAnchor="middle"
                  className="fill-ink text-[11px] font-medium"
                >
                  {labelText}
                </text>
              </g>
            )}
          </g>
        );
      })}

      {layout.nodes.map(node => {
        const cx = node.x + node.width / 2;
        const cy = node.y + node.height / 2;
        const lineHeight = 16;
        const firstLineY = cy - ((node.lines.length - 1) * lineHeight) / 2 + 4;

        return (
          <g key={node.id} data-node-id={node.id}>
            {renderFlowNodeShape(node)}
            {node.lines.length > 0 && (
              <text x={cx} y={firstLineY} textAnchor="middle" className="fill-ink text-[12px] font-medium">
                {node.lines.map((line, idx) => (
                  <tspan key={idx} x={cx} dy={idx === 0 ? 0 : lineHeight}>
                    {line}
                  </tspan>
                ))}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
}

function ActorCard({
  cx,
  top,
  width,
  label,
  isActor,
}: {
  cx: number;
  top: number;
  width: number;
  label: string;
  isActor: boolean;
}) {
  return (
    <g>
      <rect
        x={cx - width / 2}
        y={top}
        width={width}
        height={40}
        rx={isActor ? 20 : 6}
        className="fill-surface stroke-border-strong"
        strokeWidth={1.5}
      />
      {isActor && (
        <circle cx={cx - width / 2 + 16} cy={top + 20} r={5} className="fill-info-surface stroke-action" strokeWidth={1.25} />
      )}
      <text
        x={isActor ? cx + 6 : cx}
        y={top + 24}
        textAnchor="middle"
        className="fill-ink text-[12px] font-semibold"
      >
        {label}
      </text>
    </g>
  );
}

function SequenceSvg({ layout, zoom, markerPrefix }: { layout: SequenceLayout; zoom: number; markerPrefix: string }) {
  const filledArrowId = `${markerPrefix}-seq-filled`;
  const openArrowId = `${markerPrefix}-seq-open`;
  const participantById = new Map(layout.participants.map(p => [p.id, p]));
  const firstP = layout.participants[0];
  const lastP = layout.participants[layout.participants.length - 1];
  const minCx = firstP ? firstP.cx - firstP.boxWidth / 2 : 24;
  const maxCx = lastP ? lastP.cx + lastP.boxWidth / 2 : layout.width - 24;

  return (
    <svg
      role="img"
      aria-label={t("richMediaMermaidTitle")}
      width={Math.round(layout.width * zoom)}
      height={Math.round(layout.height * zoom)}
      viewBox={`0 0 ${layout.width} ${layout.height}`}
      className="block max-w-none select-none text-ink"
    >
      <defs>
        <marker id={filledArrowId} viewBox="0 0 10 10" refX={9} refY={5} markerWidth={7} markerHeight={7} orient="auto">
          <path d="M 0 1.5 L 9 5 L 0 8.5 z" className="fill-ink" />
        </marker>
        <marker id={openArrowId} viewBox="0 0 10 10" refX={9} refY={5} markerWidth={7} markerHeight={7} orient="auto">
          <path d="M 1 1.5 L 9 5 L 1 8.5" fill="none" className="stroke-ink" strokeWidth={1.5} />
        </marker>
      </defs>

      {layout.participants.map(p => (
        <line
          key={`lifeline-${p.id}`}
          x1={p.cx}
          y1={layout.lifelineTop}
          x2={p.cx}
          y2={layout.lifelineBottom}
          strokeDasharray="5 4"
          className="stroke-divider"
          strokeWidth={1.25}
        />
      ))}

      {layout.blocks.map((block, idx) => {
        const startStepObj = layout.steps[block.startStep];
        const endStepObj = layout.steps[block.endStep];
        if (!startStepObj || !endStepObj) return null;
        const bx = Math.max(12, minCx - 16);
        const bw = Math.min(layout.width - 24, maxCx - minCx + 32);
        const by = startStepObj.y - 28;
        const bh = endStepObj.y - by + 26;
        const tagW = Math.max(44, estimateTextWidth(block.kindLabel, 10) + 16);

        return (
          <g key={`block-${idx}`}>
            <rect
              x={bx}
              y={by}
              width={bw}
              height={bh}
              rx={4}
              strokeDasharray="4 3"
              className="fill-canvas/45 stroke-border-strong"
              strokeWidth={1.2}
            />
            <polygon
              points={`${bx},${by} ${bx + tagW},${by} ${bx + tagW},${by + 13} ${bx + tagW - 7},${by + 20} ${bx},${by + 20}`}
              className="fill-surface stroke-border-strong"
              strokeWidth={1.2}
            />
            <text x={bx + 8} y={by + 14} className="fill-ink text-[10px] font-semibold">
              {block.kindLabel}
            </text>
            {block.title && (
              <text x={bx + tagW + 8} y={by + 14} className="fill-muted text-[11px]">
                {`[${block.title}]`}
              </text>
            )}
            {block.branches.map((br, bIdx) => {
              const brStep = layout.steps[br.step];
              if (!brStep) return null;
              const lineY = brStep.y - 18;
              return (
                <g key={bIdx}>
                  <line
                    x1={bx}
                    y1={lineY}
                    x2={bx + bw}
                    y2={lineY}
                    strokeDasharray="4 4"
                    className="stroke-border-strong"
                    strokeWidth={1}
                  />
                  {br.title && (
                    <text x={bx + 10} y={lineY + 13} className="fill-muted text-[10px] font-medium">
                      {`[${br.title}]`}
                    </text>
                  )}
                </g>
              );
            })}
          </g>
        );
      })}

      {layout.steps.map(({ y, item }, idx) => {
        if (item.kind === "note") {
          const first = participantById.get(item.actors[0]);
          if (!first) return null;
          const second = item.actors[1] ? participantById.get(item.actors[1]) : undefined;
          const noteWidth = Math.max(116, estimateTextWidth(item.text, 11) + 24);
          let nx = first.cx - noteWidth / 2;
          if (item.placement === "left") nx = Math.max(8, first.cx - noteWidth - 18);
          else if (item.placement === "right") nx = first.cx + 18;
          else if (second) nx = (first.cx + second.cx) / 2 - noteWidth / 2;

          return (
            <g key={`note-${idx}`}>
              <rect
                x={nx}
                y={y - 16}
                width={noteWidth}
                height={28}
                rx={4}
                className="fill-info-surface stroke-divider"
                strokeWidth={1}
              />
              <text x={nx + noteWidth / 2} y={y + 2} textAnchor="middle" className="fill-ink text-[11px]">
                {item.text}
              </text>
            </g>
          );
        }

        const sender = participantById.get(item.from);
        const receiver = participantById.get(item.to);
        if (!sender || !receiver) return null;
        const marker = `url(#${item.openHead ? openArrowId : filledArrowId})`;

        if (sender.id === receiver.id) {
          const loopX = sender.cx + 42;
          return (
            <g key={`msg-${idx}`}>
              <path
                d={`M ${sender.cx} ${y - 6} L ${loopX} ${y - 6} L ${loopX} ${y + 16} L ${sender.cx + 3} ${y + 16}`}
                fill="none"
                strokeDasharray={item.dashed ? "5 4" : undefined}
                markerEnd={marker}
                className="stroke-ink"
                strokeWidth={1.4}
              />
              {item.text && (
                <text x={loopX + 8} y={y + 8} className="fill-ink text-[11px] font-medium">
                  {item.text}
                </text>
              )}
            </g>
          );
        }

        const goingRight = receiver.cx > sender.cx;
        const endX = goingRight ? receiver.cx - 3 : receiver.cx + 3;
        const midX = (sender.cx + receiver.cx) / 2;

        return (
          <g key={`msg-${idx}`}>
            <line
              x1={sender.cx}
              y1={y}
              x2={endX}
              y2={y}
              strokeDasharray={item.dashed ? "5 4" : undefined}
              markerEnd={marker}
              className="stroke-ink"
              strokeWidth={1.5}
            />
            {item.text && (
              <text x={midX} y={y - 7} textAnchor="middle" className="fill-ink text-[11px] font-medium">
                {item.text}
              </text>
            )}
          </g>
        );
      })}

      {layout.participants.map(p => (
        <g key={`header-${p.id}`}>
          <ActorCard cx={p.cx} top={20} width={p.boxWidth} label={p.label} isActor={p.isActor} />
          <ActorCard cx={p.cx} top={layout.lifelineBottom} width={p.boxWidth} label={p.label} isActor={p.isActor} />
        </g>
      ))}
    </svg>
  );
}

function PieSvg({ layout, zoom }: { layout: PieLayout; zoom: number }) {
  const titleOffset = layout.title ? 34 : 12;
  const radius = 84;
  const cx = 36 + radius;
  const cy = titleOffset + Math.max(radius + 16, (layout.slices.length * 26 + 24) / 2);
  const legendX = cx + radius + 34;
  const legendStartY = cy - ((layout.slices.length - 1) * 26) / 2;
  const onlySlice = layout.slices.length === 1 ? layout.slices[0] : undefined;

  let cumulativeAngle = -Math.PI / 2;

  return (
    <svg
      role="img"
      aria-label={layout.title ?? t("richMediaMermaidTitle")}
      width={Math.round(layout.width * zoom)}
      height={Math.round(layout.height * zoom)}
      viewBox={`0 0 ${layout.width} ${layout.height}`}
      className="block max-w-none select-none text-ink"
    >
      {layout.title && (
        <text x={layout.width / 2} y={24} textAnchor="middle" className="fill-ink text-[13px] font-semibold">
          {layout.title}
        </text>
      )}

      {onlySlice ? (
        <g>
          <circle cx={cx} cy={cy} r={radius} fill={onlySlice.color} className="stroke-surface" strokeWidth={2} />
          <text x={cx} y={cy + 4} textAnchor="middle" fill="#ffffff" className="text-[11px] font-semibold">
            100%
          </text>
        </g>
      ) : (
        layout.slices.map((slice, idx) => {
          const sweep = (slice.percentage / 100) * Math.PI * 2;
          const startAngle = cumulativeAngle;
          const endAngle = cumulativeAngle + sweep;
          cumulativeAngle = endAngle;

          const x1 = cx + radius * Math.cos(startAngle);
          const y1 = cy + radius * Math.sin(startAngle);
          const x2 = cx + radius * Math.cos(endAngle);
          const y2 = cy + radius * Math.sin(endAngle);
          const largeArc = sweep > Math.PI ? 1 : 0;
          const d = `M ${cx} ${cy} L ${x1.toFixed(2)} ${y1.toFixed(2)} A ${radius} ${radius} 0 ${largeArc} 1 ${x2.toFixed(2)} ${y2.toFixed(2)} Z`;

          const midAngle = startAngle + sweep / 2;
          const labelR = radius * 0.63;
          const lx = cx + labelR * Math.cos(midAngle);
          const ly = cy + labelR * Math.sin(midAngle);

          return (
            <g key={`slice-${idx}`}>
              <path d={d} fill={slice.color} className="stroke-surface" strokeWidth={2} />
              {slice.percentage >= 7 && (
                <text x={lx} y={ly + 4} textAnchor="middle" fill="#ffffff" className="text-[10px] font-semibold">
                  {`${Math.round(slice.percentage)}%`}
                </text>
              )}
            </g>
          );
        })
      )}

      {layout.slices.map((slice, idx) => {
        const rowY = legendStartY + idx * 26;
        const suffix = layout.showData
          ? `${slice.value} (${slice.percentage.toFixed(1)}%)`
          : `${slice.percentage.toFixed(1)}%`;
        return (
          <g key={`legend-${idx}`}>
            <rect x={legendX} y={rowY - 9} width={12} height={12} rx={3} fill={slice.color} />
            <text x={legendX + 20} y={rowY + 1} className="fill-ink text-[12px] font-medium">
              {`${slice.label} · ${suffix}`}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

function DiagramCanvas({
  diagram,
  zoom,
  markerPrefix,
}: {
  diagram: FlowLayout | SequenceLayout | PieLayout;
  zoom: number;
  markerPrefix: string;
}) {
  if (diagram.kind === "sequence") {
    return <SequenceSvg layout={diagram} zoom={zoom} markerPrefix={markerPrefix} />;
  }
  if (diagram.kind === "pie") {
    return <PieSvg layout={diagram} zoom={zoom} />;
  }
  return <FlowSvg layout={diagram} zoom={zoom} markerPrefix={markerPrefix} />;
}

export function MermaidDiagram({ source }: { source: string }) {
  const parsed = useMemo(() => parseMermaidDiagram(source), [source]);
  const [tab, setTab] = useState<"diagram" | "code">("diagram");
  const [zoomIndex, setZoomIndex] = useState(2);
  const [fullscreen, setFullscreen] = useState(false);
  const { status, copy } = useCopy(1_500);
  const copied = status === "copied";
  const baseId = useId().replace(/[^A-Za-z0-9_-]/g, "");

  useEffect(() => {
    if (!fullscreen) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        setFullscreen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [fullscreen]);

  if (!parsed.ok) {
    const note =
      parsed.reason === "oversized"
        ? t("richMediaMermaidFallbackOversized")
        : t("richMediaMermaidFallbackUnsupported");
    return (
      <div className="my-2 overflow-hidden rounded-control border border-divider bg-surface" data-mermaid-fallback={parsed.reason}>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider bg-canvas px-3 py-1.5 text-dense text-muted">
          <span>{note}</span>
          {source.trim().length > 0 && (
            <button
              type="button"
              onClick={() => void copy(source)}
              className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-1 text-dense font-medium whitespace-nowrap text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
              aria-label={t(copied ? "richMediaCopied" : "richMediaCopySource")}
            >
              {copied ? <CheckIcon /> : <CopyIcon />}
              <span>{t(copied ? "richMediaCopied" : "richMediaCopySource")}</span>
            </button>
          )}
        </div>
        <pre className="overflow-x-auto bg-canvas p-3 font-mono text-caption text-ink">
          <code>{source}</code>
        </pre>
      </div>
    );
  }

  const zoom = ZOOM_STEPS[zoomIndex] ?? 1;
  const canZoomOut = zoomIndex > 0;
  const canZoomIn = zoomIndex < ZOOM_STEPS.length - 1;

  const zoomControls = (
    <div className="inline-flex items-center rounded-control border border-divider bg-surface">
      <button
        type="button"
        disabled={!canZoomOut}
        onClick={() => setZoomIndex(idx => Math.max(0, idx - 1))}
        aria-label={t("richMediaZoomOut")}
        title={t("richMediaZoomOut")}
        className="cursor-pointer px-2 py-1 text-dense font-semibold text-muted hover:text-ink disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
      >
        -
      </button>
      <button
        type="button"
        onClick={() => setZoomIndex(2)}
        aria-label={t("richMediaZoomReset")}
        title={t("richMediaZoomReset")}
        className="cursor-pointer border-x border-divider px-2 py-1 font-mono text-dense whitespace-nowrap text-ink hover:bg-canvas focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
      >
        {`${Math.round(zoom * 100)}%`}
      </button>
      <button
        type="button"
        disabled={!canZoomIn}
        onClick={() => setZoomIndex(idx => Math.min(ZOOM_STEPS.length - 1, idx + 1))}
        aria-label={t("richMediaZoomIn")}
        title={t("richMediaZoomIn")}
        className="cursor-pointer px-2 py-1 text-dense font-semibold text-muted hover:text-ink disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
      >
        +
      </button>
    </div>
  );

  return (
    <div className="my-2 overflow-hidden rounded-control border border-divider bg-surface" data-rich-media="mermaid">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider bg-canvas px-3 py-1.5">
        <div className="flex items-center gap-2">
          <div className="inline-flex rounded-control border border-divider bg-surface p-0.5" role="tablist" aria-label={t("richMediaMermaidTitle")}>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "diagram"}
              onClick={() => setTab("diagram")}
              className={`cursor-pointer rounded-control px-2.5 py-1 text-dense font-medium whitespace-nowrap transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                tab === "diagram" ? "bg-info-surface text-ink" : "text-muted hover:text-ink"
              }`}
            >
              {t("richMediaDiagramTab")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "code"}
              onClick={() => setTab("code")}
              className={`cursor-pointer rounded-control px-2.5 py-1 text-dense font-medium whitespace-nowrap transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                tab === "code" ? "bg-info-surface text-ink" : "text-muted hover:text-ink"
              }`}
            >
              {t("richMediaCodeTab")}
            </button>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {tab === "diagram" && (
            <>
              {zoomControls}
              <button
                type="button"
                onClick={() => setFullscreen(true)}
                className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-1 text-dense font-medium whitespace-nowrap text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
              >
                <svg aria-hidden="true" viewBox="0 0 16 16" className="h-3.5 w-3.5 fill-none stroke-current" strokeWidth={1.5}>
                  <path d="M2.5 6V2.5H6M10 2.5h3.5V6M13.5 10v3.5H10M6 13.5H2.5V10" strokeLinecap="round" strokeLinejoin="round" />
                </svg>
                <span>{t("richMediaFullscreen")}</span>
              </button>
            </>
          )}
          {source.trim().length > 0 && (
            <button
              type="button"
              onClick={() => void copy(source)}
              aria-label={t(copied ? "richMediaCopied" : "richMediaCopySource")}
              className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-1 text-dense font-medium whitespace-nowrap text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
            >
              {copied ? <CheckIcon /> : <CopyIcon />}
              <span>{t(copied ? "richMediaCopied" : "richMediaCopySource")}</span>
            </button>
          )}
        </div>
      </div>

      {tab === "diagram" ? (
        <div className="flex max-h-[520px] min-h-[120px] items-center justify-center overflow-auto bg-surface p-4">
          <DiagramCanvas diagram={parsed.diagram} zoom={zoom} markerPrefix={`inline-${baseId}`} />
        </div>
      ) : (
        <pre className="overflow-x-auto bg-canvas p-3 font-mono text-caption text-ink">
          <code>{source}</code>
        </pre>
      )}

      {fullscreen && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={t("richMediaMermaidTitle")}
          className="fixed inset-0 z-50 flex flex-col bg-canvas/95 p-4 backdrop-blur-xs"
          onClick={event => {
            if (event.target === event.currentTarget) setFullscreen(false);
          }}
        >
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-surface px-4 py-2 shadow-(--shadow-card)">
            <span className="text-caption font-semibold text-ink">{t("richMediaMermaidTitle")}</span>
            <div className="flex flex-wrap items-center gap-2">
              {zoomControls}
              <button
                type="button"
                onClick={() => setFullscreen(false)}
                className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-canvas px-2.5 py-1 text-dense font-medium whitespace-nowrap text-ink hover:bg-info-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
              >
                <span>{t("richMediaCloseFullscreen")}</span>
              </button>
            </div>
          </div>
          <div className="flex flex-1 items-center justify-center overflow-auto rounded-control border border-divider bg-surface p-6">
            <DiagramCanvas diagram={parsed.diagram} zoom={zoom} markerPrefix={`modal-${baseId}`} />
          </div>
        </div>
      )}
    </div>
  );
}
