<script lang="ts">
  // The differences between two snapshots, by settings page. Against the device now they can be ticked
  // and put back.
  import { untrack } from 'svelte'
  import { Undo2 } from '@lucide/svelte'
  import { api, errorText, type Change, type RestoreStep, type SnapDiff, type SnapNow } from '../api'
  import Confirm from '../Confirm.svelte'
  import { link } from '../router.svelte'

  let {
    deviceId,
    name,
    diff,
    now,
    online,
    canUndo = false,
    onRestore,
  }: {
    deviceId: string
    name: string
    diff: SnapDiff
    now: SnapNow | null // set when the newer side is the device
    online: boolean
    canUndo?: boolean
    onRestore: (chosen: number[], noUndo: boolean) => void
  } = $props()

  interface Row extends Change {
    i: number // what the backend calls it
  }
  interface Group {
    path: string
    menu: string[]
    section: string
    rows: Row[]
  }

  // The parent remounts this for every comparison, so it starts with nothing ticked.
  const rows: Row[] = untrack(() => diff.changes.map((c, i) => ({ ...c, i })))
  let query = $state('')
  let ticked = $state<Record<number, boolean>>({})
  let steps = $state<RestoreStep[] | null>(null)
  let error = $state('')
  let planning = $state(false)
  let undo = $state(true)

  const chosen = $derived(rows.filter((r) => ticked[r.i]).map((r) => r.i))
  const shown = $derived.by(() => {
    const q = query.trim().toLowerCase()
    if (!q) return rows
    return rows.filter((r) =>
      [...r.menu, r.section, r.item, r.field, r.label, r.before, r.after].some((t) => t?.toLowerCase().includes(q)),
    )
  })
  const groups = $derived.by(() => {
    const out: Group[] = []
    for (const r of shown) {
      if (out[out.length - 1]?.path !== r.path) out.push({ path: r.path, menu: r.menu, section: r.section, rows: [] })
      out[out.length - 1].rows.push(r)
    }
    return out
  })
  const free = (g: Group) => g.rows.filter((r) => !r.blocked)
  const all = (g: Group) => free(g).every((r) => ticked[r.i])
  const some = (g: Group) => free(g).some((r) => ticked[r.i]) && !all(g)

  function tickAll(g: Group, on: boolean) {
    for (const r of free(g)) ticked[r.i] = on
  }

  // What a change of a whole entry or section is called.
  function whole(r: Row): string {
    if (r.kind === 'reordered') return 'Order of the entries'
    if (r.kind === 'added') return r.item ? 'New entry' : 'New section'
    return r.item ? 'Entry deleted' : 'Section gone'
  }

  const ownTitle = (g: Group) => g.section && g.section.toLowerCase() !== g.menu[g.menu.length - 1]?.toLowerCase()
  const verb = { add: 'Add', change: 'Change', delete: 'Delete' }

  async function plan() {
    error = ''
    planning = true
    try {
      steps = await api.snapshotPlan(deviceId, diff.from.id, diff.to.id, chosen)
    } catch (e) {
      error = errorText(e)
    } finally {
      planning = false
    }
  }
</script>

{#if !rows.length}
  <p>No differences</p>
{:else}
  <div class="toolbar">
    <p class="count">{rows.length} {rows.length === 1 ? 'change' : 'changes'}</p>
    {#if rows.length > 8}
      <input class="grow" type="search" bind:value={query} placeholder="Find a setting or a value" aria-label="Find a setting or a value" />
    {/if}
    <span class="spacer"></span>
    {#if now}
      <button disabled={!online || !chosen.length || planning} onclick={plan}>
        <Undo2 size={16} strokeWidth={1.5} />{chosen.length ? `Put back ${chosen.length}` : 'Put back'}
      </button>
    {/if}
  </div>
  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  <div class="table-wrap">
    <table class="data">
      <thead>
        <tr>
          {#if now}<th class="tick"><span class="sr">Put back</span></th>{/if}
          <th>Setting</th>
          <th>Before</th>
          <th>{now ? 'Now' : 'After'}</th>
        </tr>
      </thead>
      {#each groups as g (g.path)}
        <tbody>
          <tr class="group">
            {#if now}
              <td class="tick">
                {#if free(g).length}
                  <input
                    type="checkbox"
                    checked={all(g)}
                    indeterminate={some(g)}
                    aria-label="All changes in {g.section}"
                    onchange={(e) => tickAll(g, e.currentTarget.checked)}
                  />
                {/if}
              </td>
            {/if}
            <th colspan="3" scope="rowgroup">
              <a href={`/devices/${deviceId}/settings/${g.menu.map(encodeURIComponent).join('/')}`} onclick={link}>{g.menu.join(' / ')}</a>
              {#if ownTitle(g)}<span class="section">{g.section}</span>{/if}
            </th>
          </tr>
          {#each g.rows as r, n (r.i)}
            {@const sameItem = !!r.item && !!r.field && g.rows[n - 1]?.item === r.item && !!g.rows[n - 1].field}
            <tr class:joined={g.rows[n + 1]?.item === r.item && !!r.item && !!r.field && !!g.rows[n + 1].field}>
              {#if now}
                <td class="tick">
                  {#if !r.blocked}
                    <input type="checkbox" bind:checked={ticked[r.i]} aria-label="Put back {r.item ?? ''} {r.field ? r.label : whole(r)}" />
                  {/if}
                </td>
              {/if}
              <td class="what">
                {#if r.item}<span class={sameItem ? 'sr' : 'item'}>{r.item}</span>{/if}
                <span title={r.field}>{r.field ? r.label : whole(r)}</span>
                {#if r.blocked}<span class="why">Cannot be put back: {r.blocked}</span>{/if}
              </td>
              {#if r.field || r.kind === 'reordered'}
                <td class="value old">{#if r.before}{r.before}{:else}<span class="none">not set</span>{/if}</td>
                <td class="value">{#if r.after}{r.after}{:else}<span class="none">not set</span>{/if}</td>
              {:else}
                <td class="entry" class:old={r.kind === 'removed'} colspan="2">{r.before || r.after}</td>
              {/if}
            </tr>
          {/each}
        </tbody>
      {/each}
    </table>
  </div>
  {#if !groups.length}<p class="muted">Nothing matches “{query}”</p>{/if}
{/if}

{#if diff.skipped.length}
  <details>
    <summary>{diff.skipped.length} {diff.skipped.length === 1 ? 'section' : 'sections'} not compared</summary>
    <ul>
      {#each diff.skipped as s, i (i)}<li>{[...s.menu, s.section].join(' / ')}: {s.reason}</li>{/each}
    </ul>
  </details>
{/if}

{#if steps}
  {@const list = steps}
  <Confirm
    title="Put back on {name}?"
    text="The settings as they are now are saved as a snapshot first. If addresses, VLANs or firewall rules are among the changes, the device may stop answering here."
    action="Put back"
    onConfirm={() => onRestore(chosen, canUndo && !undo)}
    onClose={() => (steps = null)}
  >
    {#snippet details()}
      <ul class="steps">
        {#each list as s, i (i)}
          <li><span class="verb">{verb[s.action]}</span><span>{s.title}{#if s.note}<span class="sub">{s.note}</span>{/if}</span></li>
        {/each}
      </ul>
      {#if canUndo}
        <label class="undo">
          <input type="checkbox" bind:checked={undo} />
          <span>Let the device undo this by itself if it cannot be reached afterwards. It restarts for that.</span>
        </label>
      {/if}
    {/snippet}
  </Confirm>
{/if}

<style>
  .undo {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    margin-top: 12px;
  }
  .undo input {
    flex: none;
    width: 16px;
    height: 16px;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .count {
    font-weight: 500;
  }
  .bad {
    color: var(--negative);
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
  .table-wrap {
    position: relative;
  }
  table {
    table-layout: fixed;
    min-width: 600px;
  }
  table.data td {
    white-space: normal;
    overflow-wrap: anywhere;
    vertical-align: top;
    padding-top: 12px;
    padding-bottom: 12px;
  }
  table.data .tick {
    width: 40px;
    padding-right: 0;
  }
  table.data td.tick {
    padding-top: 14px;
  }
  .tick input {
    width: 16px;
    height: 16px;
    display: block;
    margin: 0;
    accent-color: var(--accent);
  }
  table.data .group th,
  table.data .group td {
    background: var(--raised);
    color: var(--text);
    font-size: 14px;
    height: 40px;
    white-space: normal;
  }
  table.data .group td.tick {
    padding-top: 12px;
    padding-bottom: 0;
  }
  .group a {
    color: var(--text);
    font-weight: 500;
    text-decoration: none;
  }
  .group a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .section {
    margin-left: 12px;
    color: var(--text-2);
  }
  .what > span:not(.sr) {
    display: block;
  }
  .item {
    font-weight: 500;
  }
  .what .why {
    color: var(--text-3);
    font-size: 13px;
  }
  table.data .value {
    white-space: pre-line;
    font-family: var(--mono);
    font-size: 13px;
  }
  .old {
    color: var(--text-2);
  }
  .entry {
    font-size: 13px;
  }
  table.data .joined td {
    border-bottom-color: transparent;
    padding-bottom: 0;
  }
  .none {
    color: var(--text-3);
    font-family: var(--font);
  }
  summary {
    cursor: pointer;
    color: var(--text-2);
  }
  details ul {
    margin: 8px 0 0;
    padding-left: 20px;
    color: var(--text-2);
  }
  .steps {
    margin: 16px 0 0;
    padding: 0;
    list-style: none;
    max-height: 40vh;
    overflow: auto;
    border-top: 1px solid var(--border);
  }
  .steps li {
    display: grid;
    grid-template-columns: 64px minmax(0, 1fr);
    padding: 10px 0;
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  .verb {
    color: var(--text-2);
  }
  .sub {
    display: block;
    color: var(--text-3);
    font-size: 13px;
  }
</style>
