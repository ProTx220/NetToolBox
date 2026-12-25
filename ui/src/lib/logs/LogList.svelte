<script lang="ts">
  // What devices sent, newest first: all of them, or one.
  import { onMount, untrack } from 'svelte'
  import { Download, RefreshCw } from '@lucide/svelte'
  import { api, type Device, type LogLine, type LogState } from '../api'
  import { saveCsv } from '../csv'
  import { compare } from '../fleet/fleet.svelte'
  import { dateTime } from '../format'
  import { me } from '../me.svelte'
  import { link, router } from '../router.svelte'

  let { device, devices }: { device: string; devices: Device[] } = $props()

  const FOLLOW_MS = 3_000
  const FRESH_MS = 20_000 // how long a new message stays marked
  const HOURS: Record<string, number> = { hour: 1, day: 24, week: 168 }

  let entries = $state.raw<LogLine[] | null>(null)
  let next = $state('')
  let reached = $state('')
  let st = $state.raw<LogState | null>(null)
  let q = $state('')
  let level = $state('')
  let period = $state('')
  let until = $state('')
  let follow = $state(false)
  let busy = $state(false)
  let error = $state('')
  let fresh = $state.raw<Map<string, number>>(new Map())
  let asked = 0

  const names = $derived(new Map(devices.map((d) => [d.id, d.name])))
  const sorted = $derived([...devices].sort((a, b) => compare(a.name, b.name)))

  async function load(how: 'new' | 'again' | 'older') {
    const mine = ++asked
    busy = true
    try {
      const p = await api.logs({
        device,
        q,
        level,
        since: period ? new Date(Date.now() - HOURS[period] * 3_600_000).toISOString() : '',
        until: until ? new Date(until).toISOString() : '',
        cursor: how === 'older' ? next : '',
      })
      if (mine !== asked) return // the filters changed meanwhile
      const now = Date.now()
      const marks = new Map(how === 'new' ? [] : [...fresh].filter(([, at]) => now - at < FRESH_MS))
      if (how === 'again' && entries) {
        const known = new Set(entries.map((e) => e.id))
        for (const e of p.entries) if (!known.has(e.id) && (!entries.length || e.time >= entries[0].time)) marks.set(e.id, now)
      }
      fresh = marks
      entries = how === 'older' ? [...(entries ?? []), ...p.entries] : p.entries
      next = p.next ?? ''
      reached = p.reached ?? ''
      error = ''
      st = await api.logState()
    } catch (e) {
      if (mine === asked) error = (e as Error).message
    } finally {
      if (mine === asked) busy = false
    }
  }

  let typed = ''
  $effect(() => {
    void [device, q, level, period, until]
    const wait = q === typed ? 0 : 400
    typed = q
    const t = setTimeout(() => untrack(() => load('new')), wait)
    return () => clearTimeout(t)
  })
  onMount(() => {
    const t = setInterval(() => follow && !busy && !document.hidden && load('again'), FOLLOW_MS)
    return () => clearInterval(t)
  })

  const filtered = $derived(!!(q.trim() || level || period || until))
  const time = (iso: string) =>
    new Date(iso).toLocaleString('en-GB', { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
  const show = (id: string) => router.go(id ? `/logs/messages/${id}` : '/logs', true)

  function save() {
    saveCsv(
      'log',
      ['Time', 'Device', 'Program', 'Level', 'Message'],
      (entries ?? []).map((e) => [e.time, names.get(e.device) ?? '', e.app ?? '', e.level, e.text]),
    )
  }
</script>

{#if st?.fault}
  <p class="bad" role="alert">Nothing is received. {st.fault}</p>
{/if}
{#if st && !st.on && !entries?.length && !filtered && !device}
  <div class="card empty">
    <h2>No logs are received yet</h2>
    <p>Devices can send their log and SNMP traps here, where they stay searchable even when a device is lost or restarted.</p>
    {#if me.can('admin') && !me.limited}
      <a class="button primary" href="/logs/receiving" onclick={link}>Set it up</a>
    {:else}
      <p>An administrator can turn it on.</p>
    {/if}
  </div>
{:else}
  <div class="toolbar">
    <select value={device} onchange={(e) => show(e.currentTarget.value)} aria-label="Device">
      <option value="">All devices</option>
      {#each sorted as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
    </select>
    <input class="grow" type="search" bind:value={q} placeholder="Program or text" aria-label="Search the log" />
    <select bind:value={level} aria-label="Level">
      <option value="">All levels</option>
      <option value="warning">Warnings and errors</option>
      <option value="error">Errors</option>
    </select>
    <select bind:value={period} aria-label="Period">
      <option value="">Any time</option>
      <option value="hour">Last hour</option>
      <option value="day">Last day</option>
      <option value="week">Last week</option>
    </select>
    <label class="until">Up to <input type="datetime-local" bind:value={until} disabled={follow} /></label>
    <span class="spacer"></span>
    <label class="check"><input type="checkbox" bind:checked={follow} disabled={!!until} />Follow</label>
    <button class="quiet" onclick={save} disabled={!entries?.length}><Download size={16} strokeWidth={1.5} />CSV</button>
    <button onclick={() => load('again')} disabled={busy}><RefreshCw size={16} strokeWidth={1.5} />Refresh</button>
  </div>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  <div class="card list">
    {#if !entries}
      <p class="muted pad">Loading</p>
    {:else}
      {#if entries.length}
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Received</th>{#if !device}<th>Device</th>{/if}<th class="late">Program</th><th>Message</th></tr></thead>
            <tbody>
              {#each entries as e (e.id)}
                <tr class={e.level} class:fresh={fresh.has(e.id)}>
                  <td class="time">{time(e.time)}</td>
                  {#if !device}
                    <td class="who"><button title="Only this device" onclick={() => show(e.device)}>{names.get(e.device) ?? 'Removed'}</button></td>
                  {/if}
                  <td class="late muted">{e.app ?? ''}</td>
                  <td class="text">{#if e.level !== 'info'}<span class="sr">{e.level}: </span>{/if}{e.text}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {:else if !next}
        <p class="muted pad">
          {filtered ? 'No message matches.' : device ? `Nothing was received from ${names.get(device) ?? 'this device'}.` : 'Nothing was received yet.'}
        </p>
      {/if}
      {#if next}
        <div class="more">
          <button class="quiet" disabled={busy} onclick={() => load('older')}>{busy ? 'Searching' : 'Older messages'}</button>
          {#if reached}<span class="muted">Searched back to {dateTime(reached)}</span>{/if}
        </div>
      {/if}
    {/if}
  </div>
{/if}

<style>
  .list {
    padding: 8px;
  }
  .pad {
    padding: 16px 12px;
  }
  .data td {
    height: 36px;
    vertical-align: top;
    padding-block: 8px;
  }
  .time {
    font: 13px/20px var(--mono);
    color: var(--text-2);
    width: 140px;
  }
  .who button {
    all: unset;
    cursor: pointer;
  }
  .who button:hover {
    text-decoration: underline;
  }
  .who button:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .data td.text {
    white-space: normal;
    overflow-wrap: anywhere;
    width: 100%;
  }
  .warning .text {
    color: var(--warning);
  }
  .error .text {
    color: var(--negative);
  }
  .fresh {
    background: var(--accent-soft);
  }
  .until {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .until input {
    width: auto;
  }
  .more {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 8px 4px 0;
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
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
  @media (max-width: 640px) {
    .late {
      display: none;
    }
    .time {
      width: auto;
      white-space: normal;
    }
    .data td.text {
      min-width: 160px;
    }
  }
</style>
