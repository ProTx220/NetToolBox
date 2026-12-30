<script lang="ts">
  // One settings object: load, edit, save only what changed.
  import { api, ApiError, type CfgSection } from '../api'
  import FieldForm from './FieldForm.svelte'
  import { undo, write } from './undo.svelte'
  import { changes, chosen, initial, sendFiles, type Files, type Values } from './values'

  let { deviceId, section, path }: { deviceId: string; section: CfgSection; path: string } = $props()

  let base = $state<Values>({})
  let values = $state<Values>({})
  let files = $state<Files>({})
  let phase = $state<'loading' | 'ready' | 'missing' | 'error'>('loading')
  let message = $state('')
  let errors = $state<Record<string, string>>({})
  let saving = $state(false)

  const changed = $derived(changes(section.fields, base, values))
  const dirty = $derived(Object.keys(changed).length > 0 || Object.keys(chosen(files)).length > 0)

  async function load() {
    phase = 'loading'
    errors = {}
    try {
      let d = await api.settingsRead(deviceId, path, section.allOptions)
      if (Array.isArray(d)) d = d[0] ?? {}
      base = initial(section.fields, (d ?? {}) as Values)
      values = structuredClone($state.snapshot(base))
      phase = 'ready'
      message = ''
    } catch (e) {
      phase = e instanceof ApiError && e.notInstalled ? 'missing' : 'error'
      message = (e as Error).message
    }
  }

  async function save() {
    saving = true
    errors = {}
    message = ''
    try {
      if (section.fileUpload === 'self') await sendFiles(deviceId, path, files)
      if (Object.keys(changed).length) await write(deviceId, 'PUT', path, changed)
      await load()
      message = 'Saved'
    } catch (e) {
      if (e instanceof ApiError && e.fields.length) {
        const m: Record<string, string> = {}
        const rest: string[] = []
        for (const f of e.fields) if (f.field && section.fields.some((x) => x.key === f.field)) m[f.field] = f.message
          else rest.push(f.message)
        errors = m
        message = rest.join('; ') || 'Some fields are not valid'
      } else message = (e as Error).message
    } finally {
      saving = false
    }
  }

  $effect(() => {
    path
    load()
  })
</script>

<section class="card sec">
  <header>
    <h2>{section.title}</h2>
    {#if phase === 'ready'}
      <div class="tools">
        {#if saving && undo.slow}<span class="msg">Checking that the device can still be reached</span>{/if}
        {#if message}<span class="msg" class:bad={Object.keys(errors).length > 0 || (message !== 'Saved')}>{message}</span>{/if}
        <button class="quiet" onclick={() => { values = structuredClone($state.snapshot(base)); files = {} }} disabled={!dirty || saving}>Reset</button>
        <button class="primary" onclick={save} disabled={!dirty || saving}>{saving ? 'Saving' : 'Save'}</button>
      </div>
    {/if}
  </header>
  {#if phase === 'loading'}
    <p class="muted">Reading from the device</p>
  {:else if phase === 'missing'}
    <p class="muted">Not installed on this device. It comes with an optional package (Packages on the router).</p>
  {:else if phase === 'error'}
    <p class="bad">{message}</p>
    <button onclick={load}>Try again</button>
  {:else}
    <FieldForm fields={section.fields} bind:values bind:files {errors} disabled={saving} />
  {/if}
</section>

<style>
  .sec header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 16px;
    min-height: 36px;
  }
  h2 {
    font-size: 15px;
    font-weight: 500;
  }
  .tools {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .msg {
    color: var(--text-2);
    font-size: 13px;
  }
  .bad {
    color: var(--negative);
  }
  /* What came of it goes on a line of its own, not into a column one word wide */
  @media (max-width: 700px) {
    .sec header,
    .tools {
      flex-wrap: wrap;
    }
    .tools .msg {
      order: 1;
      flex-basis: 100%;
    }
  }
</style>
