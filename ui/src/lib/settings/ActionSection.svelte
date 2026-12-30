<script lang="ts">
  // A command on the device (restart a service, check for updates ...). Always asks first.
  import { Download, Play } from '@lucide/svelte'
  import { api, ApiError, errorText, type CfgSection } from '../api'
  import Confirm from '../Confirm.svelte'
  import FieldForm from './FieldForm.svelte'
  import { write } from './undo.svelte'
  import { asFormFields, chosen, filled, initial, missingRequired, type Files, type Values } from './values'

  let { deviceId, section, path }: { deviceId: string; section: CfgSection; path: string } = $props()

  // svelte-ignore state_referenced_locally
  let values = $state<Values>(initial(section.fields, null))
  let files = $state<Files>({})
  let busy = $state(false)
  let errors = $state<Record<string, string>>({})
  let asking = $state(false)
  let result = $state<string | null>(null)
  let message = $state('')

  function ask() {
    errors = missingRequired(section.fields, values, files)
    message = Object.keys(errors).length ? 'Fill in the required fields first' : ''
    if (message) return
    // Downloading a file changes nothing on the device: no question needed.
    if (section.download) save()
    else asking = true
  }

  async function save() {
    busy = true
    result = null
    try {
      const data = section.fields.length ? filled(section.fields, values) : undefined
      result = `Saved ${await api.settingsDownload(deviceId, path, data)}`
    } catch (e) {
      message = errorText(e)
    } finally {
      busy = false
    }
  }

  async function run() {
    errors = {}
    message = ''
    result = null
    try {
      const now = filled(section.fields, values)
      const d =
        section.bodyType === 'multipart'
          ? await api.settingsUpload(deviceId, path, asFormFields(now), chosen(files))
          : await write(deviceId, 'POST', path, section.fields.length ? now : undefined)
      files = {}
      const empty = d === null || d === undefined || d === '' || (typeof d === 'object' && Object.keys(d as object).length === 0)
      result = empty ? 'Done' : typeof d === 'object' ? JSON.stringify(d, null, 2) : String(d)
    } catch (e) {
      if (e instanceof ApiError && e.fields.length) {
        for (const f of e.fields) if (f.field) errors[f.field] = f.message
        message = e.fields.filter((f) => !f.field).map((f) => f.message).join('; ') || e.message
      } else message = (e as Error).message
      throw e
    }
  }
</script>

<section class="card sec">
  <header>
    <h2>{section.title}</h2>
    {#if section.download}
      <button onclick={ask} disabled={busy}><Download size={16} strokeWidth={1.5} />{busy ? 'Preparing' : 'Download'}</button>
    {:else}
      <button onclick={ask}><Play size={16} strokeWidth={1.5} />Run</button>
    {/if}
  </header>
  {#if section.fields.length}
    <FieldForm fields={section.fields} bind:values bind:files {errors} />
  {/if}
  {#if message}<p class="bad">{message}</p>{/if}
  {#if result}<pre class="result">{result}</pre>{/if}
</section>

{#if asking}
  <Confirm
    title="Run “{section.title}”?"
    text="This runs on the device right away. Some actions restart services or the device."
    action="Run"
    onConfirm={run}
    onClose={() => (asking = false)}
  />
{/if}

<style>
  .sec header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: 36px;
  }
  .sec :global(.form) {
    margin-top: 12px;
  }
  h2 {
    font-size: 15px;
    font-weight: 500;
  }
  .bad {
    color: var(--negative);
    margin-top: 12px;
  }
  .result {
    margin: 12px 0 0;
    padding: 12px;
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    font: 12px/16px var(--mono);
    color: var(--text-2);
    max-height: 240px;
    overflow: auto;
    white-space: pre-wrap;
  }
</style>
