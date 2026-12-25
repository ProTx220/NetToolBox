<script lang="ts">
  // Turning the second factor on (password, QR code, first code, recovery codes) or off (password).
  import { Copy } from '@lucide/svelte'
  import { onMount, untrack } from 'svelte'
  import { api, type TotpStart } from '../api'

  let { on, onChanged, onClose }: { on: boolean; onChanged: (text: string) => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  let password = $state('')
  let code = $state('')
  let start = $state<TotpStart | null>(null)
  let recovery = $state<string[] | null>(null)
  let busy = $state(false)
  let error = $state('')
  let copied = $state(false)

  // The account changes while the dialog is still open: it stays what it was opened as.
  const turningOff = untrack(() => on)

  onMount(() => dialog.showModal())

  // The dark squares as one path, with the quiet zone of 4 that readers ask for.
  const path = $derived(
    (start?.qr ?? []).map((row, y) => [...row].map((c, x) => (c === '1' ? `M${x + 4} ${y + 4}h1v1h-1z` : '')).join('')).join(''),
  )
  const side = $derived((start?.qr.length ?? 0) + 8)

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      if (turningOff) {
        await api.totpOff(password)
        onChanged('The second factor is off')
        dialog.close()
      } else if (!start) start = await api.totpBegin(password)
      else {
        recovery = (await api.totpConfirm(code)).recovery
        onChanged('The second factor is on')
      }
    } catch (err) {
      error = (err as Error).message
      code = ''
    } finally {
      busy = false
    }
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(recovery!.join('\n'))
      copied = true
    } catch {
      error = 'The browser does not allow copying here; select the codes instead'
    }
  }

  const focus = (el: HTMLElement) => el.focus()
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="sf-title">
  <form onsubmit={submit}>
    <h2 id="sf-title">{turningOff ? 'Turn off the second factor' : recovery ? 'Keep these recovery codes' : 'Turn on the second factor'}</h2>
    <div class="body">
      {#if recovery}
        <p class="muted">Each lets you in once when the phone is not at hand. They are not shown again.</p>
        <ul class="codes">
          {#each recovery as c (c)}<li>{c}</li>{/each}
        </ul>
        <div><button type="button" onclick={copy}><Copy size={16} strokeWidth={1.5} />{copied ? 'Copied' : 'Copy'}</button></div>
      {:else if start}
        <p class="muted">Scan this with an authenticator app, then enter the six digits it shows.</p>
        <svg class="qr" viewBox="0 0 {side} {side}" role="img" aria-label="QR code for the authenticator app" shape-rendering="crispEdges">
          <rect width={side} height={side} fill="#fff" />
          <path d={path} fill="#000" />
        </svg>
        <div class="field">
          <span>Or type this key into the app</span>
          <p class="key">{start.secret.replace(/(.{4})(?=.)/g, '$1 ')}</p>
        </div>
        <label class="field">
          <span>Code</span>
          <input class="mono-in" bind:value={code} inputmode="numeric" autocomplete="one-time-code" use:focus required />
        </label>
      {:else}
        <p class="muted">
          {turningOff
            ? 'Signing in will take the password alone, and the recovery codes stop working.'
            : 'Signing in will take a code from an app on your phone besides the password.'}
        </p>
        <label class="field">
          <span>Your password</span>
          <input type="password" bind:value={password} autocomplete="current-password" use:focus required />
        </label>
      {/if}
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        {#if recovery}
          <button type="button" class="primary" onclick={() => dialog.close()}>I have kept them</button>
        {:else}
          <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
          <button class="primary" disabled={busy || (start ? !code.trim() : !password)}>
            {turningOff ? 'Turn off' : start ? 'Turn on' : 'Continue'}
          </button>
        {/if}
      </footer>
    </div>
  </form>
</dialog>

<style>
  .qr {
    width: 216px;
    height: 216px;
    border-radius: var(--r-control);
    align-self: center;
  }
  .key,
  .codes,
  .mono-in {
    font-family: var(--mono);
    font-size: 13px;
  }
  .key {
    overflow-wrap: anywhere;
  }
  .codes {
    margin: 0;
    padding: 16px;
    list-style: none;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 8px 16px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
  }
</style>
