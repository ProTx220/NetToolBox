<script lang="ts">
  import type { Device, DriverInfo } from '../lib/api'
  import { me } from '../lib/me.svelte'
  import PolicyView from '../lib/policy/PolicyView.svelte'
  import PlanList from '../lib/reports/PlanList.svelte'
  import ReportView from '../lib/reports/ReportView.svelte'
  import { link } from '../lib/router.svelte'

  let { tab, devices, drivers }: { tab: string; devices: Device[]; drivers: DriverInfo[] } = $props()

  const sender = me.can('admin') && !me.limited
  const shown = $derived(tab === 'policy' || (sender && tab === 'sending') ? tab : '')
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Reports</h1>
      <p class="muted">{shown === 'policy' ? 'The rules your devices have to keep, and which do' : 'How the devices did over a week, a month or any days'}</p>
    </div>
  </header>

  <nav class="tabs" aria-label="Reports">
    <a href="/reports" onclick={link} class:active={!shown} aria-current={shown ? undefined : 'page'}>Report</a>
    <a href="/reports/policy" onclick={link} class:active={shown === 'policy'} aria-current={shown === 'policy' ? 'page' : undefined}>Policy</a>
    {#if sender}<a href="/reports/sending" onclick={link} class:active={shown === 'sending'} aria-current={shown === 'sending' ? 'page' : undefined}>Sending</a>{/if}
  </nav>

  {#if shown === 'sending'}<PlanList {devices} />{:else if shown === 'policy'}<PolicyView {devices} {drivers} />{:else}<ReportView {devices} />{/if}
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
