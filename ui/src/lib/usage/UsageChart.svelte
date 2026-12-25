<script lang="ts">
  // Data used per hour, day or month: received at the bottom of each bar, sent on top of it.
  import type { UsagePoint } from '../api'
  import { bytes } from '../format'

  let {
    points,
    short,
    long,
    height = 260,
  }: {
    points: UsagePoint[]
    short: (p: UsagePoint) => string // axis label
    long: (p: UsagePoint) => string // hover label
    height?: number
  } = $props()

  let width = $state(640)
  let hover = $state<number | null>(null)
  const pad = { top: 12, right: 8, bottom: 28, left: 64 }
  const GAP = 2 // between bars and between the two parts of a bar

  // Steps of 1, 2, 2.5 or 5 in the unit bytes() shows, so the scale reads "5 MB, 10 MB, 15 MB".
  const scale = $derived.by(() => {
    const top = Math.max(1, ...points.map((p) => p.rx + p.tx))
    let unit = 1
    while (top / unit >= 1024) unit *= 1024
    const raw = top / unit / 4
    const mag = 10 ** Math.floor(Math.log10(raw))
    const step = ([1, 2, 2.5, 5, 10].find((m) => raw <= m * mag) ?? 10) * mag * unit
    const hi = Math.max(step, Math.ceil(top / step) * step)
    const ticks: number[] = []
    for (let v = 0; v <= hi + step / 2; v += step) ticks.push(v)
    return { hi, ticks }
  })

  const plotW = $derived(Math.max(1, width - pad.left - pad.right))
  const plotH = $derived(height - pad.top - pad.bottom)
  const base = $derived(pad.top + plotH)
  const slot = $derived(plotW / Math.max(1, points.length))
  const barW = $derived(Math.max(2, Math.min(slot - GAP, 40)))
  const h = (v: number) => (v / scale.hi) * plotH
  const cx = (i: number) => pad.left + slot * (i + 0.5)
  // Every n-th label, so they do not run into each other.
  const every = $derived(Math.max(1, Math.ceil(64 / slot)))

  // A bar part with rounded top corners.
  function top(x: number, y: number, w: number, hh: number): string {
    const r = Math.min(3, w / 2, hh)
    return `M${x} ${y + hh}V${y + r}Q${x} ${y} ${x + r} ${y}H${x + w - r}Q${x + w} ${y} ${x + w} ${y + r}V${y + hh}Z`
  }

  const picked = $derived(hover === null ? null : points[hover])
</script>

<div class="chart" bind:clientWidth={width}>
  <p class="readout" aria-live="polite">
    {#if picked}
      <span>{long(picked)}</span>
      <span class="mono">received {bytes(picked.rx)} · sent {bytes(picked.tx)} · total {bytes(picked.rx + picked.tx)}</span>
    {:else}
      <span class="muted">Point at a bar for its numbers</span>
    {/if}
  </p>
  <svg {width} {height} role="img" aria-label="Data used, {points.length} bars" onmouseleave={() => (hover = null)}>
    {#each scale.ticks as t (t)}
      <line class="grid" x1={pad.left} x2={width - pad.right} y1={base - h(t)} y2={base - h(t)} />
      <text class="axis" x={pad.left - 10} y={base - h(t) + 4} text-anchor="end">{bytes(t)}</text>
    {/each}

    {#each points as p, i (p.time)}
      {@const x = cx(i) - barW / 2}
      {@const hr = h(p.rx)}
      {@const ht = h(p.tx)}
      <g class:dim={hover !== null && hover !== i}>
        {#if hr > 0}
          {#if ht >= 1}
            <rect class="rx" {x} y={base - hr} width={barW} height={hr} />
          {:else}
            <path class="rx" d={top(x, base - hr, barW, hr)} />
          {/if}
        {/if}
        {#if ht >= 1}
          <path class="tx" d={top(x, base - hr - ht - (hr > 0 ? GAP : 0), barW, ht)} />
        {/if}
      </g>
      {#if i % every === 0}
        <text class="axis" class:on={hover === i} x={cx(i)} y={height - 8} text-anchor="middle">{short(p)}</text>
      {/if}
    {/each}
    {#each points as _p, i (i)}
      <rect class="hit" x={pad.left + slot * i} y={pad.top} width={slot} height={plotH} role="presentation" onmouseenter={() => (hover = i)} />
    {/each}
  </svg>
  <div class="legend">
    <span><i class="sw-rx"></i>Received</span>
    <span><i class="sw-tx"></i>Sent</span>
  </div>
</div>

<style>
  .chart {
    width: 100%;
  }
  svg {
    display: block;
    overflow: visible;
  }
  .readout {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    min-height: 20px;
    margin-bottom: 8px;
    font-size: 13px;
  }
  .readout .mono {
    font-size: 13px;
  }
  .grid {
    stroke: var(--border);
    shape-rendering: crispEdges;
  }
  .axis {
    fill: var(--text-3);
    font: 400 12px var(--mono);
  }
  .axis.on {
    fill: var(--text);
  }
  .rx {
    fill: var(--accent);
  }
  .tx {
    fill: var(--text-3);
  }
  g {
    transition: opacity var(--fast) var(--ease);
  }
  g.dim {
    opacity: 0.45;
  }
  .hit {
    fill: transparent;
  }
  .legend {
    display: flex;
    gap: 16px;
    margin-top: 8px;
    padding-left: 64px;
    color: var(--text-2);
    font-size: 13px;
  }
  .legend span {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .legend i {
    width: 10px;
    height: 10px;
    border-radius: 2px;
  }
  .sw-rx {
    background: var(--accent);
  }
  .sw-tx {
    background: var(--text-3);
  }
</style>
