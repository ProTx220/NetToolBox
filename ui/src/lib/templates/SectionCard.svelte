<script lang="ts">
  // One section of a template: the values that have to be there.
  import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, Plus, Trash2 } from '@lucide/svelte'
  import type { CfgField, TemplateSection } from '../api'
  import FieldForm from '../settings/FieldForm.svelte'
  import type { Values } from '../settings/values'
  import { entrySummary, entryTitle, guessKey, shared } from './templates'

  let { section = $bindable(), onRemove }: { section: TemplateSection; onRemove: () => void } = $props()

  let open = $state(-1)
  const known = $derived(shared(section).slice(0, 12))

  // Here a field stands by itself: what it depends on on the device, and in which group, does not matter.
  const chosen = (v: Values): CfgField[] =>
    section.fields.filter((f) => f.key in v).map((f) => ({ ...f, depends: undefined, group: undefined, required: false }))
  const rest = (v: Values) => section.fields.filter((f) => !(f.key in v))

  function add(v: Values, key: string) {
    const f = section.fields.find((x) => x.key === key)
    if (f) v[key] = f.default ?? (f.input === 'switch' ? (f.boolAsString || f.type !== 'boolean' ? '1' : true) : f.array ? [] : '')
  }

  function addEntry() {
    const e: Values = {}
    for (const k of section.key?.length ? section.key : section.fields.slice(0, 1).map((f) => f.key)) e[k] = ''
    section.entries = [...(section.entries ?? []), e]
    open = section.entries.length - 1
  }

  function removeEntry(i: number) {
    section.entries = section.entries?.filter((_, n) => n !== i)
    if (open === i) open = -1
    else if (open > i) open--
  }

  function move(i: number, by: number) {
    const l = [...(section.entries ?? [])]
    ;[l[i], l[i + by]] = [l[i + by], l[i]]
    section.entries = l
    if (open === i) open = i + by
    else if (open === i + by) open = i
  }

  function toggleKey(key: string, on: boolean) {
    section.key = on ? [...(section.key ?? []), key] : (section.key ?? []).filter((k) => k !== key)
  }
</script>

{#snippet adder(v: Values)}
  {#if rest(v).length}
    <select
      class="adder"
      aria-label="Add a setting"
      value=""
      onchange={(e) => {
        add(v, e.currentTarget.value)
        e.currentTarget.value = ''
      }}
    >
      <option value="">Add a setting</option>
      {#each rest(v) as f (f.key)}<option value={f.key}>{f.group ? `${f.group}: ` : ''}{f.label}</option>{/each}
    </select>
  {/if}
{/snippet}

<section class="card">
  <header>
    <div>
      <p class="crumbs">{section.menu.join(' · ')}</p>
      <h2>{section.title}</h2>
    </div>
    <button type="button" class="quiet" onclick={onRemove}><Trash2 size={16} strokeWidth={1.5} />Take out</button>
  </header>

  {#if section.kind === 'single' && section.values}
    {@const v = section.values}
    <FieldForm fields={chosen(v)} bind:values={section.values} onRemove={(k) => delete v[k]} />
    {@render adder(v)}
  {:else if section.entries}
    <ul>
      {#each section.entries as e, i (i)}
        <li>
          <div class="head">
            <button type="button" class="quiet title" aria-expanded={open === i} onclick={() => (open = open === i ? -1 : i)}>
              {#if open === i}<ChevronDown size={16} strokeWidth={1.5} />{:else}<ChevronRight size={16} strokeWidth={1.5} />{/if}
              <span class="names">
                <b>{entryTitle(section, e, i)}</b>
                {#if open !== i}<small>{entrySummary(section.fields, e)}</small>{/if}
              </span>
            </button>
            {#if section.ordered && section.entries.length > 1}
              <button type="button" class="quiet icon" disabled={i === 0} aria-label="Move up" onclick={() => move(i, -1)}><ArrowUp size={16} strokeWidth={1.5} /></button>
              <button type="button" class="quiet icon" disabled={i === section.entries.length - 1} aria-label="Move down" onclick={() => move(i, 1)}><ArrowDown size={16} strokeWidth={1.5} /></button>
            {/if}
            <button type="button" class="quiet icon" aria-label="Take out {entryTitle(section, e, i)}" onclick={() => removeEntry(i)}><Trash2 size={16} strokeWidth={1.5} /></button>
          </div>
          {#if open === i}
            <div class="editor">
              <FieldForm fields={chosen(e)} bind:values={section.entries[i]} onRemove={(k) => delete e[k]} />
              {@render adder(e)}
            </div>
          {/if}
        </li>
      {:else}
        <li class="muted none">No entries: the list has to be empty</li>
      {/each}
    </ul>
    <button type="button" onclick={addEntry}><Plus size={16} strokeWidth={1.5} />Add an entry</button>

    <div class="rules">
      {#if known.length}
        <fieldset>
          <legend>An entry on a device is the same one when it has the same</legend>
          <div class="keys">
            {#each known as f (f.key)}
              <label><input type="checkbox" checked={!!section.key?.includes(f.key)} onchange={(ev) => toggleKey(f.key, ev.currentTarget.checked)} />{f.label}</label>
            {/each}
          </div>
          <small>
            {section.key?.length
              ? 'When something else differs in it, the entry is changed.'
              : 'Nothing is chosen, so all its values have to be the same: an entry that differs is taken for another one.'}
          </small>
          {#if !section.key?.length && guessKey(section.entries).length === 0 && section.entries.length > 1}<small>Tip: give the entries a comment to know them by.</small>{/if}
        </fieldset>
      {/if}
      {#if section.entries.length > 1}
        <label class="check"><input type="checkbox" bind:checked={section.ordered} /><span>Their order matters</span></label>
      {/if}
      <label class="check">
        <input type="checkbox" bind:checked={section.only} />
        <span>No other entries<small>Any other one on a device is a difference, and is deleted when the device is brought to the template</small></span>
      </label>
    </div>
  {/if}
</section>

<style>
  header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 12px;
  }
  .crumbs {
    color: var(--text-3);
    font-size: 13px;
  }
  h2 {
    font-size: 15px;
    font-weight: 500;
  }
  .adder {
    height: 36px;
    margin-top: 8px;
    max-width: 100%;
    color: var(--text-2);
  }
  ul {
    list-style: none;
    margin: 0 0 12px;
    padding: 0;
  }
  li {
    border-top: 1px solid var(--border);
  }
  li:first-child {
    border-top: none;
  }
  .none {
    padding: 8px 0;
  }
  .head {
    display: flex;
    align-items: center;
  }
  .title {
    flex: 1;
    min-width: 0;
    height: auto;
    min-height: 44px;
    padding: 8px 8px 8px 0;
    text-align: left;
    white-space: normal;
    color: var(--text);
  }
  .title:hover:not(:disabled) {
    background: transparent;
  }
  .title > :global(svg) {
    flex: none;
  }
  .names {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .names b {
    display: block;
    font-weight: 500;
  }
  small {
    display: block;
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .icon {
    width: 32px;
    padding: 0;
    justify-content: center;
  }
  .editor {
    padding: 4px 16px 16px;
    margin-bottom: 8px;
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    background: var(--bg);
  }
  .rules {
    display: flex;
    flex-direction: column;
    gap: 12px;
    margin-top: 20px;
    padding-top: 16px;
    border-top: 1px solid var(--border);
  }
  fieldset {
    margin: 0;
    padding: 0;
    border: none;
    min-width: 0;
  }
  legend {
    padding: 0 0 8px;
  }
  .keys {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;
    margin-bottom: 8px;
  }
  .keys label,
  .check {
    display: inline-flex;
    align-items: flex-start;
    gap: 8px;
  }
  .keys input,
  .check input {
    flex: none;
    width: 16px;
    height: 16px;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
</style>
