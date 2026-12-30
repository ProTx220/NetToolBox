<script lang="ts">
  // The sites on the land: where they are, how they are, and what connects them.
  import { Layers } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import { api, type Device, type NetworkMap, type Places } from '../lib/api'
  import BaseForm from '../lib/geo/BaseForm.svelte'
  import { placeText, readPlace, stands as standsOf, type Stand } from '../lib/geo/geo'
  import GeoMap, { type Line, type Pick } from '../lib/geo/GeoMap.svelte'
  import PlacePanel from '../lib/geo/PlacePanel.svelte'
  import { compare, sitesOf } from '../lib/fleet/fleet.svelte'
  import { stateLed } from '../lib/format'
  import { live } from '../lib/live.svelte'
  import MapTabs from '../lib/map/MapTabs.svelte'
  import { moodOf } from '../lib/map/mood'
  import { me } from '../lib/me.svelte'

  let { devices = $bindable() }: { devices: Device[] } = $props()

  const RELOAD_MS = 60_000

  let places = $state.raw<Places | null>(null)
  let map = $state.raw<NetworkMap | null>(null)
  let error = $state('')
  let q = $state('')
  let picked = $state<Pick>(null)
  let choosing = $state(false) // the map underneath
  let placing = $state<{ site?: string; device?: string; name: string; text: string } | null>(null)
  let busy = $state(false)
  let land = $state<GeoMap>()

  async function load() {
    try {
      ;[places, map] = await Promise.all([api.places(), api.map('')])
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(() => {
    load()
    const t = setInterval(load, RELOAD_MS)
    return () => clearInterval(t)
  })
  // Why the map does not come: the server knows a moment after the picture was refused.
  let asking: ReturnType<typeof setTimeout> | undefined
  function trouble() {
    clearTimeout(asking)
    asking = setTimeout(load, 500)
  }

  function ledOf(d: Device): 'on' | 'warn' | 'fault' | 'off' {
    const s = live.snapshots[d.id]
    return live.restarts[d.id] || (s?.state === 'online' && (s.issues?.length || s.misses)) ? 'warn' : stateLed(s?.state)
  }

  const stands = $derived(places ? standsOf(devices, places.sites) : [])
  const byKey = $derived(new Map(stands.map((s) => [s.key, s])))
  const nodes = $derived(new Map(map?.nodes.map((n) => [n.id, n]) ?? []))

  const lines = $derived.by(() => {
    const at = new Map(stands.flatMap((s) => s.devices.map((d) => [d.id, s.key] as const)))
    const out: Line[] = []
    const through = new Map<string, { id: string; key: string }[]>() // a switch nobody knows, and who hears each other on it
    for (const l of map?.links ?? []) {
      const [a, b] = [at.get(l.a), at.get(l.b)]
      if (a && b) {
        if (a !== b) out.push({ a, b, mood: moodOf(l), link: l })
        continue
      }
      for (const [near, far] of [
        [a && { id: l.a, key: a }, l.b],
        [b && { id: l.b, key: b }, l.a],
      ] as const)
        if (near && nodes.get(far)?.kind === 'shared') through.set(far, [...(through.get(far) ?? []), near])
    }
    for (const [id, ends] of through) {
      // One device of each place, all joined to the first: that they are connected is known, and not how.
      const each = [...new Map(ends.map((e) => [e.key, e])).values()].sort((a, b) => (byKey.get(b.key)?.devices.length ?? 0) - (byKey.get(a.key)?.devices.length ?? 0) || (a.key < b.key ? -1 : 1))
      for (const e of each.slice(1)) {
        const link = { id: `${id}:${e.id}`, a: each[0].id, b: e.id, kind: 'wire' as const, guess: true, note: 'They hear each other through a shared network' }
        out.push({ a: each[0].key, b: e.key, mood: moodOf(link), link })
      }
    }
    return out
  })

  const found = $derived.by(() => {
    const s = q.trim().toLowerCase()
    if (!s) return null
    const has = (v?: string) => !!v?.toLowerCase().includes(s)
    return new Set(stands.filter((x) => has(x.name) || x.devices.some((d) => has(d.name) || has(d.host) || d.tags?.some(has))).map((x) => x.key))
  })
  function jump(e: KeyboardEvent) {
    const s = e.key === 'Enter' && found?.size && byKey.get([...found][0])
    if (!s) return
    q = ''
    land?.show(s.place)
    picked = { stands: [s.key] }
  }

  const gps = (d: Device) => {
    const p = readPlace(live.snapshots[d.id]?.facts?.location ?? '')
    return p && (p.lat || p.lon) ? p : null
  }
  const missing = $derived(places ? sitesOf(devices).filter((s) => !places!.sites[s]) : [])
  const homeless = $derived(devices.filter((d) => !d.site && !d.place).sort((a, b) => compare(a.name, b.name)))
  const inSite = (s: string) => devices.filter((d) => d.site === s)

  // --- Saying where something stands ---

  const spot = $derived(placing ? readPlace(placing.text) : null)
  const told = $derived.by(() => {
    if (!placing) return []
    const p = placing
    return devices.filter((d) => (p.device ? d.id === p.device : d.site === p.site)).flatMap((d) => (gps(d) ? [{ name: d.name, text: placeText(gps(d)!) }] : [])).slice(0, 3)
  })
  function begin(what: { site?: string; device?: string; name: string }, text = '') {
    picked = null
    error = ''
    placing = { ...what, text }
  }
  function use(text: string) {
    if (!placing) return
    placing.text = text
    const p = readPlace(text)
    if (p) land?.show(p)
  }
  async function put(what: { site?: string; device?: string }, place: string) {
    busy = true
    error = ''
    try {
      await api.place({ site: what.site, device: what.device, place })
      if (what.device) devices = await api.devices()
      await load()
      return true
    } catch (e) {
      error = (e as Error).message
      return false
    } finally {
      busy = false
    }
  }
  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (!placing) return
    const what = placing
    if (!(await put(what, what.text))) return
    placing = null
    picked = { stands: [what.device ? `d:${what.device}` : `s:${what.site}`] }
  }
  async function remove(s: Stand) {
    if (await put({ site: s.site, device: s.device?.id }, '')) picked = null
  }
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Map</h1>
      <p class="muted">
        {#if !places}{error ? 'No map yet' : 'Loading'}{:else}{Object.keys(places.sites).length === 1 ? '1 site' : `${Object.keys(places.sites).length} sites`} on the map{missing.length
            ? `, ${missing.length} without a place`
            : ''}{/if}
      </p>
    </div>
    {#if places?.base.settings}<div class="actions">
      <button onclick={() => (choosing = true)}><Layers size={16} strokeWidth={1.5} />Map under the sites</button>
    </div>{/if}
  </header>
  <MapTabs tab="places" />

  <div class="toolbar">
    <input class="grow" bind:value={q} onkeydown={jump} placeholder="Site, device or address" aria-label="Find on the map" />
    {#if found}<span class="muted" role="status">{found.size} found</span>{/if}
  </div>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}
  {#if places?.base.trouble}<p class="trouble" role="status">The map server gives no pictures: {places.base.trouble}</p>{/if}

  {#if places}
    <div class="stage">
      <GeoMap
        bind:this={land}
        bind:picked
        {stands}
        {lines}
        base={places.base}
        {found}
        {ledOf}
        placing={!!placing}
        {spot}
        onPlace={(p) => placing && (placing.text = placeText(p))}
        onTrouble={trouble}
      />
      {#if placing}
        <form class="placing" onsubmit={save}>
          <p>Click where <strong>{placing.name}</strong> stands, or write its coordinates</p>
          <!-- svelte-ignore a11y_autofocus -->
          <input bind:value={placing.text} autofocus placeholder="50.4501, 30.5234" aria-label="Coordinates" spellcheck="false" />
          {#each told as t (t.name)}<button type="button" onclick={() => use(t.text)} title={t.text}>As the GPS of {t.name} says</button>{/each}
          <span class="spacer"></span>
          <button type="button" class="quiet" onclick={() => (placing = null)}>Cancel</button>
          <button class="primary" disabled={busy || !spot}>Save</button>
        </form>
      {:else}
        <PlacePanel
          bind:picked
          stands={byKey}
          names={nodes}
          {ledOf}
          onMove={(s) => begin({ site: s.site, device: s.device?.id, name: s.name }, placeText(s.place))}
          onRemove={remove}
        />
      {/if}
    </div>

    {#if missing.length || homeless.length}
      <div class="below">
        {#if missing.length}
          <section class="card">
            <div class="card-head">
              <h2>Sites without a place</h2>
              <p>{me.can('admin') ? 'Choose one to put it on the map. A table of devices can bring the places too, in a column “Site location”.' : 'An administrator can put them on the map.'}</p>
            </div>
            <ul class="chips">
              {#each missing as s (s)}
                <li>
                  {#if me.can('admin')}
                    <button onclick={() => begin({ site: s, name: s })}>{s}{#if inSite(s).some(gps)}<span class="gps">GPS</span>{/if}</button>
                  {:else}<span class="chip">{s}</span>{/if}
                </li>
              {/each}
            </ul>
          </section>
        {/if}
        {#if homeless.length}
          <section class="card">
            <div class="card-head">
              <h2>Devices without a site</h2>
              <p>They stand on the map with a place of their own, or with a site.</p>
            </div>
            <ul class="chips">
              {#each homeless as d (d.id)}
                <li>
                  {#if me.can('admin')}
                    <button onclick={() => begin({ device: d.id, name: d.name })}>{d.name}{#if gps(d)}<span class="gps">GPS</span>{/if}</button>
                  {:else}<span class="chip">{d.name}</span>{/if}
                </li>
              {/each}
            </ul>
          </section>
        {/if}
      </div>
    {/if}
  {/if}
</div>

{#if choosing && places?.base.settings}
  <BaseForm settings={places.base.settings} onSaved={(base) => (places = { ...places!, base })} onClose={() => (choosing = false)} />
{/if}

<style>
  .page {
    max-width: none;
    min-height: 100%;
    gap: 16px;
  }
  .stage {
    position: relative;
    flex: 1 0 clamp(420px, calc(100vh - 330px), 1200px);
    border: 1px solid var(--border);
    border-radius: var(--r-card);
    background: var(--bg-deep);
  }
  .placing {
    position: absolute;
    top: 12px;
    left: 12px;
    right: 12px;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    padding: 10px 12px 10px 16px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: var(--r-card);
    box-shadow: 0 8px 24px rgb(0 0 0 / 0.2);
  }
  .placing p {
    overflow-wrap: anywhere;
  }
  .placing strong {
    font-weight: 500;
  }
  .placing input {
    width: 210px;
    font-family: var(--mono);
    font-size: 13px;
  }
  .spacer {
    flex: 1;
  }
  .below {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 320px), 1fr));
    gap: 16px;
    align-items: start;
  }
  .chips {
    margin: 0;
    padding: 0;
    list-style: none;
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    max-height: 240px;
    overflow: auto;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    height: 32px;
    padding: 0 10px;
  }
  .gps {
    font: 400 11px var(--mono);
    color: var(--accent);
  }
  .bad {
    color: var(--negative);
  }
  .trouble {
    color: var(--warning);
  }
</style>
