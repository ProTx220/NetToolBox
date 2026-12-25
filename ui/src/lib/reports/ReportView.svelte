<script lang="ts">
  import { untrack } from 'svelte'
  import { Download, FileText } from '@lucide/svelte'
  import { api, type Device, type Report } from '../api'
  import { kinds } from '../alerts/kinds'
  import { saveCsv } from '../csv'
  import { sitesOf } from '../fleet/fleet.svelte'
  import { bytes, dateTime } from '../format'
  import { link } from '../router.svelte'
  import DayBars from './DayBars.svelte'
  import { dayText, lasted, percent, PERIODS, span } from './reports'

  let { devices }: { devices: Device[] } = $props()

  const FEW = 10
  let period = $state('month')
  let own = $state(span('month'))
  let site = $state('*') // '*' all, '' without one
  let r = $state.raw<Report | null>(null)
  let error = $state('')
  let busy = $state(false)
  let allDevices = $state(false)
  let allOutages = $state(false)
  let allWork = $state(false)
  let asked = 0

  const days = $derived(period === 'days' ? own : span(period))
  const sites = $derived(sitesOf(devices))
  const query = $derived({ from: days[0], to: days[1], sites: site === '*' ? [] : [site] })
  const known = $derived(new Set(devices.map((d) => d.id)))
  const siteName = (s: string | undefined) => s || 'No site'

  $effect(() => {
    const q = query
    if (!q.from || !q.to) return
    const mine = ++asked
    untrack(() => (busy = true))
    api
      .report(q)
      .then(
        (x) => {
          if (mine === asked) [r, error] = [x, '']
        },
        (e) => {
          if (mine === asked) error = (e as Error).message
        },
      )
      .finally(() => {
        if (mine === asked) busy = false
      })
  })

  async function file() {
    try {
      await api.reportFile(query)
    } catch (e) {
      error = (e as Error).message
    }
  }
  function csv() {
    if (!r) return
    saveCsv(
      `report-${r.from}_${r.to}`,
      ['Device', 'Site', 'Available, %', 'Up, s', 'Away, s', 'In maintenance, s', 'Outages', 'Longest, s', 'Restarts', 'Received, bytes', 'Sent, bytes'],
      r.devices.map((d) => [d.name, d.site ?? '', d.availability ?? '', d.up, d.down, d.planned ?? 0, d.outages, d.longest ?? 0, d.restarts, d.rx ?? '', d.tx ?? '']),
    )
  }
  const length = (o: { start: string; end?: string }) => (o.end ? lasted((Date.parse(o.end) - Date.parse(o.start)) / 1000) : 'Still away')
</script>

{#snippet who(id: string, name: string, at: string | undefined, gone = false)}
  {#if known.has(id)}<a href="/devices/{id}" onclick={link}>{name}</a>{:else}{name}{#if gone}<span class="soft">, removed</span>{/if}{/if}
  {#if at}<div class="sub">{at}</div>{/if}
{/snippet}

<div class="toolbar">
  <select bind:value={period} aria-label="Period">
    {#each PERIODS as p (p.key)}<option value={p.key}>{p.text}</option>{/each}
  </select>
  {#if period === 'days'}
    <input type="date" bind:value={own[0]} max={own[1]} required aria-label="First day" />
    <span class="muted">to</span>
    <input type="date" bind:value={own[1]} min={own[0]} required aria-label="Last day" />
  {/if}
  {#if sites.length}
    <select bind:value={site} aria-label="Site">
      <option value="*">All sites</option>
      {#each sites as s (s)}<option value={s}>{s}</option>{/each}
      {#if devices.some((d) => !d.site)}<option value="">No site</option>{/if}
    </select>
  {/if}
  <span class="spacer"></span>
  <button class="quiet" onclick={csv} disabled={!r || busy}><Download size={16} strokeWidth={1.5} />CSV</button>
  <button onclick={file} disabled={!r || busy} title="One file to send or to print"><FileText size={16} strokeWidth={1.5} />Save report</button>
</div>

{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if !r}
  {#if !error}<p class="muted">Loading</p>{/if}
{:else}
  <div class="all" class:old={busy}>
    {#if r.total.availability === undefined}
      <div class="card empty">
        <h2>Nothing was watched in these days</h2>
        <p>The history is written while NetToolBox runs, from this version on. Choose days it was running.</p>
      </div>
    {:else}
      <section class="card">
        <div class="stats">
          <div class="stat"><span class="label">Available</span><span class="figure">{percent(r.total.availability)}</span><span class="note">{r.total.devices} device{r.total.devices === 1 ? '' : 's'}</span></div>
          <div class="stat"><span class="label">Outages</span><span class="figure">{r.total.outages}</span><span class="note">{r.total.outages ? `Longest ${lasted(r.total.longest)}` : 'None'}</span></div>
          <div class="stat"><span class="label">Away in all</span><span class="figure">{lasted(r.total.down)}</span><span class="note">{r.total.planned ? `And ${lasted(r.total.planned)} planned` : 'All devices together'}</span></div>
          <div class="stat"><span class="label">Restarts</span><span class="figure">{r.total.restarts}</span><span class="note">Asked for or not</span></div>
        </div>
        {#if r.watched < 99}
          <p class="cover">
            Watched {r.watched}% of the time{r.since && r.since > r.from ? `, since ${dayText(r.since)}` : ''}. The rest is in no figure: NetToolBox was not running, or could not know.
          </p>
        {/if}
      </section>

      {#if r.days.length >= 5 && r.total.down > 0}
        <section class="card">
          <div class="card-head"><h2>Time away by day</h2></div>
          <DayBars days={r.days} />
        </section>
      {/if}

      {#if r.bySite.length > 1}
        <section class="card list">
          <h2>Sites</h2>
          <div class="table-wrap">
            <table class="data">
              <thead><tr><th>Site</th><th class="num late">Devices</th><th class="num">Available</th><th class="num">Away</th><th class="num late">Outages</th></tr></thead>
              <tbody>
                {#each r.bySite as s (s.name)}
                  <tr>
                    <td><button class="name" onclick={() => (site = s.name)}>{siteName(s.name)}</button></td>
                    <td class="num late">{s.devices}</td><td class="num">{percent(s.availability)}</td><td class="num">{lasted(s.down)}</td><td class="num late">{s.outages}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        </section>
      {/if}

      <section class="card list">
        <h2>Devices</h2>
        <p class="muted">The least available first. Traffic is what went through the port to the rest of the network.</p>
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Device</th><th class="num">Available</th><th class="num">Away</th><th class="num late">Outages</th><th class="num late">Restarts</th><th class="num late">Received</th><th class="num late">Sent</th></tr></thead>
            <tbody>
              {#each allDevices ? r.devices : r.devices.slice(0, FEW) as d (d.id)}
                <tr>
                  <td class="wrap">{@render who(d.id ?? '', d.name, d.site, d.gone)}</td>
                  <td class="num">{percent(d.availability)}</td><td class="num">{lasted(d.down)}</td><td class="num late">{d.outages}</td>
                  <td class="num late">{d.restarts}</td><td class="num late">{bytes(d.rx)}</td><td class="num late">{bytes(d.tx)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        {#if r.devices.length > FEW}<button class="quiet more" onclick={() => (allDevices = !allDevices)}>{allDevices ? 'Show fewer' : `Show all ${r.devices.length}`}</button>{/if}
      </section>
    {/if}

    {#if r.outages.length}
      <section class="card list">
        <h2>Outages</h2>
        <p class="muted">The longest first{r.more ? `; ${r.more} shorter ones are left out` : ''}</p>
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Device</th><th>From</th><th class="late">To</th><th class="num">Lasted</th></tr></thead>
            <tbody>
              {#each allOutages ? r.outages : r.outages.slice(0, FEW) as o (o.device + o.start)}
                <tr>
                  <td class="wrap">{@render who(o.device, o.name, o.planned ? 'In a maintenance window' : o.site)}</td>
                  <td>{dateTime(o.start)}</td><td class="late">{o.end ? dateTime(o.end) : ''}</td><td class="num">{length(o)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        {#if r.outages.length > FEW}<button class="quiet more" onclick={() => (allOutages = !allOutages)}>{allOutages ? 'Show fewer' : `Show all ${r.outages.length}`}</button>{/if}
      </section>
    {/if}

    {#if r.alerts.length}
      <section class="card list">
        <h2>Alerts</h2>
        {#if r.alertsFrom}<p class="muted">The journal begins only on {dateTime(r.alertsFrom)}; there may have been more before.</p>{/if}
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>What</th><th class="num">Alerts</th><th class="num">Devices</th></tr></thead>
            <tbody>
              {#each r.alerts as a (a.kind)}<tr><td>{kinds[a.kind]?.name ?? a.name}</td><td class="num">{a.count}</td><td class="num">{a.devices}</td></tr>{/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}

    {#if r.firmware.length}
      <section class="card list">
        <h2>Firmware changed</h2>
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Device</th><th class="late">Noticed</th><th>From</th><th>To</th></tr></thead>
            <tbody>
              {#each r.firmware as c (c.device + c.time)}
                <tr><td class="wrap">{@render who(c.device, c.name, c.site)}</td><td class="late">{dateTime(c.time)}</td><td class="wrap">{c.from}</td><td class="wrap">{c.to}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}

    {#if r.policy}
      {@const c = r.policy.count}
      <section class="card policy">
        <h2>Policy</h2>
        <p>
          As it is now: {c.broken ? `${c.broken} device${c.broken === 1 ? ' breaks' : 's break'} it` : 'no device is known to break it'}{c.unknown
            ? `, for ${c.unknown} it cannot be told`
            : ''}. <a href="/reports/policy" onclick={link}>Open the policy</a>
        </p>
      </section>
    {/if}

    {#if r.work.length}
      <section class="card list">
        <h2>To do</h2>
        <p class="muted">As it is now, not in the days above</p>
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Device</th><th>What</th></tr></thead>
            <tbody>
              {#each allWork ? r.work : r.work.slice(0, FEW) as w (w.id)}
                <tr><td class="wrap">{@render who(w.id, w.name, w.site)}</td><td class="wrap">{#each w.what as t, i (i)}<div>{t}</div>{/each}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
        {#if r.work.length > FEW}<button class="quiet more" onclick={() => (allWork = !allWork)}>{allWork ? 'Show fewer' : `Show all ${r.work.length}`}</button>{/if}
      </section>
    {/if}
  </div>
{/if}

<style>
  .all {
    display: flex;
    flex-direction: column;
    gap: 24px;
    transition: opacity var(--fast) var(--ease);
  }
  .all.old {
    opacity: 0.6;
  }
  .cover {
    margin-top: 20px;
    padding-top: 16px;
    border-top: 1px solid var(--border);
    color: var(--text-2);
  }
  .list {
    padding: 8px;
  }
  .list h2 {
    padding: 12px 12px 4px;
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  .policy h2 {
    margin-bottom: 8px;
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  .list > p {
    padding: 0 12px 8px;
    font-size: 13px;
  }
  .data td {
    height: 44px;
  }
  .data td.wrap {
    white-space: normal;
    overflow-wrap: anywhere;
    padding-block: 8px;
  }
  .data a {
    color: inherit;
    text-decoration: none;
  }
  .data a:hover,
  .name:hover {
    text-decoration: underline;
  }
  .name {
    all: unset;
    cursor: pointer;
  }
  .name:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .sub,
  .soft {
    color: var(--text-3);
  }
  .sub {
    font-size: 13px;
    line-height: 16px;
  }
  .more {
    margin: 8px 0 0 4px;
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 48ch;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    .late {
      display: none;
    }
    .stats {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
