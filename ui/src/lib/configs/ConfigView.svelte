<script lang="ts">
  // Versions of the configuration the device writes as text (a RouterOS export): the saved ones on the
  // left, what changed in the chosen one on the right, against the one before, another or the device now.
  import { onMount } from 'svelte'
  import { Download, FileDown, RefreshCw, Trash2 } from '@lucide/svelte'
  import { api, errorText, type ConfigDiff, type ConfigMeta } from '../api'
  import Confirm from '../Confirm.svelte'

  let { deviceId, online, name }: { deviceId: string; online: boolean; name: string } = $props()

  const NOW = 'now'

  let list = $state<ConfigMeta[] | null>(null)
  let picked = $state('')
  let against = $state(NOW)
  let diff = $state.raw<ConfigDiff | null>(null)
  let comparing = $state(false)
  let saving = $state(false)
  let note = $state('')
  let error = $state('')
  let notice = $state('')
  let removing = $state<ConfigMeta | null>(null)

  const current = $derived(list?.find((v) => v.id === picked))

  function when(iso: string): string {
    const d = new Date(iso)
    const year = d.getFullYear() === new Date().getFullYear() ? undefined : ('numeric' as const)
    return d.toLocaleString('en-GB', { day: 'numeric', month: 'short', year, hour: '2-digit', minute: '2-digit', hour12: false })
  }

  function about(v: ConfigMeta): string {
    if (v.first && v.added === v.lines && !v.removed) return `${v.lines} commands`
    if (!v.added && !v.removed) return 'No changes'
    return [v.added && `${v.added} added`, v.removed && `${v.removed} removed`].filter(Boolean).join(', ')
  }

  // The one saved before the chosen one, or the device now when there is none.
  function before(id: string): string {
    const i = list?.findIndex((v) => v.id === id) ?? -1
    return list?.[i + 1]?.id ?? NOW
  }

  async function load() {
    list = await api.configs(deviceId)
    if (!list.some((v) => v.id === picked)) picked = list[0]?.id ?? ''
    if (against !== NOW && (against === picked || !list.some((v) => v.id === against))) against = before(picked)
  }

  async function compare() {
    diff = null
    if (!current) return
    if (against === NOW && !online) return
    const [from, to] = [picked, against]
    comparing = true
    error = ''
    try {
      const d = await api.configDiff(deviceId, from, to)
      if (from === picked && to === against) diff = d
    } catch (e) {
      error = errorText(e)
    } finally {
      comparing = false
    }
  }

  function choose(id: string) {
    picked = id
    against = before(id)
    compare()
  }

  async function save(e: SubmitEvent) {
    e.preventDefault()
    saving = true
    error = notice = ''
    try {
      const r = await api.configSave(deviceId, note)
      note = ''
      await load()
      if (r.unchanged) notice = `Nothing has changed since ${when(r.version.taken)}; no new version is kept.`
      choose(r.version.id)
    } catch (err) {
      error = errorText(err)
    } finally {
      saving = false
    }
  }

  async function download(v: ConfigMeta) {
    error = ''
    try {
      notice = `Saved ${await api.configFile(deviceId, v.id)}.`
    } catch (e) {
      error = errorText(e)
    }
  }

  async function remove(v: ConfigMeta) {
    await api.configDelete(deviceId, v.id)
    await load()
    choose(picked)
  }

  onMount(async () => {
    try {
      await load()
      against = before(picked)
      await compare()
    } catch (e) {
      error = errorText(e)
    }
  })
</script>

<form class="toolbar" onsubmit={save}>
  <input class="grow" bind:value={note} maxlength="200" placeholder="Note for the new version (optional)" aria-label="Note" />
  <button class="primary" disabled={!online || saving}>
    <FileDown size={16} strokeWidth={1.5} />{saving ? 'Exporting' : 'Save export'}
  </button>
</form>

{#if notice}<p class="muted" role="status">{notice}</p>{/if}
{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if list && !list.length}
  <div class="card empty">
    <p>No saved versions yet</p>
    <p class="hint">
      An export is the configuration of {name} as commands, without passwords and keys. Save one now and again later to see what
      changed in between.
    </p>
  </div>
{:else if list}
  <div class="card box">
    <ul class="list" aria-label="Versions">
      {#each list as v (v.id)}
        <li>
          <button class="item" class:current={v.id === picked} aria-current={v.id === picked} onclick={() => choose(v.id)}>
            <span>{when(v.taken)}</span>
            {#if v.note}<span class="note">{v.note}</span>{/if}
            <span class="about">{about(v)}</span>
          </button>
        </li>
      {/each}
    </ul>

    <section class="detail" aria-label="Chosen version">
      {#if current}
        <header>
          <div class="titles">
            <h2>{when(current.taken)}</h2>
            {#if current.note}<p>{current.note}</p>{/if}
            <p class="muted small">
              {[current.firmware && `RouterOS ${current.firmware}`, `${current.lines} commands`].filter(Boolean).join(', ')}
            </p>
          </div>
          <div class="acts">
            <button class="quiet icon" title="Download {current.ext}" aria-label="Download this version" onclick={() => download(current)}>
              <Download size={16} strokeWidth={1.5} />
            </button>
            <button class="quiet icon danger" title="Delete" aria-label="Delete this version" onclick={() => (removing = current)}>
              <Trash2 size={16} strokeWidth={1.5} />
            </button>
          </div>
        </header>

        <div class="with">
          <label for="against">Compare with</label>
          <select id="against" bind:value={against} onchange={compare}>
            <option value={NOW}>the device now</option>
            {#each list.filter((v) => v.id !== picked) as v (v.id)}
              <option value={v.id}>{when(v.taken)}{v.note ? `, ${v.note}` : ''}</option>
            {/each}
          </select>
          {#if against === NOW}
            <button class="quiet" disabled={!online || comparing} onclick={compare} title="Export from the device again and compare">
              <RefreshCw size={16} strokeWidth={1.5} />Compare again
            </button>
          {/if}
        </div>

        {#if against === NOW && !online}
          <p class="muted">The device does not answer; compare with a saved version instead.</p>
        {:else if comparing}
          <p class="muted">{against === NOW ? `Exporting from ${name} and comparing` : 'Comparing'}</p>
        {:else if diff}
          {@const d = diff.diff}
          {@const older = when(diff.from.taken)}
          {@const newer = diff.to ? when(diff.to.taken) : 'the device now'}
          <p class="summary">
            {#if d.tooLarge}
              Too many changes to show line by line. Download both versions to compare them.
            {:else if !d.added && !d.removed}
              No changes from {older} to {newer}.
            {:else}
              From {older} to {newer}:
              {#if d.added}<span class="plus">{d.added} added</span>{/if}{#if d.added && d.removed},{/if}
              {#if d.removed}<span class="minus">{d.removed} removed</span>{/if}
            {/if}
          </p>
          {#each d.hunks as h, i (i)}
            <div class="hunk">
              {#if h.section && !h.lines[0].text.startsWith('/')}<p class="section">{h.section}</p>{/if}
              <table>
                <tbody>
                  {#each h.lines as l, j (j)}
                    <tr class:add={l.op === '+'} class:del={l.op === '-'}>
                      <td class="n">{l.a ?? ''}</td>
                      <td class="n">{l.b ?? ''}</td>
                      <td class="op" aria-label={l.op === '+' ? 'added' : l.op === '-' ? 'removed' : undefined}>{l.op}</td>
                      <td class="code">{l.text}</td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {/each}
        {/if}
      {/if}
    </section>
  </div>
{/if}

{#if removing}
  {@const v = removing}
  <Confirm
    title="Delete the version of {when(v.taken)}?"
    text="It cannot be brought back. The device is not changed."
    action="Delete"
    danger
    onConfirm={() => remove(v)}
    onClose={() => (removing = null)}
  />
{/if}

<style>
  .toolbar button {
    height: 36px;
  }
  .hint {
    max-width: 52ch;
  }
  .box {
    padding: 0;
    display: grid;
    grid-template-columns: 260px minmax(0, 1fr);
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
  .with select,
  .with button {
    height: 36px;
    max-width: 320px;
  }
  .summary {
    color: var(--text-2);
  }
  .plus {
    color: var(--positive);
  }
  .minus {
    color: var(--negative);
  }
  .hunk {
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    overflow: hidden;
  }
  .section {
    padding: 6px 12px;
    font-family: var(--mono);
    font-size: 12px;
    color: var(--text-3);
    background: var(--raised);
    border-bottom: 1px solid var(--border);
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-family: var(--mono);
    font-size: 12px;
    line-height: 18px;
  }
  td {
    padding: 1px 8px;
    vertical-align: top;
  }
  .n {
    width: 1%;
    text-align: right;
    color: var(--text-3);
    user-select: none;
    white-space: nowrap;
  }
  .op {
    width: 1%;
    padding: 1px 4px;
    color: var(--text-3);
    user-select: none;
  }
  .code {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  tr.add {
    background: color-mix(in srgb, var(--positive) 12%, transparent);
  }
  tr.del {
    background: color-mix(in srgb, var(--negative) 12%, transparent);
  }
  tr.add .op {
    color: var(--positive);
  }
  tr.del .op {
    color: var(--negative);
  }
  .bad {
    color: var(--negative);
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
  @container (max-width: 760px) {
    .box {
      grid-template-columns: minmax(0, 1fr);
    }
    .list {
      border-right: none;
      border-bottom: 1px solid var(--border);
      max-height: 200px;
      overflow: auto;
    }
  }
</style>
