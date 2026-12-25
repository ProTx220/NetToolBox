<script lang="ts" module>
  export interface Point {
    t: number // ms
    v: number
  }

  export interface Series {
    label: string
    points: Point[]
    lead?: boolean // the one series in the accent; the others stay neutral
  }
</script>

<script lang="ts">
  // Live line chart: the screen's one rich moment. The leading series takes the accent and an area;
  // others are neutral lines. Grid and labels stay muted.
  let {
    series,
    windowSec = 300,
    minSec = 60,
    height = 280,
    domain,
    format = (v: number) => v.toFixed(Math.abs(v) >= 100 ? 0 : 1),
    axisFormat,
  }: {
    series: Series[]
    windowSec?: number
    minSec?: number // the shortest window, and its step as the data grows
    height?: number
    domain?: [number, number] // fixed range (e.g. signal); default: 0 .. max of the data
    format?: (v: number) => string
    axisFormat?: (v: number) => string
  } = $props()

  let width = $state(640)
  const pad = { top: 16, right: 16, bottom: 28, left: 56 }

  const all = $derived(series.flatMap((s) => s.points))
  const now = $derived(all.length ? Math.max(...all.map((p) => p.t)) : Date.now())
  // The window grows with the data (from minSec up to windowSec), so a fresh chart is not a sliver.
  const span = $derived.by(() => {
    const first = all.length ? Math.min(...all.map((p) => p.t)) : now
    const have = (now - first) / 1000
    return Math.min(windowSec, Math.max(minSec, Math.ceil(have / minSec) * minSec))
  })
  const from = $derived(now - span * 1000)
  const visible = $derived(series.map((s) => ({ ...s, points: s.points.filter((p) => p.t >= from) })))

  // Grid lines on round values.
  const scale = $derived.by(() => {
    const vals = visible.flatMap((s) => s.points.map((p) => p.v))
    let lo = domain ? domain[0] : 0
    let hi = domain ? domain[1] : Math.max(1, ...vals) * 1.15
    if (domain && vals.length) {
      lo = Math.min(lo, ...vals)
      hi = Math.max(hi, ...vals)
    }
    const step = niceStep((hi - lo) / 4)
    lo = Math.floor(lo / step) * step
    hi = Math.ceil(hi / step) * step
    const ticks: number[] = []
    for (let v = lo; v <= hi + step / 2; v += step) ticks.push(+v.toFixed(6))
    return { lo, hi, ticks }
  })

  const x = (t: number) => pad.left + ((t - from) / (span * 1000)) * (width - pad.left - pad.right)
  const y = (v: number) => pad.top + (1 - (v - scale.lo) / (scale.hi - scale.lo || 1)) * (height - pad.top - pad.bottom)

  const pathOf = (pts: Point[]) => pts.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)} ${y(p.v).toFixed(1)}`).join('')
  const lead = $derived(visible.find((s) => s.lead) ?? visible[0])
  const area = $derived.by(() => {
    if (!lead || lead.points.length < 2 || domain) return ''
    const p = lead.points
    const base = y(Math.max(scale.lo, 0))
    return `${pathOf(p)}L${x(p[p.length - 1].t).toFixed(1)} ${base}L${x(p[0].t).toFixed(1)} ${base}Z`
  })
  const last = $derived(lead && lead.points.length ? lead.points[lead.points.length - 1] : null)

  function niceStep(raw: number): number {
    if (!(raw > 0)) return 1
    const p = 10 ** Math.floor(Math.log10(raw))
    const n = raw / p
    return (n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10) * p
  }
  const axis = $derived(axisFormat ?? format)
</script>

<div class="chart" bind:clientWidth={width}>
  <svg {width} {height} role="img" aria-label={series.map((s) => s.label).join(', ')}>
    {#each scale.ticks as t (t)}
      <line class="grid" x1={pad.left} x2={width - pad.right} y1={y(t)} y2={y(t)} />
      <text class="axis" x={pad.left - 12} y={y(t) + 4} text-anchor="end">{axis(t)}</text>
    {/each}
    <text class="axis" x={pad.left} y={height - 8}>−{span >= 60 ? `${+(span / 60).toFixed(1)} min` : `${span} s`}</text>
    <text class="axis" x={width - pad.right} y={height - 8} text-anchor="end">now</text>

    {#if area}<path class="area" d={area} />{/if}
    {#each visible as s (s.label)}
      {#if s.points.length > 1 && s !== lead}<path class="line quiet" d={pathOf(s.points)} />{/if}
    {/each}
    {#if lead && lead.points.length > 1}<path class="line" d={pathOf(lead.points)} />{/if}
    {#if last}
      <circle class="dot" cx={x(last.t)} cy={y(last.v)} r="3.5" />
      <text class="value" x={x(last.t) - 10} y={y(last.v) - 12} text-anchor="end">{format(last.v)}</text>
    {/if}
  </svg>
  {#if series.length > 1}
    <div class="legend">
      {#each series as s (s.label)}
        <span><i class:lead={s === (series.find((x) => x.lead) ?? series[0])}></i>{s.label}</span>
      {/each}
    </div>
  {/if}
</div>

<style>
  .chart {
    width: 100%;
  }
  svg {
    display: block;
    overflow: visible;
  }
  .grid {
    stroke: var(--border);
    stroke-width: 1;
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
  .area {
    fill: var(--accent-soft);
  }
  .dot {
    fill: var(--accent);
    stroke: var(--surface);
    stroke-width: 2;
  }
  .value {
    fill: var(--text);
    font: 500 13px var(--mono);
  }
  .legend {
    display: flex;
    gap: 16px;
    margin-top: 8px;
    padding-left: 56px;
    color: var(--text-2);
    font-size: 13px;
  }
  .legend span {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .legend i {
    width: 12px;
    height: 2px;
    border-radius: 1px;
    background: var(--text-3);
  }
  .legend i.lead {
    background: var(--accent);
  }
</style>
