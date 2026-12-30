<script lang="ts">
  // The administrator's fields: making, changing, ordering and removing them.
  import { ArrowDown, ArrowUp, Plus } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import { api, type DeviceField } from '../api'
  import Confirm from '../Confirm.svelte'
  import FieldForm from './FieldForm.svelte'
  import { KIND, own } from './own.svelte'

  let { reload }: { reload: () => Promise<void> } = $props() // the devices, whose values change with a field

  let form = $state<{ field: DeviceField | null } | null>(null)
  let removing = $state<DeviceField | null>(null)
  let busy = $state(false)
  let error = $state('')

  const count = (n: number) => (n === 0 ? 'No device' : n === 1 ? '1 device' : `${n} devices`)

  async function load() {
    try {
      await own.load()
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(load)

  async function move(i: number, by: number) {
    const ids = own.list.map((f) => f.id)
    ;[ids[i], ids[i + by]] = [ids[i + by], ids[i]]
    busy = true
    try {
      await api.orderFields(ids)
      await load()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }
</script>

<div class="toolbar">
  <p class="muted">What a device cannot tell itself: a contract, a phone number, a warranty</p>
  <span class="spacer"></span>
  <button onclick={() => (form = { field: null })}><Plus size={16} strokeWidth={1.5} />Add field</button>
</div>
{#if error}<p class="bad" role="alert">{error}</p>{/if}

<div class="card list">
  {#if !own.list.length}
    <p class="muted none">No fields yet. A field shows up in the form of every device, on its page, in the search and in the CSV table.</p>
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Name</th><th>Kind</th><th>Filled in on</th><th>In the list</th><th aria-label="Actions"></th></tr></thead>
        <tbody>
          {#each own.list as f, i (f.id)}
            <tr>
              <td><button class="name" onclick={() => (form = { field: f })}>{f.name}</button></td>
              <td class="kind" title={f.options?.join(', ')}>{KIND[f.type]}{#if f.options}<span class="muted">: {f.options.join(', ')}</span>{/if}</td>
              <td>{count(f.used)}</td>
              <td>{f.column ? 'Column' : '—'}</td>
              <td class="end">
                <button class="quiet icon" onclick={() => move(i, -1)} disabled={busy || i === 0} aria-label="Move {f.name} up"><ArrowUp size={16} strokeWidth={1.5} /></button>
                <button class="quiet icon" onclick={() => move(i, 1)} disabled={busy || i === own.list.length - 1} aria-label="Move {f.name} down"><ArrowDown size={16} strokeWidth={1.5} /></button>
                <button class="quiet" onclick={() => (removing = f)} aria-label="Remove {f.name}">Remove</button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if form}
  <FieldForm
    field={form.field}
    onSaved={async () => {
      await load()
      await reload()
    }}
    onClose={() => (form = null)}
  />
{/if}
{#if removing}
  {@const f = removing}
  <Confirm
    title="Remove {f.name}?"
    text={`${f.used ? `The values on ${count(f.used)} are deleted with it and cannot be brought back. ` : ''}Commands and templates with {{${f.name}}} stop working.`}
    action="Remove"
    danger
    onConfirm={async () => {
      await api.deleteField(f.id)
      await load()
      await reload()
    }}
    onClose={() => (removing = null)}
  />
{/if}

<style>
  .list {
    padding: 8px;
  }
  .data td {
    height: 48px;
  }
  .name {
    all: unset;
    cursor: pointer;
    font-weight: 500;
  }
  .name:hover {
    text-decoration: underline;
  }
  .name:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .data .kind {
    max-width: 320px;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .end {
    text-align: end;
    white-space: nowrap;
  }
  .icon {
    width: 36px;
    padding: 0;
    justify-content: center;
  }
  .end button {
    vertical-align: middle;
  }
  .none {
    padding: 16px 12px;
  }
  .bad {
    color: var(--negative);
  }
</style>
