<script lang="ts">
  // The journal: who did what.
  import { Download } from '@lucide/svelte'
  import { onDestroy } from 'svelte'
  import { api, type AuditEntry } from '../api'
  import { saveCsv } from '../csv'
  import { dateTime } from '../format'

  let { local }: { local: boolean } = $props()

  const PAGE = 100
  let entries = $state<AuditEntry[] | null>(null)
  let more = $state(false)
  let q = $state('')
  let error = $state('')
  let busy = $state(false)
  let turn = 0 // only the answer to the last question counts

  async function load(text: string, from = 0) {
    const mine = ++turn
    busy = true
    try {
      const r = await api.audit(text, from, PAGE)
      if (mine !== turn) return
      entries = from ? [...(entries ?? []), ...r.entries] : r.entries
      more = r.more
      error = ''
    } catch (e) {
      if (mine === turn) error = (e as Error).message
    } finally {
      if (mine === turn) busy = false
    }
  }

  let timer = 0
  let begun = false
  $effect(() => {
    const text = q
    clearTimeout(timer)
    timer = window.setTimeout(() => load(text), begun ? 250 : 0)
    begun = true
  })
  onDestroy(() => clearTimeout(timer))

  async function save() {
    try {
      const r = await api.audit(q, 0, 5000)
      saveCsv(
        'activity',
        ['Time', 'Who', 'Address', 'What', 'Device', 'Detail', 'Result'],
        r.entries.map((e) => [e.time, e.user, e.ip, e.act, e.device, e.detail, e.failed ? 'failed' : 'done']),
      )
    } catch (e) {
      error = (e as Error).message
    }
  }
</script>

<div class="toolbar">
  <input
    class="grow"
    type="search"
    bind:value={q}
    placeholder={local ? 'Action or device' : 'Name, action, device or address'}
    aria-label="Filter activity"
  />
  <span class="spacer"></span>
  <button class="quiet" onclick={save} disabled={!entries?.length} title="The newest 5000 that match">
    <Download size={16} strokeWidth={1.5} />CSV
  </button>
</div>
{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if entries}
  <div class="card list">
    {#if !entries.length}
      <p class="muted none">{q.trim() ? 'Nothing matches.' : 'Nothing yet. Every change made here is written down.'}</p>
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Time</th>{#if !local}<th>Who</th>{/if}<th>What</th><th>Device</th></tr></thead>
          <tbody>
            {#each entries as e, i (i)}
              <tr>
                <td>{dateTime(e.time)}</td>
                {#if !local}<td><p>{e.user || '—'}</p><p class="sub">{e.ip}</p></td>{/if}
                <td class="what">
                  <p class:bad={e.failed}>{e.act}{e.failed && !e.act.includes('failed') ? ' · did not work' : ''}</p>
                  {#if e.detail}<p class="sub">{e.detail}</p>{/if}
                </td>
                <td>{e.device || '—'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if more}<button class="quiet more" onclick={() => load(q, entries?.length)} disabled={busy}>Show more</button>{/if}
    {/if}
  </div>
{/if}

<style>
  .list {
    padding: 8px;
  }
  .data td {
    height: 48px;
    padding-block: 6px;
  }
  .data .what {
    white-space: normal;
    min-width: 220px;
    overflow-wrap: anywhere;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .none {
    padding: 16px 12px;
  }
  .more {
    margin-top: 8px;
  }
  .bad {
    color: var(--negative);
  }
</style>
