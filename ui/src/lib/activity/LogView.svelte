<script lang="ts">
  // The device's events log: groups, search on the device, levels, and a follow mode that marks new entries.
  import { untrack } from 'svelte'
  import { Download, RefreshCw } from '@lucide/svelte'
  import { api, ApiError, errorText, type LogEntry } from '../api'
  import { saveCsv } from '../csv'
  import { link } from '../router.svelte'

  let { deviceId, online, name }: { deviceId: string; online: boolean; name: string } = $props()

  const FOLLOW_MS = 5_000
  const FRESH_MS = 30_000 // how long a new entry stays marked

  let entries = $state.raw<LogEntry[] | null>(null)
  let groups = $state<string[]>([])
  let group = $state('')
  let search = $state('')
  let level = $state<'' | 'warning' | 'error'>('')
  let limit = $state(200)
  let follow = $state(false)
  let busy = $state(false)
  let error = $state('')
  let missing = $state(false)
  let fresh = $state.raw<Map<string, number>>(new Map()) // entry -> when it was first seen
  let asked = 0
  let received = $state(false)
  $effect(() => {
    const id = deviceId
    api.logState().then(
      (s) => (received = !!s.heard[id]),
      () => (received = false),
    )
  })

  const ABBR: Record<string, string> = { dhcp: 'DHCP', ppp: 'PPP', dns: 'DNS', lte: 'LTE', vpn: 'VPN', gps: 'GPS', sms: 'SMS' }
  const cap = (s = '') => ABBR[s] ?? s.charAt(0).toUpperCase() + s.slice(1)
  const key = (e: LogEntry) => `${e.group}|${e.id}|${e.time}`
  const shown = $derived((entries ?? []).filter((e) => !level || e.level === 'error' || e.level === level))

  // keep = a reload of the same view: entries that were not there before are marked as new.
  async function load(keep: boolean) {
    const mine = ++asked
    busy = true
    try {
      const r = await api.log(deviceId, group, search, limit)
      if (mine !== asked) return // the filters changed meanwhile: a newer answer is on its way
      const known = keep && entries ? new Set(entries.map(key)) : null
      const now = Date.now()
      const marks = new Map(keep ? [...fresh].filter(([, at]) => now - at < FRESH_MS) : [])
      if (known) for (const k of r.entries.map(key)) if (!known.has(k)) marks.set(k, now)
      fresh = marks
      entries = r.entries
      groups = r.groups
      error = ''
    } catch (e) {
      if (mine !== asked) return
      missing = e instanceof ApiError && e.notInstalled
      error = missing ? 'This device keeps no events log that can be read from here' : errorText(e)
      if (missing) follow = false
    } finally {
      if (mine === asked) busy = false
    }
  }

  // Filters: a new view. Typing waits a moment, the device searches its whole log.
  let typed = ''
  $effect(() => {
    void [deviceId, group, search, limit]
    if (!online) return
    const wait = search === typed ? 0 : 400
    typed = search
    const t = setTimeout(() => untrack(() => load(false)), wait)
    return () => clearTimeout(t)
  })
  $effect(() => {
    if (!follow || !online) return
    const t = setInterval(() => untrack(() => !busy && load(true)), FOLLOW_MS)
    return () => clearInterval(t)
  })

  function save() {
    saveCsv(
      `${name}_log`,
      ['Time', 'Log', 'Sender', 'Level', 'Event'],
      shown.map((e) => [e.time, cap(e.group), e.sender, e.level, e.text]),
    )
  }
</script>

<div class="toolbar">
  <select bind:value={group} aria-label="Log">
    <option value="">All logs</option>
    {#each groups as g (g)}<option value={g}>{cap(g)}</option>{/each}
  </select>
  <input class="grow" bind:value={search} placeholder="Search the log" aria-label="Search the log" />
  <select bind:value={level} aria-label="Level">
    <option value="">All levels</option>
    <option value="warning">Warnings and errors</option>
    <option value="error">Errors</option>
  </select>
  <select bind:value={limit} aria-label="How many entries">
    {#each [200, 500, 2000, 5000] as n (n)}<option value={n}>Last {n}</option>{/each}
  </select>
  <span class="spacer"></span>
  <label class="check"><input type="checkbox" bind:checked={follow} disabled={missing} />Follow</label>
  <button class="quiet" onclick={save} disabled={!shown.length}><Download size={16} strokeWidth={1.5} />CSV</button>
  <button onclick={() => load(true)} disabled={!online || busy}><RefreshCw size={16} strokeWidth={1.5} />Refresh</button>
</div>

{#if received}
  <p class="muted">It also sends its log here, where it stays: <a href="/logs/messages/{deviceId}" onclick={link}>received messages</a>.</p>
{/if}
{#if error}<p class={missing ? 'muted' : 'bad'} role="alert">{error}</p>{/if}

{#if !missing}
  <div class="card list">
    {#if !entries}
      <p class="muted pad">{error || !online ? 'No entries yet' : 'Reading from the device'}</p>
    {:else if !shown.length}
      <p class="muted pad">
        {#if search}Nothing matches “{search}”{:else if level}No {level === 'error' ? 'errors' : 'warnings or errors'} in the last {limit} entries{:else}The log is empty{/if}
      </p>
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Time</th><th>Log</th><th>Sender</th><th>Event</th></tr></thead>
          <tbody>
            {#each shown as e (key(e))}
              <tr class={e.level} class:fresh={fresh.has(key(e))}>
                <td class="mono-cell">{e.time}</td>
                <td class="muted">{cap(e.group)}</td>
                <td>
                  {#if e.sender}
                    <button class="sender" title="Show only “{e.sender}”" onclick={() => (search = e.sender!)}>{e.sender}</button>
                  {/if}
                </td>
                <td class="event">{#if e.level !== 'info'}<span class="sr">{e.level}: </span>{/if}{e.text}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if entries.length >= limit}<p class="muted pad">Older entries are not loaded</p>{/if}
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
  td {
    height: 36px !important;
  }
  .mono-cell {
    font-family: var(--mono);
    font-size: 13px;
    color: var(--text-2);
    width: 180px;
  }
  .event {
    white-space: normal !important;
    overflow-wrap: anywhere;
    padding-block: 8px !important;
    width: 100%;
  }
  .warning .event {
    color: var(--warning);
  }
  .error .event {
    color: var(--negative);
  }
  .fresh {
    background: var(--accent-soft);
  }
  .sender {
    all: unset;
    cursor: pointer;
  }
  .sender:hover {
    text-decoration: underline;
  }
  .sender:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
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
</style>
