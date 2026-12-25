<script lang="ts">
  // The open services of one device: who can reach them, what is wrong with that and where to change it.
  import { onMount } from 'svelte'
  import { ArrowLeft, RefreshCw } from '@lucide/svelte'
  import { api, type Device, type Exposure, type OpenService } from '../api'
  import AsideDialog from '../AsideDialog.svelte'
  import { dateTime } from '../format'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'
  import { me } from '../me.svelte'
  import { link } from '../router.svelte'
  import { reach, stands } from './exposure'

  let { id, devices }: { id: string; devices: Device[] } = $props()

  let o = $state<Exposure | null>(null)
  let error = $state('')
  let busy = $state(false)
  let aside = $state<OpenService | null>(null)

  const operator = me.can('operator')
  const d = $derived(devices.find((x) => x.id === id))
  const s = $derived(o ? stands(o, devices).find((x) => x.d.id === id) : undefined)
  const caps = $derived((live.snapshots[id] ?? d?.snapshot)?.caps ?? [])
  const settings = $derived(operator && caps.includes('settings'))

  let timer = 0
  let gone = false
  async function follow() {
    clearTimeout(timer)
    try {
      if (!document.hidden || !o) o = await api.exposure(id)
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
    clearTimeout(timer)
    if (!gone) timer = window.setTimeout(follow, o?.devices[0]?.busy ? 1000 : 20_000)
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
  const look = () =>
    act(async () => {
      if (!(await api.checkExposure([id])).asked) throw new Error('It does not answer now, so it cannot be asked')
    })
  const light = (x: OpenService) => (x.aside || x.level === 'fine' ? 'off' : x.level === 'danger' ? 'fault' : 'warn')
</script>

<div class="page">
  <a class="back" href="/updates/services" onclick={link}><ArrowLeft size={16} strokeWidth={1.5} />Open services</a>
  <header class="page-head">
    <div class="titles">
      <h1>{d?.name ?? 'Device'}</h1>
      {#if !o}
        {#if !error}<p class="muted">Loading</p>{/if}
      {:else if s?.row.at}
        <p class="muted">
          {#if s.row.public?.length}On the internet as <span class="mono">{s.row.public.join(', ')}</span>.{:else}It has no public address of its own.{/if}
          Read {dateTime(s.row.at)}.
        </p>
      {/if}
    </div>
    {#if operator && s && !(s.row.reason && !s.row.at && caps.length && !caps.includes('access'))}
      <div class="actions">
        <button disabled={busy || s.row.busy} onclick={look}><RefreshCw size={16} strokeWidth={1.5} />{s.row.busy ? 'Reading' : 'Look now'}</button>
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}
  {#if s?.row.error}<p class="bad">Could not be read: {s.row.error}</p>{/if}

  {#if o && !s}
    <div class="card empty"><p>There is no such device.</p></div>
  {:else if s && !s.row.at}
    {#if s.row.reason}<div class="card empty"><p>{s.row.reason}.</p></div>{/if}
  {:else if s && !s.row.services.length}
    <div class="card empty"><p>None of the services looked at is switched on.</p></div>
  {:else if s}
    <ul class="card services">
      {#each s.row.services as x (x.id + x.port)}
        <li>
          <div class="line">
            <Led state={light(x)} label="" />
            <span class="name">{x.name}</span>
            <span class="port mono">{x.port}/{x.proto}</span>
            <span class="who">{reach[x.reach]}</span>
            {#if operator && x.level !== 'fine' && !x.aside}
              <button class="quiet" onclick={() => (aside = x)} aria-label="Set {x.name} aside">Set aside</button>
            {/if}
          </div>
          <div class="text">
            {#if x.level !== 'fine'}<p>{x.why}.</p>{/if}
            {#if x.from?.length}<p class="muted">Answers only <span class="mono">{x.from.join(', ')}</span></p>{/if}
            {#if x.aside}
              <p class="muted">
                Set aside{x.aside.device ? '' : ' for all devices'}{x.aside.by ? ` by ${x.aside.by}` : ''}, {dateTime(x.aside.at)}{x.aside.note
                  ? `: ${x.aside.note}`
                  : ''}
                {#if operator && (x.aside.device || !me.limited)}
                  <button
                    class="quiet again"
                    disabled={busy}
                    onclick={() => act(() => api.acceptService(x.id, { on: false, device: x.aside?.device ?? '', note: '' }))}>Count it again</button
                  >
                {/if}
              </p>
            {:else if x.fix}
              <p class="muted">
                {x.fix}.
                {#if settings && x.page}<a href="/devices/{id}/settings/{x.page.map(encodeURIComponent).join('/')}" onclick={link}>Open its settings</a>{/if}
              </p>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {/if}
</div>

{#if aside}
  {@const x = aside}
  <AsideDialog
    name={x.name}
    help="For when it has to be open like this. It is not counted any more and raises no alert, until more people can reach it than now."
    example="Needed for the monitoring of the provider"
    device={d}
    save={(b) => api.acceptService(x.id, { ...b, reach: x.reach })}
    onSaved={follow}
    onClose={() => (aside = null)}
  />
{/if}

<style>
  .back {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    align-self: flex-start;
    color: var(--text-2);
    text-decoration: none;
    margin-bottom: -12px;
  }
  .back:hover {
    color: var(--text);
  }
  .services {
    list-style: none;
    margin: 0;
    padding: 4px 20px;
  }
  .services li {
    padding: 12px 0;
    border-bottom: 1px solid var(--border);
  }
  .services li:last-child {
    border-bottom: none;
  }
  .line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    column-gap: 12px;
    min-height: 36px;
  }
  .name {
    font-weight: 500;
  }
  .port,
  .who {
    color: var(--text-2);
  }
  .who {
    margin-left: auto;
  }
  .text {
    margin-left: 20px;
    max-width: 72ch;
  }
  .text p {
    margin: 0 0 4px;
    overflow-wrap: anywhere;
  }
  .again {
    height: 28px;
    padding: 0 8px;
  }
  .mono {
    font: 13px/20px var(--mono);
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    .who {
      flex-basis: calc(100% - 130px);
      margin-left: 20px;
    }
  }
</style>
