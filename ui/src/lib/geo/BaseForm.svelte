<script lang="ts">
  // Where the map under the sites comes from.
  import { onMount } from 'svelte'
  import { api, type MapBase, type MapSettings } from '../api'

  let { settings, onSaved, onClose }: { settings: MapSettings; onSaved: (b: MapBase) => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  // Copied once when the dialog opens.
  // svelte-ignore state_referenced_locally
  let source = $state(settings.source)
  // svelte-ignore state_referenced_locally
  let contact = $state(settings.contact ?? '')
  // svelte-ignore state_referenced_locally
  let url = $state(settings.url ?? '')
  // svelte-ignore state_referenced_locally
  let by = $state(settings.source === 'own' ? (settings.by ?? '') : '© OpenStreetMap contributors')
  // svelte-ignore state_referenced_locally
  let maxZoom = $state(settings.maxZoom || 19)
  let busy = $state(false)
  let error = $state('')

  onMount(() => dialog.showModal())

  const CHOICES = [
    { id: '', name: 'No map', text: 'Only the points and the lines between them. Nothing is loaded from outside.' },
    {
      id: 'osm',
      name: 'OpenStreetMap',
      text: 'Streets and buildings of the whole world. NetToolBox loads the pieces somebody looks at, so openstreetmap.org learns the address of this server and which places are looked at, and not who looks.',
    },
    { id: 'own', name: 'Another map server', text: 'One of your own, or of a provider you have a contract with.' },
  ] as const

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      const b: MapSettings = { source }
      if (source === 'osm') b.contact = contact
      if (source === 'own') Object.assign(b, { url, by, maxZoom })
      onSaved(await api.saveMapBase(b))
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="base-title">
  <form onsubmit={submit}>
    <h2 id="base-title">Map under the sites</h2>
    <div class="body">
      <div class="choices" role="radiogroup" aria-labelledby="base-title">
        {#each CHOICES as c (c.id)}
          <label class="check">
            <input type="radio" name="source" value={c.id} bind:group={source} />
            <span class="text">{c.name}<small>{c.text}</small></span>
          </label>
        {/each}
      </div>
      {#if source === 'osm'}
        <label class="field">
          <span>Whom they can turn to</span>
          <input bind:value={contact} required maxlength="200" placeholder="noc@example.com" spellcheck="false" />
          <small>An e-mail address or a web page of yours. OpenStreetMap asks for it, and it is sent to them with every request.</small>
        </label>
      {:else if source === 'own'}
        <label class="field">
          <span>Address</span>
          <input bind:value={url} required maxlength="1000" placeholder={'https://maps.example.com/{z}/{x}/{y}.png'} spellcheck="false" />
          <small>Pictures of 256 × 256 points: PNG, JPEG or WebP. A key may stand in the address; only administrators see it.</small>
        </label>
        <label class="field"><span>Authors, shown on the map</span><input bind:value={by} maxlength="200" /></label>
        <label class="field narrow"><span>Nearest zoom it has</span><input type="number" min="1" max="22" bind:value={maxZoom} required /></label>
      {/if}
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy}>Save</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  .choices {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .narrow {
    max-width: 180px;
  }
</style>
