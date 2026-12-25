<script lang="ts">
  // The way in: name and password, then a code when the account asks for one. A new server has no
  // accounts, so it asks for its access token and makes the first administrator. A password someone
  // else has set is changed before anything else.
  import { onMount, untrack } from 'svelte'
  import { api } from './api'
  import Mark from './Mark.svelte'

  let { renew = false, onLoggedIn, onSignOut }: { renew?: boolean; onLoggedIn: () => void; onSignOut?: () => void } = $props()

  type Step = 'wait' | 'login' | 'code' | 'setup' | 'renew'
  let step = $state<Step>(untrack(() => (renew ? 'renew' : 'wait')))
  let token = $state('')
  let name = $state('')
  let password = $state('')
  let next = $state('')
  let again = $state('')
  let code = $state('')
  let error = $state('')
  let busy = $state(false)

  const mismatch = $derived(!!again && again !== next)
  const ready = $derived(
    step === 'login'
      ? !!name.trim() && !!password
      : step === 'code'
        ? !!code.trim()
        : next.length >= 10 && next === again && (step === 'renew' ? !!password : !!token.trim() && !!name.trim()),
  )

  onMount(async () => {
    if (renew) return
    try {
      step = (await api.authState()).setup ? 'setup' : 'login'
    } catch {
      step = 'login'
    }
  })

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      if (step === 'setup') await api.setup(token.trim(), name.trim(), next)
      else if (step === 'renew') await api.changePassword(password, next)
      else {
        const r = await api.login(name.trim(), password, code.trim())
        if (r?.code) {
          step = 'code'
          return
        }
      }
      onLoggedIn()
    } catch (err) {
      error = (err as Error).message
      code = ''
    } finally {
      busy = false
    }
  }

  function back() {
    step = 'login'
    password = code = error = ''
  }

  // The first field of a step takes the cursor as the step appears.
  const focus = (el: HTMLElement) => el.focus()
</script>

<main class="login">
  {#if step !== 'wait'}
    <form onsubmit={submit}>
      <div class="brand">
        <Mark size={28} />
        <span>NetToolBox</span>
      </div>
      <div class="intro">
        {#if step === 'setup'}
          <h1>Make the first administrator</h1>
          <p class="muted">
            The access token is in the server log and in <code>access-token</code> in the data folder. It is needed only this once.
          </p>
        {:else if step === 'renew'}
          <h1>Choose your own password</h1>
          <p class="muted">Whoever gave you the one you signed in with knows it.</p>
        {:else if step === 'code'}
          <h1>Enter the code</h1>
          <p class="muted">Six digits from your authenticator app, or one of your recovery codes.</p>
        {:else}
          <h1>Sign in</h1>
        {/if}
      </div>

      {#if step === 'code'}
        <label>
          <span>Code</span>
          <input class="mono-in" bind:value={code} autocomplete="one-time-code" autocapitalize="off" spellcheck="false" use:focus required />
        </label>
      {:else}
        {#if step === 'setup'}
          <label><span>Access token</span><input type="password" bind:value={token} autocomplete="off" use:focus required /></label>
          <label>
            <span>Your name</span>
            <input bind:value={name} autocomplete="username" autocapitalize="off" spellcheck="false" maxlength="64" required />
          </label>
        {:else if step === 'login'}
          <label>
            <span>Name</span>
            <input bind:value={name} autocomplete="username" autocapitalize="off" spellcheck="false" use:focus required />
          </label>
          <label><span>Password</span><input type="password" bind:value={password} autocomplete="current-password" required /></label>
        {:else}
          <label>
            <span>Password you have now</span>
            <input type="password" bind:value={password} autocomplete="current-password" use:focus required />
          </label>
        {/if}
        {#if step !== 'login'}
          <label>
            <span>{step === 'renew' ? 'New password' : 'Password'}</span>
            <input type="password" bind:value={next} autocomplete="new-password" minlength="10" required />
            <small>At least 10 characters</small>
          </label>
          <label><span>The same again</span><input type="password" bind:value={again} autocomplete="new-password" required /></label>
        {/if}
      {/if}

      {#if error}<p class="error" role="alert">{error}</p>{:else if mismatch}<p class="muted">The two passwords differ</p>{/if}
      <div class="go">
        <button class="primary" disabled={busy || !ready}>
          {step === 'setup' ? 'Create and sign in' : step === 'renew' ? 'Save password' : step === 'code' ? 'Continue' : 'Sign in'}
        </button>
        {#if step === 'code'}<button type="button" class="quiet" onclick={back}>Back</button>{/if}
        {#if step === 'renew'}<button type="button" class="quiet" onclick={onSignOut}>Sign out</button>{/if}
      </div>
    </form>
  {/if}
</main>

<style>
  .login {
    min-height: 100%;
    display: grid;
    place-items: center;
    padding: 24px;
    background: var(--bg-deep);
  }
  form {
    width: min(400px, 100%);
    display: flex;
    flex-direction: column;
    gap: 20px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 16px;
    padding: 32px;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 12px;
    font-size: 17px;
    font-weight: 600;
  }
  .intro {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  code {
    white-space: nowrap;
  }
  h1 {
    font-size: 20px;
    line-height: 28px;
    font-weight: 500;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 8px;
    font-weight: 500;
  }
  small {
    font-size: 12px;
    line-height: 16px;
    font-weight: 400;
    color: var(--text-3);
  }
  .mono-in {
    font-family: var(--mono);
  }
  .go {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .go button {
    justify-content: center;
  }
  .error {
    color: var(--negative);
  }
</style>
