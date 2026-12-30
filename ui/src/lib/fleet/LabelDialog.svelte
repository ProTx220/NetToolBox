<script lang="ts">
  // Where the chosen devices belong and what is written about them, at once.
  import { X } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import { api, type Device } from '../api'
  import FieldInput from './FieldInput.svelte'
  import { groupsOf, hasTag, sitesOf, tagsOf } from './fleet.svelte'
  import { common, own } from './own.svelte'
  import TagInput from './TagInput.svelte'

  let {
    devices,
    all,
    onSaved,
    onClose,
  }: { devices: Device[]; all: Device[]; onSaved: (changed: Device[]) => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  // The chosen devices do not change while the dialog is open.
  // svelte-ignore state_referenced_locally
  const chosen = devices
  const oneSite = common(chosen, (d) => d.site)
  const oneGroup = common(chosen, (d) => d.group)
  let site = $state(oneSite ?? '')
  let siteTouched = $state(false)
  let group = $state(oneGroup ?? '')
  let groupTouched = $state(false)
  let setting = $state<{ id: string; value: string }[]>([]) // fields that get a new value
  let add = $state<string[]>([])
  let remove = $state<Record<string, boolean>>({})
  let busy = $state(false)
  let error = $state('')

  const present = tagsOf(chosen)
  const count = (t: string) => chosen.filter((d) => hasTag(d, t)).length
  const removing = $derived(present.filter((t) => remove[t]))
  const changed = $derived(siteTouched || groupTouched || setting.length > 0 || add.length > 0 || removing.length > 0)

  // Those of the site that is written there; of any site while the devices keep theirs.
  const groups = $derived([
    ...new Set(groupsOf(all).filter((g) => (oneSite === undefined && !siteTouched) || g.site === site.trim()).map((g) => g.name)),
  ])
  const free = $derived(own.list.filter((f) => !setting.some((s) => s.id === f.id)))
  function begin(id: string) {
    if (id) setting.push({ id, value: common(chosen, (d) => d.fields?.[id]) ?? '' })
  }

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
          group: groupTouched ? group.trim() : undefined,
          fields: Object.fromEntries(setting.map((s) => [s.id, s.value])),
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
    <h2 id="label-title">Edit {chosen.length === 1 ? chosen[0].name : `${chosen.length} devices`}</h2>

    <label>
      <span>Site</span>
      <input
        bind:value={site}
        oninput={() => (siteTouched = true)}
        list="label-sites"
        placeholder={oneSite === undefined && !siteTouched ? 'Different sites; type to set one' : 'No site'}
      />
      <datalist id="label-sites">{#each sitesOf(all) as s (s)}<option value={s}></option>{/each}</datalist>
    </label>

    <label>
      <span>Group in the site</span>
      <input
        bind:value={group}
        oninput={() => (groupTouched = true)}
        list="label-groups"
        placeholder={oneGroup === undefined && !groupTouched ? 'Different groups; type to set one' : 'No group'}
      />
      <datalist id="label-groups">{#each groups as g (g)}<option value={g}></option>{/each}</datalist>
    </label>

    <div class="field">
      <label for="label-add"><span>Add tags</span></label>
      <TagInput id="label-add" bind:tags={add} known={tagsOf(all)} placeholder="Enter or a comma adds a tag" />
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

    {#each setting as s, i (s.id)}
      {@const f = own.list.find((x) => x.id === s.id)}
      {#if f}
        <div class="field">
          <label for="label-{f.id}"><span>{f.name}</span></label>
          <div class="set">
            <FieldInput field={f} id="label-{f.id}" bind:value={setting[i].value} />
            <button type="button" class="quiet" onclick={() => setting.splice(i, 1)} aria-label="Leave {f.name} as it is"><X size={16} strokeWidth={1.5} /></button>
          </div>
          {#if !s.value}<small>Left empty: the value is taken away{chosen.length > 1 ? ' from all of them' : ''}</small>{/if}
        </div>
      {/if}
    {/each}
    {#if free.length}
      <select
        class="more"
        value=""
        aria-label="Set a field"
        onchange={(e) => {
          begin(e.currentTarget.value)
          e.currentTarget.value = ''
        }}
      >
        <option value="">Set a field</option>
        {#each free as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
      </select>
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
  .set {
    display: flex;
    gap: 4px;
  }
  .set button {
    width: 36px;
    padding: 0;
    justify-content: center;
    flex: none;
  }
  .more {
    align-self: flex-start;
    height: 36px;
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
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
