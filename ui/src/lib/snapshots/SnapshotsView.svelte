<script lang="ts">
  // Configuration snapshots: the saved ones on the left, what changed since the chosen one on the right.
  import { onDestroy, onMount } from 'svelte'
  import { Archive, Download, Pencil, RefreshCw, Trash2, Upload } from '@lucide/svelte'
  import { api, errorText, type SnapDiff, type SnapJob, type SnapMeta, type SnapNow } from '../api'
  import Confirm from '../Confirm.svelte'
  import Progress from '../maintenance/Progress.svelte'
  import Changes from './Changes.svelte'

  let { deviceId, online, name, canUndo = false }: { deviceId: string; online: boolean; name: string; canUndo?: boolean } = $props()

  const NOW = 'now'
  const POLL_MS = 600

  let list = $state<SnapMeta[] | null>(null)
  let now = $state<SnapNow | null>(null)
  let job = $state<SnapJob | null>(null)
  let picked = $state('') // id of the chosen snapshot
  let against = $state(NOW) // what it is compared with
  let diff = $state.raw<SnapDiff | null>(null)
  let comparing = $state(false)
  let error = $state('')
  let notice = $state('')
  let failures = $state<{ title: string; error: string }[]>([])
  let removing = $state<SnapMeta | null>(null)
  let editing = $state(false)
  let note = $state('')
  let fileInput: HTMLInputElement
  let timer: ReturnType<typeof setTimeout> | undefined
  let gone = false

  const current = $derived(list?.find((s) => s.id === picked))
  const busy = $derived(!!job?.running)
  const needsRead = $derived(against === NOW && !now)
  const percent = $derived(job?.total ? (job.done / job.total) * 100 : null)
  const jobText = $derived(
    !job
      ? ''
      : job.phase === 'write'
        ? `Putting back, request ${Math.min(job.done + 1, job.total)} of ${job.total}`
        : job.total
          ? `Reading the settings, ${job.done} of ${job.total} sections`
          : 'Reading the list of settings',
  )

  function when(iso: string): string {
    const d = new Date(iso)
    const year = d.getFullYear() === new Date().getFullYear() ? undefined : ('numeric' as const)
    return d.toLocaleString('en-GB', { day: 'numeric', month: 'short', year, hour: '2-digit', minute: '2-digit', hour12: false })
  }

  function about(s: SnapMeta, i: number): string {
    if (s.imported) return `Imported${s.device && s.device !== name ? `, from ${s.device}` : ''}`
    // The number was counted against a snapshot that may be deleted by now.
    const prev = list?.slice(i + 1).find((x) => !x.imported)
    if (s.changes === undefined || prev?.id !== s.prev) return s.firmware ?? ''
    return s.changes === 0 ? 'No changes since the last one' : `${s.changes} ${s.changes === 1 ? 'change' : 'changes'} since the last one`
  }

  async function load() {
    const r = await api.snapshots(deviceId)
    list = r.snapshots
    now = r.now ?? null
    job = r.job ?? null
    if (!list.some((s) => s.id === picked)) picked = list[0]?.id ?? ''
    if (against !== NOW && (against === picked || !list.some((s) => s.id === against))) against = NOW
  }

  async function compare() {
    diff = null
    if (!current || needsRead) return
    const [from, to] = [picked, against]
    comparing = true
    try {
      // From the older one to the newer one, whichever was picked first.
      const other = list?.find((s) => s.id === to)
      const swap = other && Date.parse(other.taken) < Date.parse(current.taken)
      const d = await api.snapshotDiff(deviceId, swap ? to : from, swap ? from : to)
      if (from === picked && to === against) diff = d
    } catch (e) {
      error = errorText(e)
    } finally {
      comparing = false
    }
  }

  async function poll() {
    try {
      const r = await api.snapshotJob(deviceId)
      if (gone) return
      now = r.now
      job = r.job
    } catch (e) {
      error = errorText(e)
    }
    if (gone) return
    if (job?.running) timer = setTimeout(poll, POLL_MS)
    else await finished()
  }

  async function finished() {
    const j = job
    error = j?.error ?? ''
    if (j?.restored) {
      const r = j.restored
      failures = r.failures
      notice = r.done ? `Put back: the device accepted ${r.done} ${r.done === 1 ? 'request' : 'requests'}.` : ''
      if (r.notDone) notice += ` ${r.notDone} not sent, because the device stopped answering.`
      if (r.undone) {
        notice = ''
        error = r.undone
      }
      if (j.error) error = `The device could not be read again: ${j.error}`
    }
    try {
      await load()
      if (j?.saved) {
        // What is new in it: the difference to the one before.
        picked = j.saved
        against = list?.find((s) => !s.imported && s.id !== j.saved)?.id ?? NOW
      }
    } catch (e) {
      error = errorText(e)
    }
    await compare()
  }

  async function start(what: () => Promise<unknown>) {
    error = notice = ''
    failures = []
    try {
      await what()
    } catch (e) {
      error = errorText(e)
      return
    }
    diff = null
    job = { kind: 'read', running: true, phase: 'read', done: 0, total: 0 }
    clearTimeout(timer)
    timer = setTimeout(poll, 150)
  }

  function choose(id: string) {
    picked = id
    if (against === id) against = NOW
    editing = false
    compare()
  }

  async function saveNote(e: SubmitEvent) {
    e.preventDefault()
    if (!current) return
    try {
      await api.snapshotNote(deviceId, current.id, note)
      editing = false
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function importFile(f: File | undefined) {
    if (!f) return
    error = notice = ''
    try {
      const m = await api.snapshotImport(deviceId, f)
      await load()
      notice = `Imported ${f.name}.`
      choose(m.id)
    } catch (e) {
      error = errorText(e)
    }
  }

  async function exportFile() {
    if (!current) return
    error = ''
    try {
      notice = `Saved ${await api.snapshotExport(deviceId, current.id)}. Passwords and keys are left out of it.`
    } catch (e) {
      error = errorText(e)
    }
  }

  async function remove(s: SnapMeta) {
    await api.snapshotDelete(deviceId, s.id)
    await load()
    await compare()
  }

  onMount(async () => {
    try {
      await load()
      if (gone) return
      if (job?.running) timer = setTimeout(poll, POLL_MS)
      else await compare()
    } catch (e) {
      error = errorText(e)
    }
  })
  onDestroy(() => {
    gone = true
    clearTimeout(timer)
  })
</script>

<div class="toolbar">
  <button class="primary" disabled={!online || busy} onclick={() => start(() => api.snapshotTake(deviceId))}>
    <Archive size={16} strokeWidth={1.5} />Take snapshot
  </button>
  <button disabled={busy} onclick={() => fileInput.click()}><Upload size={16} strokeWidth={1.5} />Import</button>
  <input
    bind:this={fileInput}
    class="native"
    type="file"
    accept=".json"
    tabindex="-1"
    aria-label="Snapshot file"
    onchange={(e) => {
      importFile(e.currentTarget.files?.[0])
      e.currentTarget.value = ''
    }}
  />
</div>

{#if busy}
  <div class="running">
    <Progress text={jobText} {percent} />
    {#if job?.phase === 'read'}
      <button onclick={() => api.snapshotCancel(deviceId).catch((e) => (error = errorText(e)))}>Cancel</button>
    {/if}
  </div>
{/if}
{#if notice}<p class="muted" role="status">{notice}</p>{/if}
{#if failures.length}
  <div class="bad" role="alert">
    <p>The device refused {failures.length === 1 ? 'one request' : `${failures.length} requests`}:</p>
    <ul class="failures">
      {#each failures as f, i (i)}<li>{f.title}: {f.error}</li>{/each}
    </ul>
  </div>
{/if}
{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if list && !list.length}
  <div class="card empty">
    <p>No snapshots yet</p>
    <p class="hint">A snapshot keeps every setting of {name}. Later you can see what has changed since, and put it back.</p>
  </div>
{:else if list}
  <div class="card box">
    <ul class="list" aria-label="Snapshots">
      {#each list as s, i (s.id)}
        <li>
          <button class="item" class:current={s.id === picked} aria-current={s.id === picked} onclick={() => choose(s.id)}>
            <span>{when(s.taken)}</span>
            {#if s.note}<span class="note">{s.note}</span>{/if}
            <span class="about">{about(s, i)}</span>
          </button>
        </li>
      {/each}
    </ul>

    <section class="detail" aria-label="Chosen snapshot">
      {#if current}
        <header>
          <div class="titles">
            <h2>{when(current.taken)}</h2>
            {#if editing}
              <form onsubmit={saveNote}>
                <!-- svelte-ignore a11y_autofocus -->
                <input
                  bind:value={note}
                  maxlength="200"
                  placeholder="Note"
                  aria-label="Note"
                  autofocus
                  onkeydown={(e) => e.key === 'Escape' && (editing = false)}
                />
                <button>Save</button>
                <button type="button" class="quiet" onclick={() => (editing = false)}>Cancel</button>
              </form>
            {:else if current.note}
              <p>{current.note}</p>
            {/if}
            <p class="muted small">
              {[current.model, current.firmware, `${current.sections} sections`].filter(Boolean).join(', ')}{current.unreadable
                ? `, ${current.unreadable} could not be read`
                : ''}
            </p>
          </div>
          <div class="acts">
            <button
              class="quiet icon"
              title="Edit the note"
              aria-label="Edit the note"
              onclick={() => {
                note = current.note ?? ''
                editing = true
              }}><Pencil size={16} strokeWidth={1.5} /></button
            >
            <button class="quiet icon" title="Save to a file" aria-label="Save to a file" onclick={exportFile}>
              <Download size={16} strokeWidth={1.5} />
            </button>
            <button class="quiet icon danger" title="Delete" aria-label="Delete this snapshot" disabled={busy} onclick={() => (removing = current)}>
              <Trash2 size={16} strokeWidth={1.5} />
            </button>
          </div>
        </header>

        <div class="with">
          <label for="against">Compare with</label>
          <select id="against" bind:value={against} onchange={compare} disabled={busy}>
            <option value={NOW}>the device now</option>
            {#each list.filter((s) => s.id !== picked) as s (s.id)}
              <option value={s.id}>{when(s.taken)}{s.note ? `, ${s.note}` : ''}</option>
            {/each}
          </select>
          {#if against === NOW && now}
            <span class="muted">as it was at {new Date(now.taken).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })}</span>
            <button class="quiet" disabled={!online || busy} onclick={() => start(() => api.snapshotRead(deviceId))}>
              <RefreshCw size={16} strokeWidth={1.5} />Read again
            </button>
          {/if}
        </div>

        {#if needsRead && !busy}
          <div class="ask">
            <p class="muted">To compare, all settings are read from {name}. It can take a minute or two and changes nothing.</p>
            <button disabled={!online} onclick={() => start(() => api.snapshotRead(deviceId))}>
              <RefreshCw size={16} strokeWidth={1.5} />Read the device
            </button>
          </div>
        {:else if diff}
          {@const d = diff}
          {#key d}
            <Changes
              {deviceId}
              {name}
              diff={d}
              now={against === NOW ? now : null}
              online={online && !busy}
              {canUndo}
              onRestore={(chosen, noUndo) => start(() => api.snapshotRestore(deviceId, d.from.id, d.to.id, chosen, noUndo))}
            />
          {/key}
        {:else if comparing}
          <p class="muted">Comparing</p>
        {/if}
      {/if}
    </section>
  </div>
{/if}

{#if removing}
  {@const s = removing}
  <Confirm
    title="Delete the snapshot of {when(s.taken)}?"
    text="It cannot be brought back. The device is not changed."
    action="Delete"
    danger
    onConfirm={() => remove(s)}
    onClose={() => (removing = null)}
  />
{/if}

<style>
  .native {
    display: none;
  }
  .running {
    display: grid;
    grid-template-columns: minmax(0, 480px) auto;
    justify-content: start;
    align-items: center;
    gap: 16px;
  }
  .hint {
    max-width: 48ch;
  }
  .box {
    padding: 0;
    display: grid;
    grid-template-columns: 280px minmax(0, 1fr);
    min-height: 320px;
  }
  .list {
    margin: 0;
    padding: 8px;
    list-style: none;
    border-right: 1px solid var(--border);
  }
  .item {
    all: unset;
    box-sizing: border-box;
    cursor: pointer;
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 10px 12px;
    border-radius: var(--r-control);
    transition: background-color var(--fast) var(--ease);
  }
  .item:hover {
    background: var(--raised);
  }
  .item.current {
    background: var(--accent-soft);
  }
  .item:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .note,
  .about {
    font-size: 13px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .note {
    color: var(--text-2);
  }
  .about {
    color: var(--text-3);
  }
  .detail {
    padding: 20px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  header {
    display: flex;
    justify-content: space-between;
    gap: 16px;
  }
  .titles {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  h2 {
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  .small {
    font-size: 13px;
  }
  form {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  form button {
    height: 36px;
  }
  .acts {
    display: flex;
    flex: none;
  }
  .icon {
    width: 32px;
    padding: 0;
    justify-content: center;
  }
  .with {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .with label {
    color: var(--text-2);
  }
  .with select {
    height: 36px;
    max-width: 320px;
  }
  .with button {
    height: 36px;
  }
  .ask {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
    max-width: 56ch;
  }
  .bad {
    color: var(--negative);
  }
  .failures {
    margin: 4px 0 0;
    padding-left: 20px;
  }
  @media (max-width: 900px) {
    .box {
      grid-template-columns: minmax(0, 1fr);
    }
    .list {
      border-right: none;
      border-bottom: 1px solid var(--border);
      max-height: 240px;
      overflow: auto;
    }
  }
</style>
