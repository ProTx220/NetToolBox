<script lang="ts">
  import { onDestroy } from 'svelte'
  import { Archive, Bell, ChartColumn, CircleArrowUp, CircleUser, Gauge, LayoutTemplate, ListChecks, LogOut, Network, Power, Router, ScrollText } from '@lucide/svelte'
  import { api, Unauthorized, type Device, type DriverInfo, type Info } from './lib/api'
  import Led from './lib/Led.svelte'
  import { own } from './lib/fleet/own.svelte'
  import { live } from './lib/live.svelte'
  import Login from './lib/Login.svelte'
  import JobView from './lib/jobs/JobView.svelte'
  import Mark from './lib/Mark.svelte'
  import { me } from './lib/me.svelte'
  import { link, router } from './lib/router.svelte'
  import { popups } from './lib/alerts/popups.svelte'
  import AlertsPage from './pages/AlertsPage.svelte'
  import BackupsPage from './pages/BackupsPage.svelte'
  import DevicePage from './pages/DevicePage.svelte'
  import DevicesPage from './pages/DevicesPage.svelte'
  import LogsPage from './pages/LogsPage.svelte'
  import MapPage from './pages/MapPage.svelte'
  import PlacesPage from './pages/PlacesPage.svelte'
  import FoundPage from './pages/FoundPage.svelte'
  import JobsPage from './pages/JobsPage.svelte'
  import TemplateEdit from './lib/templates/TemplateEdit.svelte'
  import TemplateView from './lib/templates/TemplateView.svelte'
  import TemplatesPage from './pages/TemplatesPage.svelte'
  import UpdatesPage from './pages/UpdatesPage.svelte'
  import ServicesPage from './lib/exposure/ServicesPage.svelte'
  import VulnPage from './lib/vulns/VulnPage.svelte'
  import ReportsPage from './pages/ReportsPage.svelte'
  import SystemPage from './pages/SystemPage.svelte'

  type View = 'loading' | 'login' | 'renew' | 'app' | 'error' | 'closed'

  let view = $state<View>('loading')
  let error = $state('')
  let info = $state<Info | null>(null)
  let drivers = $state<DriverInfo[]>([])
  let devices = $state<Device[]>([])

  async function load() {
    try {
      info = await api.info()
      me.user = info.user
      if (info.user.renew) {
        view = 'renew'
        return
      }
      ;[drivers, devices] = await Promise.all([api.drivers(), api.devices(), own.load()])
      live.seed(devices.map((d) => d.snapshot))
      await live.loadAlerts()
      live.check = check
      live.onOpen = (path) => router.go(path)
      if (info.mode === 'server') popups.start()
      live.start()
      view = 'app'
    } catch (e) {
      if (e instanceof Unauthorized) view = 'login'
      else {
        error = (e as Error).message
        view = 'error'
      }
    }
  }

  const rights = (i: Info) => JSON.stringify([i.version, i.user.id, i.user.role, i.user.limited, i.user.sites, i.user.renew])

  // The live channel broke off. Signed out or with other rights (or a new version of the server), the
  // page begins anew; when the server just does not answer, the channel is tried again.
  async function check() {
    try {
      const now = await api.info()
      if (rights(now) === rights(info!)) return true
      location.reload()
      return false
    } catch (e) {
      if (!(e instanceof Unauthorized)) return true
      live.stop()
      info = me.user = null
      view = 'login'
      return false
    }
  }

  async function refresh() {
    info = await api.info()
    me.user = info.user
  }

  async function quit() {
    live.stop()
    await api.quit().catch(() => {})
    view = 'closed'
  }

  async function signOut() {
    live.stop()
    await api.logout().catch(() => {})
    info = me.user = null
    router.go('/', true)
    view = 'login'
  }

  onDestroy(() => live.stop())
  load()

  // A page the role is not for has no link here; an address typed or kept from before leads to the devices.
  const route = $derived(['jobs', 'templates'].includes(router.route.page) && !me.can('operator') || (router.route.page === 'found' && !me.can('admin'))
    ? ({ page: 'devices' } as const) : router.route)
  let nav = $state<HTMLElement>()
  $effect(() => {
    route.page
    const on = nav?.querySelector<HTMLElement>('.active')
    if (nav && on) nav.scrollLeft = on.offsetLeft - nav.offsetLeft - (nav.clientWidth - on.offsetWidth) / 2 // only the row, not the page
  })
  const linkText = $derived({ connecting: 'Connecting', live: 'Live', down: 'Reconnecting' }[live.link])
  const linkLed = $derived(live.link === 'live' ? 'on' : live.link === 'down' ? 'fault' : 'warn')
  const unseen = $derived(live.alerts.filter((a) => a.id > live.seen && a.told).length)
  const troubled = $derived(
    devices.filter((d) => live.issues(d.id).length > 0).length,
  )
</script>

{#if view === 'loading'}
  <div class="center muted">Loading</div>
{:else if view === 'login'}
  <Login onLoggedIn={load} />
{:else if view === 'renew'}
  <Login renew onLoggedIn={load} onSignOut={signOut} />
{:else if view === 'error'}
  <div class="center">
    <p>The backend did not answer: {error}</p>
    <button onclick={load}>Try again</button>
  </div>
{:else if view === 'closed'}
  <div class="center muted">NetToolBox has stopped. You can close this tab.</div>
{:else if info}
  <div class="shell">
    <aside class="sidebar">
      <div class="brand">
        <Mark size={20} />
        <span>NetToolBox</span>
      </div>

      <nav aria-label="Main" bind:this={nav}>
        <a
          class="nav-row"
          class:active={route.page === 'devices' || route.page === 'device' || route.page === 'found'}
          href="/"
          onclick={link}
          aria-current={route.page === 'devices' ? 'page' : undefined}
        >
          <Router size={16} strokeWidth={1.5} />
          <span>Devices</span>
          {#if troubled}
            <span class="count warn" title="{troubled} {troubled === 1 ? 'needs' : 'need'} attention">{troubled}</span>
          {:else if devices.length}
            <span class="count">{devices.length}</span>
          {/if}
        </a>
        <a
          class="nav-row"
          class:active={route.page === 'map'}
          href="/map"
          onclick={link}
          aria-current={route.page === 'map' ? 'page' : undefined}
        >
          <Network size={16} strokeWidth={1.5} />
          <span>Map</span>
        </a>
        <a
          class="nav-row"
          class:active={route.page === 'alerts'}
          href="/alerts"
          onclick={link}
          aria-current={route.page === 'alerts' ? 'page' : undefined}
        >
          <Bell size={16} strokeWidth={1.5} />
          <span>Alerts</span>
          {#if unseen}<span class="count warn" title="{unseen} new">{unseen}</span>{/if}
        </a>
        <a
          class="nav-row"
          class:active={route.page === 'logs'}
          href="/logs"
          onclick={link}
          aria-current={route.page === 'logs' ? 'page' : undefined}
        >
          <ScrollText size={16} strokeWidth={1.5} />
          <span>Logs</span>
        </a>
        <a
          class="nav-row"
          class:active={route.page === 'reports'}
          href="/reports"
          onclick={link}
          aria-current={route.page === 'reports' ? 'page' : undefined}
        >
          <ChartColumn size={16} strokeWidth={1.5} />
          <span>Reports</span>
        </a>
        <a
          class="nav-row"
          class:active={route.page === 'backups'}
          href="/backups"
          onclick={link}
          aria-current={route.page === 'backups' ? 'page' : undefined}
        >
          <Archive size={16} strokeWidth={1.5} />
          <span>Backups</span>
        </a>
        <a
          class="nav-row"
          class:active={route.page === 'updates'}
          href="/updates"
          onclick={link}
          aria-current={route.page === 'updates' ? 'page' : undefined}
        >
          <CircleArrowUp size={16} strokeWidth={1.5} />
          <span>Updates</span>
        </a>
        {#if me.can('operator')}
          <a
            class="nav-row"
            class:active={route.page === 'jobs'}
            href="/jobs"
            onclick={link}
            aria-current={route.page === 'jobs' ? 'page' : undefined}
          >
            <ListChecks size={16} strokeWidth={1.5} />
            <span>Jobs</span>
          </a>
          <a
            class="nav-row"
            class:active={route.page === 'templates'}
            href="/templates"
            onclick={link}
            aria-current={route.page === 'templates' ? 'page' : undefined}
          >
            <LayoutTemplate size={16} strokeWidth={1.5} />
            <span>Templates</span>
          </a>
        {/if}
        <a
          class="nav-row"
          class:active={route.page === 'system'}
          href="/system"
          onclick={link}
          aria-current={route.page === 'system' ? 'page' : undefined}
        >
          <Gauge size={16} strokeWidth={1.5} />
          <span>System</span>
        </a>
      </nav>

      <div class="foot">
        <div class="where">
          <Led state={linkLed} label={linkText} />
          <span>{info.mode === 'desktop' ? 'This computer' : location.host}</span>
        </div>
        {#if info.user.local}
          <button class="quiet" onclick={quit}><Power size={16} strokeWidth={1.5} />Quit</button>
        {:else}
          <a class="nav-row" href="/system/account" onclick={link} title="Your account">
            <CircleUser size={16} strokeWidth={1.5} />
            <span class="cut">{info.user.name}</span>
          </a>
          <button class="quiet" onclick={signOut}><LogOut size={16} strokeWidth={1.5} />Sign out</button>
        {/if}
      </div>
    </aside>

    <main class="content">
      {#if route.page === 'devices'}
        <DevicesPage {drivers} bind:devices />
      {:else if route.page === 'found'}
        <FoundPage {drivers} bind:devices />
      {:else if route.page === 'device'}
        {#key route.id}
          <DevicePage id={route.id} tab={route.tab} rest={route.rest} {drivers} bind:devices />
        {/key}
      {:else if route.page === 'map'}
        {#if route.tab === 'places'}<PlacesPage bind:devices />{:else}<MapPage {drivers} bind:devices />{/if}
      {:else if route.page === 'alerts'}
        <AlertsPage tab={route.tab} {devices} mode={info.mode} />
      {:else if route.page === 'logs'}
        <LogsPage tab={route.tab} id={route.id} {devices} {drivers} />
      {:else if route.page === 'reports'}
        <ReportsPage tab={route.tab} {devices} {drivers} />
      {:else if route.page === 'backups'}
        <BackupsPage tab={route.tab} {devices} />
      {:else if route.page === 'updates'}
        {#if route.tab === 'vulnerabilities' && route.id}
          {#key route.id}<VulnPage id={route.id} {devices} {drivers} />{/key}
        {:else if route.tab === 'services' && route.id}
          {#key route.id}<ServicesPage id={route.id} {devices} />{/key}
        {:else}
          <UpdatesPage tab={route.tab} {devices} {drivers} />
        {/if}
      {:else if route.page === 'jobs'}
        {#if route.id}
          {#key route.id}<JobView id={route.id} {devices} {drivers} />{/key}
        {:else}
          <JobsPage {devices} {drivers} />
        {/if}
      {:else if route.page === 'templates'}
        {#if route.edit}
          {#key route.id}<TemplateEdit id={route.id === 'new' ? '' : route.id} {devices} {drivers} />{/key}
        {:else if route.id}
          {#key route.id}<TemplateView id={route.id} {devices} {drivers} />{/key}
        {:else}
          <TemplatesPage {devices} {drivers} />
        {/if}
      {:else}
        <SystemPage tab={route.page === 'system' ? route.tab : 'status'} {info} bind:devices {refresh} {signOut} />
      {/if}
    </main>
  </div>
{/if}

<style>
  .center {
    height: 100%;
    display: grid;
    place-content: center;
    justify-items: center;
    gap: 16px;
    padding: 24px;
  }

  .shell {
    display: grid;
    grid-template-columns: 248px 1fr;
    height: 100%;
  }

  /* Sidebar: the densest part. Rows 32, gap 2, icons in one 16px column. */
  .sidebar {
    background: var(--bg-deep);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    padding: 12px;
    min-height: 0;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 40px;
    padding: 0 8px;
    font-size: 16px;
    font-weight: 600;
  }
  nav {
    display: flex;
    flex-direction: column;
    gap: 2px;
    margin-top: 16px;
  }
  .nav-row {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 32px;
    padding: 0 8px;
    border-radius: var(--r-control);
    color: var(--text-2);
    text-decoration: none;
    transition:
      background-color var(--fast) var(--ease),
      color var(--fast) var(--ease);
  }
  a.nav-row:hover {
    color: var(--text);
    background: var(--raised);
  }
  .nav-row :global(svg) {
    flex: none;
    color: var(--text-3);
  }
  .nav-row.active {
    background: var(--nav-active);
    color: var(--text);
    box-shadow:
      inset 0 1px 0 rgb(255 255 255 / 0.06),
      0 0 0 1px var(--border);
  }
  .nav-row.active :global(svg) {
    color: var(--text-2);
  }
  .count {
    margin-left: auto;
    font: 400 12px var(--mono);
    color: var(--text-3);
  }
  .count.warn {
    color: var(--warning);
  }
  .foot {
    margin-top: auto;
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding-top: 12px;
    border-top: 1px solid var(--border);
  }
  .where {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 32px;
    padding: 0 12px;
    color: var(--text-2);
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .cut {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .foot button {
    width: 100%;
    justify-content: flex-start;
    padding: 0 8px;
    gap: 10px;
  }

  .content {
    position: relative; /* hidden labels for screen readers scroll with it, not with the window */
    overflow: auto;
    min-width: 0;
  }

  @media (max-width: 720px) {
    .shell {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: auto minmax(0, 1fr);
    }
    /* On a phone the sidebar is a row of its links. */
    .sidebar {
      min-width: 0;
      padding: 8px 12px;
      border-right: none;
      border-bottom: 1px solid var(--border);
    }
    .brand,
    .foot {
      display: none;
    }
    /* More links than fit are scrolled to sideways; the current one is brought into sight. */
    nav {
      flex-direction: row;
      gap: 4px;
      margin: 0;
      overflow-x: auto;
      scrollbar-width: none;
    }
    .nav-row {
      flex: 1 0 auto;
      justify-content: center;
      height: 40px;
    }
    .count {
      margin-left: 0;
    }
  }
  /* The words stay, the icons go. */
  @media (max-width: 480px) {
    .nav-row :global(svg) {
      display: none;
    }
    .nav-row {
      gap: 4px;
      padding: 0 8px;
      font-size: 13px;
    }
  }
</style>
