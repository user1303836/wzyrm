export type MermaidNodeShape = 'rect' | 'round' | 'stadium' | 'diamond' | 'circle' | 'cylinder' | 'actor';

export interface MermaidNode {
  id: string;
  label: string;
  shape: MermaidNodeShape;
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface MermaidEdge {
  from: string;
  to: string;
  label?: string;
  style: 'solid' | 'dotted' | 'thick';
  arrow: boolean;
  path: string;
  labelPos?: { x: number; y: number };
}

export interface MermaidSVGModel {
  kind: 'flowchart' | 'sequence';
  width: number;
  height: number;
  nodes: MermaidNode[];
  edges: MermaidEdge[];
  lifelines?: { x: number; y1: number; y2: number }[];
}

const MAX_LINES = 80;
const MAX_NODES = 30;
const MAX_EDGES = 60;

interface RawNode {
  id: string;
  label: string;
  shape: MermaidNodeShape;
}

interface RawEdge {
  from: string;
  to: string;
  label?: string;
  style: 'solid' | 'dotted' | 'thick';
  arrow: boolean;
}

function unquote(s: string): string {
  const t = s.trim();
  if (t.length >= 2 && ((t[0] === '"' && t.at(-1) === '"') || (t[0] === "'" && t.at(-1) === "'"))) {
    return t.slice(1, -1);
  }
  return t;
}

function parseNodeToken(raw: string): RawNode | null {
  const s = raw.trim();
  if (!s) return null;
  const idMatch = /^([A-Za-z_][A-Za-z0-9_]*(?:-[A-Za-z0-9_]+)*)(.*)$/.exec(s);
  if (!idMatch) return null;
  const id = idMatch[1];
  const rest = idMatch[2].trim();
  if (!rest) return { id, label: id, shape: 'rect' };

  const patterns: [RegExp, MermaidNodeShape][] = [
    [/^\(\[([\s\S]+)\]\)$/, 'stadium'],
    [/^\[\(([\s\S]+)\)\]$/, 'cylinder'],
    [/^\(\(([\s\S]+)\)\)$/, 'circle'],
    [/^\[([\s\S]+)\]$/, 'rect'],
    [/^\(([\s\S]+)\)$/, 'round'],
    [/^\{([\s\S]+)\}$/, 'diamond']
  ];
  for (const [re, shape] of patterns) {
    const m = re.exec(rest);
    if (m) {
      const label = unquote(m[1]).replace(/<br\s*\/?>/gi, ' / ');
      if (!label) return null;
      return { id, label, shape };
    }
  }
  return null;
}

const EDGE_RE = /\s*(?:(-->|==>|-\.->|---|===|-\.-)(?:\|([^|\n]+)\|)?|--\s+([^-\n]+?)\s+-->|-\.\s+([^.\n]+?)\s+\.->)\s*/;

function registerNode(nodes: Map<string, RawNode>, order: string[], parsed: RawNode): boolean {
  const existing = nodes.get(parsed.id);
  if (!existing) {
    if (nodes.size >= MAX_NODES) return false;
    nodes.set(parsed.id, parsed);
    order.push(parsed.id);
  } else if (parsed.label !== parsed.id || parsed.shape !== 'rect') {
    existing.label = parsed.label;
    existing.shape = parsed.shape;
  }
  return true;
}

function parseFlowchart(dir: 'TD' | 'TB' | 'BT' | 'LR' | 'RL', lines: string[]): MermaidSVGModel | null {
  const nodeMap = new Map<string, RawNode>();
  const order: string[] = [];
  const rawEdges: RawEdge[] = [];

  for (const line of lines) {
    const statements = line.split(';').map((part) => part.trim()).filter(Boolean);
    for (const stmt of statements) {
      const m = EDGE_RE.exec(stmt);
      if (!m) {
        const lone = parseNodeToken(stmt);
        if (!lone || !registerNode(nodeMap, order, lone)) return null;
        continue;
      }
      // Split chained edges left-to-right while consuming the entire statement strictly.
      let cursor = stmt;
      let prevId: string | null = null;
      while (true) {
        const edgeMatch = EDGE_RE.exec(cursor);
        if (!edgeMatch) {
          const tail = parseNodeToken(cursor);
          if (!tail || !prevId || !registerNode(nodeMap, order, tail)) return null;
          rawEdges[rawEdges.length - 1].to = tail.id;
          break;
        }
        const leftRaw = cursor.slice(0, edgeMatch.index).trim();
        const left = parseNodeToken(leftRaw);
        if (!left || !registerNode(nodeMap, order, left)) return null;
        if (prevId) {
          rawEdges[rawEdges.length - 1].to = left.id;
        }
        if (rawEdges.length >= MAX_EDGES) return null;

        let style: 'solid' | 'dotted' | 'thick' = 'solid';
        let arrow = true;
        let label: string | undefined;
        if (edgeMatch[1]) {
          const op = edgeMatch[1];
          if (op === '==>' || op === '===') style = 'thick';
          else if (op === '-.->' || op === '-.-') style = 'dotted';
          arrow = op.endsWith('>');
          label = edgeMatch[2]?.trim() || undefined;
        } else if (edgeMatch[3]) {
          style = 'solid';
          arrow = true;
          label = edgeMatch[3].trim();
        } else if (edgeMatch[4]) {
          style = 'dotted';
          arrow = true;
          label = edgeMatch[4].trim();
        }
        rawEdges.push({ from: left.id, to: '', label: label ? unquote(label) : undefined, style, arrow });
        prevId = left.id;
        cursor = cursor.slice(edgeMatch.index + edgeMatch[0].length);
      }
    }
  }

  if (nodeMap.size === 0) return null;

  // Compute topological layers (cycles handled gracefully by breaking back-edges).
  const adj = new Map<string, string[]>();
  for (const id of order) adj.set(id, []);
  for (const e of rawEdges) adj.get(e.from)?.push(e.to);

  const layer = new Map<string, number>();
  const visiting = new Set<string>();
  const visited = new Set<string>();
  const topo: string[] = [];

  function dfs(u: string) {
    visiting.add(u);
    for (const v of adj.get(u) ?? []) {
      if (!visited.has(v) && !visiting.has(v)) dfs(v);
    }
    visiting.delete(u);
    visited.add(u);
    topo.push(u);
  }
  for (const id of order) {
    if (!visited.has(id)) dfs(id);
  }
  topo.reverse();

  const indexOf = new Map(topo.map((id, idx) => [id, idx]));
  for (const id of topo) layer.set(id, 0);
  for (const id of topo) {
    const curLayer = layer.get(id) ?? 0;
    for (const v of adj.get(id) ?? []) {
      if ((indexOf.get(v) ?? 0) > (indexOf.get(id) ?? 0)) {
        layer.set(v, Math.max(layer.get(v) ?? 0, curLayer + 1));
      }
    }
  }

  const maxLayer = Math.max(0, ...layer.values());
  const horizontal = dir === 'LR' || dir === 'RL';
  const reversed = dir === 'BT' || dir === 'RL';

  const buckets: RawNode[][] = Array.from({ length: maxLayer + 1 }, () => []);
  for (const id of order) {
    const rawL = layer.get(id) ?? 0;
    const l = reversed ? maxLayer - rawL : rawL;
    buckets[l].push(nodeMap.get(id)!);
  }

  const pad = 24;
  const gapMain = horizontal ? 64 : 52;
  const gapCross = horizontal ? 24 : 28;

  const sized = new Map<string, { w: number; h: number }>();
  for (const n of nodeMap.values()) {
    const textW = Math.min(220, Math.max(68, n.label.length * 7.6 + 28));
    const h = n.shape === 'diamond' ? 46 : n.shape === 'circle' ? Math.max(44, Math.min(72, textW * 0.65)) : 38;
    const w = n.shape === 'circle' ? h : n.shape === 'diamond' ? Math.max(textW + 18, 92) : textW;
    sized.set(n.id, { w: Math.round(w), h: Math.round(h) });
  }

  const bucketSizes = buckets.map((b) => {
    const crossTotal = b.reduce((sum, n, i) => {
      const s = sized.get(n.id)!;
      return sum + (horizontal ? s.h : s.w) + (i > 0 ? gapCross : 0);
    }, 0);
    const mainMax = b.reduce((m, n) => {
      const s = sized.get(n.id)!;
      return Math.max(m, horizontal ? s.w : s.h);
    }, 0);
    return { crossTotal, mainMax };
  });

  const maxCross = Math.max(120, ...bucketSizes.map((b) => b.crossTotal));
  const placed = new Map<string, MermaidNode>();
  let mainPos = pad;

  for (let bi = 0; bi < buckets.length; bi++) {
    const b = buckets[bi];
    const { crossTotal, mainMax } = bucketSizes[bi];
    let crossPos = pad + (maxCross - crossTotal) / 2;
    for (const n of b) {
      const { w, h } = sized.get(n.id)!;
      const x = horizontal ? mainPos + (mainMax - w) / 2 : crossPos;
      const y = horizontal ? crossPos : mainPos + (mainMax - h) / 2;
      placed.set(n.id, { ...n, x: Math.round(x), y: Math.round(y), w, h });
      crossPos += (horizontal ? h : w) + gapCross;
    }
    mainPos += mainMax + gapMain;
  }

  const width = Math.round(horizontal ? mainPos - gapMain + pad : maxCross + pad * 2);
  const height = Math.round(horizontal ? maxCross + pad * 2 : mainPos - gapMain + pad);

  const edges: MermaidEdge[] = rawEdges.map((e) => {
    const a = placed.get(e.from)!;
    const b = placed.get(e.to)!;
    const acx = a.x + a.w / 2;
    const acy = a.y + a.h / 2;
    const bcx = b.x + b.w / 2;
    const bcy = b.y + b.h / 2;

    if (e.from === e.to) {
      const rx = a.x + a.w;
      const ry = a.y + a.h / 2;
      const path = `M ${rx} ${ry - 6} C ${rx + 28} ${ry - 24}, ${rx + 28} ${ry + 24}, ${rx} ${ry + 6}`;
      return { ...e, path, labelPos: e.label ? { x: rx + 26, y: ry } : undefined };
    }

    let x1: number, y1: number, x2: number, y2: number;
    if (horizontal) {
      const forward = bcx >= acx;
      x1 = forward ? a.x + a.w : a.x;
      y1 = acy;
      x2 = forward ? b.x : b.x + b.w;
      y2 = bcy;
      const dx = Math.max(20, Math.abs(x2 - x1) * 0.45) * (forward ? 1 : -1);
      const path = `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
      return { ...e, path, labelPos: e.label ? { x: (x1 + x2) / 2, y: (y1 + y2) / 2 - 8 } : undefined };
    } else {
      const forward = bcy >= acy;
      x1 = acx;
      y1 = forward ? a.y + a.h : a.y;
      x2 = bcx;
      y2 = forward ? b.y : b.y + b.h;
      const dy = Math.max(18, Math.abs(y2 - y1) * 0.45) * (forward ? 1 : -1);
      const path = `M ${x1} ${y1} C ${x1} ${y1 + dy}, ${x2} ${y2 - dy}, ${x2} ${y2}`;
      return { ...e, path, labelPos: e.label ? { x: (x1 + x2) / 2, y: (y1 + y2) / 2 - 6 } : undefined };
    }
  });

  return {
    kind: 'flowchart',
    width: Math.max(200, width),
    height: Math.max(96, height),
    nodes: [...placed.values()],
    edges
  };
}

function parseSequence(lines: string[]): MermaidSVGModel | null {
  const actorOrder: string[] = [];
  const actorLabels = new Map<string, string>();
  const messages: { from: string; to: string; label: string; dotted: boolean; arrow: boolean }[] = [];

  const ensureActor = (id: string, label?: string): boolean => {
    if (!actorLabels.has(id)) {
      if (actorOrder.length >= MAX_NODES) return false;
      actorOrder.push(id);
      actorLabels.set(id, label ?? id);
    } else if (label) {
      actorLabels.set(id, label);
    }
    return true;
  };

  for (const line of lines) {
    const partMatch = /^(?:participant|actor)\s+([A-Za-z_][A-Za-z0-9_]*(?:-[A-Za-z0-9_]+)*)(?:\s+as\s+(.+))?$/i.exec(line);
    if (partMatch) {
      if (!ensureActor(partMatch[1], partMatch[2]?.trim())) return null;
      continue;
    }
    const msgMatch = /^([A-Za-z_][A-Za-z0-9_]*(?:-[A-Za-z0-9_]+)*)\s*(-->>|->>|-->|->|--\)|-\))\s*([A-Za-z_][A-Za-z0-9_]*(?:-[A-Za-z0-9_]+)*)\s*:\s*(.*)$/.exec(line);
    if (msgMatch) {
      if (messages.length >= MAX_EDGES) return null;
      const [, from, op, to, label] = msgMatch;
      if (!ensureActor(from) || !ensureActor(to)) return null;
      messages.push({
        from,
        to,
        label: label.trim(),
        dotted: op.startsWith('--'),
        arrow: op.endsWith('>') || op.endsWith(')')
      });
      continue;
    }
    return null;
  }

  if (actorOrder.length === 0) return null;

  const pad = 24;
  const boxH = 34;
  const colGap = 36;
  const rowStep = 44;

  const widths = actorOrder.map((id) => Math.round(Math.min(170, Math.max(78, (actorLabels.get(id) ?? id).length * 7.6 + 24))));
  const centers = new Map<string, number>();
  const nodes: MermaidNode[] = [];
  let cx = pad;
  for (let i = 0; i < actorOrder.length; i++) {
    const id = actorOrder[i];
    const w = widths[i];
    centers.set(id, cx + w / 2);
    nodes.push({ id, label: actorLabels.get(id) ?? id, shape: 'actor', x: cx, y: pad, w, h: boxH });
    cx += w + colGap;
  }

  const topLine = pad + boxH;
  const bottomLine = topLine + Math.max(1, messages.length) * rowStep + 24;
  const lifelines = actorOrder.map((id) => ({ x: centers.get(id)!, y1: topLine, y2: bottomLine }));

  const edges: MermaidEdge[] = messages.map((m, idx) => {
    const y = topLine + 28 + idx * rowStep;
    const x1 = centers.get(m.from)!;
    const x2 = centers.get(m.to)!;
    if (m.from === m.to) {
      const path = `M ${x1} ${y - 6} H ${x1 + 36} V ${y + 14} H ${x1}`;
      return {
        from: m.from,
        to: m.to,
        label: m.label || undefined,
        style: m.dotted ? 'dotted' : 'solid',
        arrow: m.arrow,
        path,
        labelPos: m.label ? { x: x1 + 42, y: y + 4 } : undefined
      };
    }
    const path = `M ${x1} ${y} L ${x2} ${y}`;
    return {
      from: m.from,
      to: m.to,
      label: m.label || undefined,
      style: m.dotted ? 'dotted' : 'solid',
      arrow: m.arrow,
      path,
      labelPos: m.label ? { x: (x1 + x2) / 2, y: y - 8 } : undefined
    };
  });

  const width = Math.max(240, Math.round(cx - colGap + pad));
  const height = Math.round(bottomLine + pad);
  return { kind: 'sequence', width, height, nodes, edges, lifelines };
}

/**
 * Soundness-first bounded Mermaid parser for flowchart/graph and sequenceDiagram.
 * Returns null if any line is unrecognized so callers fall back honestly to exact Mermaid source.
 */
export function parseMermaid(source: string): MermaidSVGModel | null {
  const rawLines = source
    .replace(/\r\n?/g, '\n')
    .split('\n')
    .map((line) => line.replace(/%%.*$/, '').trim())
    .filter(Boolean);

  if (rawLines.length < 2 || rawLines.length > MAX_LINES) return null;

  const header = rawLines[0];
  const rest = rawLines.slice(1);

  const flowMatch = /^(?:flowchart|graph)\s+(TD|TB|BT|LR|RL)(?:;(.*))?$/i.exec(header);
  if (flowMatch) {
    const dir = flowMatch[1].toUpperCase() as 'TD' | 'TB' | 'BT' | 'LR' | 'RL';
    const inlineRest = flowMatch[2]?.trim();
    return parseFlowchart(dir, inlineRest ? [inlineRest, ...rest] : rest);
  }

  if (/^sequenceDiagram$/i.test(header)) {
    return parseSequence(rest);
  }

  return null;
}
