<script lang="ts">
  // Everyone on the device's networks: DHCP leases, the ARP table, Wi-Fi and a network scan in one list.
  import { onDestroy, untrack } from 'svelte'
  import { Activity, ArrowDown, ArrowUp, Ban, Download, Power, Radar, RotateCw, Undo2 } from '@lucide/svelte'
  import { api, errorText, type Client } from '../api'
  import Confirm from '../Confirm.svelte'
  import { saveCsv } from '../csv'
  import { duration } from '../format'
  import Led from '../Led.svelte'
  import { router } from '../router.svelte'
  import { toolsOf } from '../tools/tools.svelte'

  let {
    deviceId,
    online,
    name,
    canPing = false,
    canScan = false,
    canWake = false,
    canControl = false,
  }: { deviceId: string; online: boolean; name: string; canPing?: boolean; canScan?: boolean; canWake?: boolean; canControl?: boolean } = $props()

  const RELOAD_MS = 15_000

  let list = $state<Client[] | null>(null)
  let error = $state('')
  let notice = $state('')
  let filter = $state('')
  let sort = $state<{ key: 'ip' | 'name' | 'state'; down: boolean }>({ key: 'ip', down: false })
  let scanning = $state(false)
  let found = $state(0)
  let gone = false

  const stateText = { online: 'Answering', idle: 'Not seen lately', offline: 'Not answering', unknown: 'Has a lease', blocked: 'Blocked' }
  const led = { online: 'on', idle: 'warn', offline: 'fault', unknown: 'off', blocked: 'off' } as const
  const sourceText: Record<string, string> = { dhcp: 'DHCP', arp: 'ARP', wifi: 'Wi-Fi', scan: 'Scan', wired: 'Cable', bridge: 'MAC table' }
  const seenIn = (c: Client) =>
    c.sources.map((s) => (s === 'wifi' && c.signal !== undefined ? `Wi-Fi ${c.signal} dBm` : (sourceText[s] ?? s))).join(', ')
  const rank = { online: 0, idle: 1, unknown: 2, offline: 3, blocked: 4 }

  const title = (c: Client) => c.name || c.vendor || c.ip || c.mac || ''
  const answering = $derived(list?.filter((c) => c.state === 'online').length ?? 0)
  const blocked = $derived(list?.filter((c) => c.state === 'blocked').length ?? 0)
  const leases = $derived(list?.some((c) => c.leaseSec !== undefined) ?? false)
  const shown = $derived.by(() => {
    const q = filter.trim().toLowerCase()
    const hit = (list ?? []).filter(
      (c) => !q || [c.name, c.ip, c.mac, c.vendor, c.interface].some((v) => v?.toLowerCase().includes(q)),
    )
    // The backend sorts by address, so equal names and states keep that order.
    if (sort.key === 'name') hit.sort((a, b) => Number(!a.name) - Number(!b.name) || (a.name ?? '').localeCompare(b.name ?? ''))
    if (sort.key === 'state') hit.sort((a, b) => rank[a.state] - rank[b.state])
    return sort.down ? hit.reverse() : hit
  })

  async function load() {
    try {
      list = await api.clients(deviceId)
      error = ''
    } catch (e) {
      error = errorText(e)
    }
  }

  async function scan() {
    scanning = true
    found = 0
    notice = ''
    try {
      await api.scanStart(deviceId)
      for (let i = 0; i < 120 && !gone; i++) {
        await new Promise((r) => setTimeout(r, 1500))
        const s = await api.scanStatus(deviceId)
        found = s.found
        if (!s.running) {
          notice = `The scan found ${s.found === 1 ? '1 device' : `${s.found} devices`}`
          await load()
          return
        }
      }
      if (!gone) notice = 'The scan is taking long. It goes on on the device; look again later'
    } catch (e) {
      error = errorText(e)
    } finally {
      scanning = false
    }
  }

  async function wake(c: Client) {
    notice = ''
    try {
      await api.wake(deviceId, c.mac!, c.name ?? '')
      notice = `Wake-on-LAN packet sent to ${title(c)}. It works when the computer is set up for it`
    } catch (e) {
      error = errorText(e)
    }
  }

  // Keeping a client off the network, letting it back, dropping its Wi-Fi link.
  let blocking = $state<Client | null>(null)
  let undo = $state<Client | null>(null) // just blocked: the way back is at hand even where the list no longer has it
  let changing = $state('')

  async function control(what: 'block' | 'unblock' | 'reconnect', c: Client) {
    await api.clientControl(deviceId, what, c.mac!, c.name ?? '')
    error = ''
    undo = what === 'block' ? c : null
    notice = {
      block: `${title(c)} is blocked: this network does not let it in, by cable or Wi-Fi`,
      unblock: `${title(c)} is let back. It may take a minute to connect`,
      reconnect: `${title(c)} was dropped and connects anew`,
    }[what]
    await load()
  }

  async function now(what: 'unblock' | 'reconnect', c: Client) {
    changing = c.mac!
    notice = ''
    try {
      await control(what, c)
    } catch (e) {
      error = errorText(e)
    } finally {
      changing = ''
    }
  }

  // The device pings the client: the Tools tab shows how it answers.
  function ping(c: Client) {
    toolsOf(deviceId).run('ping', c.ip!, true)
    router.go(`/devices/${deviceId}/tools/ping`)
  }

  function by(key: typeof sort.key) {
    sort = { key, down: sort.key === key ? !sort.down : false }
  }

  function save() {
    saveCsv(
      `${name}_clients`,
      ['Name', 'IP address', 'MAC address', 'Vendor', 'Interface', 'State', 'Seen in', 'Lease left, s', 'Signal, dBm'],
      shown.map((c) => [c.name, c.ip, c.mac, c.vendor, c.interface, stateText[c.state], c.sources.join(' '), c.leaseSec, c.signal]),
    )
  }

  $effect(() => {
    if (!online || !deviceId) return
    untrack(load)
    const t = setInterval(load, RELOAD_MS)
    return () => clearInterval(t)
  })
  onDestroy(() => (gone = true))
</script>

{#snippet head(key: typeof sort.key, label: string)}
  <th aria-sort={sort.key === key ? (sort.down ? 'descending' : 'ascending') : undefined}>
    <button class="sort" onclick={() => by(key)}>
      {label}{#if sort.key === key}{#if sort.down}<ArrowDown size={14} strokeWidth={1.5} />{:else}<ArrowUp size={14} strokeWidth={1.5} />{/if}{/if}
    </button>
  </th>
{/snippet}

<div class="toolbar">
  <input class="grow" bind:value={filter} placeholder="Name, address or vendor" aria-label="Filter clients" />
  <span class="muted" role="status">
    {#if list}{list.length === 1 ? '1 client' : `${list.length} clients`}, {answering} answering{blocked ? `, ${blocked} blocked` : ''}{/if}
  </span>
  <span class="spacer"></span>
  <button class="quiet" onclick={save} disabled={!shown.length}><Download size={16} strokeWidth={1.5} />CSV</button>
  {#if canScan}
    <button onclick={scan} disabled={!online || scanning} title="The device probes its LAN for hosts that use no DHCP">
      <Radar size={16} strokeWidth={1.5} />{scanning ? `Scanning, ${found} found` : 'Scan network'}
    </button>
  {/if}
</div>

{#if notice}
  <p class="muted" role="status">
    {notice}{#if undo && !list?.some((x) => x.mac === undo?.mac && x.state === 'blocked')}{@const c = undo}<button class="quiet undo" disabled={!!changing} onclick={() => now('unblock', c)}>Unblock</button>{/if}
  </p>
{/if}
{#if error}<p class="bad" role="alert">{error}</p>{/if}

<div class="card list">
  {#if !list}
    <p class="muted pad">{error || !online ? 'No list yet' : 'Reading from the device'}</p>
  {:else if !list.length}
    <p class="muted pad">{canScan ? 'Nobody is connected, or the clients use no DHCP and have been silent. A scan finds those.' : 'Nobody is connected.'}</p>
  {:else if !shown.length}
    <p class="muted pad">Nothing matches “{filter}”</p>
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead>
          <tr>
            {@render head('name', 'Client')}
            {@render head('ip', 'IP address')}
            <th>MAC address</th>
            <th>Interface</th>
            {@render head('state', 'State')}
            <th>Seen in</th>
            {#if leases}<th class="num">Lease left</th>{/if}
            <th><span class="sr">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each shown as c, i (`${c.mac}|${c.ip}|${i}`)}
            <tr>
              <td>
                <p class:muted={!c.name}>{c.name || 'No name'}</p>
                {#if c.vendor}<p class="sub">{c.vendor}</p>{/if}
              </td>
              <td class="mono-cell">{c.ip ?? '—'}</td>
              <td class="mono-cell">{c.mac || '—'}</td>
              <td>{c.interface ?? '—'}</td>
              <td><span class="with-led"><Led state={led[c.state]} label={stateText[c.state]} />{stateText[c.state]}</span></td>
              <td class="muted">{seenIn(c) || '—'}</td>
              {#if leases}<td class="num">{c.leaseSec === undefined ? '—' : duration(c.leaseSec)}</td>{/if}
              <td class="act">
                {#if canPing && c.ip}
                  <button class="quiet" disabled={!online} onclick={() => ping(c)} aria-label="Ping {title(c)} from the device">
                    <Activity size={16} strokeWidth={1.5} />Ping
                  </button>
                {/if}
                {#if canWake && c.mac && c.state !== 'online' && c.state !== 'blocked'}
                  <button class="quiet" disabled={!online} onclick={() => wake(c)} aria-label="Wake {title(c)}">
                    <Power size={16} strokeWidth={1.5} />Wake
                  </button>
                {/if}
                {#if canControl && c.mac}
                  {#if c.state === 'blocked'}
                    <button class="quiet" disabled={!online || changing === c.mac} onclick={() => now('unblock', c)} aria-label="Unblock {title(c)}">
                      <Undo2 size={16} strokeWidth={1.5} />Unblock
                    </button>
                  {:else}
                    {#if c.sources.includes('wifi')}
                      <button class="quiet" disabled={!online || changing === c.mac} onclick={() => now('reconnect', c)} aria-label="Reconnect {title(c)}">
                        <RotateCw size={16} strokeWidth={1.5} />Reconnect
                      </button>
                    {/if}
                    <button class="quiet" disabled={!online} onclick={() => (blocking = c)} aria-label="Block {title(c)}">
                      <Ban size={16} strokeWidth={1.5} />Block
                    </button>
                  {/if}
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if blocking}
  {@const c = blocking}
  <Confirm
    title="Block {title(c)}?"
    text="{c.name && c.mac ? `${c.mac} is` : 'It is'} dropped at once and cannot connect to this UniFi site any more, by cable or Wi-Fi, until it is unblocked."
    action="Block"
    danger
    onConfirm={() => control('block', c)}
    onClose={() => (blocking = null)}
  />
{/if}

<style>
  .undo {
    margin-left: 8px;
  }
  .list {
    padding: 8px;
  }
  .pad {
    padding: 16px 12px;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .sort {
    all: unset;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    cursor: pointer;
  }
  .sort:hover {
    color: var(--text);
  }
  .sort:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .mono-cell {
    font-family: var(--mono);
    font-size: 13px;
  }
  .with-led {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .act {
    text-align: right;
    width: 184px;
    white-space: nowrap;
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
