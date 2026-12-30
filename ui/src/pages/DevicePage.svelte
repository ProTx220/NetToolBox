<script lang="ts">
  import { ArrowLeft, CopyX, Layers, LayoutGrid, Lightbulb, LightbulbOff, Pencil, RotateCw, Trash2 } from '@lucide/svelte'
  import { onDestroy, untrack } from 'svelte'
  import { api, errorText, type Device, type DriverInfo, type Snapshot } from '../lib/api'
  import Confirm from '../lib/Confirm.svelte'
  import DeviceForm from '../lib/DeviceForm.svelte'
  import { ago, lasting, stateLed, stateText } from '../lib/format'
  import Led from '../lib/Led.svelte'
  import { closeTerminal } from '../lib/terminal/terminal.svelte'
  import { toolsOf } from '../lib/tools/tools.svelte'
  import { live } from '../lib/live.svelte'
  import { me } from '../lib/me.svelte'
  import { link, router } from '../lib/router.svelte'
  import { Desk, layout } from '../lib/windows/desk.svelte'
  import FloatWindow from '../lib/windows/FloatWindow.svelte'
  import DeviceTab from './DeviceTab.svelte'

  let {
    id,
    tab,
    rest = [],
    drivers,
    devices = $bindable(),
  }: { id: string; tab: string; rest?: string[]; drivers: DriverInfo[]; devices: Device[] } = $props()

  const device = $derived(devices.find((d) => d.id === id))
  const snap = $derived<Snapshot | undefined>(live.snapshots[id] ?? device?.snapshot)
  const caps = $derived(snap?.caps ?? ['overview'])
  const facts = $derived(snap?.facts)
  const modems = $derived(snap?.modems ?? [])

  // A device behind a controller, and the devices behind this one.
  const parent = $derived(device?.parent ? devices.find((d) => d.id === device.parent) : undefined)
  const children = $derived(devices.filter((d) => d.parent === id))

  const issues = $derived(live.issues(id))
  const now = $derived(live.tick ? Date.parse(live.tick.time) : Date.now())

  // Fast polling while this page is open.
  $effect(() => live.watch(id))
  // A ping going on in the Tools tab ends with the page.
  // So does the terminal.
  onDestroy(() => {
    toolsOf(id).stop()
    closeTerminal(id)
  })

  const PAGES = [
    { key: 'overview', label: 'Overview' },
    { key: 'managed', label: 'Devices' },
    { key: 'interfaces', label: 'Interfaces' },
    { key: 'history', label: 'History' },
    { key: 'mobile', label: 'Mobile' },
    { key: 'usage', label: 'Data usage' },
    { key: 'clients', label: 'Clients' },
    { key: 'neighbors', label: 'Neighbors' },
    { key: 'messages', label: 'Messages' },
    { key: 'log', label: 'Log' },
    { key: 'tools', label: 'Tools' },
    { key: 'terminal', label: 'Terminal' },
    { key: 'settings', label: 'Settings' },
    { key: 'snapshots', label: 'Snapshots' },
    { key: 'config', label: 'Config' },
    { key: 'packages', label: 'Packages' },
    { key: 'maintenance', label: 'Maintenance' },
  ]
  // Settings, configurations, messages and what a terminal shows hold passwords: they are for operators.
  const FOR_ALL = ['overview', 'managed', 'interfaces', 'history', 'mobile', 'usage', 'clients', 'neighbors', 'log']
  const tabs = $derived(
    PAGES.filter((t) => {
      if (!FOR_ALL.includes(t.key) && !me.can('operator')) return false
      if (t.key === 'maintenance') return caps.includes('backup') || caps.includes('firmware')
      if (t.key === 'usage') return caps.includes('usage') && modems.length > 0 // only mobile data is counted
      if (t.key === 'history') return true // kept here, whatever the device can do
      if (t.key === 'config') return caps.includes('export')
      if (t.key === 'tools') return caps.includes('diagnostics') || caps.includes('speedtest')
      return caps.includes(t.key === 'snapshots' ? 'settings' : t.key) // snapshots are made of the settings pages
    }),
  )
  const current = $derived(tabs.some((t) => t.key === tab) ? tab : 'overview')
  const label = (key: string) => PAGES.find((p) => p.key === key)?.label ?? key

  // Interfaces: the chart follows the busiest interface until one is picked (a port on the overview picks one).
  let picked = $state<string | null>(null)

  let editing = $state(false)
  let confirm = $state<'' | 'reboot' | 'delete'>('')
  const restart = $derived(live.restarts[id])
  const restarting = $derived(!!restart)
  const online = $derived(snap?.state === 'online' && !restarting)

  // Tabs or floating windows. Windows need room: a phone gets the tabs whatever the choice.
  const desk = untrack(() => new Desk(id)) // the device page is made anew for another device
  const small = matchMedia('(max-width: 720px)')
  let narrow = $state(small.matches)
  $effect(() => {
    const on = () => (narrow = small.matches)
    small.addEventListener('change', on)
    return () => small.removeEventListener('change', on)
  })
  const windows = $derived(layout.mode === 'windows' && !narrow)
  // Only pages this device has; a window saved for a page it lost stays closed until the page is back.
  const shown = $derived(
    desk.wins
      .filter((w) => tabs.some((t) => t.key === w.key))
      .sort((a, b) => PAGES.findIndex((p) => p.key === a.key) - PAGES.findIndex((p) => p.key === b.key)),
  )

  // The address names the window in front, so a reload or a copied link opens the same page. synced is the
  // address the desk itself set last: a route change to it is the desk's own doing, not a link to follow.
  const pathOf = (key: string, r: string[] = []) =>
    key === 'overview' && !r.length ? `/devices/${id}` : `/devices/${id}/${key}${r.map((x) => '/' + encodeURIComponent(x)).join('')}`
  let synced = ''
  function sync(push = false) {
    const f = desk.front
    synced = f ? pathOf(f.key, f.rest) : `/devices/${id}`
    router.go(synced, !push)
  }
  $effect(() => {
    if (!windows) return
    const key = PAGES.some((p) => p.key === tab) ? tab : 'overview'
    const r = rest
    untrack(() => {
      if (location.pathname === synced) return
      synced = location.pathname
      desk.open(key, r)
    })
  })

  // A page name: switch the tab, or bring the page's window to the front.
  function launch(e: MouseEvent, key: string) {
    if (!windows) return link(e)
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    e.preventDefault()
    desk.open(key)
    sync(true)
  }

  function focusWin(key: string) {
    if (desk.front?.key === key) return
    desk.focus(key)
    sync()
  }

  function setLayout(m: 'tabs' | 'windows') {
    if (layout.mode === m) return
    synced = ''
    layout.set(m)
    // Back on tabs, the tab shown is the window that was in front.
    if (m === 'tabs' && desk.front) router.go(pathOf(desk.front.key, desk.front.rest), true)
  }

  function shortcut(e: KeyboardEvent) {
    if (narrow || !e.ctrlKey || !e.shiftKey || e.altKey || e.metaKey || e.code !== 'KeyF') return
    e.preventDefault()
    setLayout(windows ? 'tabs' : 'windows')
  }

  const restoreNote = $derived(drivers.find((d) => d.id === device?.driver)?.restore ?? '')

  let locating = $state(false)
  let actionError = $state('')
  async function locate() {
    locating = true
    actionError = ''
    try {
      await api.locate(id, !facts?.locating)
    } catch (e) {
      actionError = errorText(e)
    } finally {
      locating = false
    }
  }

  async function reboot() {
    await api.rebootDevice(id)
    live.expectRestart(id)
  }

  async function remove() {
    await api.deleteDevice(id)
    devices = devices.filter((d) => d.id !== id && d.parent !== id)
    router.go('/', true)
  }

  function adopted(list: Device[]) {
    live.seed(list.map((d) => d.snapshot))
    devices = [...devices, ...list]
  }

  function saved(d: Device) {
    editing = false
    devices = devices.map((x) => (x.id === d.id ? d : x))
  }

  // The strip scrolls when the tabs do not fit: keep the open one in sight.
  let strip = $state<HTMLElement>()
  $effect(() => {
    void [current, tabs.length, windows, desk.front?.key]
    const on = strip?.querySelector<HTMLElement>('[aria-current]')
    if (strip && on) strip.scrollLeft = on.offsetLeft - strip.offsetLeft - (strip.clientWidth - on.offsetWidth) / 2
  })
</script>

<svelte:window onkeydown={shortcut} />

{#if !device}
  <div class="page">
    <div class="card empty">
      <p>This device is not in the list any more.</p>
      <a href="/" onclick={link}>Back to devices</a>
    </div>
  </div>
{:else}
  <div class="page" class:full={windows}>
    <header class="page-head">
      <div class="titles">
        <a class="back" href="/" onclick={link}><ArrowLeft size={16} strokeWidth={1.5} />Devices</a>
        <div class="title-row">
          <h1>{device.name}</h1>
          <span class="state">
            <Led state={restarting ? 'warn' : stateLed(snap?.state)} />{restarting ? 'Restarting' : stateText[snap?.state ?? 'unknown']}
          </span>
        </div>
        <p class="muted">
          {[facts?.model, facts?.firmware, facts?.address || device.host].filter(Boolean).join(' · ')}{#if parent}{' · through '}<a
              href={`/devices/${parent.id}`}
              onclick={link}>{parent.name}</a
            >{/if}
        </p>
      </div>
      <div class="actions">
        {#if me.can('admin')}<button onclick={() => (editing = true)}><Pencil size={16} strokeWidth={1.5} />Edit</button>{/if}
        {#if caps.includes('locate') && facts?.locating !== undefined && me.can('operator')}
          <button onclick={locate} disabled={!online || locating} title={facts.locating ? '' : 'Its light blinks, so that somebody finds it'}>
            {#if facts.locating}<LightbulbOff size={16} strokeWidth={1.5} />Stop blinking{:else}<Lightbulb size={16} strokeWidth={1.5} />Locate{/if}
          </button>
        {/if}
        {#if caps.includes('reboot') && me.can('operator')}
          <button onclick={() => (confirm = 'reboot')} disabled={snap?.state !== 'online'}>
            <RotateCw size={16} strokeWidth={1.5} />Reboot
          </button>
        {/if}
        {#if me.can('admin')}
          <button class="quiet danger" onclick={() => (confirm = 'delete')} aria-label="Remove device">
            <Trash2 size={16} strokeWidth={1.5} />
          </button>
        {/if}
      </div>
    </header>

    {#if actionError}<p class="bad" role="alert">{actionError}</p>{/if}
    {#if restarting}
      <div class="card problem" role="status">
        <Led state="warn" />
        <div>
          <p class="problem-title">{restart?.down ? 'Restarting' : 'Restart requested'}</p>
          <p class="muted">Waiting for the device to come back; it usually takes a minute or two, longer after a firmware upgrade. Do not cut its power.</p>
        </div>
      </div>
    {:else if snap && snap.state !== 'online' && snap.state !== 'unknown'}
      <div class="card problem" role="alert">
        <Led state={stateLed(snap.state)} />
        <div>
          <p class="problem-title">{stateText[snap.state]}</p>
          <p class="muted">{snap.error}</p>
          <p class="muted small">Checked {ago(snap.checkedAt)}. NetToolBox keeps trying every few seconds while this page is open.</p>
        </div>
        {#if snap.state === 'no_controller' && parent}<a class="button" href={`/devices/${parent.id}`} onclick={link}>Open {parent.name}</a>{/if}
        {#if snap.state === 'auth_failed' && me.can('admin')}<button onclick={() => (editing = true)}>Edit login</button>{/if}
      </div>
    {:else if snap?.misses}
      <div class="card problem" role="status">
        <Led state="warn" />
        <div>
          <p class="problem-title">No answer to the last check</p>
          <p class="muted">{snap.error}. Asking again; the figures below are from before.</p>
        </div>
      </div>
    {:else if issues.length}
      <div class="card problem" role="status">
        <Led state="warn" />
        <div>
          {#each issues as i (i.kind)}<p>{i.text} <span class="muted">{lasting(i.since, now)}</span></p>{/each}
        </div>
      </div>
    {/if}

    <div class="tabs-row">
      <nav class="tabs" aria-label="Device pages" bind:this={strip}>
        {#each tabs as t (t.key)}
          {@const on = windows ? desk.front?.key === t.key : current === t.key}
          <a
            href={pathOf(t.key)}
            onclick={(e) => launch(e, t.key)}
            class:active={on}
            class:open={windows && !on && !!desk.find(t.key)}
            aria-current={on ? 'page' : undefined}
            >{t.label}{#if t.key === 'messages' && snap?.unread}<span class="unread" title="{snap.unread} unread">{snap.unread}</span>{/if}</a
          >
        {/each}
      </nav>
      {#if !narrow}
        <div class="layout">
          {#if windows}
            <button class="quiet icon" onclick={() => desk.tile(tabs.map((t) => t.key))} disabled={!shown.length} aria-label="Tile the windows" title="Tile: side by side">
              <LayoutGrid size={16} strokeWidth={1.5} />
            </button>
            <button class="quiet icon" onclick={() => desk.cascade()} disabled={!shown.length} aria-label="Cascade the windows" title="Cascade: one over another">
              <Layers size={16} strokeWidth={1.5} />
            </button>
            <button class="quiet icon" onclick={() => (desk.closeAll(), sync())} disabled={!shown.length} aria-label="Close all windows" title="Close all windows">
              <CopyX size={16} strokeWidth={1.5} />
            </button>
          {/if}
          <div class="seg" role="group" aria-label="Page layout" title="Ctrl+Shift+F switches">
            <button class:on={!windows} aria-pressed={!windows} onclick={() => setLayout('tabs')}>Tabs</button>
            <button class:on={windows} aria-pressed={windows} onclick={() => setLayout('windows')}>Windows</button>
          </div>
        </div>
      {/if}
    </div>

    {#if windows}
      <div class="desk" bind:clientWidth={desk.width} bind:clientHeight={desk.height}>
        {#each shown as w (w.key)}
          <FloatWindow
            {desk}
            win={w}
            title={label(w.key)}
            z={desk.wins.findIndex((x) => x.key === w.key) + 1}
            front={desk.front?.key === w.key}
            onFocus={() => focusWin(w.key)}
            onClose={() => (desk.close(w.key), sync())}
          >
            <DeviceTab tab={w.key} {id} rest={w.rest} {device} {snap} {caps} {online} {children} {restoreNote} onAdopted={adopted} bind:picked />
          </FloatWindow>
        {:else}
          <p class="desk-empty muted">No windows open. Pick a page above and it opens here.</p>
        {/each}
      </div>
    {:else}
      <DeviceTab tab={current} {id} {rest} {device} {snap} {caps} {online} {children} {restoreNote} onAdopted={adopted} bind:picked />
    {/if}
  </div>

  {#if editing}
    <DeviceForm {drivers} {device} {devices} through={device.parent ? (parent?.name ?? 'its controller') : ''} onSaved={saved} onClose={() => (editing = false)} />
  {/if}
  {#if confirm === 'reboot'}
    <Confirm
      title="Reboot {device.name}?"
      text="The device restarts and drops its connections for a minute or two."
      action="Reboot"
      onConfirm={reboot}
      onClose={() => (confirm = '')}
    />
  {:else if confirm === 'delete'}
    <Confirm
      title="Remove {device.name}?"
      text={children.length
        ? `NetToolBox forgets this controller and its login, and the ${children.length === 1 ? 'device' : `${children.length} devices`} added from it. Nothing changes on the controller or the devices.`
        : 'NetToolBox forgets this device, its saved login, its snapshots and the backups kept here. The device itself is not changed.'}
      action="Remove"
      danger
      onConfirm={remove}
      onClose={() => (confirm = '')}
    />
  {/if}
{/if}

<style>
  .bad {
    margin-bottom: 16px;
    color: var(--negative);
  }
  .back {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text-2);
    text-decoration: none;
    font-size: 13px;
    margin-bottom: 4px;
    width: fit-content;
  }
  .back:hover {
    color: var(--text);
  }
  .title-row {
    display: flex;
    align-items: center;
    gap: 16px;
    min-width: 0;
  }
  .title-row h1 {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .state {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
    white-space: nowrap;
  }
  .problem {
    display: flex;
    gap: 12px;
    align-items: flex-start;
  }
  .problem :global(.led) {
    margin-top: 6px;
  }
  .problem div {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .problem-title {
    font-weight: 500;
  }
  .small {
    font-size: 13px;
  }
  .tabs {
    display: flex;
    gap: 4px;
    border-bottom: 1px solid var(--border);
    margin-top: -8px;
    overflow: auto hidden; /* narrow windows: the tabs scroll, not the page */
    scrollbar-width: none;
  }
  .tabs a {
    padding: 8px 12px 12px;
    color: var(--text-2);
    text-decoration: none;
    border-bottom: 2px solid transparent;
    white-space: nowrap;
    transition:
      color var(--fast) var(--ease),
      border-color var(--fast) var(--ease);
  }
  .tabs a:hover {
    color: var(--text);
  }
  .tabs a.active {
    color: var(--text);
    border-bottom-color: var(--accent);
  }
  .unread {
    margin-left: 6px;
    font: 500 12px var(--mono);
    color: var(--accent);
  }
  /* Windows: the page takes the whole height and width, the desk what is left of it. */
  .page.full {
    height: 100%;
    max-width: none;
  }
  .tabs-row {
    display: flex;
    align-items: center;
    gap: 16px;
    border-bottom: 1px solid var(--border);
    margin-top: -8px;
  }
  .tabs-row .tabs {
    flex: 1;
    min-width: 0;
    border-bottom: 0;
    margin-top: 0;
  }
  .tabs a.open {
    color: var(--text);
    border-bottom-color: var(--border-strong);
  }
  .layout {
    flex: none;
    display: flex;
    align-items: center;
    gap: 4px;
    padding-bottom: 6px;
  }
  .layout .seg {
    margin-left: 8px;
  }
  .icon {
    width: 32px;
    height: 32px;
    padding: 0;
    justify-content: center;
  }
  .desk {
    position: relative;
    flex: 1;
    min-height: 480px;
    margin-top: -8px;
    border: 1px solid var(--border);
    border-radius: var(--r-card);
    background-color: var(--bg-deep);
    background-image: radial-gradient(circle, var(--border-strong) 1px, transparent 1.5px);
    background-size: 16px 16px;
    overflow: clip; /* hidden would still let scrollIntoView inside a window scroll the desk */
  }
  .desk-empty {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    padding: 24px;
    text-align: center;
  }
</style>
