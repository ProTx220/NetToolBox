<script lang="ts">
  import type { Device, DriverInfo } from '../lib/api'
  import LogList from '../lib/logs/LogList.svelte'
  import Receiving from '../lib/logs/Receiving.svelte'
  import WatchList from '../lib/logs/WatchList.svelte'
  import { me } from '../lib/me.svelte'
  import { link } from '../lib/router.svelte'

  let { tab, id, devices, drivers }: { tab: string; id: string; devices: Device[]; drivers: DriverInfo[] } = $props()

  const TABS = [
    { key: 'messages', label: 'Messages', href: '/logs' },
    ...(me.can('admin') && !me.limited
      ? [
          { key: 'texts', label: 'Alerts on texts', href: '/logs/texts' },
          { key: 'receiving', label: 'Receiving', href: '/logs/receiving' },
        ]
      : []),
  ]
  const current = $derived(TABS.some((t) => t.key === tab) ? tab : 'messages')
  const one = $derived(id ? devices.find((d) => d.id === id) : undefined)
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Logs</h1>
      <p class="muted">
        {#if one && current === 'messages'}What <a href="/devices/{one.id}" onclick={link}>{one.name}</a> sent here{:else}What devices sent here{/if}
      </p>
    </div>
  </header>

  {#if TABS.length > 1}
    <nav class="tabs" aria-label="Logs">
      {#each TABS as t (t.key)}
        <a href={t.href} onclick={link} class:active={current === t.key} aria-current={current === t.key ? 'page' : undefined}>{t.label}</a>
      {/each}
    </nav>
  {/if}

  {#if current === 'texts'}
    <WatchList {devices} />
  {:else if current === 'receiving'}
    <Receiving {devices} {drivers} />
  {:else}
    <LogList device={id} {devices} />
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
</style>
