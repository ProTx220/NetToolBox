<script lang="ts">
  // Configuration backup: download one, or restore one. A restore has two steps: the device takes and
  // checks the file, and only then the person decides to apply it.
  import { onDestroy } from 'svelte'
  import { Download } from '@lucide/svelte'
  import { api, errorText } from '../api'
  import Confirm from '../Confirm.svelte'
  import FilePick from '../FilePick.svelte'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'
  import Progress from './Progress.svelte'

  let {
    deviceId,
    online,
    name,
    restore = true,
    plain = false,
    restoreNote = '',
  }: { deviceId: string; online: boolean; name: string; restore?: boolean; plain?: boolean; restoreNote?: string } = $props()

  let encrypt = $state(false)
  let password = $state('')
  let saving = $state(false)
  let saved = $state('')
  let saveError = $state('')

  let file = $state<File | null>(null)
  let filePassword = $state('')
  let sending = $state(false)
  let percent = $state<number | null>(null)
  let accepted = $state(false) // the device has the file and says it is a backup
  let asking = $state(false)
  let restored = $state('')
  let restoreError = $state('')

  async function save(e: SubmitEvent) {
    e.preventDefault()
    saving = true
    saved = saveError = ''
    try {
      saved = await api.backup(deviceId, encrypt ? password : '')
    } catch (err) {
      saveError = errorText(err)
    } finally {
      saving = false
    }
  }

  async function send(e: SubmitEvent) {
    e.preventDefault()
    if (!file) return
    sending = true
    restoreError = restored = ''
    percent = 0
    try {
      await api.restoreUpload(deviceId, file, filePassword, (s) => (percent = s >= 1 ? null : s * 100))
      accepted = true
    } catch (err) {
      restoreError = errorText(err)
    } finally {
      sending = false
      percent = null
    }
  }

  async function apply() {
    const r = await api.restoreApply(deviceId, filePassword)
    live.expectRestart(deviceId)
    restored = r.address
      ? `Restored. In the backup the LAN address is ${r.address}; if the device does not come back, edit its address here.`
      : 'Restored. The device is restarting.'
    accepted = false
    file = null
    filePassword = ''
  }

  async function discard() {
    accepted = false
    file = null
    await api.restoreCancel(deviceId).catch((e) => (restoreError = errorText(e)))
  }

  // A backup holds passwords and keys: do not leave an unused one on the device.
  onDestroy(() => {
    if (accepted) api.restoreCancel(deviceId).catch(() => {})
  })
</script>

<section class="card">
  <div class="card-head">
    <h2>Backup</h2>
    <p>The whole configuration in one file</p>
  </div>

  <form onsubmit={save}>
    {#if plain}
      <p class="muted">It cannot be locked with a password, and it holds the passwords of the networks. Keep the file in a safe place.</p>
    {:else}
      <label class="check">
        <input type="checkbox" bind:checked={encrypt} disabled={saving} />
        <span>Encrypt with a password</span>
      </label>
    {/if}
    {#if encrypt}
      <label class="field">
        <span>Password</span>
        <input type="password" bind:value={password} required autocomplete="new-password" disabled={saving} />
        <small>Without it the backup cannot be restored</small>
      </label>
    {/if}
    <button class="primary" disabled={!online || saving || (encrypt && !password)}>
      <Download size={16} strokeWidth={1.5} />{saving ? 'Making the backup' : 'Download backup'}
    </button>
    {#if saved}<p class="done"><Led state="on" label="done" /><span>{saved}</span></p>{/if}
    {#if saveError}<p class="bad" role="alert">{saveError}</p>{/if}
  </form>

  {#if restore}
    <div class="restore">
      <h3>Restore from a file</h3>
      {#if sending}
        <Progress text={percent === null ? 'The device is checking the backup' : 'Uploading the backup'} {percent} />
      {:else if accepted}
        <p class="done"><Led state="on" label="accepted" /><span>The device accepted {file?.name}</span></p>
        <p class="muted">Nothing has changed yet.</p>
        <div class="row">
          <button class="primary" disabled={!online} onclick={() => (asking = true)}>Restore</button>
          <button onclick={discard}>Discard</button>
        </div>
      {:else}
        <form onsubmit={send}>
          <FilePick bind:file label="Choose backup" accept=".gz,.tgz,.tar,.zip,.7z" disabled={!online} />
          {#if file}
            <label class="field">
              <span>Password</span>
              <input type="password" bind:value={filePassword} autocomplete="off" />
              <small>Only for an encrypted backup</small>
            </label>
            <button class="primary" disabled={!online}>Upload and check</button>
          {/if}
        </form>
      {/if}
      {#if restored}<p class="muted">{restored}</p>{/if}
      {#if restoreError}<p class="bad" role="alert">{restoreError}</p>{/if}
    </div>
  {:else}
    <p class="muted note">{restoreNote || 'This device takes a backup back only from its own tools.'}</p>
  {/if}
</section>

{#if asking}
  <Confirm
    title="Restore {name}?"
    text="All current settings are replaced by the ones in {file?.name ?? 'the backup'}, including addresses and passwords. The device restarts, and you may have to reach it at another address."
    action="Restore"
    danger
    onConfirm={apply}
    onClose={() => (asking = false)}
  />
{/if}

<style>
  /* One height for the buttons that stand next to each other */
  .row button {
    height: 36px;
  }
  form,
  .restore {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  form > button {
    align-self: flex-start;
  }
  .restore {
    margin-top: 20px;
    padding-top: 20px;
    border-top: 1px solid var(--border);
  }
  h3 {
    font-size: 14px;
    font-weight: 500;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-width: 320px;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .check input {
    width: 16px;
    height: 16px;
    accent-color: var(--accent);
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .row {
    display: flex;
    gap: 8px;
  }
  .done {
    display: flex;
    align-items: baseline;
    gap: 10px;
    overflow-wrap: anywhere;
  }
  .bad {
    color: var(--negative);
  }
  .note {
    margin-top: 20px;
    padding-top: 20px;
    border-top: 1px solid var(--border);
    font-size: 13px;
  }
</style>
