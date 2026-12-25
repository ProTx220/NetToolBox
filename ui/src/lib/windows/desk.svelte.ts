// Floating windows for the device pages, the way WinBox shows them: every page in a window of its own on
// one desk, any number side by side. The desk keeps the windows in front-to-back order (the last one is in
// front); sizes and places are remembered per page, and which windows were open is remembered per device.

export type Geom = { x: number; y: number; w: number; h: number }
export type Win = { key: string; rest: string[]; geom: Geom; max: boolean }

export const GAP = 8 // between tiled windows, and what snapping leaves between neighbours
const SNAP = 10
const STEP = 32 // cascade offset
export const MIN_W = 320
export const MIN_H = 200

const SIZES: Record<string, [number, number]> = {
  overview: [960, 640],
  interfaces: [900, 560],
  mobile: [900, 600],
  usage: [900, 620],
  clients: [900, 560],
  neighbors: [960, 520],
  messages: [820, 560],
  log: [960, 560],
  tools: [820, 600],
  terminal: [820, 520],
  settings: [1000, 680],
  snapshots: [900, 600],
  config: [1000, 640],
  packages: [900, 620],
  maintenance: [820, 620],
}

const LAYOUT = 'ntb.layout'
const GEOMS = 'ntb.windows.geom'
const openKey = (id: string) => `ntb.windows.${id}`

function read<T>(key: string, fallback: T): T {
  try {
    const v = localStorage.getItem(key)
    return v ? (JSON.parse(v) as T) : fallback
  } catch {
    return fallback
  }
}
function write(key: string, v: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(v))
  } catch {
    // private mode or a full storage: the layout is just not kept
  }
}

// Tabs or windows: one choice for every device.
class Layout {
  mode = $state<'tabs' | 'windows'>(read<string>(LAYOUT, 'tabs') === 'windows' ? 'windows' : 'tabs')
  set(m: 'tabs' | 'windows') {
    this.mode = m
    write(LAYOUT, m)
  }
}
export const layout = new Layout()

const clamp = (v: number, lo: number, hi: number) => Math.min(Math.max(v, lo), Math.max(lo, hi))
const sane = (g: unknown): g is Geom =>
  !!g && typeof g === 'object' && ['x', 'y', 'w', 'h'].every((k) => Number.isFinite((g as Record<string, unknown>)[k]))

export class Desk {
  wins = $state<Win[]>([])
  width = $state(0)
  height = $state(0)

  constructor(readonly id: string) {
    const saved = read<{ key: string; rest?: string[]; max?: boolean }[]>(openKey(id), [])
    const geoms = read<Record<string, Geom>>(GEOMS, {})
    if (Array.isArray(saved))
      this.wins = saved
        .filter((s) => s && typeof s.key === 'string' && s.key in SIZES)
        .map((s, i) => ({
          key: s.key,
          rest: Array.isArray(s.rest) ? s.rest.filter((r) => typeof r === 'string') : [],
          max: !!s.max,
          geom: sane(geoms[s.key]) ? geoms[s.key] : { x: i * STEP, y: i * STEP, w: SIZES[s.key][0], h: SIZES[s.key][1] },
        }))
  }

  get front(): Win | undefined {
    return this.wins.at(-1)
  }

  find(key: string) {
    return this.wins.find((w) => w.key === key)
  }

  // Where a window is drawn: inside the desk, whatever size the desk has now. What is stored stays as the
  // user left it, so a browser made narrow for a moment does not lose the layout.
  shown(w: Win): Geom {
    const W = this.width
    const H = this.height
    if (!W || !H) return w.geom
    if (w.max) return { x: 0, y: 0, w: W, h: H }
    const ww = clamp(w.geom.w, Math.min(MIN_W, W), W)
    const hh = clamp(w.geom.h, Math.min(MIN_H, H), H)
    return { x: clamp(w.geom.x, 0, W - ww), y: clamp(w.geom.y, 0, H - hh), w: ww, h: hh }
  }

  // A new window: its remembered place, else a step down and right of the window in front.
  private fresh(key: string): Geom {
    const [w, h] = SIZES[key] ?? [880, 600]
    const f = this.front
    let x = f ? this.shown(f).x + STEP : 0
    let y = f ? this.shown(f).y + STEP : 0
    // Past the desk's edge: as far as still fits, or back to the start when that would cover the front window.
    const fit = (v: number, size: number, room: number, was: number | undefined) => {
      if (!room || v + Math.min(size, room) <= room) return v
      const last = Math.max(0, room - size)
      return was !== undefined && Math.abs(last - was) < STEP / 2 ? 0 : last
    }
    x = fit(x, w, this.width, f && this.shown(f).x)
    y = fit(y, h, this.height, f && this.shown(f).y)
    return { x, y, w, h }
  }

  // Bring a page's window to the front, opening it if needed. A rest of undefined keeps the window where it was
  // (a click on the page's name); a rest from the address takes the window there (a link inside a page).
  open(key: string, rest?: string[]) {
    const w = this.find(key)
    if (w) {
      if (rest && rest.join('/') !== w.rest.join('/')) {
        w.rest = rest
        this.saveOpen()
      }
      this.focus(key)
      return
    }
    const geoms = read<Record<string, Geom>>(GEOMS, {})
    const geom = sane(geoms[key]) ? geoms[key] : this.fresh(key)
    this.wins.push({ key, rest: rest ?? [], geom, max: false })
    this.saveOpen()
  }

  focus(key: string) {
    const i = this.wins.findIndex((w) => w.key === key)
    if (i < 0 || i === this.wins.length - 1) return
    const [w] = this.wins.splice(i, 1)
    this.wins.push(w)
    this.saveOpen()
  }

  close(key: string) {
    this.wins = this.wins.filter((w) => w.key !== key)
    this.saveOpen()
  }

  closeAll() {
    this.wins = []
    this.saveOpen()
  }

  toggleMax(key: string) {
    const w = this.find(key)
    if (!w) return
    w.max = !w.max
    this.saveOpen()
  }

  // Moves and resizes come in already snapped (see snap); this only stores them.
  place(key: string, g: Geom) {
    const w = this.find(key)
    if (!w) return
    w.geom = g
    w.max = false
  }

  // Remembered once a move or resize ends, not on every pointer move.
  remember(key: string) {
    const w = this.find(key)
    if (!w) return
    const geoms = read<Record<string, Geom>>(GEOMS, {})
    geoms[key] = this.shown(w)
    write(GEOMS, geoms)
    this.saveOpen()
  }

  // Pull the edges that moved onto the desk's edges and the other windows' edges when they come close.
  // edges says which sides move: all four for a move, the dragged ones for a resize.
  snap(key: string, g: Geom, edges: { l: boolean; r: boolean; t: boolean; b: boolean }): Geom {
    const W = this.width
    const H = this.height
    const others = this.wins.filter((w) => w.key !== key && !w.max).map((w) => this.shown(w))
    const xs = [0, W]
    const ys = [0, H]
    for (const o of others) {
      xs.push(o.x, o.x + o.w, o.x - GAP, o.x + o.w + GAP)
      ys.push(o.y, o.y + o.h, o.y - GAP, o.y + o.h + GAP)
    }
    const near = (v: number, list: number[]) => {
      let best: number | undefined
      for (const c of list) if (Math.abs(c - v) <= SNAP && (best === undefined || Math.abs(c - v) < Math.abs(best - v))) best = c
      return best
    }
    let { x, y, w, h } = g
    const moving = edges.l && edges.r // a move keeps the size
    if (moving) {
      const l = near(x, xs)
      const r = near(x + w, xs)
      if (l !== undefined && (r === undefined || Math.abs(l - x) <= Math.abs(r - x - w))) x = l
      else if (r !== undefined) x = r - w
    } else {
      if (edges.l) {
        const l = near(x, xs)
        if (l !== undefined && x + w - l >= MIN_W) (w += x - l), (x = l)
      }
      if (edges.r) {
        const r = near(x + w, xs)
        if (r !== undefined && r - x >= MIN_W) w = r - x
      }
    }
    const vmoving = edges.t && edges.b
    if (vmoving) {
      const t = near(y, ys)
      const b = near(y + h, ys)
      if (t !== undefined && (b === undefined || Math.abs(t - y) <= Math.abs(b - y - h))) y = t
      else if (b !== undefined) y = b - h
    } else {
      if (edges.t) {
        const t = near(y, ys)
        if (t !== undefined && y + h - t >= MIN_H) (h += y - t), (y = t)
      }
      if (edges.b) {
        const b = near(y + h, ys)
        if (b !== undefined && b - y >= MIN_H) h = b - y
      }
    }
    return { x, y, w, h }
  }

  // Side by side in a grid, in the order the pages have in the tab row.
  tile(order: string[]) {
    const ws = [...this.wins].sort((a, b) => order.indexOf(a.key) - order.indexOf(b.key))
    const n = ws.length
    if (!n || !this.width || !this.height) return
    const c = Math.ceil(Math.sqrt(n))
    const rows = Math.ceil(n / c)
    const cw = (this.width - GAP * (c - 1)) / c
    const rh = (this.height - GAP * (rows - 1)) / rows
    ws.forEach((w, i) => {
      const col = i % c
      const row = Math.floor(i / c)
      // the last row may hold fewer windows: they share its width
      const inRow = row === rows - 1 ? n - row * c : c
      const rw = (this.width - GAP * (inRow - 1)) / inRow
      w.geom = {
        x: Math.round(col * ((inRow === c ? cw : rw) + GAP)),
        y: Math.round(row * (rh + GAP)),
        w: Math.round(inRow === c ? cw : rw),
        h: Math.round(rh),
      }
      w.max = false
    })
    this.rememberAll()
  }

  // A stack, each window a step down and right of the one behind it; the front stays in front.
  cascade() {
    this.wins.forEach((w, i) => {
      const [dw, dh] = SIZES[w.key] ?? [880, 600]
      let x = i * STEP
      let y = i * STEP
      if (this.width && x + Math.min(dw, this.width) > this.width) x = (i * STEP) % Math.max(STEP, this.width - dw)
      if (this.height && y + Math.min(dh, this.height) > this.height) y = (i * STEP) % Math.max(STEP, this.height - dh)
      w.geom = { x, y, w: dw, h: dh }
      w.max = false
    })
    this.rememberAll()
  }

  private rememberAll() {
    const geoms = read<Record<string, Geom>>(GEOMS, {})
    for (const w of this.wins) geoms[w.key] = this.shown(w)
    write(GEOMS, geoms)
    this.saveOpen()
  }

  private saveOpen() {
    write(
      openKey(this.id),
      this.wins.map((w) => ({ key: w.key, rest: w.rest, max: w.max })),
    )
  }
}
