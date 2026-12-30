<script lang="ts">
  // A list of entries (port forwards, firewall rules, ...): table, editor, add, remove, on / off.
  import { Plus, Trash2 } from '@lucide/svelte'
  import { api, ApiError, type CfgField, type CfgSection } from '../api'
  import Confirm from '../Confirm.svelte'
  import FieldForm from './FieldForm.svelte'
  import { undo, undone, write } from './undo.svelte'
  import {
    asFormFields, cell, changes, chosen, entryId, filled, fillParams, initial, isOn, missingRequired, sendFiles, switchValue,
    type Files, type Values,
  } from './values'

  let {
    deviceId,
    section,
    path,
    bound,
  }: { deviceId: string; section: CfgSection; path: string; bound: Record<string, string> } = $props()

  let entries = $state<Values[]>([])
  let phase = $state<'loading' | 'ready' | 'missing' | 'error'>('loading')
  let message = $state('')
  let selected = $state<string | null>(null) // entry id, or "" for a new one
  let base = $state<Values>({})
  let values = $state<Values>({})
  let files = $state<Files>({})
  let errors = $state<Record<string, string>>({})
  let busy = $state(false)
  let removing = $state<string | null>(null)

  const byKey = $derived(new Map(section.fields.map((f) => [f.key, f])))
  const enableField = $derived(section.fields.find((f) => (f.key === 'enabled' || f.key === 'enable') && f.input === 'switch'))
  // A few columns: the name first, then simple fields, the way the WebUI lists them.
  const columns = $derived.by(() => {
    const simple = (f: CfgField) => !f.secret && f.type !== 'object' && f.input !== 'file' && f !== enableField && f.key !== 'id'
    // Columns that have something to show in these entries come first.
    const filled = (f: CfgField) => entries.some((e) => e[f.key] !== undefined && e[f.key] !== '' && !(Array.isArray(e[f.key]) && !(e[f.key] as unknown[]).length))
    const name = section.fields.filter((f) => simple(f) && /name/i.test(f.key)).slice(0, 1)
    const rest = [
      ...section.fields.filter((f) => simple(f) && !name.includes(f) && filled(f)),
      ...section.fields.filter((f) => simple(f) && !name.includes(f) && !filled(f)),
    ]
    return [...name, ...rest].slice(0, 5)
  })
  const itemParam = $derived(section.itemPath?.match(/\{([^}]+)\}$/)?.[1])
  const canAdd = $derived(section.methods.includes('POST'))
  const canRemove = $derived(section.methods.includes('DELETE') || !!section.itemMethods?.includes('DELETE'))
  const changed = $derived(changes(section.fields, base, values))
  const dirty = $derived(selected === '' || Object.keys(changed).length > 0 || Object.keys(chosen(files)).length > 0)

  function itemUrl(id: string) {
    return section.itemPath && itemParam ? fillParams(section.itemPath, { ...bound, [itemParam]: id }) : ''
  }

  async function load() {
    phase = 'loading'
    try {
      const d = await api.settingsRead(deviceId, path, section.allOptions)
      entries = (Array.isArray(d) ? d : []) as Values[]
      phase = 'ready'
      if (selected && selected !== '' && !entries.some((e) => entryId(e) === selected)) selected = null
      if (selected) open(selected)
    } catch (e) {
      phase = e instanceof ApiError && e.notInstalled ? 'missing' : 'error'
      message = (e as Error).message
    }
  }

  function open(id: string) {
    const e = entries.find((x) => entryId(x) === id)
    selected = id
    errors = {}
    files = {}
    message = ''
    base = initial(section.fields, e ?? {})
    values = structuredClone($state.snapshot(base))
  }

  function add() {
    selected = ''
    errors = {}
    files = {}
    message = ''
    base = {}
    values = initial(section.fields, null)
  }

  function fieldErrors(e: unknown) {
    if (e instanceof ApiError && e.fields.length) {
      const m: Record<string, string> = {}
      const rest: string[] = []
      for (const f of e.fields) if (f.field && byKey.has(f.field)) m[f.field] = f.message
        else rest.push(f.message)
      errors = m
      message = rest.join('; ') || 'Some fields are not valid'
    } else message = (e as Error).message
  }

  async function save() {
    busy = true
    errors = {}
    message = ''
    if (selected === '') {
      errors = missingRequired(section.fields, values, files)
      if (Object.keys(errors).length) {
        message = 'Fill in the required fields first'
        busy = false
        return
      }
    }
    try {
      if (selected === '') {
        const now = filled(section.fields, values)
        // Lists whose entries are files (certificates) take the file with the new entry.
        const direct = !section.fileUpload && section.bodyType === 'multipart' && Object.keys(chosen(files)).length > 0
        const created = (direct
          ? await api.settingsUpload(deviceId, path, asFormFields(now), chosen(files))
          : await write(deviceId, 'POST', path, now)) as Values | Values[]
        const c = Array.isArray(created) ? created[0] : created
        if (section.fileUpload === 'item' && Object.keys(chosen(files)).length) {
          if (!c || !entryId(c)) throw new Error('The entry was created, but the device did not name it: open it and add the files there')
          selected = entryId(c) // from here on it exists: a failed file must not create it again
          await sendFiles(deviceId, itemUrl(selected), files)
        }
        await load()
        if (c && entryId(c)) open(entryId(c))
        else selected = null
      } else if (selected) {
        const url = itemUrl(selected)
        if (section.fileUpload === 'item') await sendFiles(deviceId, url, files)
        if (!Object.keys(changed).length) {
          // only files
        } else if (url && section.itemMethods?.includes('PUT')) await write(deviceId, 'PUT', url, changed)
        else await write(deviceId, 'PUT', path, [{ id: selected, ...changed }])
        await load()
      }
      message = 'Saved'
    } catch (e) {
      fieldErrors(e)
    } finally {
      busy = false
    }
  }

  async function remove(id: string) {
    if (section.methods.includes('DELETE')) await write(deviceId, 'DELETE', path, [id])
    else await write(deviceId, 'DELETE', itemUrl(id))
    if (selected === id) selected = null
    await load()
  }

  async function toggle(e: Values, on: boolean) {
    if (!enableField) return
    const id = entryId(e)
    const data = { [enableField.key]: switchValue(enableField, on) }
    const url = itemUrl(id)
    try {
      if (url && section.itemMethods?.includes('PUT')) await write(deviceId, 'PUT', url, data)
      else await write(deviceId, 'PUT', path, [{ id, ...data }])
    } catch (err) {
      message = (err as Error).message
      if (undone(err)) return // it is away, and comes back as the list shows it
    }
    await load()
  }

  // The entry's name; without one (an address, a firewall rule) its first typed-in value and its comment,
  // before an id like RouterOS "*1F" that says nothing.
  function title(e: Values) {
    if (e.name !== undefined && e.name !== '') return String(e.name)
    const text = (k: string) => (typeof e[k] === 'string' && e[k] !== '' ? String(e[k]) : '')
    const f = section.fields.find((f) => f.type === 'string' && f.input === 'input' && !f.secret && f.key !== 'comment' && text(f.key))
    const parts = [f ? text(f.key) : '', text('comment')].filter(Boolean)
    return parts.length ? parts.join(' · ') : String(e.id ?? '')
  }

  $effect(() => {
    path
    selected = null
    load()
  })
</script>

<section class="card sec">
  <header>
    <h2>{section.title}{#if phase === 'ready'}<span class="count">{entries.length}</span>{/if}</h2>
    {#if phase === 'ready' && canAdd}
      <button onclick={add}><Plus size={16} strokeWidth={1.5} />Add</button>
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
    {#if entries.length}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              {#if enableField}<th class="on">On</th>{/if}
              {#each columns as c (c.key)}<th>{c.label}</th>{/each}
              {#if canRemove}<th class="act"><span class="sr">Remove</span></th>{/if}
            </tr>
          </thead>
          <tbody>
            {#each entries as e (entryId(e))}
              {@const id = entryId(e)}
              <tr class="click" class:selected={selected === id} tabindex="0" onclick={() => open(id)}
                onkeydown={(ev) => ev.key === 'Enter' && open(id)}>
                {#if enableField}
                  <td class="on">
                    <input type="checkbox" aria-label="Enabled" checked={isOn(e[enableField.key])}
                      onclick={(ev) => ev.stopPropagation()} onchange={(ev) => toggle(e, ev.currentTarget.checked)} />
                  </td>
                {/if}
                {#each columns as c (c.key)}<td>{cell(byKey.get(c.key), e[c.key])}</td>{/each}
                {#if canRemove}
                  <td class="act">
                    <button class="quiet icon" aria-label="Remove {title(e)}"
                      onclick={(ev) => { ev.stopPropagation(); removing = id }}><Trash2 size={16} strokeWidth={1.5} /></button>
                  </td>
                {/if}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else if selected !== ''}
      <p class="muted">No entries yet</p>
    {/if}

    {#if selected !== null}
      <div class="editor">
        <div class="editor-head">
          <h3>{selected === '' ? 'New entry' : title(entries.find((e) => entryId(e) === selected) ?? {}) || 'Entry'}</h3>
          <div class="tools">
            {#if busy && undo.slow}<span class="msg">Checking that the device can still be reached</span>{/if}
            {#if message}<span class="msg" class:bad={message !== 'Saved'}>{message}</span>{/if}
            <button class="quiet" onclick={() => (selected = null)} disabled={busy}>Close</button>
            <button class="primary" onclick={save} disabled={!dirty || busy}>
              {busy ? 'Saving' : selected === '' ? 'Create' : 'Save'}
            </button>
          </div>
        </div>
        <FieldForm fields={section.fields} bind:values bind:files {errors} disabled={busy} />
      </div>
    {:else if message}
      <p class="bad">{message}</p>
    {/if}
  {/if}
</section>

{#if removing}
  {@const e = entries.find((x) => entryId(x) === removing)}
  <Confirm
    title="Remove {e ? title(e) || 'this entry' : 'this entry'}?"
    text="The entry is deleted on the device right away."
    action="Remove"
    danger
    onConfirm={() => remove(removing!)}
    onClose={() => (removing = null)}
  />
{/if}

<style>
  .sec header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 12px;
    min-height: 36px;
  }
  h2 {
    font-size: 15px;
    font-weight: 500;
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .count {
    font: 400 12px var(--mono);
    color: var(--text-3);
  }
  .on {
    width: 48px;
  }
  .on input {
    width: 16px;
    height: 16px;
    accent-color: var(--accent);
  }
  .act {
    width: 48px;
    text-align: right;
  }
  .icon {
    width: 32px;
    padding: 0;
    justify-content: center;
  }
  .editor {
    margin-top: 16px;
    padding: 16px 20px;
    border-radius: var(--r-control);
    background: var(--bg);
    border: 1px solid var(--border);
  }
  .editor-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 12px;
  }
  h3 {
    flex: none;
    font-size: 14px;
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
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
  /* What came of it goes on a line of its own, not into a column one word wide */
  @media (max-width: 700px) {
    .editor-head,
    .tools {
      flex-wrap: wrap;
    }
    .tools .msg {
      order: 1;
      flex-basis: 100%;
    }
  }
</style>
