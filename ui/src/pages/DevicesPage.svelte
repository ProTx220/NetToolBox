<script lang="ts">
  // The fleet: every device with its state, narrowed by site, tag, text or "needs attention".
  import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, Download, Play, Plus, Radar, Tag, Upload } from '@lucide/svelte'
  import { api, typeName, type Device, type DevicePreset, type DriverInfo, type Issue, type Snapshot } from '../lib/api'
  import { saveCsv } from '../lib/csv'
  import DeviceForm from '../lib/DeviceForm.svelte'
  import FindDevices from '../lib/FindDevices.svelte'
  import { compare, fleet, hasTag, sitesOf, tagsOf, type SortKey } from '../lib/fleet/fleet.svelte'
  import ImportDialog from '../lib/fleet/ImportDialog.svelte'
  import LabelDialog from '../lib/fleet/LabelDialog.svelte'
  import { duration, lasting, num, rsrpQuality, qualityText, stateLed, stateText } from '../lib/format'
  import JobForm from '../lib/jobs/JobForm.svelte'
  import Led from '../lib/Led.svelte'
  import { live } from '../lib/live.svelte'
  import { me } from '../lib/me.svelte'
  import { router } from '../lib/router.svelte'

  let { drivers, devices = $bindable() }: { drivers: DriverInfo[]; devices: Device[] } = $props()

  let dialog = $state<'' | 'add' | 'find' | 'import' | 'labels' | 'job'>('')
  let preset = $state<DevicePreset | null>(null)
  let error = $state('')
  const canFind = $derived(drivers.some((d) => d.id === 'routeros'))

  const names = $derived(new Map(devices.map((d) => [d.id, d.name])))
  const nameOf = (id?: string) => (id ? names.get(id) : undefined)
  const snap = (d: Device): Snapshot => live.snapshots[d.id] ?? d.snapshot
  const online = $derived(devices.filter((d) => snap(d).state === 'online').length)
  const sites = $derived(sitesOf(devices))
  const tags = $derived(tagsOf(devices))
  const now = $derived(live.tick ? Date.parse(live.tick.time) : Date.now())

  // A site or tag nobody has any more (the last device moved) must not leave the list empty for no visible reason.
  $effect(() => {
    if (fleet.site && fleet.site !== '*' && !sites.includes(fleet.site)) fleet.site = '*'
    if (fleet.tag && !tags.some((t) => t === fleet.tag)) fleet.tag = ''
  })

  const signal = (s: Snapshot) => {
    const all = (s.modems ?? []).map((m) => m.rsrp).filter((v) => v !== undefined)
    return all.length ? Math.max(...all) : undefined
  }
  const figure: Record<Exclude<SortKey, 'name'>, (s: Snapshot) => number | undefined> = {
    uptime: (s) => s.health?.uptimeSec || undefined,
    load: (s) => s.health?.load1 ?? (s.health?.cpuPct === undefined ? undefined : s.health.cpuPct / 100),
    memory: (s) => s.health?.memPct,
    signal,
    latency: (s) => (s.state === 'online' ? s.latencyMs : undefined),
  }

  // Everything but the attention switch, whose counts are shown for what the other filters leave.
  const matching = $derived.by(() => {
    const q = fleet.q.trim().toLowerCase()
    return devices.filter((d) => {
      if (fleet.site !== '*' && (d.site ?? '') !== fleet.site) return false
      if (fleet.tag && !hasTag(d, fleet.tag)) return false
      if (!q) return true
      const f = snap(d).facts
      return [d.name, d.host, f?.address, nameOf(d.parent), d.site, d.note, f?.hostname, f?.model, f?.firmware, f?.serial, f?.mac, ...(d.tags ?? [])].some((v) =>
        v?.toLowerCase().includes(q),
      )
    })
  })
  const troubled = $derived(matching.filter((d) => live.issues(d.id).length > 0))
  const shown = $derived.by(() => {
    const { key, down } = fleet.sort
    const list = [...(fleet.attention ? troubled : matching)]
    if (key === 'name') return list.sort((a, b) => (down ? -1 : 1) * compare(a.name, b.name))
    const v = new Map(list.map((d) => [d.id, figure[key](snap(d))]))
    return list.sort((a, b) => {
      const [x, y] = [v.get(a.id), v.get(b.id)]
      if (x === undefined || y === undefined) return +(x === undefined) - +(y === undefined) || compare(a.name, b.name)
      return (down ? y - x : x - y) || compare(a.name, b.name)
    })
  })
  const grouped = $derived(fleet.grouped && sites.length > 0)
  const groups = $derived.by(() => {
    if (!grouped) return [{ site: null as string | null, list: shown }]
    const by = new Map<string, Device[]>()
    for (const d of shown) {
      const g = by.get(d.site ?? '')
      if (g) g.push(d)
      else by.set(d.site ?? '', [d])
    }
    // Devices without a site go last.
    return [...by].map(([site, list]) => ({ site, list })).sort((a, b) => +!a.site - +!b.site || compare(a.site, b.site))
  })
  const filtered = $derived(!!fleet.q.trim() || fleet.site !== '*' || !!fleet.tag || fleet.attention)
  const withSite = $derived(sites.length > 0 && !grouped)
  const withSignal = $derived(devices.some((d) => snap(d).modems?.length))
  const columns = $derived(8 + +withSite + +withSignal)

  // Chosen devices. Only those on the screen count: a filter must not leave hidden ones in an action.
  let marked = $state<Record<string, boolean>>({})
  const chosen = $derived(shown.filter((d) => marked[d.id]))
  const all = $derived(shown.length > 0 && chosen.length === shown.length)
  function mark(list: Device[], on: boolean) {
    for (const d of list) {
      if (on) marked[d.id] = true
      else delete marked[d.id]
    }
  }

  function open(d: Device) {
    router.go(`/devices/${d.id}`)
  }

  function onKey(e: KeyboardEvent, d: Device) {
    if (e.key === 'Enter' && e.target === e.currentTarget) open(d)
  }

  function addFound(p: DevicePreset) {
    preset = p
    dialog = 'add'
  }

  function closeDialog(which: typeof dialog) {
    if (dialog !== which) return // Find closes after it has opened the add form
    dialog = ''
    preset = null
  }

  async function added(d: Device) {
    dialog = ''
    preset = null
    devices = [...devices, d]
    api.pollDevice(d.id).catch(() => {})
    if (drivers.find((v) => v.id === d.driver)?.controller) router.go(`/devices/${d.id}/managed`) // which of its devices to add
  }

  async function reload() {
    try {
      devices = await api.devices()
    } catch (e) {
      error = (e as Error).message
    }
  }

  function relabelled(changed: Device[]) {
    const by = new Map(changed.map((d) => [d.id, d]))
    devices = devices.map((d) => by.get(d.id) ?? d)
    marked = {}
  }

  // The inventory as a table. The import reads the same column names, so the file can be edited and read back.
  function exportCsv() {
    const list = chosen.length ? chosen : shown
    const fields = new Map<string, string>()
    for (const v of drivers) for (const f of v.fields) if (!f.secret && !fields.has(f.key)) fields.set(f.key, f.label)
    const yes = (v: unknown) => (typeof v === 'boolean' ? (v ? 'yes' : 'no') : v)
    saveCsv(
      'devices',
      ['Name', 'Address', 'Type', 'Site', 'Tags', 'Note', ...fields.values(), 'State', 'Model', 'Firmware', 'Serial', 'MAC', 'Host name',
        'Operator', 'IMEI', 'ICCID', 'Controller'],
      list.map((d) => {
        const s = snap(d)
        const modem = (k: 'operator' | 'imei' | 'iccid') => s.modems?.map((m) => m[k]).filter(Boolean).join(' ')
        return [d.name, d.host, typeName(drivers, d.driver), d.site, d.tags?.join(', '), d.note,
          ...[...fields.keys()].map((k) => yes(d.config?.[k])), stateText[s.state], s.facts?.model, s.facts?.firmware, s.facts?.serial,
          s.facts?.mac, s.facts?.hostname, modem('operator'), modem('imei'), modem('iccid'), nameOf(d.parent)]
      }),
    )
  }

  const led = (s: Snapshot, issues: Issue[], restarting: boolean) =>
    restarting || (s.state === 'online' && (issues.length || s.misses)) ? 'warn' : stateLed(s.state)
</script>

{#snippet head(key: SortKey, label: string, right = false)}
  <th class:num-head={right} aria-sort={fleet.sort.key === key ? (fleet.sort.down ? 'descending' : 'ascending') : undefined}>
    <button class="sort" onclick={() => fleet.by(key)}>
      {label}{#if fleet.sort.key === key}{#if fleet.sort.down}<ArrowDown size={14} strokeWidth={1.5} />{:else}<ArrowUp size={14} strokeWidth={1.5} />{/if}{/if}
    </button>
  </th>
{/snippet}

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Devices</h1>
      <p class="muted">
        {devices.length === 1 ? '1 device' : `${devices.length} devices`}{devices.length ? `, ${online} online` : ''}
      </p>
    </div>
    {#if me.can('admin')}
      <div class="actions">
        {#if canFind}
          <button onclick={() => (dialog = 'find')}><Radar size={16} strokeWidth={1.5} />Find devices</button>
        {/if}
        <button onclick={() => (dialog = 'import')}><Upload size={16} strokeWidth={1.5} />Import</button>
        <button class="primary" onclick={() => (dialog = 'add')}><Plus size={16} strokeWidth={1.5} />Add device</button>
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if devices.length === 0}
    <div class="card empty">
      <h2 class="empty-title">No devices yet</h2>
      <p>
        {me.can('admin')
          ? 'Add a router by its address and login, or import a list. NetToolBox checks each one right away and keeps watching it.'
          : me.limited
            ? `No device belongs to ${me.user?.sites?.join(', ')}. An administrator can add one or let you see more sites.`
            : 'An administrator adds devices; they show up here.'}
      </p>
    </div>
  {:else}
    {#if devices.length > 1}
      <div class="toolbar">
        {#if chosen.length}
          <span class="picked" role="status">{chosen.length} selected</span>
          {#if me.can('operator')}<button onclick={() => (dialog = 'job')}><Play size={16} strokeWidth={1.5} />Run</button>{/if}
          {#if me.can('admin')}<button onclick={() => (dialog = 'labels')}><Tag size={16} strokeWidth={1.5} />Site and tags</button>{/if}
          <button onclick={exportCsv}><Download size={16} strokeWidth={1.5} />CSV</button>
          <button class="quiet" onclick={() => (marked = {})}>Clear selection</button>
        {:else}
          <div class="segmented" role="group" aria-label="Which devices">
            <button aria-pressed={!fleet.attention} onclick={() => (fleet.attention = false)}>All <span>{matching.length}</span></button>
            <button aria-pressed={fleet.attention} onclick={() => (fleet.attention = true)}>
              Needs attention <span class:warn={troubled.length > 0}>{troubled.length}</span>
            </button>
          </div>
          <input class="grow" type="search" bind:value={fleet.q} placeholder="Name, address, model or serial" aria-label="Filter devices" />
          {#if sites.length}
            <select bind:value={fleet.site} aria-label="Site">
              <option value="*">All sites</option>
              {#each sites as s (s)}<option value={s}>{s}</option>{/each}
              {#if devices.some((d) => !d.site)}<option value="">No site</option>{/if}
            </select>
          {/if}
          {#if tags.length}
            <select bind:value={fleet.tag} aria-label="Tag">
              <option value="">All tags</option>
              {#each tags as t (t)}<option value={t}>{t}</option>{/each}
            </select>
          {/if}
          {#if sites.length}
            <label class="check">
              <input type="checkbox" checked={fleet.grouped} onchange={(e) => fleet.setGrouped(e.currentTarget.checked)} />Group by site
            </label>
          {/if}
          <span class="spacer"></span>
          <button class="quiet" onclick={exportCsv} disabled={!shown.length} title="The devices shown, without passwords">
            <Download size={16} strokeWidth={1.5} />CSV
          </button>
        {/if}
      </div>
    {/if}

    <div class="card list">
      {#if shown.length === 0}
        <div class="none muted">
          <p>
            {fleet.attention && !troubled.length
              ? matching.length === devices.length ? 'Every device is fine.' : 'Nothing here needs attention.'
              : 'No device matches these filters.'}
          </p>
          {#if filtered}<button onclick={() => fleet.clear()}>Show all devices</button>{/if}
        </div>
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
                {@render head('name', 'Device')}
                {#if withSite}<th>Site</th>{/if}
                <th>Model</th>
                <th>Firmware</th>
                {@render head('uptime', 'Uptime', true)}
                {@render head('load', 'Load', true)}
                {@render head('memory', 'Memory', true)}
                {#if withSignal}{@render head('signal', 'Signal', true)}{/if}
                {@render head('latency', 'Latency', true)}
              </tr>
            </thead>
            {#each groups as g (g.site)}
              {@const folded = grouped && !!fleet.closed[g.site ?? '']}
              <tbody>
                {#if grouped}
                  {@const bad = g.list.filter((d) => live.issues(d.id).length > 0).length}
                  <tr class="group">
                    <td colspan={columns}>
                      <button aria-expanded={!folded} onclick={() => (fleet.closed[g.site ?? ''] = !folded)}>
                        {#if folded}<ChevronRight size={16} strokeWidth={1.5} />{:else}<ChevronDown size={16} strokeWidth={1.5} />{/if}
                        <span class="name">{g.site || 'No site'}</span>
                        <span class="sub">
                          {g.list.length === 1 ? '1 device' : `${g.list.length} devices`}{#if bad}, <span class="warn">{bad === 1 ? '1 needs' : `${bad} need`} attention</span>{/if}
                        </span>
                      </button>
                    </td>
                  </tr>
                {/if}
                {#if !folded}
                  {#each g.list as d (d.id)}
                    {@const s = snap(d)}
                    {@const rsrp = signal(s)}
                    {@const issues = live.issues(d.id)}
                    {@const restarting = !!live.restarts[d.id]}
                    <tr class="click" class:selected={marked[d.id]} tabindex="0" onclick={() => open(d)} onkeydown={(e) => onKey(e, d)}>
                      <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
                      <td class="pick" onclick={(e) => e.stopPropagation()}>
                        <label>
                          <input
                            type="checkbox"
                            checked={!!marked[d.id]}
                            onchange={(e) => mark([d], e.currentTarget.checked)}
                            aria-label="Select {d.name}"
                          />
                        </label>
                      </td>
                      <td>
                        <div class="who">
                          <Led state={led(s, issues, restarting)} label={restarting ? 'Restarting' : stateText[s.state]} />
                          <div>
                            <p class="name">
                              {d.name}{#each d.tags ?? [] as t (t)}<span class="tag">{t}</span>{/each}
                            </p>
                            <p class="sub">
                              {s.facts?.address || d.host}{#if restarting}{' · '}Restarting{:else if issues.length}{' · '}<span
                                  class={issues[0].level === 'fault' ? 'fault' : 'warn'}
                                  title={issues.map((i) => i.text).join('\n')}
                                  >{issues[0].text} {lasting(issues[0].since, now)}{issues.length > 1 ? `, ${issues.length - 1} more` : ''}</span
                                >{:else if s.state === 'no_controller'}{' · '}Controller not answering{:else if s.misses}{' · '}No answer to the last check{/if}
                            </p>
                          </div>
                        </div>
                      </td>
                      {#if withSite}<td>{d.site || '—'}</td>{/if}
                      <td>{s.facts?.model ?? '—'}</td>
                      <td class="mono-cell">{s.facts?.firmware ?? '—'}</td>
                      <td class="num">{s.health?.uptimeSec ? duration(s.health.uptimeSec) : '—'}</td>
                      <td class="num" title={s.health?.load1 === undefined && s.health?.cpuPct !== undefined ? 'CPU load' : 'Load average, 1 minute'}>
                        {s.health?.load1 !== undefined ? num(s.health.load1, 2) : num(s.health?.cpuPct, 0, '%')}
                      </td>
                      <td class="num">{num(s.health?.memPct, 0, '%')}</td>
                      {#if withSignal}
                        <td class="num" title={rsrp !== undefined ? qualityText[rsrpQuality(rsrp)!] : ''}>
                          {rsrp !== undefined ? `${rsrp} dBm` : '—'}
                        </td>
                      {/if}
                      <td class="num">{s.state === 'online' && s.latencyMs !== undefined ? `${s.latencyMs} ms` : '—'}</td>
                    </tr>
                  {/each}
                {/if}
              </tbody>
            {/each}
          </table>
        </div>
      {/if}
    </div>
  {/if}
</div>

{#if dialog === 'add'}
  <DeviceForm {drivers} {preset} {sites} {tags} onSaved={added} onClose={() => closeDialog('add')} />
{:else if dialog === 'find'}
  <FindDevices onAdd={addFound} onClose={() => closeDialog('find')} />
{:else if dialog === 'import'}
  <ImportDialog {drivers} onDone={reload} onClose={() => closeDialog('import')} />
{:else if dialog === 'job'}
  <JobForm {devices} {drivers} chosen={chosen.map((d) => d.id)} onClose={() => closeDialog('job')} />
{:else if dialog === 'labels'}
  <LabelDialog devices={chosen} {sites} {tags} onSaved={relabelled} onClose={() => closeDialog('labels')} />
{/if}

<style>
  .list {
    padding: 8px;
  }
  .who {
    display: flex;
    align-items: center;
    gap: 12px;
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
  .mono-cell {
    font-family: var(--mono);
    font-size: 13px;
    color: var(--text-2);
  }
  .tag {
    margin-left: 8px;
    padding: 1px 6px;
    border: 1px solid var(--border);
    border-radius: 6px;
    font-size: 12px;
    font-weight: 400;
    line-height: 16px;
    color: var(--text-2);
  }
  .warn {
    color: var(--warning);
  }
  .fault,
  .bad {
    color: var(--negative);
  }
  /* The whole cell takes the click, so a near miss does not open the device. */
  .data .pick {
    width: 40px;
    padding: 0;
  }
  .pick label {
    display: grid;
    place-items: center;
    width: 40px; /* here, because a table that does not fit squeezes its cells */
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
  .num-head {
    text-align: right !important;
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
  .sort:focus-visible,
  .group button:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .data tbody:not(:last-child) tr:last-child td {
    border-bottom: 1px solid var(--border);
  }
  .data .group td {
    height: 48px;
    padding: 0 12px;
  }
  .group button {
    all: unset;
    display: flex;
    align-items: center;
    gap: 8px;
    cursor: pointer;
  }
  .group :global(svg) {
    color: var(--text-3);
  }
  .picked {
    font-weight: 500;
    padding: 0 8px 0 4px;
  }
  .empty-title {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 40ch;
  }
  .none {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
    padding: 16px 12px;
  }
</style>
