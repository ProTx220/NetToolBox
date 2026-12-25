<script lang="ts">
  // Site and tags for the chosen devices at once.
  import { onMount } from 'svelte'
  import { api, type Device } from '../api'
  import { hasTag, tagsOf } from './fleet.svelte'
  import TagInput from './TagInput.svelte'

  let {
    devices,
    sites,
    tags,
    onSaved,
    onClose,
  }: { devices: Device[]; sites: string[]; tags: string[]; onSaved: (changed: Device[]) => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  // The chosen devices do not change while the dialog is open.
  // svelte-ignore state_referenced_locally
  const chosen = devices
  const common = chosen.every((d) => (d.site ?? '') === (chosen[0].site ?? '')) ? (chosen[0].site ?? '') : null
  let site = $state(common ?? '')
  let siteTouched = $state(false)
  let add = $state<string[]>([])
  let remove = $state<Record<string, boolean>>({})
  let busy = $state(false)
  let error = $state('')

  const present = tagsOf(chosen)
  const count = (t: string) => chosen.filter((d) => hasTag(d, t)).length
  const removing = $derived(present.filter((t) => remove[t]))
  const changed = $derived(siteTouched || add.length > 0 || removing.length > 0)

  onMount(() => dialog.showModal())

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      onSaved(
        await api.labelDevices({
          ids: chosen.map((d) => d.id),
          site: siteTouched ? site.trim() : undefined,
          addTags: [...add],
          removeTags: removing,
        }),
      )
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog bind:this={dialog} onclose={onClose} aria-labelledby="label-title">
  <form onsubmit={save}>
    <h2 id="label-title">Site and tags of {chosen.length === 1 ? chosen[0].name : `${chosen.length} devices`}</h2>

    <label>
      <span>Site</span>
      <input
        bind:value={site}
        oninput={() => (siteTouched = true)}
        list="label-sites"
        placeholder={common === null && !siteTouched ? 'Different sites; type to set one' : 'No site'}
      />
      <datalist id="label-sites">{#each sites as s (s)}<option value={s}></option>{/each}</datalist>
    </label>

    <div class="field">
      <label for="label-add"><span>Add tags</span></label>
      <TagInput id="label-add" bind:tags={add} known={tags} placeholder="Enter or a comma adds a tag" />
    </div>

    {#if present.length}
      <fieldset>
        <legend>Remove tags</legend>
        <div class="present">
          {#each present as t (t)}
            <label class="check">
              <input type="checkbox" checked={!!remove[t]} onchange={(e) => (remove[t] = e.currentTarget.checked)} />
              {t}{#if count(t) < chosen.length}<span class="muted">on {count(t)}</span>{/if}
            </label>
          {/each}
        </div>
      </fieldset>
    {/if}

    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <footer>
      <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
      <button class="primary" disabled={busy || !changed}>{busy ? 'Saving' : 'Save'}</button>
    </footer>
  </form>
</dialog>

<style>
  dialog {
    width: min(480px, calc(100vw - 32px));
    padding: 24px;
    border: 1px solid var(--border-strong);
    border-radius: 16px;
    background: var(--surface);
    color: var(--text);
    box-shadow: 0 24px 64px rgb(0 0 0 / 0.35);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  form,
  .field,
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  form {
    gap: 16px;
  }
  h2 {
    font-size: 18px;
    line-height: 24px;
    font-weight: 500;
  }
  label > span:first-child,
  legend {
    font-weight: 500;
  }
  fieldset {
    margin: 0;
    padding: 0;
    border: none;
  }
  legend {
    padding: 0 0 6px;
  }
  .present {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
    max-height: 160px;
    overflow: auto;
  }
  .check {
    flex-direction: row;
    align-items: center;
    gap: 8px;
    height: 32px;
  }
  .check input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .check span:first-of-type {
    font-weight: 400;
    font-size: 13px;
  }
  .error {
    color: var(--negative);
  }
  footer {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 8px;
  }
</style>
