<script lang="ts">
  // What was measured on a device over hours, days or a year. It is kept here, so it can be read while the
  // device is away - that is when it is needed most.
  import { untrack } from 'svelte'
  import { ChevronLeft, ChevronRight, Download } from '@lucide/svelte'
  import { api, errorText, type Trends, type TrendSeries } from '../api'
  import { saveCsv } from '../csv'
  import { bitRate, duration, num, rateUnit } from '../format'
  import TrendChart, { type Line } from './TrendChart.svelte'
  import { between, DAY, finest, happened, HOUR, moment, overall, spans, type Happened } from './trends'

  let { deviceId, name }: { deviceId: string; name: string } = $props()

  let span = $state<string>('day') // '' when a time was picked by hand
  let from = $state(0)
  let to = $state(0) // 0: up to now
  let port = $state('')
  let data = $state<Trends | null>(null)
  let error = $state('')
  let hover = $state<number | null>(null)
  let asked = 0

  const length = $derived(span ? spans.find((s) => s.key === span)!.ms : to - from)

  async function load() {
    const n = ++asked
    const end = to || Date.now()
    try {
      const v = await api.trends(deviceId, end - length, end, port)
      if (n !== asked) return
      if (hover !== null && v.count !== data?.count) hover = null
      // A day that has only just begun is an empty chart.
      if (!data && span === 'day' && v.since && v.since > end - 3 * HOUR) span = '3h'
      data = v
      error = ''
    } catch (e) {
      if (n === asked) error = errorText(e)
    }
  }
  $effect(() => {
    void [deviceId, span, from, to, port]
    untrack(load)
  })
  $effect(() => {
    const t = setInterval(() => !to && !document.hidden && load(), 60_000)
    return () => clearInterval(t)
  })

  function choose(key: string) {
    span = key
    to = 0
  }
  function show(a: number, b: number) {
    const now = Date.now()
    const min = 10 * finest(a)
    if (b - a < min) {
      const m = (a + b) / 2
      a = m - min / 2
      b = m + min / 2
    }
    span = ''
    from = a
    to = Math.min(b, now)
  }
  function shift(dir: number) {
    const now = Date.now()
    const end = (to || now) + dir * length
    if (end >= now) {
      if (span) to = 0
      else show(now - length, now)
      return
    }
    from = end - length
    to = end
  }
  function around(e: Happened) {
    const margin = Math.max(1.5 * HOUR, 24 * finest(e.t - DAY))
    show(e.t - margin, (e.end ?? e.t) + margin)
  }

  interface Chart {
    key: string
    title: string
    about: string
    lines: Line[]
    low?: boolean // the lowest value is the bad one
    domain?: [number, number]
    format: (v: number) => string
    axis: (v: number) => string
  }

  const pct = (v: number) => num(v, v < 10 && v > 0 ? 1 : 0, '%')
  const plain = (v: number) => String(+v.toFixed(2))

  const charts = $derived.by<Chart[]>(() => {
    if (!data) return []
    const s = data.series
    const out: Chart[] = []
    const add = (key: string, title: string, about: string, more: Omit<Chart, 'key' | 'title' | 'about' | 'lines' | 'axis'> & { axis?: Chart['axis'] }) => {
      if (s[key]) out.push({ key, title, about, lines: [{ label: title, data: s[key], lead: true }], axis: plain, ...more })
    }
    const of = (kind: string) => Object.keys(s).filter((k) => k.startsWith(kind + ':')).sort((a, b) => a.localeCompare(b, undefined, { numeric: true }))
    const id = (key: string) => key.slice(key.indexOf(':') + 1)
    const which = (kind: string, key: string) => (of(kind).length > 1 ? ` · ${id(key)}` : '')

    add('cpu', 'Processor', 'How busy it is', { domain: [0, 100], format: pct, axis: (v) => `${v}%` })
    if (!s.cpu) add('load', 'Load', '1 minute average', { format: (v) => v.toFixed(2) })
    add('mem', 'Memory', 'In use', { domain: [0, 100], format: pct, axis: (v) => `${v}%` })
    for (const k of of('rsrp')) add(k, `Mobile signal${which('rsrp', k)}`, 'RSRP, dBm; higher is better', { low: true, domain: [-120, -70], format: (v) => num(v, 0, 'dBm') })
    for (const k of of('sinr')) add(k, `Signal to noise${which('sinr', k)}`, 'SINR, dB; higher is better', { low: true, domain: [0, 20], format: (v) => num(v, 0, 'dB') })
    for (const k of of('signal')) add(k, `Radio signal${which('signal', k)}`, 'Of the other end, dBm; higher is better', { low: true, domain: [-85, -45], format: (v) => num(v, 0, 'dBm') })
    for (const k of of('busy')) add(k, `Channel busy${which('busy', k)}`, 'Share of the time, by anyone', { domain: [0, 100], format: pct, axis: (v) => `${v}%` })
    add('clients', 'Clients', 'Connected', { format: (v) => num(v, v % 1 ? 1 : 0) })
    add('temp', 'Temperature', '°C', { domain: [20, 60], format: (v) => num(v, 0, '°C') })
    add('latency', 'Response time', 'How long the device took to answer', { format: (v) => num(v, 0, 'ms') })
    return out
  })

  const none: TrendSeries = { avg: [], peak: [] }
  const rx = $derived(data?.series[`rx:${data.port}`] ?? none)
  const tx = $derived(data?.series[`tx:${data.port}`] ?? none)
  const rate = $derived(rateUnit(Math.max(1, ...rx.peak.map((v) => v ?? 0), ...tx.avg.map((v) => v ?? 0))))
  const events = $derived(data ? happened(data, (ms) => duration(ms / 1000)) : [])
  const shade = $derived((['away', 'planned'] as const).filter((k) => events.some((e) => e.kind === k)))
  const marked = $derived(events.some((e) => e.kind === 'restart' || e.kind === 'firmware'))
  const empty = $derived(!!data && !Object.values(data.series).some((s) => s.avg.some((v) => v !== null)))
  const end = $derived(data ? Math.min(data.from + data.count * data.step, to || Infinity) : 0)

  const at = $derived(data && hover !== null && hover < data.count ? data.from + hover * data.step : null)
  const spot = $derived(at === null || !data ? '' : between(at, at + data.step))

  // The figures over a chart: at the time pointed at, otherwise of the whole span.
  function figures(l: Line, low: boolean, f: (v: number) => string): string {
    const v =
      hover === null ? overall(l.data, low) : { avg: l.data.avg[hover] ?? undefined, peak: l.data.peak[hover] ?? undefined }
    if (v.avg === undefined || v.peak === undefined) return 'not measured'
    return f(v.avg) === f(v.peak) ? f(v.avg) : `${f(v.avg)}, ${low ? 'lowest' : 'highest'} ${f(v.peak)}`
  }

  function save() {
    if (!data) return
    const d = data
    const keys = Object.keys(d.series).sort()
    saveCsv(
      `${name}_history`,
      ['Time', ...keys.flatMap((k) => [k, `${k} worst`])],
      Array.from({ length: d.count }, (_, i) => [
        new Date(d.from + i * d.step).toISOString(),
        ...keys.flatMap((k) => [d.series[k].avg[i], d.series[k].peak[i]]),
      ]),
    )
  }
</script>

<div class="toolbar">
  <div class="segmented" role="group" aria-label="Time">
    {#each spans as s (s.key)}
      <button aria-pressed={span === s.key} onclick={() => choose(s.key)}>{s.label}</button>
    {/each}
  </div>
  <div class="time">
    <button class="quiet icon" onclick={() => shift(-1)} aria-label="Earlier" title="Earlier"><ChevronLeft size={16} strokeWidth={1.5} /></button>
    <span class="when">{data ? between(data.from, end) : ''}</span>
    <button class="quiet icon" onclick={() => shift(1)} disabled={!to} aria-label="Later" title="Later"><ChevronRight size={16} strokeWidth={1.5} /></button>
  </div>
  {#if to}<button class="quiet" onclick={() => choose(span || 'day')}>Now</button>{/if}
  <span class="spacer"></span>
  <button class="quiet" onclick={save} disabled={!data || empty}><Download size={16} strokeWidth={1.5} />CSV</button>
</div>

{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if data && empty}
  <div class="card empty">
    <p>
      {#if data.since && data.since < end}Nothing was measured in this time: NetToolBox was not running, or the device did not answer
      {:else if data.since}The history of this device begins on {moment(data.since)}
      {:else}Nothing measured yet. The first values are here a minute after the device answers
      {/if}
    </p>
  </div>
{:else if data}
  <div class="key">
    <span class="muted">
      {#if at !== null}{spot}{:else}The line is the average, the band reaches to the {charts.some((c) => c.low) ? 'worst' : 'highest'} value.{' '}<span class="mouse">Drag over a chart to look closer</span>{/if}
    </span>
    {#each shade as k (k)}<span class="sw"><i class={k}></i>{k === 'away' ? 'Not answering' : 'Maintenance window'}</span>{/each}
    {#if marked}<span class="sw"><i class="mark"></i>Restart or new firmware</span>{/if}
  </div>

  <div class="grid">
    {#if data.ports.length}
      <section class="card wide">
        <div class="head">
          <div>
            <h2>Traffic</h2>
            <p class="muted">{rate.unit}</p>
          </div>
          <select value={data.port} onchange={(e) => (port = e.currentTarget.value)} aria-label="Interface">
            {#each data.ports as p (p.id)}
              <option value={p.id}>{p.id} · {bitRate(p.rxAvg + p.txAvg)}</option>
            {/each}
          </select>
          <p class="now">
            <span class="sw"><i class="lead"></i>Received {figures({ label: '', data: rx }, false, bitRate)}</span>
            <span class="sw"><i class="second"></i>Sent {figures({ label: '', data: tx }, false, bitRate)}</span>
          </p>
        </div>
        <TrendChart
          from={data.from}
          step={data.step}
          count={data.count}
          lines={[
            { label: 'Received', data: rx, lead: true },
            { label: 'Sent', data: tx },
          ]}
          height={240}
          axis={(v) => plain(v / rate.div)}
          {events}
          bind:hover
          onZoom={show}
        />
      </section>
    {/if}
    {#each charts as c (c.key)}
      <section class="card">
        <div class="head">
          <div>
            <h2>{c.title}</h2>
            <p class="muted">{c.about}</p>
          </div>
          <p class="now">{figures(c.lines[0], !!c.low, c.format)}</p>
        </div>
        <TrendChart from={data.from} step={data.step} count={data.count} lines={c.lines} domain={c.domain} axis={c.axis} {events} bind:hover onZoom={show} />
      </section>
    {/each}
  </div>

  {#if data.since && data.since > data.from + data.step}
    <p class="muted">The history of this device begins on {moment(data.since)}</p>
  {/if}

  {#if events.length}
    <section class="card">
      <div class="card-head">
        <h2>What happened</h2>
        <p>Absences, restarts and new firmware in this time</p>
      </div>
      <ul class="events">
        {#each events.slice(0, 20) as e, i (i)}
          <li>
            <button class="quiet" onclick={() => around(e)} title="Show the hours around it">
              <span class="mono">{moment(e.t)}</span>
              <span>{e.text}</span>
            </button>
          </li>
        {/each}
      </ul>
      {#if events.length > 20}<p class="muted">and {events.length - 20} earlier</p>{/if}
    </section>
  {/if}
{/if}

<style>
  .icon {
    width: 36px;
    padding: 0;
    justify-content: center;
  }
  .time {
    display: flex;
    align-items: center;
  }
  @media (hover: none) {
    .mouse {
      display: none;
    }
  }
  .when {
    color: var(--text-2);
  }
  .bad {
    color: var(--negative);
  }
  .key {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
    min-height: 20px;
    font-size: 13px;
  }
  .sw {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .sw i {
    width: 12px;
    height: 10px;
    border-radius: 2px;
    flex: none;
  }
  .sw i.lead,
  .sw i.second {
    height: 2px;
    background: var(--accent);
  }
  .sw i.second {
    background: var(--text-3);
  }
  i.away {
    background: color-mix(in srgb, var(--negative) 40%, transparent);
  }
  i.planned {
    background: color-mix(in srgb, var(--text-3) 40%, transparent);
  }
  .sw i.mark {
    width: 0;
    border-left: 1px dashed var(--warning);
    border-radius: 0;
    height: 12px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 16px;
  }
  .wide {
    grid-column: 1 / -1;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: start;
    justify-content: space-between;
    gap: 8px 16px;
    margin-bottom: 16px;
  }
  .head h2 {
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  .head .muted {
    font-size: 13px;
  }
  .head select {
    height: 32px;
    max-width: 100%;
  }
  .now {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
    font-size: 13px;
    color: var(--text-2);
  }
  .wide .now {
    margin-left: auto;
  }
  .events {
    list-style: none;
    margin: 0 -12px;
    padding: 0;
  }
  .events button {
    width: 100%;
    height: auto;
    min-height: 36px;
    padding: 8px 12px;
    gap: 16px;
    white-space: normal;
    text-align: left;
    color: var(--text);
  }
  .events .mono {
    flex: none;
    min-width: 104px;
    font-size: 13px;
    color: var(--text-2);
  }
  @media (max-width: 1000px) {
    .grid {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  /* In a window it is the window's width that counts. */
  @container (max-width: 760px) {
    .grid {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
