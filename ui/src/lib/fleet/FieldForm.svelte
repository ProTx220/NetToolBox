<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { api, type DeviceField } from '../api'
  import { KIND } from './own.svelte'

  let { field, onSaved, onClose }: { field: DeviceField | null; onSaved: () => Promise<void>; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  const was = untrack(() => field)
  let name = $state(was?.name ?? '')
  let type = $state<DeviceField['type']>(was?.type ?? 'text')
  let options = $state(was?.options?.join('\n') ?? '')
  let column = $state(!!was?.column)
  let busy = $state(false)
  let error = $state('')

  onMount(() => dialog.showModal())

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      await api.saveField({ id: was?.id ?? '', name, type, options: type === 'choice' ? options.split('\n') : [], column })
      await onSaved()
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="field-title">
  <form onsubmit={save}>
    <h2 id="field-title">{was ? `Edit ${was.name}` : 'Add a field'}</h2>
    <div class="body">
      <label class="field">
        <span>Name</span>
        <input bind:value={name} maxlength="40" placeholder="Contract" autocomplete="off" required />
        <small>
          {#if name.trim()}{`{{${name.trim()}}}`} in a command or a template stands for the value of each device.{/if}
          {#if was && name.trim() !== was.name}Those with {`{{${was.name}}}`} have to be changed.{/if}
        </small>
      </label>
      <label class="field">
        <span>Kind</span>
        <select bind:value={type}>{#each Object.entries(KIND) as [k, v] (k)}<option value={k}>{v}</option>{/each}</select>
        {#if was?.used && type !== was.type}<small>The values there are have to fit the new kind.</small>{/if}
      </label>
      {#if type === 'choice'}
        <label class="field">
          <span>Choices, one on a line</span>
          <textarea bind:value={options} rows="5" required></textarea>
        </label>
      {/if}
      <label class="check"><input type="checkbox" bind:checked={column} />Show as a column in the list of devices</label>
      <p class="muted">Everybody who sees a device sees its values, so this is no place for passwords.</p>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !name.trim()}>{was ? 'Save' : 'Add field'}</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  textarea {
    font: inherit;
    color: var(--text);
    padding: 8px 12px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    resize: vertical;
  }
  textarea:hover {
    border-color: var(--border-strong);
  }
</style>
