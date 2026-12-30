<script lang="ts">
  import { api, type Device, type Info } from '../lib/api'
  import { clock, date, dateTime, duration, osName } from '../lib/format'
  import Led from '../lib/Led.svelte'
  import Fields from '../lib/fleet/Fields.svelte'
  import LiveChart from '../lib/LiveChart.svelte'
  import { live } from '../lib/live.svelte'
  import { me } from '../lib/me.svelte'
  import Account from '../lib/people/Account.svelte'
  import Activity from '../lib/people/Activity.svelte'
  import Keys from '../lib/people/Keys.svelte'
  import Users from '../lib/people/Users.svelte'
  import { link } from '../lib/router.svelte'

  let {
    tab,
    info,
    devices = $bindable(),
    refresh,
    signOut,
  }: { tab: string; info: Info; devices: Device[]; refresh: () => Promise<void>; signOut: () => void } = $props()

  const tabs = $derived([
    { key: 'status', label: 'Status', href: '/system' },
    ...(info.user.local ? [] : [{ key: 'account', label: 'Account', href: '/system/account' }]),
    ...(info.user.local || !me.can('admin') ? [] : [{ key: 'users', label: 'Users', href: '/system/users' }]),
    ...(info.user.local || !me.can('admin') ? [] : [{ key: 'keys', label: 'API keys', href: '/system/keys' }]),
    ...(me.can('admin') ? [{ key: 'fields', label: 'Device fields', href: '/system/fields' }] : []),
    ...(me.can('admin') ? [{ key: 'activity', label: 'Activity', href: '/system/activity' }] : []),
  ])
  const current = $derived(tabs.some((t) => t.key === tab) ? tab : 'status')

  async function reload() {
    devices = await api.devices()
  }

  const linkText = $derived({ connecting: 'Connecting', live: 'Live', down: 'Reconnecting' }[live.link])
  const linkLed = $derived(live.link === 'live' ? 'on' : live.link === 'down' ? 'fault' : 'warn')
  const tick = $derived(live.tick)
  const safe = location.protocol === 'https:'
  const cert = $derived(info.certificate)
  const daysLeft = $derived(cert ? Math.floor((Date.parse(cert.until) - Date.now()) / 86400_000) : 0)
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>System</h1>
      <p class="muted">State of the NetToolBox backend that serves this window</p>
    </div>
    <div class="status">
      <Led state={linkLed} label={linkText} />
      <span>{linkText}</span>
      {#if tick}<span class="mono muted">{clock(tick.time)}</span>{/if}
    </div>
  </header>

  <nav class="tabs" aria-label="System">
    {#each tabs as t (t.key)}
      <a href={t.href} onclick={link} class:active={current === t.key} aria-current={current === t.key ? 'page' : undefined}>{t.label}</a>
    {/each}
  </nav>

  {#if current === 'account'}
    <Account onSignOut={signOut} reload={refresh} />
  {:else if current === 'users'}
    <Users {devices} reload={refresh} />
  {:else if current === 'keys'}
    <Keys {devices} />
  {:else if current === 'fields'}
    <Fields {reload} />
  {:else if current === 'activity'}
    <Activity local={info.user.local} />
  {:else}
    <section class="stats" aria-label="Summary">
      <div class="card stat">
        <p class="label">Mode</p>
        <p class="figure">{info.mode === 'desktop' ? 'Desktop' : 'Server'}</p>
        <p class="note">{info.mode === 'desktop' ? 'Local server, app window' : 'Web UI for browsers'}</p>
      </div>
      <div class="card stat">
        <p class="label">Version</p>
        <p class="figure">{info.version}</p>
        <p class="note">{info.goVersion}</p>
      </div>
      <div class="card stat">
        <p class="label">Uptime</p>
        <p class="figure">{tick ? duration(tick.uptimeSec) : '—'}</p>
        <p class="note">since {dateTime(info.startedAt)}</p>
      </div>
      <div class="card stat">
        <p class="label">Platform</p>
        <p class="figure">{osName(info.os)}</p>
        <p class="note">{info.arch}</p>
      </div>
    </section>

    <section class="split">
      <div class="card">
        <div class="card-head">
          <h2>Backend memory</h2>
          <p>Heap in use, MB, up to 5 minutes back</p>
        </div>
        {#if live.heap.length > 1}
          <LiveChart series={[{ label: 'Heap', points: live.heap, lead: true }]} format={(v) => `${v.toFixed(1)} MB`}
            axisFormat={(v) => v.toFixed(0)} />
        {:else}
          <div class="wait muted">Waiting for the live channel</div>
        {/if}
      </div>

      <div class="card">
        <div class="card-head">
          <h2>Live channel</h2>
          <p>WebSocket to the backend</p>
        </div>
        <dl class="facts">
          <div><dt>State</dt><dd class="with-led"><Led state={linkLed} />{linkText}</dd></div>
          <div><dt>Last message</dt><dd class="mono">{tick ? clock(tick.time) : '—'}</dd></div>
          <div><dt>Goroutines</dt><dd class="mono">{tick?.goroutines ?? '—'}</dd></div>
          <div><dt>Heap</dt><dd class="mono">{tick ? `${tick.heapMB.toFixed(1)} MB` : '—'}</dd></div>
          <div><dt>Started</dt><dd class="mono">{dateTime(info.startedAt)}</dd></div>
        </dl>
      </div>
    </section>

    {#if info.mode === 'server'}
      <div class="card">
        <div class="card-head">
          <h2>Encryption</h2>
          <p>Between this browser and the server</p>
        </div>
        <dl class="facts">
          <div>
            <dt>Connection</dt>
            <dd class="with-led"><Led state={safe ? 'on' : 'warn'} />{safe ? 'HTTPS' : 'Not encrypted'}</dd>
          </div>
          {#if cert}
            <div><dt>Certificate</dt><dd>{cert.own ? 'Made by this server' : 'From files'}</dd></div>
            <div>
              <dt>Valid until</dt>
              <dd class="with-led">
                {#if daysLeft < 14}<Led state={daysLeft < 0 ? 'fault' : 'warn'} />{/if}{date(cert.until)}{daysLeft < 0 ? ', expired' : ''}
              </dd>
            </div>
            <div><dt>Good for</dt><dd title={cert.names.join(', ')}>{cert.names.join(', ')}</dd></div>
            <div class="long"><dt>SHA-256</dt><dd class="mono">{cert.fingerprint}</dd></div>
          {:else if safe}
            <div><dt>Certificate</dt><dd>Of the proxy in front</dd></div>
          {/if}
        </dl>
        {#if !safe}
          <p class="muted hint">
            Passwords and keys can be read on the way. Start the server with <span class="mono">NTB_TLS=1</span>, or put a proxy with TLS in front.
          </p>
        {:else if cert?.own}
          <p class="muted hint">
            Browsers warn about this certificate until they are told to trust it. The first time, compare the SHA-256 with the one in the log of the server.
          </p>
        {/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .tabs {
    display: flex;
    gap: 4px;
    border-bottom: 1px solid var(--border);
    margin-top: -8px;
    overflow-x: auto;
  }
  .tabs a {
    white-space: nowrap;
    padding: 8px 12px 12px;
    color: var(--text-2);
    text-decoration: none;
    border-bottom: 2px solid transparent;
    transition: color var(--fast) var(--ease);
  }
  .tabs a:hover,
  .tabs a.active {
    color: var(--text);
  }
  .tabs a.active {
    border-bottom-color: var(--accent);
  }
  .status {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 32px;
  }
  .split {
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(280px, 1fr);
    gap: 16px;
    align-items: start;
  }
  .wait {
    height: 280px;
    display: grid;
    place-items: center;
  }
  .hint {
    margin-top: 12px;
  }
  .with-led {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  @media (max-width: 1100px) {
    .split {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
