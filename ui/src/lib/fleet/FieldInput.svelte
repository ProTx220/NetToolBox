<script lang="ts">
  // The value of one of the administrator's fields.
  import type { DeviceField } from '../api'

  let { field, value = $bindable(''), id = undefined }: { field: DeviceField; value: string; id?: string } = $props()
</script>

{#if field.type === 'choice'}
  <select {id} bind:value>
    <option value="">Not set</option>
    {#each field.options ?? [] as o (o)}<option value={o}>{o}</option>{/each}
  </select>
{:else if field.type === 'yes'}
  <select {id} bind:value>
    <option value="">Not set</option>
    <option value="yes">Yes</option>
    <option value="no">No</option>
  </select>
{:else if field.type === 'date'}
  <input {id} type="date" bind:value />
{:else}
  <input
    {id}
    type={field.type === 'link' ? 'url' : 'text'}
    inputmode={field.type === 'number' ? 'decimal' : undefined}
    bind:value
    maxlength="500"
    placeholder={field.type === 'link' ? 'https://' : ''}
  />
{/if}

<style>
  input,
  select {
    width: 100%;
    height: 36px;
  }
</style>
