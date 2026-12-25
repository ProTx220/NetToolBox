<script lang="ts" module>
  export type Pick = { node: string } | { link: string } | null
  export type Mood = 'ok' | 'busy' | 'old' | 'down'
</script>

<script lang="ts">
  // The drawing itself: nodes and links, moved and zoomed with the mouse, fingers or keys.
  import { Maximize, Minus, Plus } from '@lucide/svelte'
  import { onMount, untrack } from 'svelte'
  import type { MapLink, MapNode, MapPoint } from '../api'
  import { stateLed, stateText } from '../format'
  import { H, neighbors, route, widthOf, type Placed } from './layout'

  let {
    nodes,
    links,
    placed,
    titles,
    picked = $bindable(),
    arranging,
    found,
    stateOf,
    sub,
    mood,
    onMove,
  }: {
    nodes: MapNode[]
    links: MapLink[]
    placed: Placed
    titles: { x: number; y: number; text: string }[] // over the connected parts: their sites
    picked: Pick
    arranging: boolean
    found: Set<string> | null // what the search matches; the rest steps back
    stateOf: (n: MapNode) => string | undefined
    sub: (n: MapNode) => string
    mood: (l: MapLink) => Mood
    onMove: (id: string, p: MapPoint) => void
  } = $props()

  let box: HTMLDivElement
  let size = $state({ w: 800, h: 500 })
  let view = $state({ x: 0, y: 0, k: 1 }) // screen = map * k + (x, y)
  let touched = false // the user has chosen what to look at

  const shown = $derived(nodes.filter((n) => placed.at[n.id]))
  const byId = $derived(new Map(shown.map((n) => [n.id, n])))
  const bounds = $derived.by(() => {
    if (!shown.length) return { x: 0, y: 0, w: 1, h: 1 }
    const at = shown.map((n) => ({ ...placed.at[n.id], w: widthOf(n) }))
    const x = Math.min(...at.map((p) => p.x))
    const y = Math.min(...at.map((p) => p.y)) - (titles.length ? 44 : 0)
    return { x, y, w: Math.max(...at.map((p) => p.x + p.w)) - x, h: Math.max(...at.map((p) => p.y)) + H - y }
  })

  const near = $derived(neighbors(links))
  const lit = $derived.by(() => {
    if (found) return found
    if (!picked) return null
    if ('node' in picked) return new Set([picked.node, ...(near.get(picked.node) ?? [])])
    const id = picked.link
    const l = links.find((x) => x.id === id)
    return l ? new Set([l.a, l.b]) : null
  })
  const isLit = (l: MapLink) =>
    !!picked && !found && ('link' in picked ? picked.link === l.id : picked.node === l.a || picked.node === l.b)

  const drawn = $derived.by(() => {
    const twins = new Map<string, number>()
    const total = new Map<string, number>()
    const pair = (l: MapLink) => (l.a < l.b ? `${l.a}|${l.b}` : `${l.b}|${l.a}`)
    for (const l of links) total.set(pair(l), (total.get(pair(l)) ?? 0) + 1)
    const out = links
      .filter((l) => byId.has(l.a) && byId.has(l.b))
      .map((l) => {
        const k = pair(l)
        const i = twins.get(k) ?? 0
        twins.set(k, i + 1)
        const shift = (i - (total.get(k)! - 1) / 2) * 8
        return { l, mood: mood(l), r: route(byId.get(l.a)!, byId.get(l.b)!, placed, shift) }
      })
    // Links share parts of their way: what matters is drawn last.
    const rank = (x: (typeof out)[number]) => (isLit(x.l) ? 4 : 0) + { ok: 0, old: 1, busy: 2, down: 3 }[x.mood]
    return out.sort((x, y) => rank(x) - rank(y))
  })

  // The ports of the chosen links. Where several leave a node at one point, both ports go to the other end.
  const ports = $derived.by(() => {
    const on = drawn.filter((x) => isLit(x.l))
    const key = (p: { x: number; y: number }) => `${Math.round(p.x)},${Math.round(p.y)}`
    const count = new Map<string, number>()
    for (const { r } of on) for (const e of [r.a, r.b]) count.set(key(e), (count.get(key(e)) ?? 0) + 1)
    return on.flatMap(({ l, r }) => {
      const [crowdA, crowdB] = [count.get(key(r.a))! > 1, count.get(key(r.b))! > 1]
      const inOrder = placed.at[l.a].x <= placed.at[l.b].x ? [l.portA, l.portB] : [l.portB, l.portA]
      const both = inOrder.map((p) => p || '?').join(' › ')
      const any = l.portA || l.portB
      return [
        { id: l.id + ' a', p: r.a, text: crowdA ? '' : crowdB && any ? both : l.portA },
        { id: l.id + ' b', p: r.b, text: crowdB ? '' : crowdA && any ? both : l.portB },
      ].filter((x) => x.text)
    })
  })

  // Far away: larger names without the address, and titles that stay readable.
  const far = $derived(view.k < 0.6)
  const titleSize = $derived(Math.min(34, Math.max(13, 12 / view.k)))

  // Brings what was chosen out from under the panel, by as little as it takes.
  $effect(() => {
    const p = picked
    if (!p || !('node' in p)) return
    untrack(() => {
      const at = placed.at[p.node]
      const n = byId.get(p.node)
      if (!at || !n) return
      const phone = window.innerWidth <= 720
      const room = { w: size.w - (phone ? 0 : 344), h: phone ? size.h * 0.4 : size.h }
      const push = (from: number, long: number, all: number) =>
        from + long > all - 12 ? all - 12 - from - long : from < 12 ? 12 - from : 0
      const dx = push(at.x * view.k + view.x, widthOf(n) * view.k, room.w)
      const dy = push(at.y * view.k + view.y, H * view.k, room.h)
      if (dx || dy) {
        view.x += dx
        view.y += dy
        touched = true
      }
    })
  })

  const clampK = (k: number) => Math.min(2, Math.max(0.08, k))

  export function fit() {
    const pad = 32
    const k = clampK(Math.min(1, (size.w - 2 * pad) / bounds.w, (size.h - 2 * pad) / bounds.h))
    view = { k, x: (size.w - bounds.w * k) / 2 - bounds.x * k, y: (size.h - bounds.h * k) / 2 - bounds.y * k }
    touched = false
  }

  // Brings a node to the middle, near enough to read it.
  export function show(id: string) {
    const p = placed.at[id]
    if (!p) return
    const k = Math.max(view.k, 0.8)
    view = { k, x: size.w / 2 - (p.x + widthOf(byId.get(id)!) / 2) * k, y: size.h / 2 - (p.y + H / 2) * k }
    touched = true
  }

  function zoom(by: number, cx = size.w / 2, cy = size.h / 2) {
    const k = clampK(view.k * by)
    view = { k, x: cx - ((cx - view.x) * k) / view.k, y: cy - ((cy - view.y) * k) / view.k }
    touched = true
  }

  onMount(() => {
    const measure = () => {
      size = { w: box.clientWidth, h: box.clientHeight }
      if (!touched) fit()
    }
    measure() // the observer waits for the first frame, and a page in the background has none
    const o = new ResizeObserver(measure)
    o.observe(box)
    // Not passive: the page must not scroll along.
    const wheel = (e: WheelEvent) => {
      e.preventDefault()
      const r = box.getBoundingClientRect()
      zoom(Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015)), e.clientX - r.left, e.clientY - r.top)
    }
    box.addEventListener('wheel', wheel, { passive: false })
    return () => {
      o.disconnect()
      box.removeEventListener('wheel', wheel)
    }
  })
  $effect(() => {
    void bounds
    if (!touched) fit()
  })

  // One pointer moves the map or, while arranging, a node; two zoom.
  const pointers = new Map<number, { x: number; y: number }>()
  let drag: { id: string | null; pick: Pick; moved: boolean; x: number; y: number; from: MapPoint } | null = null
  let grabbing = $state(false)

  function down(e: PointerEvent) {
    if (e.button !== 0 || (e.target as Element).closest('button')) return
    const el = (e.target as Element).closest<SVGElement>('[data-node],[data-link]')
    const node = el?.dataset.node
    const line = el?.dataset.link
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pointers.size > 1) {
      drag = null
      return
    }
    const id = arranging && node ? node : null
    drag = {
      id,
      pick: node ? { node } : line ? { link: line } : null,
      moved: false,
      x: e.clientX,
      y: e.clientY,
      from: id ? { ...placed.at[id] } : { x: view.x, y: view.y },
    }
  }

  function move(e: PointerEvent) {
    const was = pointers.get(e.pointerId)
    if (!was) return
    if (pointers.size === 2) {
      const other = [...pointers].find(([id]) => id !== e.pointerId)![1]
      const r = box.getBoundingClientRect()
      const dist = (p: { x: number; y: number }) => Math.hypot(p.x - other.x, p.y - other.y)
      const now = { x: e.clientX, y: e.clientY }
      zoom(dist(now) / Math.max(1, dist(was)), (now.x + other.x) / 2 - r.left, (now.y + other.y) / 2 - r.top)
      view.x += (now.x - was.x) / 2
      view.y += (now.y - was.y) / 2
    } else if (drag) {
      const dx = e.clientX - drag.x
      const dy = e.clientY - drag.y
      if (!drag.moved && Math.hypot(dx, dy) < 4) return
      if (!drag.moved) {
        drag.moved = grabbing = true
        box.setPointerCapture(e.pointerId)
      }
      if (drag.id) onMove(drag.id, { x: Math.round(drag.from.x + dx / view.k), y: Math.round(drag.from.y + dy / view.k) })
      else {
        view.x = drag.from.x + dx
        view.y = drag.from.y + dy
      }
      touched = true
    }
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
  }

  function up(e: PointerEvent) {
    if (!pointers.delete(e.pointerId)) return
    if (drag && !drag.moved && e.type === 'pointerup') picked = drag.pick
    drag = null
    grabbing = false
  }

  function key(e: KeyboardEvent) {
    const step = 60
    const by: Record<string, () => void> = {
      ArrowLeft: () => (view.x += step),
      ArrowRight: () => (view.x -= step),
      ArrowUp: () => (view.y += step),
      ArrowDown: () => (view.y -= step),
      '+': () => zoom(1.25),
      '=': () => zoom(1.25),
      '-': () => zoom(0.8),
      '0': fit,
    }
    if (e.key === 'Escape') picked = null
    else if (by[e.key] && !e.ctrlKey && !e.metaKey) {
      by[e.key]()
      if (e.key !== '0') touched = true
      e.preventDefault()
    }
  }

  function choose(e: KeyboardEvent, p: Pick) {
    if (e.key !== 'Enter' && e.key !== ' ') return
    e.preventDefault()
    e.stopPropagation()
    picked = p
  }

  const cut = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1) + '…' : s)
  const label = (n: MapNode) =>
    n.kind === 'device' ? `${n.name}, ${stateText[stateOf(n) ?? 'unknown']}` : n.kind === 'shared' ? n.name : `${n.name}, not in the list`
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
<div
  class="canvas"
  class:grabbing
  class:arranging
  bind:this={box}
  role="application"
  aria-label="Network map. Arrow keys move it, plus and minus zoom, Tab goes through the devices."
  tabindex="0"
  onpointerdown={down}
  onpointermove={move}
  onpointerup={up}
  onpointercancel={up}
  onkeydown={key}
>
  <svg width={size.w} height={size.h}>
    <g transform="translate({view.x} {view.y}) scale({view.k})">
      {#each drawn as { l, mood, r } (l.id)}
        <g class="link {mood} {l.kind}" class:lit={isLit(l)} class:dim={lit && !isLit(l)} class:guess={l.guess}>
          <path d={r.d} />
          <path class="hit" d={r.d} data-link={l.id} />
        </g>
      {/each}
      {#each titles as t, i (i)}<text class="title" x={t.x} y={t.y - 14} style:font-size="{titleSize}px">{t.text}</text>{/each}
      {#each shown as n (n.id)}
        {@const p = placed.at[n.id]}
        {@const w = widthOf(n)}
        <g
          class="node {n.kind}"
          class:picked={picked && 'node' in picked && picked.node === n.id}
          class:dim={lit && !lit.has(n.id)}
          transform="translate({p.x} {p.y})"
          data-node={n.id}
          role="button"
          tabindex="0"
          aria-label={label(n)}
          onkeydown={(e) => choose(e, { node: n.id })}
        >
          {#if n.kind === 'shared'}
            <rect y={H / 2 - 14} width={w} height="28" rx="14" />
            <text class="sub" class:far x={w / 2} y={H / 2 + (far ? 6 : 4)} text-anchor="middle">{far ? 'Shared' : n.name}</text>
          {:else}
            <rect width={w} height={H} rx="8" />
            {#if n.kind === 'device'}<circle class="led {stateLed(stateOf(n))}" cx="14" cy={far ? 22 : 16} r={far ? 6 : 4} />{/if}
            {#if far}
              <text class="name far" x={n.kind === 'device' ? 26 : 12} y="29">{cut(n.name, n.kind === 'device' ? 14 : 15)}</text>
            {:else}
              <text class="name" x={n.kind === 'device' ? 26 : 12} y="20">{cut(n.name, n.kind === 'device' ? 21 : 23)}</text>
              <text class="sub" x={n.kind === 'device' ? 26 : 12} y="35">{cut(sub(n), n.kind === 'device' ? 23 : 25)}</text>
            {/if}
          {/if}
        </g>
      {/each}
      {#if !far}
        {#each ports as t (t.id)}
          <text class="port" x={t.p.x} y={t.p.y} text-anchor={t.p.end ? 'end' : 'start'}>{cut(t.text!, 18)}</text>
        {/each}
      {/if}
    </g>
  </svg>
  <div class="zoom">
    <button onclick={() => zoom(1.25)} aria-label="Zoom in" title="Zoom in"><Plus size={16} strokeWidth={1.5} /></button>
    <button onclick={() => zoom(0.8)} aria-label="Zoom out" title="Zoom out"><Minus size={16} strokeWidth={1.5} /></button>
    <button onclick={fit} aria-label="Show everything" title="Show everything"><Maximize size={16} strokeWidth={1.5} /></button>
  </div>
</div>

<style>
  .canvas {
    position: absolute;
    inset: 0;
    overflow: hidden;
    border-radius: inherit;
    cursor: grab;
    touch-action: none;
    user-select: none;
  }
  .canvas:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .canvas.grabbing {
    cursor: grabbing;
  }
  svg {
    display: block;
  }

  .link path {
    fill: none;
    stroke: var(--line);
    stroke-width: 1.5;
    stroke-linejoin: round;
    --line: color-mix(in srgb, var(--text-3) 70%, transparent);
  }
  .link.wireless path {
    stroke-dasharray: 1 5;
    stroke-linecap: round;
    stroke-width: 2;
  }
  .link.tunnel path {
    stroke-dasharray: 9 5;
  }
  .link.guess path {
    stroke-dasharray: 3 3;
    stroke-width: 1;
  }
  .link.old path {
    --line: color-mix(in srgb, var(--warning) 75%, transparent);
  }
  .link.busy path {
    --line: var(--warning);
    stroke-width: 2.5;
  }
  .link.down path {
    --line: var(--negative);
  }
  .link.lit path {
    stroke-width: 2.5;
  }
  .link.lit.ok path {
    --line: var(--accent);
  }
  .link path.hit,
  .link.lit path.hit {
    stroke: transparent;
    stroke-width: 12;
    stroke-dasharray: none;
    cursor: pointer;
  }

  .node {
    cursor: pointer;
    outline: none;
  }
  .arranging .node {
    cursor: move;
  }
  .node rect {
    fill: var(--surface);
    stroke: var(--border-strong);
  }
  .node:hover rect {
    fill: var(--raised);
  }
  .node.neighbor rect {
    fill: var(--bg);
    stroke-dasharray: 4 3;
    stroke: color-mix(in srgb, var(--text-3) 60%, transparent);
  }
  .node.shared rect {
    fill: var(--raised);
  }
  .node.picked rect,
  .node:focus-visible rect {
    stroke: var(--accent);
    stroke-width: 2;
    stroke-dasharray: none;
  }
  .dim {
    opacity: 0.3;
  }
  text {
    fill: var(--text);
    font: 500 13px var(--font);
    pointer-events: none;
  }
  text.title {
    fill: var(--text-3);
    font-weight: 400;
  }
  .name.far {
    font-size: 20px;
  }
  .shared text.sub.far {
    font-size: 18px;
  }
  .neighbor .name {
    fill: var(--text-2);
    font-weight: 400;
  }
  text.sub {
    fill: var(--text-3);
    font: 400 11px var(--mono);
  }
  .shared text.sub {
    font: 400 12px var(--font);
  }
  text.port {
    fill: var(--text-2);
    font: 400 11px var(--mono);
    paint-order: stroke;
    stroke: var(--bg-deep);
    stroke-width: 4px;
  }
  .led {
    fill: var(--text-3);
    opacity: 0.6;
  }
  .led.on {
    fill: var(--positive);
    opacity: 1;
  }
  .led.warn {
    fill: var(--warning);
    opacity: 1;
  }
  .led.fault {
    fill: var(--negative);
    opacity: 1;
  }

  .zoom {
    position: absolute;
    left: 12px;
    bottom: 12px;
    display: flex;
    gap: 4px;
  }
  .zoom button {
    width: 32px;
    height: 32px;
    padding: 0;
    justify-content: center;
    background: var(--surface);
  }
  @media (pointer: coarse) {
    .zoom button {
      width: 40px;
      height: 40px;
    }
  }
</style>
