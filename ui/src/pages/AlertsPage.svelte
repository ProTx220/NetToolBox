<script lang="ts">
  import { BellOff, BellRing } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import Channels from '../lib/alerts/Channels.svelte'
  import Journal from '../lib/alerts/Journal.svelte'
  import MuteDialog from '../lib/alerts/MuteDialog.svelte'
  import PopupsDialog from '../lib/alerts/PopupsDialog.svelte'
  import Rules from '../lib/alerts/Rules.svelte'
  import { api, type Channel, type ChannelType, type Device, type Info } from '../lib/api'
  import { live } from '../lib/live.svelte'
  import { me } from '../lib/me.svelte'
  import { link } from '../lib/router.svelte'

  let { tab, devices, mode }: { tab: string; devices: Device[]; mode: Info['mode'] } = $props()

  const TABS = [
    { key: 'journal', label: 'Journal', href: '/alerts' },
    ...(me.can('admin')
      ? [
          { key: 'channels', label: 'Channels', href: '/alerts/channels' },
          { key: 'rules', label: 'Rules', href: '/alerts/rules' },
        ]
      : []),
  ]
  const current = $derived(TABS.some((t) => t.key === tab) ? tab : 'journal')

  let types = $state<ChannelType[]>([])
  let channels = $state<Channel[] | null>(null)
  let muting = $state(false)
  let popping = $state(false)
  let error = $state('')

  const open = $derived(live.alerts.filter((a) => !a.end).length)
  const failing = $derived(channels?.filter((c) => c.on && c.health.error).length ?? 0)

  async function reload() {
    const r = await api.channels()
    types = r.types
    channels = r.channels
  }
  onMount(() => {
    if (me.can('admin')) reload().catch((e) => (error = (e as Error).message))
  })
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Alerts</h1>
      <p class="muted">{open === 0 ? 'No open alerts' : open === 1 ? '1 open alert' : `${open} open alerts`}</p>
    </div>
    <div class="actions">
      {#if mode === 'server'}
        <button onclick={() => (popping = true)}><BellRing size={16} strokeWidth={1.5} />Notifications</button>
      {/if}
      {#if me.can('operator')}
        <button onclick={() => (muting = true)}><BellOff size={16} strokeWidth={1.5} />Mute</button>
      {/if}
    </div>
  </header>

  {#if TABS.length > 1}
    <nav class="tabs" aria-label="Alerts">
      {#each TABS as t (t.key)}
        <a href={t.href} onclick={link} class:active={current === t.key} aria-current={current === t.key ? 'page' : undefined}
          >{t.label}{#if t.key === 'channels' && failing}<span class="count" title="{failing} failing">{failing}</span>{/if}</a
        >
      {/each}
    </nav>
  {/if}

  {#if error}<p class="bad" role="alert">{error}</p>{/if}
  {#if current === 'journal'}
    <Journal {devices} channels={channels?.length ?? null} />
  {:else if current === 'rules'}
    <Rules />
  {:else if channels}
    <Channels {types} {channels} {devices} {reload} />
  {/if}
</div>

{#if popping}
  <PopupsDialog onClose={() => (popping = false)} />
{/if}
{#if muting}
  <MuteDialog {devices} onSaved={() => live.loadAlerts()} onClose={() => (muting = false)} />
{/if}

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
  .count {
    margin-left: 6px;
    font: 500 12px var(--mono);
    color: var(--negative);
  }
  .bad {
    color: var(--negative);
  }
</style>
