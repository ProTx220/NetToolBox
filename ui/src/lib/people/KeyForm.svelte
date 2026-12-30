<script lang="ts">
  // Making an API key. It is shown once, here, right after it is made.
  import { Copy } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import { api, type Device, type KeyRole } from '../api'
  import { sitesOf } from '../fleet/fleet.svelte'
  import { keyRoles } from './people'
  import SitePick from './SitePick.svelte'

  let { devices, onSaved, onClose }: { devices: Device[]; onSaved: (text: string) => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  let field = $state<HTMLInputElement>()
  let name = $state('')
  let role = $state<KeyRole>('metrics')
  let limited = $state(false)
  let sites = $state<string[]>([])
  let days = $state(365)
  let secret = $state('')
  let busy = $state(false)
  let copied = $state(false)
  let error = $state('')

  const known = $derived(sitesOf(devices))
  const ready = $derived(!!name.trim() && (!limited || sites.length > 0))

  onMount(() => dialog.showModal())

  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (secret) return dialog.close()
    busy = true
    error = ''
    try {
      const r = await api.addKey({ name: name.trim(), role, limited, sites: limited ? sites : [], days })
      secret = r.secret
      onSaved(`${r.key.name} is added`)
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(secret)
      copied = true
    } catch {
      // Plain http has no clipboard API: the old way works on a field that is selected.
      field?.select()
      copied = document.execCommand('copy')
      if (!copied) error = 'The browser does not allow copying here; the key is selected, copy it by hand'
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="key-title">
  <form onsubmit={save}>
    <h2 id="key-title">{secret ? name.trim() : 'Add an API key'}</h2>
    <div class="body">
      {#if secret}
        <div class="field">
          <label for="key-value">The key</label>
          <div class="key">
            <input id="key-value" bind:this={field} value={secret} readonly spellcheck="false" autocomplete="off" />
            <button type="button" onclick={copy}><Copy size={16} strokeWidth={1.5} />{copied ? 'Copied' : 'Copy'}</button>
          </div>
          <small>Copy it now, it is not shown again.</small>
        </div>
        <p class="muted">A program sends it with every request, in this header:</p>
        <p class="mono">Authorization: Bearer {secret.slice(0, 8)}…</p>
        {#if role === 'metrics'}
          <p class="muted">Prometheus reads <span class="mono">{location.origin}/metrics</span></p>
        {/if}
      {:else}
        <label class="field">
          <span>Name</span>
          <input bind:value={name} maxlength="64" autocomplete="off" spellcheck="false" placeholder="Prometheus" required />
          <small>The program that will use it. The activity log shows this name.</small>
        </label>
        <fieldset>
          <legend>Access</legend>
          {#each keyRoles as r (r.key)}
            <label class="check">
              <input type="radio" name="role" value={r.key} bind:group={role} />
              <span>{r.name}<small>{r.help}</small></span>
            </label>
          {/each}
        </fieldset>
        <SitePick {known} bind:limited bind:sites />
        <label class="field">
          <span>Expires</span>
          <select bind:value={days}>
            <option value={30}>In 30 days</option>
            <option value={90}>In 90 days</option>
            <option value={365}>In a year</option>
            <option value={0}>Never</option>
          </select>
        </label>
      {/if}
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        {#if secret}
          <button class="primary">Done</button>
        {:else}
          <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
          <button class="primary" disabled={busy || !ready}>Add key</button>
        {/if}
      </footer>
    </div>
  </form>
</dialog>

<style>
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  legend {
    padding: 0;
    margin-bottom: 8px;
    font-weight: 500;
  }
  .check small {
    display: block;
  }
  .key {
    display: flex;
    gap: 8px;
  }
  .key input {
    flex: 1;
    min-width: 0;
    font-family: var(--mono);
    font-size: 13px;
  }
  .key button {
    height: 36px;
  }
  .mono {
    overflow-wrap: anywhere;
  }
</style>
