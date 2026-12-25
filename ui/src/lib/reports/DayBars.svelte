<script lang="ts">
  // How long devices were away on each day, all of them together.
  import type { ReportLine } from '../api'
  import { dayText, lasted, percent } from './reports'

  let { days }: { days: ReportLine[] } = $props()

  let width = $state(640)
  let hover = $state<number | null>(null)
  const height = 180
  const pad = { top: 8, right: 8, bottom: 26, left: 64 }

  // Steps people count time in, in seconds.
  const STEPS = [15, 30, 60, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400]
  const scale = $derived.by(() => {
    const top = Math.max(15, ...days.map((d) => d.down))
    const step = STEPS.find((s) => top / s <= 4) ?? Math.ceil(top / 4 / 86400) * 86400
    const hi = Math.ceil(top / step) * step
    return { hi, ticks: Array.from({ length: hi / step + 1 }, (_, i) => i * step) }
  })
  const axis = (sec: number) => {
    if (sec === 0) return '0'
    if (sec < 60) return `${sec} s`
    if (sec < 3600) return `${sec / 60} min`
    return sec < 86400 * 2 ? `${sec / 3600} h` : `${sec / 86400} d`
  }

  const base = height - pad.bottom
  const slot = $derived(Math.max(1, width - pad.left - pad.right) / Math.max(1, days.length))
  const barW = $derived(Math.max(1, Math.min(slot - 2, 24)))
  const h = (v: number) => (v > 0 ? Math.max(1, (v / scale.hi) * (base - pad.top)) : 0)
  const cx = (i: number) => pad.left + slot * (i + 0.5)
  const every = $derived(Math.max(1, Math.ceil(56 / slot)))
  const picked = $derived(hover === null ? null : days[hover])

  function bar(x: number, w: number, hh: number): string {
    const r = Math.min(4, w / 2, hh)
    return `M${x} ${base}V${base - hh + r}Q${x} ${base - hh} ${x + r} ${base - hh}H${x + w - r}Q${x + w} ${base - hh} ${x + w} ${base - hh + r}V${base}Z`
  }
  function key(e: KeyboardEvent) {
    const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key]
    if (!step) return
    e.preventDefault()
    hover = Math.min(days.length - 1, Math.max(0, (hover ?? (step > 0 ? -1 : days.length)) + step))
  }
</script>

<div bind:clientWidth={width}>
  <p class="readout" aria-live="polite">
    {#if picked}
      <span>{dayText(picked.name)}</span>
      <span class="muted">
        {#if picked.availability === undefined}not watched{:else}{lasted(picked.down)} away, {picked.outages} outage{picked.outages === 1 ? '' : 's'} began, {percent(
            picked.availability,
          )} available{/if}
      </span>
    {:else}
      <span class="muted">Point at a day for its figures</span>
    {/if}
  </p>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
  <svg {width} {height} role="img" aria-label="Time away by day; use the arrow keys" tabindex="0" onkeydown={key} onmouseleave={() => (hover = null)} onblur={() => (hover = null)}>
    {#each scale.ticks as t (t)}
      <line x1={pad.left} x2={width - pad.right} y1={base - (t / scale.hi) * (base - pad.top)} y2={base - (t / scale.hi) * (base - pad.top)} />
      <text x={pad.left - 10} y={base - (t / scale.hi) * (base - pad.top) + 4} text-anchor="end">{axis(t)}</text>
    {/each}
    {#each days as d, i (d.name)}
      {#if d.down > 0}<path class:dim={hover !== null && hover !== i} d={bar(cx(i) - barW / 2, barW, h(d.down))} />{/if}
      {#if i % every === 0}<text class:on={hover === i} x={cx(i)} y={height - 6} text-anchor="middle">{dayText(d.name)}</text>{/if}
    {/each}
    {#each days as d, i (d.name)}
      <rect x={pad.left + slot * i} y={pad.top} width={slot} height={base - pad.top} role="presentation" onmouseenter={() => (hover = i)} />
    {/each}
  </svg>
</div>

<style>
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
  line {
    stroke: var(--border);
    shape-rendering: crispEdges;
  }
  text {
    fill: var(--text-3);
    font: 400 12px var(--mono);
  }
  text.on {
    fill: var(--text);
  }
  path {
    fill: var(--accent);
    transition: opacity var(--fast) var(--ease);
  }
  path.dim {
    opacity: 0.45;
  }
  rect {
    fill: transparent;
  }
</style>
