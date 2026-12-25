<script lang="ts">
  import { onMount } from 'svelte'
  import Fleet from '../lib/backups/Fleet.svelte'
  import Plans from '../lib/backups/Plans.svelte'
  import Storage from '../lib/backups/Storage.svelte'
  import { api, type BackupOverview, type Device } from '../lib/api'
  import { bytes } from '../lib/format'
  import { me } from '../lib/me.svelte'
  import { link } from '../lib/router.svelte'

  let { tab, devices }: { tab: string; devices: Device[] } = $props()

  const TABS = [
    { key: 'devices', label: 'Devices', href: '/backups' },
    ...(me.can('admin')
      ? [
          { key: 'schedule', label: 'Schedule', href: '/backups/schedule' },
          { key: 'storage', label: 'Storage', href: '/backups/storage' },
        ]
      : []),
  ]
  const current = $derived(TABS.some((t) => t.key === tab) ? tab : 'devices')

  let data = $state<BackupOverview | null>(null)
  let error = $state('')

  const files = $derived(data?.devices.reduce((n, d) => n + d.files, 0) ?? 0)
  const size = $derived(data?.devices.reduce((n, d) => n + d.size, 0) ?? 0)
  const planned = $derived(data?.devices.filter((d) => d.next).length ?? 0)
  const summary = $derived(
    !data
      ? ''
      : [
          planned ? `${planned} of ${data.devices.length} devices on a schedule` : 'Nothing is scheduled',
          files ? `${files} ${files === 1 ? 'file' : 'files'} kept, ${bytes(size)}` : '',
        ]
          .filter(Boolean)
          .join(', '),
  )

  async function reload() {
    try {
      data = await api.backups()
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }

  // While backups are being made the page follows closely, otherwise it looks now and then.
  let timer = 0
  let gone = false
  async function follow() {
    clearTimeout(timer)
    if (!document.hidden || !data) await reload()
    clearTimeout(timer)
    if (gone) return
    const busy = data?.devices.some((d) => d.status === 'running' || d.status === 'queued')
    timer = window.setTimeout(follow, busy ? 1500 : 10_000)
  }
  onMount(() => {
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  async function run(ids: string[]) {
    await api.runBackups(ids)
    await follow()
  }
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Backups</h1>
      <p class="muted">{summary || 'Loading'}</p>
    </div>
  </header>

  {#if TABS.length > 1}
    <nav class="tabs" aria-label="Backups">
      {#each TABS as t (t.key)}
        <a href={t.href} onclick={link} class:active={current === t.key} aria-current={current === t.key ? 'page' : undefined}>{t.label}</a>
      {/each}
    </nav>
  {/if}

  {#if error}<p class="bad" role="alert">{error}</p>{/if}
  {#if data}
    {#if current === 'schedule'}
      <Plans {data} {devices} onChange={(d) => (data = d)} />
    {:else if current === 'storage'}
      <Storage settings={data.settings} onChange={(d) => (data = d)} />
    {:else}
      <Fleet {data} {devices} {run} onChange={(d) => (data = d)} {reload} />
    {/if}
  {/if}
</div>

<style>
  .tabs {
    display: flex;
    gap: 4px;
    border-bottom: 1px solid var(--border);
    margin-top: -8px;
  }
  .tabs a {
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
  .bad {
    color: var(--negative);
  }
</style>
