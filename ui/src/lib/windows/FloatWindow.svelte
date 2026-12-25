<script lang="ts">
  // One window on the desk: a title bar to move it by, edges and corners to size it by, a double click to fill
  // the desk. Keys on the focused title bar: arrows move, Shift+arrows size.
  import type { Snippet } from 'svelte'
  import { Maximize2, Minimize2, X } from '@lucide/svelte'
  import { MIN_H, MIN_W, type Desk, type Geom, type Win } from './desk.svelte'

  let {
    desk,
    win,
    title,
    z,
    front,
    onFocus,
    onClose,
    children,
  }: {
    desk: Desk
    win: Win
    title: string
    z: number
    front: boolean
    onFocus: () => void
    onClose: () => void
    children: Snippet
  } = $props()

  const g = $derived(desk.shown(win))
  let dragging = $state(false)

  type Edges = { l: boolean; r: boolean; t: boolean; b: boolean }
  const MOVE: Edges = { l: true, r: true, t: true, b: true }
  const HANDLES: [string, Edges][] = [
    ['n', { l: false, r: false, t: true, b: false }],
    ['s', { l: false, r: false, t: false, b: true }],
    ['e', { l: false, r: true, t: false, b: false }],
    ['w', { l: true, r: false, t: false, b: false }],
    ['ne', { l: false, r: true, t: true, b: false }],
    ['nw', { l: true, r: false, t: true, b: false }],
    ['se', { l: false, r: true, t: false, b: true }],
    ['sw', { l: true, r: false, t: false, b: true }],
  ]

  // A move or resize: the geometry at the start plus how far the pointer went, snapped, kept on the desk.
  function next(start: Geom, dx: number, dy: number, e: Edges, snap = true): Geom {
    const pull = (g: Geom) => (snap ? desk.snap(win.key, g, e) : g)
    const W = desk.width
    const H = desk.height
    if (e.l && e.r && e.t && e.b) {
      const s = pull({ ...start, x: start.x + dx, y: start.y + dy })
      return { ...s, x: Math.min(Math.max(s.x, 0), W - s.w), y: Math.min(Math.max(s.y, 0), H - s.h) }
    }
    let { x, y, w, h } = start
    if (e.r) w = Math.min(Math.max(start.w + dx, MIN_W), W - x)
    if (e.b) h = Math.min(Math.max(start.h + dy, MIN_H), H - y)
    if (e.l) {
      const nx = Math.min(Math.max(start.x + dx, 0), start.x + start.w - MIN_W)
      w = start.w + start.x - nx
      x = nx
    }
    if (e.t) {
      const ny = Math.min(Math.max(start.y + dy, 0), start.y + start.h - MIN_H)
      h = start.h + start.y - ny
      y = ny
    }
    const s = pull({ x, y, w, h })
    return {
      x: Math.max(s.x, 0),
      y: Math.max(s.y, 0),
      w: Math.min(s.w, W - Math.max(s.x, 0)),
      h: Math.min(s.h, H - Math.max(s.y, 0)),
    }
  }

  function drag(ev: PointerEvent, e: Edges) {
    if (ev.button !== 0 || (win.max && e === MOVE)) return
    ev.preventDefault()
    const start = g
    const sx = ev.clientX
    const sy = ev.clientY
    let moved = false
    dragging = true
    const move = (m: PointerEvent) => {
      if (!moved && Math.abs(m.clientX - sx) + Math.abs(m.clientY - sy) < 3) return // a click is not a move
      moved = true
      desk.place(win.key, next(start, m.clientX - sx, m.clientY - sy, e))
    }
    const up = () => {
      dragging = false
      removeEventListener('pointermove', move)
      removeEventListener('pointerup', up)
      removeEventListener('pointercancel', up)
      if (moved) desk.remember(win.key)
    }
    addEventListener('pointermove', move)
    addEventListener('pointerup', up)
    addEventListener('pointercancel', up)
  }

  function keys(ev: KeyboardEvent) {
    const d = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[ev.key]
    if (!d || ev.target !== ev.currentTarget || win.max) return
    ev.preventDefault()
    const step = 16
    const edges: Edges = ev.shiftKey ? { l: false, r: true, t: false, b: true } : MOVE
    desk.place(win.key, next(g, d[0] * step, d[1] * step, edges, false)) // keys move in even steps, no pulling
    desk.remember(win.key)
  }
</script>

<section
  class="win"
  class:front
  class:max={win.max}
  class:dragging
  style:left="{g.x}px"
  style:top="{g.y}px"
  style:width="{g.w}px"
  style:height="{g.h}px"
  style:z-index={z}
  style:--win-h="{g.h}px"
  aria-label={title}
  onpointerdowncapture={onFocus}
  onfocusin={onFocus}
>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_static_element_interactions -->
  <header
    class="bar"
    tabindex="0"
    title="Drag to move · double-click to {win.max ? 'restore' : 'fill the desk'}"
    onpointerdown={(e) => drag(e, MOVE)}
    ondblclick={(e) => (e.target as HTMLElement).closest('button') || desk.toggleMax(win.key)}
    onkeydown={keys}
  >
    <span class="name">{title}</span>
    <button
      class="quiet icon"
      onpointerdown={(e) => e.stopPropagation()}
      onclick={() => desk.toggleMax(win.key)}
      aria-label={win.max ? `Restore ${title}` : `Fill the desk with ${title}`}
      title={win.max ? 'Restore' : 'Fill the desk'}
    >
      {#if win.max}<Minimize2 size={14} strokeWidth={1.5} />{:else}<Maximize2 size={14} strokeWidth={1.5} />{/if}
    </button>
    <button
      class="quiet icon"
      onpointerdown={(e) => e.stopPropagation()}
      onclick={onClose}
      aria-label="Close {title}"
      title="Close"
    >
      <X size={16} strokeWidth={1.5} />
    </button>
  </header>
  <div class="win-body">
    {@render children()}
  </div>
  {#if !win.max}
    {#each HANDLES as [name, edges] (name)}
      <div class="h {name}" aria-hidden="true" onpointerdown={(e) => drag(e, edges)}></div>
    {/each}
  {/if}
</section>

<style>
  .win {
    position: absolute;
    display: flex;
    flex-direction: column;
    min-width: 0;
    background: var(--bg);
    border: 1px solid var(--border-strong);
    border-radius: var(--r-card);
    box-shadow: 0 8px 24px rgb(0 0 0 / 0.28);
    /* no overflow: hidden here, it would clip the sizing strips out of the rounded corners */
  }
  .win.front {
    border-color: color-mix(in srgb, var(--text) 22%, transparent);
    box-shadow: 0 12px 40px rgb(0 0 0 / 0.42);
  }
  .win.max,
  .win.max .bar,
  .win.max .win-body {
    border-radius: 0;
  }
  .win.dragging {
    user-select: none;
  }
  .bar {
    flex: none;
    display: flex;
    align-items: center;
    gap: 4px;
    height: 40px;
    padding: 0 6px 0 16px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
    border-radius: calc(var(--r-card) - 1px) calc(var(--r-card) - 1px) 0 0;
    cursor: grab;
    user-select: none;
    touch-action: none;
  }
  .win.max .bar {
    cursor: default;
  }
  .dragging .bar {
    cursor: grabbing;
  }
  .bar:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text-2);
    font-weight: 500;
  }
  .front .name {
    color: var(--text);
  }
  .icon {
    width: 28px;
    height: 28px;
    padding: 0;
    justify-content: center;
    cursor: pointer;
  }
  .win-body {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 16px;
    container-type: inline-size;
    border-radius: 0 0 calc(var(--r-card) - 1px) calc(var(--r-card) - 1px);
  }
  /* Edges and corners to size the window by: thin strips over the border. */
  .h {
    position: absolute;
    z-index: 2;
    touch-action: none;
  }
  .n,
  .s {
    left: 12px;
    right: 12px;
    height: 8px;
    cursor: ns-resize;
  }
  .n {
    top: -4px;
  }
  .s {
    bottom: -4px;
  }
  .e,
  .w {
    top: 12px;
    bottom: 12px;
    width: 8px;
    cursor: ew-resize;
  }
  .e {
    right: -4px;
  }
  .w {
    left: -4px;
  }
  .ne,
  .nw,
  .se,
  .sw {
    width: 16px;
    height: 16px;
  }
  .ne {
    top: -4px;
    right: -4px;
    cursor: nesw-resize;
  }
  .sw {
    bottom: -4px;
    left: -4px;
    cursor: nesw-resize;
  }
  .nw {
    top: -4px;
    left: -4px;
    cursor: nwse-resize;
  }
  .se {
    bottom: -4px;
    right: -4px;
    cursor: nwse-resize;
  }
</style>
