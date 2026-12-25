<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { api, type BackupOverview, type BackupPlan, type Device } from '../api'
  import { compare, sitesOf } from '../fleet/fleet.svelte'
  import { DAYS, who } from './plans'

  let {
    plan,
    base,
    plans,
    now,
    devices,
    onChange,
    onClose,
  }: {
    plan: BackupPlan | null // null: a new exception
    base: BackupPlan
    plans: BackupPlan[]
    now: string
    devices: Device[]
    onChange: (d: BackupOverview) => void
    onClose: () => void
  } = $props()

  let dialog: HTMLDialogElement
  // The form keeps its own copy; the page goes on refreshing under it.
  const start = untrack(() => plan ?? { ...base, id: '', scope: 'site' as const, site: '', deviceId: '', on: true })
  const isNew = untrack(() => !plan)
  const taken = untrack(() => plans)
  const sites = untrack(() => sitesOf(devices).filter((s) => !taken.some((p) => p.scope === 'site' && p.site === s)))
  const single = untrack(() =>
    devices.filter((d) => !taken.some((p) => p.scope === 'device' && p.deviceId === d.id)).sort((a, b) => compare(a.name, b.name)),
  )
  // Whoever opens the plan for all while it is off has come to turn it on.
  let f = $state<BackupPlan>({ ...start, on: start.on || start.scope === 'all' })
  if (isNew) f.scope = sites.length ? 'site' : 'device'
  let busy = $state(false)
  let error = $state('')
  const ready = $derived((!isNew || (f.scope === 'site' ? !!f.site : !!f.deviceId)) && (!f.on || f.files || f.versions))

  onMount(() => dialog.showModal())

  async function act(call: () => Promise<BackupOverview>) {
    busy = true
    error = ''
    try {
      onChange(await call())
      dialog.close()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }
  function save(e: SubmitEvent) {
    e.preventDefault()
    const { id: _, ...p } = $state.snapshot(f)
    act(() => api.saveBackupPlan(p))
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="plan-title">
  <form onsubmit={save}>
    <h2 id="plan-title">{isNew ? 'Add an exception' : `Backups of ${f.scope === 'all' ? 'all devices' : who(f, devices)}`}</h2>
    <div class="body">
      {#if isNew}
        <label class="field">
          <span>For</span>
          <select bind:value={f.scope}>
            {#if sites.length}<option value="site">A site</option>{/if}
            <option value="device">A device</option>
          </select>
        </label>
        {#if f.scope === 'site'}
          <label class="field">
            <span>Site</span>
            <select bind:value={f.site}><option value="" disabled>Choose a site</option>{#each sites as s (s)}<option value={s}>{s}</option>{/each}</select>
          </label>
        {:else}
          <label class="field">
            <span>Device</span>
            <select bind:value={f.deviceId}>
              <option value="" disabled>Choose a device</option>
              {#each single as d (d.id)}<option value={d.id}>{d.name}{d.site ? ` (${d.site})` : ''}</option>{/each}
            </select>
          </label>
        {/if}
      {/if}

      <label class="check">
        <input type="checkbox" bind:checked={f.on} />
        <span>Back up on a schedule{#if f.scope !== 'all' && !f.on}<small>Off: no backups are made here</small>{/if}</span>
      </label>

      {#if f.on}
        <div class="row">
          <label class="field">
            <span>How often</span>
            <select
              value={f.weekly ? String(f.weekday) : 'daily'}
              onchange={(e) => {
                const v = e.currentTarget.value
                f.weekly = v !== 'daily'
                if (f.weekly) f.weekday = Number(v)
              }}
            >
              <option value="daily">Every day</option>
              {#each [1, 2, 3, 4, 5, 6, 0] as d (d)}<option value={String(d)}>{DAYS[d]}s</option>{/each}
            </select>
          </label>
          <label class="field">
            <span>At</span>
            <input type="time" bind:value={f.at} required />
          </label>
        </div>
        <small>Time where NetToolBox runs; it is {now.slice(11, 16)} there. A device that is away then is backed up when it is back.</small>

        <div class="keep">
          <label class="check">
            <input type="checkbox" bind:checked={f.files} />
            <span>Backup files<small>To put the device back as it was, passwords included</small></span>
          </label>
          <label class="number">
            keep <input type="number" min="1" max="1000" bind:value={f.keepFiles} required disabled={!f.files} aria-label="Backup files to keep" />
          </label>
        </div>
        <div class="keep">
          <label class="check">
            <input type="checkbox" bind:checked={f.versions} />
            <span>Versions of the configuration<small>To see what changed; a new one only when something did</small></span>
          </label>
          <label class="number">
            keep
            <input type="number" min="1" max="1000" bind:value={f.keepVersions} required disabled={!f.versions} aria-label="Versions to keep" />
          </label>
        </div>
      {/if}
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        {#if !isNew && f.scope !== 'all'}
          <button type="button" class="danger" disabled={busy} onclick={() => act(() => api.deleteBackupPlan(f.id))}>Remove exception</button>
        {/if}
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !ready}>Save</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  .row {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px;
  }
  .row + small {
    margin-top: -8px;
  }
  .check span {
    display: flex;
    flex-direction: column;
  }
  .keep {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
  }
  .number {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .number input {
    width: 72px;
    text-align: right;
    font-family: var(--mono);
    font-size: 13px;
  }
</style>
