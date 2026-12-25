<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { api, type LogWatch } from '../api'

  let { watch: given, sites, onSaved, onClose }: { watch: LogWatch | null; sites: string[]; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  const w = untrack(() => given)
  let name = $state(w?.name ?? '')
  let text = $state(w?.text ?? '')
  let level = $state(w?.level ?? '')
  let only = $state<string[]>([...(w?.sites ?? [])])
  let quiet = $state(w?.quiet ?? 30)
  let on = $state(!w?.off)
  let busy = $state(false)
  let error = $state('')

  const offered = $derived([...new Set([...sites, ...(w?.sites ?? [])])])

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
    act(() => api.saveLogWatch({ id: w?.id ?? '', name, text, level, sites: [...only], quiet, off: !on }))
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="watch-title">
  <form onsubmit={save}>
    <h2 id="watch-title">{w ? 'Alert on a text' : 'New alert on a text'}</h2>
    <div class="body">
      <label class="field"><span>Name</span><input bind:value={name} maxlength="60" placeholder="Failed logins" required /></label>
      <label class="field">
        <span>Text in the message or its program</span>
        <input bind:value={text} maxlength="200" placeholder="login failure" required={!level} />
        <small>Upper and lower case are the same. The program of SNMP traps is “trap”.</small>
      </label>
      <label class="field">
        <span>Level</span>
        <select bind:value={level}>
          <option value="">Any</option>
          <option value="warning">Warnings and errors</option>
          <option value="error">Only errors</option>
        </select>
      </label>
      {#if offered.length}
        <fieldset>
          <legend>Sites</legend>
          <div class="sites">
            {#each offered as s (s)}
              <label class="check">
                <input
                  type="checkbox"
                  checked={only.includes(s)}
                  onchange={() => (only = only.includes(s) ? only.filter((x) => x !== s) : [...only, s])}
                />{s}
              </label>
            {/each}
          </div>
          <small>{only.length ? 'Only devices of these sites.' : 'None chosen: all devices.'}</small>
        </fieldset>
      {/if}
      <label class="field">
        <span>Pause, minutes</span>
        <input type="number" min="1" max="10080" bind:value={quiet} required />
        <small>After an alert the same device raises no other one with this text for so long.</small>
      </label>
      <label class="check"><input type="checkbox" bind:checked={on} />On</label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        {#if w}<button type="button" class="danger" disabled={busy} onclick={() => act(() => api.deleteLogWatch(w.id))}>Remove</button>{/if}
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !name.trim() || (!text.trim() && !level)}>Save</button>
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
