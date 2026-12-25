<script lang="ts">
  // Changing one's own password.
  import { onMount } from 'svelte'
  import { api } from '../api'

  let { onSaved, onClose }: { onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  let old = $state('')
  let next = $state('')
  let again = $state('')
  let busy = $state(false)
  let error = $state('')
  const ready = $derived(!!old && next.length >= 10 && next === again)

  onMount(() => dialog.showModal())

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      await api.changePassword(old, next)
      onSaved()
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="pw-title">
  <form onsubmit={save}>
    <h2 id="pw-title">Change password</h2>
    <div class="body">
      <label class="field">
        <span>Password you have now</span>
        <input type="password" bind:value={old} autocomplete="current-password" required />
      </label>
      <label class="field">
        <span>New password</span>
        <input type="password" bind:value={next} autocomplete="new-password" minlength="10" required />
        <small>At least 10 characters</small>
      </label>
      <label class="field">
        <span>The same again</span>
        <input type="password" bind:value={again} autocomplete="new-password" required />
        {#if again && again !== next}<small>The two passwords differ</small>{/if}
      </label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !ready}>Change password</button>
      </footer>
    </div>
  </form>
</dialog>
