<script lang="ts">
  // One section of a settings page. A nested section (path with {params}) first asks which parent
  // entry it belongs to: /modbus/client/tcp/{id}/requests/config works on one Modbus client.
  import { api, type CfgSection } from '../api'
  import ActionSection from './ActionSection.svelte'
  import CollectionSection from './CollectionSection.svelte'
  import SingleSection from './SingleSection.svelte'
  import StatusSection from './StatusSection.svelte'
  import { fillParams, type Values } from './values'

  let { deviceId, section }: { deviceId: string; section: CfgSection } = $props()

  const params = $derived(section.params ?? [])
  let choices = $state<Record<string, { value: string; label: string }[]>>({})
  let bound = $state<Record<string, string>>({})
  let paramError = $state('')

  const ready = $derived(params.every((p) => bound[p.name]))
  const path = $derived(fillParams(section.path, bound))

  $effect(() => {
    for (const p of params) {
      api
        .settingsRead(deviceId, p.source)
        .then((d) => {
          const list = (Array.isArray(d) ? d : []) as Values[]
          choices[p.name] = list.map((e) => ({
            value: String(e[p.field] ?? e.id ?? ''),
            label: String(e.name ?? e[p.field] ?? e.id ?? ''),
          }))
          if (!bound[p.name] && choices[p.name].length) bound[p.name] = choices[p.name][0].value
        })
        .catch((e) => (paramError = (e as Error).message))
    }
  })
</script>

{#if params.length}
  <div class="picker">
    {#each params as p (p.name)}
      <label>
        <span>{p.label}</span>
        <select bind:value={bound[p.name]}>
          {#each choices[p.name] ?? [] as c (c.value)}<option value={c.value}>{c.label}</option>{/each}
        </select>
      </label>
      {#if choices[p.name] && choices[p.name].length === 0}
        <p class="muted small">Create one first: this section belongs to an entry of {p.source}</p>
      {/if}
    {/each}
    {#if paramError}<p class="bad small">{paramError}</p>{/if}
  </div>
{/if}

{#if ready}
  {#key path}
    {#if section.kind === 'collection'}
      <CollectionSection {deviceId} {section} {path} {bound} />
    {:else if section.kind === 'single'}
      <SingleSection {deviceId} {section} {path} />
    {:else if section.kind === 'status'}
      <StatusSection {deviceId} {section} {path} />
    {:else if section.kind === 'action'}
      <ActionSection {deviceId} {section} {path} />
    {/if}
  {/key}
{/if}

<style>
  .picker {
    display: flex;
    gap: 16px;
    align-items: end;
    flex-wrap: wrap;
    margin-bottom: -8px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    color: var(--text-2);
    font-size: 13px;
  }
  select {
    font: inherit;
    font-size: 14px;
    color: var(--text);
    height: 36px;
    padding: 0 8px;
    min-width: 200px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
  }
  .small {
    font-size: 13px;
  }
  .bad {
    color: var(--negative);
  }
</style>
