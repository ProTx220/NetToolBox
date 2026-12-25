<script lang="ts">
  import { untrack } from 'svelte'
  import { api, type BackupOverview } from '../api'

  let { settings, onChange }: { settings: BackupOverview['settings']; onChange: (d: BackupOverview) => void } = $props()

  let folder = $state(untrack(() => settings.folder))
  let mode = $state<'keep' | 'set' | 'remove'>(untrack(() => (settings.passwordSet ? 'keep' : 'remove')))
  let password = $state('')
  let busy = $state(false)
  let note = $state('')
  let error = $state('')

  const changed = $derived(folder !== settings.folder || mode === 'set' || (mode === 'remove' && settings.passwordSet))

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    note = error = ''
    try {
      const d = await api.saveBackupSettings(folder, mode === 'keep' ? undefined : mode === 'set' ? password : '')
      onChange(d)
      folder = d.settings.folder
      mode = d.settings.passwordSet ? 'keep' : 'remove'
      password = ''
      note = 'Saved'
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }
</script>

<form class="card" onsubmit={save}>
  <div class="card-head">
    <h2>Where backups are kept</h2>
    <p>Always in the data folder of NetToolBox, encrypted with its own key. Without that key they cannot be read.</p>
  </div>

  <div class="fields">
    <label class="field">
      <span>Copy backup files to</span>
      <input bind:value={folder} placeholder="No copies" spellcheck="false" autocomplete="off" />
      <small>
        A folder on the computer NetToolBox runs on, a network drive for example. Each device gets a folder of its own, and old copies
        go when the backup they were made from goes.
      </small>
    </label>

    <fieldset>
      <legend>Password for the backup files</legend>
      {#if settings.passwordSet}
        <label class="radio"><input type="radio" bind:group={mode} value="keep" />Keep the one that is set</label>
      {/if}
      <label class="radio"><input type="radio" bind:group={mode} value="remove" />No password</label>
      <label class="radio"><input type="radio" bind:group={mode} value="set" />{settings.passwordSet ? 'Set another one' : 'Set a password'}</label>
      {#if mode === 'set'}
        <input type="password" bind:value={password} required autocomplete="new-password" aria-label="New password" />
      {/if}
      <small>
        The device encrypts the file with it. A backup holds the passwords of the device, so set one if others can read the folder with
        the copies. It is used from the next backup on.
      </small>
    </fieldset>
  </div>

  <footer>
    <button class="primary" disabled={busy || !changed || (mode === 'set' && !password)}>{busy ? 'Saving' : 'Save'}</button>
    {#if error}<p class="bad" role="alert">{error}</p>{:else if note && !changed}<p class="muted" role="status">{note}</p>{/if}
  </footer>
</form>

<style>
  .fields {
    display: flex;
    flex-direction: column;
    gap: 24px;
    max-width: 560px;
  }
  .field,
  fieldset {
    display: flex;
    flex-direction: column;
    gap: 8px;
    border: none;
    margin: 0;
    padding: 0;
    min-width: 0;
  }
  .field > span,
  legend {
    font-weight: 500;
  }
  legend {
    padding: 0;
    margin-bottom: 8px;
  }
  .radio {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 24px;
  }
  .radio input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  footer {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-top: 24px;
  }
  .bad {
    color: var(--negative);
  }
</style>
