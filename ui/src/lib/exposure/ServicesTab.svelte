<script lang="ts">
  // The services that are open on all devices.
  import { RefreshCw } from '@lucide/svelte'
  import type { Device, Exposure } from '../api'
  import { dateTime } from '../format'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { link } from '../router.svelte'
  import { led, names, stands } from './exposure'

  let { o, devices, busy, onCheck }: { o: Exposure; devices: Device[]; busy: boolean; onCheck: (ids: string[]) => void } = $props()

  let view = $state<'all' | 'bad'>('all')

  const list = $derived(stands(o, devices))
  const bad = $derived(list.filter((s) => s.danger.length || s.warning.length))
  const shown = $derived(view === 'bad' && bad.length ? bad : list)
  const asking = $derived(o.devices.some((r) => r.busy))
</script>

{#if !list.length}
  <div class="card empty">
    <h2>Nothing to look at yet</h2>
    <p>Add devices first. Which services they run, and who can reach them, is read from their settings.</p>
  </div>
{:else}
  <div class="toolbar">
    {#if bad.length}
      <div class="segmented" role="group" aria-label="Show">
        <button aria-pressed={view === 'all'} onclick={() => (view = 'all')}>All <span>{list.length}</span></button>
        <button aria-pressed={view === 'bad'} onclick={() => (view = 'bad')}>To look at <span class="warn">{bad.length}</span></button>
      </div>
    {/if}
    <span class="spacer"></span>
    {#if me.can('operator')}
      <button disabled={busy || asking} onclick={() => onCheck([])}><RefreshCw size={16} strokeWidth={1.5} />{asking ? 'Reading' : 'Look now'}</button>
    {/if}
  </div>

  <div class="card list">
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Device</th><th>Open services</th><th class="late">Read</th></tr></thead>
        <tbody>
          {#each shown as s (s.d.id)}
            <tr>
              <td class="wrap">
                <a class="name" href="/updates/services/{s.d.id}" onclick={link}>{s.d.name}</a>
                {#if s.d.site}<div class="sub">{s.d.site}</div>{/if}
              </td>
              <td class="wrap">
                <div class="with-led">
                  <Led state={led(s)} label="" />
                  <span>
                    {#if !s.row.at}{s.row.reason ?? s.row.error}{:else if s.danger.length}Open to the internet: {names(s.danger)}{:else if s.warning.length}To
                      look at: {names(s.warning)}{:else}Nothing to look at{/if}
                  </span>
                </div>
                {#if s.danger.length && s.warning.length}<div class="sub indent">To look at: {names(s.warning)}</div>{/if}
                {#if s.aside.length}<div class="sub indent">{s.aside.length} set aside</div>{/if}
                {#if s.row.at && s.row.error}<div class="sub indent">Could not be read again: {s.row.error}</div>{/if}
              </td>
              <td class="late">{s.row.at ? dateTime(s.row.at) : '—'}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>
{/if}
<p class="source">Worked out from the settings and firewall rules of the devices, every hour. Nothing is tried from outside.</p>

<style>
  .list {
    padding: 8px;
  }
  .data td {
    height: 56px;
  }
  .data td.wrap {
    white-space: normal;
    padding-block: 8px;
    min-width: 120px;
    overflow-wrap: anywhere;
  }
  .name {
    color: var(--text);
    font-weight: 500;
    text-decoration: none;
  }
  .name:hover {
    text-decoration: underline;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .indent {
    margin-left: 18px;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  td.late {
    color: var(--text-2);
  }
  .segmented .warn {
    color: var(--warning, inherit);
  }
  .source {
    color: var(--text-3);
    font-size: 13px;
    max-width: 90ch;
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 48ch;
  }
  @media (max-width: 640px) {
    .late {
      display: none;
    }
    .data td.wrap {
      min-width: 104px;
    }
  }
</style>
