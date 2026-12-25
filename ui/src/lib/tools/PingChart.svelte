<script lang="ts">
  // One bar per packet: its reply time, or a mark when it was lost. The newest packets that fit are shown.
  import { clock } from '../format'
  import type { Packet } from './tools.svelte'

  let { packets, height = 200 }: { packets: Packet[]; height?: number } = $props()

  let width = $state(640)
  let hover = $state<number | null>(null)
  const pad = { top: 12, right: 8, bottom: 24, left: 48 }
  const SLOT = 7 // bar 5 + gap 2

  const fit = $derived(Math.max(10, Math.floor((width - pad.left - pad.right) / SLOT)))
  const shown = $derived(packets.slice(-fit))
  const lost = $derived(shown.filter((p) => p.ms === null).length)

  const scale = $derived.by(() => {
    const top = Math.max(1, ...shown.map((p) => p.ms ?? 0)) * 1.1
    const raw = top / 4
    const mag = 10 ** Math.floor(Math.log10(raw))
    const n = raw / mag
    const step = (n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10) * mag
    const hi = Math.ceil(top / step) * step
    const ticks: number[] = []
    for (let v = 0; v <= hi + step / 2; v += step) ticks.push(+v.toFixed(6))
    return { hi, ticks }
  })

  const plotH = $derived(height - pad.top - pad.bottom)
  const y = (v: number) => pad.top + (1 - v / scale.hi) * plotH
  const x = (i: number) => pad.left + i * SLOT
  const base = $derived(pad.top + plotH)

  // A bar with rounded top corners, anchored to the baseline.
  function bar(i: number, ms: number): string {
    const x0 = x(i) + 1
    const w = SLOT - 2
    const top = Math.min(y(ms), base - 2)
    const r = Math.min(2, w / 2, base - top)
    return `M${x0} ${base}V${top + r}Q${x0} ${top} ${x0 + r} ${top}H${x0 + w - r}Q${x0 + w} ${top} ${x0 + w} ${top + r}V${base}Z`
  }

  const fmt = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(1))
  const picked = $derived(hover === null ? null : shown[hover])
</script>

<div class="chart" bind:clientWidth={width}>
  <p class="readout" aria-live="polite">
    {#if picked}
      <span class="mono">{clock(new Date(picked.t))}</span>
      {#if picked.ms === null}<span class="lost-text">Lost</span>{:else}<span class="mono">{fmt(picked.ms)} ms</span>{/if}
    {:else}
      <span class="muted">{shown.length} packets{lost ? `, ${lost} lost` : ''}. Point at a bar for its time</span>
    {/if}
  </p>
  <svg
    {width}
    {height}
    role="img"
    aria-label="Reply time of the last {shown.length} packets{lost ? `, ${lost} lost` : ''}"
    onmouseleave={() => (hover = null)}
  >
    {#each scale.ticks as t (t)}
      <line class="grid" x1={pad.left} x2={width - pad.right} y1={y(t)} y2={y(t)} />
      <text class="axis" x={pad.left - 10} y={y(t) + 4} text-anchor="end">{t}</text>
    {/each}

    {#each shown as p, i (p.t + ':' + i)}
      {#if p.ms === null}
        <rect class="lost" x={x(i) + 1} y={pad.top} width={SLOT - 2} height={plotH} />
        <rect class="lost-mark" x={x(i) + 1} y={base - 3} width={SLOT - 2} height="3" rx="1" />
      {:else}
        <path class="bar" class:on={hover === i} d={bar(i, p.ms)} />
      {/if}
    {/each}
    {#each shown as _p, i (i)}
      <rect class="hit" x={x(i)} y={pad.top} width={SLOT} height={plotH} role="presentation" onmouseenter={() => (hover = i)} />
    {/each}

    {#if shown.length}
      <text class="axis" x={pad.left} y={height - 6}>{clock(new Date(shown[0].t))}</text>
      <text class="axis" x={x(shown.length - 1) + SLOT} y={height - 6} text-anchor="end">{clock(new Date(shown[shown.length - 1].t))}</text>
    {/if}
  </svg>
  <div class="legend">
    <span><i class="sw-reply"></i>Reply time</span>
    <span><i class="sw-lost"></i>Lost packet</span>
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
    gap: 12px;
    min-height: 20px;
    margin-bottom: 8px;
    font-size: 13px;
  }
  .readout .mono {
    font-size: 13px;
  }
  .lost-text {
    color: var(--negative);
  }
  .grid {
    stroke: var(--border);
    shape-rendering: crispEdges;
  }
  .axis {
    fill: var(--text-3);
    font: 400 12px var(--mono);
  }
  .bar {
    fill: var(--accent);
  }
  .bar.on {
    fill: var(--text);
  }
  .lost {
    fill: var(--negative);
    opacity: 0.12;
  }
  .lost-mark {
    fill: var(--negative);
  }
  .hit {
    fill: transparent;
  }
  .legend {
    display: flex;
    gap: 16px;
    margin-top: 8px;
    padding-left: 48px;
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
  .sw-reply {
    background: var(--accent);
  }
  .sw-lost {
    background: var(--negative);
  }
</style>
