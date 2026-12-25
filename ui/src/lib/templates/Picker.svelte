<script lang="ts">
  // Takes settings out of a device: its settings pages, each value and each entry with a box to tick.
  import { onMount, untrack } from 'svelte'
  import { ArrowLeft, Search } from '@lucide/svelte'
  import { api, ApiError, type CfgPage, type CfgSection, type CfgTree, type Device, type TemplateSection } from '../api'
  import { compare } from '../fleet/fleet.svelte'
  import { live } from '../live.svelte'
  import { cell, type Values } from '../settings/values'
  import { begin, entrySummary, entryTitle, taken, usable, writable } from './templates'

  let {
    devices,
    from = $bindable(''),
    onAdd,
    onClose,
  }: {
    devices: Device[] // of the template's type
    from?: string
    onAdd: (sections: TemplateSection[]) => void
    onClose: () => void
  } = $props()

  interface Part {
    sec: CfgSection
    data: Values | Values[] | null
    why: string // not read
  }

  let dialog: HTMLDialogElement
  const ready = untrack(() =>
    devices
      .filter((d) => {
        const s = live.snapshots[d.id] ?? d.snapshot
        return s?.state === 'online' && s.caps?.includes('settings')
      })
      .sort((a, b) => compare(a.name, b.name)),
  )
  let tree = $state<CfgTree | null>(null)
  let page = $state<CfgPage | null>(null)
  let parts = $state<Part[]>([])
  let ticked = $state<Record<string, boolean>>({}) // "<path> <field>" or "<path> <n>"
  let query = $state('')
  let error = $state('')
  let busy = $state(false)

  onMount(() => {
    dialog.showModal()
    if (!ready.some((d) => d.id === from)) from = ready[0]?.id ?? ''
    if (from) load()
  })

  async function load() {
    const id = from
    tree = null
    page = null
    error = ''
    try {
      const t = await api.settingsTree(id)
      if (id === from) tree = t
    } catch (e) {
      if (id === from) error = (e as Error).message
    }
  }

  const pages = $derived.by(() => {
    const q = query.trim().toLowerCase()
    return (tree?.search ?? []).filter(
      (s) => !q || s.path.join(' ').toLowerCase().includes(q) || s.fields?.some((f) => f.toLowerCase().includes(q)),
    )
  })

  async function show(menu: string[]) {
    busy = true
    error = ''
    ticked = {}
    try {
      const p = await api.settingsPage(from, menu)
      const secs = p.sections.filter(usable)
      parts = await Promise.all(
        secs.map(async (sec): Promise<Part> => {
          try {
            return { sec, data: (await api.settingsRead(from, sec.path)) as Values | Values[], why: '' }
          } catch (e) {
            return { sec, data: null, why: e instanceof ApiError && e.notInstalled ? 'Not installed on this device' : (e as Error).message }
          }
        }),
      )
      page = p
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }

  const values = (p: Part) => taken(writable(p.sec), (Array.isArray(p.data) ? p.data[0] : p.data) ?? {})
  // Entries the device made itself are not a matter of a template.
  const entries = (p: Part) =>
    (Array.isArray(p.data) ? p.data : []).filter((e) => !['true', 'yes'].includes(String(e.dynamic))).map((e) => taken(writable(p.sec), e))
  const boxes = (p: Part) => (p.sec.kind === 'single' ? Object.keys(values(p)) : entries(p).map((_, i) => String(i))).map((k) => `${p.sec.path} ${k}`)
  const count = $derived(Object.values(ticked).filter(Boolean).length)

  function add() {
    const out: TemplateSection[] = []
    for (const p of parts) {
      const s = begin($state.snapshot(p.sec) as CfgSection, $state.snapshot(page!.path))
      if (s.kind === 'single') {
        const v = values(p)
        for (const k of Object.keys(v)) if (ticked[`${s.path} ${k}`]) s.values![k] = $state.snapshot(v[k])
        if (Object.keys(s.values!).length) out.push(s)
      } else {
        s.entries = entries(p).filter((_, i) => ticked[`${s.path} ${i}`]).map((e) => $state.snapshot(e) as Values)
        if (s.entries.length) out.push(s)
      }
    }
    onAdd(out)
    dialog.close()
  }
</script>

<dialog class="sheet wide" bind:this={dialog} onclose={onClose} aria-labelledby="pick-title">
  <h2 id="pick-title">Settings from a device</h2>
  <div class="body">
    {#if !ready.length}
      <p class="muted">None of the devices of this type answers now. Settings are taken from one that does.</p>
    {:else if !page}
      <label class="field">
        <span>Device</span>
        <select bind:value={from} onchange={load}>{#each ready as d (d.id)}<option value={d.id}>{d.name}{d.site ? ` (${d.site})` : ''}</option>{/each}</select>
      </label>
      {#if tree}
        <label class="find">
          <Search size={16} strokeWidth={1.5} />
          <input bind:value={query} placeholder="Find a page or a setting" aria-label="Find a page or a setting" />
        </label>
        <ul class="pages">
          {#each pages as s (s.path.join('/'))}
            <li><button type="button" class="quiet" disabled={busy} onclick={() => show(s.path)}>{s.path.join(' · ')}</button></li>
          {:else}
            <li class="muted">Nothing found</li>
          {/each}
        </ul>
      {:else if !error}
        <p class="muted">Reading the menu of the device</p>
      {/if}
    {:else}
      <div class="where">
        <button type="button" class="quiet" onclick={() => (page = null)}><ArrowLeft size={16} strokeWidth={1.5} />All pages</button>
        <span>{page.path.join(' · ')}</span>
      </div>
      {#each parts as p (p.sec.path)}
        {@const all = boxes(p)}
        <section>
          <label class="check whole">
            <input
              type="checkbox"
              disabled={!all.length}
              checked={all.length > 0 && all.every((k) => ticked[k])}
              indeterminate={all.some((k) => ticked[k]) && !all.every((k) => ticked[k])}
              onchange={(e) => {
                const on = e.currentTarget.checked
                for (const k of all) ticked[k] = on
              }}
            />
            <b>{p.sec.title}</b>
          </label>
          {#if p.why}
            <p class="muted">{p.why}</p>
          {:else if p.sec.kind === 'single'}
            {@const v = values(p)}
            {#each writable(p.sec).filter((f) => f.key in v) as f (f.key)}
              <label class="check line">
                <input type="checkbox" bind:checked={ticked[`${p.sec.path} ${f.key}`]} />
                <span>{f.label}</span>
                <span class="value">{cell(f, v[f.key])}</span>
              </label>
            {:else}
              <p class="muted">Nothing is set here</p>
            {/each}
          {:else}
            {@const list = entries(p)}
            {@const s = begin(p.sec, page.path)}
            {#each list as e, i (i)}
              <label class="check line entry">
                <input type="checkbox" bind:checked={ticked[`${p.sec.path} ${i}`]} />
                <span>{entryTitle(s, e, i)}<small>{entrySummary(s.fields, e)}</small></span>
              </label>
            {:else}
              <p class="muted">No entries</p>
            {/each}
          {/if}
        </section>
      {:else}
        <p class="muted">Nothing on this page can be part of a template</p>
      {/each}
    {/if}
  </div>
  <div class="foot">
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <footer>
      <span class="spacer"></span>
      <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
      <button type="button" class="primary" disabled={!page || !count} onclick={add}>Add {count || ''}</button>
    </footer>
  </div>
</dialog>

<style>
  .wide {
    width: min(720px, calc(100vw - 32px));
  }
  .find {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-left: 12px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    color: var(--text-3);
  }
  .find input {
    flex: 1;
    min-width: 0;
    border: none;
    background: transparent;
    padding-left: 0;
  }
  .find input:focus-visible {
    outline: none;
  }
  .find:focus-within {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .pages {
    list-style: none;
    margin: 0 -12px;
    padding: 0;
    height: 320px;
    overflow: auto;
  }
  .pages button {
    width: 100%;
    text-align: left;
    color: var(--text);
  }
  .pages .muted {
    padding: 8px 12px;
  }
  .where {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-left: -12px;
  }
  .where span {
    font-weight: 500;
  }
  section {
    display: flex;
    flex-direction: column;
  }
  .whole {
    padding-bottom: 8px;
  }
  .whole b {
    font-weight: 500;
  }
  .line {
    padding: 8px 0;
    border-top: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  dialog .line:not(.entry) {
    display: grid;
    grid-template-columns: 16px minmax(0, 1fr) minmax(0, 1.4fr);
  }
  .value {
    color: var(--text-2);
    font: 13px/20px var(--mono);
  }
  small {
    display: block;
  }
</style>
