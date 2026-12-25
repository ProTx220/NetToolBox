<script lang="ts">
  // Adding a user, or changing what one may do.
  import { Copy, RefreshCw } from '@lucide/svelte'
  import { onMount, untrack } from 'svelte'
  import { api, type Device, type Role, type User } from '../api'
  import { compare, sitesOf } from '../fleet/fleet.svelte'
  import { me } from '../me.svelte'
  import { makePassword, roles } from './people'

  let {
    user,
    devices,
    onSaved,
    onClose,
  }: { user: User | null; devices: Device[]; onSaved: (text: string) => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  const was = untrack(() => user)
  const self = !!was && was.id === me.user?.id
  let name = $state(was?.name ?? '')
  let role = $state<Role>(was?.role ?? 'viewer')
  let limited = $state(was?.limited ?? false)
  let sites = $state<string[]>([...(was?.sites ?? [])])
  let off = $state(was?.off ?? false)
  let password = $state(makePassword())
  let given = $state(false) // a new password for someone who has an account
  let sure = $state(false)
  let busy = $state(false)
  let error = $state('')
  let copied = $state(false)

  // A site this user has may have no devices now: it stays in the list, to be seen and taken away.
  const known = $derived([...new Set([...sitesOf(devices), ...(was?.sites ?? [])])].sort(compare))
  const ready = $derived(!!name.trim() && (role === 'admin' || !limited || sites.length > 0) && (!!was || password.length >= 10))

  onMount(() => dialog.showModal())

  async function act(f: () => Promise<unknown>, text: string, close = true): Promise<boolean> {
    busy = true
    error = ''
    try {
      await f()
      onSaved(text)
      if (close) dialog.close()
      return true
    } catch (err) {
      error = (err as Error).message
      return false
    } finally {
      busy = false
    }
  }

  function save(e: SubmitEvent) {
    e.preventDefault()
    const u = { name: name.trim(), role, limited: role !== 'admin' && limited, sites, off }
    if (was) act(() => api.updateUser(was.id, u), `${u.name} is changed`)
    else act(() => api.addUser({ ...u, password }), `${u.name} can sign in now`)
  }

  async function newPassword() {
    const p = makePassword()
    if (!(await act(() => api.resetPassword(was!.id, p), `${was!.name} has a new password`, false))) return
    password = p
    given = true
    copied = false
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(password)
      copied = true
    } catch {
      error = 'The browser does not allow copying here; select the password instead'
    }
  }

  function another() {
    password = makePassword()
    copied = false
  }

  function pick(site: string, on: boolean) {
    sites = on ? [...sites, site] : sites.filter((s) => s !== site)
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="user-title">
  <form onsubmit={save}>
    <h2 id="user-title">{was ? was.name : 'Add a user'}</h2>
    <div class="body">
      <label class="field">
        <span>Name</span>
        <input bind:value={name} maxlength="64" autocomplete="off" autocapitalize="off" spellcheck="false" required />
      </label>

      {#if self}
        <p class="muted">This is you. Your password and second factor are on the Account tab; your role only another administrator can change.</p>
      {:else}
        <fieldset>
          <legend>Role</legend>
          {#each roles as r (r.key)}
            <label class="check">
              <input type="radio" name="role" value={r.key} bind:group={role} />
              <span>{r.name}<small>{r.help}</small></span>
            </label>
          {/each}
        </fieldset>

        {#if role !== 'admin'}
          <fieldset>
            <legend>Devices</legend>
            <label class="check"><input type="radio" name="limited" value={false} bind:group={limited} /><span>All</span></label>
            <label class="check">
              <input type="radio" name="limited" value={true} bind:group={limited} disabled={!known.length} />
              <span>Only some sites{#if !known.length}<small>No device has a site yet</small>{/if}</span>
            </label>
            {#if limited}
              <div class="sites">
                {#each known as s (s)}
                  <label class="check">
                    <input type="checkbox" checked={sites.includes(s)} onchange={(e) => pick(s, e.currentTarget.checked)} /><span>{s}</span>
                  </label>
                {/each}
              </div>
            {/if}
          </fieldset>
        {/if}

        {#if !was || given}
          <div class="field">
            <label for="user-pw">{was ? 'New password' : 'First password'}</label>
            <div class="pw">
              <input id="user-pw" bind:value={password} readonly={!!was} minlength="10" spellcheck="false" autocomplete="off" />
              {#if !was}
                <button type="button" onclick={another} aria-label="Make another password" title="Make another">
                  <RefreshCw size={16} strokeWidth={1.5} />
                </button>
              {/if}
              <button type="button" onclick={copy}><Copy size={16} strokeWidth={1.5} />{copied ? 'Copied' : 'Copy'}</button>
            </div>
            <small>Hand it over now, it is not shown again. The first sign-in with it asks for a password of their own.</small>
          </div>
        {/if}
        {#if was}
          <label class="check">
            <input type="checkbox" bind:checked={off} /><span>Switched off<small>Cannot sign in, and is signed out at once</small></span>
          </label>
          <div class="acts">
            {#if !given}<button type="button" disabled={busy} onclick={newPassword}>Give a new password</button>{/if}
            {#if was.totp}
              <button
                type="button"
                disabled={busy}
                onclick={() => act(() => api.resetTotp(was.id), `${was.name} signs in without a code now`)}>Turn off the second factor</button
              >
            {/if}
            {#if sure}
              <button type="button" class="danger" disabled={busy} onclick={() => act(() => api.deleteUser(was.id), `${was.name} is removed`)}>
                Remove for good
              </button>
            {:else}
              <button type="button" class="quiet danger" onclick={() => (sure = true)}>Remove</button>
            {/if}
          </div>
        {/if}
      {/if}
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>{given ? 'Close' : 'Cancel'}</button>
        <button class="primary" disabled={busy || !ready}>{was ? 'Save' : 'Add user'}</button>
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
  .sites {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
    gap: 8px 16px;
    padding-left: 26px;
    max-height: 200px;
    overflow: auto;
  }
  .pw {
    display: flex;
    gap: 8px;
  }
  .pw input {
    flex: 1;
    min-width: 0;
    font-family: var(--mono);
    font-size: 13px;
  }
  .pw button {
    height: 36px;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
</style>
