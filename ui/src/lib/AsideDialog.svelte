<script lang="ts">
  // Somebody looked at a finding and says that it does not matter here.
  import { onMount } from 'svelte'
  import type { Device } from './api'
  import { me } from './me.svelte'

  let {
    name,
    title = `Set ${name} aside`,
    action = 'Set aside',
    help,
    example,
    device,
    save,
    onSaved,
    onClose,
  }: {
    name: string
    title?: string
    action?: string
    help: string
    example: string
    device?: Device
    save: (b: { on: boolean; device: string; note: string }) => Promise<void>
    onSaved: () => void
    onClose: () => void
  } = $props()

  let dialog: HTMLDialogElement
  let everywhere = $state(false)
  let note = $state('')
  let busy = $state(false)
  let error = $state('')

  onMount(() => dialog.showModal())

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      await save({ on: true, device: device && !everywhere ? device.id : '', note })
      onSaved()
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="aside-title">
  <form onsubmit={submit}>
    <h2 id="aside-title">{title}</h2>
    <div class="body">
      <p class="muted">{help}</p>
      {#if device && !me.limited}
        <label class="field">
          <span>For</span>
          <select bind:value={everywhere}>
            <option value={false}>{device.name}</option>
            <option value={true}>All devices</option>
          </select>
        </label>
      {/if}
      <label class="field"><span>Why</span><input bind:value={note} maxlength="500" placeholder={example} required /></label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !note.trim()}>{action}</button>
      </footer>
    </div>
  </form>
</dialog>
