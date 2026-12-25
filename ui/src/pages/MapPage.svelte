<script lang="ts">
  // The network map: what is connected to what, by what the devices hear of each other and what was drawn.
  import { Move, RefreshCw, Spline } from '@lucide/svelte'
  import { tick, untrack } from 'svelte'
  import { api, type Device, type DevicePreset, type DriverInfo, type MapLink, type MapNode, type MapPoint, type NetworkMap } from '../lib/api'
  import Confirm from '../lib/Confirm.svelte'
  import DeviceForm from '../lib/DeviceForm.svelte'
  import { compare, sitesOf, tagsOf } from '../lib/fleet/fleet.svelte'
  import { stateLed, stateText } from '../lib/format'
  import Led from '../lib/Led.svelte'
  import { live } from '../lib/live.svelte'
  import Canvas, { type Mood, type Pick } from '../lib/map/Canvas.svelte'
  import { arrange, neighbors, parts, settle } from '../lib/map/layout'
  import LinkForm from '../lib/map/LinkForm.svelte'
  import Panel from '../lib/map/Panel.svelte'
  import { me } from '../lib/me.svelte'

  let { drivers, devices = $bindable() }: { drivers: DriverInfo[]; devices: Device[] } = $props()

  const RELOAD_MS = 60_000
  const SITE = 'ntb.map.site'
  const OTHERS = 'ntb.map.others'

  let map = $state.raw<NetworkMap | null>(null)
  let error = $state('')
  let busy = $state(false)
  let site = $state(localStorage.getItem(SITE) ?? '')
  let others = $state(localStorage.getItem(OTHERS) !== '0')
  let q = $state('')
  let picked = $state<Pick>(null)
  let drawing = $state<string | null>(null) // from this device
  let erasing = $state<MapLink | null>(null)
  let resetting = $state(false)
  let adding = $state<DevicePreset | null>(null)
  let moved = $state<Record<string, MapPoint> | null>(null) // while arranging: where everything is
  let canvas = $state<Canvas>()

  const sites = $derived(sitesOf(devices))
  const byId = $derived(new Map(devices.map((d) => [d.id, d])))
  const view = $derived(sites.includes(site) ? site : '')
  const mayArrange = $derived(me.can('operator') && (!me.limited || !!view))

  async function load(ask = false) {
    const of = view
    try {
      const m = await api.map(of, ask)
      if (of === view) map = m
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  async function read() {
    busy = true
    await load(true)
    busy = false
  }
  $effect(() => {
    void view
    untrack(() => {
      picked = null
      moved = null
      load().then(tick).then(() => canvas?.fit()) // another site: the whole of it
    })
    const t = setInterval(load, RELOAD_MS)
    return () => clearInterval(t)
  })
  $effect(() => localStorage.setItem(SITE, site))
  $effect(() => localStorage.setItem(OTHERS, others ? '1' : '0'))

  // A site with what its devices are connected to, also when that stands in another one.
  const chosen = $derived.by(() => {
    if (!map) return { nodes: [] as MapNode[], links: [] as MapLink[], loose: [] as MapNode[] }
    const all = new Map(map.nodes.map((n) => [n.id, n]))
    let links = map.links.filter((l) => others || (all.get(l.a)?.kind !== 'neighbor' && all.get(l.b)?.kind !== 'neighbor'))
    const own = (id: string) => all.get(id)?.kind === 'device' && (!view || byId.get(id)?.site === view)
    if (view) {
      const shared = new Set(links.flatMap((l) => (own(l.a) ? [l.b] : own(l.b) ? [l.a] : [])).filter((id) => all.get(id)?.kind === 'shared'))
      links = links.filter((l) => own(l.a) || own(l.b) || shared.has(l.a) || shared.has(l.b))
    }
    const linked = new Set(links.flatMap((l) => [l.a, l.b]))
    return {
      links,
      nodes: map.nodes.filter((n) => linked.has(n.id)),
      loose: map.nodes.filter((n) => own(n.id) && !linked.has(n.id)).sort((a, b) => compare(a.name, b.name)),
    }
  })
  const nodeMap = $derived(new Map(map?.nodes.map((n) => [n.id, n]) ?? []))
  const model = (id: string) => {
    const n = nodeMap.get(id)
    return n?.kind === 'device' ? (live.snapshots[id]?.facts?.model ?? '') : `${n?.board ?? ''} ${n?.caps ?? ''}`
  }
  // Laid out when the links change, not with every poll.
  const auto = $derived.by(() => {
    const { nodes, links } = chosen
    return untrack(() => arrange(nodes, links, model))
  })
  const placed = $derived(settle(auto, chosen.nodes, chosen.links, moved ?? map?.layout ?? {}))

  // With several sites on the map, each connected part says where it is.
  const titles = $derived.by(() => {
    if (view || sites.length < 2) return []
    return parts(chosen.nodes, neighbors(chosen.links)).flatMap((ids) => {
      const names = [...new Set(ids.flatMap((id) => byId.get(id)?.site ?? []))].sort(compare)
      if (!names.length) return []
      const at = ids.map((id) => placed.at[id])
      const text = names.length > 3 ? `${names.slice(0, 3).join(', ')} and ${names.length - 3} more` : names.join(', ')
      return { x: Math.min(...at.map((p) => p.x)), y: Math.min(...at.map((p) => p.y)), text }
    })
  })

  const found = $derived.by(() => {
    const s = q.trim().toLowerCase()
    if (!s) return null
    return new Set(
      chosen.nodes
        .filter((n) =>
          [n.name, n.address, n.mac, n.board, n.platform, byId.get(n.id)?.host, model(n.id), ...(byId.get(n.id)?.tags ?? [])].some((v) => v?.toLowerCase().includes(s)),
        )
        .map((n) => n.id),
    )
  })
  function jump(e: KeyboardEvent) {
    if (e.key !== 'Enter' || !found?.size) return
    const id = [...found][0]
    q = ''
    picked = { node: id }
    canvas?.show(id)
  }

  const stateOf = (n: MapNode) => live.snapshots[n.id]?.state
  const away = (id: string) => nodeMap.get(id)?.kind === 'device' && live.snapshots[id]?.state === 'offline'
  function mood(l: MapLink): Mood {
    if (away(l.a) || away(l.b)) return 'down'
    if (l.old) return 'old'
    for (const [id, p] of [
      [l.a, l.portA],
      [l.b, l.portB],
    ]) {
      const i = p && live.snapshots[id!]?.interfaces?.find((x) => x.id === p || x.name === p)
      if (i && i.speedMbps && Math.max(i.rxBps ?? 0, i.txBps ?? 0) > i.speedMbps * 0.8e6) return 'busy'
    }
    return 'ok'
  }
  const sub = (n: MapNode) =>
    n.kind === 'device' ? (live.snapshots[n.id]?.facts?.address ?? byId.get(n.id)?.host ?? '') : n.address || n.board || n.platform || n.mac || ''

  const reasons = $derived(Object.entries(map?.failed ?? {}).filter(([id]) => byId.has(id) && (!view || byId.get(id)?.site === view)))
  const total = $derived(chosen.nodes.filter((n) => n.kind === 'device').length)

  async function act(f: () => Promise<unknown>) {
    try {
      await f()
      await load()
    } catch (e) {
      error = (e as Error).message
    }
  }
  async function hide(key: string, on: boolean) {
    await act(() => api.hideOnMap(key, on))
    if (on) picked = null
  }
  async function saveLayout() {
    if (!moved) return
    const at = moved
    await act(() => api.arrangeMap(view, at))
    if (!error) moved = null
  }
  function add(n: MapNode) {
    const p = `${n.platform ?? ''} ${n.board ?? ''}`.toLowerCase()
    const driver = p.includes('mikrotik') ? 'routeros' : p.includes('teltonika') ? 'rutos' : (drivers[0]?.id ?? '')
    adding = { driver, host: n.address ?? '', name: n.name === n.address ? undefined : n.name }
  }
  function added(d: Device) {
    devices = [...devices.filter((x) => x.id !== d.id), d]
    picked = null
    load()
  }
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Map</h1>
      <p class="muted">
        {#if !map}{error ? 'No map yet' : 'Loading'}{:else}{total === 1 ? '1 device' : `${total} devices`} on the map{chosen.loose.length
            ? `, ${chosen.loose.length} without links`
            : ''}{/if}
      </p>
    </div>
    {#if me.can('operator')}<div class="actions">
      {#if moved}
        <button class="quiet" onclick={() => (resetting = true)}>Lay out anew</button>
        <button class="quiet" onclick={() => (moved = null)}>Cancel</button>
        <button class="primary" onclick={saveLayout}>Save places</button>
      {:else}
        {#if mayArrange && chosen.nodes.length}
          <button onclick={() => (moved = { ...placed.at })} title="Move the devices to where you want them"><Move size={16} strokeWidth={1.5} />Arrange</button>
        {/if}
        {#if devices.length > 1}
          <button onclick={() => (drawing = '')}><Spline size={16} strokeWidth={1.5} />Draw a link</button>
        {/if}
      {/if}
    </div>{/if}
  </header>

  <div class="toolbar">
    <input class="grow" bind:value={q} onkeydown={jump} placeholder="Name, address or model" aria-label="Find on the map" />
    {#if found}<span class="muted" role="status">{found.size} found</span>{/if}
    {#if sites.length}
      <select bind:value={site} aria-label="Site">
        <option value="">All sites</option>
        {#each sites as s (s)}<option value={s}>{s}</option>{/each}
      </select>
    {/if}
    <label class="check"><input type="checkbox" bind:checked={others} />Neighbors not in the list</label>
    <span class="spacer"></span>
    <button class="quiet" onclick={read} disabled={busy} title="The devices are asked every 5 minutes">
      <RefreshCw size={16} strokeWidth={1.5} class={busy ? 'spin' : ''} />{busy ? 'Asking the devices' : 'Ask now'}
    </button>
  </div>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if map}
    {#if chosen.nodes.length}
      <div class="stage">
        <Canvas
          bind:this={canvas}
          bind:picked
          nodes={chosen.nodes}
          links={chosen.links}
          {placed}
          {titles}
          arranging={!!moved}
          {found}
          {stateOf}
          {sub}
          {mood}
          onMove={(id, p) => (moved = { ...moved, [id]: p })}
        />
        <Panel
          bind:picked
          nodes={nodeMap}
          links={chosen.links}
          devices={byId}
          failed={map.failed}
          onDraw={(id) => (drawing = id)}
          onErase={(l) => (erasing = l)}
          onHide={(k) => hide(k, true)}
          onAdd={add}
        />
      </div>
      <ul class="legend" aria-label="Legend">
        <li><svg width="28" height="8"><path d="M0 4H28" /></svg>Cable</li>
        <li><svg width="28" height="8"><path d="M1 4H28" class="radio" /></svg>Radio</li>
        <li><svg width="28" height="8"><path d="M0 4H28" class="tunnel" /></svg>Tunnel</li>
        <li><svg width="28" height="8"><path d="M0 4H28" class="guess" /></svg>Somewhere behind it</li>
        <li><svg width="28" height="8"><path d="M0 4H28" class="down" /></svg>Device not answering</li>
        <li><svg width="28" height="8"><path d="M0 4H28" class="old" /></svg>Not heard any more, or loaded over 80%</li>
      </ul>
    {:else}
      <div class="card empty">
        <h2>{view ? `No links in ${view} yet` : 'No links yet'}</h2>
        <p class="muted">
          Links come from what the devices hear of their neighbors: MikroTik over MNDP, LLDP and CDP, UniFi and UISP from
          their controllers, airOS from its radio link. The devices are asked every 5 minutes.
          {me.can('operator') ? 'What they do not tell can be drawn by hand.' : ''}
        </p>
      </div>
    {/if}

    {#if chosen.loose.length || reasons.length || map.hidden?.length}
      <div class="below">
        {#if chosen.loose.length}
          <section class="card">
            <div class="card-head">
              <h2>Without links</h2>
              <p>Nobody hears them, and they do not tell. Teltonika routers are heard only when LLDP is on.</p>
            </div>
            <ul class="chips">
              {#each chosen.loose as n (n.id)}
                <li>
                  {#if me.can('operator')}
                    <button onclick={() => (drawing = n.id)} title="Draw a link to {n.name}">
                      <Led state={stateLed(stateOf(n))} label={stateText[stateOf(n) ?? 'unknown']} />{n.name}
                    </button>
                  {:else}
                    <span class="chip"><Led state={stateLed(stateOf(n))} label={stateText[stateOf(n) ?? 'unknown']} />{n.name}</span>
                  {/if}
                </li>
              {/each}
            </ul>
          </section>
        {/if}
        {#if reasons.length}
          <section class="card">
            <div class="card-head"><h2>Did not tell their neighbors</h2></div>
            <ul class="lines">
              {#each reasons as [id, why] (id)}<li><span>{byId.get(id)?.name}</span><span class="muted">{why}</span></li>{/each}
            </ul>
          </section>
        {/if}
        {#if map.hidden?.length}
          <section class="card">
            <div class="card-head"><h2>Hidden</h2></div>
            <ul class="lines">
              {#each map.hidden as h (h.key)}
                <li><span>{h.name}</span><button class="quiet" onclick={() => hide(h.key, false)}>Show again</button></li>
              {/each}
            </ul>
          </section>
        {/if}
      </div>
    {/if}
  {/if}
</div>

{#if drawing !== null}
  <LinkForm
    devices={devices.filter((d) => nodeMap.get(d.id)?.kind === 'device')}
    from={drawing}
    onSaved={() => load()}
    onClose={() => (drawing = null)}
  />
{/if}
{#if erasing}
  {@const l = erasing}
  <Confirm
    title="Remove the drawn link?"
    text="{nodeMap.get(l.a)?.name} – {nodeMap.get(l.b)?.name}. A link the devices hear themselves stays."
    action="Remove"
    onConfirm={async () => {
      await api.eraseLink(l.drawn!)
      picked = null
      await load()
    }}
    onClose={() => (erasing = null)}
  />
{/if}
{#if resetting}
  <Confirm
    title="Lay the map out anew?"
    text="The places chosen by hand{view ? ` for ${view}` : ' for all sites'} are forgotten, for everybody."
    action="Lay out anew"
    onConfirm={async () => {
      await api.arrangeMap(view, {})
      moved = null
      await load()
      canvas?.fit()
    }}
    onClose={() => (resetting = false)}
  />
{/if}
{#if adding}
  <DeviceForm {drivers} preset={adding} {sites} tags={tagsOf(devices)} onSaved={added} onClose={() => (adding = null)} />
{/if}

<style>
  .page {
    max-width: none;
    min-height: 100%;
    gap: 16px;
  }
  .stage {
    position: relative;
    flex: 1 0 clamp(420px, calc(100vh - 300px), 1200px);
    border: 1px solid var(--border);
    border-radius: var(--r-card);
    background: var(--bg-deep);
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 20px;
    margin: 0;
    padding: 0;
    list-style: none;
    font-size: 12px;
    line-height: 16px;
    color: var(--text-3);
  }
  .legend li {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .legend path {
    stroke: var(--text-3);
    stroke-width: 1.5;
    fill: none;
  }
  .legend .radio {
    stroke-dasharray: 1 5;
    stroke-linecap: round;
    stroke-width: 2;
  }
  .legend .tunnel {
    stroke-dasharray: 9 5;
  }
  .legend .guess {
    stroke-dasharray: 3 3;
    stroke-width: 1;
  }
  .legend .down {
    stroke: var(--negative);
  }
  .legend .old {
    stroke: var(--warning);
  }
  .below {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 320px), 1fr));
    gap: 16px;
    align-items: start;
  }
  .chips,
  .lines {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    max-height: 240px;
    overflow: auto;
  }
  .chips button,
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 10px;
    font-weight: 400;
  }
  .lines li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 36px;
    overflow-wrap: anywhere;
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
    margin-bottom: 4px;
  }
  .empty p {
    max-width: 60ch;
  }
  .bad {
    color: var(--negative);
  }
  .toolbar :global(.spin) {
    animation: spin 900ms linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (max-width: 720px) {
    .page-head {
      flex-wrap: wrap;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .toolbar :global(.spin) {
      animation: none;
    }
  }
</style>
