<script lang="ts">
  // A file chooser that looks like the other controls: a button and the name of the chosen file.
  import { X } from '@lucide/svelte'
  import { bytes } from './format'

  let {
    file = $bindable(null),
    label = 'Choose file',
    id,
    accept,
    disabled = false,
  }: { file?: File | null; label?: string; id?: string; accept?: string; disabled?: boolean } = $props()

  let input: HTMLInputElement
</script>

<div class="pick">
  <input
    bind:this={input}
    {id}
    type="file"
    {accept}
    {disabled}
    class="native"
    aria-label={label}
    onchange={(e) => {
      file = e.currentTarget.files?.[0] ?? null
      e.currentTarget.value = '' // choosing the same file again counts as a choice
    }}
  />
  <button type="button" {disabled} tabindex="-1" onclick={() => input.click()}>{label}</button>
  {#if file}
    <span class="name" title={file.name}>{file.name}</span>
    <span class="muted mono">{bytes(file.size)}</span>
    <button type="button" class="quiet clear" {disabled} aria-label="Remove {file.name}" onclick={() => (file = null)}>
      <X size={16} strokeWidth={1.5} />
    </button>
  {/if}
</div>

<style>
  .pick {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    position: relative;
    min-height: 36px;
  }
  .pick > button {
    flex: none;
  }
  .native {
    position: absolute;
    width: 1px;
    height: 1px;
    opacity: 0;
    padding: 0;
    pointer-events: none;
  }
  .native:focus-visible + button {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .mono {
    flex: none;
  }
  .clear {
    width: 32px;
    padding: 0;
    justify-content: center;
  }
</style>
