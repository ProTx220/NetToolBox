<script lang="ts">
  // Draws a link by hand: for devices that do not tell their neighbors, or a line through a provider.
  import { onMount } from 'svelte'
  import { api, type Device, type LinkKind } from '../api'
  import { compare } from '../fleet/fleet.svelte'
  import { live } from '../live.svelte'

  let {
    devices,
    from = '',
    onSaved,
    onClose,
  }: { devices: Device[]; from?: string; onSaved: () => Promise<void> | void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  // svelte-ignore state_referenced_locally
  let a = $state(from)
  let b = $state('')
  let portA = $state('')
  let portB = $state('')
  let kind = $state<LinkKind>('wire')
  let note = $state('')
  let busy = $state(false)
  let error = $state('')

  const sorted = $derived([...devices].sort((x, y) => compare(x.name, y.name)))
  const ports = (id: string) => (live.snapshots[id]?.interfaces ?? []).map((i) => i.id)

  onMount(() => dialog.showModal())

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      await api.drawLink({ a, b, portA, portB, kind, note })
      await onSaved()
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="link-title">
  <form onsubmit={save}>
    <h2 id="link-title">Draw a link</h2>
    <div class="body">
      <p class="muted">For what the devices do not tell themselves. Everybody sees it on their map.</p>
      <div class="ends">
        <label class="field">
          <span>From</span>
          <select bind:value={a} required>
            <option value="" disabled>Choose a device</option>
            {#each sorted as d (d.id)}<option value={d.id}>{d.name}{d.site ? ` (${d.site})` : ''}</option>{/each}
          </select>
        </label>
        <label class="field"><span>Its port</span><input bind:value={portA} list="ports-a" placeholder="Optional" maxlength="64" spellcheck="false" /></label>
        <label class="field">
          <span>To</span>
          <select bind:value={b} required>
            <option value="" disabled>Choose a device</option>
            {#each sorted.filter((d) => d.id !== a) as d (d.id)}<option value={d.id}>{d.name}{d.site ? ` (${d.site})` : ''}</option>{/each}
          </select>
        </label>
        <label class="field"><span>Its port</span><input bind:value={portB} list="ports-b" placeholder="Optional" maxlength="64" spellcheck="false" /></label>
      </div>
      <datalist id="ports-a">{#each ports(a) as p (p)}<option value={p}></option>{/each}</datalist>
      <datalist id="ports-b">{#each ports(b) as p (p)}<option value={p}></option>{/each}</datalist>
      <label class="field">
        <span>Kind</span>
        <select bind:value={kind}>
          <option value="wire">Cable or fiber</option>
          <option value="wireless">Radio</option>
          <option value="tunnel">Tunnel or a line of a provider</option>
        </select>
      </label>
      <label class="field"><span>Note</span><input bind:value={note} maxlength="200" placeholder="Optional: contract, cable number" /></label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !a || !b || a === b}>Draw</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  .ends {
    display: grid;
    grid-template-columns: minmax(0, 3fr) minmax(0, 2fr);
    gap: 16px 12px;
  }
</style>
