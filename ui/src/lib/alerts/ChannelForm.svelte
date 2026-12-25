<script lang="ts">
  // Add or edit a channel. The fields come from the backend, like those of a device.
  import { onMount } from 'svelte'
  import { api, type Channel, type ChannelInput, type ChannelType } from '../api'
  import TagInput from '../fleet/TagInput.svelte'

  let {
    types,
    channel = null,
    sites,
    tags: known,
    onSaved,
    onClose,
  }: { types: ChannelType[]; channel?: Channel | null; sites: string[]; tags: string[]; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  // The channel is copied once; it does not change while the dialog is open.
  // svelte-ignore state_referenced_locally
  const c = channel
  // svelte-ignore state_referenced_locally
  let typeId = $state(c?.type ?? types[0].id)
  let name = $state(c?.name ?? '')
  let recovery = $state(c?.recovery ?? true)
  let faults = $state(c?.faults ? 'faults' : 'all')
  let onlySites = $state<string[]>([...(c?.sites ?? [])])
  let tags = $state<string[]>([...(c?.tags ?? [])])
  let config = $state<Record<string, string>>({ ...(c?.config ?? {}) })
  let secrets = $state<Record<string, string>>({})
  let busy = $state<'' | 'test' | 'save'>('')
  let error = $state('')
  let ok = $state('')

  const type = $derived(types.find((t) => t.id === typeId)!)
  // Sites the channel is set to stay in the list when no device is there any more.
  const offered = $derived([...new Set([...sites, ...(c?.sites ?? [])])])

  onMount(() => dialog.showModal())

  function input(): ChannelInput {
    const conf: Record<string, string> = {}
    const sec: Record<string, string> = {}
    for (const f of type.fields) {
      if (!f.secret) conf[f.key] = config[f.key] ?? String(f.default ?? '')
      else if (secrets[f.key]) sec[f.key] = secrets[f.key]
    }
    return {
      id: c?.id,
      type: typeId,
      name,
      on: c?.on ?? true,
      recovery,
      faults: faults === 'faults',
      sites: [...onlySites],
      tags: [...tags],
      config: conf,
      secrets: sec,
    }
  }

  async function run(what: 'test' | 'save') {
    busy = what
    error = ok = ''
    try {
      if (what === 'test') {
        await api.testChannel(input())
        ok = 'Sent. Check that it arrived.'
      } else {
        await api.saveChannel(input())
        onSaved()
        dialog.close()
      }
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = ''
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="channel-title">
  <form
    onsubmit={(e) => {
      e.preventDefault()
      run('save')
    }}
  >
    <h2 id="channel-title">{c ? `Edit ${c.name}` : 'Add channel'}</h2>
    <div class="body">
      {#if !c}
        <label class="field">
          <span>Type</span>
          <select bind:value={typeId}>{#each types as t (t.id)}<option value={t.id}>{t.name}</option>{/each}</select>
        </label>
      {/if}
      <label class="field"><span>Name</span><input bind:value={name} placeholder={type.name} /></label>
      {#if type.help}<p class="muted">{type.help}</p>{/if}
      <div class="grid">
        {#each type.fields as f (typeId + f.key)}
          <label class="field">
            <span>{f.label}</span>
            {#if f.secret}
              <input
                type="password"
                bind:value={secrets[f.key]}
                autocomplete="new-password"
                placeholder={c?.secretsSet.includes(f.key) ? 'Saved; leave empty to keep' : f.required ? '' : 'Optional'}
              />
            {:else if f.options}
              <select value={config[f.key] ?? f.default} onchange={(e) => (config[f.key] = e.currentTarget.value)}>
                {#each f.options as o (o)}<option value={o}>{o}</option>{/each}
              </select>
            {:else}
              <input value={config[f.key] ?? f.default ?? ''} oninput={(e) => (config[f.key] = e.currentTarget.value)} spellcheck="false" />
            {/if}
            {#if f.help}<small>{f.help}</small>{/if}
          </label>
        {/each}
      </div>

      <label class="field">
        <span>What to send</span>
        <select bind:value={faults}>
          <option value="all">Every alert</option>
          <option value="faults">Only devices that do not answer</option>
        </select>
      </label>
      {#if offered.length}
        <fieldset>
          <legend>Only these sites</legend>
          <div class="sites">
            {#each offered as s (s)}
              <label class="check">
                <input
                  type="checkbox"
                  checked={onlySites.includes(s)}
                  onchange={(e) => (onlySites = e.currentTarget.checked ? [...onlySites, s] : onlySites.filter((x) => x !== s))}
                />
                {s}
              </label>
            {/each}
          </div>
          {#if !onlySites.length}<small>None chosen: all sites</small>{/if}
        </fieldset>
      {/if}
      <div class="field">
        <label for="channel-tags">Only devices with one of these tags</label>
        <TagInput id="channel-tags" bind:tags {known} placeholder="All devices" />
      </div>
      <label class="check"><input type="checkbox" bind:checked={recovery} />Also tell when it is over</label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      {#if ok}<p role="status">{ok}</p>{/if}
      <footer>
        <button type="button" onclick={() => run('test')} disabled={!!busy}>{busy === 'test' ? 'Sending' : 'Send test'}</button>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={!!busy}>{busy === 'save' ? 'Saving' : c ? 'Save' : 'Add channel'}</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 16px 12px;
    align-items: start;
  }
  fieldset {
    margin: 0;
    padding: 0;
    border: none;
  }
  legend {
    padding: 0 0 6px;
    font-weight: 500;
  }
  .sites {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;
    max-height: 120px;
    overflow: auto;
  }
</style>
