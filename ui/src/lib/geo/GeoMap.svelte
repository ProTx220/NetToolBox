<script lang="ts" module>
  // Where somebody looked last: coming back from a device shows the same piece of the land.
  let kept: { x: number; y: number; z: number } | null = null

  export interface Line {
    a: string // keys of stands
    b: string
    mood: Mood
    link: MapLink
  }
  export type Pick = { stands: string[] } | { line: [string[], string[]]; links: MapLink[] } | null
</script>

<script lang="ts">
  // The land with what stands on it: moved and zoomed with the mouse, fingers or keys.
  import { Maximize, Minus, Plus } from '@lucide/svelte'
  import { onMount, untrack } from 'svelte'
  import { SvelteSet } from 'svelte/reactivity'
  import type { Device, MapBase, MapLink, Place } from '../api'
  import { moodRank, type Mood } from '../map/mood'
  import { clusters, lengthText, project, round125, TILE, unproject, type Cluster, type Spot, type Stand } from './geo'

  let {
    stands,
    lines,
    base,
    picked = $bindable(),
    found,
    ledOf,
    placing,
    spot,
    onPlace,
    onTrouble,
  }: {
    stands: Stand[]
    lines: Line[]
    base: MapBase
    picked: Pick
    found: Set<string> | null // what the search matches; the rest steps back
    ledOf: (d: Device) => string
    placing: boolean // a click says where something stands
    spot: Place | null // where it will be
    onPlace: (p: Place) => void
    onTrouble: () => void // a piece of the map did not come
  } = $props()

  let box: HTMLDivElement
  let size = $state({ w: 800, h: 500 })
  let view = $state(kept ?? { x: 0.5, y: 0.4, z: 1.5 })
  let touched = !!kept

  const top = $derived(base.source ? (base.maxZoom ?? 19) : 18)
  const world = $derived(TILE * 2 ** view.z)
  const px = (s: Spot) => ({ x: (s.x - view.x) * world + size.w / 2, y: (s.y - view.y) * world + size.h / 2 })
  const spotAt = (x: number, y: number): Spot => ({ x: view.x + (x - size.w / 2) / world, y: view.y + (y - size.h / 2) / world })

  // --- The pictures ---

  // The next level is asked for when the zooming has come to rest, not for every level passed on the way.
  // svelte-ignore state_referenced_locally
  let level = $state(Math.round(view.z))
  let rest: ReturnType<typeof setTimeout> | undefined
  $effect(() => {
    const want = Math.max(0, Math.min(top, Math.round(view.z)))
    clearTimeout(rest)
    if (want !== untrack(() => level)) rest = setTimeout(() => turn(want), 150)
  })
  interface Piece {
    key: string
    z: number
    x: number
    y: number
  }
  function pieces(z: number): Piece[] {
    const n = 2 ** z
    const side = world / n
    const out: Piece[] = []
    const from = spotAt(0, 0)
    const to = spotAt(size.w, size.h)
    if (((to.x - from.x) * world) / side > 40) return out
    for (let y = Math.max(0, Math.floor(from.y * n)); y <= Math.min(n - 1, Math.floor(to.y * n)); y++)
      for (let x = Math.floor(from.x * n); x <= Math.floor(to.x * n); x++) out.push({ key: `${z}/${x}/${y}`, z, x, y })
    return out
  }
  const now = $derived(base.source ? pieces(level) : [])
  const came = new SvelteSet<string>()
  const failed = new SvelteSet<string>()
  let attempt = $state(0)
  let under = $state.raw<Piece[]>([]) // the level before, until the new one is there
  const ready = $derived(now.every((p) => came.has(p.key)))
  function turn(to: number) {
    under = pieces(level).filter((p) => came.has(p.key))
    level = to
  }
  const from = $derived(base.key) // the same after every reload, though base is a new object
  $effect(() => {
    void from
    untrack(() => {
      came.clear()
      failed.clear()
      under = []
    })
  })
  const src = (p: Piece) => {
    const n = 2 ** p.z
    return `/api/v1/tiles/${p.z}/${((p.x % n) + n) % n}/${p.y}?v=${from}${attempt ? `&n=${attempt}` : ''}`
  }
  function where(p: Piece): string {
    const n = 2 ** p.z
    const a = px({ x: p.x / n, y: p.y / n })
    const b = px({ x: (p.x + 1) / n, y: (p.y + 1) / n })
    const [x, y] = [Math.round(a.x), Math.round(a.y)] // whole pixels, or there are seams
    return `transform:translate(${x}px,${y}px);width:${Math.round(b.x) - x}px;height:${Math.round(b.y) - y}px`
  }
  function lost(p: Piece) {
    failed.add(p.key)
    onTrouble()
  }

  // Without a map: the lines of the globe.
  const STEPS = [30, 10, 5, 2, 1, 0.5, 0.2, 0.1, 0.05, 0.02, 0.01, 0.005, 0.002, 0.001]
  const grid = $derived.by(() => {
    if (base.source) return null
    const step = STEPS.findLast((s) => (s * world) / 360 >= 110) ?? 30
    const [a, b] = [spotAt(0, 0), spotAt(size.w, size.h)]
    const [nw, se] = [unproject({ x: 0, y: Math.max(0, a.y) }), unproject({ x: 0, y: Math.min(1, b.y) })]
    const deg = (v: number, pos: string, neg: string) => `${Number(Math.abs(v).toFixed(3))}°${v ? (v > 0 ? ` ${pos}` : ` ${neg}`) : ''}`
    const lon = []
    for (let i = Math.ceil((Math.max(0, a.x) * 360 - 180) / step); i * step <= Math.min(1, b.x) * 360 - 180; i++)
      lon.push({ at: px(project({ lat: 0, lon: i * step })).x, text: deg(i * step, 'E', 'W') })
    const lat = []
    for (let i = Math.ceil(se.lat / step); i * step <= nw.lat; i++) lat.push({ at: px(project({ lat: i * step, lon: 0 })).y, text: deg(i * step, 'N', 'S') })
    return { lon, lat, left: px({ x: 0, y: 0 }).x, right: px({ x: 1, y: 1 }).x, up: px({ x: 0, y: 0 }).y, down: px({ x: 1, y: 1 }).y }
  })

  // --- What stands there ---

  const steps = $derived(Math.round(view.z * 4) / 4)
  const all = $derived(clusters(stands, steps))
  const home = $derived(new Map(all.flatMap((c) => c.stands.map((s) => [s.key, c] as const))))
  const RANK: Record<string, number> = { fault: 3, warn: 2, on: 1, off: 0 }
  const ledOfAll = (c: Cluster) => c.devices.reduce((w, d) => (RANK[ledOf(d)] > RANK[w] ? ledOf(d) : w), 'off')
  const isPicked = (c: Cluster) => !!picked && 'stands' in picked && c.stands.some((s) => (picked as { stands: string[] }).stands.includes(s.key))

  const drawn = $derived.by(() => {
    const out = new Map<string, { key: string; a: Cluster; b: Cluster; mood: Mood; links: MapLink[] }>()
    for (const l of lines) {
      const [a, b] = [home.get(l.a), home.get(l.b)]
      if (!a || !b || a === b) continue
      const key = a.key < b.key ? `${a.key}|${b.key}` : `${b.key}|${a.key}`
      const was = out.get(key)
      if (!was) out.set(key, { key, a, b, mood: l.mood, links: [l.link] })
      else {
        was.links.push(l.link)
        if (moodRank[l.mood] > moodRank[was.mood]) was.mood = l.mood
      }
    }
    return [...out.values()].sort((a, b) => moodRank[a.mood] - moodRank[b.mood])
  })
  // Where the lines of a point go to: its name stands on the other side.
  const lean = $derived.by(() => {
    const out = new Map<string, number>()
    for (const { a, b } of drawn)
      for (const [c, o] of [
        [a, b],
        [b, a],
      ])
        out.set(c.key, (out.get(c.key) ?? 0) + Math.sign(o.at.x - c.at.x) * (Math.abs(o.at.x - c.at.x) > Math.abs(o.at.y - c.at.y) ? 1 : 0))
    return out
  })
  const marks = $derived.by(() => {
    const list = all.map((c) => {
      const down = c.devices.filter((d) => ledOf(d) === 'fault').length
      const first = c.stands[0]
      const n = c.devices.length
      return {
        c,
        led: ledOfAll(c),
        n,
        single: c.stands.length === 1 && !!first.device,
        name: c.stands.length === 1 ? first.name : `${first.name} and ${c.stands.length - 1} more`,
        sub: down ? (n === 1 ? 'Not answering' : `${down} of ${n} not answering`) : '',
      }
    })
    // Names that would lie on another name or point are left to the pointer. Troubles are named first.
    const taken = list.map((m) => {
      const [x, y] = [m.c.at.x * world, m.c.at.y * world]
      return { x: x - 14, y: y - 14, w: 28, h: 28 }
    })
    const named = new Map<string, 'right' | 'left'>()
    for (const m of list.toSorted((a, b) => RANK[b.led] - RANK[a.led] || b.n - a.n)) {
      const w = Math.max(m.name.length, m.sub.length) * 7.2 + 8
      const [x, y] = [m.c.at.x * world, m.c.at.y * world]
      const h = m.sub ? 36 : 20
      for (const side of (lean.get(m.c.key) ?? 0) > 0 ? (['left', 'right'] as const) : (['right', 'left'] as const)) {
        const r = { x: side === 'right' ? x + 16 : x - 16 - w, y: y - h / 2, w, h }
        if (taken.some((t) => t.x < r.x + r.w && r.x < t.x + t.w && t.y < r.y + r.h && r.y < t.y + t.h)) continue
        taken.push(r)
        named.set(m.c.key, side)
        break
      }
    }
    return list.map((m) => ({ ...m, side: named.get(m.c.key) }))
  })
  const shown = $derived(
    marks.flatMap((m) => {
      const p = px(m.c.at)
      return p.x > -200 && p.y > -40 && p.x < size.w + 200 && p.y < size.h + 40 ? [{ ...m, p }] : []
    }),
  )

  const lineKind = (links: MapLink[]) => (links.every((l) => l.kind === links[0].kind) ? links[0].kind : 'wire')
  const isLit = (l: { a: Cluster; b: Cluster; links: MapLink[] }) =>
    !!picked && ('links' in picked ? l.links.some((x) => (picked as { links: MapLink[] }).links.some((y) => y.id === x.id)) : isPicked(l.a) || isPicked(l.b))
  const dim = (c: Cluster) => !!found && !c.stands.some((s) => found!.has(s.key))

  function open(c: Cluster) {
    if (c.stands.length > 1) {
      const xs = c.stands.map((s) => s.at.x)
      const ys = c.stands.map((s) => s.at.y)
      const span = Math.max(Math.max(...xs) - Math.min(...xs), Math.max(...ys) - Math.min(...ys))
      if (span * TILE * 2 ** top > 60) return frame(c.stands, top)
    }
    picked = { stands: c.stands.map((s) => s.key) }
  }

  // --- Moving ---

  const clampZ = (z: number) => Math.min(top, Math.max(1, z))
  function look(x: number, y: number, z: number) {
    view = { x: Math.min(1, Math.max(0, x)), y: Math.min(1, Math.max(0, y)), z }
    kept = { ...view }
  }
  function frame(list: Stand[], most: number) {
    if (!list.length) return look(0.5, 0.4, clampZ(Math.log2(Math.max(size.w, 400) / TILE)))
    const xs = list.map((s) => s.at.x)
    const ys = list.map((s) => s.at.y)
    const [x0, x1, y0, y1] = [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)]
    const fits = (long: number, room: number) => (long ? Math.log2(Math.max(room, 80) / (long * TILE)) : 99)
    look((x0 + x1) / 2, (y0 + y1) / 2, clampZ(Math.min(most, fits(x1 - x0, size.w - 200), fits(y1 - y0, size.h - 100))))
    touched = true
  }
  export function fit() {
    frame(stands, Math.min(top, 14))
    touched = false
  }
  export function show(p: Place, near = 13) {
    const s = project(p)
    look(s.x, s.y, clampZ(Math.max(view.z, near)))
    touched = true
  }
  function zoom(by: number, cx = size.w / 2, cy = size.h / 2) {
    const z = clampZ(view.z + by)
    const at = spotAt(cx, cy)
    const w = TILE * 2 ** z
    look(at.x - (cx - size.w / 2) / w, at.y - (cy - size.h / 2) / w, z)
    touched = true
  }
  function pan(dx: number, dy: number) {
    look(view.x - dx / world, view.y - dy / world, view.z)
    touched = true
  }

  // Brings what was chosen out from under the panel.
  $effect(() => {
    const p = picked
    if (!p || !('stands' in p)) return
    untrack(() => {
      const c = home.get(p.stands[0])
      if (!c) return
      const at = px(c.at)
      const phone = window.innerWidth <= 720
      const [right, down] = phone ? [size.w - 24, size.h * 0.35] : [size.w - 480, size.h - 40]
      const dx = at.x > right ? right - at.x : at.x < 40 ? 40 - at.x : 0
      const dy = at.y > down ? down - at.y : at.y < 40 ? 40 - at.y : 0
      if (dx || dy) pan(dx, dy)
    })
  })

  onMount(() => {
    const measure = () => {
      size = { w: box.clientWidth, h: box.clientHeight }
      if (!touched) fit()
    }
    measure() // the observer waits for the first frame, and a page in the background has none
    level = Math.max(0, Math.min(top, Math.round(view.z)))
    const o = new ResizeObserver(measure)
    o.observe(box)
    const wheel = (e: WheelEvent) => {
      e.preventDefault()
      const r = box.getBoundingClientRect()
      zoom(-e.deltaY * (e.ctrlKey ? 0.015 : 0.003), e.clientX - r.left, e.clientY - r.top)
    }
    box.addEventListener('wheel', wheel, { passive: false })
    // What did not come is asked for once more, not over and over.
    const again = setInterval(() => {
      if (!failed.size || document.hidden) return
      failed.clear()
      attempt++
    }, 60_000)
    return () => {
      o.disconnect()
      clearInterval(again)
      clearTimeout(rest)
      box.removeEventListener('wheel', wheel)
    }
  })
  const extent = $derived(stands.map((s) => `${s.at.x},${s.at.y}`).join())
  $effect(() => {
    void extent
    untrack(() => !touched && fit())
  })

  // One pointer moves the map, two zoom.
  const pointers = new Map<number, { x: number; y: number }>()
  let drag: { moved: boolean; x: number; y: number; line: string } | null = null
  let grabbing = $state(false)

  function down(e: PointerEvent) {
    if (e.button !== 0 || (!placing && (e.target as Element).closest('button')) || (e.target as Element).closest('.zoom, a')) return
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
    drag = pointers.size > 1 ? null : { moved: false, x: e.clientX, y: e.clientY, line: (e.target as Element).closest<SVGElement>('[data-line]')?.dataset.line ?? '' }
  }
  function move(e: PointerEvent) {
    const was = pointers.get(e.pointerId)
    if (!was) return
    const to = { x: e.clientX, y: e.clientY }
    if (pointers.size === 2) {
      const other = [...pointers].find(([id]) => id !== e.pointerId)![1]
      const r = box.getBoundingClientRect()
      const dist = (p: { x: number; y: number }) => Math.max(1, Math.hypot(p.x - other.x, p.y - other.y))
      zoom(Math.log2(dist(to) / dist(was)), (to.x + other.x) / 2 - r.left, (to.y + other.y) / 2 - r.top)
      pan((to.x - was.x) / 2, (to.y - was.y) / 2)
    } else if (drag) {
      if (!drag.moved && Math.hypot(to.x - drag.x, to.y - drag.y) < 4) return
      if (!drag.moved) {
        drag.moved = grabbing = true
        box.setPointerCapture(e.pointerId)
      }
      pan(to.x - was.x, to.y - was.y)
    }
    pointers.set(e.pointerId, to)
  }
  function up(e: PointerEvent) {
    if (!pointers.delete(e.pointerId)) return
    if (drag && !drag.moved && e.type === 'pointerup') {
      const r = box.getBoundingClientRect()
      const d = drag
      const l = drawn.find((x) => x.key === d.line)
      if (placing) onPlace(unproject(spotAt(e.clientX - r.left, e.clientY - r.top)))
      else picked = l ? { line: [l.a.stands.map((s) => s.key), l.b.stands.map((s) => s.key)], links: l.links } : null
    }
    drag = null
    grabbing = false
  }
  function key(e: KeyboardEvent) {
    const by: Record<string, () => void> = {
      ArrowLeft: () => pan(80, 0),
      ArrowRight: () => pan(-80, 0),
      ArrowUp: () => pan(0, 80),
      ArrowDown: () => pan(0, -80),
      '+': () => zoom(0.5),
      '=': () => zoom(0.5),
      '-': () => zoom(-0.5),
      '0': fit,
    }
    if (e.key === 'Escape') picked = null
    else if (by[e.key] && !e.ctrlKey && !e.metaKey) {
      by[e.key]()
      e.preventDefault()
    }
  }

  const scale = $derived.by(() => {
    const per = (40075016.686 * Math.cos((unproject({ x: 0, y: view.y }).lat * Math.PI) / 180)) / world
    const m = round125(per * 110)
    return { w: m / per, text: lengthText(m).replace('.0 ', ' ') }
  })
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
<div
  class="land"
  class:grabbing
  class:placing
  bind:this={box}
  role="application"
  aria-label="Map of the sites. Arrow keys move it, plus and minus zoom, Tab goes through the sites."
  tabindex="0"
  onpointerdown={down}
  onpointermove={move}
  onpointerup={up}
  onpointercancel={up}
  onkeydown={key}
>
  {#if base.source}
    <div class="tiles" aria-hidden="true">
      {#if !ready}{#each under as p (p.key)}<img src={src(p)} style={where(p)} alt="" draggable="false" />{/each}{/if}
      {#each now as p (p.key + from)}
        {#if !failed.has(p.key)}
          <img src={src(p)} style={where(p)} alt="" draggable="false" class:wait={!came.has(p.key)} onload={() => came.add(p.key)} onerror={() => lost(p)} />
        {/if}
      {/each}
    </div>
  {/if}

  <svg width={size.w} height={size.h}>
    {#if grid}
      <g class="grid">
        {#each grid.lon as l (l.text)}<path d="M{l.at} {Math.max(0, grid.up)}V{Math.min(size.h, grid.down)}" /><text x={l.at + 4} y="14">{l.text}</text>{/each}
        {#each grid.lat as l (l.text)}<path d="M{Math.max(0, grid.left)} {l.at}H{Math.min(size.w, grid.right)}" /><text x="6" y={l.at - 4}>{l.text}</text>{/each}
      </g>
    {/if}
    {#each drawn as l (l.key)}
      {@const a = px(l.a.at)}
      {@const b = px(l.b.at)}
      {@const d = `M${a.x} ${a.y}L${b.x} ${b.y}`}
      <g class="line {l.mood} {lineKind(l.links)}" class:lit={isLit(l)} class:dim={!!found} class:guess={l.links.every((x) => x.guess)}>
        <path class="case" {d} />
        <path {d} />
        <path class="hit" {d} data-line={l.key} />
      </g>
    {/each}
  </svg>

  {#each shown as m (m.c.key)}
    <button
      class="mark {m.led}"
      class:single={m.single}
      class:picked={isPicked(m.c)}
      class:dim={dim(m.c)}
      style="transform:translate({m.p.x}px,{m.p.y}px)"
      title={m.side ? undefined : [m.name, m.sub].filter(Boolean).join(': ')}
      aria-label="{m.name}, {m.n === 1 ? '1 device' : `${m.n} devices`}{m.sub ? `, ${m.sub}` : ''}"
      onclick={() => !placing && open(m.c)}
    >
      <span class="dot">{m.single ? '' : m.n}</span>
      {#if m.side}<span class="name {m.side}" style="max-width:{Math.max(48, (m.side === 'right' ? size.w - m.p.x : m.p.x) - 24)}px"><span>{m.name}</span>{#if m.sub}<span class="sub">{m.sub}</span>{/if}</span>{/if}
    </button>
  {/each}

  {#if spot}
    {@const p = px(project(spot))}
    <svg class="spot" width={size.w} height={size.h} aria-hidden="true">
      <g transform="translate({p.x} {p.y})"><circle r="9" /><path d="M-18 0H-5M5 0H18M0 -18V-5M0 5V18" /></g>
    </svg>
  {/if}

  <div class="zoom">
    <button onclick={() => zoom(1)} aria-label="Zoom in" title="Zoom in"><Plus size={16} strokeWidth={1.5} /></button>
    <button onclick={() => zoom(-1)} aria-label="Zoom out" title="Zoom out"><Minus size={16} strokeWidth={1.5} /></button>
    <button onclick={fit} aria-label="Show everything" title="Show everything"><Maximize size={16} strokeWidth={1.5} /></button>
    <span class="scale" style:width="{scale.w}px">{scale.text}</span>
  </div>
  {#if base.source === 'osm'}
    <p class="by">
      <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener noreferrer">{base.by}</a>
      <a href="https://www.openstreetmap.org/fixthemap" target="_blank" rel="noopener noreferrer">Report a mistake</a>
    </p>
  {:else if base.by}<p class="by">{base.by}</p>{/if}
</div>

<style>
  .land {
    position: absolute;
    inset: 0;
    overflow: hidden;
    border-radius: inherit;
    cursor: grab;
    touch-action: none;
    user-select: none;
  }
  .land:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .land.grabbing {
    cursor: grabbing;
  }
  .land.placing,
  .land.placing .mark {
    cursor: crosshair;
  }
  .tiles {
    position: absolute;
    inset: 0;
  }
  .tiles img {
    position: absolute;
    top: 0;
    left: 0;
    max-width: none;
  }
  .tiles img.wait {
    opacity: 0;
  }
  @media (prefers-color-scheme: dark) {
    .tiles {
      filter: invert(1) hue-rotate(180deg) brightness(0.85) contrast(0.85) saturate(0.6);
    }
  }
  svg {
    position: absolute;
    inset: 0;
    display: block;
  }
  .grid path {
    stroke: var(--border-strong);
    fill: none;
  }
  .grid text {
    fill: var(--text-3);
    font: 400 11px var(--mono);
  }

  .line path {
    fill: none;
    stroke: var(--line);
    stroke-width: 2;
    --line: var(--text-2);
  }
  .line path.case {
    stroke: var(--bg);
    stroke-width: 5;
    opacity: 0.8;
  }
  .line.wireless path:not(.case) {
    stroke-dasharray: 1 6;
    stroke-linecap: round;
    stroke-width: 3;
  }
  .line.tunnel path:not(.case) {
    stroke-dasharray: 9 5;
  }
  .line.guess path:not(.case) {
    stroke-dasharray: 3 3;
  }
  .line.old path,
  .line.busy path {
    --line: var(--warning);
  }
  .line.down path {
    --line: var(--negative);
  }
  .line.lit path:not(.case) {
    stroke-width: 3.5;
  }
  .line.lit.ok path {
    --line: var(--accent);
  }
  .line path.hit:not(.case) {
    stroke: transparent;
    stroke-width: 14;
    stroke-dasharray: none;
    cursor: pointer;
  }
  .spot {
    pointer-events: none;
  }
  .spot circle,
  .spot path {
    fill: none;
    stroke: var(--accent);
    stroke-width: 2;
  }
  .spot circle {
    fill: var(--bg);
    fill-opacity: 0.6;
  }

  .mark {
    position: absolute;
    top: 0;
    left: 0;
    width: 0;
    height: 0;
    padding: 0;
    border: 0;
    background: none;
    --state: var(--text-3);
    transition: none;
  }
  .mark.on {
    --state: var(--positive);
  }
  .mark.warn {
    --state: var(--warning);
  }
  .mark.fault {
    --state: var(--negative);
  }
  .dot {
    position: absolute;
    left: -14px;
    top: -14px;
    min-width: 28px;
    height: 28px;
    padding: 0 4px;
    display: grid;
    place-items: center;
    border-radius: 14px;
    border: 3px solid var(--state);
    background: var(--surface);
    color: var(--text);
    font: 500 12px/1 var(--font);
    font-variant-numeric: tabular-nums;
    box-shadow: 0 0 0 2px var(--bg);
  }
  .mark.fault .dot {
    background: var(--negative);
    color: #fff;
  }
  .single .dot {
    left: -9px;
    top: -9px;
    min-width: 18px;
    height: 18px;
    padding: 0;
  }
  .mark.picked .dot,
  .mark:focus-visible .dot {
    box-shadow:
      0 0 0 2px var(--bg),
      0 0 0 5px var(--accent);
  }
  .mark:focus-visible {
    outline: none;
  }
  .name {
    position: absolute;
    top: 0;
    transform: translateY(-50%);
    display: flex;
    flex-direction: column;
    text-align: start;
    font: 500 13px/16px var(--font);
    color: var(--text);
    /* Read on any map: a rim in the colour of the page */
    text-shadow:
      0 0 3px var(--bg),
      0 0 3px var(--bg),
      0 0 3px var(--bg),
      0 0 6px var(--bg);
  }
  .name span {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .name.right {
    left: 20px;
  }
  .name.left {
    right: 20px;
    text-align: end;
  }
  .single .name.right {
    left: 14px;
  }
  .single .name.left {
    right: 14px;
  }
  .name .sub {
    font-weight: 400;
    font-size: 12px;
    color: var(--negative);
  }
  .dim {
    opacity: 0.3;
  }

  .zoom {
    position: absolute;
    left: 12px;
    bottom: 12px;
    display: flex;
    align-items: flex-end;
    gap: 4px;
    cursor: default;
  }
  .zoom button {
    width: 32px;
    height: 32px;
    padding: 0;
    justify-content: center;
    background: var(--surface);
  }
  .scale {
    margin-inline-start: 8px;
    border: 1.5px solid var(--text);
    border-top: none;
    font: 400 11px/14px var(--mono);
    text-align: center;
    color: var(--text);
    background: color-mix(in srgb, var(--bg) 70%, transparent);
  }
  .by {
    position: absolute;
    right: 0;
    bottom: 0;
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 0 10px;
    padding: 2px 8px;
    font-size: 12px;
    line-height: 18px;
    color: var(--text-2);
    background: color-mix(in srgb, var(--bg) 85%, transparent);
    border-radius: 6px 0 var(--r-card) 0;
    cursor: default;
  }
  @media (max-width: 720px) {
    .zoom {
      bottom: 28px;
    }
  }
  @media (pointer: coarse) {
    .zoom button {
      width: 40px;
      height: 40px;
    }
  }
</style>
