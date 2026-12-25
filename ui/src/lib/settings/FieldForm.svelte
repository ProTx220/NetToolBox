<script lang="ts">
  // A form generated from the device's field list: inputs, selects, switches, multi-selects,
  // groups, "depends" visibility and per-field errors.
  import type { CfgField } from '../api'
  import { X } from '@lucide/svelte'
  import FilePick from '../FilePick.svelte'
  import { isOn, switchValue, visible, type Files, type Values } from './values'

  let {
    fields,
    values = $bindable(),
    files = $bindable({}),
    errors = {},
    disabled = false,
    onRemove,
  }: { fields: CfgField[]; values: Values; files?: Files; errors?: Record<string, string>; disabled?: boolean
    onRemove?: (key: string) => void // the form is a choice of fields: one can be left out
  } = $props()

  const keys = $derived(new Set(fields.map((f) => f.key)))
  const shown = $derived(fields.filter((f) => visible(f, values, keys) && !(f.readOnly && f.key === 'id')))

  // Fields grouped as the device groups them, in order of first appearance.
  const groups = $derived.by(() => {
    const out: { name: string; fields: CfgField[] }[] = []
    for (const f of shown) {
      const name = f.group ?? ''
      let g = out.find((x) => x.name === name)
      if (!g) out.push((g = { name, fields: [] }))
      g.fields.push(f)
    }
    return out
  })

  function text(f: CfgField): string {
    const v = values[f.key]
    if (v === undefined || v === null) return ''
    if (Array.isArray(v)) return v.join(', ')
    if (typeof v === 'object') return JSON.stringify(v)
    return String(v)
  }

  function setText(f: CfgField, t: string) {
    if (f.array) values[f.key] = t.split(',').map((x) => x.trim()).filter(Boolean)
    else if ((f.type === 'integer' || f.type === 'number') && t.trim() !== '' && !Number.isNaN(Number(t))) values[f.key] = Number(t)
    else if (f.type === 'object') {
      try {
        values[f.key] = JSON.parse(t)
      } catch {
        values[f.key] = t
      }
    } else values[f.key] = t
  }

  function toggleMulti(f: CfgField, value: string, on: boolean) {
    const cur = Array.isArray(values[f.key]) ? (values[f.key] as unknown[]).map(String) : []
    values[f.key] = on ? [...cur, value] : cur.filter((x) => x !== value)
  }

  // A select keeps a value the device has even when it is not in the option list.
  function selectOptions(f: CfgField) {
    const opts = f.options ?? []
    const v = values[f.key]
    if (v !== undefined && v !== null && v !== '' && !opts.some((o) => o.value === String(v)))
      return [{ value: String(v), label: String(v) }, ...opts]
    return opts
  }
</script>

<div class="form">
  {#each groups as g (g.name)}
    {#if g.name}<p class="group">{g.name}</p>{/if}
    {#each g.fields as f (f.key)}
      {@const id = `f-${f.key}`}
      {@const err = errors[f.key]}
      <div class="row" class:invalid={!!err} class:choice={!!onRemove}>
        {#if f.input === 'switch'}
          <span class="label">{f.label}</span>
          <div class="control">
            <label class="switch">
              <input
                type="checkbox"
                {id}
                checked={isOn(values[f.key])}
                disabled={disabled || f.readOnly}
                onchange={(e) => (values[f.key] = switchValue(f, e.currentTarget.checked))}
              />
              <span class="track" aria-hidden="true"></span>
              <span class="sr">{f.label}</span>
            </label>
            {#if f.help}<small>{f.help}</small>{/if}
            {#if err}<small class="err">{err}</small>{/if}
          </div>
        {:else}
          <label class="label" for={id}>{f.label}{#if f.required}<span class="req" aria-label="required"> *</span>{/if}</label>
          <div class="control">
            {#if f.input === 'select'}
              <select {id} value={String(values[f.key] ?? '')} disabled={disabled || f.readOnly}
                onchange={(e) => (values[f.key] = f.array ? [e.currentTarget.value] : e.currentTarget.value)}>
                {#if !f.required || values[f.key] === undefined || values[f.key] === null || values[f.key] === ''}
                  <option value="">—</option>
                {/if}
                {#each selectOptions(f) as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
              </select>
            {:else if f.input === 'multiselect'}
              <div class="multi" role="group" aria-labelledby={id}>
                {#each f.options ?? [] as o (o.value)}
                  <label class="opt">
                    <input type="checkbox" disabled={disabled || f.readOnly}
                      checked={Array.isArray(values[f.key]) && (values[f.key] as unknown[]).map(String).includes(o.value)}
                      onchange={(e) => toggleMulti(f, o.value, e.currentTarget.checked)} />
                    {o.label}
                  </label>
                {:else}
                  <input {id} value={text(f)} placeholder="Values, separated by commas" disabled={disabled || f.readOnly}
                    oninput={(e) => setText(f, e.currentTarget.value)} />
                {/each}
              </div>
            {:else if f.input === 'file'}
              {#if text(f)}<p class="mono current" title={text(f)}>{text(f)}</p>{/if}
              {#if f.upload}
                <FilePick {id} bind:file={() => files[f.key] ?? null, (v) => (files[f.key] = v)} {disabled}
                  label={text(f) ? 'Replace file' : 'Choose file'} />
              {:else}
                <p class="muted small">This file can only be set on the device's own web page</p>
              {/if}
            {:else if f.type === 'object'}
              <textarea {id} rows="3" spellcheck="false" disabled={disabled || f.readOnly}
                oninput={(e) => setText(f, e.currentTarget.value)}>{text(f)}</textarea>
            {:else}
              <input
                {id}
                type={f.secret ? 'password' : f.type === 'integer' || f.type === 'number' ? 'text' : 'text'}
                inputmode={f.type === 'integer' || f.type === 'number' ? 'numeric' : undefined}
                value={text(f)}
                disabled={disabled || f.readOnly}
                spellcheck="false"
                autocomplete={f.secret ? 'new-password' : 'off'}
                placeholder={f.array ? 'Values, separated by commas' : ''}
                list={!f.array && f.options?.length ? `${id}-list` : undefined}
                oninput={(e) => setText(f, e.currentTarget.value)}
              />
              {#if !f.array && f.options?.length}
                <datalist id={`${id}-list`}>
                  {#each f.options as o (o.value)}<option value={o.value}>{o.label === o.value ? '' : o.label}</option>{/each}
                </datalist>
              {/if}
            {/if}
            {#if f.help}<small>{f.help}</small>{/if}
            {#if err}<small class="err" role="alert">{err}</small>{/if}
          </div>
        {/if}
        {#if onRemove}
          <button type="button" class="quiet out" aria-label="Leave out {f.label}" title="Leave out" onclick={() => onRemove(f.key)}>
            <X size={16} strokeWidth={1.5} />
          </button>
        {/if}
      </div>
    {/each}
  {:else}
    <p class="muted">No settings to change here</p>
  {/each}
</div>

<style>
  .form {
    display: flex;
    flex-direction: column;
  }
  .group {
    font-size: 13px;
    color: var(--text-3);
    margin: 24px 0 8px;
  }
  .group:first-child {
    margin-top: 0;
  }
  .row {
    display: grid;
    grid-template-columns: minmax(160px, 240px) minmax(0, 1fr);
    gap: 16px;
    padding: 10px 0;
    border-top: 1px solid var(--border);
    align-items: start;
  }
  .choice {
    grid-template-columns: minmax(160px, 240px) minmax(0, 1fr) 32px;
  }
  .out {
    width: 32px;
    padding: 0;
    margin-top: 2px;
    justify-content: center;
  }
  .row:first-child,
  .group + .row {
    border-top: none;
  }
  .label {
    padding-top: 8px;
    color: var(--text-2);
  }
  .req {
    color: var(--text-3);
  }
  .control {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
    max-width: 520px;
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .err {
    color: var(--negative);
  }
  .invalid input,
  .invalid select {
    border-color: var(--negative);
  }
  select,
  textarea {
    font: inherit;
    color: var(--text);
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
  }
  select {
    height: 36px;
    padding: 0 8px;
  }
  textarea {
    padding: 8px 12px;
    font-family: var(--mono);
    font-size: 13px;
  }
  input:disabled,
  select:disabled,
  textarea:disabled {
    opacity: 0.6;
  }
  .multi {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
    padding: 6px 0;
  }
  .opt {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .opt input,
  .multi input[type='checkbox'] {
    width: 16px;
    height: 16px;
    accent-color: var(--accent);
  }
  .current {
    padding-top: 8px;
    color: var(--text-2);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .multi input:not([type='checkbox']) {
    flex: 1;
  }
  .small {
    font-size: 13px;
    padding-top: 8px;
  }
  /* Switch: a small track, the accent when on. */
  .switch {
    position: relative;
    display: inline-flex;
    width: 36px;
    height: 20px;
    margin-top: 8px;
  }
  .switch input {
    position: absolute;
    inset: 0;
    opacity: 0;
    margin: 0;
    cursor: pointer;
  }
  .track {
    width: 36px;
    height: 20px;
    border-radius: 10px;
    background: var(--raised);
    border: 1px solid var(--border-strong);
    position: relative;
    transition: background-color var(--fast) var(--ease);
  }
  .track::after {
    content: '';
    position: absolute;
    top: 2px;
    left: 2px;
    width: 14px;
    height: 14px;
    border-radius: 50%;
    background: var(--text-2);
    transition: transform var(--fast) var(--ease), background-color var(--fast) var(--ease);
  }
  .switch input:checked + .track {
    background: var(--accent);
    border-color: transparent;
  }
  .switch input:checked + .track::after {
    transform: translateX(16px);
    background: var(--accent-ink);
  }
  .switch input:focus-visible + .track {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .switch input:disabled + .track {
    opacity: 0.5;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
  @media (max-width: 720px) {
    .row {
      grid-template-columns: 1fr;
      gap: 6px;
    }
    .choice {
      grid-template-columns: minmax(0, 1fr) 32px;
    }
    .choice .label {
      grid-column: 1 / -1;
    }
    .label {
      padding-top: 0;
    }
  }
</style>
