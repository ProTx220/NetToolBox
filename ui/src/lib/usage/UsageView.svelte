<script lang="ts">
  // Mobile data the device counted: in all, per modem and per SIM card, and the limits of data plans.
  import { untrack } from 'svelte'
  import { Download, RefreshCw } from '@lucide/svelte'
  import { api, ApiError, errorText, type UsageLimit, type UsagePeriod, type UsagePoint, type UsageSource } from '../api'
  import { saveCsv } from '../csv'
  import { bytes, dateTime } from '../format'
  import UsageChart from './UsageChart.svelte'

  let { deviceId, online, name }: { deviceId: string; online: boolean; name: string } = $props()

  const periods: { key: UsagePeriod; label: string; note: string }[] = [
    { key: 'day', label: 'Day', note: 'Last 24 hours, by hour' },
    { key: 'week', label: 'Week', note: 'Last 7 days, by day' },
    { key: 'month', label: 'Month', note: 'Last 30 days, by day' },
    { key: 'total', label: 'Total', note: 'Everything kept, by month' },
  ]

  let period = $state<UsagePeriod>('week')
  let source = $state('')
  let sources = $state<UsageSource[]>([{ id: '', label: 'All mobile data' }])
  let points = $state<UsagePoint[] | null>(null)
  let limits = $state<UsageLimit[]>([])
  let error = $state('')
  let missing = $state(false)
  let loading = $state(false)
  let asked = 0

  const rx = $derived((points ?? []).reduce((a, p) => a + p.rx, 0))
  const tx = $derived((points ?? []).reduce((a, p) => a + p.tx, 0))
  const busiest = $derived((points ?? []).reduce<UsagePoint | null>((b, p) => (!b || p.rx + p.tx > b.rx + b.tx ? p : b), null))
  const unitName = $derived(period === 'day' ? 'hour' : period === 'total' ? 'month' : 'day')

  const d = (p: UsagePoint) => new Date(p.time)
  const short = (p: UsagePoint) => {
    const t = d(p)
    if (period === 'day') return t.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
    if (period === 'total') return `${t.toLocaleDateString('en-US', { month: 'short' })} ’${String(t.getFullYear()).slice(2)}`
    return t.toLocaleDateString('en-GB', period === 'week' ? { weekday: 'short', day: 'numeric' } : { day: 'numeric', month: 'short' })
  }
  const long = (p: UsagePoint) => {
    const t = d(p)
    if (period === 'day') return t.toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
    if (period === 'total') return t.toLocaleDateString('en-GB', { month: 'long', year: 'numeric' })
    return t.toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' })
  }

  async function load() {
    const n = ++asked
    loading = true
    try {
      const list = await api.usage(deviceId, source, period)
      if (n !== asked) return
      points = list
      error = ''
      missing = false
    } catch (e) {
      if (n !== asked) return
      points = null
      missing = e instanceof ApiError && e.notInstalled
      error = errorText(e)
    } finally {
      if (n === asked) loading = false
    }
  }

  async function loadMeta() {
    try {
      const [s, l] = await Promise.all([api.usageSources(deviceId), api.usageLimits(deviceId)])
      sources = s
      limits = l
    } catch {
      // The totals still work without the list of modems.
    }
  }

  function save() {
    saveCsv(
      `${name}_data_usage_${period}`,
      ['Start', 'Received, bytes', 'Sent, bytes', 'Total, bytes'],
      (points ?? []).map((p) => [p.time, p.rx, p.tx, p.rx + p.tx]),
    )
  }

  const share = (l: UsageLimit) => Math.min(100, (l.used * 100) / l.limit)
  // A limit that is off cuts nothing, so it is not painted as a warning.
  const level = (l: UsageLimit) =>
    !l.enabled ? 'off' : l.used >= l.limit ? 'over' : l.warn && l.used >= l.warn ? 'near' : ''

  $effect(() => {
    if (!online) return
    untrack(loadMeta)
  })
  $effect(() => {
    void period
    void source
    if (online) untrack(load)
  })
</script>

<div class="toolbar">
  <div class="seg" role="group" aria-label="Period">
    {#each periods as p (p.key)}
      <button class:on={period === p.key} aria-pressed={period === p.key} onclick={() => (period = p.key)}>{p.label}</button>
    {/each}
  </div>
  {#if sources.length > 1}
    <select bind:value={source} aria-label="Counted for">
      {#each sources as s (s.id)}
        <option value={s.id}>{s.of ? `   ${s.label}` : s.label}</option>
      {/each}
    </select>
  {/if}
  <span class="spacer"></span>
  <button class="quiet" onclick={save} disabled={!points?.length}><Download size={16} strokeWidth={1.5} />CSV</button>
  <button class="quiet" onclick={load} disabled={!online || loading} aria-label="Reload">
    <RefreshCw size={16} strokeWidth={1.5} />
  </button>
</div>

{#if !online}<p class="muted">The device is not answering, so its counters cannot be read now</p>{/if}

{#if missing}
  <div class="card empty">
    <p>No data usage for this choice. The device counts mobile data only, and this modem or SIM card has no counter.</p>
  </div>
{:else}
  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  <section class="stats" aria-label="Totals">
    <div class="card stat">
      <p class="label">Received</p>
      <p class="figure">{points ? bytes(rx) : '—'}</p>
      <p class="note">{periods.find((p) => p.key === period)?.note}</p>
    </div>
    <div class="card stat">
      <p class="label">Sent</p>
      <p class="figure">{points ? bytes(tx) : '—'}</p>
      <p class="note">{points && rx + tx > 0 ? `${Math.round((tx * 100) / (rx + tx))}% of all data` : ' '}</p>
    </div>
    <div class="card stat">
      <p class="label">Total</p>
      <p class="figure">{points ? bytes(rx + tx) : '—'}</p>
      <p class="note">{points?.length ? `about ${bytes((rx + tx) / points.length)} per ${unitName}` : ' '}</p>
    </div>
    <div class="card stat">
      <p class="label">Busiest {unitName}</p>
      <p class="figure">{busiest ? bytes(busiest.rx + busiest.tx) : '—'}</p>
      <p class="note">{busiest ? long(busiest) : ' '}</p>
    </div>
  </section>

  <div class="card">
    <div class="card-head">
      <h2>Data used per {unitName}</h2>
      <p>{sources.find((s) => s.id === source)?.label ?? 'All mobile data'}{loading ? ' · reading' : ''}</p>
    </div>
    {#if points?.length}
      <UsageChart {points} {short} {long} />
    {:else}
      <div class="wait muted">{points ? 'Nothing was counted in this period' : loading ? 'Reading the counters from the device' : 'No numbers yet'}</div>
    {/if}
  </div>
{/if}

{#if limits.length}
  <div class="card">
    <div class="card-head">
      <h2>Data limits</h2>
      <p>Set on the device in Network · Mobile · Data limit</p>
    </div>
    <div class="limits">
      {#each limits as l (l.label)}
        <div class="limit">
          <div class="limit-head">
            <span>{l.label}{#if !l.enabled}<span class="muted">{' · off'}</span>{/if}</span>
            <span class="mono" class:over={level(l) === 'over'} class:near={level(l) === 'near'}>
              {bytes(l.used)} of {bytes(l.limit)}
            </span>
          </div>
          <div
            class="meter"
            role="meter"
            aria-label="{l.label}: {Math.round(share(l))}% of the limit used"
            aria-valuenow={Math.round(share(l))}
            aria-valuemin="0"
            aria-valuemax="100"
          >
            <span class={level(l)} style="width: {share(l)}%"></span>
          </div>
          <p class="muted small">
            {l.used >= l.limit ? (l.enabled ? 'Limit reached' : 'Above the limit') : `${Math.round(share(l))}% used`}{l.warn ? ` · warning at ${bytes(l.warn)}` : ''}{l.resetsAt
              ? ` · starts over ${dateTime(l.resetsAt)}`
              : ''}
          </p>
        </div>
      {/each}
    </div>
  </div>
{/if}

{#if points?.length}
  <div class="card list">
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>{unitName === 'hour' ? 'Hour' : unitName === 'day' ? 'Day' : 'Month'}</th><th class="num">Received</th><th class="num">Sent</th><th class="num">Total</th></tr></thead>
        <tbody>
          {#each [...points].reverse() as p (p.time)}
            <tr><td>{long(p)}</td><td class="num">{bytes(p.rx)}</td><td class="num">{bytes(p.tx)}</td><td class="num">{bytes(p.rx + p.tx)}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>
{/if}

<style>
  .bad {
    color: var(--negative);
  }
  .small {
    font-size: 13px;
  }
  .wait {
    display: grid;
    place-items: center;
    min-height: 160px;
    text-align: center;
  }
  .list {
    padding: 8px;
  }
  .limits {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 20px 32px;
  }
  .limit {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .limit-head {
    display: flex;
    justify-content: space-between;
    gap: 12px;
  }
  .limit-head .mono {
    font-size: 13px;
  }
  .over {
    color: var(--negative);
  }
  .near {
    color: var(--warning);
  }
  .meter {
    height: 6px;
    border-radius: 3px;
    background: var(--raised);
    overflow: hidden;
  }
  .meter span {
    display: block;
    height: 100%;
    border-radius: 3px;
    background: var(--accent);
  }
  .meter span.near {
    background: var(--warning);
  }
  .meter span.over {
    background: var(--negative);
  }
  .meter span.off {
    background: var(--text-3);
  }
</style>
