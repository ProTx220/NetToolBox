<script lang="ts">
  // Software added on top of the firmware: install from the vendor's server or a file, update, remove.
  // RouterOS stages its changes (install, remove, enable, disable) and makes them on a restart.
  import { untrack } from 'svelte'
  import { CloudDownload, RefreshCw, RotateCw, Upload } from '@lucide/svelte'
  import { api, ApiError, errorText, type Package, type PackageAction, type UploadedPackage } from '../api'
  import Confirm from '../Confirm.svelte'
  import FilePick from '../FilePick.svelte'
  import { bytes } from '../format'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'

  let {
    deviceId,
    online,
    name,
    canUpload = true,
  }: { deviceId: string; online: boolean; name: string; canUpload?: boolean } = $props()

  type Filter = 'all' | 'installed' | 'updates'
  const busyStates = ['installing', 'updating', 'removing']
  const isInstalled = (p: Package) =>
    p.state === 'installed' || p.state === 'update' || p.state === 'updating' || p.state === 'removing' || p.state === 'disabled'
  const isBusy = (p: Package) => busyStates.includes(p.state)
  // Long IDs like tlt_custom_pkg_modbus_serial break after _ . - on a narrow screen, not mid-word.
  const parts = (s: string) => s.split(/(?<=[_.-])/)

  let list = $state<Package[] | null>(null)
  let error = $state('')
  let missing = $state(false)
  let loading = $state(false)
  let checking = $state(false) // asking the vendor's server
  let filter = $state<Filter>('all')
  let search = $state('')
  let picked = $state<string | null>(null)
  let acting = $state<{ id: string; action: PackageAction } | null>(null)
  let notes = $state<Record<string, { text: string; bad?: boolean }>>({})
  let asking = $state<{ title: string; text: string; action: string; danger?: boolean; run: () => void } | null>(null)
  let asked = 0

  // Installing from a file
  let fromFile = $state(false)
  let file = $state<File | null>(null)
  let sending = $state(false)
  let share = $state(0)
  let uploaded = $state<UploadedPackage[] | null>(null)
  let fileError = $state('')

  const installedCount = $derived((list ?? []).filter(isInstalled).length)
  const updateCount = $derived((list ?? []).filter((p) => p.state === 'update').length)
  const pending = $derived((list ?? []).filter((p) => p.pending))
  // Packages that come with the system follow its version (RouterOS): no updates of their own.
  const withSystem = $derived((list ?? []).some((p) => p.required))
  let applying = $state(false)
  let applied = $state(false) // restarting to make the changes; the list is read again when it is back
  const shown = $derived.by(() => {
    const q = search.trim().toLowerCase()
    return (list ?? []).filter(
      (p) =>
        (filter === 'all' || (filter === 'installed' ? isInstalled(p) : p.state === 'update')) &&
        (!q || p.name.toLowerCase().includes(q) || p.id.toLowerCase().includes(q) || p.description?.toLowerCase().includes(q)),
    )
  })

  async function load(refresh = false) {
    const n = ++asked
    if (refresh) checking = true
    else loading = true
    try {
      const l = await api.packages(deviceId, refresh)
      if (n !== asked) return
      list = l
      applied = false
      error = ''
      missing = false
    } catch (e) {
      if (n !== asked) return
      missing = e instanceof ApiError && e.notInstalled
      error = errorText(e)
    } finally {
      if (n === asked) loading = checking = false
    }
  }

  const doneText: Record<PackageAction, string> = {
    install: 'Installed',
    'install-file': 'Installed',
    update: 'Updated',
    remove: 'Removed',
    discard: 'Discarded',
    enable: 'Enabled',
    disable: 'Disabled',
    cancel: 'Change dropped',
    apply: 'Restarting',
  }
  const cancelText: Record<string, string> = {
    install: "Don't install",
    remove: 'Keep it',
    enable: 'Keep it disabled',
    disable: 'Keep it enabled',
  }
  const pendingText: Record<string, string> = {
    install: 'Installs on restart',
    remove: 'Removed on restart',
    enable: 'Enabled on restart',
    disable: 'Disabled on restart',
  }
  const doingText: Record<string, string> = { installing: 'Installing', updating: 'Updating', removing: 'Removing' }

  async function act(p: Package, action: PackageAction) {
    acting = { id: p.id, action }
    delete notes[p.id]
    try {
      await api.packageAction(deviceId, p.id, action)
      await load()
      const now = list?.find((x) => x.id === p.id)
      notes[p.id] = {
        text: now && isBusy(now) ? 'The device is working on it' : now?.pending ? 'Waits for a restart' : doneText[action],
      }
    } catch (e) {
      notes[p.id] = { text: errorText(e), bad: true }
    } finally {
      acting = null
    }
  }

  function install(p: Package, action: 'install' | 'update') {
    if (p.staged || (!p.reboot && !p.networkRestart)) return void act(p, action)
    asking = {
      title: `${action === 'update' ? 'Update' : 'Install'} ${p.name}?`,
      text: p.reboot
        ? `${name} restarts after this, and is out of reach for a minute or two.`
        : `The network on ${name} restarts after this, and connections through it drop for a moment.`,
      action: action === 'update' ? 'Update' : 'Install',
      run: () => void act(p, action),
    }
  }

  function remove(p: Package) {
    asking = {
      title: `Remove ${p.name}?`,
      text:
        `The package and everything it added are taken off ${name}. Its settings may be lost. You can install it again later.` +
        (p.staged ? ' It goes at the next restart.' : ''),
      action: 'Remove',
      danger: true,
      run: () => void act(p, 'remove'),
    }
  }

  function apply() {
    const what = pending.map((p) => `${p.pending} ${p.name}`).join(', ')
    asking = {
      title: `Restart ${name} and apply?`,
      text: `${name} downloads what it installs, restarts and makes the changes: ${what}. It is out of reach for a minute or two.`,
      action: 'Apply and restart',
      run: async () => {
        applying = true
        try {
          await api.packageAction(deviceId, '', 'apply')
          live.expectRestart(deviceId)
          notes = {}
          applied = true
        } catch (e) {
          error = errorText(e)
        } finally {
          applying = false
        }
      },
    }
  }

  async function send() {
    if (!file) return
    sending = true
    fileError = ''
    share = 0
    try {
      uploaded = await api.packageUpload(deviceId, file, (s) => (share = s))
      file = null
    } catch (e) {
      fileError = errorText(e)
    } finally {
      sending = false
    }
  }

  const good = $derived((uploaded ?? []).filter((u) => !u.problem))

  function installFile() {
    const run = async () => {
      sending = true
      fileError = ''
      try {
        for (const u of good) await api.packageAction(deviceId, u.id, 'install-file')
        notes = Object.fromEntries(good.map((u) => [u.id, { text: 'Installed from a file' }]))
        picked = good[0]?.id ?? null
        uploaded = null
        fromFile = false
        await load()
      } catch (e) {
        fileError = errorText(e)
      } finally {
        sending = false
      }
    }
    const unsigned = good.filter((u) => !u.signed)
    const restarts = good.some((u) => u.reboot)
    if (!unsigned.length && !restarts) return void run()
    asking = {
      title: unsigned.length ? 'Install a package nobody signed?' : `Install on ${name}?`,
      text:
        (unsigned.length
          ? `${unsigned.map((u) => u.name).join(', ')} ${unsigned.length > 1 ? 'are' : 'is'} not signed by the vendor. Install only what you trust: it runs with full rights on the device.`
          : '') + (restarts ? ` ${name} restarts after this.` : ''),
      action: 'Install',
      danger: unsigned.length > 0,
      run: () => void run(),
    }
  }

  async function discard() {
    sending = true
    try {
      await api.packageAction(deviceId, '', 'discard')
    } catch {
      // The files stay in the device's temporary storage until it restarts; nothing else is affected.
    } finally {
      sending = false
      uploaded = null
      fileError = ''
    }
  }

  function status(p: Package): { led: 'on' | 'warn' | 'fault' | 'off'; text: string; cls?: string } {
    if (p.pending) return { led: 'warn', text: pendingText[p.pending] ?? 'Waits for a restart', cls: 'warn-text' }
    switch (p.state) {
      case 'installed':
        return { led: 'on', text: 'Installed' }
      case 'update':
        return { led: 'warn', text: 'Update available' }
      case 'failed':
        return { led: 'fault', text: 'Failed', cls: 'bad' }
      case 'available':
        return { led: 'off', text: 'Not installed', cls: 'muted' }
      case 'disabled':
        return { led: 'off', text: 'Disabled', cls: 'muted' }
      default:
        return { led: 'off', text: `${doingText[p.state]}…`, cls: 'doing' }
    }
  }

  $effect(() => {
    if (online) untrack(() => load())
  })
  // While the device works on a package, follow it.
  $effect(() => {
    if (!online || !list?.some(isBusy)) return
    const t = setInterval(() => untrack(() => load()), 3000)
    return () => clearInterval(t)
  })
</script>

<div class="toolbar">
  <input class="grow" type="search" bind:value={search} placeholder="Search packages" aria-label="Search packages" />
  <div class="seg" role="group" aria-label="Show">
    <button class:on={filter === 'all'} aria-pressed={filter === 'all'} onclick={() => (filter = 'all')}>All</button>
    <button class:on={filter === 'installed'} aria-pressed={filter === 'installed'} onclick={() => (filter = 'installed')}>
      Installed <span class="count">{installedCount}</span>
    </button>
    {#if !withSystem}
      <button class:on={filter === 'updates'} aria-pressed={filter === 'updates'} onclick={() => (filter = 'updates')}>
        Updates <span class="count">{updateCount}</span>
      </button>
    {/if}
  </div>
  <span class="spacer"></span>
  <button
    class="quiet"
    onclick={() => load(true)}
    disabled={!online || checking || loading}
    title="Ask the vendor's package server for new packages and updates. The device needs internet for it."
  >
    <CloudDownload size={16} strokeWidth={1.5} />{checking ? 'Checking' : 'Check server'}
  </button>
  {#if canUpload}
    <button class:quiet={!fromFile} onclick={() => (fromFile = !fromFile)} aria-expanded={fromFile} disabled={missing}>
      <Upload size={16} strokeWidth={1.5} />Install from file
    </button>
  {/if}
  <button class="quiet" onclick={() => load()} disabled={!online || loading || checking} aria-label="Reload">
    <RefreshCw size={16} strokeWidth={1.5} />
  </button>
</div>

{#if !online}<p class="muted">The device is not answering, so its packages cannot be read now</p>{/if}

{#if applied}
  <div class="card staged" role="status">
    <p><strong>{name} is restarting to make the changes.</strong> The list is read again when it is back.</p>
  </div>
{:else if pending.length}
  <div class="card staged" role="status">
    <p>
      <strong>{pending.length === 1 ? '1 change waits' : `${pending.length} changes wait`} for a restart:</strong>
      {pending.map((p) => `${p.pending} ${p.name}`).join(', ')}.
    </p>
    <button class="primary" disabled={!online || applying} onclick={apply}>
      <RotateCw size={16} strokeWidth={1.5} />{applying ? 'Restarting' : 'Apply and restart'}
    </button>
  </div>
{/if}

{#if fromFile && canUpload}
  <div class="card">
    <div class="card-head">
      <h2>Install from a file</h2>
      <p>A package made for this device: .ipk or a package archive. The device checks it before anything is installed.</p>
    </div>
    {#if uploaded}
      <ul class="uploaded">
        {#each uploaded as u (u.id)}
          <li>
            <span class="pkg">{u.name}{#if u.name !== u.id}<span class="muted mono">{u.id}</span>{/if}</span>
            {#if u.version}<span class="mono">{u.version}</span>{/if}
            {#if u.problem}
              <span class="bad">{u.problem}</span>
            {:else}
              <span class:warn-text={!u.signed}>{u.signed ? 'Signed by the vendor' : 'Not signed'}</span>
              {#if u.reboot}<span class="muted">the device restarts after it</span>{:else if u.networkRestart}<span class="muted">the network restarts after it</span>{/if}
            {/if}
          </li>
        {/each}
      </ul>
      <div class="row">
        <button class="primary" disabled={!online || sending || !good.length} onclick={installFile}>
          {sending ? 'Installing' : good.length > 1 ? `Install ${good.length} packages` : 'Install'}
        </button>
        <button class="quiet" disabled={sending} onclick={discard}>Discard</button>
      </div>
    {:else}
      <div class="row">
        <FilePick bind:file label="Choose package file" accept=".ipk,.zip,.gz,.tgz" disabled={!online || sending} />
        {#if file}
          <button class="primary" disabled={!online || sending} onclick={send}>
            {sending ? (share < 1 ? `Uploading ${Math.round(share * 100)}%` : 'The device is checking it') : 'Upload and check'}
          </button>
        {/if}
      </div>
    {/if}
    {#if fileError}<p class="bad" role="alert">{fileError}</p>{/if}
  </div>
{/if}

{#if missing}
  <div class="card empty"><p>This device has no package manager.</p></div>
{:else}
  {#if error}<p class="bad" role="alert">{error}</p>{/if}
  {#if list}
    <p class="muted small">
      {list.length} packages · {installedCount} installed{withSystem ? '' : ` · ${updateCount === 1 ? '1 update' : `${updateCount} updates`}`}{checking
        ? ' · asking the server, this can take a minute'
        : ''}{withSystem ? ' · packages follow the system version and are updated with it on the Maintenance tab' : ''}
    </p>
  {/if}
  <div class="card list">
    {#if !list}
      <div class="wait muted">{loading ? 'Reading the package list from the device' : 'No list yet'}</div>
    {:else if !list.length}
      <div class="wait muted">The device lists no packages. Check the server to fetch the list.</div>
    {:else if !shown.length}
      <div class="wait muted">
        {filter === 'updates' && !search ? 'Everything installed is up to date' : filter === 'installed' && !search ? 'Nothing is installed on top of the firmware' : 'No package matches'}
      </div>
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr><th>Package</th><th>Status</th><th class="wide">Installed</th><th class="wide">Available</th><th class="num wide">Size</th></tr>
          </thead>
          <tbody>
            {#each shown as p (p.id)}
              {@const st = status(p)}
              {@const open = picked === p.id}
              <tr
                class="click"
                class:selected={open}
                tabindex="0"
                aria-expanded={open}
                onclick={() => (picked = open ? null : p.id)}
                onkeydown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), (picked = open ? null : p.id))}
              >
                <td class="name">
                  <span class="pkg" class:strong={isInstalled(p)}>{#each parts(p.name) as w, i (i)}{w}<wbr />{/each}</span>
                  {#if p.name !== p.id}<span class="muted mono id">{#each parts(p.id) as w, i (i)}{w}<wbr />{/each}</span>{/if}
                </td>
                <td><span class="state {st.cls ?? ''}"><Led state={st.led} label={st.text} />{st.text}</span></td>
                <td class="mono wide">{p.installed ?? ''}</td>
                <td class="mono wide">{p.state === 'update' || p.state === 'available' || p.state === 'failed' ? (p.version ?? '') : ''}</td>
                <td class="num wide">{p.size ? bytes(p.size) : p.installedSize ? bytes(p.installedSize) : ''}</td>
              </tr>
              {#if open}
                <tr class="more">
                  <td colspan="5">
                    {#if p.description}<p>{p.description}</p>{/if}
                    <dl>
                      {#if p.installed}<dt>Installed</dt><dd class="mono">{p.installed}</dd>{/if}
                      {#if p.version && p.version !== p.installed}<dt>On offer</dt><dd class="mono">{p.version}</dd>{/if}
                      {#if p.size}<dt>Download</dt><dd class="mono">{bytes(p.size)}</dd>{/if}
                      {#if p.installedSize}<dt>On the device</dt><dd class="mono">{bytes(p.installedSize)}</dd>{/if}
                      {#if p.depends?.length}<dt>Needs</dt><dd>{p.depends.join(', ')}</dd>{/if}
                      {#if p.license}<dt>License</dt><dd>{p.license}</dd>{/if}
                    </dl>
                    {#if p.reboot && (!isInstalled(p) || p.state === 'update')}
                      <p class="warn-text">The device restarts after installing it.</p>
                    {:else if p.networkRestart && (!isInstalled(p) || p.state === 'update')}
                      <p class="warn-text">The network restarts after installing it.</p>
                    {/if}
                    {#if p.message}<p class:bad={p.state === 'failed'}>{p.message}</p>{/if}
                    {#if p.required}<p class="muted">Part of the system: it cannot be removed.</p>{/if}
                    <div class="row">
                      {#if isBusy(p)}
                        <span class="doing">{doingText[p.state]} on the device…</span>
                      {:else if p.pending}
                        <button class="quiet" disabled={!online || !!acting} onclick={() => act(p, 'cancel')}>
                          {acting?.id === p.id ? 'Cancelling' : (cancelText[p.pending] ?? 'Cancel the change')}
                        </button>
                      {:else}
                        {#if p.state === 'disabled'}
                          <button class="primary" disabled={!online || !!acting} onclick={() => act(p, 'enable')}>
                            {acting?.id === p.id && acting.action === 'enable' ? 'Enabling' : 'Enable'}
                          </button>
                        {/if}
                        {#if p.staged && !p.required && (p.state === 'installed' || p.state === 'update')}
                          <button class="quiet" disabled={!online || !!acting} onclick={() => act(p, 'disable')}>
                            {acting?.id === p.id && acting.action === 'disable' ? 'Disabling' : 'Disable'}
                          </button>
                        {/if}
                        {#if p.state === 'available' || (p.state === 'failed' && !p.installed)}
                          <button class="primary" disabled={!online || !!acting} onclick={() => install(p, 'install')}>
                            {acting?.id === p.id ? 'Installing' : 'Install'}
                          </button>
                        {/if}
                        {#if p.state === 'update'}
                          <button class="primary" disabled={!online || !!acting} onclick={() => install(p, 'update')}>
                            {acting?.id === p.id && acting.action === 'update' ? 'Updating' : `Update${p.version ? ` to ${p.version}` : ''}`}
                          </button>
                        {/if}
                        {#if !p.required && (isInstalled(p) || (p.state === 'failed' && p.installed))}
                          <button class="quiet danger" disabled={!online || !!acting} onclick={() => remove(p)}>
                            {acting?.id === p.id && acting.action === 'remove' ? 'Removing' : 'Remove'}
                          </button>
                        {/if}
                      {/if}
                      {#if notes[p.id]}<span class:bad={notes[p.id].bad} class:muted={!notes[p.id].bad} role="status">{notes[p.id].text}</span>{/if}
                    </div>
                  </td>
                </tr>
              {/if}
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
{/if}

{#if asking}
  <Confirm
    title={asking.title}
    text={asking.text}
    action={asking.action}
    danger={asking.danger}
    onConfirm={asking.run}
    onClose={() => (asking = null)}
  />
{/if}

<style>
  .bad {
    color: var(--negative);
  }
  .staged {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 12px 16px;
    margin-bottom: 16px;
    border-color: color-mix(in srgb, var(--warning) 40%, var(--border));
  }
  .staged p {
    max-width: 72ch;
  }
  .warn-text {
    color: var(--warning);
  }
  .doing {
    color: var(--accent);
  }
  .small {
    font-size: 13px;
  }
  .count {
    color: var(--text-3);
    font-family: var(--mono);
    font-size: 12px;
  }
  .list {
    padding: 8px;
  }
  .wait {
    display: grid;
    place-items: center;
    min-height: 160px;
    padding: 16px;
    text-align: center;
  }
  td.name {
    white-space: normal;
    overflow-wrap: anywhere; /* the last resort for a long part */
  }
  .pkg {
    display: block;
  }
  .pkg.strong {
    font-weight: 500;
  }
  .id {
    display: block;
    font-size: 12px;
  }
  .state {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    white-space: nowrap;
  }
  tr.more td {
    padding: 4px 12px 16px;
    white-space: normal;
  }
  tr.more p {
    max-width: 72ch;
    margin-bottom: 12px;
  }
  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 4px 24px;
    margin-bottom: 12px;
    font-size: 13px;
  }
  dt {
    color: var(--text-3);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
  }
  .row button {
    height: 36px;
  }
  .danger {
    color: var(--negative);
  }
  /* On a phone the row opens for versions and sizes, so the table needs no sideways scrolling. */
  @media (max-width: 720px) {
    .wide {
      display: none;
    }
  }
  .uploaded {
    list-style: none;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-bottom: 16px;
  }
  .uploaded li {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 16px;
  }
  .uploaded .pkg {
    display: inline-flex;
    gap: 8px;
    font-weight: 500;
  }
</style>
