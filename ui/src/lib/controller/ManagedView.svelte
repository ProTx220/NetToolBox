<script lang="ts">
  // The devices a controller manages, and which of them to add to the list.
  import { untrack } from 'svelte'
  import { Plus } from '@lucide/svelte'
  import { api, errorText, type Device, type Managed } from '../api'
  import { stateLed, stateText } from '../format'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { link } from '../router.svelte'

  let { device, online, onAdopted }: { device: Device; online: boolean; onAdopted: (list: Device[]) => void } = $props()

  const RELOAD_MS = 15_000

  let list = $state<Managed[] | null>(null)
  let error = $state('')
  let filter = $state('')
  let fresh = $state(false) // only those not in the list yet
  let ticked = $state<Record<string, boolean>>({}) // what somebody changed; otherwise new devices are chosen, customers' are not
  let sites = $state<Record<string, string>>({}) // a group below -> the site here
  let whole = $state<Record<string, boolean>>({}) // groups shown to the end
  let busy = $state(false)
  let notice = $state('')

  const admin = $derived(me.can('admin'))
  const SHOWN = 100 // of a group at first: a provider has thousands of customers
  // Customers' devices stand apart from the provider's own at the same site.
  const siteOf = (d: Managed) => (d.site ?? '') + (d.customer ? '\ncustomers' : '')
  const picks = (d: Managed) => ticked[d.ref] ?? !d.customer
  const isNew = $derived((list ?? []).filter((d) => !d.known))
  const shown = $derived.by(() => {
    const q = filter.trim().toLowerCase()
    return (fresh ? isNew : (list ?? [])).filter(
      (d) => !q || [d.name, d.kind, d.model, d.mac, d.address, d.site, d.customer].some((v) => v?.toLowerCase().includes(q)),
    )
  })
  const groups = $derived.by(() => {
    const by = new Map<string, Managed[]>()
    for (const d of shown) by.set(siteOf(d), [...(by.get(siteOf(d)) ?? []), d])
    for (const g of by.values()) g.sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
    return [...by].map(([key, devices]) => ({ key, site: devices[0].site ?? '', customers: !!devices[0].customer, devices }))
  })
  const chosen = $derived(admin ? shown.filter((d) => !d.known && picks(d)) : [])

  async function load() {
    try {
      const l = await api.managed(device.id)
      const several = new Set(l.map((d) => d.site ?? '')).size > 1
      // One division on the controller says nothing; several are what the sites here are.
      for (const d of l) sites[siteOf(d)] ??= several ? (d.site ?? '') : (device.site ?? '')
      list = l
      error = ''
    } catch (e) {
      error = errorText(e)
    }
  }

  $effect(() => {
    if (!online) return
    untrack(load)
    const t = setInterval(load, RELOAD_MS)
    return () => clearInterval(t)
  })

  async function add() {
    busy = true
    notice = ''
    try {
      const made = await api.adopt(device.id, chosen.map((d) => ({ ref: d.ref, site: (sites[siteOf(d)] ?? '').trim() })))
      onAdopted(made)
      notice = made.length === 1 ? `${made[0].name} is in the list now` : `${made.length} devices are in the list now`
      await load()
    } catch (e) {
      error = errorText(e)
    } finally {
      busy = false
    }
  }

  function mark(l: Managed[], on: boolean) {
    for (const d of l) if (!d.known) ticked[d.ref] = on
  }
</script>

<div class="toolbar">
  <div class="segmented" role="group" aria-label="Which devices">
    <button aria-pressed={!fresh} onclick={() => (fresh = false)}>All <span>{list?.length ?? 0}</span></button>
    <button aria-pressed={fresh} onclick={() => (fresh = true)}>Not in the list <span>{isNew.length}</span></button>
  </div>
  <input class="grow" type="search" bind:value={filter} placeholder="Name, model or address" aria-label="Filter devices" />
  <span class="spacer"></span>
  {#if admin && isNew.length}
    <button class="primary" onclick={add} disabled={busy || !chosen.length}>
      <Plus size={16} strokeWidth={1.5} />{busy ? 'Adding' : !chosen.length ? 'Add devices' : chosen.length === 1 ? 'Add 1 device' : `Add ${chosen.length} devices`}
    </button>
  {/if}
</div>

{#if notice}<p class="muted" role="status">{notice}</p>{/if}
{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if !list}
  <div class="card"><p class="muted">{!online ? 'The controller does not answer, so its devices are not known now.' : error ? 'No list yet' : 'Reading from the controller'}</p></div>
{:else if !shown.length}
  <div class="card">
    <p class="muted">
      {!list.length ? 'This controller has adopted no devices.' : filter ? `Nothing matches “${filter}”` : 'All of its devices are in the list.'}
    </p>
  </div>
{/if}

{#each groups as g (g.key)}
  {@const fresh = g.devices.filter((d) => !d.known)}
  {@const picked = fresh.filter(picks).length}
  <div class="card list">
    <div class="head">
      <h2>{g.site || 'Devices'}{#if g.customers}<span class="muted">, at customers</span>{/if}</h2>
      {#if admin && fresh.length}
        <label>
          <span class="muted">Add to site</span>
          <input bind:value={sites[g.key]} placeholder="No site" spellcheck="false" />
        </label>
      {/if}
    </div>
    <div class="table-wrap">
      <table class="data">
        <thead>
          <tr>
            {#if admin}
              <th class="pick">
                {#if fresh.length}
                  <input
                    type="checkbox"
                    checked={picked === fresh.length}
                    indeterminate={picked > 0 && picked < fresh.length}
                    onchange={(e) => mark(fresh, e.currentTarget.checked)}
                    aria-label="Select all new devices of {g.site}{g.customers ? ', at customers' : ''}"
                  />
                {/if}
              </th>
            {/if}
            <th>Device</th>
            <th>Model</th>
            <th>Address</th>
            <th>Firmware</th>
            <th>State</th>
            <th><span class="sr">In the list</span></th>
          </tr>
        </thead>
        <tbody>
          {#each whole[g.key] ? g.devices : g.devices.slice(0, SHOWN) as d (d.ref)}
            <tr>
              {#if admin}
                <td class="pick">
                  {#if !d.known}
                    <input type="checkbox" checked={picks(d)} onchange={(e) => mark([d], e.currentTarget.checked)} aria-label="Select {d.name}" />
                  {/if}
                </td>
              {/if}
              <td>
                <p class="name">{d.name}</p>
                {#if d.customer && d.customer !== d.name}<p class="sub">{d.customer}</p>{:else}<p class="sub mono">{d.mac}</p>{/if}
              </td>
              <td>
                <p>{d.model}</p>
                <p class="sub">{d.kind}</p>
              </td>
              <td class="mono">{d.address || '—'}</td>
              <td class="mono">{d.firmware || '—'}</td>
              <td title={d.note}>
                <span class="with-led"><Led state={stateLed(d.state)} label={stateText[d.state]} />{stateText[d.state]}</span>
              </td>
              <td class="act">{#if d.known}<a href={`/devices/${d.known}`} onclick={link}>Open</a>{/if}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if !whole[g.key] && g.devices.length > SHOWN}
      <button class="rest" onclick={() => (whole[g.key] = true)}>Show all {g.devices.length}</button>
    {/if}
  </div>
{/each}

<style>
  .list {
    padding: 8px;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px 16px;
    min-height: 52px;
    padding: 8px 12px;
  }
  .head h2 {
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  .rest {
    margin: 8px 12px;
  }
  .head label {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .head input {
    width: 200px;
  }
  .data .pick {
    width: 40px;
  }
  .pick input {
    display: block;
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .data td {
    height: 52px;
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .mono {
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
  }
  .bad {
    color: var(--negative);
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
</style>
