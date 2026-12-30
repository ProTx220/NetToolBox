<script lang="ts">
  // When the network is searched for devices, and which networks.
  import { onMount } from 'svelte'
  import { api, type InboxSettings } from '../api'
  import { every, TIMES } from './found'

  let { o, onSaved, onClose }: { o: InboxSettings; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  // svelte-ignore state_referenced_locally
  let hours = $state(o.every)
  // svelte-ignore state_referenced_locally
  let snmp = $state(o.snmp)
  // svelte-ignore state_referenced_locally
  let networks = $state(o.networks.join('\n'))
  // svelte-ignore state_referenced_locally
  const times = TIMES.includes(o.every) ? TIMES : [...TIMES, o.every].sort((a, b) => a - b)
  let busy = $state(false)
  let error = $state('')

  onMount(() => dialog.showModal())

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      await api.setInbox({ every: hours, snmp, networks: networks.split(/[\s,;]+/).filter(Boolean) })
      onSaved()
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="search-title">
  <form onsubmit={submit}>
    <h2 id="search-title">Search settings</h2>
    <div class="body">
      <label class="field">
        <span>Search the network</span>
        <select bind:value={hours}>
          {#each times as h (h)}<option value={h}>{every(h)}</option>{/each}
        </select>
        <small>What the first search finds is only listed. From then on a new device is an alert too.</small>
      </label>
      <label class="check">
        <input type="checkbox" bind:checked={snmp} />
        <span>Ask every address for SNMP<small>Finds devices of other makers. A security system may take it for a port scan.</small></span>
      </label>
      <label class="field">
        <span>Other networks</span>
        <textarea bind:value={networks} rows="4" spellcheck="false" placeholder={'10.20.0.0/24\n10.30.0.1'}></textarea>
        <small>
          The networks this computer is in are always searched. Add those behind a router, one on a line, up to /22 each: their
          addresses are asked one by one.
        </small>
      </label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy}>Save</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  .check span {
    display: flex;
    flex-direction: column;
  }
  textarea {
    font: 13px/20px var(--mono);
    color: var(--text);
    padding: 8px 12px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    resize: vertical;
    min-height: 76px;
  }
  textarea:hover {
    border-color: var(--border-strong);
  }
</style>
