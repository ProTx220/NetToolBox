<script lang="ts">
  // Devices on the network that are not in the list: what a search found and what the devices of the list
  // hear. Each is added, or ignored for good.
  import { onMount } from 'svelte'
  import { ArrowLeft, RefreshCw, Settings2 } from '@lucide/svelte'
  import { api, type Device, type DevicePreset, type DriverInfo, type FoundDevice, type Inbox } from '../lib/api'
  import DeviceForm from '../lib/DeviceForm.svelte'
  import { ago, dateTime, duration } from '../lib/format'
  import { plural } from '../lib/jobs/jobs'
  import { live } from '../lib/live.svelte'
  import { link, router } from '../lib/router.svelte'
  import SearchForm from '../lib/found/SearchForm.svelte'
  import { every } from '../lib/found/found'

  let { drivers, devices = $bindable() }: { drivers: DriverInfo[]; devices: Device[] } = $props()

  let o = $state<Inbox | null>(null)
  let error = $state('')
  let acting = $state(false)
  let ignored = $state(false)
  let q = $state('')
  let marked = $state<Record<string, boolean>>({})
  let preset = $state<DevicePreset | null>(null)
  let setting = $state(false)

  const now = $derived(live.tick ? Date.parse(live.tick.time) : Date.now())
  const when = (t: string) => (now - Date.parse(t) < 48 * 3600_000 ? ago(t, now) : dateTime(t))
  const nameOf = (id: string) => devices.find((d) => d.id === id)?.name
  const fresh = $derived((o?.items ?? []).filter((i) => !i.ignored))
  const aside = $derived((o?.items ?? []).filter((i) => i.ignored))
  const address = (i: FoundDevice) => (i.address ?? '') + (i.port ? `:${i.port}` : '')
  const about = (i: FoundDevice) => [[i.vendor, i.model].filter(Boolean).join(' '), i.version, i.ssid].filter(Boolean).join(' · ')
  const shown = $derived.by(() => {
    const text = q.trim().toLowerCase()
    return (ignored ? aside : fresh).filter(
      (i) => !text || [i.name, about(i), address(i), i.mac, i.heard && nameOf(i.heard.device)].some((v) => v?.toLowerCase().includes(text)),
    )
  })
  const chosen = $derived(shown.filter((i) => marked[i.id]))
  const all = $derived(shown.length > 0 && chosen.length === shown.length)

  let timer = 0
  let gone = false
  async function follow() {
    clearTimeout(timer)
    try {
      if (!document.hidden || !o) o = await api.inbox()
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
    clearTimeout(timer)
    if (!gone) timer = window.setTimeout(follow, o?.busy ? 1000 : 15_000)
  }
  onMount(() => {
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  async function act(f: () => Promise<unknown>) {
    acting = true
    let failed = ''
    try {
      await f()
    } catch (e) {
      failed = (e as Error).message
    }
    await follow()
    if (failed) error = failed
    acting = false
  }

  function ignore(list: FoundDevice[], on: boolean) {
    marked = {}
    act(() => api.ignoreFound(list.map((i) => i.id), on))
  }

  function mark(list: FoundDevice[], on: boolean) {
    for (const i of list) {
      if (on) marked[i.id] = true
      else delete marked[i.id]
    }
  }

  const canAdd = (i: FoundDevice) => !!i.driver && drivers.some((d) => d.id === i.driver)
  // Why a device cannot be added by itself.
  const through = (i: FoundDevice) =>
    i.family === 'unifi' ? 'Add its UniFi controller' : i.family === 'edge' ? 'Add its UISP server' : 'Add its UISP or UniFi server'

  function added(d: Device) {
    preset = null
    devices = [...devices, d]
    api.pollDevice(d.id).catch(() => {})
    if (drivers.find((v) => v.id === d.driver)?.controller) router.go(`/devices/${d.id}/managed`) // which of its devices to add
    else follow()
  }

  const status = $derived.by(() => {
    if (!o) return error ? '' : 'Loading'
    if (o.busy) return 'Searching the network'
    const late = !!o.next && Date.parse(o.next) <= now
    return [
      o.last ? `Last search ${when(o.last)}` : 'No search yet',
      o.last && o.known ? `${plural(o.known)} of the list answered` : '',
      o.every ? (late ? 'the next one begins in a moment' : `runs ${every(o.every)}`) : 'runs only when asked',
    ]
      .filter(Boolean)
      .join(', ')
  })
</script>

<div class="page">
  <a class="back" href="/" onclick={link}><ArrowLeft size={16} strokeWidth={1.5} />Devices</a>
  <header class="page-head">
    <div class="titles">
      <h1>Found devices</h1>
      <p class="muted" role="status">{status}</p>
    </div>
    {#if o}
      <div class="actions">
        <button onclick={() => (setting = true)}><Settings2 size={16} strokeWidth={1.5} />Search settings</button>
        <button class="primary" onclick={() => act(api.searchDevices)} disabled={acting || o.busy}>
          <RefreshCw size={16} strokeWidth={1.5} class={o.busy ? 'spin' : ''} />{o.busy ? 'Searching' : 'Search now'}
        </button>
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}
  {#each o?.failed ?? [] as f (f)}<p class="bad" role="alert">The last search did not go through: {f}</p>{/each}

  {#if o && !o.items.length}
    <div class="card empty">
      <h2>{o.busy ? 'Searching' : o.last ? 'Nothing new on the network' : 'What else is on the network?'}</h2>
      {#if o.last && !o.busy}
        <p>
          A device you miss may have discovery switched off (MikroTik: IP › Neighbors › Discovery settings; airOS: Services › Device
          discovery; others: SNMP), or a firewall here may block UDP ports 5678, 10001 and 161. Networks behind a router are added
          under Search settings.
        </p>
      {:else}
        <p>
          A search asks the networks of the computer NetToolBox runs on for MikroTik and Ubiquiti devices, and each address there
          for SNMP. What your devices hear around them is listed here too.
        </p>
      {/if}
    </div>
  {:else if o}
    <div class="toolbar">
      {#if chosen.length}
        <span class="picked" role="status">{chosen.length} selected</span>
        <button onclick={() => ignore(chosen, !ignored)} disabled={acting}>{ignored ? 'Stop ignoring' : 'Ignore'}</button>
        <button class="quiet" onclick={() => (marked = {})}>Clear selection</button>
      {:else}
        <div class="segmented" role="group" aria-label="Which devices">
          <button aria-pressed={!ignored} onclick={() => (ignored = false)}>New <span class:warn={fresh.length > 0}>{fresh.length}</span></button>
          <button aria-pressed={ignored} onclick={() => (ignored = true)}>Ignored <span>{aside.length}</span></button>
        </div>
        <input class="grow" type="search" bind:value={q} placeholder="Name, address, model or MAC" aria-label="Filter devices" />
      {/if}
    </div>

    <div class="card list">
      {#if !shown.length}
        <p class="muted none">
          {q.trim() ? 'No device matches.' : ignored ? 'No device is ignored.' : 'Nothing new: every device found is in the list or ignored.'}
        </p>
      {:else}
        <div class="table-wrap">
          <table class="data">
            <thead>
              <tr>
                <th class="pick">
                  <label>
                    <input
                      type="checkbox"
                      checked={all}
                      indeterminate={chosen.length > 0 && !all}
                      onchange={(e) => mark(shown, e.currentTarget.checked)}
                      aria-label="Select all shown"
                    />
                  </label>
                </th>
                <th>Device</th>
                <th class="wide">Address</th>
                <th class="wide">Found</th>
                <th class="wide">Last seen</th>
                <th><span class="sr">Action</span></th>
              </tr>
            </thead>
            <tbody>
              {#each shown as i (i.id)}
                {@const by = i.heard && nameOf(i.heard.device)}
                <tr class:selected={marked[i.id]}>
                  <td class="pick">
                    <label>
                      <input
                        type="checkbox"
                        checked={!!marked[i.id]}
                        onchange={(e) => mark([i], e.currentTarget.checked)}
                        aria-label="Select {i.name || address(i)}"
                      />
                    </label>
                  </td>
                  <td class="who">
                    <p class="name">{i.name || address(i) || '—'}{#if i.factory}<span class="factory">Not set up</span>{/if}</p>
                    <p class="sub">{about(i) || 'It does not say what it is'}</p>
                    <p class="sub mono phone">{address(i)}</p>
                  </td>
                  <td class="wide">
                    <p class="mono">{address(i)}</p>
                    {#if i.mac}<p class="sub mono">{i.mac}</p>{/if}
                  </td>
                  <td class="wide">
                    <p>{dateTime(i.first)}</p>
                    <p class="sub">
                      {#if i.ignored && i.by}Ignored by {i.by}{:else if by}Heard by {by}{i.heard?.port ? ` on ${i.heard.port}` : ''}{:else if i.heard}Heard by a neighbor{:else}Answered a search{/if}
                    </p>
                  </td>
                  <td class="wide" title={i.uptime ? `Up for ${duration(i.uptime)} then` : undefined}>{when(i.last)}</td>
                  <td class="act">
                    <div>
                      {#if i.ignored}
                        <button class="quiet" onclick={() => ignore([i], false)} disabled={acting}>Stop ignoring</button>
                      {:else}
                        {#if !canAdd(i)}<span class="sub">{through(i)}</span>{/if}
                        <button class="quiet" onclick={() => ignore([i], true)} disabled={acting}>Ignore</button>
                        {#if canAdd(i)}<button onclick={() => (preset = { driver: i.driver!, host: address(i), name: i.name })}>Add</button>{/if}
                      {/if}
                    </div>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>
    <p class="muted foot">A device that is not seen for 30 days leaves this page by itself. An ignored one stays ignored.</p>
  {/if}
</div>

{#if preset}
  <DeviceForm {drivers} {preset} {devices} onSaved={added} onClose={() => (preset = null)} />
{:else if setting && o}
  <SearchForm {o} onSaved={follow} onClose={() => (setting = false)} />
{/if}

<style>
  .back {
    display: inline-flex;
    align-items: center;
    align-self: flex-start;
    gap: 8px;
    color: var(--text-2);
    text-decoration: none;
    margin-bottom: -8px;
  }
  .back:hover {
    color: var(--text);
  }
  .list {
    padding: 8px;
  }
  .none {
    padding: 16px 12px;
  }
  .foot {
    font-size: 13px;
  }
  .bad {
    color: var(--negative);
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 60ch;
  }
  .picked {
    font-weight: 500;
    padding: 0 8px 0 4px;
  }
  .data td {
    padding-top: 10px;
    padding-bottom: 10px;
  }
  .data .who {
    min-width: 180px;
    white-space: normal;
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .mono {
    font-family: var(--mono);
    font-size: 13px;
  }
  .factory {
    margin-left: 8px;
    color: var(--warning);
    font-size: 12px;
    font-weight: 400;
  }
  .data .pick {
    width: 40px;
    padding: 0;
  }
  .pick label {
    display: grid;
    place-items: center;
    width: 40px;
    min-height: 36px;
    cursor: pointer;
  }
  .pick input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .act > div {
    display: flex;
    justify-content: flex-end;
    align-items: center;
    gap: 8px;
  }
  .act .sub {
    white-space: normal;
    text-align: right;
  }
  .phone {
    display: none;
  }
  @media (max-width: 760px) {
    .wide {
      display: none;
    }
    .phone {
      display: block;
    }
    .data .who {
      min-width: 0;
    }
    .act > div {
      flex-direction: column;
      align-items: flex-end;
      gap: 4px;
    }
  }
  .actions :global(.spin) {
    animation: spin 900ms linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .actions :global(.spin) {
      animation: none;
    }
  }
</style>
