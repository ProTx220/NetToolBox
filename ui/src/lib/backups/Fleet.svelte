<script lang="ts">
  // Every device with its last backup, the next one, and what is wrong.
  import { Archive } from '@lucide/svelte'
  import { api, type BackupOverview, type BackupState, type Device } from '../api'
  import { compare } from '../fleet/fleet.svelte'
  import { bytes, dateTime } from '../format'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { link, router } from '../router.svelte'
  import { works } from './plans'

  let {
    data,
    devices,
    run,
    reload,
    onChange,
  }: {
    data: BackupOverview
    devices: Device[]
    run: (ids: string[]) => Promise<void>
    reload: () => Promise<void>
    onChange: (d: BackupOverview) => void
  } = $props()

  type Row = { d: Device; b: BackupState }
  type View = 'all' | 'problems' | 'none'

  let view = $state<View>('all')
  let text = $state('')
  let marked = $state<Record<string, boolean>>({})
  let busy = $state(false)
  let error = $state('')

  const bad = (b: BackupState) => b.status === 'failed' || b.status === 'waiting'
  const rows = $derived.by(() => {
    const by = new Map(data.devices.map((b) => [b.id, b]))
    return devices
      .flatMap((d): Row[] => {
        const b = by.get(d.id)
        return b ? [{ d, b }] : []
      })
      .sort((x, y) => Number(bad(y.b)) - Number(bad(x.b)) || compare(x.d.name, y.d.name))
  })
  const problems = $derived(rows.filter((r) => bad(r.b)).length)
  const none = $derived(rows.filter((r) => !r.b.lastOk).length)
  const shown = $derived.by(() => {
    const q = text.trim().toLowerCase()
    return rows.filter(
      (r) =>
        (view === 'all' || (view === 'problems' ? bad(r.b) : !r.b.lastOk)) &&
        (!q || `${r.d.name} ${r.d.site ?? ''} ${r.d.host}`.toLowerCase().includes(q)),
    )
  })
  const chosen = $derived(shown.filter((r) => marked[r.d.id]))
  const allMarked = $derived(shown.length > 0 && chosen.length === shown.length)
  const planned = $derived(data.plans.some(works))
  const working = $derived(rows.filter((r) => r.b.status === 'running' || r.b.status === 'queued').length)
  const queued = $derived(rows.some((r) => r.b.status === 'queued'))

  function mark(on: boolean) {
    for (const { d } of shown) {
      if (on) marked[d.id] = true
      else delete marked[d.id]
    }
  }

  async function act(f: () => Promise<void>) {
    busy = true
    error = ''
    try {
      await f()
    } catch (e) {
      error = (e as Error).message
      await reload()
    } finally {
      busy = false
    }
  }
  const start = (ids: string[]) =>
    act(async () => {
      await run(ids)
      marked = {}
    })
  const stop = () => act(async () => onChange(await api.stopBackups()))

  const open = (d: Device) => router.go(me.can('operator') ? `/devices/${d.id}/maintenance` : `/devices/${d.id}`)
  function onKey(e: KeyboardEvent, d: Device) {
    if (e.key === 'Enter' && e.target === e.currentTarget) open(d)
  }

  function status(b: BackupState): { led: 'on' | 'warn' | 'fault' | 'off'; text: string; more?: string } {
    switch (b.status) {
      case 'running':
        return { led: 'on', text: 'Backing up' }
      case 'queued':
        return { led: 'off', text: 'In the queue' }
      case 'waiting':
        return { led: 'warn', text: 'Waiting for the device to answer', more: b.error }
      case 'failed':
        return { led: 'fault', text: b.error ?? 'Failed', more: b.retry ? `Tries again ${dateTime(b.retry)}` : undefined }
    }
    if (!b.lastOk) return { led: 'off', text: b.next ? 'No backup yet' : 'Not scheduled' }
    return { led: 'on', text: 'Fine', more: b.noFiles ? 'Configuration only, no backup file from this firmware' : undefined }
  }
</script>

{#if !devices.length}
  <div class="card empty"><p>{me.can('admin') ? 'Add a device first, then it can be backed up.' : 'No devices to back up.'}</p></div>
{:else}
  {#if !planned}
    <div class="card setup">
      <div>
        <h2>No schedule yet</h2>
        <p class="muted">NetToolBox can back up every device at night and tell you when a configuration has changed.</p>
      </div>
      {#if me.can('admin')}<a class="button" href="/backups/schedule" onclick={link}>Set a schedule</a>{/if}
    </div>
  {/if}

  <div class="toolbar">
    {#if chosen.length}
      <span class="picked" role="status">{chosen.length} selected</span>
      <button class="primary" disabled={busy} onclick={() => start(chosen.map((r) => r.d.id))}>
        <Archive size={16} strokeWidth={1.5} />Back up now
      </button>
      <button class="quiet" onclick={() => (marked = {})}>Clear selection</button>
    {:else}
      <input class="grow" type="search" placeholder="Name, site or address" bind:value={text} aria-label="Search" />
      <div class="segmented" role="group" aria-label="Show">
        <button aria-pressed={view === 'all'} onclick={() => (view = 'all')}>All <span>{rows.length}</span></button>
        <button aria-pressed={view === 'problems'} onclick={() => (view = 'problems')}
          >Problems <span class:warn={problems > 0}>{problems}</span></button
        >
        <button aria-pressed={view === 'none'} onclick={() => (view = 'none')}>Without backup <span>{none}</span></button>
      </div>
      <span class="spacer"></span>
      {#if working}
        <span class="muted" role="status">{working} left</span>
        {#if queued && me.can('operator') && !me.limited}<button disabled={busy} onclick={stop}>Stop</button>{/if}
      {:else if planned && me.can('operator')}
        <button disabled={busy} onclick={() => start([])}><Archive size={16} strokeWidth={1.5} />Back up all now</button>
      {/if}
    {/if}
  </div>
  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  <div class="card list">
    {#if shown.length}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              {#if me.can('operator')}
                <th class="pick">
                  <label>
                    <input
                      type="checkbox"
                      aria-label="Select all"
                      checked={allMarked}
                      indeterminate={chosen.length > 0 && !allMarked}
                      onchange={(e) => mark(e.currentTarget.checked)}
                    />
                  </label>
                </th>
              {/if}
              <th>Device</th>
              <th>State</th>
              <th>Last backup</th>
              <th>Last change seen</th>
              <th class="num">Files</th>
            </tr>
          </thead>
          <tbody>
            {#each shown as { d, b } (d.id)}
              {@const s = status(b)}
              <tr class="click" class:selected={marked[d.id]} tabindex="0" onclick={() => open(d)} onkeydown={(e) => onKey(e, d)}>
                {#if me.can('operator')}
                  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
                  <td class="pick" onclick={(e) => e.stopPropagation()}>
                    <label>
                      <input
                        type="checkbox"
                        aria-label="Select {d.name}"
                        checked={!!marked[d.id]}
                        onchange={(e) => {
                          if (e.currentTarget.checked) marked[d.id] = true
                          else delete marked[d.id]
                        }}
                      />
                    </label>
                  </td>
                {/if}
                <td>
                  <div class="name">{d.name}</div>
                  {#if d.site}<div class="sub">{d.site}</div>{/if}
                </td>
                <td class="state">
                  <div class="with-led"><Led state={s.led} label="" /><span>{s.text}</span></div>
                  {#if s.more}<div class="sub under">{s.more}</div>{/if}
                </td>
                <td>
                  {b.lastOk ? dateTime(b.lastOk) : '—'}
                  {#if b.next}<div class="sub">next {dateTime(b.next)}</div>{/if}
                </td>
                <td>
                  {#if b.changed}{dateTime(b.changed)}<div class="sub">{b.change}</div>{:else}—{/if}
                </td>
                <td class="num">{b.files || '—'}{#if b.files}<div class="sub">{bytes(b.size)}</div>{/if}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="muted nothing">
        {text ? 'No device matches.' : !rows.length ? 'None of the devices here has settings NetToolBox can back up.' : view === 'problems' ? 'No backup has a problem.' : 'Every device has a backup.'}
      </p>
    {/if}
  </div>
{/if}

<style>
  .setup {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 16px;
  }
  .setup h2 {
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
    margin-bottom: 4px;
  }
  .list {
    padding: 8px;
  }
  .picked {
    font-weight: 500;
    padding: 0 8px 0 4px;
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .click td {
    height: 56px;
  }
  .data td.state {
    white-space: normal;
    min-width: 220px;
    max-width: 360px;
    padding-block: 8px;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
    overflow-wrap: anywhere;
  }
  .under {
    padding-left: 18px;
  }
  .data .pick {
    width: 40px;
    padding: 0;
  }
  .pick label {
    display: grid;
    place-items: center;
    width: 40px;
    height: 100%;
    min-height: 36px;
    cursor: pointer;
  }
  .pick input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .nothing {
    padding: 16px 12px;
  }
  .bad {
    color: var(--negative);
  }
</style>
