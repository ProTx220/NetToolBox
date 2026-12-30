<script lang="ts">
  // One value of a device over time: the line is the average of each step, the band reaches to its worst
  // moment. All charts of the page share the time that is pointed at.
  import type { TrendSeries } from '../api'
  import { timeTicks, type Happened } from './trends'

  export interface Line {
    label: string
    data: TrendSeries
    lead?: boolean
  }

  let {
    from,
    step,
    count,
    lines,
    domain,
    height = 180,
    axis,
    events,
    hover = $bindable(null),
    onZoom,
  }: {
    from: number
    step: number
    count: number
    lines: Line[]
    domain?: [number, number] // at least this range; without it the scale begins at 0
    height?: number
    axis: (v: number) => string
    events: Happened[]
    hover: number | null // number of the step
    onZoom: (from: number, to: number) => void
  } = $props()

  let width = $state(480)
  let dragged = $state<{ a: number; b: number } | null>(null)
  const pad = { top: 8, right: 4, bottom: 24, left: 48 }
  const to = $derived(from + count * step)
  const plotW = $derived(Math.max(1, width - pad.left - pad.right))
  const base = $derived(height - pad.bottom)
  const lead = $derived(lines.find((l) => l.lead) ?? lines[0])

  function nice(raw: number): number {
    if (!(raw > 0)) return 1
    const p = 10 ** Math.floor(Math.log10(raw))
    const n = raw / p
    return (n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10) * p
  }

  const scale = $derived.by(() => {
    let lo = domain ? domain[0] : 0
    let hi = domain ? domain[1] : 0
    for (const l of lines)
      for (const list of [l.data.avg, l.data.peak])
        for (const v of list)
          if (v !== null) {
            if (v < lo) lo = v
            if (v > hi) hi = v
          }
    if (hi <= lo) hi = lo + 1
    const s = nice((hi - lo) / 3)
    lo = Math.floor(lo / s) * s
    hi = Math.ceil(hi / s - 1e-9) * s
    const ticks: number[] = []
    for (let v = lo; v <= hi + s / 2; v += s) ticks.push(+v.toFixed(6))
    return { lo, hi, ticks }
  })

  const x = (t: number) => pad.left + ((t - from) / (to - from)) * plotW
  const mid = (i: number) => x(from + (i + 0.5) * step)
  const y = (v: number) => pad.top + (1 - (v - scale.lo) / (scale.hi - scale.lo)) * (base - pad.top)
  const p = (i: number, v: number) => `${mid(i).toFixed(1)} ${y(v).toFixed(1)}`

  // Runs of steps with a value: nothing is drawn where nothing was measured.
  function runs(list: (number | null)[]): [number, number][] {
    const out: [number, number][] = []
    let at = -1
    for (let i = 0; i <= list.length; i++) {
      const has = i < list.length && list[i] !== null
      if (has && at < 0) at = i
      if (!has && at >= 0) {
        out.push([at, i])
        at = -1
      }
    }
    return out
  }

  function line(list: (number | null)[]): string {
    return runs(list)
      .map(([a, b]) => {
        let d = `M${p(a, list[a]!)}`
        if (b - a === 1) return d + 'h0.01' // a round dot
        for (let i = a + 1; i < b; i++) d += `L${p(i, list[i]!)}`
        return d
      })
      .join('')
  }

  function band(s: TrendSeries): string {
    return runs(s.avg)
      .filter(([a, b]) => b - a > 1)
      .map(([a, b]) => {
        let d = `M${p(a, s.peak[a]!)}`
        for (let i = a + 1; i < b; i++) d += `L${p(i, s.peak[i]!)}`
        for (let i = b - 1; i >= a; i--) d += `L${p(i, s.avg[i]!)}`
        return d + 'Z'
      })
      .join('')
  }

  const ticks = $derived(timeTicks(from, to, Math.max(2, Math.floor(plotW / 76))))
  const away = $derived(events.filter((e) => e.kind === 'away' || e.kind === 'planned'))
  const marks = $derived(events.filter((e) => e.kind === 'restart' || e.kind === 'firmware'))

  const stepAt = (e: PointerEvent) => {
    const r = (e.currentTarget as Element).getBoundingClientRect()
    return Math.min(count - 1, Math.max(0, Math.floor(((e.clientX - r.left - pad.left) / plotW) * count)))
  }
  function down(e: PointerEvent) {
    if (e.pointerType !== 'mouse' || e.button !== 0) return // a finger scrolls the page
    const i = stepAt(e)
    dragged = { a: i, b: i }
    ;(e.currentTarget as Element).setPointerCapture(e.pointerId)
  }
  function move(e: PointerEvent) {
    hover = stepAt(e)
    if (dragged) dragged.b = hover
  }
  function up() {
    const d = dragged
    dragged = null
    if (!d || Math.abs(d.a - d.b) < 3) return
    onZoom(from + Math.min(d.a, d.b) * step, from + (Math.max(d.a, d.b) + 1) * step)
  }
</script>

<div class="chart" bind:clientWidth={width}>
  <svg
    {width}
    {height}
    role="img"
    aria-label={lines.map((l) => l.label).join(', ')}
    onpointerdown={down}
    onpointermove={move}
    onpointerup={up}
    onpointercancel={() => (dragged = null)}
    onpointerleave={() => !dragged && (hover = null)}
  >
    <rect class="hit" x={0} y={0} {width} {height} />
    {#each away as e (e.t)}
      {@const a = Math.max(pad.left, x(e.t))}
      <rect class={e.kind} x={a} y={pad.top} width={Math.max(2, Math.min(width - pad.right, x(e.end ?? to)) - a)} height={base - pad.top} />
    {/each}
    {#each scale.ticks as t (t)}
      <line class="grid" x1={pad.left} x2={width - pad.right} y1={y(t)} y2={y(t)} />
      <text class="axis" x={pad.left - 8} y={y(t) + 4} text-anchor="end">{axis(t)}</text>
    {/each}
    {#each ticks as t (t.t)}
      {#if x(t.t) > pad.left + 20 && x(t.t) < width - 24}
        <text class="axis" x={x(t.t)} y={height - 6} text-anchor="middle">{t.label}</text>
      {/if}
    {/each}
    {#each marks as m, i (i)}
      {@const at = x((m.t + (m.end ?? m.t)) / 2)}
      <line class="mark" x1={at} x2={at} y1={pad.top} y2={base} />
    {/each}
    <path class="band" d={band(lead.data)} />
    {#each lines as l (l.label)}
      {#if l !== lead}<path class="line quiet" d={line(l.data.avg)} />{/if}
    {/each}
    <path class="line" d={line(lead.data.avg)} />
    {#if dragged && dragged.a !== dragged.b}
      {@const a = mid(Math.min(dragged.a, dragged.b))}
      <rect class="pick" x={a} y={pad.top} width={mid(Math.max(dragged.a, dragged.b)) - a} height={base - pad.top} />
    {:else if hover !== null && hover < count}
      <line class="cross" x1={mid(hover)} x2={mid(hover)} y1={pad.top} y2={base} />
      {#each lines as l (l.label)}
        {@const v = l.data.avg[hover]}
        {#if v !== null && v !== undefined}<circle class="dot" class:quiet={l !== lead} cx={mid(hover)} cy={y(v)} r="4" />{/if}
      {/each}
    {/if}
  </svg>
</div>

<style>
  .chart {
    width: 100%;
  }
  svg {
    display: block;
    user-select: none;
  }
  .hit {
    fill: transparent;
  }
  .grid {
    stroke: var(--border);
    shape-rendering: crispEdges;
  }
  .axis {
    fill: var(--text-3);
    font: 400 12px var(--mono);
  }
  .line {
    fill: none;
    stroke: var(--accent);
    stroke-width: 1.75;
    stroke-linejoin: round;
    stroke-linecap: round;
  }
  .line.quiet {
    stroke: var(--text-3);
    stroke-width: 1.5;
  }
  .band {
    fill: var(--accent-soft);
    /* The edge keeps a burst of a single step in sight. */
    stroke: color-mix(in srgb, var(--accent) 45%, transparent);
    stroke-width: 1;
    stroke-linejoin: round;
  }
  .away {
    fill: var(--negative);
    opacity: 0.18;
  }
  .planned {
    fill: var(--text-3);
    opacity: 0.18;
  }
  .mark {
    stroke: var(--warning);
    stroke-dasharray: 3 3;
  }
  .cross {
    stroke: var(--border-strong);
    stroke-width: 1;
  }
  .dot {
    fill: var(--accent);
    stroke: var(--surface);
    stroke-width: 2;
  }
  .dot.quiet {
    fill: var(--text-3);
  }
  .pick {
    fill: var(--text-3);
    opacity: 0.25;
  }
</style>
