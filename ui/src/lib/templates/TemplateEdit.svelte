<script lang="ts">
  // A template being made or changed: what it is for, and the settings.
  import { onMount } from 'svelte'
  import { ArrowLeft, Plus, X } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type Template, type TemplateSection } from '../api'
  import { compare, groupsOf, sitesOf, tagsOf } from '../fleet/fleet.svelte'
  import { own } from '../fleet/own.svelte'
  import PlacePick from '../fleet/PlacePick.svelte'
  import TagInput from '../fleet/TagInput.svelte'
  import { plural } from '../jobs/jobs'
  import { live } from '../live.svelte'
  import { link, router } from '../router.svelte'
  import Picker from './Picker.svelte'
  import SectionCard from './SectionCard.svelte'
  import { blank, covers, guessKey } from './templates'

  let { id, devices, drivers }: { id: string; devices: Device[]; drivers: DriverInfo[] } = $props()

  let t = $state<Template | null>(null)
  let error = $state('')
  let busy = $state(false)
  let picking = $state(false)
  let from = $state('')

  // Device types whose settings can be read from here.
  const types = $derived(
    drivers.filter((v) => devices.some((d) => d.driver === v.id && (live.snapshots[d.id] ?? d.snapshot)?.caps?.includes('settings'))),
  )
  const mine = $derived(devices.filter((d) => d.driver === t?.driver))
  const covered = $derived(t ? devices.filter((d) => covers(t!, d)).length : 0)
  const placed = $derived(sitesOf(mine).length + groupsOf(mine).length + (t?.sites?.length ?? 0) + (t?.groups?.length ?? 0) > 0)
  const others = $derived(mine.filter((d) => !t?.devices?.includes(d.id)).sort((a, b) => compare(a.name, b.name)))
  const named = $derived((t?.devices ?? []).map((x) => ({ id: x, name: devices.find((d) => d.id === x)?.name ?? 'Removed device' })))
  const back = $derived(id ? `/templates/${id}` : '/templates')

  onMount(async () => {
    if (!id) {
      t = blank('')
      return
    }
    try {
      t = (await api.template(id)).template
    } catch (e) {
      error = (e as Error).message
    }
  })
  // The devices may become known a moment after the page opens.
  $effect(() => {
    if (t && !t.driver && types.length) t.driver = types[0].id
  })

  function add(list: TemplateSection[]) {
    if (!t) return
    for (const s of list) {
      const old = t.sections.find((x) => x.path === s.path)
      if (!old) {
        s.key = s.entries ? guessKey(s.entries) : undefined
        t.sections.push(s)
        continue
      }
      old.fields = s.fields
      if (old.values) Object.assign(old.values, s.values)
      if (old.entries) {
        const key = (e: Record<string, unknown>) => JSON.stringify(old.key?.length ? old.key.map((k) => e[k]) : e)
        const fresh = new Map((s.entries ?? []).map((e) => [key(e), e]))
        old.entries = [
          ...old.entries.map((e) => {
            const n = fresh.get(key(e))
            fresh.delete(key(e))
            return n ?? e
          }),
          ...fresh.values(),
        ]
      }
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (!t) return
    busy = true
    error = ''
    try {
      const x = $state.snapshot(t) as Template
      for (const s of x.sections) if (s.key) s.key = s.key.filter((k) => s.entries?.every((en) => en[k] !== undefined && en[k] !== ''))
      const saved = await api.saveTemplate(x)
      router.go(`/templates/${saved.id}`)
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<form class="page" onsubmit={save}>
  <a class="back" href={back} onclick={link}><ArrowLeft size={16} strokeWidth={1.5} />{id ? 'Back to the template' : 'Templates'}</a>
  <header class="page-head">
    <div class="titles">
      <h1>{id ? `Edit ${t?.name ?? 'template'}` : 'New template'}</h1>
      <p class="muted">Only what is named here matters. Everything else on a device may be as it is.</p>
    </div>
    <div class="actions">
      <button type="button" class="quiet" onclick={() => router.go(back)}>Cancel</button>
      <button class="primary" disabled={busy || !t?.sections.length || !t.name.trim()}>{busy ? 'Saving' : 'Save'}</button>
    </div>
  </header>
  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if t}
    <div class="card about">
      <label class="field">
        <span>Name</span>
        <input bind:value={t.name} maxlength="60" placeholder="Office base" required />
      </label>
      <label class="field">
        <span>Devices of type</span>
        <select bind:value={t.driver} disabled={!!t.sections.length}>
          {#each drivers.filter((v) => types.includes(v) || v.id === t?.driver) as v (v.id)}<option value={v.id}>{v.name}</option>{/each}
        </select>
        {#if !types.length}<small>None of your devices has settings that can be read from here.</small>{/if}
      </label>
      <div class="field wide">
        <span>Which of them</span>
        <div class="seg" role="group" aria-label="Which of them">
          <button type="button" class:on={t.all} aria-pressed={!!t.all} onclick={() => (t!.all = true)}>All</button>
          <button type="button" class:on={!t.all} aria-pressed={!t.all} onclick={() => (t!.all = false)}>Chosen</button>
        </div>
        {#if !t.all}
          {#if placed}
            {#key t.driver}
              <PlacePick
                devices={mine}
                bind:sites={() => t!.sites ?? [], (v) => (t!.sites = v)}
                bind:groups={() => t!.groups ?? [], (v) => (t!.groups = v)}
              />
            {/key}
          {/if}
          <label for="t-tags">With a tag</label>
          <TagInput id="t-tags" bind:tags={() => t!.tags ?? [], (v) => (t!.tags = v)} known={tagsOf(mine)} placeholder="Any of these tags" />
          <label for="t-dev">And these devices</label>
          {#if named.length}
            <div class="chips">
              {#each named as d (d.id)}
                <span class="chip">{d.name}<button type="button" aria-label="Remove {d.name}" onclick={() => (t!.devices = t!.devices?.filter((x) => x !== d.id))}><X size={14} strokeWidth={1.5} /></button></span>
              {/each}
            </div>
          {/if}
          <select
            id="t-dev"
            value=""
            onchange={(e) => {
              if (e.currentTarget.value) t!.devices = [...(t!.devices ?? []), e.currentTarget.value]
              e.currentTarget.value = ''
            }}
          >
            <option value="">Add a device</option>
            {#each others as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
          </select>
        {/if}
        <small>{covered ? `${plural(covered)} now` : 'No device now'}{t.all || t.sites?.length || t.groups?.length || t.tags?.length ? ', and those added later' : ''}</small>
      </div>
      <label class="check wide">
        <input type="checkbox" bind:checked={t.watch} />
        <span>Compare by schedule<small>A device that differs becomes an alert</small></span>
      </label>
    </div>

    <div class="bar">
      <h2>Settings</h2>
      <button type="button" disabled={!t.driver} onclick={() => (picking = true)}><Plus size={16} strokeWidth={1.5} />Add settings</button>
    </div>
    {#each t.sections as s, i (s.path)}
      <SectionCard bind:section={t.sections[i]} onRemove={() => (t!.sections = t!.sections.filter((x) => x.path !== s.path))} />
    {:else}
      <div class="card empty"><p>Take them from a device that is set up as the others should be. The values can be changed here afterwards.</p></div>
    {/each}
    {#if t.sections.length}
      <p class="muted hint">In a text, {['name', 'site', 'group', 'host', ...own.list.map((f) => f.name)].map((n) => `{{${n}}}`).join(', ')} stand for those of each device.</p>
    {/if}
  {:else if !error}
    <p class="muted">Loading</p>
  {/if}
</form>

{#if picking}<Picker devices={mine} bind:from onAdd={add} onClose={() => (picking = false)} />{/if}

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
  .page {
    max-width: 960px;
  }
  .about {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
    gap: 20px;
  }
  .wide {
    grid-column: 1 / -1;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }
  .field > span {
    font-weight: 500;
  }
  .field > label {
    margin-top: 6px;
    color: var(--text-2);
    font-size: 13px;
  }
  .field select {
    height: 36px;
  }
  .seg {
    align-self: flex-start;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;
    padding: 6px 0;
  }
  .chips {
    gap: 6px;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    height: 28px;
    padding-left: 10px;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--raised);
  }
  .chip button {
    height: 26px;
    padding: 0 6px;
    border: none;
    background: transparent;
    color: var(--text-3);
  }
  .check {
    display: inline-flex;
    align-items: flex-start;
    gap: 8px;
  }
  .check input {
    flex: none;
    width: 16px;
    height: 16px;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  small {
    display: block;
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .bar h2 {
    font-size: 18px;
    line-height: 24px;
    font-weight: 500;
  }
  .hint {
    font-size: 13px;
  }
  .bad {
    color: var(--negative);
  }
</style>
