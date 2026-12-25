// Where the nodes of the network map go: a tree from left to right for each connected part, with the
// device most others hang on at its left. Many leaves of one device stand in a few columns, so an access
// point with a hundred stations stays a block and not a tower.

import type { MapLink, MapNode, MapPoint } from '../api'
import { compare } from '../fleet/fleet.svelte'

export const W = 188
export const H = 44
export const SHARED_W = 124
const GAP_X = 148
const GAP_Y = 14
const COLUMN = 10 // leaves on top of each other before another column begins
const COLUMNS = 6
const COLUMN_GAP = 28
const PART_GAP = 64

export interface Placed {
  at: Record<string, MapPoint> // left upper corner
  lane: Record<string, number> // leaf in a further column: the height at which its link passes the ones before
}

export const widthOf = (n: MapNode) => (n.kind === 'shared' ? SHARED_W : W)

const GATE = /\b(gw|gateway|border|edge|udm|ucg)\b|dream machine|gateway/i

export function neighbors(links: MapLink[]): Map<string, Set<string>> {
  const out = new Map<string, Set<string>>()
  const add = (a: string, b: string) => out.get(a)?.add(b) ?? out.set(a, new Set([b]))
  for (const l of links) {
    add(l.a, l.b)
    add(l.b, l.a)
  }
  return out
}

export function parts(nodes: MapNode[], next: Map<string, Set<string>>): string[][] {
  const seen = new Set<string>()
  const out: string[][] = []
  for (const n of nodes) {
    if (seen.has(n.id)) continue
    const part = [n.id]
    seen.add(n.id)
    for (let i = 0; i < part.length; i++)
      for (const o of next.get(part[i]) ?? [])
        if (!seen.has(o)) {
          seen.add(o)
          part.push(o)
        }
    out.push(part)
  }
  return out.sort((a, b) => b.length - a.length)
}

// arrange lays the map out. model tells what a device is, to find the gateway.
export function arrange(nodes: MapNode[], links: MapLink[], model: (id: string) => string): Placed {
  const byId = new Map(nodes.map((n) => [n.id, n]))
  const next = neighbors(links)
  const out: Placed = { at: {}, lane: {} }
  const name = (a: string, b: string) => compare(byId.get(a)!.name, byId.get(b)!.name) || (a < b ? -1 : 1)

  const boxes = parts(nodes, next).map((part) => {
    const box: Placed = { at: {}, lane: {} }
    const degree = (id: string) => next.get(id)?.size ?? 0
    const devices = part.filter((id) => byId.get(id)!.kind === 'device')
    const best = (l: string[]) => [...l].sort((a, b) => degree(b) - degree(a) || name(a, b))[0]
    const gates = devices.filter((id) => GATE.test(`${byId.get(id)!.name} ${model(id)}`))
    const first = best(gates.length ? gates : devices.length ? devices : part)

    // A tree by the shortest way from the first one; other links are drawn across it.
    const kids = new Map<string, string[]>([[first, []]])
    const queue = [first]
    for (let i = 0; i < queue.length; i++)
      for (const o of [...(next.get(queue[i]) ?? [])].sort(name))
        if (!kids.has(o)) {
          kids.set(o, [])
          kids.get(queue[i])!.push(o)
          queue.push(o)
        }

    // place puts a node and all behind it below y; it returns where the next may begin.
    const place = (id: string, x: number, y: number): number => {
      const all = kids.get(id)!
      const inner = all.filter((k) => kids.get(k)!.length)
      const leaves = all.filter((k) => !kids.get(k)!.length)
      const kx = x + W + GAP_X
      let below = y
      const centers: number[] = []
      for (const k of inner) {
        below = place(k, kx, below)
        centers.push(box.at[k].y + H / 2)
      }
      if (leaves.length) {
        const columns = Math.min(COLUMNS, Math.ceil(leaves.length / COLUMN))
        const rows = Math.ceil(leaves.length / columns)
        leaves.forEach((k, i) => {
          const column = i % columns
          const row = Math.floor(i / columns)
          box.at[k] = { x: kx + column * (W + COLUMN_GAP), y: below + row * (H + GAP_Y) }
          if (column) box.lane[k] = box.at[k].y - GAP_Y / 2
        })
        centers.push(below + H / 2, below + (rows - 1) * (H + GAP_Y) + H / 2)
        below += rows * (H + GAP_Y)
      }
      const middle = centers.length ? (Math.min(...centers) + Math.max(...centers)) / 2 : y + H / 2
      box.at[id] = { x, y: middle - H / 2 }
      return Math.max(below, y + H + GAP_Y)
    }
    const height = place(first, 0, 0)
    const width = Math.max(...part.map((id) => box.at[id].x + W))
    return { box, width, height }
  })

  // The parts beside and below each other, about as wide as a screen.
  const area = boxes.reduce((s, b) => s + (b.width + PART_GAP) * (b.height + PART_GAP), 0)
  const limit = Math.max(Math.sqrt(area * 1.8), ...boxes.map((b) => b.width))
  let x = 0
  let y = 0
  let row = 0
  for (const b of boxes) {
    if (x > 0 && x + b.width > limit) {
      x = 0
      y += row + PART_GAP
      row = 0
    }
    for (const [id, p] of Object.entries(b.box.at)) out.at[id] = { x: x + p.x, y: y + p.y }
    for (const [id, l] of Object.entries(b.box.lane)) out.lane[id] = y + l
    x += b.width + PART_GAP
    row = Math.max(row, b.height)
  }
  return out
}

// settle uses the places somebody chose; a node that came later goes beside one it is connected to.
export function settle(auto: Placed, nodes: MapNode[], links: MapLink[], chosen: Record<string, MapPoint>): Placed {
  if (!nodes.some((n) => chosen[n.id])) return auto
  const next = neighbors(links)
  const at: Record<string, MapPoint> = {}
  for (const n of nodes) if (chosen[n.id]) at[n.id] = chosen[n.id]
  const taken = (x: number, y: number) => Object.values(at).some((p) => Math.abs(p.x - x) < W + 8 && Math.abs(p.y - y) < H + 8)
  let left = nodes.filter((n) => !at[n.id])
  while (left.length) {
    const near = left.find((n) => [...(next.get(n.id) ?? [])].some((o) => at[o])) ?? left[0]
    const by = [...(next.get(near.id) ?? [])].find((o) => at[o])
    const x = by ? at[by].x + W + GAP_X : Math.min(...Object.values(at).map((p) => p.x))
    let y = by ? at[by].y : Math.max(...Object.values(at).map((p) => p.y)) + H + PART_GAP
    while (taken(x, y)) y += H + GAP_Y
    at[near.id] = { x, y }
    left = left.filter((n) => n !== near)
  }
  return { at, lane: {} }
}

export interface Route {
  d: string
  // Where the names of the ports go, and to which side they are written.
  a: { x: number; y: number; end: boolean }
  b: { x: number; y: number; end: boolean }
}

// route draws a link with right angles. shift sets several links of the same two devices apart.
export function route(a: MapNode, b: MapNode, p: Placed, shift = 0): Route {
  const [pa, pb] = [p.at[a.id], p.at[b.id]]
  if (pa.x > pb.x) {
    const r = route(b, a, p, shift)
    return { d: r.d, a: r.b, b: r.a }
  }
  const right = pa.x + widthOf(a)
  const ya = pa.y + H / 2 + shift
  const yb = pb.y + H / 2 + shift
  if (pb.x < right + 24) {
    // On top of each other: out on the right side and back.
    const out = Math.max(right, pb.x + widthOf(b)) + 24 + shift
    return {
      d: `M${right} ${ya}H${out}V${yb}H${pb.x + widthOf(b)}`,
      a: { x: right + 6, y: ya - 5, end: false },
      b: { x: pb.x + widthOf(b) + 6, y: yb - 5, end: false },
    }
  }
  const lane = p.lane[b.id]
  const bus = Math.min(right + 28, (right + pb.x) / 2) + shift
  const d =
    lane === undefined
      ? Math.abs(ya - yb) < 0.5
        ? `M${right} ${ya}H${pb.x}`
        : `M${right} ${ya}H${bus}V${yb}H${pb.x}`
      : `M${right} ${ya}H${bus}V${lane}H${pb.x - COLUMN_GAP / 2}V${yb}H${pb.x}`
  // Among several columns there is no room at the side of a node: its port goes above it.
  const at = lane === undefined ? { x: pb.x - 6, y: yb - 5, end: true } : { x: pb.x + 8, y: pb.y - 3, end: false }
  return { d, a: { x: right + 6, y: ya - 5, end: false }, b: at }
}
