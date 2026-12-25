<script lang="ts">
  // How the devices of a template stand, and bringing them to it.
  import { onMount } from 'svelte'
  import { ArrowLeft, ChevronDown, ChevronRight, Pencil, RefreshCw, Trash2, Wrench } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type Template, type TemplateRow } from '../api'
  import Confirm from '../Confirm.svelte'
  import { compare } from '../fleet/fleet.svelte'
  import { dateTime } from '../format'
  import JobForm from '../jobs/JobForm.svelte'
  import { plural } from '../jobs/jobs'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { link, router } from '../router.svelte'
  import Found from './Found.svelte'
  import { rowState, scopeText } from './templates'

  let { id, devices, drivers }: { id: string; devices: Device[]; drivers: DriverInfo[] } = $props()

  let template = $state<Template | null>(null)
  let rows = $state<TemplateRow[]>([])
  let error = $state('')
  let busy = $state(false)
  let view = $state<'all' | 'drift'>('all')
  let marked = $state<Record<string, boolean>>({})
  let open = $state<Record<string, boolean>>({})
  let dialog = $state<'' | 'delete' | 'job'>('')
  let targets = $state<string[]>([])

  const RANK = { drift: 0, failed: 1, checking: 2, unchecked: 2, match: 3 }
  const list = $derived(
    rows
      .flatMap((r) => {
        const d = devices.find((x) => x.id === r.id)
        return d ? [{ r, d }] : []
      })
      .sort((a, b) => RANK[a.r.state] - RANK[b.r.state] || compare(a.d.name, b.d.name)),
  )
  const drift = $derived(list.filter((x) => x.r.state === 'drift'))
  const shown = $derived(view === 'drift' && drift.length ? drift : list)
  const fixable = $derived(list.filter((x) => x.r.fixable && x.r.state !== 'checking'))
  const chosen = $derived(shown.filter((x) => marked[x.d.id]))
  const toFix = $derived((chosen.length ? chosen : fixable).filter((x) => x.r.fixable).map((x) => x.d.id))
  const all = $derived(shown.length > 0 && chosen.length === shown.length)

  let timer = 0
  let gone = false
  async function follow() {
    clearTimeout(timer)
    try {
      if (!document.hidden || !template) {
        const t = await api.template(id)
        template = t.template
        rows = t.devices
      }
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
    clearTimeout(timer)
    if (gone) return
    timer = window.setTimeout(follow, rows.some((r) => r.state === 'checking') ? 1500 : 10_000)
  }
  onMount(() => {
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  async function check() {
    busy = true
    try {
      await api.checkTemplate(id, (chosen.length ? chosen : list).map((x) => x.d.id))
      await follow()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }

  async function remove() {
    await api.deleteTemplate(id)
    router.go('/templates')
  }

  function mark(on: boolean) {
    for (const { d } of shown) {
      if (on) marked[d.id] = true
      else delete marked[d.id]
    }
  }
</script>

<div class="page">
  <a class="back" href="/templates" onclick={link}><ArrowLeft size={16} strokeWidth={1.5} />Templates</a>
  <header class="page-head">
    <div class="titles">
      <h1>{template?.name ?? 'Template'}</h1>
      {#if template}
        <p class="muted">{scopeText(template, template.devices?.length ?? 0, drivers)}. {template.watch ? 'A difference is an alert.' : 'Compared only when asked.'}</p>
      {:else if !error}
        <p class="muted">Loading</p>
      {/if}
    </div>
    {#if template && !me.limited}
      <div class="actions">
        <button onclick={() => router.go(`/templates/${id}/edit`)}><Pencil size={16} strokeWidth={1.5} />Edit</button>
        <button class="quiet" onclick={() => (dialog = 'delete')}><Trash2 size={16} strokeWidth={1.5} />Delete</button>
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if template && !list.length}
    <div class="card empty"><p>No device is covered by this template yet. Those added later to its sites or tags are.</p></div>
  {:else if template}
    <div class="toolbar">
      {#if drift.length}
        <div class="segmented" role="group" aria-label="Show">
          <button aria-pressed={view === 'all'} onclick={() => (view = 'all')}>All <span>{list.length}</span></button>
          <button aria-pressed={view === 'drift'} onclick={() => (view = 'drift')}>Differ <span class="warn">{drift.length}</span></button>
        </div>
      {/if}
      {#if chosen.length}<span role="status">{chosen.length} selected</span>{/if}
      <span class="spacer"></span>
      <button disabled={busy} onclick={check}><RefreshCw size={16} strokeWidth={1.5} />Compare now</button>
      {#if fixable.length}
        <button
          class="primary"
          disabled={!toFix.length}
          onclick={() => {
            targets = toFix
            dialog = 'job'
          }}
        >
          <Wrench size={16} strokeWidth={1.5} />Bring {plural(toFix.length)} to it
        </button>
      {/if}
    </div>

    <div class="card list">
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              <th class="tick"><input type="checkbox" checked={all} aria-label="Select all" onchange={(e) => mark(e.currentTarget.checked)} /></th>
              <th>Device</th>
              <th>State</th>
              <th class="when">Compared</th>
            </tr>
          </thead>
          <tbody>
            {#each shown as { r, d } (d.id)}
              {@const s = rowState(r)}
              {@const more = !!(r.count || r.skipped)}
              <tr class:selected={marked[d.id]} class:opened={open[d.id] && more}>
                <td class="tick"><input type="checkbox" bind:checked={marked[d.id]} aria-label="Select {d.name}" /></td>
                <td>
                  <a class="name" href="/devices/{d.id}" onclick={link}>{d.name}</a>
                  {#if d.site}<div class="sub">{d.site}</div>{/if}
                </td>
                <td class="state">
                  <div class="with-led"><Led state={s.led} label="" /><span>{s.text}</span></div>
                  {#if r.state === 'failed' && r.count}<div class="sub">Differed in {r.count} {r.count === 1 ? 'place' : 'places'} before</div>{/if}
                  {#if more}
                    <button class="quiet more" aria-expanded={!!open[d.id]} onclick={() => (open[d.id] = !open[d.id])}>
                      {#if open[d.id]}<ChevronDown size={16} strokeWidth={1.5} />{:else}<ChevronRight size={16} strokeWidth={1.5} />{/if}{r.count
                        ? 'Differences'
                        : 'What was left out'}
                    </button>
                  {/if}
                </td>
                <td class="when">{r.checked ? dateTime(r.checked) : '—'}</td>
              </tr>
              {#if open[d.id] && more}
                <tr class="found">
                  <td></td>
                  <td colspan="3">{#key r.checked}<Found template={id} device={d.id} />{/key}</td>
                </tr>
              {/if}
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {/if}
</div>

{#if dialog === 'delete' && template}
  <Confirm
    title="Delete “{template.name}”?"
    text="The devices keep their settings; they are only not compared with it any more."
    action="Delete"
    danger
    onConfirm={remove}
    onClose={() => (dialog = '')}
  />
{:else if dialog === 'job' && template}
  <JobForm {devices} {drivers} chosen={targets} template={{ id, name: template.name }} onClose={() => (dialog = '')} />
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
  .list {
    padding: 8px;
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
  .data td {
    height: 56px;
  }
  .name {
    color: var(--text);
    font-weight: 500;
    text-decoration: none;
  }
  .name:hover {
    text-decoration: underline;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .data td.state {
    white-space: normal;
    padding-block: 8px;
    min-width: 200px;
    overflow-wrap: anywhere;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .more {
    height: 28px;
    margin: 2px 0 0 -4px;
    padding: 0 8px 0 4px;
    gap: 4px;
  }
  .opened td {
    border-bottom-color: transparent;
  }
  .found td {
    padding-block: 0 16px;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    .when {
      display: none;
    }
    .data td.state {
      min-width: 0;
    }
    .found td:first-child {
      display: none;
    }
  }
</style>
