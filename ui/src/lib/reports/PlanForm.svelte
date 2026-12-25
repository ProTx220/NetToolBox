<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { api, type Channel, type ReportPlan } from '../api'
  import { ABOUT, EVERY } from './reports'

  let {
    plan,
    channels,
    sites,
    onSaved,
    onClose,
  }: { plan: ReportPlan | null; channels: Channel[]; sites: string[]; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  const p = untrack(() => plan)
  let name = $state(p?.name ?? 'Weekly report')
  let every = $state(p?.every ?? 'week')
  let hour = $state(p?.hour ?? 8)
  let only = $state<string[]>([...(p?.sites ?? [])])
  let channel = $state(untrack(() => p?.channel ?? (channels.find((c) => c.on) ?? channels[0])?.id ?? ''))
  let on = $state(!p?.off)
  let busy = $state(false)
  let error = $state('')

  const offered = $derived([...new Set([...sites, ...(p?.sites ?? [])])])
  onMount(() => dialog.showModal())

  // The name we suggested goes with the choice, one somebody wrote stays.
  function choose(next: ReportPlan['every']) {
    const names = { day: 'Daily report', week: 'Weekly report', month: 'Monthly report' }
    if (name === names[every]) name = names[next]
    every = next
  }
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
    act(() => api.saveReportPlan({ id: p?.id ?? '', name, every, hour, sites: [...only], channel, off: !on }))
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="plan-title">
  <form onsubmit={save}>
    <h2 id="plan-title">{p ? 'Sending a report' : 'Send a report'}</h2>
    <div class="body">
      <label class="field"><span>Name</span><input bind:value={name} maxlength="60" required /></label>
      <label class="field">
        <span>How often</span>
        <select value={every} onchange={(e) => choose(e.currentTarget.value as ReportPlan['every'])}>
          {#each Object.entries(EVERY) as [k, t] (k)}<option value={k}>{t}</option>{/each}
        </select>
        <small>Sent {ABOUT[every]}.</small>
      </label>
      <label class="field">
        <span>From this hour on</span>
        <select bind:value={hour}>
          {#each { length: 24 } as _, h (h)}<option value={h}>{String(h).padStart(2, '0')}:00</option>{/each}
        </select>
        <small>By the clock of the computer NetToolBox runs on.</small>
      </label>
      <label class="field">
        <span>Through</span>
        <select bind:value={channel} required>
          {#each channels as c (c.id)}<option value={c.id}>{c.name}{c.on ? '' : ' (off)'}</option>{/each}
        </select>
        <small>The channels of the alerts that take a file: e-mail and Telegram.</small>
      </label>
      {#if offered.length}
        <fieldset>
          <legend>Sites</legend>
          <div class="sites">
            {#each offered as s (s)}
              <label class="check">
                <input type="checkbox" checked={only.includes(s)} onchange={() => (only = only.includes(s) ? only.filter((x) => x !== s) : [...only, s])} />{s}
              </label>
            {/each}
          </div>
          <small>{only.length ? 'Only about these sites.' : 'None chosen: about all devices.'}</small>
        </fieldset>
      {/if}
      <label class="check"><input type="checkbox" bind:checked={on} />On</label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        {#if p}<button type="button" class="danger" disabled={busy} onclick={() => act(() => api.deleteReportPlan(p.id))}>Remove</button>{/if}
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !name.trim() || !channel}>Save</button>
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
  .sites {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;
    max-height: 120px;
    overflow: auto;
  }
</style>
