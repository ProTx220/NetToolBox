<script lang="ts">
  // Notifications in this browser: everybody chooses for themselves.
  import { onMount } from 'svelte'
  import { popups } from './popups.svelte'

  let { onClose }: { onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  let on = $state(popups.set.on)
  let over = $state(popups.set.over)
  let what = $state(popups.set.faults ? 'faults' : 'all')
  let note = $state('')

  onMount(() => {
    popups.look()
    dialog.showModal()
  })

  const WHY = {
    insecure: 'Browsers show notifications only for pages opened over HTTPS. Open NetToolBox by its https:// address; the README says how to turn HTTPS on.',
    never: 'This browser does not show notifications of web pages. Browsers of phones do not; use a channel such as ntfy or Telegram there.',
    blocked: 'Notifications of this page are blocked. Allow them in the site settings of the browser, next to the address.',
    yes: '',
  }
  const why = $derived(WHY[popups.can])

  async function ask(): Promise<boolean> {
    note = ''
    if (await popups.allow()) return true
    if (popups.can === 'yes') note = 'The browser has not allowed it yet. Press the button again and choose Allow.'
    return false
  }
  async function save(e: SubmitEvent) {
    e.preventDefault()
    if (on && !(await ask())) return
    popups.save({ on, over, faults: what === 'faults' })
    dialog.close()
  }
  async function test() {
    if (!(await ask())) return
    popups.test()
    if (popups.can === 'yes') note = 'Sent. If nothing appears, look at the notification settings of the system.'
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="popups-title">
  <form onsubmit={save}>
    <h2 id="popups-title">Notifications in this browser</h2>
    <div class="body">
      <p class="muted">Alerts appear on this computer while a page of NetToolBox is open, also in the background. This choice is only yours, for this browser.</p>
      {#if why}<p class="bad" role="alert">{why}</p>{/if}
      <label class="check"><input type="checkbox" bind:checked={on} disabled={!!why && !on} />Show alerts</label>
      <label class="field">
        <span>What to show</span>
        <select bind:value={what} disabled={!on}>
          <option value="all">Every alert</option>
          <option value="faults">Only devices that do not answer</option>
        </select>
      </label>
      <label class="check"><input type="checkbox" bind:checked={over} disabled={!on} />Also tell when it is over</label>
    </div>
    <div class="foot">
      {#if note}<p class="muted" role="status">{note}</p>{/if}
      <footer>
        <button type="button" disabled={!!why} onclick={test}>Send test</button>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={!!why && on}>Save</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  .bad {
    color: var(--negative);
  }
</style>
