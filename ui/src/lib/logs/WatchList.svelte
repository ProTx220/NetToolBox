<script lang="ts">
  // The texts in logs that raise an alert.
  import { onMount } from 'svelte'
  import { Plus } from '@lucide/svelte'
  import { api, type Device, type LogWatch } from '../api'
  import { groupText } from '../fleet/fleet.svelte'
  import Led from '../Led.svelte'
  import WatchForm from './WatchForm.svelte'

  let { devices }: { devices: Device[] } = $props()

  let list = $state<LogWatch[] | null>(null)
  let editing = $state<{ watch: LogWatch | null } | null>(null)
  let error = $state('')

  const LEVEL: Record<string, string> = { warning: 'Warnings and errors', error: 'Errors' }

  const quoted = (s: string) => s.split('\n').map((t) => `“${t}”`).join(' or ')
  const where = (w: LogWatch) =>
    [[...(w.sites ?? []), ...(w.groups ?? []).map(groupText)].join(', '), w.tags?.length && `tagged ${w.tags.join(' or ')}`].filter(Boolean).join('; ') || 'All devices'

  async function load() {
    try {
      list = await api.logWatches()
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(load)
</script>

{#if error}<p class="bad" role="alert">{error}</p>{/if}
{#if list && !list.length}
  <div class="card empty">
    <h2>No text raises an alert</h2>
    <p>Name a text, such as “login failure”, and you are told as soon as a device sends a message with it.</p>
    <button class="primary" onclick={() => (editing = { watch: null })}><Plus size={16} strokeWidth={1.5} />Add a text</button>
  </div>
{:else if list}
  <div class="toolbar">
    <span class="spacer"></span>
    <button class="primary" onclick={() => (editing = { watch: null })}><Plus size={16} strokeWidth={1.5} />Add a text</button>
  </div>
  <div class="card list">
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Name</th><th>Looks for</th><th class="late">Where</th><th class="num late">Pause</th></tr></thead>
        <tbody>
          {#each list as w (w.id)}
            <tr>
              <td class="wrap">
                <div class="with-led">
                  <Led state={w.off ? 'off' : 'on'} label={w.off ? 'Off' : 'On'} />
                  <button class="name" onclick={() => (editing = { watch: w })}>{w.name}</button>
                </div>
              </td>
              <td class="wrap">
                {#if w.text}{quoted(w.text)}{/if}
                {#if w.except}<div class="sub">not with {quoted(w.except)}</div>{/if}
                {#if w.level}<div class="sub">{LEVEL[w.level]}</div>{/if}
                {#if w.count}<div class="sub">{w.count} times within {w.within} min</div>{/if}
              </td>
              <td class="late">{where(w)}</td>
              <td class="num late">{w.quiet} min</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>
{/if}

{#if editing}
  <WatchForm watch={editing.watch} {devices} onSaved={load} onClose={() => (editing = null)} />
{/if}

<style>
  .list {
    padding: 8px;
  }
  .data td {
    height: 48px;
  }
  .data td.wrap {
    white-space: normal;
    overflow-wrap: anywhere;
    padding-block: 8px;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .name {
    all: unset;
    cursor: pointer;
    font-weight: 500;
  }
  .name:hover {
    text-decoration: underline;
  }
  .name:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 48ch;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    .late {
      display: none;
    }
  }
</style>
