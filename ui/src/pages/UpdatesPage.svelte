<script lang="ts">
  // Which devices run old firmware, and the hours in which they may be worked on.
  import { onMount } from 'svelte'
  import { CircleArrowUp, Plus, RefreshCw } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type Exposure, type MaintenanceWindow, type Updates, type Vulns } from '../lib/api'
  import { stands } from '../lib/exposure/exposure'
  import ServicesTab from '../lib/exposure/ServicesTab.svelte'
  import { compare, sitesOf } from '../lib/fleet/fleet.svelte'
  import { dateTime } from '../lib/format'
  import JobForm from '../lib/jobs/JobForm.svelte'
  import { plural } from '../lib/jobs/jobs'
  import Led from '../lib/Led.svelte'
  import { me } from '../lib/me.svelte'
  import { link } from '../lib/router.svelte'
  import { days, hours, nextFor, uncovered, updateState } from '../lib/updates/updates'
  import WindowForm from '../lib/updates/WindowForm.svelte'
  import { standings } from '../lib/vulns/vulns'
  import VulnTab from '../lib/vulns/VulnTab.svelte'

  let { tab, devices, drivers }: { tab: string; devices: Device[]; drivers: DriverInfo[] } = $props()

  let o = $state<Updates | null>(null)
  let weak = $state<Vulns | null>(null)
  let services = $state<Exposure | null>(null)
  let error = $state('')
  let busy = $state(false)
  let view = $state<'all' | 'available'>('all')
  let marked = $state<Record<string, boolean>>({})
  let updating = $state<string[] | null>(null)
  let editing = $state<MaintenanceWindow | 'new' | null>(null)

  const TIMES = [
    { h: 6, text: 'every 6 hours' },
    { h: 24, text: 'every day' },
    { h: 168, text: 'every week' },
    { h: 0, text: 'only when asked' },
  ]
  const RANK = { available: 0, failed: 1, checking: 2, unchecked: 2, current: 3, elsewhere: 4 }
  const operator = me.can('operator')

  const windows = $derived(o?.windows ?? [])
  const list = $derived(
    (o?.devices ?? [])
      .flatMap((r) => {
        const d = devices.find((x) => x.id === r.id)
        return d ? [{ r, d }] : []
      })
      .sort((a, b) => RANK[a.r.state] - RANK[b.r.state] || compare(a.d.name, b.d.name)),
  )
  const available = $derived(list.filter((x) => x.r.state === 'available'))
  const shown = $derived(view === 'available' && available.length ? available : list)
  const chosen = $derived(shown.filter((x) => marked[x.d.id]))
  const all = $derived(shown.length > 0 && chosen.length === shown.length)
  const targets = $derived((chosen.length ? chosen : available).filter((x) => x.r.state === 'available').map((x) => x.d.id))
  const without = $derived(windows.length ? uncovered(devices, windows) : [])

  const vulnerable = $derived(tab === 'vulnerabilities')
  const serving = $derived(tab === 'services')
  const plain = $derived(tab !== 'windows' && !vulnerable && !serving)
  const unsafe = $derived(services ? stands(services, devices).filter((s) => s.danger.length).length : 0)
  const exposed = $derived(weak ? standings(weak, devices).filter((s) => s.found.length).length : 0)

  let timer = 0
  let gone = false
  async function follow() {
    clearTimeout(timer)
    try {
      if (!document.hidden || !o) {
        const all = await Promise.all([api.updates(), api.vulnerabilities(), api.exposure()])
        o = all[0]
        weak = all[1]
        services = all[2]
      }
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
    clearTimeout(timer)
    if (gone) return
    timer = window.setTimeout(follow, o?.devices.some((r) => r.state === 'checking') || weak?.busy || services?.devices.some((r) => r.busy) ? 1500 : 10_000)
  }
  onMount(() => {
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  async function act(f: () => Promise<unknown>) {
    busy = true
    let failed = ''
    try {
      await f()
    } catch (e) {
      failed = (e as Error).message
    }
    await follow()
    if (failed) error = failed
    busy = false
  }
  const check = () => act(() => api.checkUpdates((chosen.length ? chosen : list).map((x) => x.d.id)))

  function mark(on: boolean) {
    for (const { d } of shown) {
      if (on) marked[d.id] = true
      else delete marked[d.id]
    }
  }
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Updates</h1>
      <p class="muted">
        {!o
          ? error
            ? ''
            : 'Loading'
          : vulnerable
            ? exposed
              ? `Known vulnerabilities on ${plural(exposed)}`
              : 'What is publicly known against the firmware you run'
            : serving
              ? unsafe
                ? `Dangerous services open to the internet on ${plural(unsafe)}`
                : 'Ways into your devices, and who can reach them'
          : available.length
            ? `Newer firmware for ${plural(available.length)}`
            : list.some((x) => x.r.state === 'current')
              ? 'No newer firmware found'
              : 'Which devices run old firmware'}
      </p>
    </div>
    {#if o}
      <div class="actions">
        {#if tab === 'windows'}
          {#if me.can('admin') && windows.length}
            <button class="primary" onclick={() => (editing = 'new')}><Plus size={16} strokeWidth={1.5} />New window</button>
          {/if}
        {:else if vulnerable}
          {#if weak && operator && !me.limited && weak.devices.length}
            <label class="every">
              Fetch the list
              <select value={weak.on} onchange={(e) => act(() => api.vulnSchedule(e.currentTarget.value === 'true'))}>
                <option value={true}>every day</option>
                <option value={false}>only when asked</option>
              </select>
            </label>
          {/if}
        {:else if plain && operator && !me.limited && list.length}
          <label class="every">
            Look for updates
            <select value={o.every} onchange={(e) => act(() => api.updateSchedule(Number(e.currentTarget.value)))}>
              {#if !TIMES.some((t) => t.h === o!.every)}<option value={o.every}>every {o.every} hours</option>{/if}
              {#each TIMES as t (t.h)}<option value={t.h}>{t.text}</option>{/each}
            </select>
          </label>
        {/if}
      </div>
    {/if}
  </header>

  <nav class="tabs" aria-label="Updates">
    <a href="/updates" onclick={link} class:active={plain} aria-current={plain ? 'page' : undefined}>Devices</a>
    <a href="/updates/vulnerabilities" onclick={link} class:active={vulnerable} aria-current={vulnerable ? 'page' : undefined}>Vulnerabilities</a>
    <a href="/updates/services" onclick={link} class:active={serving} aria-current={serving ? 'page' : undefined}>Open services</a>
    <a href="/updates/windows" onclick={link} class:active={tab === 'windows'} aria-current={tab === 'windows' ? 'page' : undefined}>
      Maintenance windows
    </a>
  </nav>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if weak && vulnerable}
    <VulnTab o={weak} {devices} {busy} onCheck={() => act(api.checkVulns)} onUpdate={(ids) => (updating = ids)} />
  {:else if services && serving}
    <ServicesTab o={services} {devices} {busy} onCheck={(ids) => act(() => api.checkExposure(ids))} />
  {:else if o && tab === 'windows'}
    {#if !windows.length}
      <div class="card empty">
        <h2>No maintenance windows yet</h2>
        <p>Say in which hours a site may be worked on. Jobs that wait for them begin a device only then, and go on the next night if they have to.</p>
        {#if me.can('admin')}
          <button class="primary" onclick={() => (editing = 'new')}><Plus size={16} strokeWidth={1.5} />New window</button>
        {/if}
      </div>
    {:else}
      <div class="card list">
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Window</th><th>State</th><th class="where">Sites</th>{#if me.can('admin')}<th></th>{/if}</tr></thead>
            <tbody>
              {#each windows as w (w.id)}
                <tr>
                  <td class="wrap">
                    <div class="name">{w.name}</div>
                    <div class="sub">{days(w.days)}, {hours(w)}</div>
                  </td>
                  <td class="wrap">
                    <div class="with-led">
                      <Led state={w.open ? 'on' : 'off'} label="" /><span>{w.open ? 'Open now' : w.next ? `Opens ${dateTime(w.next)}` : 'Never opens'}</span>
                    </div>
                    {#if w.quiet}<div class="sub indent">No alerts are sent then</div>{/if}
                  </td>
                  <td class="wrap where">{w.sites?.length ? w.sites.join(', ') : 'All that no other window names'}</td>
                  {#if me.can('admin')}
                    <td class="end"><button class="quiet" onclick={() => (editing = w)} aria-label="Edit {w.name}">Edit</button></td>
                  {/if}
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </div>
      {#if without.length}<p class="muted">No window for {without.join(', ')}. Jobs that wait for windows cannot be made there.</p>{/if}
    {/if}
  {:else if o && !list.length}
    <div class="card empty">
      <h2>Nothing to update here</h2>
      <p>{devices.length ? 'None of your devices that answered so far can be updated from NetToolBox.' : 'Add devices first.'}</p>
    </div>
  {:else if o}
    <div class="toolbar">
      {#if available.length}
        <div class="segmented" role="group" aria-label="Show">
          <button aria-pressed={view === 'all'} onclick={() => (view = 'all')}>All <span>{list.length}</span></button>
          <button aria-pressed={view === 'available'} onclick={() => (view = 'available')}>Newer firmware <span class="warn">{available.length}</span></button>
        </div>
      {/if}
      {#if chosen.length}<span role="status">{chosen.length} selected</span>{/if}
      <span class="spacer"></span>
      {#if operator}
        <button disabled={busy} onclick={check}><RefreshCw size={16} strokeWidth={1.5} />Look now</button>
        {#if available.length}
          <button class="primary" disabled={!targets.length} onclick={() => (updating = targets)}>
            <CircleArrowUp size={16} strokeWidth={1.5} />Update {plural(targets.length)}
          </button>
        {/if}
      {/if}
    </div>
    <div class="card list">
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              {#if operator}
                <th class="tick"><input type="checkbox" checked={all} aria-label="Select all" onchange={(e) => mark(e.currentTarget.checked)} /></th>
              {/if}
              <th>Device</th>
              <th>Firmware</th>
              <th>State</th>
              {#if windows.length}<th class="late">Window</th>{/if}
              <th class="late">Checked</th>
            </tr>
          </thead>
          <tbody>
            {#each shown as { r, d } (d.id)}
              {@const s = updateState(r)}
              {@const next = nextFor(d.site ?? '', windows)}
              <tr class:selected={marked[d.id]}>
                {#if operator}
                  <td class="tick"><input type="checkbox" bind:checked={marked[d.id]} aria-label="Select {d.name}" /></td>
                {/if}
                <td class="wrap">
                  <a class="name" href="/devices/{d.id}" onclick={link}>{d.name}</a>
                  {#if d.site}<div class="sub">{d.site}</div>{/if}
                </td>
                <td>
                  <span class="mono">{r.installed || '—'}</span>
                  {#if r.channel}<div class="sub">{r.channel}</div>{/if}
                </td>
                <td class="wrap">
                  <div class="with-led"><Led state={s.led} label="" /><span>{s.text}</span></div>
                  {#if r.state === 'failed' && r.latest && r.latest !== r.installed}<div class="sub indent">{r.latest} was out before</div>{/if}
                </td>
                {#if windows.length}<td class="late">{next?.text ?? 'None'}</td>{/if}
                <td class="late">{r.checked ? dateTime(r.checked) : '—'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {/if}
</div>

{#if updating}
  <JobForm {devices} {drivers} chosen={updating} what="firmware" onClose={() => (updating = null)} />
{:else if editing && o}
  <WindowForm window={editing === 'new' ? null : editing} sites={sitesOf(devices)} now={o.now} onSaved={follow} onClose={() => (editing = null)} />
{/if}

<style>
  .tabs {
    display: flex;
    gap: 4px;
    border-bottom: 1px solid var(--border);
    margin-top: -8px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .tabs a {
    padding: 8px 12px 12px;
    white-space: nowrap;
    color: var(--text-2);
    text-decoration: none;
    border-bottom: 2px solid transparent;
    transition: color var(--fast) var(--ease);
  }
  .tabs a:hover,
  .tabs a.active {
    color: var(--text);
  }
  .tabs a.active {
    border-bottom-color: var(--accent);
  }
  .list {
    padding: 8px;
  }
  .data td {
    height: 56px;
  }
  .data td.wrap {
    white-space: normal;
    padding-block: 8px;
    min-width: 140px;
    overflow-wrap: anywhere;
  }
  .data .tick {
    width: 40px;
    padding-right: 0;
  }
  .tick input {
    display: block;
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .name {
    color: var(--text);
    font-weight: 500;
    text-decoration: none;
  }
  a.name:hover {
    text-decoration: underline;
  }
  .mono {
    font: 13px/20px var(--mono);
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .indent {
    margin-left: 18px;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .end {
    text-align: right;
  }
  .late,
  .where {
    color: var(--text-2);
  }
  .every {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .every select {
    height: 36px;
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
    .late,
    .where {
      display: none;
    }
    .data td.wrap {
      min-width: 0;
    }
  }
</style>
