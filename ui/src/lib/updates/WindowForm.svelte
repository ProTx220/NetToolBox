<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { api, type MaintenanceWindow } from '../api'
  import { dayName, WEEK } from './updates'

  let {
    window: given,
    sites,
    now,
    onSaved,
    onClose,
  }: { window: MaintenanceWindow | null; sites: string[]; now: string; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  // The form keeps its own copy; the page goes on refreshing under it.
  const w = untrack(() => given)
  let name = $state(w?.name ?? '')
  let on = $state<number[]>([...(w?.days ?? WEEK)])
  let from = $state(w?.from ?? '01:00')
  let to = $state(w?.to ?? '05:00')
  let only = $state<string[]>([...(w?.sites ?? [])])
  let quiet = $state(w ? !!w.quiet : true)
  let busy = $state(false)
  let error = $state('')

  // Sites the window is set to stay in the list when no device is there any more.
  const offered = $derived([...new Set([...sites, ...(w?.sites ?? [])])])
  const toggle = <T,>(l: T[], x: T) => (l.includes(x) ? l.filter((y) => y !== x) : [...l, x])

  onMount(() => dialog.showModal())

  async function act(f: () => Promise<unknown>) {
    busy = true
    error = ''
    try {
      await f()
      onSaved()
      dialog.close()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }
  function save(e: SubmitEvent) {
    e.preventDefault()
    act(() => api.saveWindow({ id: w?.id ?? '', name, days: [...on], from, to, sites: [...only], quiet }))
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="window-title">
  <form onsubmit={save}>
    <h2 id="window-title">{w ? 'Maintenance window' : 'New maintenance window'}</h2>
    <div class="body">
      <label class="field"><span>Name</span><input bind:value={name} maxlength="60" placeholder="Week nights" required /></label>
      <fieldset>
        <legend>Begins on</legend>
        <div class="days">
          {#each WEEK as d (d)}
            <button type="button" aria-pressed={on.includes(d)} onclick={() => (on = toggle(on, d))}>{dayName(d)}</button>
          {/each}
        </div>
      </fieldset>
      <div class="row">
        <label class="field"><span>From</span><input type="time" bind:value={from} required /></label>
        <label class="field"><span>To</span><input type="time" bind:value={to} required /></label>
      </div>
      <small>
        {to < from ? 'It ends on the next day. ' : ''}Time where NetToolBox runs; it is {now.slice(11, 16)} there. No device is begun in the last 15 minutes.
      </small>
      {#if offered.length}
        <fieldset>
          <legend>Sites</legend>
          <div class="sites">
            {#each offered as s (s)}
              <label class="check"><input type="checkbox" checked={only.includes(s)} onchange={() => (only = toggle(only, s))} />{s}</label>
            {/each}
          </div>
          <small>{only.length ? 'These sites follow only windows that name them.' : 'None chosen: every site that no other window names.'}</small>
        </fieldset>
      {/if}
      <label class="check">
        <input type="checkbox" bind:checked={quiet} />
        <span>Send no alerts while it is open<small>They are still written down. What is not over when the window ends is sent then.</small></span>
      </label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        {#if w}<button type="button" class="danger" disabled={busy} onclick={() => act(() => api.deleteWindow(w.id))}>Remove</button>{/if}
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !name.trim() || !on.length}>Save</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  fieldset {
    margin: 0;
    padding: 0;
    border: none;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  legend {
    padding: 0 0 8px;
    font-weight: 500;
  }
  .days {
    display: grid;
    grid-template-columns: repeat(7, minmax(0, 1fr));
    gap: 4px;
  }
  .days button {
    justify-content: center;
    padding: 0;
    color: var(--text-2);
  }
  .days button[aria-pressed='true'] {
    color: var(--text);
    border-color: var(--accent);
  }
  .row {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px;
  }
  .row + small {
    margin-top: -8px;
  }
  .sites {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;
    max-height: 120px;
    overflow: auto;
  }
  .check span {
    display: flex;
    flex-direction: column;
  }
</style>
