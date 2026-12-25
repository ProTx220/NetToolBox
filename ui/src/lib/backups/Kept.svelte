<script lang="ts">
  // The backup files NetToolBox keeps of one device. Restoring has two steps, as with a file from the
  // person: the device takes and checks it, and only then it is applied.
  import { onDestroy, onMount } from 'svelte'
  import { Download, KeyRound, RotateCcw, Trash2 } from '@lucide/svelte'
  import { api, errorText, type BackupFile, type BackupState } from '../api'
  import Confirm from '../Confirm.svelte'
  import { bytes, dateTime } from '../format'
  import { live } from '../live.svelte'
  import { me } from '../me.svelte'
  import Progress from '../maintenance/Progress.svelte'
  import { link } from '../router.svelte'

  let { deviceId, online, name, restore }: { deviceId: string; online: boolean; name: string; restore: boolean } = $props()

  const SHORT = 5

  let files = $state<BackupFile[] | null>(null)
  let info = $state<BackupState | null>(null)
  let all = $state(false)
  let error = $state('')
  let note = $state('')
  let sending = $state(false)
  let restoring = $state<BackupFile | null>(null) // the device has it, nothing has changed yet
  let deleting = $state<BackupFile | null>(null)
  let password = $state<{ file: string; text: string } | null>(null)

  const busy = $derived(info?.status === 'running' || info?.status === 'queued')
  const shown = $derived(all ? (files ?? []) : (files ?? []).slice(0, SHORT))

  async function reload() {
    const [f, o] = await Promise.all([api.backupFiles(deviceId), api.backups()])
    files = f
    info = o.devices.find((d) => d.id === deviceId) ?? null
  }

  let timer = 0
  let gone = false
  onMount(() => {
    const loop = async () => {
      await reload().catch((e) => (error = errorText(e)))
      if (!gone) timer = window.setTimeout(loop, busy ? 1500 : 15_000)
    }
    loop()
  })
  onDestroy(() => {
    gone = true
    clearTimeout(timer)
    if (restoring) api.restoreCancel(deviceId).catch(() => {}) // it holds passwords: do not leave it on the device
  })

  async function run(f: () => Promise<unknown>) {
    error = note = ''
    try {
      await f()
    } catch (e) {
      error = errorText(e)
    }
  }

  const start = () =>
    run(async () => {
      await api.runBackups([deviceId])
      clearTimeout(timer)
      const follow = async () => {
        await reload().catch(() => {})
        if (!gone) timer = window.setTimeout(follow, busy ? 1000 : 15_000)
      }
      await follow()
    })

  const send = (f: BackupFile) =>
    run(async () => {
      sending = true
      try {
        await api.keptUpload(deviceId, f.id)
        if (gone) await api.restoreCancel(deviceId)
        else restoring = f
      } finally {
        sending = false
      }
    })

  async function apply() {
    const r = await api.keptApply(deviceId, restoring!.id)
    live.expectRestart(deviceId)
    note = r.address
      ? `Restored. In the backup the LAN address is ${r.address}; if the device does not come back, edit its address here.`
      : 'Restored. The device is restarting.'
    applied = true
  }
  let applied = false
  function closeRestore() {
    if (!applied) run(() => api.restoreCancel(deviceId))
    applied = false
    restoring = null
  }

  async function remove() {
    await api.deleteBackup(deviceId, deleting!.id)
    await reload()
  }

  const showPassword = (f: BackupFile) =>
    run(async () => {
      if (password?.file === f.id) password = null
      else password = { file: f.id, text: (await api.backupPassword(deviceId, f.id)).password }
    })
</script>

<section class="card">
  <div class="card-head">
    <h2>Kept backups</h2>
    <p>
      {#if info?.next}Next one {dateTime(info.next)}.{:else if info}Not on a schedule.{/if}
      {#if me.can('admin')}<a href="/backups/schedule" onclick={link}>Schedule</a>{/if}
    </p>
  </div>

  {#if sending}
    <Progress text="The device is taking and checking the backup" percent={null} />
  {:else}
    <button class="now" disabled={!online || busy} onclick={start}>{busy ? 'Backing up' : 'Back up now'}</button>
  {/if}
  {#if info?.error && !busy}<p class="bad" role="alert">{info.error}</p>{/if}
  {#if error}<p class="bad" role="alert">{error}</p>{/if}
  {#if note}<p class="muted" role="status">{note}</p>{/if}

  {#if files?.length}
    <ul>
      {#each shown as f (f.id)}
        <li>
          <div class="what">
            <span class="when">{dateTime(f.taken)}</span>
            <small title={f.copy ? `Copy: ${f.copy}` : undefined}
              >{[bytes(f.size), f.firmware, f.encrypted && 'with a password', f.copy && 'copied'].filter(Boolean).join(', ')}</small
            >
            {#if password?.file === f.id}<code>{password.text}</code>{/if}
          </div>
          <div class="acts">
            {#if f.encrypted}
              <button
                class="quiet"
                title={password?.file === f.id ? 'Hide the password' : 'Show the password'}
                aria-label="Password of the backup of {dateTime(f.taken)}"
                onclick={() => showPassword(f)}><KeyRound size={16} strokeWidth={1.5} /></button
              >
            {/if}
            <button
              class="quiet"
              title="Download"
              aria-label="Download the backup of {dateTime(f.taken)}"
              onclick={() => run(() => api.downloadBackup(deviceId, f.id))}><Download size={16} strokeWidth={1.5} /></button
            >
            {#if restore}
              <button
                class="quiet"
                title="Restore"
                aria-label="Restore the backup of {dateTime(f.taken)}"
                disabled={!online || sending}
                onclick={() => send(f)}><RotateCcw size={16} strokeWidth={1.5} /></button
              >
            {/if}
            <button class="quiet" title="Delete" aria-label="Delete the backup of {dateTime(f.taken)}" onclick={() => (deleting = f)}
              ><Trash2 size={16} strokeWidth={1.5} /></button
            >
          </div>
        </li>
      {/each}
    </ul>
    {#if files.length > SHORT}
      <button class="quiet more" onclick={() => (all = !all)}>{all ? 'Show fewer' : `Show all ${files.length}`}</button>
    {/if}
  {:else if files}
    <p class="muted">{info?.noFiles ? 'This firmware gives no backup files, only the configuration is kept.' : 'None yet.'}</p>
  {/if}
</section>

{#if restoring}
  <Confirm
    title="Restore {name}?"
    text="The device accepted the backup of {dateTime(
      restoring.taken,
    )}. All current settings are replaced by the ones in it, including addresses and passwords. The device restarts, and you may have to reach it at another address."
    action="Restore"
    danger
    onConfirm={apply}
    onClose={closeRestore}
  />
{/if}
{#if deleting}
  <Confirm
    title="Delete this backup?"
    text="The backup of {dateTime(deleting.taken)} is deleted{deleting.copy ? ', and its copy in the folder too' : ''}. This cannot be undone."
    action="Delete"
    danger
    onConfirm={remove}
    onClose={() => (deleting = null)}
  />
{/if}

<style>
  .card-head a {
    color: var(--text-2);
  }
  .now {
    margin-bottom: 12px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 52px;
    padding: 6px 0;
    border-top: 1px solid var(--border);
  }
  .what {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
    overflow-wrap: anywhere;
  }
  code {
    font: 400 13px var(--mono);
    overflow-wrap: anywhere;
    user-select: all;
  }
  .acts {
    display: flex;
    flex: none;
  }
  .acts button {
    width: 36px;
    padding: 0;
    justify-content: center;
  }
  .more {
    margin-top: 8px;
  }
  .bad {
    color: var(--negative);
    margin-bottom: 12px;
  }
</style>
