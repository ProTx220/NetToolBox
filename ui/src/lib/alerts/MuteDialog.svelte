<script lang="ts">
  // Keeps the channels quiet for a while: maintenance, a site known to be without power.
  import { onMount } from 'svelte'
  import { api, type Device } from '../api'
  import { compare, sitesOf } from '../fleet/fleet.svelte'
  import { me } from '../me.svelte'

  let { devices, onSaved, onClose }: { devices: Device[]; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  const sites = $derived(sitesOf(devices))
  const sorted = $derived([...devices].sort((a, b) => compare(a.name, b.name)))
  let scope = $state<'all' | 'site' | 'device'>(me.limited ? 'site' : 'all')
  let site = $state('')
  let deviceId = $state('')
  let length = $state('1')
  let custom = $state('')
  let note = $state('')
  let busy = $state(false)
  let error = $state('')

  const HOUR = 3600_000
  function until(): Date {
    if (length === 'custom') return new Date(custom)
    if (length === 'morning') {
      const d = new Date()
      if (d.getHours() >= 8) d.setDate(d.getDate() + 1)
      d.setHours(8, 0, 0, 0)
      return d
    }
    return new Date(Date.now() + Number(length) * HOUR)
  }
  const ready = $derived(
    (scope === 'all' || (scope === 'site' ? !!site : !!deviceId)) && (length !== 'custom' || !Number.isNaN(Date.parse(custom))),
  )

  onMount(() => dialog.showModal())

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      await api.addMute({ scope, site, deviceId, until: until().toISOString(), note })
      onSaved()
      dialog.close()
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="mute-title">
  <form onsubmit={save}>
    <h2 id="mute-title">Mute alerts</h2>
    <div class="body">
      <p class="muted">Alerts are still written down. One that is open when the mute ends is sent then.</p>
      <label class="field">
        <span>What</span>
        <select bind:value={scope}>
          {#if !me.limited}<option value="all">Everything</option>{/if}
          {#if sites.length}<option value="site">One site</option>{/if}
          {#if devices.length}<option value="device">One device</option>{/if}
        </select>
      </label>
      {#if scope === 'site'}
        <label class="field">
          <span>Site</span>
          <select bind:value={site}>{#each sites as s (s)}<option value={s}>{s}</option>{/each}</select>
        </label>
      {:else if scope === 'device'}
        <label class="field">
          <span>Device</span>
          <select bind:value={deviceId}>
            {#each sorted as d (d.id)}<option value={d.id}>{d.name}{d.site ? ` (${d.site})` : ''}</option>{/each}
          </select>
        </label>
      {/if}
      <label class="field">
        <span>For how long</span>
        <select bind:value={length}>
          <option value="1">1 hour</option>
          <option value="4">4 hours</option>
          <option value="morning">Until 8 in the morning</option>
          <option value="24">A day</option>
          <option value="168">A week</option>
          <option value="custom">Until a set time</option>
        </select>
      </label>
      {#if length === 'custom'}
        <label class="field"><span>Until</span><input type="datetime-local" bind:value={custom} /></label>
      {/if}
      <label class="field"><span>Note</span><input bind:value={note} placeholder="Optional, for others to see why" /></label>
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !ready}>Mute</button>
      </footer>
    </div>
  </form>
</dialog>
