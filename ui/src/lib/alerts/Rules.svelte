<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type AlertRule } from '../api'
  import { isEvent, kinds } from './kinds'

  let rules = $state<AlertRule[] | null>(null)
  let saved = $state('')
  let busy = $state(false)
  let note = $state('')
  let error = $state('')
  const changed = $derived(!!rules && JSON.stringify(rules) !== saved)

  function take(r: AlertRule[]) {
    rules = r
    saved = JSON.stringify(r)
  }

  onMount(async () => {
    try {
      take(await api.alertRules())
    } catch (e) {
      error = (e as Error).message
    }
  })

  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (!rules) return
    busy = true
    note = error = ''
    try {
      take(await api.saveAlertRules($state.snapshot(rules)))
      note = 'Saved'
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<form class="card" onsubmit={save}>
  <div class="card-head">
    <h2>What becomes an alert</h2>
    <p>
      A trouble has to last this long first, and is over after a minute without it. The limits also decide what needs attention in the
      device list, alert or not.
    </p>
  </div>
  {#if rules}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Trouble</th><th>Limit</th><th>Has to last</th></tr></thead>
        <tbody>
          {#each rules as r (r.kind)}
            {@const k = kinds[r.kind] ?? { name: r.kind }}
            <tr class:off={!r.on}>
              <td>
                <label class="kind">
                  <input type="checkbox" bind:checked={r.on} />
                  <span>{k.name}{#if k.help}<small>{k.help}</small>{/if}</span>
                </label>
              </td>
              <td>
                {#if k.limit}
                  <label class="value">
                    {k.limit.label}
                    <input type="number" step={k.limit.step} bind:value={r.limit} required aria-label="{k.name}, limit" />
                    {k.limit.unit}
                  </label>
                {/if}
              </td>
              <td>
                {#if !isEvent(r.kind)}
                  <label class="value">
                    <input type="number" min="0" max="1440" bind:value={r.after} required aria-label="{k.name}, minutes" /> min
                  </label>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <footer>
      <button class="primary" disabled={busy || !changed}>{busy ? 'Saving' : 'Save'}</button>
      {#if changed}<button type="button" class="quiet" onclick={() => (rules = JSON.parse(saved))}>Undo</button>{/if}
      {#if error}<p class="bad" role="alert">{error}</p>{:else if note && !changed}<p class="muted" role="status">{note}</p>{/if}
    </footer>
  {:else}
    <p class={error ? 'bad' : 'muted'}>{error || 'Loading'}</p>
  {/if}
</form>

<style>
  .kind {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 56px;
    cursor: pointer;
  }
  .kind input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .kind span {
    display: flex;
    flex-direction: column;
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .value {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .kind small {
    white-space: normal;
  }
  .value input {
    width: 72px;
    text-align: right;
    font-family: var(--mono);
    font-size: 13px;
  }
  .off .kind span {
    color: var(--text-3);
  }
  footer {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-top: 20px;
  }
  .bad {
    color: var(--negative);
  }
  /* A phone has no room for three columns: the numbers go under the name */
  @media (max-width: 560px) {
    thead {
      display: none;
    }
    table.data tr {
      display: flex;
      flex-wrap: wrap;
      padding-bottom: 8px;
      border-bottom: 1px solid var(--border);
    }
    table.data td {
      height: auto;
      padding: 0 12px 0 0;
      border: none;
    }
    table.data td:empty {
      display: none;
    }
    table.data td:first-child {
      flex-basis: 100%;
    }
    .kind {
      min-height: 44px;
    }
  }
</style>
